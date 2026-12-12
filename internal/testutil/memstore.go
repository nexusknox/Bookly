// Package testutil provides in-memory stores and helpers for unit tests.
// It must only be imported from _test.go files.
package testutil

import (
	"context"
	"io"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/nexusknox/bookly/internal/models"
)

// DiscardLogger returns a logger that drops all output.
func DiscardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// Clock is a controllable time source.
type Clock struct {
	mu sync.Mutex
	t  time.Time
}

func NewClock(t time.Time) *Clock { return &Clock{t: t} }

func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *Clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// MemoryStore implements the user, session, business, service, image,
// schedule and appointment stores in memory.
type MemoryStore struct {
	mu           sync.Mutex
	nextID       int64
	users        map[int64]*models.User
	sessions     map[string]*models.Session
	businesses   []models.Business
	services     []*models.Service
	images       []*models.BusinessImage
	hours        map[int64][]models.WorkingHours
	breaks       []models.BreakPeriod
	closures     []models.Closure
	special      []models.SpecialHours
	appointments []models.Appointment
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		users:    map[int64]*models.User{},
		sessions: map[string]*models.Session{},
		hours:    map[int64][]models.WorkingHours{},
	}
}

func (m *MemoryStore) id() int64 {
	m.nextID++
	return m.nextID
}

// --- users ---

func (m *MemoryStore) Create(_ context.Context, u *models.User) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, existing := range m.users {
		if existing.Email == u.Email {
			return models.ErrDuplicateEmail
		}
	}
	u.ID = m.id()
	u.CreatedAt = time.Now()
	u.UpdatedAt = u.CreatedAt
	cp := *u
	m.users[u.ID] = &cp
	return nil
}

func (m *MemoryStore) GetByID(_ context.Context, id int64) (*models.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[id]
	if !ok {
		return nil, models.ErrNotFound
	}
	cp := *u
	return &cp, nil
}

func (m *MemoryStore) GetByEmail(_ context.Context, email string) (*models.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, u := range m.users {
		if u.Email == email {
			cp := *u
			return &cp, nil
		}
	}
	return nil, models.ErrNotFound
}

func (m *MemoryStore) UpdateLastLogin(_ context.Context, id int64, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if u, ok := m.users[id]; ok {
		u.LastLoginAt = &at
	}
	return nil
}

// SetUserStatus changes a user's status (test helper).
func (m *MemoryStore) SetUserStatus(id int64, status models.UserStatus) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if u, ok := m.users[id]; ok {
		u.Status = status
	}
}

func (m *MemoryStore) ListRecent(_ context.Context, limit int) ([]models.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]models.User, 0, len(m.users))
	for _, u := range m.users {
		out = append(out, *u)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *MemoryStore) CountByRole(_ context.Context) (map[models.Role]int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[models.Role]int{}
	for _, u := range m.users {
		out[u.Role]++
	}
	return out, nil
}

// --- sessions ---

// Sessions exposes session operations under names that do not clash with
// the user methods above.
func (m *MemoryStore) Sessions() *MemorySessions { return &MemorySessions{m: m} }

type MemorySessions struct{ m *MemoryStore }

func (s *MemorySessions) Create(_ context.Context, sess *models.Session) error {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	sess.ID = s.m.id()
	sess.CreatedAt = time.Now()
	sess.UpdatedAt = sess.CreatedAt
	cp := *sess
	s.m.sessions[string(sess.TokenHash)] = &cp
	return nil
}

func (s *MemorySessions) GetByTokenHash(_ context.Context, hash []byte) (*models.Session, error) {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	sess, ok := s.m.sessions[string(hash)]
	if !ok {
		return nil, models.ErrNotFound
	}
	cp := *sess
	return &cp, nil
}

func (s *MemorySessions) DeleteByTokenHash(_ context.Context, hash []byte) error {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	delete(s.m.sessions, string(hash))
	return nil
}

func (s *MemorySessions) DeleteExpired(_ context.Context, now time.Time) (int64, error) {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	var n int64
	for k, sess := range s.m.sessions {
		if !sess.ExpiresAt.After(now) {
			delete(s.m.sessions, k)
			n++
		}
	}
	return n, nil
}

// Count returns the number of stored sessions.
func (s *MemorySessions) Count() int {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	return len(s.m.sessions)
}

// --- businesses ---

func (m *MemoryStore) Businesses() *MemoryBusinesses { return &MemoryBusinesses{m: m} }

type MemoryBusinesses struct{ m *MemoryStore }

// Add stores a business (test helper).
func (b *MemoryBusinesses) Add(biz models.Business) models.Business {
	b.m.mu.Lock()
	defer b.m.mu.Unlock()
	biz.ID = b.m.id()
	if biz.BookingRules == (models.BookingRules{}) {
		biz.BookingRules = models.DefaultBookingRules
	}
	b.m.businesses = append(b.m.businesses, biz)
	return biz
}

func (b *MemoryBusinesses) ListByOwner(_ context.Context, ownerID int64) ([]models.Business, error) {
	b.m.mu.Lock()
	defer b.m.mu.Unlock()
	var out []models.Business
	for _, biz := range b.m.businesses {
		if biz.OwnerID == ownerID {
			out = append(out, biz)
		}
	}
	return out, nil
}

func (b *MemoryBusinesses) CountByStatus(_ context.Context) (map[models.BusinessStatus]int, error) {
	b.m.mu.Lock()
	defer b.m.mu.Unlock()
	out := map[models.BusinessStatus]int{}
	for _, biz := range b.m.businesses {
		out[biz.Status]++
	}
	return out, nil
}
