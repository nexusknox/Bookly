// Package handlers contains thin HTTP handlers: they parse requests, call
// services and render responses. Business rules live in package service.
package handlers

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/nexusknox/bookly/internal/middleware"
	"github.com/nexusknox/bookly/internal/models"
	"github.com/nexusknox/bookly/internal/render"
	"github.com/nexusknox/bookly/internal/service"
)

// maxFormBytes caps the size of URL-encoded form bodies.
const maxFormBytes = 1 << 20

// AuthService is the authentication behaviour the handlers need.
type AuthService interface {
	Register(ctx context.Context, in service.RegisterInput) (*models.User, error)
	Login(ctx context.Context, email, password string, client service.ClientInfo) (*service.LoginResult, error)
	Logout(ctx context.Context, token string) error
	Authenticate(ctx context.Context, token string) (*models.User, *models.Session, error)
}

// DashboardService supplies dashboard data.
type DashboardService interface {
	ForOwner(ctx context.Context, ownerID int64) (*service.OwnerDashboard, error)
	ForAdmin(ctx context.Context) (*service.AdminDashboard, error)
}

// BusinessService manages an owner's business profiles, logos and galleries.
type BusinessService interface {
	Create(ctx context.Context, owner *models.User, in service.BusinessInput) (*models.Business, error)
	Get(ctx context.Context, ownerID, businessID int64) (*models.Business, error)
	Manage(ctx context.Context, ownerID, businessID int64) (*service.ManagedBusiness, error)
	Update(ctx context.Context, ownerID, businessID int64, in service.BusinessInput) (*models.Business, error)
	SetActive(ctx context.Context, ownerID, businessID int64, active bool) error
	SetLogo(ctx context.Context, ownerID, businessID int64, r io.Reader) error
	RemoveLogo(ctx context.Context, ownerID, businessID int64) error
	AddImage(ctx context.Context, ownerID, businessID int64, r io.Reader, caption string) (*models.BusinessImage, error)
	DeleteImage(ctx context.Context, ownerID, businessID, imageID int64) error
}

// CatalogService manages the services a business offers.
type CatalogService interface {
	Create(ctx context.Context, ownerID, businessID int64, in service.ServiceInput) (*models.Service, error)
	Get(ctx context.Context, ownerID, businessID, serviceID int64) (*models.Business, *models.Service, error)
	Update(ctx context.Context, ownerID, businessID, serviceID int64, in service.ServiceInput) (*models.Service, error)
	SetActive(ctx context.Context, ownerID, businessID, serviceID int64, active bool) error
	Delete(ctx context.Context, ownerID, businessID, serviceID int64) error
}

// DirectoryService powers the public business directory.
type DirectoryService interface {
	Search(ctx context.Context, q service.DirectoryQuery) (*service.DirectoryPage, error)
	Profile(ctx context.Context, slug string) (*service.BusinessProfile, error)
}

// ScheduleService manages the working hours, breaks, closures, special
// hours and booking rules of an owner's business.
type ScheduleService interface {
	Settings(ctx context.Context, ownerID, businessID int64) (*service.ScheduleSettings, error)
	SaveWeeklyHours(ctx context.Context, ownerID, businessID int64, in service.WeeklyHoursInput) error
	AddBreak(ctx context.Context, ownerID, businessID int64, in service.BreakInput) (*models.BreakPeriod, error)
	DeleteBreak(ctx context.Context, ownerID, businessID, breakID int64) error
	AddClosure(ctx context.Context, ownerID, businessID int64, in service.ClosureInput) (*models.Closure, error)
	DeleteClosure(ctx context.Context, ownerID, businessID, closureID int64) error
	AddSpecialHours(ctx context.Context, ownerID, businessID int64, in service.SpecialHoursInput) (*models.SpecialHours, error)
	DeleteSpecialHours(ctx context.Context, ownerID, businessID, id int64) error
	SaveBookingRules(ctx context.Context, ownerID, businessID int64, in service.BookingRulesInput) error
}

// AvailabilityService computes the appointment slots customers can book.
type AvailabilityService interface {
	ForCustomers(ctx context.Context, slug string, serviceID int64, date string) (*service.PublicAvailability, error)
}

// Pinger reports database health.
type Pinger interface {
	PingContext(ctx context.Context) error
}

// Deps are the dependencies of the HTTP layer.
type Deps struct {
	Auth       AuthService
	Dashboards DashboardService
	Businesses BusinessService
	Catalog    CatalogService
	Directory  DirectoryService
	Schedules  ScheduleService
	// Availability computes free slots for the public availability page.
	Availability AvailabilityService
	// Uploads serves uploaded images; it is mounted at GET /uploads/{name}.
	Uploads http.Handler
	// MaxUploadBytes limits the size of one uploaded image.
	MaxUploadBytes int64
	Renderer       *render.Renderer
	Cookie         middleware.SessionCookie
	Logger         *slog.Logger
	DB             Pinger
	Production     bool
}

// Handlers implements the application's HTTP endpoints.
type Handlers struct {
	Deps
}

func New(d Deps) *Handlers {
	return &Handlers{Deps: d}
}

// page builds PageData with the current user filled in.
func (h *Handlers) page(r *http.Request, title string) *render.PageData {
	return &render.PageData{Title: title, CurrentUser: middleware.UserFrom(r.Context())}
}

func (h *Handlers) errorPage(w http.ResponseWriter, r *http.Request, status int, heading, message string) {
	p := h.page(r, heading)
	p.Data = map[string]any{"Status": status, "Heading": heading, "Message": message}
	h.Renderer.Render(w, status, "error", p)
}

// NotFound renders the 404 page.
func (h *Handlers) NotFound(w http.ResponseWriter, r *http.Request) {
	h.errorPage(w, r, http.StatusNotFound, "Page not found", "The page you are looking for does not exist.")
}

// Forbidden renders the 403 page.
func (h *Handlers) Forbidden(w http.ResponseWriter, r *http.Request) {
	h.errorPage(w, r, http.StatusForbidden, "Access denied", "You do not have permission to view this page.")
}

func (h *Handlers) serverError(w http.ResponseWriter, r *http.Request, err error) {
	h.Logger.ErrorContext(r.Context(), "internal error",
		"err", err, "path", r.URL.Path, "request_id", middleware.RequestIDFrom(r.Context()))
	h.errorPage(w, r, http.StatusInternalServerError, "Something went wrong",
		"An unexpected error occurred. Please try again shortly.")
}

// parseForm limits the body size and parses a URL-encoded form.
func parseForm(w http.ResponseWriter, r *http.Request) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	return r.ParseForm()
}

// safeRedirectPath returns p if it is a local path, otherwise "". This
// prevents open redirects via the ?next= parameter.
func safeRedirectPath(p string) string {
	if p == "" || p[0] != '/' || strings.HasPrefix(p, "//") || strings.HasPrefix(p, "/\\") {
		return ""
	}
	if strings.ContainsAny(p, "\r\n\t") {
		return ""
	}
	return p
}
