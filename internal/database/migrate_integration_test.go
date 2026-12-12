package database_test

import (
	"context"
	"testing"

	"github.com/nexusknox/bookly/internal/database"
	"github.com/nexusknox/bookly/internal/testutil"
	"github.com/nexusknox/bookly/migrations"
)

func TestMigrationsRoundTrip(t *testing.T) {
	db := testutil.TestDB(t) // already migrated up
	ctx := context.Background()
	m, err := database.NewMigrator(db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}

	applied, err := m.Up(ctx)
	if err != nil || len(applied) != 0 {
		t.Fatalf("second Up applied %d migrations (%v), want 0", len(applied), err)
	}

	// Roll everything back, then forward again.
	for {
		mig, err := m.Down(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if mig == nil {
			break
		}
	}
	for _, table := range []string{"users", "services", "business_images", "business_hours", "appointments"} {
		var exists bool
		db.QueryRowContext(ctx, `SELECT to_regclass('public.' || $1) IS NOT NULL`, table).Scan(&exists)
		if exists {
			t.Errorf("%s table should be dropped after rolling back", table)
		}
	}

	if _, err := m.Up(ctx); err != nil {
		t.Fatal(err)
	}
	status, err := m.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range status {
		if s.AppliedAt == nil {
			t.Errorf("migration %d not applied", s.Version)
		}
	}
}

func TestMigrationChecksumMismatch(t *testing.T) {
	db := testutil.TestDB(t)
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, `UPDATE schema_migrations SET checksum = 'tampered' WHERE version = 1`); err != nil {
		t.Fatal(err)
	}
	m, _ := database.NewMigrator(db, migrations.FS)
	if _, err := m.Up(ctx); err == nil {
		t.Error("expected error for modified migration")
	}
}

// TestPhase2MigrationsRoundTrip rolls back only the Phase 2 migrations and
// re-applies them, checking that the businesses table returns to its
// Phase 1 shape and that existing rows survive.
func TestPhase2MigrationsRoundTrip(t *testing.T) {
	db := testutil.TestDB(t)
	ctx := context.Background()
	m, err := database.NewMigrator(db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO users (email, full_name, password_hash, role) VALUES ('o@example.com', 'O', 'x', 'business_owner');
		INSERT INTO businesses (owner_id, name, slug, category) SELECT id, 'Keep Me', 'keep-me', 'barbershop' FROM users`); err != nil {
		t.Fatal(err)
	}

	rollBackTo(t, m, 1)
	columnExists := func(table, column string) bool {
		var ok bool
		db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM information_schema.columns
			WHERE table_name = $1 AND column_name = $2)`, table, column).Scan(&ok)
		return ok
	}
	if columnExists("businesses", "logo_filename") || columnExists("services", "id") {
		t.Error("phase 2 schema still present after rollback")
	}

	if _, err := m.Up(ctx); err != nil {
		t.Fatal(err)
	}
	if !columnExists("businesses", "currency") || !columnExists("business_images", "filename") {
		t.Error("phase 2 schema missing after re-applying")
	}
	var currency string
	if err := db.QueryRowContext(ctx, `SELECT currency FROM businesses WHERE slug = 'keep-me'`).Scan(&currency); err != nil || currency != "USD" {
		t.Errorf("existing business after round trip: %q %v", currency, err)
	}
}

// rollBackTo rolls migrations back until version is the latest applied one.
func rollBackTo(t *testing.T, m *database.Migrator, version int64) {
	t.Helper()
	ctx := context.Background()
	for {
		status, err := m.Status(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var latest int64
		for _, s := range status {
			if s.AppliedAt != nil && s.Version > latest {
				latest = s.Version
			}
		}
		if latest <= version {
			return
		}
		mig, err := m.Down(ctx)
		if err != nil || mig == nil {
			t.Fatalf("down from %d: %v %v", latest, mig, err)
		}
	}
}

// TestPhase3MigrationsRoundTrip rolls back the scheduling and appointment
// migrations and re-applies them, checking that businesses keep their data
// and get the default booking rules back.
func TestPhase3MigrationsRoundTrip(t *testing.T) {
	db := testutil.TestDB(t)
	ctx := context.Background()
	m, err := database.NewMigrator(db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO users (email, full_name, password_hash, role) VALUES ('o@example.com', 'O', 'x', 'business_owner');
		INSERT INTO businesses (owner_id, name, slug, category) SELECT id, 'Keep Me', 'keep-me', 'barbershop' FROM users`); err != nil {
		t.Fatal(err)
	}

	rollBackTo(t, m, 4)
	var exists bool
	for _, table := range []string{"business_hours", "business_breaks", "business_closures", "business_special_hours", "appointments"} {
		db.QueryRowContext(ctx, `SELECT to_regclass('public.' || $1) IS NOT NULL`, table).Scan(&exists)
		if exists {
			t.Errorf("%s table should be dropped after rolling back", table)
		}
	}
	db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_proc WHERE proname = 'appointment_block_box')`).Scan(&exists)
	if exists {
		t.Error("appointment_block_box function should be dropped")
	}

	if _, err := m.Up(ctx); err != nil {
		t.Fatal(err)
	}
	var notice, advance, interval int
	if err := db.QueryRowContext(ctx, `SELECT min_notice_minutes, max_advance_days, slot_interval_minutes
		FROM businesses WHERE slug = 'keep-me'`).Scan(&notice, &advance, &interval); err != nil {
		t.Fatal(err)
	}
	if notice != 60 || advance != 60 || interval != 15 {
		t.Errorf("default booking rules = %d/%d/%d", notice, advance, interval)
	}
}
