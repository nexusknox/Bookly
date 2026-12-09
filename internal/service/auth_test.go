package service_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/nexusknox/bookly/internal/auth"
	"github.com/nexusknox/bookly/internal/models"
	"github.com/nexusknox/bookly/internal/service"
	"github.com/nexusknox/bookly/internal/testutil"
)

type fixture struct {
	svc   *service.AuthService
	store *testutil.MemoryStore
	clock *testutil.Clock
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	hasher, err := auth.NewPasswordHasher(bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	store := testutil.NewMemoryStore()
	clock := testutil.NewClock(time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC))
	svc := service.NewAuthService(store, store.Sessions(), hasher, time.Hour,
		testutil.DiscardLogger(), service.WithClock(clock.Now))
	return fixture{svc: svc, store: store, clock: clock}
}

func validInput() service.RegisterInput {
	return service.RegisterInput{
		FullName:        "Jane Doe",
		Email:           "Jane@Example.com",
		Password:        "secret123",
		ConfirmPassword: "secret123",
		Role:            models.RoleCustomer,
	}
}

func fieldErrors(t *testing.T, err error) map[string]string {
	t.Helper()
	var ve *service.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("expected ValidationError, got %v", err)
	}
	return ve.Fields
}

func TestRegisterCreatesUserWithHashedPassword(t *testing.T) {
	f := newFixture(t)
	u, err := f.svc.Register(context.Background(), validInput())
	if err != nil {
		t.Fatal(err)
	}
	if u.ID == 0 || u.Email != "jane@example.com" || u.Role != models.RoleCustomer || u.Status != models.UserActive {
		t.Errorf("unexpected user: %+v", u)
	}
	if u.PasswordHash == "secret123" || !strings.HasPrefix(u.PasswordHash, "$2") {
		t.Errorf("password not hashed: %q", u.PasswordHash)
	}
	if bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte("secret123")) != nil {
		t.Error("stored hash does not match password")
	}
}

func TestRegisterBusinessOwner(t *testing.T) {
	f := newFixture(t)
	in := validInput()
	in.Role = models.RoleBusinessOwner
	u, err := f.svc.Register(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if u.Role != models.RoleBusinessOwner {
		t.Errorf("role = %s", u.Role)
	}
}

func TestRegisterDuplicateEmailIsCaseInsensitive(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, err := f.svc.Register(ctx, validInput()); err != nil {
		t.Fatal(err)
	}
	in := validInput()
	in.Email = "  JANE@example.COM "
	_, err := f.svc.Register(ctx, in)
	if fieldErrors(t, err)["email"] == "" {
		t.Error("expected email error for duplicate")
	}
}

func TestRegisterValidation(t *testing.T) {
	f := newFixture(t)
	cases := map[string]func(*service.RegisterInput){
		"full_name":        func(in *service.RegisterInput) { in.FullName = "   " },
		"email":            func(in *service.RegisterInput) { in.Email = "not-an-email" },
		"password":         func(in *service.RegisterInput) { in.Password, in.ConfirmPassword = "short", "short" },
		"confirm_password": func(in *service.RegisterInput) { in.ConfirmPassword = "different1" },
		"role":             func(in *service.RegisterInput) { in.Role = models.RoleAdmin },
	}
	for field, mutate := range cases {
		t.Run(field, func(t *testing.T) {
			in := validInput()
			mutate(&in)
			_, err := f.svc.Register(context.Background(), in)
			if fieldErrors(t, err)[field] == "" {
				t.Errorf("expected error on %s", field)
			}
		})
	}
}

func register(t *testing.T, f fixture) *models.User {
	t.Helper()
	u, err := f.svc.Register(context.Background(), validInput())
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestLoginWithCorrectCredentials(t *testing.T) {
	f := newFixture(t)
	u := register(t, f)

	res, err := f.svc.Login(context.Background(), "JANE@example.com", "secret123", service.ClientInfo{IPAddress: "1.2.3.4"})
	if err != nil {
		t.Fatal(err)
	}
	if res.User.ID != u.ID || res.Token == "" {
		t.Errorf("unexpected result: %+v", res)
	}
	if want := f.clock.Now().Add(time.Hour); !res.ExpiresAt.Equal(want) {
		t.Errorf("expires at %v, want %v", res.ExpiresAt, want)
	}
	if f.store.Sessions().Count() != 1 {
		t.Error("session not stored")
	}
	got, _, err := f.svc.Authenticate(context.Background(), res.Token)
	if err != nil || got.ID != u.ID {
		t.Fatalf("authenticate: %v %v", got, err)
	}
}

func TestLoginWithIncorrectCredentials(t *testing.T) {
	f := newFixture(t)
	register(t, f)
	ctx := context.Background()

	if _, err := f.svc.Login(ctx, "jane@example.com", "wrongpass1", service.ClientInfo{}); !errors.Is(err, service.ErrInvalidCredentials) {
		t.Errorf("wrong password: got %v", err)
	}
	if _, err := f.svc.Login(ctx, "nobody@example.com", "secret123", service.ClientInfo{}); !errors.Is(err, service.ErrInvalidCredentials) {
		t.Errorf("unknown email: got %v", err)
	}
	if f.store.Sessions().Count() != 0 {
		t.Error("no session should be created on failed login")
	}
}

func TestLoginSuspendedUser(t *testing.T) {
	f := newFixture(t)
	u := register(t, f)
	f.store.SetUserStatus(u.ID, models.UserSuspended)

	_, err := f.svc.Login(context.Background(), "jane@example.com", "secret123", service.ClientInfo{})
	if !errors.Is(err, service.ErrAccountSuspended) {
		t.Errorf("got %v", err)
	}
}

func TestLogoutInvalidatesSession(t *testing.T) {
	f := newFixture(t)
	register(t, f)
	ctx := context.Background()
	res, err := f.svc.Login(ctx, "jane@example.com", "secret123", service.ClientInfo{})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Logout(ctx, res.Token); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.svc.Authenticate(ctx, res.Token); !errors.Is(err, service.ErrSessionInvalid) {
		t.Errorf("expected invalid session after logout, got %v", err)
	}
	if err := f.svc.Logout(ctx, "garbage"); err != nil {
		t.Errorf("logout with malformed token should be a no-op, got %v", err)
	}
}

func TestSessionExpiration(t *testing.T) {
	f := newFixture(t)
	register(t, f)
	ctx := context.Background()
	res, err := f.svc.Login(ctx, "jane@example.com", "secret123", service.ClientInfo{})
	if err != nil {
		t.Fatal(err)
	}

	f.clock.Advance(59 * time.Minute)
	if _, _, err := f.svc.Authenticate(ctx, res.Token); err != nil {
		t.Fatalf("session should still be valid: %v", err)
	}

	f.clock.Advance(time.Minute)
	if _, _, err := f.svc.Authenticate(ctx, res.Token); !errors.Is(err, service.ErrSessionExpired) {
		t.Fatalf("expected ErrSessionExpired, got %v", err)
	}
	if f.store.Sessions().Count() != 0 {
		t.Error("expired session should be deleted")
	}
}

func TestAuthenticateRejectsSuspendedUser(t *testing.T) {
	f := newFixture(t)
	u := register(t, f)
	ctx := context.Background()
	res, _ := f.svc.Login(ctx, "jane@example.com", "secret123", service.ClientInfo{})

	f.store.SetUserStatus(u.ID, models.UserSuspended)
	if _, _, err := f.svc.Authenticate(ctx, res.Token); !errors.Is(err, service.ErrAccountSuspended) {
		t.Errorf("got %v", err)
	}
	if f.store.Sessions().Count() != 0 {
		t.Error("suspended user's session should be deleted")
	}
}

func TestAuthenticateRejectsBadTokens(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	unknown, _, _ := auth.NewToken()
	for _, tok := range []string{"", "not-a-token", unknown} {
		if _, _, err := f.svc.Authenticate(ctx, tok); !errors.Is(err, service.ErrSessionInvalid) {
			t.Errorf("Authenticate(%q) = %v", tok, err)
		}
	}
}

func TestCleanupExpiredSessions(t *testing.T) {
	f := newFixture(t)
	register(t, f)
	ctx := context.Background()
	f.svc.Login(ctx, "jane@example.com", "secret123", service.ClientInfo{})
	f.clock.Advance(30 * time.Minute)
	f.svc.Login(ctx, "jane@example.com", "secret123", service.ClientInfo{})

	f.clock.Advance(31 * time.Minute) // first session expired, second still valid
	n, err := f.svc.CleanupExpiredSessions(ctx)
	if err != nil || n != 1 {
		t.Fatalf("cleanup removed %d (err %v), want 1", n, err)
	}
	if f.store.Sessions().Count() != 1 {
		t.Error("valid session should remain")
	}
}

func TestCreateAdmin(t *testing.T) {
	f := newFixture(t)
	u, err := f.svc.CreateAdmin(context.Background(), "Root", "admin@example.com", "adminpass1")
	if err != nil {
		t.Fatal(err)
	}
	if u.Role != models.RoleAdmin {
		t.Errorf("role = %s", u.Role)
	}
	if _, err := f.svc.CreateAdmin(context.Background(), "Root", "bad", "x"); err == nil {
		t.Error("expected validation error")
	}
}

func TestLoginStoresSanitizedClientInfo(t *testing.T) {
	f := newFixture(t)
	register(t, f)
	ua := strings.Repeat("é", 400) + "\xff"
	res, err := f.svc.Login(context.Background(), "jane@example.com", "secret123", service.ClientInfo{UserAgent: ua})
	if err != nil {
		t.Fatal(err)
	}
	_, sess, err := f.svc.Authenticate(context.Background(), res.Token)
	if err != nil {
		t.Fatal(err)
	}
	if len(sess.UserAgent) > 512 || !strings.HasPrefix(sess.UserAgent, "é") || strings.ContainsRune(sess.UserAgent, '�') {
		t.Errorf("user agent not sanitized: len=%d", len(sess.UserAgent))
	}
}
