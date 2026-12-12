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

	// Public business directory and uploaded images.
	mux.HandleFunc("GET /businesses", h.BrowseBusinesses)
	mux.HandleFunc("GET /businesses/{slug}", h.ShowBusiness)
	mux.HandleFunc("GET /businesses/{slug}/availability", h.ShowAvailability)
	mux.Handle("GET /uploads/{name}", h.Uploads)

	// Business management. The role check keeps other roles out; the
	// services check that each business belongs to the signed-in owner.
	owner := func(f http.HandlerFunc) http.Handler { return role(models.RoleBusinessOwner)(f) }
	const biz = "/dashboard/businesses"
	mux.Handle("GET "+biz+"/new", owner(h.NewBusinessForm))
	mux.Handle("POST "+biz, owner(h.CreateBusiness))
	mux.Handle("GET "+biz+"/{id}", owner(h.ManageBusiness))
	mux.Handle("GET "+biz+"/{id}/edit", owner(h.EditBusinessForm))
	mux.Handle("POST "+biz+"/{id}/edit", owner(h.UpdateBusiness))
	mux.Handle("POST "+biz+"/{id}/status", owner(h.SetBusinessStatus))
	mux.Handle("POST "+biz+"/{id}/logo", owner(h.UploadLogo))
	mux.Handle("POST "+biz+"/{id}/logo/delete", owner(h.RemoveLogo))
	mux.Handle("POST "+biz+"/{id}/images", owner(h.UploadImage))
	mux.Handle("POST "+biz+"/{id}/images/{imageID}/delete", owner(h.DeleteImage))
	mux.Handle("GET "+biz+"/{id}/services/new", owner(h.NewServiceForm))
	mux.Handle("POST "+biz+"/{id}/services", owner(h.CreateService))
	mux.Handle("GET "+biz+"/{id}/services/{serviceID}/edit", owner(h.EditServiceForm))
	mux.Handle("POST "+biz+"/{id}/services/{serviceID}/edit", owner(h.UpdateService))
	mux.Handle("POST "+biz+"/{id}/services/{serviceID}/status", owner(h.SetServiceStatus))
	mux.Handle("POST "+biz+"/{id}/services/{serviceID}/delete", owner(h.DeleteService))

	// Schedule and booking rules of an owned business.
	const sched = biz + "/{id}/schedule"
	mux.Handle("GET "+sched, owner(h.ShowSchedule))
	mux.Handle("POST "+sched+"/hours", owner(h.SaveWorkingHours))
	mux.Handle("POST "+sched+"/rules", owner(h.SaveBookingRules))
	mux.Handle("POST "+sched+"/breaks", owner(h.AddBreak))
	mux.Handle("POST "+sched+"/breaks/{itemID}/delete", owner(h.DeleteBreak))
	mux.Handle("POST "+sched+"/closures", owner(h.AddClosure))
	mux.Handle("POST "+sched+"/closures/{itemID}/delete", owner(h.DeleteClosure))
	mux.Handle("POST "+sched+"/special-hours", owner(h.AddSpecialHours))
	mux.Handle("POST "+sched+"/special-hours/{itemID}/delete", owner(h.DeleteSpecialHours))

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
