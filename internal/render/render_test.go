package render_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nexusknox/bookly/internal/models"
	"github.com/nexusknox/bookly/internal/render"
	"github.com/nexusknox/bookly/internal/service"
	"github.com/nexusknox/bookly/internal/testutil"
	"github.com/nexusknox/bookly/internal/validation"
	"github.com/nexusknox/bookly/web"
)

func newRenderer(t *testing.T) *render.Renderer {
	t.Helper()
	r, err := render.New(web.Templates(), testutil.DiscardLogger())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestAllPagesRender(t *testing.T) {
	r := newRenderer(t)
	user := &models.User{ID: 1, FullName: "Jane", Email: "jane@example.com", Role: models.RoleCustomer}
	biz := &models.Business{ID: 7, Name: "Émile's Barbers", Slug: "emile-s-barbers", Category: "barbershop",
		Status: models.BusinessActive, Currency: "USD", Timezone: "UTC", City: "Paris", Website: "https://example.com"}
	svc := models.Service{ID: 3, BusinessID: 7, Name: "Haircut", PriceCents: 2500, DurationMinutes: 30, BufferAfterMinutes: 10, IsActive: true}
	img := models.BusinessImage{ID: 4, BusinessID: 7, Filename: "0123456789abcdef0123456789abcdef.png", Caption: "Chairs"}
	pages := map[string]*render.PageData{
		"home":               {},
		"login":              {Form: map[string]string{"email": "a@b.co"}},
		"register":           {Errors: validation.Errors{"email": "bad"}},
		"customer_dashboard": {CurrentUser: user},
		"owner_dashboard":    {CurrentUser: user, Data: &service.OwnerDashboard{}},
		"business_form":      {CurrentUser: user, Data: struct{ Business *models.Business }{}},
		"service_form": {CurrentUser: user, Form: map[string]string{"is_active": "true"},
			Data: struct {
				Business *models.Business
				Service  *models.Service
			}{Business: biz}},
		"business_manage": {CurrentUser: user, Data: struct {
			*service.ManagedBusiness
			MaxUploadMB string
		}{&service.ManagedBusiness{Business: biz, Services: []models.Service{svc}, Images: []models.BusinessImage{img}, MaxImages: 12}, "5"}},
		"directory": {Data: struct {
			*service.DirectoryPage
			PrevURL, NextURL string
		}{&service.DirectoryPage{Businesses: []models.Business{*biz}, Total: 1, Page: 1, TotalPages: 1}, "", ""}},
		"business_profile": {Data: &service.BusinessProfile{Business: biz, Services: []models.Service{svc}, Images: []models.BusinessImage{img}}},
		"admin_dashboard":  {CurrentUser: user, Data: &service.AdminDashboard{}},
		"error":            {Data: map[string]any{"Status": 404, "Heading": "Not found", "Message": "x"}},
	}
	for page, data := range pages {
		t.Run(page, func(t *testing.T) {
			rec := httptest.NewRecorder()
			r.Render(rec, http.StatusOK, page, data)
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d: %s", rec.Code, rec.Body)
			}
			if !strings.Contains(rec.Body.String(), "</html>") {
				t.Error("layout not rendered")
			}
		})
	}
}

func TestRenderEscapesUserInput(t *testing.T) {
	r := newRenderer(t)
	rec := httptest.NewRecorder()
	r.Render(rec, http.StatusOK, "login", &render.PageData{Form: map[string]string{"email": `"><script>alert(1)</script>`}})
	if strings.Contains(rec.Body.String(), "<script>alert(1)</script>") {
		t.Error("user input was not escaped")
	}
}

func TestRenderUnknownPage(t *testing.T) {
	r := newRenderer(t)
	rec := httptest.NewRecorder()
	r.Render(rec, http.StatusOK, "nope", nil)
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d", rec.Code)
	}
}

func TestBusinessPagesEscapeContent(t *testing.T) {
	r := newRenderer(t)
	evil := `<script>alert(1)</script>`
	biz := &models.Business{ID: 1, Name: evil, Slug: "x", Category: "other", Description: evil,
		Status: models.BusinessActive, Currency: "USD", Website: "javascript:alert(1)"}
	rec := httptest.NewRecorder()
	r.Render(rec, http.StatusOK, "business_profile", &render.PageData{Data: &service.BusinessProfile{Business: biz}})
	body := rec.Body.String()
	if strings.Contains(body, evil) {
		t.Error("business content was not escaped")
	}
	if strings.Contains(body, `href="javascript:`) {
		t.Error("unsafe URL was rendered as a link")
	}
	if !strings.Contains(body, "&lt;script&gt;") {
		t.Error("escaped business name missing from output")
	}
}
