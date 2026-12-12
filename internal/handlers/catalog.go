package handlers

import (
	"errors"
	"net/http"

	"github.com/nexusknox/bookly/internal/middleware"
	"github.com/nexusknox/bookly/internal/models"
	"github.com/nexusknox/bookly/internal/service"
)

// serviceFormView is the data of the service create/edit form.
type serviceFormView struct {
	Business *models.Business
	Service  *models.Service // nil when creating
}

func serviceInputFrom(r *http.Request) service.ServiceInput {
	f := r.PostForm
	return service.ServiceInput{
		Name:                f.Get("name"),
		Description:         f.Get("description"),
		Price:               f.Get("price"),
		DurationMinutes:     f.Get("duration_minutes"),
		BufferBeforeMinutes: f.Get("buffer_before_minutes"),
		BufferAfterMinutes:  f.Get("buffer_after_minutes"),
		Active:              f.Get("is_active") == "true",
	}
}

func serviceFormValues(in service.ServiceInput) map[string]string {
	active := ""
	if in.Active {
		active = "true"
	}
	return map[string]string{
		"name": in.Name, "description": in.Description, "price": in.Price,
		"duration_minutes": in.DurationMinutes, "buffer_before_minutes": in.BufferBeforeMinutes,
		"buffer_after_minutes": in.BufferAfterMinutes, "is_active": active,
	}
}

func (h *Handlers) renderServiceForm(w http.ResponseWriter, r *http.Request, status int, view serviceFormView,
	in service.ServiceInput, errs map[string]string) {
	title := "Add a service"
	if view.Service != nil {
		title = "Edit " + view.Service.Name
	}
	p := h.page(r, title)
	p.Form = serviceFormValues(in)
	p.Errors = errs
	p.Data = view
	h.Renderer.Render(w, status, "service_form", p)
}

// NewServiceForm shows the form for adding a service to an owned business.
func (h *Handlers) NewServiceForm(w http.ResponseWriter, r *http.Request) {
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
	h.renderServiceForm(w, r, http.StatusOK, serviceFormView{Business: b},
		service.ServiceInput{DurationMinutes: "30", BufferBeforeMinutes: "0", BufferAfterMinutes: "0", Active: true}, nil)
}

// CreateService adds a service to an owned business.
func (h *Handlers) CreateService(w http.ResponseWriter, r *http.Request) {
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
	in := serviceInputFrom(r)
	_, err := h.Catalog.Create(r.Context(), ownerID, id, in)
	var ve *service.ValidationError
	if errors.As(err, &ve) {
		b, gerr := h.Businesses.Get(r.Context(), ownerID, id)
		if gerr != nil {
			h.serviceError(w, r, gerr)
			return
		}
		h.renderServiceForm(w, r, http.StatusUnprocessableEntity, serviceFormView{Business: b}, in, ve.Fields)
		return
	}
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	http.Redirect(w, r, manageURL(id, "service-created"), http.StatusSeeOther)
}

// serviceIDs parses the business and service IDs from the path.
func serviceIDs(r *http.Request) (businessID, serviceID int64, ok bool) {
	businessID, ok1 := pathID(r, "id")
	serviceID, ok2 := pathID(r, "serviceID")
	return businessID, serviceID, ok1 && ok2
}

// EditServiceForm shows the form for editing a service.
func (h *Handlers) EditServiceForm(w http.ResponseWriter, r *http.Request) {
	id, sid, ok := serviceIDs(r)
	if !ok {
		h.NotFound(w, r)
		return
	}
	b, svc, err := h.Catalog.Get(r.Context(), middleware.UserFrom(r.Context()).ID, id, sid)
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	h.renderServiceForm(w, r, http.StatusOK, serviceFormView{Business: b, Service: svc}, service.InputFromService(svc), nil)
}

// UpdateService saves a service.
func (h *Handlers) UpdateService(w http.ResponseWriter, r *http.Request) {
	id, sid, ok := serviceIDs(r)
	if !ok {
		h.NotFound(w, r)
		return
	}
	if err := parseForm(w, r); err != nil {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}
	ownerID := middleware.UserFrom(r.Context()).ID
	in := serviceInputFrom(r)
	_, err := h.Catalog.Update(r.Context(), ownerID, id, sid, in)
	var ve *service.ValidationError
	if errors.As(err, &ve) {
		b, svc, gerr := h.Catalog.Get(r.Context(), ownerID, id, sid)
		if gerr != nil {
			h.serviceError(w, r, gerr)
			return
		}
		h.renderServiceForm(w, r, http.StatusUnprocessableEntity, serviceFormView{Business: b, Service: svc}, in, ve.Fields)
		return
	}
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	http.Redirect(w, r, manageURL(id, "service-updated"), http.StatusSeeOther)
}

// SetServiceStatus activates or deactivates a service.
func (h *Handlers) SetServiceStatus(w http.ResponseWriter, r *http.Request) {
	id, sid, ok := serviceIDs(r)
	if !ok {
		h.NotFound(w, r)
		return
	}
	if err := parseForm(w, r); err != nil {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}
	active := r.PostForm.Get("active") == "true"
	if err := h.Catalog.SetActive(r.Context(), middleware.UserFrom(r.Context()).ID, id, sid, active); err != nil {
		h.serviceError(w, r, err)
		return
	}
	notice := "service-deactivated"
	if active {
		notice = "service-activated"
	}
	http.Redirect(w, r, manageURL(id, notice), http.StatusSeeOther)
}

// DeleteService permanently removes a service.
func (h *Handlers) DeleteService(w http.ResponseWriter, r *http.Request) {
	id, sid, ok := serviceIDs(r)
	if !ok {
		h.NotFound(w, r)
		return
	}
	err := h.Catalog.Delete(r.Context(), middleware.UserFrom(r.Context()).ID, id, sid)
	if errors.Is(err, models.ErrServiceInUse) {
		h.renderManage(w, r, http.StatusConflict, id,
			"This service has appointments, so it can't be deleted. Deactivate it to hide it from customers instead.", "danger")
		return
	}
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	http.Redirect(w, r, manageURL(id, "service-deleted"), http.StatusSeeOther)
}
