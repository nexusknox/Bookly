package handlers_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/nexusknox/bookly/internal/models"
)

func seedDirectory(t *testing.T, a *app) {
	t.Helper()
	ctx := context.Background()
	add := func(name, slug, category string, status models.BusinessStatus) models.Business {
		return a.store.Businesses().Add(models.Business{OwnerID: 1, Name: name, Slug: slug, Category: category,
			Status: status, Currency: "USD", Timezone: "UTC", City: "Nairobi"})
	}
	fresh := add("Fresh Cuts", "fresh-cuts", "barbershop", models.BusinessActive)
	add("Sharp Fade", "sharp-fade", "barbershop", models.BusinessActive)
	add("Bright Smiles Dental", "bright-smiles", "dental", models.BusinessActive)
	add("Hidden Barber", "hidden-barber", "barbershop", models.BusinessInactive)
	add("Suspended Barber", "suspended-barber", "barbershop", models.BusinessSuspended)

	services := a.store.Services()
	services.Create(ctx, &models.Service{BusinessID: fresh.ID, Name: "Skin fade", PriceCents: 2550, DurationMinutes: 40, IsActive: true})
	services.Create(ctx, &models.Service{BusinessID: fresh.ID, Name: "Retired service", PriceCents: 100, DurationMinutes: 30, IsActive: false})
}

func TestDirectorySearchAndFilter(t *testing.T) {
	a := newApp(t)
	seedDirectory(t, a)
	c := a.client(t)

	cases := []struct {
		query   string
		include []string
		exclude []string
	}{
		{"", []string{"Fresh Cuts", "Sharp Fade", "Bright Smiles Dental"}, []string{"Hidden Barber", "Suspended Barber"}},
		{"?q=fresh", []string{"Fresh Cuts"}, []string{"Sharp Fade", "Bright Smiles Dental"}},
		{"?q=FADE", []string{"Sharp Fade"}, []string{"Fresh Cuts"}},
		{"?category=dental", []string{"Bright Smiles Dental"}, []string{"Fresh Cuts", "Sharp Fade"}},
		{"?category=barbershop&q=sharp", []string{"Sharp Fade"}, []string{"Fresh Cuts", "Bright Smiles Dental"}},
		{"?q=barber", nil, []string{"Hidden Barber", "Suspended Barber"}},
		{"?q=%25", nil, []string{"Fresh Cuts"}},
	}
	for _, tc := range cases {
		resp := get(t, c, a.server.URL+"/businesses"+tc.query)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: status %d", tc.query, resp.StatusCode)
		}
		html := body(t, resp)
		for _, name := range tc.include {
			if !strings.Contains(html, name) {
				t.Errorf("%q: missing %s", tc.query, name)
			}
		}
		for _, name := range tc.exclude {
			if strings.Contains(html, name) {
				t.Errorf("%q: should not list %s", tc.query, name)
			}
		}
	}

	empty := body(t, get(t, c, a.server.URL+"/businesses?q=yoga"))
	if !strings.Contains(empty, "No businesses match") {
		t.Error("empty state not shown")
	}
	xss := body(t, get(t, c, a.server.URL+"/businesses?q=%3Cscript%3Ealert(1)%3C/script%3E"))
	if strings.Contains(xss, "<script>alert(1)</script>") {
		t.Error("search query not escaped")
	}
}

func TestDirectoryPaginationLinks(t *testing.T) {
	a := newApp(t)
	for i := 0; i < 15; i++ {
		a.store.Businesses().Add(models.Business{OwnerID: 1, Name: fmt.Sprintf("Spa %02d", i), Slug: fmt.Sprintf("spa-%02d", i),
			Category: "spa", Status: models.BusinessActive, Currency: "USD"})
	}
	c := a.client(t)
	first := body(t, get(t, c, a.server.URL+"/businesses?category=spa"))
	if !strings.Contains(first, `href="/businesses?category=spa&amp;page=2"`) || !strings.Contains(first, "Page 1 of 2") {
		t.Error("next page link missing")
	}
	second := body(t, get(t, c, a.server.URL+"/businesses?category=spa&page=2"))
	if !strings.Contains(second, "Spa 14") || strings.Contains(second, "Spa 00") || !strings.Contains(second, `href="/businesses?category=spa"`) {
		t.Error("second page content or previous link wrong")
	}
	if get(t, c, a.server.URL+"/businesses?page=-5").StatusCode != http.StatusOK {
		t.Error("bad page numbers should be tolerated")
	}
}

func TestBusinessProfilePage(t *testing.T) {
	a := newApp(t)
	seedDirectory(t, a)
	c := a.client(t)

	resp := get(t, c, a.server.URL+"/businesses/fresh-cuts")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	html := body(t, resp)
	for _, want := range []string{"Fresh Cuts", "Barbershop", "Skin fade", "$25.50", "40 min"} {
		if !strings.Contains(html, want) {
			t.Errorf("profile missing %q", want)
		}
	}
	if strings.Contains(html, "Retired service") {
		t.Error("inactive service shown on public profile")
	}

	for _, slug := range []string{"hidden-barber", "suspended-barber", "nope", "Fresh-Cuts"} {
		if got := get(t, c, a.server.URL+"/businesses/"+slug).StatusCode; got != http.StatusNotFound {
			t.Errorf("/businesses/%s: %d, want 404", slug, got)
		}
	}
}

func TestUploadsOnlyServeStoredFiles(t *testing.T) {
	a := newApp(t)
	c := a.client(t)
	for _, p := range []string{"/uploads/", "/uploads/..%2f..%2fgo.mod", "/uploads/ffffffffffffffffffffffffffffffff.png", "/uploads/x.txt"} {
		if got := get(t, c, a.server.URL+p).StatusCode; got != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", p, got)
		}
	}
}
