package service_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/nexusknox/bookly/internal/availability"
	"github.com/nexusknox/bookly/internal/models"
	"github.com/nexusknox/bookly/internal/repository"
	"github.com/nexusknox/bookly/internal/service"
	"github.com/nexusknox/bookly/internal/testutil"
)

var (
	_ service.ScheduleStore             = (*repository.ScheduleRepository)(nil)
	_ service.BookingRulesStore         = (*repository.BusinessRepository)(nil)
	_ service.AvailabilityBusinessStore = (*repository.BusinessRepository)(nil)
	_ service.AvailabilityServiceStore  = (*repository.ServiceRepository)(nil)
	_ service.AppointmentStore          = (*repository.AppointmentRepository)(nil)
)

// TestSchedulingWithPostgres configures a schedule through the service
// layer, reads availability and books against the real repositories,
// including many customers racing for the same slot.
func TestSchedulingWithPostgres(t *testing.T) {
	db := testutil.TestDB(t)
	ctx := context.Background()
	users := repository.NewUserRepository(db)
	businesses := repository.NewBusinessRepository(db)
	services := repository.NewServiceRepository(db)
	schedules := repository.NewScheduleRepository(db)
	appointments := repository.NewAppointmentRepository(db)
	logger := testutil.DiscardLogger()

	london, _ := time.LoadLocation("Europe/London")
	// Friday 27 March 2026, 08:00 in London. Clocks go forward on Sunday 29th.
	clock := testutil.NewClock(time.Date(2026, time.March, 27, 8, 0, 0, 0, london))
	settings := service.NewScheduleService(businesses, schedules, logger, clock.Now)
	avail := service.NewAvailabilityService(businesses, services, schedules, appointments, logger, clock.Now)

	owner := &models.User{Email: "owner@example.com", FullName: "Owner", PasswordHash: "x", Role: models.RoleBusinessOwner, Status: models.UserActive}
	if err := users.Create(ctx, owner); err != nil {
		t.Fatal(err)
	}
	var customers []*models.User
	for _, email := range []string{"a@example.com", "b@example.com", "c@example.com", "d@example.com", "e@example.com", "f@example.com"} {
		u := &models.User{Email: email, FullName: "Customer", PasswordHash: "x", Role: models.RoleCustomer, Status: models.UserActive}
		if err := users.Create(ctx, u); err != nil {
			t.Fatal(err)
		}
		customers = append(customers, u)
	}
	biz := &models.Business{OwnerID: owner.ID, Name: "Tea Rooms", Slug: "tea-rooms", Category: "other",
		Timezone: "Europe/London", Currency: "GBP", Status: models.BusinessActive}
	if err := businesses.Create(ctx, biz); err != nil {
		t.Fatal(err)
	}
	svc := &models.Service{BusinessID: biz.ID, Name: "Tasting", PriceCents: 1500, DurationMinutes: 45,
		BufferBeforeMinutes: 15, IsActive: true}
	if err := services.Create(ctx, svc); err != nil {
		t.Fatal(err)
	}

	var week service.WeeklyHoursInput
	for wd := time.Sunday; wd <= time.Saturday; wd++ {
		week[wd] = service.DayHoursInput{Open: true, Start: "10:00", End: "16:00"}
	}
	if err := settings.SaveWeeklyHours(ctx, owner.ID, biz.ID, week); err != nil {
		t.Fatal(err)
	}
	if _, err := settings.AddBreak(ctx, owner.ID, biz.ID, service.BreakInput{Weekday: "1", Start: "12:00", End: "13:00", Label: "Lunch"}); err != nil {
		t.Fatal(err)
	}
	if _, err := settings.AddClosure(ctx, owner.ID, biz.ID, service.ClosureInput{StartDate: "2026-03-31", EndDate: "2026-04-01"}); err != nil {
		t.Fatal(err)
	}
	if _, err := settings.AddSpecialHours(ctx, owner.ID, biz.ID, service.SpecialHoursInput{Date: "2026-03-28", Start: "09:00", End: "11:00"}); err != nil {
		t.Fatal(err)
	}
	if err := settings.SaveBookingRules(ctx, owner.ID, biz.ID, service.BookingRulesInput{
		MinNoticeMinutes: "0", MaxAdvanceDays: "30", SlotIntervalMinutes: "30"}); err != nil {
		t.Fatal(err)
	}

	slots := func(date string) []string {
		t.Helper()
		page, err := avail.ForCustomers(ctx, "tea-rooms", svc.ID, date)
		if err != nil {
			t.Fatal(err)
		}
		return slotTimes(page.Day)
	}
	// 15 minutes of preparation must fit after opening: first slot 10:30.
	if got := slots("2026-03-27"); len(got) != 10 || got[0] != "10:30" || got[len(got)-1] != "15:00" {
		t.Errorf("Friday = %v", got)
	}
	if got := slots("2026-03-28"); len(got) != 2 || got[0] != "09:30" || got[1] != "10:00" {
		t.Errorf("special Saturday = %v", got)
	}
	// Monday 30 March has a lunch break; 12:00–13:00 and the 13:00 slot
	// (whose preparation would start in the break) are gone.
	for _, s := range slots("2026-03-30") {
		if s == "11:30" || s == "12:00" || s == "12:30" || s == "13:00" {
			t.Errorf("Monday slot %s overlaps lunch", s)
		}
	}
	if got := slots("2026-03-31"); len(got) != 0 {
		t.Errorf("closed Tuesday = %v", got)
	}

	// Sunday 29 March is the first day of British Summer Time: 10:30 BST is 09:30 UTC.
	page, _ := avail.ForCustomers(ctx, "tea-rooms", svc.ID, "2026-03-29")
	sunday := page.Day.Slots[0].Start
	if !sunday.Equal(time.Date(2026, 3, 29, 9, 30, 0, 0, time.UTC)) {
		t.Errorf("Sunday 10:30 BST = %v", sunday.UTC())
	}
	friday, _ := avail.ForCustomers(ctx, "tea-rooms", svc.ID, "2026-03-27")
	if !friday.Day.Slots[0].Start.Equal(time.Date(2026, 3, 27, 10, 30, 0, 0, time.UTC)) {
		t.Errorf("Friday 10:30 GMT = %v", friday.Day.Slots[0].Start.UTC())
	}

	// Six customers race for the Sunday 10:30 slot; exactly one gets it.
	var wg sync.WaitGroup
	results := make([]error, len(customers))
	for i, c := range customers {
		wg.Add(1)
		go func(i int, c *models.User) {
			defer wg.Done()
			_, results[i] = avail.Reserve(ctx, c, service.ReserveInput{BusinessID: biz.ID, ServiceID: svc.ID, Start: sunday})
		}(i, c)
	}
	wg.Wait()
	wins := 0
	for _, err := range results {
		switch {
		case err == nil:
			wins++
		case !errors.Is(err, models.ErrSlotUnavailable):
			t.Errorf("unexpected error: %v", err)
		}
	}
	if wins != 1 {
		t.Fatalf("%d of %d reservations succeeded, want 1", wins, len(customers))
	}

	// The booked slot is no longer offered, and the next one (whose
	// preparation overlaps the booking) is gone too.
	page, _ = avail.ForCustomers(ctx, "tea-rooms", svc.ID, "2026-03-29")
	if got := slotTimes(page.Day); got[0] != "11:30" {
		t.Errorf("Sunday after booking = %v", got)
	}
	stored, err := appointments.ListBlocking(ctx, biz.ID, sunday, sunday.Add(time.Hour))
	if err != nil || len(stored) != 1 || stored[0].Currency != "GBP" || !stored[0].BlockedFrom.Equal(sunday.Add(-15*time.Minute)) {
		t.Errorf("stored = %+v, %v", stored, err)
	}

	// A fully booked day reports itself as such.
	for _, s := range []string{"09:30", "10:00"} {
		start, _ := time.ParseInLocation("2006-01-02 15:04", "2026-03-28 "+s, london)
		if _, err := avail.Reserve(ctx, customers[0], service.ReserveInput{BusinessID: biz.ID, ServiceID: svc.ID, Start: start}); err != nil && s == "09:30" {
			t.Fatal(err)
		}
	}
	page, _ = avail.ForCustomers(ctx, "tea-rooms", svc.ID, "2026-03-28")
	if page.Day.Status != availability.StatusFullyBooked {
		t.Errorf("Saturday status = %s", page.Day.Status)
	}

	// Services with appointments can no longer be deleted.
	catalog := service.NewCatalogService(businesses, services)
	if err := catalog.Delete(ctx, owner.ID, biz.ID, svc.ID); !errors.Is(err, models.ErrServiceInUse) {
		t.Errorf("deleting a booked service: %v", err)
	}
}
