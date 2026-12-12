package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/nexusknox/bookly/internal/middleware"
	"github.com/nexusknox/bookly/internal/models"
	"github.com/nexusknox/bookly/internal/service"
)

// scheduleNotices are the confirmations shown on the schedule page after a
// redirect. Only these keys are displayed.
var scheduleNotices = map[string]string{
	"hours-saved":     "Working hours saved.",
	"rules-saved":     "Booking rules saved.",
	"break-added":     "Break added.",
	"break-removed":   "Break removed.",
	"closure-added":   "Closed dates added. No bookings will be offered on them.",
	"closure-removed": "Closed dates removed.",
	"special-added":   "Special hours added.",
	"special-removed": "Special hours removed.",
}

// scheduleURL returns the schedule page of a business, with an optional notice.
func scheduleURL(businessID int64, notice string) string {
	u := fmt.Sprintf("/dashboard/businesses/%d/schedule", businessID)
	if notice != "" {
		u += "?notice=" + notice
	}
	return u
}

// weeklyHoursKeys lists the form fields of the weekly hours form.
func weeklyHoursKeys() []string {
	var keys []string
	for wd := time.Sunday; wd <= time.Saturday; wd++ {
		k := service.DayField(wd)
		keys = append(keys, k+"_open", k+"_start", k+"_end")
	}
	return keys
}

// scheduleFormValues returns the stored settings as form values.
func scheduleFormValues(s *service.ScheduleSettings) map[string]string {
	f := map[string]string{"break_weekday": strconv.Itoa(int(time.Monday))}
	for _, d := range s.Days {
		if !d.Open {
			continue
		}
		k := service.DayField(d.Weekday)
		f[k+"_open"], f[k+"_start"], f[k+"_end"] = "true", models.ClockInput(d.StartMinute), models.ClockInput(d.EndMinute)
	}
	rules := service.InputFromRules(s.Business.BookingRules)
	f["min_notice_minutes"] = rules.MinNoticeMinutes
	f["max_advance_days"] = rules.MaxAdvanceDays
	f["slot_interval_minutes"] = rules.SlotIntervalMinutes
	return f
}

// renderSchedule renders the schedule page. submitted holds the values of
// a rejected form, which replace the stored ones so nothing typed is lost.
func (h *Handlers) renderSchedule(w http.ResponseWriter, r *http.Request, status int, businessID int64,
	submitted, errs map[string]string, alert, alertKind string) {
	settings, err := h.Schedules.Settings(r.Context(), middleware.UserFrom(r.Context()).ID, businessID)
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	form := scheduleFormValues(settings)
	for k, v := range submitted {
		form[k] = v
	}
	p := h.page(r, "Schedule · "+settings.Business.Name)
	p.Form, p.Errors, p.Data = form, errs, settings
	p.Alert, p.AlertKind = alert, alertKind
	h.Renderer.Render(w, status, "schedule", p)
}

// ShowSchedule shows the schedule and booking rules of an owned business.
func (h *Handlers) ShowSchedule(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		h.NotFound(w, r)
		return
	}
	var alert, kind string
	if msg, ok := scheduleNotices[r.URL.Query().Get("notice")]; ok {
		alert, kind = msg, "success"
	}
	h.renderSchedule(w, r, http.StatusOK, id, nil, nil, alert, kind)
}

// scheduleForm handles a schedule form: it runs save with the signed-in
// owner and business IDs, then redirects with notice, or re-renders the
// page with the submitted values of keys and the validation errors.
func (h *Handlers) scheduleForm(w http.ResponseWriter, r *http.Request, notice string, keys []string,
	save func(ownerID, businessID int64) error) {
	id, ok := pathID(r, "id")
	if !ok {
		h.NotFound(w, r)
		return
	}
	if err := parseForm(w, r); err != nil {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}
	err := save(middleware.UserFrom(r.Context()).ID, id)
	var ve *service.ValidationError
	if errors.As(err, &ve) {
		submitted := map[string]string{}
		for _, k := range keys {
			submitted[k] = r.PostForm.Get(k)
		}
		h.renderSchedule(w, r, http.StatusUnprocessableEntity, id, submitted, ve.Fields,
			"Please correct the highlighted fields.", "danger")
		return
	}
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	http.Redirect(w, r, scheduleURL(id, notice), http.StatusSeeOther)
}

// scheduleDelete handles a schedule item's delete button.
func (h *Handlers) scheduleDelete(w http.ResponseWriter, r *http.Request, notice string,
	del func(ownerID, businessID, itemID int64) error) {
	id, ok := pathID(r, "id")
	itemID, ok2 := pathID(r, "itemID")
	if !ok || !ok2 {
		h.NotFound(w, r)
		return
	}
	if err := del(middleware.UserFrom(r.Context()).ID, id, itemID); err != nil {
		h.serviceError(w, r, err)
		return
	}
	http.Redirect(w, r, scheduleURL(id, notice), http.StatusSeeOther)
}

// SaveWorkingHours replaces the weekly working hours.
func (h *Handlers) SaveWorkingHours(w http.ResponseWriter, r *http.Request) {
	h.scheduleForm(w, r, "hours-saved", weeklyHoursKeys(), func(ownerID, businessID int64) error {
		var in service.WeeklyHoursInput
		for wd := time.Sunday; wd <= time.Saturday; wd++ {
			k := service.DayField(wd)
			in[wd] = service.DayHoursInput{
				Open:  r.PostForm.Get(k+"_open") == "true",
				Start: r.PostForm.Get(k + "_start"),
				End:   r.PostForm.Get(k + "_end"),
			}
		}
		return h.Schedules.SaveWeeklyHours(r.Context(), ownerID, businessID, in)
	})
}

// SaveBookingRules saves the minimum notice, booking window and slot interval.
func (h *Handlers) SaveBookingRules(w http.ResponseWriter, r *http.Request) {
	keys := []string{"min_notice_minutes", "max_advance_days", "slot_interval_minutes"}
	h.scheduleForm(w, r, "rules-saved", keys, func(ownerID, businessID int64) error {
		f := r.PostForm
		return h.Schedules.SaveBookingRules(r.Context(), ownerID, businessID, service.BookingRulesInput{
			MinNoticeMinutes:    f.Get("min_notice_minutes"),
			MaxAdvanceDays:      f.Get("max_advance_days"),
			SlotIntervalMinutes: f.Get("slot_interval_minutes"),
		})
	})
}

// AddBreak adds a recurring break.
func (h *Handlers) AddBreak(w http.ResponseWriter, r *http.Request) {
	keys := []string{"break_weekday", "break_start", "break_end", "break_label"}
	h.scheduleForm(w, r, "break-added", keys, func(ownerID, businessID int64) error {
		f := r.PostForm
		_, err := h.Schedules.AddBreak(r.Context(), ownerID, businessID, service.BreakInput{
			Weekday: f.Get("break_weekday"), Start: f.Get("break_start"), End: f.Get("break_end"), Label: f.Get("break_label"),
		})
		return err
	})
}

// DeleteBreak removes a recurring break.
func (h *Handlers) DeleteBreak(w http.ResponseWriter, r *http.Request) {
	h.scheduleDelete(w, r, "break-removed", func(ownerID, businessID, itemID int64) error {
		return h.Schedules.DeleteBreak(r.Context(), ownerID, businessID, itemID)
	})
}

// AddClosure marks dates as closed.
func (h *Handlers) AddClosure(w http.ResponseWriter, r *http.Request) {
	keys := []string{"closure_start", "closure_end", "closure_reason"}
	h.scheduleForm(w, r, "closure-added", keys, func(ownerID, businessID int64) error {
		f := r.PostForm
		_, err := h.Schedules.AddClosure(r.Context(), ownerID, businessID, service.ClosureInput{
			StartDate: f.Get("closure_start"), EndDate: f.Get("closure_end"), Reason: f.Get("closure_reason"),
		})
		return err
	})
}

// DeleteClosure reopens closed dates.
func (h *Handlers) DeleteClosure(w http.ResponseWriter, r *http.Request) {
	h.scheduleDelete(w, r, "closure-removed", func(ownerID, businessID, itemID int64) error {
		return h.Schedules.DeleteClosure(r.Context(), ownerID, businessID, itemID)
	})
}

// AddSpecialHours adds opening hours for a specific date.
func (h *Handlers) AddSpecialHours(w http.ResponseWriter, r *http.Request) {
	keys := []string{"special_date", "special_start", "special_end", "special_note"}
	h.scheduleForm(w, r, "special-added", keys, func(ownerID, businessID int64) error {
		f := r.PostForm
		_, err := h.Schedules.AddSpecialHours(r.Context(), ownerID, businessID, service.SpecialHoursInput{
			Date: f.Get("special_date"), Start: f.Get("special_start"), End: f.Get("special_end"), Note: f.Get("special_note"),
		})
		return err
	})
}

// DeleteSpecialHours removes special hours.
func (h *Handlers) DeleteSpecialHours(w http.ResponseWriter, r *http.Request) {
	h.scheduleDelete(w, r, "special-removed", func(ownerID, businessID, itemID int64) error {
		return h.Schedules.DeleteSpecialHours(r.Context(), ownerID, businessID, itemID)
	})
}

// ShowAvailability lists the free appointment times of a service on a
// date: GET /businesses/{slug}/availability?service={id}&date=YYYY-MM-DD.
func (h *Handlers) ShowAvailability(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var serviceID int64
	if raw := q.Get("service"); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			h.NotFound(w, r)
			return
		}
		serviceID = id
	}
	page, err := h.Availability.ForCustomers(r.Context(), r.PathValue("slug"), serviceID, q.Get("date"))
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	p := h.page(r, "Available times · "+page.Business.Name)
	p.Data = page
	h.Renderer.Render(w, http.StatusOK, "availability", p)
}
