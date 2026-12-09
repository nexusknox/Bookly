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
	pages := map[string]*render.PageData{
		"home":               {},
		"login":              {Form: map[string]string{"email": "a@b.co"}},
		"register":           {Errors: validation.Errors{"email": "bad"}},
		"customer_dashboard": {CurrentUser: user},
		"owner_dashboard":    {CurrentUser: user, Data: &service.OwnerDashboard{}},
		"admin_dashboard":    {CurrentUser: user, Data: &service.AdminDashboard{}},
		"error":              {Data: map[string]any{"Status": 404, "Heading": "Not found", "Message": "x"}},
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
