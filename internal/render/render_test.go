package render_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nexusknox/bookly/internal/availability"
	"github.com/nexusknox/bookly/internal/models"
	"github.com/nexusknox/bookly/internal/render"
	"github.com/nexusknox/bookly/internal/service"
	"github.com/nexusknox/bookly/internal/testutil"
	"github.com/nexusknox/bookly/internal/validation"
	"github.com/nexusknox/bookly/web"
)

func newRenderer(t *testing.T) *render.Renderer {
	t.Helper()
	r, err := render.New(web.Templates(), testutil.DiscardLogger())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestAllPagesRender(t *testing.T) {
	r := newRenderer(t)
	user := &models.User{ID: 1, FullName: "Jane", Email: "jane@example.com", Role: models.RoleCustomer}
	biz := &models.Business{ID: 7, Name: "Émile's Barbers", Slug: "emile-s-barbers", Category: "barbershop",
		Status: models.BusinessActive, Currency: "USD", Timezone: "UTC", City: "Paris", Website: "https://example.com"}
	svc := models.Service{ID: 3, BusinessID: 7, Name: "Haircut", PriceCents: 2500, DurationMinutes: 30, BufferAfterMinutes: 10, IsActive: true}
	img := models.BusinessImage{ID: 4, BusinessID: 7, Filename: "0123456789abcdef0123456789abcdef.png", Caption: "Chairs"}
	pages := map[string]*render.PageData{
		"home":               {},
		"login":              {Form: map[string]string{"email": "a@b.co"}},
		"register":           {Errors: validation.Errors{"email": "bad"}},
		"customer_dashboard": {CurrentUser: user},
		"owner_dashboard":    {CurrentUser: user, Data: &service.OwnerDashboard{}},
		"business_form":      {CurrentUser: user, Data: struct{ Business *models.Business }{}},
		"service_form": {CurrentUser: user, Form: map[string]string{"is_active": "true"},
			Data: struct {
				Business *models.Business
				Service  *models.Service
			}{Business: biz}},
		"business_manage": {CurrentUser: user, Data: struct {
			*service.ManagedBusiness
			MaxUploadMB string
		}{&service.ManagedBusiness{Business: biz, Services: []models.Service{svc}, Images: []models.BusinessImage{img}, MaxImages: 12}, "5"}},
		"directory": {Data: struct {
			*service.DirectoryPage
			PrevURL, NextURL string
		}{&service.DirectoryPage{Businesses: []models.Business{*biz}, Total: 1, Page: 1, TotalPages: 1}, "", ""}},
		"business_profile": {Data: &service.BusinessProfile{Business: biz, Services: []models.Service{svc}, Images: []models.BusinessImage{img}}},
		"admin_dashboard":  {CurrentUser: user, Data: &service.AdminDashboard{}},
		"schedule": {CurrentUser: user, Form: map[string]string{"day_1_open": "true", "day_1_start": "09:00"},
			Errors: validation.Errors{"day_2": "bad", "break_start": "bad"}, Data: scheduleSettings(biz)},
		"availability": {Data: publicAvailability(biz, svc, availability.StatusOpen)},
		"error":        {Data: map[string]any{"Status": 404, "Heading": "Not found", "Message": "x"}},
	}
	for page, data := range pages {
		t.Run(page, func(t *testing.T) {
			rec := httptest.NewRecorder()
			r.Render(rec, http.StatusOK, page, data)
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d: %s", rec.Code, rec.Body)
			}
			if !strings.Contains(rec.Body.String(), "</html>") {
				t.Error("layout not rendered")
			}
		})
	}
}

func TestRenderEscapesUserInput(t *testing.T) {
	r := newRenderer(t)
	rec := httptest.NewRecorder()
	r.Render(rec, http.StatusOK, "login", &render.PageData{Form: map[string]string{"email": `"><script>alert(1)</script>`}})
	if strings.Contains(rec.Body.String(), "<script>alert(1)</script>") {
		t.Error("user input was not escaped")
	}
}

func TestRenderUnknownPage(t *testing.T) {
	r := newRenderer(t)
	rec := httptest.NewRecorder()
	r.Render(rec, http.StatusOK, "nope", nil)
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d", rec.Code)
	}
}

func TestBusinessPagesEscapeContent(t *testing.T) {
	r := newRenderer(t)
	evil := `<script>alert(1)</script>`
	biz := &models.Business{ID: 1, Name: evil, Slug: "x", Category: "other", Description: evil,
		Status: models.BusinessActive, Currency: "USD", Website: "javascript:alert(1)"}
	rec := httptest.NewRecorder()
	r.Render(rec, http.StatusOK, "business_profile", &render.PageData{Data: &service.BusinessProfile{Business: biz}})
	body := rec.Body.String()
	if strings.Contains(body, evil) {
		t.Error("business content was not escaped")
	}
	if strings.Contains(body, `href="javascript:`) {
		t.Error("unsafe URL was rendered as a link")
	}
	if !strings.Contains(body, "&lt;script&gt;") {
		t.Error("escaped business name missing from output")
	}
}

func scheduleSettings(b *models.Business) *service.ScheduleSettings {
	today := models.NewDate(2026, time.December, 14)
	s := &service.ScheduleSettings{Business: b, Today: today, MaxDate: today.AddDays(730),
		Closures: []models.Closure{
			{ID: 1, StartDate: today.AddDays(10), EndDate: today.AddDays(12), Reason: "Holidays <b>"},
			{ID: 2, StartDate: today.AddDays(20), EndDate: today.AddDays(20)},
		},
		SpecialHours: []models.SpecialHours{{ID: 3, Date: today.AddDays(5), StartMinute: 600, EndMinute: 720, Note: "Short day"}},
	}
	for _, wd := range models.WeekdayOrder {
		d := service.DaySchedule{Weekday: wd}
		if wd != time.Sunday {
			d.Open, d.StartMinute, d.EndMinute = true, 540, 1020
		}
		if wd == time.Monday {
			d.Breaks = []models.BreakPeriod{{ID: 4, Weekday: wd, StartMinute: 720, EndMinute: 780, Label: "Lunch"}}
		}
		s.Days = append(s.Days, d)
	}
	return s
}

func publicAvailability(b *models.Business, svc models.Service, status availability.Status) *service.PublicAvailability {
	today := models.NewDate(2026, time.December, 14)
	next := today.AddDays(1)
	p := &service.PublicAvailability{Business: b, Services: []models.Service{svc}, Service: &svc,
		Date: today, Today: today, LastDate: today.AddDays(60), NextDate: &next,
		Day: availability.Day{Date: today, Status: status}}
	if status == availability.StatusOpen {
		start := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
		p.Day.Slots = []availability.Slot{{Start: start, End: start.Add(30 * time.Minute)}, {Start: start.Add(time.Hour), End: start.Add(90 * time.Minute)}}
	} else {
		p.NextOpen = &next
	}
	return p
}

func TestSchedulePageShowsSettings(t *testing.T) {
	r := newRenderer(t)
	biz := &models.Business{ID: 7, Name: "Fresh Cuts", Slug: "fresh-cuts", Status: models.BusinessActive, Timezone: "Europe/Paris"}
	rec := httptest.NewRecorder()
	r.Render(rec, http.StatusOK, "schedule", &render.PageData{
		Form:   map[string]string{"day_1_open": "true", "day_1_start": "09:00", "day_1_end": "17:00"},
		Errors: validation.Errors{"day_2": "Enter an opening and a closing time."},
		Data:   scheduleSettings(biz),
	})
	html := rec.Body.String()
	for _, want := range []string{
		`name="day_1_open" value="true" checked`, `name="day_1_start"`, `value="09:00"`,
		"Enter an opening and a closing time.", "Europe/Paris", "Mon 14 Dec 2026",
		"Lunch", "12:00–13:00", "Thu 24 Dec 2026 – Sat 26 Dec 2026", "Holidays &lt;b&gt;", "Sat 19 Dec 2026",
		`action="/dashboard/businesses/7/schedule/breaks/4/delete"`, `min="2026-12-14"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("schedule page missing %q", want)
		}
	}
	if strings.Contains(html, `name="day_0_open" value="true" checked`) {
		t.Error("Sunday should not be checked")
	}
}

func TestAvailabilityPageStates(t *testing.T) {
	r := newRenderer(t)
	biz := &models.Business{ID: 7, Name: "Fresh Cuts", Slug: "fresh-cuts", Status: models.BusinessActive, Timezone: "UTC", Currency: "USD", BookingRules: models.DefaultBookingRules}
	svc := models.Service{ID: 3, BusinessID: 7, Name: "Haircut", PriceCents: 2500, DurationMinutes: 30, IsActive: true}
	cases := map[availability.Status]string{
		availability.StatusOpen:        "09:00",
		availability.StatusClosed:      "closed on this day",
		availability.StatusFullyBooked: "fully booked",
		availability.StatusNoTimes:     "No more times",
		availability.StatusTooFar:      "up to 60 days ahead",
		availability.StatusPast:        "has passed",
	}
	for status, want := range cases {
		rec := httptest.NewRecorder()
		r.Render(rec, http.StatusOK, "availability", &render.PageData{Data: publicAvailability(biz, svc, status)})
		html := rec.Body.String()
		if !strings.Contains(html, want) {
			t.Errorf("%s: missing %q", status, want)
		}
		if status != availability.StatusOpen && !strings.Contains(html, fmt.Sprintf("date=%s", "2026-12-15")) {
			t.Errorf("%s: missing next available link", status)
		}
	}
	rec := httptest.NewRecorder()
	r.Render(rec, http.StatusOK, "availability", &render.PageData{Data: &service.PublicAvailability{Business: biz}})
	if !strings.Contains(rec.Body.String(), "hasn't published any services") {
		t.Error("empty state missing")
	}
}
