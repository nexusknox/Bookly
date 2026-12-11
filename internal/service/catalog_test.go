package service_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/nexusknox/bookly/internal/models"
	"github.com/nexusknox/bookly/internal/service"
	"github.com/nexusknox/bookly/internal/testutil"
)

type catalogFixture struct {
	svc      *service.CatalogService
	services *testutil.MemoryServices
	mine     models.Business
	theirs   models.Business
}

const (
	ownerID = 1
	otherID = 2
)

func newCatalogFixture(t *testing.T) catalogFixture {
	t.Helper()
	store := testutil.NewMemoryStore()
	biz := store.Businesses()
	mine := biz.Add(models.Business{OwnerID: ownerID, Name: "Mine", Slug: "mine", Status: models.BusinessActive})
	theirs := biz.Add(models.Business{OwnerID: otherID, Name: "Theirs", Slug: "theirs", Status: models.BusinessActive})
	return catalogFixture{
		svc:      service.NewCatalogService(biz, store.Services()),
		services: store.Services(),
		mine:     mine,
		theirs:   theirs,
	}
}

func validService() service.ServiceInput {
	return service.ServiceInput{
		Name:                " Haircut ",
		Description:         "Wash, cut and style",
		Price:               "25.50",
		DurationMinutes:     "45",
		BufferBeforeMinutes: "",
		BufferAfterMinutes:  "10",
		Active:              true,
	}
}

func TestCreateService(t *testing.T) {
	f := newCatalogFixture(t)
	svc, err := f.svc.Create(context.Background(), ownerID, f.mine.ID, validService())
	if err != nil {
		t.Fatal(err)
	}
	want := models.Service{ID: svc.ID, BusinessID: f.mine.ID, Name: "Haircut", Description: "Wash, cut and style",
		PriceCents: 2550, DurationMinutes: 45, BufferBeforeMinutes: 0, BufferAfterMinutes: 10, IsActive: true}
	svc.CreatedAt, svc.UpdatedAt = want.CreatedAt, want.UpdatedAt
	if *svc != want {
		t.Errorf("got %+v\nwant %+v", *svc, want)
	}

	dup := validService()
	dup.Name = "HAIRCUT"
	if _, err := f.svc.Create(context.Background(), ownerID, f.mine.ID, dup); fieldErrors(t, err)["name"] == "" {
		t.Errorf("duplicate name: %v", err)
	}
}

func TestServiceValidation(t *testing.T) {
	f := newCatalogFixture(t)
	cases := []struct {
		field  string
		mutate func(*service.ServiceInput)
	}{
		{"name", func(in *service.ServiceInput) { in.Name = "  " }},
		{"name", func(in *service.ServiceInput) { in.Name = strings.Repeat("x", 121) }},
		{"description", func(in *service.ServiceInput) { in.Description = strings.Repeat("x", 2001) }},
		{"price", func(in *service.ServiceInput) { in.Price = "" }},
		{"price", func(in *service.ServiceInput) { in.Price = "-5" }},
		{"price", func(in *service.ServiceInput) { in.Price = "12.345" }},
		{"price", func(in *service.ServiceInput) { in.Price = "1000001" }},
		{"duration_minutes", func(in *service.ServiceInput) { in.DurationMinutes = "" }},
		{"duration_minutes", func(in *service.ServiceInput) { in.DurationMinutes = "4" }},
		{"duration_minutes", func(in *service.ServiceInput) { in.DurationMinutes = "721" }},
		{"duration_minutes", func(in *service.ServiceInput) { in.DurationMinutes = "1.5" }},
		{"buffer_before_minutes", func(in *service.ServiceInput) { in.BufferBeforeMinutes = "-1" }},
		{"buffer_after_minutes", func(in *service.ServiceInput) { in.BufferAfterMinutes = "241" }},
		{"buffer_after_minutes", func(in *service.ServiceInput) { in.BufferAfterMinutes = "ten" }},
	}
	for _, c := range cases {
		in := validService()
		c.mutate(&in)
		_, err := f.svc.Create(context.Background(), ownerID, f.mine.ID, in)
		if fieldErrors(t, err)[c.field] == "" {
			t.Errorf("%s: expected error for %+v", c.field, in)
		}
	}
	// Free services and zero buffers are allowed.
	in := validService()
	in.Name, in.Price, in.BufferAfterMinutes = "Consultation", "0", "0"
	if _, err := f.svc.Create(context.Background(), ownerID, f.mine.ID, in); err != nil {
		t.Errorf("free service: %v", err)
	}
}

func TestUpdateService(t *testing.T) {
	f := newCatalogFixture(t)
	ctx := context.Background()
	svc, _ := f.svc.Create(ctx, ownerID, f.mine.ID, validService())

	in := service.InputFromService(svc)
	if in.Price != "25.50" || in.DurationMinutes != "45" || in.BufferBeforeMinutes != "0" {
		t.Errorf("InputFromService = %+v", in)
	}
	in.Price, in.DurationMinutes, in.BufferBeforeMinutes = "30", "60", "15"
	updated, err := f.svc.Update(ctx, ownerID, f.mine.ID, svc.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	if updated.PriceCents != 3000 || updated.DurationMinutes != 60 || updated.BufferBeforeMinutes != 15 {
		t.Errorf("updated = %+v", updated)
	}
	_, got, err := f.svc.Get(ctx, ownerID, f.mine.ID, svc.ID)
	if err != nil || got.PriceCents != 3000 {
		t.Errorf("Get after update = %+v, %v", got, err)
	}
}

func TestActivateDeactivateAndDeleteService(t *testing.T) {
	f := newCatalogFixture(t)
	ctx := context.Background()
	svc, _ := f.svc.Create(ctx, ownerID, f.mine.ID, validService())

	if err := f.svc.SetActive(ctx, ownerID, f.mine.ID, svc.ID, false); err != nil {
		t.Fatal(err)
	}
	if active, _ := f.services.ListByBusiness(ctx, f.mine.ID, true); len(active) != 0 {
		t.Error("deactivated service still listed as active")
	}
	if all, _ := f.services.ListByBusiness(ctx, f.mine.ID, false); len(all) != 1 {
		t.Error("deactivated service should be kept")
	}
	if err := f.svc.SetActive(ctx, ownerID, f.mine.ID, svc.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Delete(ctx, ownerID, f.mine.ID, svc.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.svc.Get(ctx, ownerID, f.mine.ID, svc.ID); !errors.Is(err, models.ErrNotFound) {
		t.Errorf("deleted service: %v", err)
	}
}

func TestServiceOwnershipIsEnforced(t *testing.T) {
	f := newCatalogFixture(t)
	ctx := context.Background()
	mineSvc, _ := f.svc.Create(ctx, ownerID, f.mine.ID, validService())
	theirSvc, _ := f.svc.Create(ctx, otherID, f.theirs.ID, validService())

	attempts := map[string]func() error{
		// Another owner addressing my business directly.
		"create on foreign business": func() error { _, err := f.svc.Create(ctx, otherID, f.mine.ID, validService()); return err },
		"get foreign service":        func() error { _, _, err := f.svc.Get(ctx, otherID, f.mine.ID, mineSvc.ID); return err },
		"update foreign service": func() error {
			_, err := f.svc.Update(ctx, otherID, f.mine.ID, mineSvc.ID, validService())
			return err
		},
		"deactivate foreign service": func() error { return f.svc.SetActive(ctx, otherID, f.mine.ID, mineSvc.ID, false) },
		"delete foreign service":     func() error { return f.svc.Delete(ctx, otherID, f.mine.ID, mineSvc.ID) },
		// Another owner using their own business ID with my service ID.
		"update via own business": func() error {
			_, err := f.svc.Update(ctx, otherID, f.theirs.ID, mineSvc.ID, validService())
			return err
		},
		"delete via own business": func() error { return f.svc.Delete(ctx, otherID, f.theirs.ID, mineSvc.ID) },
		// Me using my business ID with their service ID.
		"get their service via my business": func() error { _, _, err := f.svc.Get(ctx, ownerID, f.mine.ID, theirSvc.ID); return err },
		"missing business":                  func() error { _, err := f.svc.Create(ctx, ownerID, 999, validService()); return err },
	}
	for name, attempt := range attempts {
		if err := attempt(); !errors.Is(err, models.ErrNotFound) {
			t.Errorf("%s: got %v, want ErrNotFound", name, err)
		}
	}

	_, got, err := f.svc.Get(ctx, ownerID, f.mine.ID, mineSvc.ID)
	if err != nil || !got.IsActive || got.PriceCents != 2550 {
		t.Errorf("my service was modified: %+v, %v", got, err)
	}
	if list, _ := f.services.ListByBusiness(ctx, f.mine.ID, false); len(list) != 1 {
		t.Errorf("my business has %d services, want 1", len(list))
	}
}
