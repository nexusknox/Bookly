package handlers_test

import (
	"context"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/nexusknox/bookly/internal/auth"
	"github.com/nexusknox/bookly/internal/handlers"
	"github.com/nexusknox/bookly/internal/middleware"
	"github.com/nexusknox/bookly/internal/models"
	"github.com/nexusknox/bookly/internal/render"
	"github.com/nexusknox/bookly/internal/service"
	"github.com/nexusknox/bookly/internal/storage"
	"github.com/nexusknox/bookly/internal/testutil"
	"github.com/nexusknox/bookly/web"
)

type okPinger struct{}

func (okPinger) PingContext(context.Context) error { return nil }

type app struct {
	server *httptest.Server
	store  *testutil.MemoryStore
	clock  *testutil.Clock
	authn  *service.AuthService
	files  *storage.ImageDir
}

// testMaxUpload is the per-image upload limit used by the test server.
const testMaxUpload = 64 << 10

func newApp(t *testing.T) *app {
	t.Helper()
	logger := testutil.DiscardLogger()
	hasher, err := auth.NewPasswordHasher(bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	store := testutil.NewMemoryStore()
	clock := testutil.NewClock(time.Now())
	authSvc := service.NewAuthService(store, store.Sessions(), hasher, time.Hour, logger, service.WithClock(clock.Now))
	renderer, err := render.New(web.Templates(), logger)
	if err != nil {
		t.Fatal(err)
	}
	files, err := storage.NewImageDir(t.TempDir(), testMaxUpload)
	if err != nil {
		t.Fatal(err)
	}
	biz, services, images := store.Businesses(), store.Services(), store.Images()
	h := handlers.New(handlers.Deps{
		Auth:       authSvc,
		Dashboards: service.NewDashboardService(store, biz),
		Businesses: service.NewBusinessService(biz, services, images, files, logger),
		Catalog:    service.NewCatalogService(biz, services),
		Directory:  service.NewDirectoryService(biz, services, images),
		Schedules:  service.NewScheduleService(biz, store.Schedules(), logger, clock.Now),
		Availability: service.NewAvailabilityService(biz, services, store.Schedules(), store.Appointments(),
			logger, clock.Now),
		Uploads:        files.Handler(),
		MaxUploadBytes: files.MaxBytes(),
		Renderer:       renderer,
		Cookie:         middleware.SessionCookie{Name: "bookly_session"},
		Logger:         logger,
		DB:             okPinger{},
	})
	srv := httptest.NewServer(h.Routes(web.Static()))
	t.Cleanup(srv.Close)
	return &app{server: srv, store: store, clock: clock, authn: authSvc, files: files}
}

// client returns an HTTP client with its own cookie jar that does not
// follow redirects, so tests can assert on them.
func (a *app) client(t *testing.T) *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{
		Jar: jar,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func get(t *testing.T, c *http.Client, url string) *http.Response {
	t.Helper()
	resp, err := c.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func post(t *testing.T, c *http.Client, u string, form url.Values) *http.Response {
	t.Helper()
	resp, err := c.PostForm(u, form)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func body(t *testing.T, resp *http.Response) string {
	t.Helper()
	var sb strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		sb.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return sb.String()
}

func registerForm(email, role string) url.Values {
	return url.Values{
		"full_name":        {"Test User"},
		"email":            {email},
		"password":         {"secret123"},
		"confirm_password": {"secret123"},
		"role":             {role},
	}
}

func expectRedirect(t *testing.T, resp *http.Response, want string) {
	t.Helper()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", resp.StatusCode)
	}
	if got := resp.Header.Get("Location"); got != want {
		t.Fatalf("Location = %q, want %q", got, want)
	}
}

func TestRegistrationSignsInAndRedirectsByRole(t *testing.T) {
	a := newApp(t)
	cases := map[string]string{"customer": "/dashboard/customer", "business_owner": "/dashboard/business"}
	for role, dest := range cases {
		t.Run(role, func(t *testing.T) {
			c := a.client(t)
			resp := post(t, c, a.server.URL+"/register", registerForm(role+"@example.com", role))
			expectRedirect(t, resp, dest)

			cookie := resp.Header.Get("Set-Cookie")
			if !strings.Contains(cookie, "HttpOnly") || !strings.Contains(cookie, "SameSite=Lax") {
				t.Errorf("insecure session cookie: %q", cookie)
			}
			if got := get(t, c, a.server.URL+dest); got.StatusCode != http.StatusOK {
				t.Errorf("dashboard status = %d", got.StatusCode)
			}
		})
	}
}

func TestRegistrationRejectsDuplicateEmail(t *testing.T) {
	a := newApp(t)
	post(t, a.client(t), a.server.URL+"/register", registerForm("dup@example.com", "customer"))

	resp := post(t, a.client(t), a.server.URL+"/register", registerForm("DUP@example.com", "customer"))
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if !strings.Contains(body(t, resp), "already exists") {
		t.Error("duplicate email message not shown")
	}
}

func TestRegistrationCannotChooseAdmin(t *testing.T) {
	a := newApp(t)
	resp := post(t, a.client(t), a.server.URL+"/register", registerForm("sneaky@example.com", "admin"))
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if _, err := a.store.GetByEmail(context.Background(), "sneaky@example.com"); err == nil {
		t.Error("admin account must not be created via registration")
	}
}

func TestLoginCorrectAndIncorrect(t *testing.T) {
	a := newApp(t)
	post(t, a.client(t), a.server.URL+"/register", registerForm("jane@example.com", "customer"))

	c := a.client(t)
	bad := post(t, c, a.server.URL+"/login", url.Values{"email": {"jane@example.com"}, "password": {"nope12345"}})
	if bad.StatusCode != http.StatusUnauthorized {
		t.Errorf("wrong password status = %d", bad.StatusCode)
	}
	if bad.Header.Get("Set-Cookie") != "" {
		t.Error("no cookie should be set on failed login")
	}
	if !strings.Contains(body(t, bad), "Incorrect email or password") {
		t.Error("error message not shown")
	}

	good := post(t, c, a.server.URL+"/login", url.Values{"email": {"jane@example.com"}, "password": {"secret123"}})
	expectRedirect(t, good, "/dashboard/customer")
}

func TestLoginHonoursSafeNextOnly(t *testing.T) {
	a := newApp(t)
	post(t, a.client(t), a.server.URL+"/register", registerForm("jane@example.com", "customer"))

	form := url.Values{"email": {"jane@example.com"}, "password": {"secret123"}, "next": {"/dashboard/customer?tab=1"}}
	expectRedirect(t, post(t, a.client(t), a.server.URL+"/login", form), "/dashboard/customer?tab=1")

	for _, evil := range []string{"https://evil.example", "//evil.example", "/\\evil.example"} {
		form.Set("next", evil)
		expectRedirect(t, post(t, a.client(t), a.server.URL+"/login", form), "/dashboard/customer")
	}
}

func TestLogout(t *testing.T) {
	a := newApp(t)
	c := a.client(t)
	post(t, c, a.server.URL+"/register", registerForm("jane@example.com", "customer"))

	resp := post(t, c, a.server.URL+"/logout", nil)
	expectRedirect(t, resp, "/")
	if a.store.Sessions().Count() != 0 {
		t.Error("session should be deleted on logout")
	}
	expectRedirect(t, get(t, c, a.server.URL+"/dashboard/customer"), "/login?next=%2Fdashboard%2Fcustomer")
}

func TestSessionExpiryRequiresNewLogin(t *testing.T) {
	a := newApp(t)
	c := a.client(t)
	post(t, c, a.server.URL+"/register", registerForm("jane@example.com", "customer"))

	a.clock.Advance(time.Hour + time.Second)
	resp := get(t, c, a.server.URL+"/dashboard/customer")
	expectRedirect(t, resp, "/login?expired=1&next=%2Fdashboard%2Fcustomer")

	login := get(t, c, a.server.URL+"/login?expired=1")
	if !strings.Contains(body(t, login), "session has expired") {
		t.Error("expiry notice not shown")
	}
}

func TestUnauthenticatedDashboardAccess(t *testing.T) {
	a := newApp(t)
	c := a.client(t)
	for _, path := range []string{"/dashboard", "/dashboard/customer", "/dashboard/business", "/admin"} {
		resp := get(t, c, a.server.URL+path)
		if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(resp.Header.Get("Location"), "/login") {
			t.Errorf("%s: status %d location %q", path, resp.StatusCode, resp.Header.Get("Location"))
		}
	}
	if resp := post(t, c, a.server.URL+"/logout", nil); resp.StatusCode != http.StatusSeeOther {
		t.Errorf("anonymous logout status %d", resp.StatusCode)
	}
}

func TestRoleBasedAccess(t *testing.T) {
	a := newApp(t)

	customer := a.client(t)
	post(t, customer, a.server.URL+"/register", registerForm("c@example.com", "customer"))
	owner := a.client(t)
	post(t, owner, a.server.URL+"/register", registerForm("o@example.com", "business_owner"))

	if _, err := a.authn.CreateAdmin(context.Background(), "Admin", "admin@example.com", "adminpass1"); err != nil {
		t.Fatal(err)
	}
	admin := a.client(t)
	expectRedirect(t, post(t, admin, a.server.URL+"/login",
		url.Values{"email": {"admin@example.com"}, "password": {"adminpass1"}}), "/admin")

	matrix := []struct {
		name   string
		client *http.Client
		path   string
		want   int
	}{
		{"customer→customer", customer, "/dashboard/customer", 200},
		{"customer→business", customer, "/dashboard/business", 403},
		{"customer→admin", customer, "/admin", 403},
		{"owner→business", owner, "/dashboard/business", 200},
		{"owner→customer", owner, "/dashboard/customer", 403},
		{"owner→admin", owner, "/admin", 403},
		{"admin→admin", admin, "/admin", 200},
		{"admin→customer", admin, "/dashboard/customer", 403},
		{"admin→business", admin, "/dashboard/business", 403},
	}
	for _, m := range matrix {
		if got := get(t, m.client, a.server.URL+m.path).StatusCode; got != m.want {
			t.Errorf("%s: status %d, want %d", m.name, got, m.want)
		}
	}

	expectRedirect(t, get(t, owner, a.server.URL+"/dashboard"), "/dashboard/business")
}

func TestOwnerDashboardShowsOnlyOwnBusinesses(t *testing.T) {
	a := newApp(t)
	c := a.client(t)
	post(t, c, a.server.URL+"/register", registerForm("o@example.com", "business_owner"))
	u, _ := a.store.GetByEmail(context.Background(), "o@example.com")

	a.store.Businesses().Add(models.Business{OwnerID: u.ID, Name: "My Barber", Status: models.BusinessActive})
	a.store.Businesses().Add(models.Business{OwnerID: u.ID + 100, Name: "Someone Else Salon", Status: models.BusinessActive})

	html := body(t, get(t, c, a.server.URL+"/dashboard/business"))
	if !strings.Contains(html, "My Barber") || strings.Contains(html, "Someone Else Salon") {
		t.Error("owner dashboard shows wrong businesses")
	}
}

func TestSuspendedUserIsSignedOut(t *testing.T) {
	a := newApp(t)
	c := a.client(t)
	post(t, c, a.server.URL+"/register", registerForm("jane@example.com", "customer"))
	u, _ := a.store.GetByEmail(context.Background(), "jane@example.com")
	a.store.SetUserStatus(u.ID, models.UserSuspended)

	resp := get(t, c, a.server.URL+"/dashboard/customer")
	if resp.StatusCode != http.StatusSeeOther {
		t.Errorf("status = %d", resp.StatusCode)
	}
	login := post(t, a.client(t), a.server.URL+"/login", url.Values{"email": {"jane@example.com"}, "password": {"secret123"}})
	if login.StatusCode != http.StatusForbidden {
		t.Errorf("suspended login status = %d", login.StatusCode)
	}
}

func TestGuestPagesRedirectSignedInUsers(t *testing.T) {
	a := newApp(t)
	c := a.client(t)
	post(t, c, a.server.URL+"/register", registerForm("jane@example.com", "customer"))
	expectRedirect(t, get(t, c, a.server.URL+"/login"), "/dashboard/customer")
	expectRedirect(t, get(t, c, a.server.URL+"/register"), "/dashboard/customer")
}

func TestPublicPagesAndNotFound(t *testing.T) {
	a := newApp(t)
	c := a.client(t)
	for path, want := range map[string]int{
		"/":                   200,
		"/login":              200,
		"/register":           200,
		"/healthz":            200,
		"/static/css/app.css": 200,
		"/static/css/":        404,
		"/does-not-exist":     404,
	} {
		if got := get(t, c, a.server.URL+path).StatusCode; got != want {
			t.Errorf("%s: status %d, want %d", path, got, want)
		}
	}
}
