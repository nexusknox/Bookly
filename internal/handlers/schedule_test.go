package handlers_test

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/nexusknox/bookly/internal/models"
)

// allWeekHours opens every day from start to end on the weekly hours form.
func allWeekHours(start, end string) url.Values {
	v := url.Values{}
	for wd := 0; wd < 7; wd++ {
		k := fmt.Sprintf("day_%d", wd)
		v.Set(k+"_open", "true")
		v.Set(k+"_start", start)
		v.Set(k+"_end", end)
	}
	return v
}

// nairobiDate returns the date n days from now in Africa/Nairobi, the time
// zone of businesses created by createBusiness.
func nairobiDate(t *testing.T, a *app, n int) models.Date {
	t.Helper()
	loc, err := time.LoadLocation("Africa/Nairobi")
	if err != nil {
		t.Fatal(err)
	}
	return models.DateOf(a.clock.Now().In(loc)).AddDays(n)
}

func TestOwnerConfiguresSchedule(t *testing.T) {
	a := newApp(t)
	c, owner := signUpOwner(t, a, "owner@example.com")
	b := createBusiness(t, a, c, owner, "Fresh Cuts")
	base := a.server.URL + fmt.Sprintf("/dashboard/businesses/%d/schedule", b.ID)
	redirect := func(notice string) string {
		return fmt.Sprintf("/dashboard/businesses/%d/schedule?notice=%s", b.ID, notice)
	}

	page := get(t, c, base)
	if page.StatusCode != http.StatusOK || !strings.Contains(body(t, page), "Weekly working hours") {
		t.Fatalf("schedule page status %d", page.StatusCode)
	}
	if !strings.Contains(body(t, get(t, c, a.server.URL+fmt.Sprintf("/dashboard/businesses/%d", b.ID))), "/schedule") {
		t.Error("management page does not link to the schedule")
	}

	// Weekly hours: Monday–Friday 09:00–17:00.
	hours := url.Values{}
	for wd := 1; wd <= 5; wd++ {
		k := fmt.Sprintf("day_%d", wd)
		hours.Set(k+"_open", "true")
		hours.Set(k+"_start", "09:00")
		hours.Set(k+"_end", "17:00")
	}
	expectRedirect(t, post(t, c, base+"/hours", hours), redirect("hours-saved"))
	html := body(t, get(t, c, base+"?notice=hours-saved"))
	if !strings.Contains(html, "Working hours saved.") || !strings.Contains(html, `name="day_1_open" value="true" checked`) ||
		strings.Contains(html, `name="day_0_open" value="true" checked`) {
		t.Error("saved hours not shown")
	}

	// Invalid hours keep the submitted values and show the error.
	hours.Set("day_2_end", "08:00")
	resp := post(t, c, base+"/hours", hours)
	html = body(t, resp)
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(html, "closing after opening") || !strings.Contains(html, `value="08:00"`) {
		t.Errorf("invalid hours: status %d", resp.StatusCode)
	}

	// Breaks.
	expectRedirect(t, post(t, c, base+"/breaks", url.Values{"break_weekday": {"1"}, "break_start": {"12:00"},
		"break_end": {"13:00"}, "break_label": {"Lunch"}}), redirect("break-added"))
	resp = post(t, c, base+"/breaks", url.Values{"break_weekday": {"0"}, "break_start": {"12:00"}, "break_end": {"13:00"}})
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body(t, resp), "within the opening hours for Sunday") {
		t.Errorf("break on a closed day: status %d", resp.StatusCode)
	}
	breaks, _ := a.store.Schedules().Breaks(context.Background(), b.ID)
	if len(breaks) != 1 || breaks[0].Label != "Lunch" {
		t.Fatalf("breaks = %+v", breaks)
	}
	expectRedirect(t, post(t, c, base+fmt.Sprintf("/breaks/%d/delete", breaks[0].ID), nil), redirect("break-removed"))

	// Closures and special hours.
	tomorrow, nextWeek := nairobiDate(t, a, 1), nairobiDate(t, a, 7)
	expectRedirect(t, post(t, c, base+"/closures", url.Values{"closure_start": {tomorrow.String()},
		"closure_end": {tomorrow.AddDays(2).String()}, "closure_reason": {"Team retreat"}}), redirect("closure-added"))
	resp = post(t, c, base+"/closures", url.Values{"closure_start": {nairobiDate(t, a, -1).String()}})
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body(t, resp), "cannot start in the past") {
		t.Errorf("past closure: status %d", resp.StatusCode)
	}
	expectRedirect(t, post(t, c, base+"/special-hours", url.Values{"special_date": {nextWeek.String()},
		"special_start": {"10:00"}, "special_end": {"14:00"}, "special_note": {"Short day"}}), redirect("special-added"))
	html = body(t, get(t, c, base))
	if !strings.Contains(html, "Team retreat") || !strings.Contains(html, "Short day") || !strings.Contains(html, nextWeek.Label()) {
		t.Error("closure or special hours not listed")
	}
	closures, _ := a.store.Schedules().Closures(context.Background(), b.ID, tomorrow, tomorrow)
	special, _ := a.store.Schedules().SpecialHours(context.Background(), b.ID, nextWeek, nextWeek)
	expectRedirect(t, post(t, c, base+fmt.Sprintf("/closures/%d/delete", closures[0].ID), nil), redirect("closure-removed"))
	expectRedirect(t, post(t, c, base+fmt.Sprintf("/special-hours/%d/delete", special[0].ID), nil), redirect("special-removed"))

	// Booking rules.
	expectRedirect(t, post(t, c, base+"/rules", url.Values{"min_notice_minutes": {"30"}, "max_advance_days": {"14"},
		"slot_interval_minutes": {"20"}}), redirect("rules-saved"))
	stored, _ := a.store.Businesses().GetByID(context.Background(), b.ID)
	if stored.BookingRules != (models.BookingRules{MinNoticeMinutes: 30, MaxAdvanceDays: 14, SlotIntervalMinutes: 20}) {
		t.Errorf("rules = %+v", stored.BookingRules)
	}
	resp = post(t, c, base+"/rules", url.Values{"min_notice_minutes": {"30"}, "max_advance_days": {"9999"}, "slot_interval_minutes": {"20"}})
	if html := body(t, resp); resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(html, "between 1 and 730 days") || !strings.Contains(html, `value="9999"`) {
		t.Errorf("invalid rules: status %d", resp.StatusCode)
	}
}

func TestScheduleAccessControl(t *testing.T) {
	a := newApp(t)
	alice, aliceUser := signUpOwner(t, a, "alice@example.com")
	bob, _ := signUpOwner(t, a, "bob@example.com")
	b := createBusiness(t, a, alice, aliceUser, "Alice Cuts")
	expectRedirect(t, post(t, alice, a.server.URL+fmt.Sprintf("/dashboard/businesses/%d/schedule/hours", b.ID),
		allWeekHours("09:00", "17:00")), fmt.Sprintf("/dashboard/businesses/%d/schedule?notice=hours-saved", b.ID))
	expectRedirect(t, post(t, alice, a.server.URL+fmt.Sprintf("/dashboard/businesses/%d/schedule/breaks", b.ID),
		url.Values{"break_weekday": {"1"}, "break_start": {"12:00"}, "break_end": {"13:00"}}),
		fmt.Sprintf("/dashboard/businesses/%d/schedule?notice=break-added", b.ID))
	breaks, _ := a.store.Schedules().Breaks(context.Background(), b.ID)

	base := a.server.URL + fmt.Sprintf("/dashboard/businesses/%d/schedule", b.ID)
	// Another owner gets 404 for every schedule endpoint and changes nothing.
	if resp := get(t, bob, base); resp.StatusCode != http.StatusNotFound {
		t.Errorf("GET as other owner: %d", resp.StatusCode)
	}
	for path, form := range map[string]url.Values{
		"/hours":         allWeekHours("00:00", "00:00"),
		"/rules":         {"min_notice_minutes": {"0"}, "max_advance_days": {"1"}, "slot_interval_minutes": {"5"}},
		"/breaks":        {"break_weekday": {"2"}, "break_start": {"12:00"}, "break_end": {"13:00"}},
		"/closures":      {"closure_start": {nairobiDate(t, a, 1).String()}},
		"/special-hours": {"special_date": {nairobiDate(t, a, 1).String()}, "special_start": {"10:00"}, "special_end": {"11:00"}},
		fmt.Sprintf("/breaks/%d/delete", breaks[0].ID): nil,
	} {
		if resp := post(t, bob, base+path, form); resp.StatusCode != http.StatusNotFound {
			t.Errorf("POST %s as other owner: %d", path, resp.StatusCode)
		}
	}
	if got, _ := a.store.Schedules().Breaks(context.Background(), b.ID); len(got) != 1 {
		t.Error("other owner changed breaks")
	}
	if got, _ := a.store.Schedules().WeeklyHours(context.Background(), b.ID); len(got) != 7 || got[0].StartMinute != 540 {
		t.Errorf("other owner changed hours: %+v", got)
	}

	// Customers are forbidden; guests are sent to log in.
	customer := a.client(t)
	expectRedirect(t, post(t, customer, a.server.URL+"/register", registerForm("cust@example.com", "customer")), "/dashboard/customer")
	if resp := get(t, customer, base); resp.StatusCode != http.StatusForbidden {
		t.Errorf("customer: %d", resp.StatusCode)
	}
	if resp := get(t, a.client(t), base); resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(resp.Header.Get("Location"), "/login") {
		t.Errorf("guest: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
}

func TestPublicAvailabilityPage(t *testing.T) {
	a := newApp(t)
	c, owner := signUpOwner(t, a, "owner@example.com")
	b := createBusiness(t, a, c, owner, "Fresh Cuts")
	expectRedirect(t, post(t, c, a.server.URL+fmt.Sprintf("/dashboard/businesses/%d/services", b.ID),
		serviceForm("Haircut", "20", "30")), fmt.Sprintf("/dashboard/businesses/%d?notice=service-created", b.ID))
	svcs, _ := a.store.Services().ListByBusiness(context.Background(), b.ID, true)
	base := a.server.URL + fmt.Sprintf("/dashboard/businesses/%d/schedule", b.ID)
	// Open around the clock so the test does not depend on the time of day.
	post(t, c, base+"/hours", allWeekHours("00:00", "00:00"))
	post(t, c, base+"/rules", url.Values{"min_notice_minutes": {"0"}, "max_advance_days": {"30"}, "slot_interval_minutes": {"60"}})

	tomorrow := nairobiDate(t, a, 1)
	pageURL := func(query string) string {
		return a.server.URL + "/businesses/fresh-cuts/availability" + query
	}
	guest := a.client(t)
	resp := get(t, guest, pageURL(fmt.Sprintf("?service=%d&date=%s", svcs[0].ID, tomorrow)))
	html := body(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	// The service has 5 minutes of preparation and 10 of clean-up, so the
	// first hourly slot is 01:00 and the last is 23:00.
	for _, want := range []string{"Haircut", tomorrow.LongLabel(), ">01:00<", ">12:00<", ">23:00<", "Africa/Nairobi"} {
		if !strings.Contains(html, want) {
			t.Errorf("availability page missing %q", want)
		}
	}
	if strings.Contains(html, ">00:00<") {
		t.Error("00:00 offered although preparation time would start before opening")
	}

	// The public profile links to the availability page.
	if !strings.Contains(body(t, get(t, guest, a.server.URL+"/businesses/fresh-cuts")), "/businesses/fresh-cuts/availability") {
		t.Error("profile does not link to availability")
	}

	// Closed dates are shown as closed, with a link to the next open day.
	post(t, c, base+"/closures", url.Values{"closure_start": {tomorrow.String()}})
	html = body(t, get(t, guest, pageURL("?date="+tomorrow.String())))
	if !strings.Contains(html, "closed on this day") || !strings.Contains(html, "date="+tomorrow.AddDays(1).String()) {
		t.Error("closure not shown")
	}

	for name, query := range map[string]string{
		"unknown service":   "?service=99999",
		"malformed service": "?service=abc",
	} {
		if resp := get(t, guest, pageURL(query)); resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %d", name, resp.StatusCode)
		}
	}
	if resp := get(t, guest, a.server.URL+"/businesses/no-such-shop/availability"); resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown business: %d", resp.StatusCode)
	}
	post(t, c, a.server.URL+fmt.Sprintf("/dashboard/businesses/%d/status", b.ID), url.Values{"active": {"false"}})
	if resp := get(t, guest, pageURL("")); resp.StatusCode != http.StatusNotFound {
		t.Errorf("inactive business: %d", resp.StatusCode)
	}
}

func TestDeletingBookedServiceIsRefused(t *testing.T) {
	a := newApp(t)
	c, owner := signUpOwner(t, a, "owner@example.com")
	b := createBusiness(t, a, c, owner, "Fresh Cuts")
	post(t, c, a.server.URL+fmt.Sprintf("/dashboard/businesses/%d/services", b.ID), serviceForm("Haircut", "20", "30"))
	svcs, _ := a.store.Services().ListByBusiness(context.Background(), b.ID, false)
	start := time.Now().Add(48 * time.Hour).Truncate(time.Hour)
	if err := a.store.Appointments().CreateIfFree(context.Background(), &models.Appointment{
		BusinessID: b.ID, ServiceID: svcs[0].ID, CustomerID: owner.ID, StartsAt: start, EndsAt: start.Add(30 * time.Minute),
		BlockedFrom: start, BlockedUntil: start.Add(30 * time.Minute)}); err != nil {
		t.Fatal(err)
	}

	resp := post(t, c, a.server.URL+fmt.Sprintf("/dashboard/businesses/%d/services/%d/delete", b.ID, svcs[0].ID), nil)
	if resp.StatusCode != http.StatusConflict || !strings.Contains(body(t, resp), "Deactivate it") {
		t.Errorf("status %d", resp.StatusCode)
	}
	if left, _ := a.store.Services().ListByBusiness(context.Background(), b.ID, false); len(left) != 1 {
		t.Error("booked service was deleted")
	}
}
