package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/nexusknox/bookly/internal/auth"
	"github.com/nexusknox/bookly/internal/models"
	"github.com/nexusknox/bookly/internal/repository"
	"github.com/nexusknox/bookly/internal/service"
	"github.com/nexusknox/bookly/internal/testutil"
)

// TestAuthServiceWithPostgres runs the full auth lifecycle against the real
// repositories to verify the SQL and the service agree.
func TestAuthServiceWithPostgres(t *testing.T) {
	db := testutil.TestDB(t)
	ctx := context.Background()
	hasher, _ := auth.NewPasswordHasher(bcrypt.MinCost)
	clock := testutil.NewClock(time.Now())
	svc := service.NewAuthService(repository.NewUserRepository(db), repository.NewSessionRepository(db),
		hasher, time.Hour, testutil.DiscardLogger(), service.WithClock(clock.Now))

	u, err := svc.Register(ctx, service.RegisterInput{
		FullName: "Pat", Email: "Pat@Example.com", Password: "secret123", ConfirmPassword: "secret123",
		Role: models.RoleBusinessOwner,
	})
	if err != nil {
		t.Fatal(err)
	}

	_, err = svc.Register(ctx, service.RegisterInput{
		FullName: "Pat 2", Email: "pat@example.COM", Password: "secret123", ConfirmPassword: "secret123",
		Role: models.RoleCustomer,
	})
	var ve *service.ValidationError
	if !errors.As(err, &ve) || ve.Fields["email"] == "" {
		t.Fatalf("duplicate registration: %v", err)
	}

	if _, err := svc.Login(ctx, "pat@example.com", "wrong1234", service.ClientInfo{}); !errors.Is(err, service.ErrInvalidCredentials) {
		t.Errorf("bad password: %v", err)
	}
	res, err := svc.Login(ctx, "pat@example.com", "secret123", service.ClientInfo{IPAddress: "127.0.0.1", UserAgent: "go-test"})
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := svc.Authenticate(ctx, res.Token)
	if err != nil || got.ID != u.ID {
		t.Fatalf("Authenticate: %v %v", got, err)
	}

	clock.Advance(time.Hour)
	if _, _, err := svc.Authenticate(ctx, res.Token); !errors.Is(err, service.ErrSessionExpired) {
		t.Errorf("expected expiry, got %v", err)
	}
	var n int
	db.QueryRowContext(ctx, `SELECT count(*) FROM sessions`).Scan(&n)
	if n != 0 {
		t.Errorf("expired session not deleted; %d remain", n)
	}

	res, _ = svc.Login(ctx, "pat@example.com", "secret123", service.ClientInfo{})
	if err := svc.Logout(ctx, res.Token); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.Authenticate(ctx, res.Token); !errors.Is(err, service.ErrSessionInvalid) {
		t.Errorf("after logout: %v", err)
	}
}
