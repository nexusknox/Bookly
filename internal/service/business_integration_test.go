package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/nexusknox/bookly/internal/models"
	"github.com/nexusknox/bookly/internal/repository"
	"github.com/nexusknox/bookly/internal/service"
	"github.com/nexusknox/bookly/internal/storage"
	"github.com/nexusknox/bookly/internal/testutil"
)

// Compile-time checks that the PostgreSQL repositories satisfy the
// service interfaces.
var (
	_ service.BusinessStore      = (*repository.BusinessRepository)(nil)
	_ service.DirectoryStore     = (*repository.BusinessRepository)(nil)
	_ service.ServiceStore       = (*repository.ServiceRepository)(nil)
	_ service.BusinessImageStore = (*repository.BusinessImageRepository)(nil)
)

// TestBusinessManagementWithPostgres runs the owner and customer flows
// against the real repositories.
func TestBusinessManagementWithPostgres(t *testing.T) {
	db := testutil.TestDB(t)
	ctx := context.Background()
	users := repository.NewUserRepository(db)
	businesses := repository.NewBusinessRepository(db)
	services := repository.NewServiceRepository(db)
	images := repository.NewBusinessImageRepository(db)
	files, err := storage.NewImageDir(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	bizSvc := service.NewBusinessService(businesses, services, images, files, testutil.DiscardLogger())
	catalog := service.NewCatalogService(businesses, services)
	directory := service.NewDirectoryService(businesses, services, images)

	owner := &models.User{Email: "owner@example.com", FullName: "Owner", PasswordHash: "x", Role: models.RoleBusinessOwner, Status: models.UserActive}
	other := &models.User{Email: "other@example.com", FullName: "Other", PasswordHash: "x", Role: models.RoleBusinessOwner, Status: models.UserActive}
	users.Create(ctx, owner)
	users.Create(ctx, other)

	b, err := bizSvc.Create(ctx, owner, validBusiness())
	if err != nil {
		t.Fatal(err)
	}
	dup, err := bizSvc.Create(ctx, other, validBusiness())
	if err != nil || dup.Slug != "fresh-cuts-2" {
		t.Fatalf("slug collision handling: %+v %v", dup, err)
	}
	if _, err := bizSvc.AddImage(ctx, owner.ID, b.ID, pngUpload(t), "Front"); err != nil {
		t.Fatal(err)
	}
	if err := bizSvc.SetLogo(ctx, owner.ID, b.ID, pngUpload(t)); err != nil {
		t.Fatal(err)
	}

	cut, err := catalog.Create(ctx, owner.ID, b.ID, validService())
	if err != nil {
		t.Fatal(err)
	}
	retired := validService()
	retired.Name, retired.Active = "Retired", false
	if _, err := catalog.Create(ctx, owner.ID, b.ID, retired); err != nil {
		t.Fatal(err)
	}
	dupName := validService()
	dupName.Name = "haircut"
	if _, err := catalog.Create(ctx, owner.ID, b.ID, dupName); fieldErrors(t, err)["name"] == "" {
		t.Errorf("duplicate service name: %v", err)
	}
	if _, err := catalog.Update(ctx, other.ID, dup.ID, cut.ID, validService()); !errors.Is(err, models.ErrNotFound) {
		t.Errorf("cross-owner update: %v", err)
	}

	p, err := directory.Profile(ctx, "fresh-cuts")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Services) != 1 || p.Services[0].PriceCents != 2550 || len(p.Images) != 1 || p.Business.LogoFilename == "" {
		t.Errorf("profile = %+v", p)
	}

	page, err := directory.Search(ctx, service.DirectoryQuery{Query: "fresh", Category: "barbershop"})
	if err != nil || page.Total != 2 {
		t.Fatalf("search = %+v, %v", page, err)
	}

	if err := bizSvc.SetActive(ctx, owner.ID, b.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := directory.Profile(ctx, "fresh-cuts"); !errors.Is(err, models.ErrNotFound) {
		t.Errorf("inactive business profile: %v", err)
	}
	page, _ = directory.Search(ctx, service.DirectoryQuery{Query: "fresh"})
	if page.Total != 1 || page.Businesses[0].ID != dup.ID {
		t.Errorf("inactive business still listed: %+v", page.Businesses)
	}
}
