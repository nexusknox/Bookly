package service_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nexusknox/bookly/internal/availability"
	"github.com/nexusknox/bookly/internal/models"
	"github.com/nexusknox/bookly/internal/service"
	"github.com/nexusknox/bookly/internal/testutil"
)

type availabilityFixture struct {
	svc      *service.AvailabilityService
	store    *testutil.MemoryStore
	clock    *testutil.Clock
	biz      models.Business
	haircut  *models.Service // 30 min + 10 min clean-up
	coloring *models.Service // 120 min
	customer *models.User
	ny       *time.Location
}

// newAvailabilityFixture sets up an active business in New York open
// Monday–Friday 09:00–17:00 with the default booking rules (60 minutes'
// notice, 60 days ahead, 15-minute slots). The clock is Monday 14 December
// 2026, 07:00 in New York.
func newAvailabilityFixture(t *testing.T) *availabilityFixture {
	t.Helper()
	ctx := context.Background()
	store := testutil.NewMemoryStore()
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	f := &availabilityFixture{store: store, ny: ny,
		clock: testutil.NewClock(time.Date(2026, time.December, 14, 7, 0, 0, 0, ny))}
	f.biz = store.Businesses().Add(models.Business{OwnerID: ownerID, Name: "Fresh Cuts", Slug: "fresh-cuts",
		Status: models.BusinessActive, Timezone: "America/New_York", Currency: "USD"})

	var hours []models.WorkingHours
	for wd := time.Monday; wd <= time.Friday; wd++ {
		hours = append(hours, models.WorkingHours{Weekday: wd, StartMinute: 9 * 60, EndMinute: 17 * 60})
	}
	if err := store.Schedules().ReplaceWeeklyHours(ctx, f.biz.ID, hours); err != nil {
		t.Fatal(err)
	}
	f.haircut = &models.Service{BusinessID: f.biz.ID, Name: "Haircut", PriceCents: 2500, DurationMinutes: 30, BufferAfterMinutes: 10, IsActive: true}
	f.coloring = &models.Service{BusinessID: f.biz.ID, Name: "Coloring", PriceCents: 9000, DurationMinutes: 120, IsActive: true}
	for _, s := range []*models.Service{f.haircut, f.coloring} {
		if err := store.Services().Create(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	f.customer = &models.User{Email: "c@example.com", FullName: "C", Role: models.RoleCustomer, Status: models.UserActive}
	if err := store.Create(ctx, f.customer); err != nil {
		t.Fatal(err)
	}
	f.svc = service.NewAvailabilityService(store.Businesses(), store.Services(), store.Schedules(), store.Appointments(),
		testutil.DiscardLogger(), f.clock.Now)
	return f
}

func (f *availabilityFixture) at(day, hour, minute int) time.Time {
	return time.Date(2026, time.December, day, hour, minute, 0, 0, f.ny)
}

func slotTimes(d availability.Day) []string {
	out := make([]string, len(d.Slots))
	for i, s := range d.Slots {
		out[i] = s.Start.Format("15:04")
	}
	return out
}

func TestForCustomersListsSlots(t *testing.T) {
	f := newAvailabilityFixture(t)
	ctx := context.Background()

	page, err := f.svc.ForCustomers(ctx, "fresh-cuts", f.haircut.ID, "2026-12-14")
	if err != nil {
		t.Fatal(err)
	}
	got := slotTimes(page.Day)
	if page.Day.Status != availability.StatusOpen || got[0] != "09:00" || got[1] != "09:15" || got[len(got)-1] != "16:15" {
		t.Errorf("slots = %v", got)
	}
	if page.Service.ID != f.haircut.ID || len(page.Services) != 2 {
		t.Errorf("service selection: %+v", page.Service)
	}
	if page.Today != models.NewDate(2026, 12, 14) || page.LastDate != models.NewDate(2027, 2, 12) {
		t.Errorf("today %s, last %s", page.Today, page.LastDate)
	}
	if page.PrevDate != nil || page.NextDate == nil || *page.NextDate != models.NewDate(2026, 12, 15) {
		t.Errorf("prev %v next %v", page.PrevDate, page.NextDate)
	}

	// The minimum notice applies to today: at 10:20 nothing before 11:30.
	f.clock.Advance(3*time.Hour + 20*time.Minute)
	page, _ = f.svc.ForCustomers(ctx, "fresh-cuts", f.haircut.ID, "")
	if got := slotTimes(page.Day); got[0] != "11:30" {
		t.Errorf("with notice, first slot = %s", got[0])
	}
}

func TestForCustomersNormalisesInput(t *testing.T) {
	f := newAvailabilityFixture(t)
	ctx := context.Background()

	// No service chosen: the first active service (by name) is used.
	page, err := f.svc.ForCustomers(ctx, "fresh-cuts", 0, "not-a-date")
	if err != nil || page.Service.ID != f.coloring.ID || page.Date != page.Today {
		t.Fatalf("defaults: %+v %v", page, err)
	}
	// Past dates show today.
	if page, _ := f.svc.ForCustomers(ctx, "fresh-cuts", 0, "2026-12-01"); page.Date != page.Today {
		t.Errorf("past date became %s", page.Date)
	}
	// Dates beyond the window are reported as such.
	page, _ = f.svc.ForCustomers(ctx, "fresh-cuts", 0, "2027-03-01")
	if page.Day.Status != availability.StatusTooFar || page.NextDate != nil {
		t.Errorf("beyond window: %s next=%v", page.Day.Status, page.NextDate)
	}

	for name, call := range map[string]func() error{
		"unknown service": func() error { _, err := f.svc.ForCustomers(ctx, "fresh-cuts", 9999, ""); return err },
		"unknown slug":    func() error { _, err := f.svc.ForCustomers(ctx, "nope", 0, ""); return err },
		"invalid slug":    func() error { _, err := f.svc.ForCustomers(ctx, "../x", 0, ""); return err },
	} {
		if err := call(); !errors.Is(err, models.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}

	if err := f.store.Services().SetActive(ctx, f.biz.ID, f.haircut.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.ForCustomers(ctx, "fresh-cuts", f.haircut.ID, ""); !errors.Is(err, models.ErrNotFound) {
		t.Errorf("inactive service: %v", err)
	}
	if err := f.store.Businesses().SetStatus(ctx, f.biz.ID, ownerID, models.BusinessInactive); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.ForCustomers(ctx, "fresh-cuts", 0, ""); !errors.Is(err, models.ErrNotFound) {
		t.Errorf("inactive business: %v", err)
	}
}

func TestForCustomersWithoutServices(t *testing.T) {
	f := newAvailabilityFixture(t)
	empty := f.store.Businesses().Add(models.Business{OwnerID: ownerID, Name: "Empty", Slug: "empty",
		Status: models.BusinessActive, Timezone: "UTC"})
	page, err := f.svc.ForCustomers(context.Background(), empty.Slug, 0, "")
	if err != nil || page.Service != nil || len(page.Services) != 0 {
		t.Errorf("business without services: %+v %v", page, err)
	}
}

func TestForCustomersFindsNextOpenDate(t *testing.T) {
	f := newAvailabilityFixture(t)
	ctx := context.Background()

	// Saturday is closed; the next open day is Monday.
	page, _ := f.svc.ForCustomers(ctx, "fresh-cuts", f.haircut.ID, "2026-12-19")
	if page.Day.Status != availability.StatusClosed || page.NextOpen == nil || *page.NextOpen != models.NewDate(2026, 12, 21) {
		t.Errorf("Saturday: %s next open %v", page.Day.Status, page.NextOpen)
	}

	// Book Tuesday solid with coloring appointments; Wednesday is next.
	for _, h := range []int{9, 11, 13, 15} {
		if _, err := f.svc.Reserve(ctx, f.customer, service.ReserveInput{
			BusinessID: f.biz.ID, ServiceID: f.coloring.ID, Start: f.at(15, h, 0)}); err != nil {
			t.Fatalf("reserve %d:00: %v", h, err)
		}
	}
	page, _ = f.svc.ForCustomers(ctx, "fresh-cuts", f.haircut.ID, "2026-12-15")
	if page.Day.Status != availability.StatusFullyBooked || len(page.Day.Slots) != 0 {
		t.Errorf("Tuesday: %s %v", page.Day.Status, slotTimes(page.Day))
	}
	if page.NextOpen == nil || *page.NextOpen != models.NewDate(2026, 12, 16) {
		t.Errorf("next open = %v", page.NextOpen)
	}
}

func TestForCustomersRespectsScheduleExceptions(t *testing.T) {
	f := newAvailabilityFixture(t)
	ctx := context.Background()
	sched := f.store.Schedules()
	sched.CreateBreak(ctx, &models.BreakPeriod{BusinessID: f.biz.ID, Weekday: time.Wednesday, StartMinute: 12 * 60, EndMinute: 13 * 60})
	sched.CreateClosure(ctx, &models.Closure{BusinessID: f.biz.ID, StartDate: models.NewDate(2026, 12, 24), EndDate: models.NewDate(2026, 12, 25)})
	sched.CreateSpecialHours(ctx, &models.SpecialHours{BusinessID: f.biz.ID, Date: models.NewDate(2026, 12, 19), StartMinute: 10 * 60, EndMinute: 12 * 60})

	page, _ := f.svc.ForCustomers(ctx, "fresh-cuts", f.coloring.ID, "2026-12-16")
	for _, s := range slotTimes(page.Day) {
		if s > "10:00" && s < "13:00" {
			t.Errorf("Wednesday slot %s overlaps the lunch break", s)
		}
	}
	if page, _ := f.svc.ForCustomers(ctx, "fresh-cuts", f.haircut.ID, "2026-12-24"); page.Day.Status != availability.StatusClosed {
		t.Errorf("closure: %s", page.Day.Status)
	}
	page, _ = f.svc.ForCustomers(ctx, "fresh-cuts", f.haircut.ID, "2026-12-19")
	if got := slotTimes(page.Day); len(got) == 0 || got[0] != "10:00" || got[len(got)-1] != "11:15" {
		t.Errorf("special Saturday hours: %v", got)
	}
}

func TestReserve(t *testing.T) {
	f := newAvailabilityFixture(t)
	ctx := context.Background()
	in := service.ReserveInput{BusinessID: f.biz.ID, ServiceID: f.haircut.ID, Start: f.at(15, 10, 0), Notes: " First visit \r\n"}

	appt, err := f.svc.Reserve(ctx, f.customer, in)
	if err != nil {
		t.Fatal(err)
	}
	want := models.Appointment{
		ID: appt.ID, BusinessID: f.biz.ID, ServiceID: f.haircut.ID, CustomerID: f.customer.ID,
		ServiceName: "Haircut", PriceCents: 2500, Currency: "USD", DurationMinutes: 30, BufferAfterMinutes: 10,
		StartsAt: f.at(15, 10, 0), EndsAt: f.at(15, 10, 30), BlockedFrom: f.at(15, 10, 0), BlockedUntil: f.at(15, 10, 40),
		Status: models.AppointmentPending, CustomerNotes: "First visit", CreatedAt: appt.CreatedAt, UpdatedAt: appt.UpdatedAt,
	}
	got := *appt
	for _, ts := range []*time.Time{&got.StartsAt, &got.EndsAt, &got.BlockedFrom, &got.BlockedUntil,
		&want.StartsAt, &want.EndsAt, &want.BlockedFrom, &want.BlockedUntil} {
		*ts = ts.UTC()
	}
	if got != want {
		t.Errorf("appointment = %+v\nwant          %+v", got, want)
	}

	// The slot disappears, and so do those whose own clean-up would run
	// into it (09:30) or that start before its clean-up ends (10:15, 10:30).
	page, _ := f.svc.ForCustomers(ctx, "fresh-cuts", f.haircut.ID, "2026-12-15")
	if slots := strings.Join(slotTimes(page.Day), " "); !strings.HasPrefix(slots, "09:00 09:15 10:45 11:00") {
		t.Errorf("slots after booking: %s", slots)
	}

	// Booking the same or an overlapping time again fails.
	if _, err := f.svc.Reserve(ctx, f.customer, in); !errors.Is(err, models.ErrSlotUnavailable) {
		t.Errorf("same slot again: %v", err)
	}
	in.Start = f.at(15, 9, 45)
	if _, err := f.svc.Reserve(ctx, f.customer, in); !errors.Is(err, models.ErrSlotUnavailable) {
		t.Errorf("overlapping slot: %v", err)
	}

	// Later edits to the service do not change the booked snapshot.
	f.haircut.PriceCents = 3000
	f.store.Services().Update(ctx, f.haircut)
	if stored := f.store.Appointments().All()[0]; stored.PriceCents != 2500 {
		t.Errorf("snapshot price changed to %d", stored.PriceCents)
	}
}

func TestReserveRejectsTimesOutsideAvailability(t *testing.T) {
	f := newAvailabilityFixture(t)
	ctx := context.Background()
	for name, start := range map[string]time.Time{
		"off the slot grid":       f.at(15, 10, 5),
		"before opening":          f.at(15, 8, 0),
		"running past closing":    f.at(15, 16, 45),
		"closed Saturday":         f.at(19, 10, 0),
		"in the past":             f.at(11, 10, 0),
		"beyond booking window":   time.Date(2027, time.March, 1, 10, 0, 0, 0, f.ny),
		"wrong zone, same digits": time.Date(2026, time.December, 15, 10, 0, 0, 0, time.FixedZone("X", 3600*3)),
	} {
		_, err := f.svc.Reserve(ctx, f.customer, service.ReserveInput{BusinessID: f.biz.ID, ServiceID: f.haircut.ID, Start: start})
		if !errors.Is(err, models.ErrSlotUnavailable) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// At 08:30 with 60 minutes' notice, 09:15 is too soon but 09:30 is fine.
	f.clock.Advance(90 * time.Minute)
	_, err := f.svc.Reserve(ctx, f.customer, service.ReserveInput{BusinessID: f.biz.ID, ServiceID: f.haircut.ID, Start: f.at(14, 9, 15)})
	if !errors.Is(err, models.ErrSlotUnavailable) {
		t.Errorf("inside minimum notice: %v", err)
	}
	if n := len(f.store.Appointments().All()); n != 0 {
		t.Errorf("%d appointments stored", n)
	}
	if _, err := f.svc.Reserve(ctx, f.customer, service.ReserveInput{BusinessID: f.biz.ID, ServiceID: f.haircut.ID, Start: f.at(14, 9, 30)}); err != nil {
		t.Errorf("at the notice boundary: %v", err)
	}
}

func TestReserveChecksCustomerBusinessAndService(t *testing.T) {
	f := newAvailabilityFixture(t)
	ctx := context.Background()
	in := service.ReserveInput{BusinessID: f.biz.ID, ServiceID: f.haircut.ID, Start: f.at(15, 10, 0)}

	owner := &models.User{ID: 99, Role: models.RoleBusinessOwner, Status: models.UserActive}
	suspended := &models.User{ID: 98, Role: models.RoleCustomer, Status: models.UserSuspended}
	for _, u := range []*models.User{nil, owner, suspended} {
		if _, err := f.svc.Reserve(ctx, u, in); !errors.Is(err, service.ErrNotCustomer) {
			t.Errorf("user %+v: %v", u, err)
		}
	}

	long := in
	long.Notes = strings.Repeat("x", 1001)
	_, err := f.svc.Reserve(ctx, f.customer, long)
	expectFieldError(t, err, "notes")

	other := f.store.Businesses().Add(models.Business{OwnerID: otherID, Name: "Other", Slug: "other", Status: models.BusinessActive, Timezone: "UTC"})
	wrongBiz := in
	wrongBiz.BusinessID = other.ID
	if _, err := f.svc.Reserve(ctx, f.customer, wrongBiz); !errors.Is(err, models.ErrNotFound) {
		t.Errorf("service of another business: %v", err)
	}

	f.store.Services().SetActive(ctx, f.biz.ID, f.haircut.ID, false)
	if _, err := f.svc.Reserve(ctx, f.customer, in); !errors.Is(err, models.ErrNotFound) {
		t.Errorf("inactive service: %v", err)
	}
	f.store.Services().SetActive(ctx, f.biz.ID, f.haircut.ID, true)
	f.store.Businesses().SetStatus(ctx, f.biz.ID, ownerID, models.BusinessInactive)
	if _, err := f.svc.Reserve(ctx, f.customer, in); !errors.Is(err, models.ErrNotFound) {
		t.Errorf("inactive business: %v", err)
	}
}

func TestConcurrentReservations(t *testing.T) {
	f := newAvailabilityFixture(t)
	ctx := context.Background()
	const racers = 25
	var wg sync.WaitGroup
	var mu sync.Mutex
	wins := 0
	for i := 0; i < racers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := f.svc.Reserve(ctx, f.customer, service.ReserveInput{
				BusinessID: f.biz.ID, ServiceID: f.haircut.ID, Start: f.at(15, 10, 0)})
			if err == nil {
				mu.Lock()
				wins++
				mu.Unlock()
			} else if !errors.Is(err, models.ErrSlotUnavailable) {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if wins != 1 {
		t.Errorf("%d reservations succeeded, want 1", wins)
	}
}
