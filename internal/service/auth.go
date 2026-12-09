// Package service holds business logic. Services depend on small storage
// interfaces so they can be unit tested without a database.
package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nexusknox/bookly/internal/auth"
	"github.com/nexusknox/bookly/internal/models"
	"github.com/nexusknox/bookly/internal/validation"
)

// Authentication errors. Handlers translate these into user-facing messages.
var (
	ErrInvalidCredentials = errors.New("invalid email or password")
	ErrAccountSuspended   = errors.New("account suspended")
	ErrSessionInvalid     = errors.New("session invalid")
	ErrSessionExpired     = errors.New("session expired")
)

// ValidationError carries per-field messages for invalid input.
type ValidationError struct {
	Fields validation.Errors
}

func (e *ValidationError) Error() string {
	parts := make([]string, 0, len(e.Fields))
	for f, m := range e.Fields {
		parts = append(parts, f+": "+m)
	}
	return "validation failed: " + strings.Join(parts, "; ")
}

// UserStore is the user persistence the auth service needs.
type UserStore interface {
	Create(ctx context.Context, u *models.User) error
	GetByID(ctx context.Context, id int64) (*models.User, error)
	GetByEmail(ctx context.Context, email string) (*models.User, error)
	UpdateLastLogin(ctx context.Context, id int64, at time.Time) error
}

// SessionStore is the session persistence the auth service needs.
type SessionStore interface {
	Create(ctx context.Context, s *models.Session) error
	GetByTokenHash(ctx context.Context, hash []byte) (*models.Session, error)
	DeleteByTokenHash(ctx context.Context, hash []byte) error
	DeleteExpired(ctx context.Context, now time.Time) (int64, error)
}

// AuthService implements registration, login, logout and session checks.
type AuthService struct {
	users      UserStore
	sessions   SessionStore
	hasher     *auth.PasswordHasher
	sessionTTL time.Duration
	now        func() time.Time
	logger     *slog.Logger
}

// AuthOption customizes an AuthService.
type AuthOption func(*AuthService)

// WithClock overrides the time source (used by tests for expiry).
func WithClock(now func() time.Time) AuthOption {
	return func(s *AuthService) { s.now = now }
}

// NewAuthService builds an AuthService.
func NewAuthService(users UserStore, sessions SessionStore, hasher *auth.PasswordHasher,
	sessionTTL time.Duration, logger *slog.Logger, opts ...AuthOption) *AuthService {
	s := &AuthService{
		users:      users,
		sessions:   sessions,
		hasher:     hasher,
		sessionTTL: sessionTTL,
		now:        time.Now,
		logger:     logger,
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// RegisterInput is the data submitted on the registration form.
type RegisterInput struct {
	FullName        string
	Email           string
	Password        string
	ConfirmPassword string
	Role            models.Role
}

// Register validates input and creates a new active account. Only customer
// and business owner roles may self-register.
func (s *AuthService) Register(ctx context.Context, in RegisterInput) (*models.User, error) {
	in.FullName = strings.TrimSpace(in.FullName)
	in.Email = validation.NormalizeEmail(in.Email)

	v := validation.New()
	v.Check(validation.LengthBetween(in.FullName, 1, 100), "full_name", "Enter your name (up to 100 characters).")
	v.Check(validation.IsEmail(in.Email), "email", "Enter a valid email address.")
	if p := validation.PasswordProblem(in.Password); p != "" {
		v.Add("password", p)
	}
	v.Check(in.Password == in.ConfirmPassword, "confirm_password", "Passwords do not match.")
	v.Check(in.Role.SelfRegisterable(), "role", "Choose either customer or business owner.")
	if !v.Valid() {
		return nil, &ValidationError{Fields: v.Errors}
	}

	return s.createUser(ctx, in.FullName, in.Email, in.Password, in.Role)
}

// CreateAdmin creates an administrator account. It is used by the CLI only.
func (s *AuthService) CreateAdmin(ctx context.Context, fullName, email, password string) (*models.User, error) {
	fullName = strings.TrimSpace(fullName)
	email = validation.NormalizeEmail(email)

	v := validation.New()
	v.Check(validation.LengthBetween(fullName, 1, 100), "full_name", "name must be 1-100 characters")
	v.Check(validation.IsEmail(email), "email", "invalid email address")
	if p := validation.PasswordProblem(password); p != "" {
		v.Add("password", p)
	}
	if !v.Valid() {
		return nil, &ValidationError{Fields: v.Errors}
	}
	return s.createUser(ctx, fullName, email, password, models.RoleAdmin)
}

func (s *AuthService) createUser(ctx context.Context, name, email, password string, role models.Role) (*models.User, error) {
	hash, err := s.hasher.Hash(password)
	if err != nil {
		return nil, err
	}
	u := &models.User{
		Email:        email,
		FullName:     name,
		PasswordHash: hash,
		Role:         role,
		Status:       models.UserActive,
	}
	if err := s.users.Create(ctx, u); err != nil {
		if errors.Is(err, models.ErrDuplicateEmail) {
			return nil, &ValidationError{Fields: validation.Errors{"email": "An account with this email already exists."}}
		}
		return nil, err
	}
	s.logger.InfoContext(ctx, "user registered", "user_id", u.ID, "role", u.Role)
	return u, nil
}

// ClientInfo describes the client creating a session.
type ClientInfo struct {
	IPAddress string
	UserAgent string
}

// LoginResult is returned on successful login. Token goes into the cookie.
type LoginResult struct {
	User      *models.User
	Token     string
	ExpiresAt time.Time
}

// Login verifies credentials and creates a new session.
func (s *AuthService) Login(ctx context.Context, email, password string, client ClientInfo) (*LoginResult, error) {
	email = validation.NormalizeEmail(email)

	u, err := s.users.GetByEmail(ctx, email)
	if errors.Is(err, models.ErrNotFound) {
		s.hasher.SimulateVerify(password)
		return nil, ErrInvalidCredentials
	}
	if err != nil {
		return nil, err
	}
	if !s.hasher.Verify(u.PasswordHash, password) {
		s.logger.InfoContext(ctx, "failed login", "user_id", u.ID)
		return nil, ErrInvalidCredentials
	}
	// Reveal suspension only after a correct password, so it cannot be used
	// to probe which emails are registered.
	if !u.IsActive() {
		return nil, ErrAccountSuspended
	}

	token, hash, err := auth.NewToken()
	if err != nil {
		return nil, fmt.Errorf("generate session token: %w", err)
	}
	now := s.now()
	sess := &models.Session{
		TokenHash: hash,
		UserID:    u.ID,
		IPAddress: truncate(client.IPAddress, 64),
		UserAgent: truncate(client.UserAgent, 512),
		ExpiresAt: now.Add(s.sessionTTL),
	}
	if err := s.sessions.Create(ctx, sess); err != nil {
		return nil, err
	}
	if err := s.users.UpdateLastLogin(ctx, u.ID, now); err != nil {
		// Not fatal: the session is valid even if bookkeeping fails.
		s.logger.WarnContext(ctx, "could not record last login", "user_id", u.ID, "err", err)
	}
	s.logger.InfoContext(ctx, "user logged in", "user_id", u.ID)
	return &LoginResult{User: u, Token: token, ExpiresAt: sess.ExpiresAt}, nil
}

// Authenticate resolves a session token to its user. Expired sessions and
// sessions of suspended users are deleted and rejected.
func (s *AuthService) Authenticate(ctx context.Context, token string) (*models.User, *models.Session, error) {
	hash, err := auth.ParseToken(token)
	if err != nil {
		return nil, nil, ErrSessionInvalid
	}
	sess, err := s.sessions.GetByTokenHash(ctx, hash)
	if errors.Is(err, models.ErrNotFound) {
		return nil, nil, ErrSessionInvalid
	}
	if err != nil {
		return nil, nil, err
	}
	if !s.now().Before(sess.ExpiresAt) {
		s.deleteSession(ctx, hash)
		return nil, nil, ErrSessionExpired
	}

	u, err := s.users.GetByID(ctx, sess.UserID)
	if errors.Is(err, models.ErrNotFound) {
		s.deleteSession(ctx, hash)
		return nil, nil, ErrSessionInvalid
	}
	if err != nil {
		return nil, nil, err
	}
	if !u.IsActive() {
		s.deleteSession(ctx, hash)
		return nil, nil, ErrAccountSuspended
	}
	return u, sess, nil
}

// Logout deletes the session for token. Unknown or malformed tokens are ignored.
func (s *AuthService) Logout(ctx context.Context, token string) error {
	hash, err := auth.ParseToken(token)
	if err != nil {
		return nil
	}
	return s.sessions.DeleteByTokenHash(ctx, hash)
}

// CleanupExpiredSessions removes all expired sessions.
func (s *AuthService) CleanupExpiredSessions(ctx context.Context) (int64, error) {
	return s.sessions.DeleteExpired(ctx, s.now())
}

func (s *AuthService) deleteSession(ctx context.Context, hash []byte) {
	if err := s.sessions.DeleteByTokenHash(ctx, hash); err != nil {
		s.logger.WarnContext(ctx, "could not delete session", "err", err)
	}
}

// truncate shortens s to at most n bytes without splitting a UTF-8 sequence,
// and replaces invalid UTF-8 (which PostgreSQL TEXT would reject).
func truncate(s string, n int) string {
	s = strings.ToValidUTF8(s, "")
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
