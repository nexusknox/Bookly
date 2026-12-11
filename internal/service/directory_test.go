package service_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/nexusknox/bookly/internal/models"
	"github.com/nexusknox/bookly/internal/service"
	"github.com/nexusknox/bookly/internal/testutil"
)

func newDirectory(t *testing.T) (*service.DirectoryService, *testutil.MemoryStore) {
	t.Helper()
	store := testutil.NewMemoryStore()
	return service.NewDirectoryService(store.Businesses(), store.Services(), store.Images()), store
}

func addBiz(store *testutil.MemoryStore, name, slug, category string, status models.BusinessStatus) models.Business {
	return store.Businesses().Add(models.Business{OwnerID: 1, Name: name, Slug: slug, Category: category, Status: status})
}

func businessNames(list []models.Business) string {
	names := make([]string, len(list))
	for i, b := range list {
		names[i] = b.Name
	}
	return strings.Join(names, ",")
}

func TestDirectorySearchAndFilter(t *testing.T) {
	dir, store := newDirectory(t)
	addBiz(store, "Fresh Cuts", "fresh-cuts", "barbershop", models.BusinessActive)
	addBiz(store, "Sharp Fade", "sharp-fade", "barbershop", models.BusinessActive)
	addBiz(store, "Bright Smiles", "bright-smiles", "dental", models.BusinessActive)
	addBiz(store, "Hidden Cuts", "hidden-cuts", "barbershop", models.BusinessInactive)
	addBiz(store, "Banned Cuts", "banned-cuts", "barbershop", models.BusinessSuspended)

	cases := []struct {
		name string
		q    service.DirectoryQuery
		want string
	}{
		{"everything active", service.DirectoryQuery{}, "Bright Smiles,Fresh Cuts,Sharp Fade"},
		{"search by name", service.DirectoryQuery{Query: "  cuts "}, "Fresh Cuts"},
		{"search collapses whitespace", service.DirectoryQuery{Query: "fresh    cuts"}, "Fresh Cuts"},
		{"filter by category", service.DirectoryQuery{Category: "barbershop"}, "Fresh Cuts,Sharp Fade"},
		{"search within category", service.DirectoryQuery{Query: "smiles", Category: "barbershop"}, ""},
		{"unknown category is ignored", service.DirectoryQuery{Category: "'; DROP TABLE businesses; --"}, "Bright Smiles,Fresh Cuts,Sharp Fade"},
		{"no match", service.DirectoryQuery{Query: "yoga"}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			page, err := dir.Search(context.Background(), c.q)
			if err != nil {
				t.Fatal(err)
			}
			if got := businessNames(page.Businesses); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}

	page, _ := dir.Search(context.Background(), service.DirectoryQuery{Category: "casino"})
	if page.Category != "" {
		t.Errorf("invalid category echoed back: %q", page.Category)
	}
	long, _ := dir.Search(context.Background(), service.DirectoryQuery{Query: strings.Repeat("é", 500)})
	if len([]rune(long.Query)) != 100 {
		t.Errorf("query not truncated: %d runes", len([]rune(long.Query)))
	}
}

func TestDirectoryPagination(t *testing.T) {
	dir, store := newDirectory(t)
	total := service.DirectoryPageSize*2 + 3
	for i := 0; i < total; i++ {
		addBiz(store, fmt.Sprintf("Biz %02d", i), fmt.Sprintf("biz-%02d", i), "spa", models.BusinessActive)
	}
	ctx := context.Background()

	first, _ := dir.Search(ctx, service.DirectoryQuery{Page: 0})
	if first.Page != 1 || first.TotalPages != 3 || first.Total != total || len(first.Businesses) != service.DirectoryPageSize {
		t.Errorf("first page: page=%d pages=%d total=%d len=%d", first.Page, first.TotalPages, first.Total, len(first.Businesses))
	}
	if first.HasPrev() || !first.HasNext() || first.NextPage() != 2 {
		t.Error("first page navigation")
	}
	last, _ := dir.Search(ctx, service.DirectoryQuery{Page: 3})
	if len(last.Businesses) != 3 || last.HasNext() || !last.HasPrev() || last.PrevPage() != 2 {
		t.Errorf("last page: %d results", len(last.Businesses))
	}
	beyond, _ := dir.Search(ctx, service.DirectoryQuery{Page: 99})
	if len(beyond.Businesses) != 0 || beyond.Total != total {
		t.Error("page beyond the end should be empty but keep the total")
	}
}

func TestDirectoryProfile(t *testing.T) {
	dir, store := newDirectory(t)
	ctx := context.Background()
	b := addBiz(store, "Fresh Cuts", "fresh-cuts", "barbershop", models.BusinessActive)
	addBiz(store, "Hidden", "hidden", "barbershop", models.BusinessInactive)
	addBiz(store, "Banned", "banned", "barbershop", models.BusinessSuspended)

	services := store.Services()
	services.Create(ctx, &models.Service{BusinessID: b.ID, Name: "Haircut", PriceCents: 2500, DurationMinutes: 30, IsActive: true})
	services.Create(ctx, &models.Service{BusinessID: b.ID, Name: "Retired", PriceCents: 100, DurationMinutes: 30, IsActive: false})
	store.Images().Create(ctx, &models.BusinessImage{BusinessID: b.ID, Filename: "a.png"})

	p, err := dir.Profile(ctx, "fresh-cuts")
	if err != nil {
		t.Fatal(err)
	}
	if p.Business.ID != b.ID || len(p.Services) != 1 || p.Services[0].Name != "Haircut" || len(p.Images) != 1 {
		t.Errorf("profile = %+v", p)
	}

	for _, slug := range []string{"hidden", "banned", "nope", "", "Fresh-Cuts", "../etc", strings.Repeat("a", 61)} {
		if _, err := dir.Profile(ctx, slug); !errors.Is(err, models.ErrNotFound) {
			t.Errorf("Profile(%q) = %v, want ErrNotFound", slug, err)
		}
	}
}
