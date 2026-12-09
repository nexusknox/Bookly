package repository_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nexusknox/bookly/internal/auth"
	"github.com/nexusknox/bookly/internal/models"
	"github.com/nexusknox/bookly/internal/repository"
	"github.com/nexusknox/bookly/internal/testutil"
)

func newUser(email string, role models.Role) *models.User {
	return &models.User{Email: email, FullName: "Test", PasswordHash: "$2a$04$x", Role: role, Status: models.UserActive}
}

func TestUserRepository(t *testing.T) {
	db := testutil.TestDB(t)
	repo := repository.NewUserRepository(db)
	ctx := context.Background()

	u := newUser("jane@example.com", models.RoleCustomer)
	if err := repo.Create(ctx, u); err != nil {
		t.Fatal(err)
	}
	if u.ID == 0 || u.CreatedAt.IsZero() {
		t.Fatalf("ID/timestamps not populated: %+v", u)
	}

	if err := repo.Create(ctx, newUser("jane@example.com", models.RoleBusinessOwner)); !errors.Is(err, models.ErrDuplicateEmail) {
		t.Errorf("duplicate email: got %v", err)
	}
	// The schema rejects non-normalized emails, so case variants cannot
	// sneak past the unique index.
	if err := repo.Create(ctx, newUser("JANE@example.com", models.RoleCustomer)); err == nil {
		t.Error("upper-case email should violate users_email_check")
	}
	if err := repo.Create(ctx, newUser("x@example.com", models.Role("superuser"))); err == nil {
		t.Error("unknown role should violate users_role_check")
	}

	got, err := repo.GetByEmail(ctx, "jane@example.com")
	if err != nil || got.ID != u.ID || got.Role != models.RoleCustomer || got.LastLoginAt != nil {
		t.Fatalf("GetByEmail: %+v %v", got, err)
	}
	if _, err := repo.GetByID(ctx, 999999); !errors.Is(err, models.ErrNotFound) {
		t.Errorf("missing user: %v", err)
	}

	before := got.UpdatedAt
	time.Sleep(10 * time.Millisecond)
	now := time.Now().UTC().Truncate(time.Microsecond)
	if err := repo.UpdateLastLogin(ctx, u.ID, now); err != nil {
		t.Fatal(err)
	}
	got, _ = repo.GetByID(ctx, u.ID)
	if got.LastLoginAt == nil || !got.LastLoginAt.Equal(now) {
		t.Errorf("last login = %v, want %v", got.LastLoginAt, now)
	}
	if !got.UpdatedAt.After(before) {
		t.Error("updated_at trigger did not fire")
	}

	repo.Create(ctx, newUser("owner@example.com", models.RoleBusinessOwner))
	counts, err := repo.CountByRole(ctx)
	if err != nil || counts[models.RoleCustomer] != 1 || counts[models.RoleBusinessOwner] != 1 {
		t.Errorf("CountByRole = %v, %v", counts, err)
	}
	recent, err := repo.ListRecent(ctx, 1)
	if err != nil || len(recent) != 1 || recent[0].Email != "owner@example.com" {
		t.Errorf("ListRecent = %+v, %v", recent, err)
	}
}

func TestSessionRepository(t *testing.T) {
	db := testutil.TestDB(t)
	users := repository.NewUserRepository(db)
	sessions := repository.NewSessionRepository(db)
	ctx := context.Background()

	u := newUser("s@example.com", models.RoleCustomer)
	if err := users.Create(ctx, u); err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	_, liveHash, _ := auth.NewToken()
	_, oldHash, _ := auth.NewToken()
	live := &models.Session{TokenHash: liveHash, UserID: u.ID, ExpiresAt: now.Add(time.Hour), UserAgent: "test"}
	old := &models.Session{TokenHash: oldHash, UserID: u.ID, ExpiresAt: now.Add(time.Minute)}
	for _, s := range []*models.Session{live, old} {
		if err := sessions.Create(ctx, s); err != nil {
			t.Fatal(err)
		}
	}

	got, err := sessions.GetByTokenHash(ctx, liveHash)
	if err != nil || got.UserID != u.ID || got.UserAgent != "test" {
		t.Fatalf("GetByTokenHash: %+v %v", got, err)
	}

	n, err := sessions.DeleteExpired(ctx, now.Add(2*time.Minute))
	if err != nil || n != 1 {
		t.Fatalf("DeleteExpired removed %d (%v), want 1", n, err)
	}
	if _, err := sessions.GetByTokenHash(ctx, oldHash); !errors.Is(err, models.ErrNotFound) {
		t.Error("expired session should be gone")
	}

	if err := sessions.DeleteByTokenHash(ctx, liveHash); err != nil {
		t.Fatal(err)
	}
	if _, err := sessions.GetByTokenHash(ctx, liveHash); !errors.Is(err, models.ErrNotFound) {
		t.Error("deleted session still present")
	}
}

func TestSessionsCascadeOnUserDelete(t *testing.T) {
	db := testutil.TestDB(t)
	users := repository.NewUserRepository(db)
	sessions := repository.NewSessionRepository(db)
	ctx := context.Background()

	u := newUser("c@example.com", models.RoleCustomer)
	users.Create(ctx, u)
	_, hash, _ := auth.NewToken()
	sessions.Create(ctx, &models.Session{TokenHash: hash, UserID: u.ID, ExpiresAt: time.Now().Add(time.Hour)})

	if _, err := db.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, u.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := sessions.GetByTokenHash(ctx, hash); !errors.Is(err, models.ErrNotFound) {
		t.Error("session should be deleted with its user")
	}
}

func TestBusinessRepository(t *testing.T) {
	db := testutil.TestDB(t)
	users := repository.NewUserRepository(db)
	repo := repository.NewBusinessRepository(db)
	ctx := context.Background()

	a := newUser("a@example.com", models.RoleBusinessOwner)
	b := newUser("b@example.com", models.RoleBusinessOwner)
	users.Create(ctx, a)
	users.Create(ctx, b)

	insert := func(owner int64, name, slug, status string) error {
		_, err := db.ExecContext(ctx,
			`INSERT INTO businesses (owner_id, name, slug, category, status) VALUES ($1, $2, $3, 'barber', $4)`,
			owner, name, slug, status)
		return err
	}
	if err := insert(a.ID, "A Cuts", "a-cuts", "active"); err != nil {
		t.Fatal(err)
	}
	if err := insert(b.ID, "B Salon", "b-salon", "suspended"); err != nil {
		t.Fatal(err)
	}
	if err := insert(b.ID, "Dup", "a-cuts", "active"); err == nil {
		t.Error("duplicate slug should be rejected")
	}
	if err := insert(b.ID, "Bad", "Bad Slug!", "active"); err == nil {
		t.Error("invalid slug should be rejected")
	}
	if err := insert(999999, "Orphan", "orphan", "active"); err == nil {
		t.Error("unknown owner should violate foreign key")
	}

	list, err := repo.ListByOwner(ctx, a.ID)
	if err != nil || len(list) != 1 || list[0].Name != "A Cuts" || list[0].Timezone != "UTC" {
		t.Errorf("ListByOwner = %+v, %v", list, err)
	}
	counts, err := repo.CountByStatus(ctx)
	if err != nil || counts[models.BusinessActive] != 1 || counts[models.BusinessSuspended] != 1 {
		t.Errorf("CountByStatus = %v, %v", counts, err)
	}

	if _, err := db.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, a.ID); err == nil {
		t.Error("deleting an owner with businesses should be restricted")
	}
}
