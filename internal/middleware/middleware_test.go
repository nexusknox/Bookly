package middleware_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nexusknox/bookly/internal/middleware"
	"github.com/nexusknox/bookly/internal/models"
	"github.com/nexusknox/bookly/internal/service"
	"github.com/nexusknox/bookly/internal/testutil"
)

// stubAuth maps tokens to users or errors.
type stubAuth struct {
	users map[string]*models.User
	errs  map[string]error
}

func (s stubAuth) Authenticate(_ context.Context, token string) (*models.User, *models.Session, error) {
	if err, ok := s.errs[token]; ok {
		return nil, nil, err
	}
	if u, ok := s.users[token]; ok {
		return u, &models.Session{}, nil
	}
	return nil, nil, service.ErrSessionInvalid
}

var (
	customer = &models.User{ID: 1, Role: models.RoleCustomer}
	owner    = &models.User{ID: 2, Role: models.RoleBusinessOwner}
	admin    = &models.User{ID: 3, Role: models.RoleAdmin}
)

func newAuth() *middleware.Auth {
	stub := stubAuth{
		users: map[string]*models.User{"c": customer, "o": owner, "a": admin},
		errs:  map[string]error{"expired": service.ErrSessionExpired},
	}
	forbidden := func(w http.ResponseWriter, r *http.Request) { http.Error(w, "forbidden", http.StatusForbidden) }
	return middleware.NewAuth(stub, middleware.SessionCookie{Name: "sid"}, testutil.DiscardLogger(), forbidden)
}

var ok = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	if u := middleware.UserFrom(r.Context()); u != nil {
		w.Write([]byte("user:" + string(u.Role)))
		return
	}
	w.Write([]byte("anonymous"))
})

func request(h http.Handler, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if token != "" {
		req.AddCookie(&http.Cookie{Name: "sid", Value: token})
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestLoadUser(t *testing.T) {
	m := newAuth()
	h := m.LoadUser(ok)

	if body := request(h, "/", "").Body.String(); body != "anonymous" {
		t.Errorf("no cookie: %q", body)
	}
	if body := request(h, "/", "c").Body.String(); body != "user:customer" {
		t.Errorf("valid cookie: %q", body)
	}
	rec := request(h, "/", "expired")
	if rec.Body.String() != "anonymous" {
		t.Errorf("expired cookie: %q", rec.Body.String())
	}
	if sc := rec.Header().Get("Set-Cookie"); !strings.Contains(sc, "sid=;") || !strings.Contains(sc, "Max-Age=0") {
		t.Errorf("expired session should clear cookie, got %q", sc)
	}
}

func TestRequireAuthRedirectsAnonymous(t *testing.T) {
	m := newAuth()
	h := m.LoadUser(m.RequireAuth(ok))

	rec := request(h, "/dashboard/customer?x=1", "")
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/login?next=%2Fdashboard%2Fcustomer%3Fx%3D1" {
		t.Errorf("location = %q", loc)
	}
	rec = request(h, "/dashboard/customer", "expired")
	if loc := rec.Header().Get("Location"); loc != "/login?expired=1&next=%2Fdashboard%2Fcustomer" {
		t.Errorf("expired session location = %q", loc)
	}
	if rec := request(h, "/dashboard/customer", "c"); rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("authenticated request: %d %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
}

func TestRequireRole(t *testing.T) {
	m := newAuth()
	cases := []struct {
		allowed []models.Role
		token   string
		want    int
	}{
		{[]models.Role{models.RoleCustomer}, "c", http.StatusOK},
		{[]models.Role{models.RoleCustomer}, "o", http.StatusForbidden},
		{[]models.Role{models.RoleCustomer}, "a", http.StatusForbidden},
		{[]models.Role{models.RoleBusinessOwner}, "o", http.StatusOK},
		{[]models.Role{models.RoleBusinessOwner}, "c", http.StatusForbidden},
		{[]models.Role{models.RoleAdmin}, "a", http.StatusOK},
		{[]models.Role{models.RoleAdmin}, "c", http.StatusForbidden},
		{[]models.Role{models.RoleAdmin}, "o", http.StatusForbidden},
		{[]models.Role{models.RoleAdmin}, "", http.StatusSeeOther},
		{[]models.Role{models.RoleAdmin, models.RoleBusinessOwner}, "o", http.StatusOK},
	}
	for _, c := range cases {
		h := m.LoadUser(m.RequireRole(c.allowed...)(ok))
		if got := request(h, "/x", c.token).Code; got != c.want {
			t.Errorf("roles %v token %q: status %d, want %d", c.allowed, c.token, got, c.want)
		}
	}
}

func TestRequireGuest(t *testing.T) {
	m := newAuth()
	h := m.LoadUser(m.RequireGuest(ok))
	if rec := request(h, "/login", ""); rec.Code != http.StatusOK {
		t.Errorf("anonymous: %d", rec.Code)
	}
	rec := request(h, "/login", "o")
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/dashboard/business" {
		t.Errorf("signed in: %d %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestSessionCookieAttributes(t *testing.T) {
	rec := httptest.NewRecorder()
	middleware.SessionCookie{Name: "sid", Secure: true}.Set(rec, "tok", time.Now().Add(time.Hour))
	sc := rec.Header().Get("Set-Cookie")
	for _, want := range []string{"sid=tok", "HttpOnly", "Secure", "SameSite=Lax", "Path=/"} {
		if !strings.Contains(sc, want) {
			t.Errorf("cookie %q missing %s", sc, want)
		}
	}
}

func TestRecovererAndSecurityHeaders(t *testing.T) {
	panicky := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("boom") })
	h := middleware.Chain(panicky, middleware.SecurityHeaders(true), middleware.Recoverer(testutil.DiscardLogger()))
	rec := request(h, "/", "")
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d", rec.Code)
	}
	for _, hdr := range []string{"Content-Security-Policy", "X-Content-Type-Options", "X-Frame-Options", "Strict-Transport-Security"} {
		if rec.Header().Get(hdr) == "" {
			t.Errorf("missing %s", hdr)
		}
	}
}
