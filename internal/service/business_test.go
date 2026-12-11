package service_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nexusknox/bookly/internal/models"
	"github.com/nexusknox/bookly/internal/service"
	"github.com/nexusknox/bookly/internal/storage"
	"github.com/nexusknox/bookly/internal/testutil"
)

// Compile-time checks that the in-memory fakes satisfy the service interfaces.
var (
	_ service.BusinessStore      = (*testutil.MemoryBusinesses)(nil)
	_ service.DirectoryStore     = (*testutil.MemoryBusinesses)(nil)
	_ service.ServiceStore       = (*testutil.MemoryServices)(nil)
	_ service.BusinessImageStore = (*testutil.MemoryImages)(nil)
)

type bizFixture struct {
	svc    *service.BusinessService
	store  *testutil.MemoryStore
	files  *storage.ImageDir
	owner  *models.User
	other  *models.User
	images *testutil.MemoryImages
}

func newBizFixture(t *testing.T) bizFixture {
	t.Helper()
	store := testutil.NewMemoryStore()
	files, err := storage.NewImageDir(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	owner := &models.User{Email: "owner@example.com", Role: models.RoleBusinessOwner}
	other := &models.User{Email: "other@example.com", Role: models.RoleBusinessOwner}
	store.Create(ctx, owner)
	store.Create(ctx, other)
	images := store.Images()
	svc := service.NewBusinessService(store.Businesses(), store.Services(), images, files, testutil.DiscardLogger())
	return bizFixture{svc: svc, store: store, files: files, owner: owner, other: other, images: images}
}

func validBusiness() service.BusinessInput {
	return service.BusinessInput{
		Name:     "  Fresh Cuts  ",
		Category: "barbershop",
		Email:    "Hello@FreshCuts.example",
		Phone:    "+254 712 345 678",
		Website:  "https://freshcuts.example",
		City:     "Nairobi",
		Country:  "Kenya",
		Timezone: "Africa/Nairobi",
		Currency: "kes",
	}
}

func (f bizFixture) create(t *testing.T, owner *models.User) *models.Business {
	t.Helper()
	b, err := f.svc.Create(context.Background(), owner, validBusiness())
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func pngUpload(t *testing.T) *bytes.Reader {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(buf.Bytes())
}

func storedFiles(t *testing.T, dir *storage.ImageDir) []string {
	t.Helper()
	entries, _ := os.ReadDir(dir.Dir())
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func TestCreateBusiness(t *testing.T) {
	f := newBizFixture(t)
	b := f.create(t, f.owner)
	if b.ID == 0 || b.OwnerID != f.owner.ID || b.Status != models.BusinessActive {
		t.Errorf("unexpected business: %+v", b)
	}
	if b.Name != "Fresh Cuts" || b.Slug != "fresh-cuts" || b.Email != "hello@freshcuts.example" || b.Currency != "KES" {
		t.Errorf("input not normalised: %+v", b)
	}

	// Same name again: the slug gets a numeric suffix.
	second, err := f.svc.Create(context.Background(), f.other, validBusiness())
	if err != nil || second.Slug != "fresh-cuts-2" {
		t.Errorf("second slug = %q, %v", second.Slug, err)
	}

	// Names without ASCII letters still get a usable slug.
	in := validBusiness()
	in.Name = "東京"
	b3, err := f.svc.Create(context.Background(), f.owner, in)
	if err != nil || b3.Slug != "business" {
		t.Errorf("fallback slug = %+v, %v", b3, err)
	}
}

func TestCreateBusinessRequiresOwnerRole(t *testing.T) {
	f := newBizFixture(t)
	for _, u := range []*models.User{nil, {ID: 99, Role: models.RoleCustomer}, {ID: 98, Role: models.RoleAdmin}} {
		if _, err := f.svc.Create(context.Background(), u, validBusiness()); !errors.Is(err, service.ErrNotBusinessOwner) {
			t.Errorf("role %v: got %v", u, err)
		}
	}
}

func TestBusinessValidation(t *testing.T) {
	f := newBizFixture(t)
	cases := map[string]func(*service.BusinessInput){
		"name":        func(in *service.BusinessInput) { in.Name = " " },
		"category":    func(in *service.BusinessInput) { in.Category = "casino" },
		"description": func(in *service.BusinessInput) { in.Description = strings.Repeat("x", 2001) },
		"email":       func(in *service.BusinessInput) { in.Email = "not-an-email" },
		"phone":       func(in *service.BusinessInput) { in.Phone = "call me" },
		"website":     func(in *service.BusinessInput) { in.Website = "javascript:alert(1)" },
		"address":     func(in *service.BusinessInput) { in.Address = strings.Repeat("x", 201) },
		"city":        func(in *service.BusinessInput) { in.City = strings.Repeat("x", 101) },
		"postal_code": func(in *service.BusinessInput) { in.PostalCode = strings.Repeat("9", 21) },
		"timezone":    func(in *service.BusinessInput) { in.Timezone = "Mars/Base" },
		"currency":    func(in *service.BusinessInput) { in.Currency = "BTC" },
	}
	for field, mutate := range cases {
		t.Run(field, func(t *testing.T) {
			in := validBusiness()
			mutate(&in)
			_, err := f.svc.Create(context.Background(), f.owner, in)
			if fieldErrors(t, err)[field] == "" {
				t.Errorf("expected error on %s, got %v", field, err)
			}
		})
	}
	// Optional contact fields may be empty.
	in := validBusiness()
	in.Email, in.Phone, in.Website = "", "", ""
	if _, err := f.svc.Create(context.Background(), f.owner, in); err != nil {
		t.Errorf("optional fields: %v", err)
	}
}

func TestUpdateBusiness(t *testing.T) {
	f := newBizFixture(t)
	b := f.create(t, f.owner)
	in := validBusiness()
	in.Name, in.City, in.Description = "Fresh Cuts Downtown", "Mombasa", "Line one\r\nLine two"
	got, err := f.svc.Update(context.Background(), f.owner.ID, b.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Fresh Cuts Downtown" || got.City != "Mombasa" || got.Slug != "fresh-cuts" || got.Description != "Line one\nLine two" {
		t.Errorf("update: %+v", got)
	}
	in.Website = "ftp://nope"
	if _, err := f.svc.Update(context.Background(), f.owner.ID, b.ID, in); fieldErrors(t, err)["website"] == "" {
		t.Error("update should validate input")
	}
}

func TestOwnersCannotTouchOtherOwnersBusinesses(t *testing.T) {
	f := newBizFixture(t)
	ctx := context.Background()
	b := f.create(t, f.owner)
	if err := f.svc.SetLogo(ctx, f.owner.ID, b.ID, pngUpload(t)); err != nil {
		t.Fatal(err)
	}
	img, err := f.svc.AddImage(ctx, f.owner.ID, b.ID, pngUpload(t), "Chair")
	if err != nil {
		t.Fatal(err)
	}
	before, _ := f.store.Businesses().GetByID(ctx, b.ID)
	filesBefore := len(storedFiles(t, f.files))

	intruder := f.other.ID
	in := validBusiness()
	in.Name = "Hijacked"
	checks := map[string]error{
		"Get":         func() error { _, err := f.svc.Get(ctx, intruder, b.ID); return err }(),
		"Manage":      func() error { _, err := f.svc.Manage(ctx, intruder, b.ID); return err }(),
		"Update":      func() error { _, err := f.svc.Update(ctx, intruder, b.ID, in); return err }(),
		"SetActive":   f.svc.SetActive(ctx, intruder, b.ID, false),
		"SetLogo":     f.svc.SetLogo(ctx, intruder, b.ID, pngUpload(t)),
		"RemoveLogo":  f.svc.RemoveLogo(ctx, intruder, b.ID),
		"AddImage":    func() error { _, err := f.svc.AddImage(ctx, intruder, b.ID, pngUpload(t), ""); return err }(),
		"DeleteImage": f.svc.DeleteImage(ctx, intruder, b.ID, img.ID),
	}
	for op, err := range checks {
		if !errors.Is(err, models.ErrNotFound) {
			t.Errorf("%s by another owner: got %v, want ErrNotFound", op, err)
		}
	}

	after, _ := f.store.Businesses().GetByID(ctx, b.ID)
	if after.Name != before.Name || after.Status != before.Status || after.LogoFilename != before.LogoFilename {
		t.Errorf("business changed by another owner: %+v", after)
	}
	if n, _ := f.images.CountByBusiness(ctx, b.ID); n != 1 {
		t.Errorf("image count = %d", n)
	}
	if got := len(storedFiles(t, f.files)); got != filesBefore {
		t.Errorf("files on disk changed from %d to %d", filesBefore, got)
	}

	// The owner's list never includes other owners' businesses.
	if list, _ := f.svc.ListForOwner(ctx, intruder); len(list) != 0 {
		t.Errorf("other owner sees %d businesses", len(list))
	}
}

func TestSetActive(t *testing.T) {
	f := newBizFixture(t)
	ctx := context.Background()
	b := f.create(t, f.owner)

	if err := f.svc.SetActive(ctx, f.owner.ID, b.ID, false); err != nil {
		t.Fatal(err)
	}
	got, _ := f.svc.Get(ctx, f.owner.ID, b.ID)
	if got.Status != models.BusinessInactive {
		t.Errorf("status = %s", got.Status)
	}
	if err := f.svc.SetActive(ctx, f.owner.ID, b.ID, true); err != nil {
		t.Fatal(err)
	}
	got, _ = f.svc.Get(ctx, f.owner.ID, b.ID)
	if got.Status != models.BusinessActive {
		t.Errorf("status = %s", got.Status)
	}
	if err := f.svc.SetActive(ctx, f.owner.ID, 424242, true); !errors.Is(err, models.ErrNotFound) {
		t.Errorf("missing business: %v", err)
	}
}

func TestSuspendedBusinessCannotBeReactivatedByOwner(t *testing.T) {
	f := newBizFixture(t)
	ctx := context.Background()
	b := f.store.Businesses().Add(models.Business{OwnerID: f.owner.ID, Name: "Banned", Slug: "banned", Status: models.BusinessSuspended})
	if err := f.svc.SetActive(ctx, f.owner.ID, b.ID, true); !errors.Is(err, service.ErrBusinessSuspended) {
		t.Errorf("got %v", err)
	}
	got, _ := f.svc.Get(ctx, f.owner.ID, b.ID)
	if got.Status != models.BusinessSuspended {
		t.Errorf("status = %s", got.Status)
	}
}

func TestLogoUploadReplaceAndRemove(t *testing.T) {
	f := newBizFixture(t)
	ctx := context.Background()
	b := f.create(t, f.owner)

	if err := f.svc.SetLogo(ctx, f.owner.ID, b.ID, pngUpload(t)); err != nil {
		t.Fatal(err)
	}
	first, _ := f.svc.Get(ctx, f.owner.ID, b.ID)
	if !storage.ValidName(first.LogoFilename) {
		t.Fatalf("logo = %q", first.LogoFilename)
	}

	if err := f.svc.SetLogo(ctx, f.owner.ID, b.ID, pngUpload(t)); err != nil {
		t.Fatal(err)
	}
	second, _ := f.svc.Get(ctx, f.owner.ID, b.ID)
	if second.LogoFilename == first.LogoFilename {
		t.Error("logo not replaced")
	}
	if files := storedFiles(t, f.files); len(files) != 1 || files[0] != second.LogoFilename {
		t.Errorf("old logo file not deleted: %v", files)
	}

	err := f.svc.SetLogo(ctx, f.owner.ID, b.ID, strings.NewReader("<svg onload=alert(1)>"))
	if fieldErrors(t, err)["logo"] == "" {
		t.Errorf("non-image logo: %v", err)
	}

	if err := f.svc.RemoveLogo(ctx, f.owner.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	removed, _ := f.svc.Get(ctx, f.owner.ID, b.ID)
	if removed.LogoFilename != "" || len(storedFiles(t, f.files)) != 0 {
		t.Error("logo not removed")
	}
	if err := f.svc.RemoveLogo(ctx, f.owner.ID, b.ID); err != nil {
		t.Errorf("removing a missing logo should be a no-op: %v", err)
	}
}

func TestGalleryImages(t *testing.T) {
	f := newBizFixture(t)
	ctx := context.Background()
	b := f.create(t, f.owner)
	other := f.create(t, f.other)

	img, err := f.svc.AddImage(ctx, f.owner.ID, b.ID, pngUpload(t), "  Our chairs ")
	if err != nil {
		t.Fatal(err)
	}
	if img.Caption != "Our chairs" || img.ContentType != "image/png" || img.Width != 8 {
		t.Errorf("image = %+v", img)
	}
	if _, err := f.svc.AddImage(ctx, f.owner.ID, b.ID, pngUpload(t), strings.Repeat("x", 201)); fieldErrors(t, err)["caption"] == "" {
		t.Error("long caption should be rejected")
	}
	if _, err := f.svc.AddImage(ctx, f.owner.ID, b.ID, strings.NewReader(""), ""); fieldErrors(t, err)["image"] == "" {
		t.Error("empty upload should be rejected")
	}

	// An image ID from one business cannot be deleted through another,
	// even by that other business's own owner.
	if err := f.svc.DeleteImage(ctx, f.other.ID, other.ID, img.ID); !errors.Is(err, models.ErrNotFound) {
		t.Errorf("cross-business delete: %v", err)
	}

	m, err := f.svc.Manage(ctx, f.owner.ID, b.ID)
	if err != nil || len(m.Images) != 1 || !m.CanAddImages() {
		t.Fatalf("manage = %+v, %v", m, err)
	}

	if err := f.svc.DeleteImage(ctx, f.owner.ID, b.ID, img.ID); err != nil {
		t.Fatal(err)
	}
	if files := storedFiles(t, f.files); len(files) != 0 {
		t.Errorf("image file not deleted: %v", files)
	}
	if _, err := os.Stat(filepath.Join(f.files.Dir(), img.Filename)); !os.IsNotExist(err) {
		t.Error("file still exists")
	}
}

func TestGalleryLimit(t *testing.T) {
	f := newBizFixture(t)
	ctx := context.Background()
	b := f.create(t, f.owner)
	for i := 0; i < service.MaxBusinessImages; i++ {
		if _, err := f.svc.AddImage(ctx, f.owner.ID, b.ID, pngUpload(t), ""); err != nil {
			t.Fatal(err)
		}
	}
	_, err := f.svc.AddImage(ctx, f.owner.ID, b.ID, pngUpload(t), "")
	if fieldErrors(t, err)["image"] == "" {
		t.Errorf("limit not enforced: %v", err)
	}
	if got := len(storedFiles(t, f.files)); got != service.MaxBusinessImages {
		t.Errorf("%d files stored", got)
	}
}

type failingImages struct{ *testutil.MemoryImages }

func (failingImages) Create(context.Context, *models.BusinessImage) error {
	return errors.New("database down")
}

func TestFailedImageInsertRemovesFile(t *testing.T) {
	f := newBizFixture(t)
	b := f.create(t, f.owner)
	svc := service.NewBusinessService(f.store.Businesses(), f.store.Services(), failingImages{f.images}, f.files, testutil.DiscardLogger())
	if _, err := svc.AddImage(context.Background(), f.owner.ID, b.ID, pngUpload(t), ""); err == nil {
		t.Fatal("expected error")
	}
	if files := storedFiles(t, f.files); len(files) != 0 {
		t.Errorf("orphaned files: %v", files)
	}
}
