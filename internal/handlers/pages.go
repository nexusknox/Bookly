package handlers

import (
	"context"
	"net/http"
	"time"

	"github.com/nexusknox/bookly/internal/middleware"
)

// Home renders the landing page.
func (h *Handlers) Home(w http.ResponseWriter, r *http.Request) {
	h.Renderer.Render(w, http.StatusOK, "home", h.page(r, ""))
}

// Dashboard sends the user to the dashboard for their role.
func (h *Handlers) Dashboard(w http.ResponseWriter, r *http.Request) {
	u := middleware.UserFrom(r.Context())
	http.Redirect(w, r, u.Role.DashboardPath(), http.StatusSeeOther)
}

// CustomerDashboard renders the customer dashboard.
func (h *Handlers) CustomerDashboard(w http.ResponseWriter, r *http.Request) {
	h.Renderer.Render(w, http.StatusOK, "customer_dashboard", h.page(r, "My dashboard"))
}

// OwnerDashboard renders the business owner dashboard.
func (h *Handlers) OwnerDashboard(w http.ResponseWriter, r *http.Request) {
	u := middleware.UserFrom(r.Context())
	data, err := h.Dashboards.ForOwner(r.Context(), u.ID)
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	p := h.page(r, "Business dashboard")
	p.Data = data
	h.Renderer.Render(w, http.StatusOK, "owner_dashboard", p)
}

// AdminDashboard renders the administrator dashboard.
func (h *Handlers) AdminDashboard(w http.ResponseWriter, r *http.Request) {
	data, err := h.Dashboards.ForAdmin(r.Context())
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	p := h.page(r, "Administration")
	p.Data = data
	h.Renderer.Render(w, http.StatusOK, "admin_dashboard", p)
}

// Health reports whether the app and database are reachable.
func (h *Handlers) Health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err := h.DB.PingContext(ctx); err != nil {
		h.Logger.ErrorContext(r.Context(), "health check failed", "err", err)
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"status":"unavailable"}`))
		return
	}
	_, _ = w.Write([]byte(`{"status":"ok"}`))
}
