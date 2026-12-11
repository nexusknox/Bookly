package repository_test

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/nexusknox/bookly/internal/models"
	"github.com/nexusknox/bookly/internal/repository"
	"github.com/nexusknox/bookly/internal/testutil"
)

func createOwner(t *testing.T, db *sql.DB, email string) *models.User {
	t.Helper()
	u := newUser(email, models.RoleBusinessOwner)
	if err := repository.NewUserRepository(db).Create(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	return u
}

func newBusiness(ownerID int64, name, slug, category string) *models.Business {
	return &models.Business{
		OwnerID: ownerID, Name: name, Slug: slug, Category: category,
		Timezone: "UTC", Currency: "USD", City: "Nairobi",
	}
}

func TestBusinessCreateGetUpdate(t *testing.T) {
	db := testutil.TestDB(t)
	repo := repository.NewBusinessRepository(db)
	ctx := context.Background()
	owner := createOwner(t, db, "owner@example.com")
	other := createOwner(t, db, "other@example.com")

	b := newBusiness(owner.ID, "Fresh Cuts", "fresh-cuts", "barbershop")
	b.Website = "https://fresh.example"
	if err := repo.Create(ctx, b); err != nil {
		t.Fatal(err)
	}
	if b.ID == 0 || b.Status != models.BusinessActive {
		t.Fatalf("not populated: %+v", b)
	}
	if err := repo.Create(ctx, newBusiness(other.ID, "Copy", "fresh-cuts", "barbershop")); !errors.Is(err, models.ErrDuplicateSlug) {
		t.Errorf("duplicate slug: %v", err)
	}

	got, err := repo.GetBySlug(ctx, "fresh-cuts")
	if err != nil || got.ID != b.ID || got.Website != "https://fresh.example" || got.Currency != "USD" {
		t.Fatalf("GetBySlug = %+v, %v", got, err)
	}
	if _, err := repo.GetByID(ctx, 999999); !errors.Is(err, models.ErrNotFound) {
		t.Errorf("missing id: %v", err)
	}

	got.Name, got.City, got.Currency = "Fresh Cuts Downtown", "Mombasa", "KES"
	if err := repo.Update(ctx, got); err != nil {
		t.Fatal(err)
	}
	reloaded, _ := repo.GetByID(ctx, b.ID)
	if reloaded.Name != "Fresh Cuts Downtown" || reloaded.City != "Mombasa" || reloaded.Currency != "KES" || reloaded.Slug != "fresh-cuts" {
		t.Errorf("update not saved: %+v", reloaded)
	}

	// Ownership is part of every write: another owner cannot change it.
	hijack := *reloaded
	hijack.OwnerID, hijack.Name = other.ID, "Hijacked"
	if err := repo.Update(ctx, &hijack); !errors.Is(err, models.ErrNotFound) {
		t.Errorf("foreign update: %v", err)
	}
	if err := repo.SetStatus(ctx, b.ID, other.ID, models.BusinessInactive); !errors.Is(err, models.ErrNotFound) {
		t.Errorf("foreign status change: %v", err)
	}
	if err := repo.SetLogo(ctx, b.ID, other.ID, ""); !errors.Is(err, models.ErrNotFound) {
		t.Errorf("foreign logo change: %v", err)
	}
	reloaded, _ = repo.GetByID(ctx, b.ID)
	if reloaded.Name != "Fresh Cuts Downtown" || reloaded.Status != models.BusinessActive {
		t.Errorf("foreign writes changed the row: %+v", reloaded)
	}

	if err := repo.SetStatus(ctx, b.ID, owner.ID, models.BusinessInactive); err != nil {
		t.Fatal(err)
	}
	logo := "0123456789abcdef0123456789abcdef.png"
	if err := repo.SetLogo(ctx, b.ID, owner.ID, logo); err != nil {
		t.Fatal(err)
	}
	reloaded, _ = repo.GetByID(ctx, b.ID)
	if reloaded.Status != models.BusinessInactive || reloaded.LogoFilename != logo {
		t.Errorf("status/logo not saved: %+v", reloaded)
	}
	if err := repo.SetLogo(ctx, b.ID, owner.ID, "../../etc/passwd"); err == nil {
		t.Error("logo file name format should be enforced by the schema")
	}

	// Owners cannot lift a suspension.
	db.ExecContext(ctx, `UPDATE businesses SET status = 'suspended' WHERE id = $1`, b.ID)
	if err := repo.SetStatus(ctx, b.ID, owner.ID, models.BusinessActive); !errors.Is(err, models.ErrNotFound) {
		t.Errorf("unsuspend by owner: %v", err)
	}
}

func TestBusinessSchemaConstraints(t *testing.T) {
	db := testutil.TestDB(t)
	repo := repository.NewBusinessRepository(db)
	ctx := context.Background()
	owner := createOwner(t, db, "owner@example.com")

	bad := map[string]func(*models.Business){
		"category":    func(b *models.Business) { b.Category = "Bad Category" },
		"currency":    func(b *models.Business) { b.Currency = "usd" },
		"description": func(b *models.Business) { b.Description = strings.Repeat("a", 2001) },
		"timezone":    func(b *models.Business) { b.Timezone = "" },
	}
	for name, mutate := range bad {
		b := newBusiness(owner.ID, "X", "x-"+name, "other")
		mutate(b)
		if err := repo.Create(ctx, b); err == nil {
			t.Errorf("%s: expected constraint violation", name)
		}
	}
}

func TestBusinessDirectorySearch(t *testing.T) {
	db := testutil.TestDB(t)
	repo := repository.NewBusinessRepository(db)
	ctx := context.Background()
	owner := createOwner(t, db, "owner@example.com")

	add := func(name, slug, category string, status models.BusinessStatus) {
		b := newBusiness(owner.ID, name, slug, category)
		b.Status = status
		if err := repo.Create(ctx, b); err != nil {
			t.Fatal(err)
		}
	}
	add("Fresh Cuts", "fresh-cuts", "barbershop", models.BusinessActive)
	add("Sharp Fade", "sharp-fade", "barbershop", models.BusinessActive)
	add("bright smiles", "bright-smiles", "dental", models.BusinessActive)
	add("Closed Cuts", "closed-cuts", "barbershop", models.BusinessInactive)
	add("Banned Cuts", "banned-cuts", "barbershop", models.BusinessSuspended)
	add("100% Natural_Hair", "natural-hair", "hair_salon", models.BusinessActive)

	names := func(list []models.Business) []string {
		out := make([]string, len(list))
		for i, b := range list {
			out[i] = b.Name
		}
		return out
	}
	cases := []struct {
		name  string
		f     models.BusinessFilter
		want  []string
		total int
	}{
		{"all active, ordered case-insensitively", models.BusinessFilter{Limit: 10},
			[]string{"100% Natural_Hair", "bright smiles", "Fresh Cuts", "Sharp Fade"}, 4},
		{"name search is case-insensitive substring", models.BusinessFilter{Query: "CUTS", Limit: 10},
			[]string{"Fresh Cuts"}, 1},
		{"category filter", models.BusinessFilter{Category: "barbershop", Limit: 10},
			[]string{"Fresh Cuts", "Sharp Fade"}, 2},
		{"search and category combined", models.BusinessFilter{Query: "fade", Category: "dental", Limit: 10},
			nil, 0},
		{"percent is literal", models.BusinessFilter{Query: "%", Limit: 10},
			[]string{"100% Natural_Hair"}, 1},
		{"underscore is literal", models.BusinessFilter{Query: "l_h", Limit: 10},
			[]string{"100% Natural_Hair"}, 1},
		{"pagination", models.BusinessFilter{Limit: 2, Offset: 2},
			[]string{"Fresh Cuts", "Sharp Fade"}, 4},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			list, total, err := repo.SearchActive(ctx, c.f)
			if err != nil {
				t.Fatal(err)
			}
			got := names(list)
			if total != c.total || len(got) != len(c.want) {
				t.Fatalf("got %v (total %d), want %v (total %d)", got, total, c.want, c.total)
			}
			for i := range got {
				if got[i] != c.want[i] {
					t.Fatalf("got %v, want %v", got, c.want)
				}
			}
		})
	}
}

func TestServiceRepository(t *testing.T) {
	db := testutil.TestDB(t)
	businesses := repository.NewBusinessRepository(db)
	repo := repository.NewServiceRepository(db)
	ctx := context.Background()
	owner := createOwner(t, db, "owner@example.com")

	a := newBusiness(owner.ID, "A", "a", "barbershop")
	b := newBusiness(owner.ID, "B", "b", "barbershop")
	businesses.Create(ctx, a)
	businesses.Create(ctx, b)

	cut := &models.Service{BusinessID: a.ID, Name: "Haircut", PriceCents: 2500, DurationMinutes: 30, BufferAfterMinutes: 10, IsActive: true}
	if err := repo.Create(ctx, cut); err != nil {
		t.Fatal(err)
	}
	shave := &models.Service{BusinessID: a.ID, Name: "beard trim", PriceCents: 1000, DurationMinutes: 15, IsActive: false}
	if err := repo.Create(ctx, shave); err != nil {
		t.Fatal(err)
	}
	if err := repo.Create(ctx, &models.Service{BusinessID: a.ID, Name: "HAIRCUT", PriceCents: 1, DurationMinutes: 15}); !errors.Is(err, models.ErrDuplicateName) {
		t.Errorf("duplicate name: %v", err)
	}
	// The same name is fine at a different business.
	if err := repo.Create(ctx, &models.Service{BusinessID: b.ID, Name: "Haircut", PriceCents: 1, DurationMinutes: 15, IsActive: true}); err != nil {
		t.Errorf("same name at other business: %v", err)
	}
	for name, s := range map[string]*models.Service{
		"negative price": {BusinessID: a.ID, Name: "x1", PriceCents: -1, DurationMinutes: 30},
		"short duration": {BusinessID: a.ID, Name: "x2", PriceCents: 1, DurationMinutes: 4},
		"long buffer":    {BusinessID: a.ID, Name: "x3", PriceCents: 1, DurationMinutes: 30, BufferBeforeMinutes: 241},
		"empty name":     {BusinessID: a.ID, Name: "", PriceCents: 1, DurationMinutes: 30},
		"no business":    {BusinessID: 999999, Name: "x4", PriceCents: 1, DurationMinutes: 30},
	} {
		if err := repo.Create(ctx, s); err == nil {
			t.Errorf("%s: expected constraint violation", name)
		}
	}

	all, _ := repo.ListByBusiness(ctx, a.ID, false)
	active, _ := repo.ListByBusiness(ctx, a.ID, true)
	if len(all) != 2 || all[0].Name != "beard trim" || len(active) != 1 || active[0].Name != "Haircut" {
		t.Errorf("list all=%+v active=%+v", all, active)
	}

	// Service IDs are always scoped to their business.
	if _, err := repo.Get(ctx, b.ID, cut.ID); !errors.Is(err, models.ErrNotFound) {
		t.Errorf("cross-business get: %v", err)
	}
	if err := repo.SetActive(ctx, b.ID, cut.ID, false); !errors.Is(err, models.ErrNotFound) {
		t.Errorf("cross-business set active: %v", err)
	}
	if err := repo.Delete(ctx, b.ID, cut.ID); !errors.Is(err, models.ErrNotFound) {
		t.Errorf("cross-business delete: %v", err)
	}
	moved := *cut
	moved.BusinessID = b.ID
	if err := repo.Update(ctx, &moved); !errors.Is(err, models.ErrNotFound) {
		t.Errorf("cross-business update: %v", err)
	}

	cut.Name, cut.PriceCents, cut.DurationMinutes = "Haircut & wash", 3000, 45
	if err := repo.Update(ctx, cut); err != nil {
		t.Fatal(err)
	}
	shave.Name = "haircut & WASH"
	if err := repo.Update(ctx, shave); !errors.Is(err, models.ErrDuplicateName) {
		t.Errorf("rename to duplicate: %v", err)
	}
	got, err := repo.Get(ctx, a.ID, cut.ID)
	if err != nil || got.PriceCents != 3000 || got.DurationMinutes != 45 || got.BufferAfterMinutes != 10 {
		t.Errorf("Get after update = %+v, %v", got, err)
	}
	if err := repo.SetActive(ctx, a.ID, shave.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := repo.Delete(ctx, a.ID, cut.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Get(ctx, a.ID, cut.ID); !errors.Is(err, models.ErrNotFound) {
		t.Error("deleted service still present")
	}
	active, _ = repo.ListByBusiness(ctx, a.ID, true)
	if len(active) != 1 || active[0].ID != shave.ID {
		t.Errorf("after activate/delete: %+v", active)
	}

	db.ExecContext(ctx, `DELETE FROM businesses WHERE id = $1`, a.ID)
	if left, _ := repo.ListByBusiness(ctx, a.ID, false); len(left) != 0 {
		t.Error("services should be deleted with their business")
	}
}

func TestBusinessImageRepository(t *testing.T) {
	db := testutil.TestDB(t)
	businesses := repository.NewBusinessRepository(db)
	repo := repository.NewBusinessImageRepository(db)
	ctx := context.Background()
	owner := createOwner(t, db, "owner@example.com")
	a := newBusiness(owner.ID, "A", "a", "spa")
	b := newBusiness(owner.ID, "B", "b", "spa")
	businesses.Create(ctx, a)
	businesses.Create(ctx, b)

	img := &models.BusinessImage{BusinessID: a.ID, Filename: "0123456789abcdef0123456789abcdef.jpg",
		ContentType: "image/jpeg", SizeBytes: 1234, Width: 800, Height: 600, Caption: "Front desk"}
	if err := repo.Create(ctx, img); err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string]models.BusinessImage{
		"duplicate filename": {BusinessID: a.ID, Filename: img.Filename, ContentType: "image/jpeg", SizeBytes: 1},
		"path in filename":   {BusinessID: a.ID, Filename: "../x.jpg", ContentType: "image/jpeg", SizeBytes: 1},
		"svg content type":   {BusinessID: a.ID, Filename: "ffffffffffffffffffffffffffffffff.png", ContentType: "image/svg+xml", SizeBytes: 1},
		"empty file":         {BusinessID: a.ID, Filename: "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee.png", ContentType: "image/png", SizeBytes: 0},
	} {
		if err := repo.Create(ctx, &bad); err == nil {
			t.Errorf("%s: expected constraint violation", name)
		}
	}

	list, err := repo.ListByBusiness(ctx, a.ID)
	if err != nil || len(list) != 1 || list[0].Caption != "Front desk" || list[0].Width != 800 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if n, _ := repo.CountByBusiness(ctx, a.ID); n != 1 {
		t.Errorf("count = %d", n)
	}
	if _, err := repo.Delete(ctx, b.ID, img.ID); !errors.Is(err, models.ErrNotFound) {
		t.Errorf("cross-business delete: %v", err)
	}
	name, err := repo.Delete(ctx, a.ID, img.ID)
	if err != nil || name != img.Filename {
		t.Errorf("Delete = %q, %v", name, err)
	}
	if n, _ := repo.CountByBusiness(ctx, a.ID); n != 0 {
		t.Errorf("count after delete = %d", n)
	}
}
