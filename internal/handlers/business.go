package handlers

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/nexusknox/bookly/internal/middleware"
	"github.com/nexusknox/bookly/internal/models"
	"github.com/nexusknox/bookly/internal/service"
)

// notices are the confirmation messages shown after a redirect. Only keys
// in this map are displayed, so the query parameter cannot inject text.
var notices = map[string]string{
	"business-created":     "Your business has been created. Add services so customers know what you offer.",
	"business-updated":     "Business details saved.",
	"business-activated":   "Your business is now listed in the public directory.",
	"business-deactivated": "Your business is now hidden from the public directory.",
	"logo-updated":         "Logo updated.",
	"logo-removed":         "Logo removed.",
	"image-added":          "Image added to your gallery.",
	"image-deleted":        "Image deleted.",
	"service-created":      "Service added.",
	"service-updated":      "Service saved.",
	"service-activated":    "Service activated. Customers can now see it.",
	"service-deactivated":  "Service deactivated. It is hidden from customers.",
	"service-deleted":      "Service deleted.",
}

// pathID parses a positive integer path parameter.
func pathID(r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	return id, err == nil && id > 0
}

// manageURL returns the management page of a business, with an optional notice.
func manageURL(businessID int64, notice string) string {
	u := fmt.Sprintf("/dashboard/businesses/%d", businessID)
	if notice != "" {
		u += "?notice=" + notice
	}
	return u
}

// serviceError renders the response for a service-layer error: 404 for
// missing or foreign records, 500 otherwise.
func (h *Handlers) serviceError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, models.ErrNotFound) {
		h.NotFound(w, r)
		return
	}
	h.serverError(w, r, err)
}

// businessFormView is the data of the business create/edit form.
type businessFormView struct {
	Business *models.Business // nil when creating
}

func businessInputFrom(r *http.Request) service.BusinessInput {
	f := r.PostForm
	return service.BusinessInput{
		Name: f.Get("name"), Category: f.Get("category"), Description: f.Get("description"),
		Email: f.Get("email"), Phone: f.Get("phone"), Website: f.Get("website"),
		Address: f.Get("address"), City: f.Get("city"), Region: f.Get("region"),
		PostalCode: f.Get("postal_code"), Country: f.Get("country"),
		Timezone: f.Get("timezone"), Currency: f.Get("currency"),
	}
}

func businessFormValues(in service.BusinessInput) map[string]string {
	return map[string]string{
		"name": in.Name, "category": in.Category, "description": in.Description,
		"email": in.Email, "phone": in.Phone, "website": in.Website,
		"address": in.Address, "city": in.City, "region": in.Region,
		"postal_code": in.PostalCode, "country": in.Country,
		"timezone": in.Timezone, "currency": in.Currency,
	}
}

func (h *Handlers) renderBusinessForm(w http.ResponseWriter, r *http.Request, status int, b *models.Business,
	in service.BusinessInput, errs map[string]string) {
	title := "Add a business"
	if b != nil {
		title = "Edit " + b.Name
	}
	p := h.page(r, title)
	p.Form = businessFormValues(in)
	p.Errors = errs
	p.Data = businessFormView{Business: b}
	h.Renderer.Render(w, status, "business_form", p)
}

// NewBusinessForm shows the form for creating a business.
func (h *Handlers) NewBusinessForm(w http.ResponseWriter, r *http.Request) {
	h.renderBusinessForm(w, r, http.StatusOK, nil, service.BusinessInput{Timezone: "UTC", Currency: "USD"}, nil)
}

// CreateBusiness creates a business for the signed-in owner.
func (h *Handlers) CreateBusiness(w http.ResponseWriter, r *http.Request) {
	if err := parseForm(w, r); err != nil {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}
	in := businessInputFrom(r)
	b, err := h.Businesses.Create(r.Context(), middleware.UserFrom(r.Context()), in)
	var ve *service.ValidationError
	switch {
	case errors.As(err, &ve):
		h.renderBusinessForm(w, r, http.StatusUnprocessableEntity, nil, in, ve.Fields)
		return
	case errors.Is(err, service.ErrNotBusinessOwner):
		h.Forbidden(w, r)
		return
	case err != nil:
		h.serverError(w, r, err)
		return
	}
	http.Redirect(w, r, manageURL(b.ID, "business-created"), http.StatusSeeOther)
}

// manageView is the data of the business management page.
type manageView struct {
	*service.ManagedBusiness
	MaxUploadMB string
}

func (h *Handlers) renderManage(w http.ResponseWriter, r *http.Request, status int, businessID int64, alert, alertKind string) {
	u := middleware.UserFrom(r.Context())
	m, err := h.Businesses.Manage(r.Context(), u.ID, businessID)
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	p := h.page(r, m.Business.Name)
	p.Alert, p.AlertKind = alert, alertKind
	p.Data = manageView{ManagedBusiness: m, MaxUploadMB: h.maxUploadMB()}
	h.Renderer.Render(w, status, "business_manage", p)
}

func (h *Handlers) maxUploadMB() string {
	return strconv.FormatFloat(float64(h.MaxUploadBytes)/(1<<20), 'f', -1, 64)
}

// ManageBusiness shows a business with its services and gallery.
func (h *Handlers) ManageBusiness(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		h.NotFound(w, r)
		return
	}
	var alert, kind string
	if msg, ok := notices[r.URL.Query().Get("notice")]; ok {
		alert, kind = msg, "success"
	}
	h.renderManage(w, r, http.StatusOK, id, alert, kind)
}

// EditBusinessForm shows the profile form of an owned business.
func (h *Handlers) EditBusinessForm(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		h.NotFound(w, r)
		return
	}
	b, err := h.Businesses.Get(r.Context(), middleware.UserFrom(r.Context()).ID, id)
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	h.renderBusinessForm(w, r, http.StatusOK, b, service.InputFromBusiness(b), nil)
}

// UpdateBusiness saves the profile of an owned business.
func (h *Handlers) UpdateBusiness(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		h.NotFound(w, r)
		return
	}
	if err := parseForm(w, r); err != nil {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}
	ownerID := middleware.UserFrom(r.Context()).ID
	in := businessInputFrom(r)
	_, err := h.Businesses.Update(r.Context(), ownerID, id, in)
	var ve *service.ValidationError
	if errors.As(err, &ve) {
		b, gerr := h.Businesses.Get(r.Context(), ownerID, id)
		if gerr != nil {
			h.serviceError(w, r, gerr)
			return
		}
		h.renderBusinessForm(w, r, http.StatusUnprocessableEntity, b, in, ve.Fields)
		return
	}
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	http.Redirect(w, r, manageURL(id, "business-updated"), http.StatusSeeOther)
}

// SetBusinessStatus activates or deactivates an owned business.
func (h *Handlers) SetBusinessStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		h.NotFound(w, r)
		return
	}
	if err := parseForm(w, r); err != nil {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}
	active := r.PostForm.Get("active") == "true"
	err := h.Businesses.SetActive(r.Context(), middleware.UserFrom(r.Context()).ID, id, active)
	if errors.Is(err, service.ErrBusinessSuspended) {
		h.renderManage(w, r, http.StatusConflict, id,
			"This business has been suspended by an administrator and cannot be reactivated by its owner.", "danger")
		return
	}
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	notice := "business-deactivated"
	if active {
		notice = "business-activated"
	}
	http.Redirect(w, r, manageURL(id, notice), http.StatusSeeOther)
}

// errUploadTooLarge is reported when the request body exceeds the limit.
var errUploadTooLarge = errors.New("upload too large")

// openUpload parses a multipart upload and returns the named file. A
// missing file yields an empty reader, which the service rejects with a
// friendly message. The caller must call cleanup.
func (h *Handlers) openUpload(w http.ResponseWriter, r *http.Request, field string) (io.Reader, func(), error) {
	// Allow some room for the other form fields and multipart framing.
	r.Body = http.MaxBytesReader(w, r.Body, h.MaxUploadBytes+64<<10)
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return nil, func() {}, errUploadTooLarge
		}
		return nil, func() {}, err
	}
	cleanup := func() { _ = r.MultipartForm.RemoveAll() }
	f, _, err := r.FormFile(field)
	if errors.Is(err, http.ErrMissingFile) {
		return strings.NewReader(""), cleanup, nil
	}
	if err != nil {
		return nil, cleanup, err
	}
	return f, func() { f.Close(); cleanup() }, nil
}

// handleUpload runs store with the uploaded file and redirects with notice,
// or re-renders the management page with the problem.
func (h *Handlers) handleUpload(w http.ResponseWriter, r *http.Request, field, notice string,
	store func(businessID int64, file io.Reader, caption string) error) {
	id, ok := pathID(r, "id")
	if !ok {
		h.NotFound(w, r)
		return
	}
	file, cleanup, err := h.openUpload(w, r, field)
	defer cleanup()
	if errors.Is(err, errUploadTooLarge) {
		h.renderManage(w, r, http.StatusRequestEntityTooLarge, id,
			fmt.Sprintf("The file is too large. The maximum size is %s MB.", h.maxUploadMB()), "danger")
		return
	}
	if err != nil {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}
	err = store(id, file, r.FormValue("caption"))
	var ve *service.ValidationError
	if errors.As(err, &ve) {
		msg := ve.Fields[field]
		if msg == "" {
			msg = ve.Fields["caption"]
		}
		h.renderManage(w, r, http.StatusUnprocessableEntity, id, msg, "danger")
		return
	}
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	http.Redirect(w, r, manageURL(id, notice), http.StatusSeeOther)
}

// UploadLogo replaces the logo of an owned business.
func (h *Handlers) UploadLogo(w http.ResponseWriter, r *http.Request) {
	ownerID := middleware.UserFrom(r.Context()).ID
	h.handleUpload(w, r, "logo", "logo-updated", func(id int64, file io.Reader, _ string) error {
		return h.Businesses.SetLogo(r.Context(), ownerID, id, file)
	})
}

// RemoveLogo deletes the logo of an owned business.
func (h *Handlers) RemoveLogo(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		h.NotFound(w, r)
		return
	}
	if err := h.Businesses.RemoveLogo(r.Context(), middleware.UserFrom(r.Context()).ID, id); err != nil {
		h.serviceError(w, r, err)
		return
	}
	http.Redirect(w, r, manageURL(id, "logo-removed"), http.StatusSeeOther)
}

// UploadImage adds a gallery image to an owned business.
func (h *Handlers) UploadImage(w http.ResponseWriter, r *http.Request) {
	ownerID := middleware.UserFrom(r.Context()).ID
	h.handleUpload(w, r, "image", "image-added", func(id int64, file io.Reader, caption string) error {
		_, err := h.Businesses.AddImage(r.Context(), ownerID, id, file, caption)
		return err
	})
}

// DeleteImage removes a gallery image of an owned business.
func (h *Handlers) DeleteImage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	imageID, ok2 := pathID(r, "imageID")
	if !ok || !ok2 {
		h.NotFound(w, r)
		return
	}
	if err := h.Businesses.DeleteImage(r.Context(), middleware.UserFrom(r.Context()).ID, id, imageID); err != nil {
		h.serviceError(w, r, err)
		return
	}
	http.Redirect(w, r, manageURL(id, "image-deleted"), http.StatusSeeOther)
}
