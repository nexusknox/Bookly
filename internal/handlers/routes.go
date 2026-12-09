package handlers

import (
	"io/fs"
	"net/http"

	"github.com/nexusknox/bookly/internal/middleware"
	"github.com/nexusknox/bookly/internal/models"
)

// Routes builds the application's router with all middleware applied.
func (h *Handlers) Routes(static fs.FS) http.Handler {
	mux := http.NewServeMux()
	authMW := middleware.NewAuth(h.Auth, h.Cookie, h.Logger, h.Forbidden)

	guest := authMW.RequireGuest
	signedIn := authMW.RequireAuth
	role := authMW.RequireRole

	mux.Handle("GET /static/", http.StripPrefix("/static/", staticFiles(static)))
	mux.HandleFunc("GET /healthz", h.Health)

	mux.HandleFunc("GET /{$}", h.Home)

	mux.Handle("GET /register", guest(http.HandlerFunc(h.RegisterForm)))
	mux.Handle("POST /register", guest(http.HandlerFunc(h.Register)))
	mux.Handle("GET /login", guest(http.HandlerFunc(h.LoginForm)))
	mux.Handle("POST /login", guest(http.HandlerFunc(h.Login)))
	mux.Handle("POST /logout", signedIn(http.HandlerFunc(h.Logout)))

	mux.Handle("GET /dashboard", signedIn(http.HandlerFunc(h.Dashboard)))
	mux.Handle("GET /dashboard/customer", role(models.RoleCustomer)(http.HandlerFunc(h.CustomerDashboard)))
	mux.Handle("GET /dashboard/business", role(models.RoleBusinessOwner)(http.HandlerFunc(h.OwnerDashboard)))
	mux.Handle("GET /admin", role(models.RoleAdmin)(http.HandlerFunc(h.AdminDashboard)))

	mux.HandleFunc("/", h.NotFound)

	return middleware.Chain(mux,
		middleware.RequestID,
		middleware.Logger(h.Logger),
		middleware.Recoverer(h.Logger),
		middleware.SecurityHeaders(h.Production),
		authMW.LoadUser,
	)
}

// staticFiles serves embedded assets without directory listings.
func staticFiles(fsys fs.FS) http.Handler {
	fileServer := http.FileServerFS(fsys)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "" || r.URL.Path[len(r.URL.Path)-1] == '/' {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=3600")
		fileServer.ServeHTTP(w, r)
	})
}
