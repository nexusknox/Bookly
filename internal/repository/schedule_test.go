package repository_test

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/nexusknox/bookly/internal/models"
	"github.com/nexusknox/bookly/internal/repository"
	"github.com/nexusknox/bookly/internal/testutil"
)

// scheduleFixture creates an owner with two businesses and a customer.
type scheduleFixture struct {
	db       *sql.DB
	owner    *models.User
	customer *models.User
	biz      *models.Business
	other    *models.Business
	service  *models.Service
}

func newScheduleFixture(t *testing.T) *scheduleFixture {
	t.Helper()
	db := testutil.TestDB(t)
	ctx := context.Background()
	f := &scheduleFixture{db: db, owner: createOwner(t, db, "owner@example.com")}
	f.customer = newUser("customer@example.com", models.RoleCustomer)
	if err := repository.NewUserRepository(db).Create(ctx, f.customer); err != nil {
		t.Fatal(err)
	}
	businesses := repository.NewBusinessRepository(db)
	f.biz = newBusiness(f.owner.ID, "Fresh Cuts", "fresh-cuts", "barbershop")
	f.other = newBusiness(f.owner.ID, "Other Shop", "other-shop", "barbershop")
	for _, b := range []*models.Business{f.biz, f.other} {
		if err := businesses.Create(ctx, b); err != nil {
			t.Fatal(err)
		}
	}
	f.service = &models.Service{BusinessID: f.biz.ID, Name: "Haircut", PriceCents: 2500, DurationMinutes: 30,
		BufferAfterMinutes: 10, IsActive: true}
	if err := repository.NewServiceRepository(db).Create(ctx, f.service); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestBookingRules(t *testing.T) {
	f := newScheduleFixture(t)
	repo := repository.NewBusinessRepository(f.db)
	ctx := context.Background()

	if f.biz.BookingRules != models.DefaultBookingRules {
		t.Errorf("new business rules = %+v, want defaults", f.biz.BookingRules)
	}
	rules := models.BookingRules{MinNoticeMinutes: 120, MaxAdvanceDays: 14, SlotIntervalMinutes: 20}
	if err := repo.SetBookingRules(ctx, f.biz.ID, f.owner.ID, rules); err != nil {
		t.Fatal(err)
	}
	got, _ := repo.GetByID(ctx, f.biz.ID)
	if got.BookingRules != rules {
		t.Errorf("saved rules = %+v", got.BookingRules)
	}
	stranger := createOwner(t, f.db, "stranger@example.com")
	if err := repo.SetBookingRules(ctx, f.biz.ID, stranger.ID, models.DefaultBookingRules); !errors.Is(err, models.ErrNotFound) {
		t.Errorf("foreign owner: %v", err)
	}
	if err := repo.SetBookingRules(ctx, f.biz.ID, f.owner.ID, models.BookingRules{MaxAdvanceDays: 1}); err == nil {
		t.Error("CHECK constraint accepted a zero slot interval")
	}
}

func TestWeeklyHoursAndBreaks(t *testing.T) {
	f := newScheduleFixture(t)
	repo := repository.NewScheduleRepository(f.db)
	ctx := context.Background()

	hours := []models.WorkingHours{
		{Weekday: time.Friday, StartMinute: 540, EndMinute: 1020},
		{Weekday: time.Monday, StartMinute: 600, EndMinute: 1440},
	}
	if err := repo.ReplaceWeeklyHours(ctx, f.biz.ID, hours); err != nil {
		t.Fatal(err)
	}
	got, err := repo.WeeklyHours(ctx, f.biz.ID)
	if err != nil || len(got) != 2 || got[0].Weekday != time.Monday || got[0].EndMinute != 1440 || got[1].Weekday != time.Friday {
		t.Fatalf("WeeklyHours = %+v, %v", got, err)
	}

	// Replacing is all-or-nothing: an invalid row leaves the old hours.
	bad := []models.WorkingHours{{Weekday: time.Tuesday, StartMinute: 540, EndMinute: 600}, {Weekday: time.Wednesday, StartMinute: 700, EndMinute: 600}}
	if err := repo.ReplaceWeeklyHours(ctx, f.biz.ID, bad); err == nil {
		t.Fatal("invalid hours accepted")
	}
	if got, _ := repo.WeeklyHours(ctx, f.biz.ID); len(got) != 2 || got[0].Weekday != time.Monday {
		t.Errorf("failed replace changed hours: %+v", got)
	}

	if err := repo.ReplaceWeeklyHours(ctx, f.biz.ID, hours[:1]); err != nil {
		t.Fatal(err)
	}
	if got, _ := repo.WeeklyHours(ctx, f.biz.ID); len(got) != 1 || got[0].Weekday != time.Friday {
		t.Errorf("after replace: %+v", got)
	}
	if got, _ := repo.WeeklyHours(ctx, f.other.ID); len(got) != 0 {
		t.Errorf("other business has hours: %+v", got)
	}

	lunch := &models.BreakPeriod{BusinessID: f.biz.ID, Weekday: time.Friday, StartMinute: 720, EndMinute: 780, Label: "Lunch"}
	early := &models.BreakPeriod{BusinessID: f.biz.ID, Weekday: time.Monday, StartMinute: 600, EndMinute: 615}
	for _, b := range []*models.BreakPeriod{lunch, early} {
		if err := repo.CreateBreak(ctx, b); err != nil || b.ID == 0 {
			t.Fatalf("CreateBreak: %v", err)
		}
	}
	breaks, err := repo.Breaks(ctx, f.biz.ID)
	if err != nil || len(breaks) != 2 || breaks[0].ID != early.ID || breaks[1].Label != "Lunch" {
		t.Fatalf("Breaks = %+v, %v", breaks, err)
	}
	if err := repo.DeleteBreak(ctx, f.other.ID, lunch.ID); !errors.Is(err, models.ErrNotFound) {
		t.Errorf("delete via other business: %v", err)
	}
	if err := repo.DeleteBreak(ctx, f.biz.ID, lunch.ID); err != nil {
		t.Fatal(err)
	}
	if breaks, _ := repo.Breaks(ctx, f.biz.ID); len(breaks) != 1 {
		t.Errorf("after delete: %+v", breaks)
	}
}

func TestClosuresAndSpecialHours(t *testing.T) {
	f := newScheduleFixture(t)
	repo := repository.NewScheduleRepository(f.db)
	ctx := context.Background()
	d := func(day int) models.Date { return models.NewDate(2026, time.December, day) }

	xmas := &models.Closure{BusinessID: f.biz.ID, StartDate: d(24), EndDate: d(26), Reason: "Holidays"}
	single := &models.Closure{BusinessID: f.biz.ID, StartDate: d(31), EndDate: d(31)}
	for _, c := range []*models.Closure{xmas, single} {
		if err := repo.CreateClosure(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	got, err := repo.Closures(ctx, f.biz.ID, d(26), d(30))
	if err != nil || len(got) != 1 || got[0].ID != xmas.ID || got[0].StartDate != d(24) || got[0].EndDate != d(26) {
		t.Fatalf("Closures overlapping 26–30 = %+v, %v", got, err)
	}
	if got, _ := repo.Closures(ctx, f.biz.ID, d(1), d(31)); len(got) != 2 {
		t.Errorf("all closures: %+v", got)
	}
	if got, _ := repo.Closures(ctx, f.biz.ID, d(27), d(30)); len(got) != 0 {
		t.Errorf("closures in a gap: %+v", got)
	}
	if err := repo.CreateClosure(ctx, &models.Closure{BusinessID: f.biz.ID, StartDate: d(10), EndDate: d(9)}); err == nil {
		t.Error("closure ending before it starts accepted")
	}
	if err := repo.DeleteClosure(ctx, f.other.ID, xmas.ID); !errors.Is(err, models.ErrNotFound) {
		t.Errorf("delete via other business: %v", err)
	}
	if err := repo.DeleteClosure(ctx, f.biz.ID, xmas.ID); err != nil {
		t.Fatal(err)
	}

	morning := &models.SpecialHours{BusinessID: f.biz.ID, Date: d(20), StartMinute: 600, EndMinute: 720, Note: "Short day"}
	evening := &models.SpecialHours{BusinessID: f.biz.ID, Date: d(20), StartMinute: 1080, EndMinute: 1440}
	later := &models.SpecialHours{BusinessID: f.biz.ID, Date: d(22), StartMinute: 600, EndMinute: 660}
	for _, s := range []*models.SpecialHours{evening, morning, later} {
		if err := repo.CreateSpecialHours(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	special, err := repo.SpecialHours(ctx, f.biz.ID, d(20), d(21))
	if err != nil || len(special) != 2 || special[0].ID != morning.ID || special[0].Date != d(20) || special[1].EndMinute != 1440 {
		t.Fatalf("SpecialHours = %+v, %v", special, err)
	}
	if err := repo.DeleteSpecialHours(ctx, f.other.ID, later.ID); !errors.Is(err, models.ErrNotFound) {
		t.Errorf("delete via other business: %v", err)
	}
	if err := repo.DeleteSpecialHours(ctx, f.biz.ID, later.ID); err != nil {
		t.Fatal(err)
	}
	if special, _ := repo.SpecialHours(ctx, f.biz.ID, d(1), d(31)); len(special) != 2 {
		t.Errorf("after delete: %+v", special)
	}
}

// newAppointment builds an appointment for f.service starting at start.
func (f *scheduleFixture) newAppointment(start time.Time) *models.Appointment {
	s := f.service
	end := start.Add(s.Duration())
	return &models.Appointment{
		BusinessID: f.biz.ID, ServiceID: s.ID, CustomerID: f.customer.ID,
		ServiceName: s.Name, PriceCents: s.PriceCents, Currency: "USD",
		DurationMinutes: s.DurationMinutes, BufferBeforeMinutes: s.BufferBeforeMinutes, BufferAfterMinutes: s.BufferAfterMinutes,
		StartsAt: start, EndsAt: end,
		BlockedFrom:  start.Add(-time.Duration(s.BufferBeforeMinutes) * time.Minute),
		BlockedUntil: end.Add(time.Duration(s.BufferAfterMinutes) * time.Minute),
	}
}

func TestAppointmentCreateIfFree(t *testing.T) {
	f := newScheduleFixture(t)
	repo := repository.NewAppointmentRepository(f.db)
	ctx := context.Background()
	ten := time.Date(2026, time.December, 14, 10, 0, 0, 0, time.UTC)

	first := f.newAppointment(ten) // occupies 10:00–10:40
	if err := repo.CreateIfFree(ctx, first); err != nil {
		t.Fatal(err)
	}
	if first.ID == 0 || first.Status != models.AppointmentPending {
		t.Errorf("not populated: %+v", first)
	}
	stored, err := repo.Get(ctx, f.biz.ID, first.ID)
	if err != nil || !stored.StartsAt.Equal(ten) || !stored.BlockedUntil.Equal(ten.Add(40*time.Minute)) || stored.ServiceName != "Haircut" {
		t.Fatalf("Get = %+v, %v", stored, err)
	}
	if _, err := repo.Get(ctx, f.other.ID, first.ID); !errors.Is(err, models.ErrNotFound) {
		t.Errorf("Get via other business: %v", err)
	}

	// Overlapping the clean-up buffer is rejected.
	if err := repo.CreateIfFree(ctx, f.newAppointment(ten.Add(30*time.Minute))); !errors.Is(err, models.ErrSlotUnavailable) {
		t.Errorf("overlap: %v", err)
	}
	// Starting exactly when the blocked time ends is fine.
	if err := repo.CreateIfFree(ctx, f.newAppointment(ten.Add(40*time.Minute))); err != nil {
		t.Errorf("back-to-back: %v", err)
	}
	// Another business may book the same time.
	otherAppt := f.newAppointment(ten)
	otherAppt.BusinessID = f.other.ID
	if err := repo.CreateIfFree(ctx, otherAppt); err != nil {
		t.Errorf("other business, same time: %v", err)
	}
	// A cancelled appointment frees its time.
	if _, err := f.db.ExecContext(ctx, `UPDATE appointments SET status = 'cancelled' WHERE id = $1`, first.ID); err != nil {
		t.Fatal(err)
	}
	if err := repo.CreateIfFree(ctx, f.newAppointment(ten)); err != nil {
		t.Errorf("rebook cancelled time: %v", err)
	}
	// Unknown business.
	ghost := f.newAppointment(ten.Add(24 * time.Hour))
	ghost.BusinessID = 999999
	if err := repo.CreateIfFree(ctx, ghost); !errors.Is(err, models.ErrNotFound) {
		t.Errorf("unknown business: %v", err)
	}

	list, err := repo.ListBlocking(ctx, f.biz.ID, ten, ten.Add(2*time.Hour))
	if err != nil || len(list) != 2 {
		t.Fatalf("ListBlocking = %d appointments, %v", len(list), err)
	}
	if list[0].Status != models.AppointmentPending || !list[0].StartsAt.Equal(ten) || !list[1].StartsAt.Equal(ten.Add(40*time.Minute)) {
		t.Errorf("ListBlocking order/content: %+v", list)
	}
	if list, _ := repo.ListBlocking(ctx, f.biz.ID, ten.Add(80*time.Minute), ten.Add(3*time.Hour)); len(list) != 0 {
		t.Errorf("window after the bookings: %d", len(list))
	}
}

func TestAppointmentExclusionConstraint(t *testing.T) {
	f := newScheduleFixture(t)
	ctx := context.Background()
	insert := func(businessID int64, from, until string, status string) error {
		_, err := f.db.ExecContext(ctx, `
			INSERT INTO appointments (business_id, service_id, customer_id, service_name, price_cents, currency,
				duration_minutes, starts_at, ends_at, blocked_from, blocked_until, status)
			VALUES ($1, $2, $3, 'Haircut', 0, 'USD', 30, $4::timestamptz, $5::timestamptz, $4::timestamptz, $5::timestamptz, $6)`,
			businessID, f.service.ID, f.customer.ID, from, until, status)
		return err
	}
	if err := insert(f.biz.ID, "2026-12-14 10:00Z", "2026-12-14 10:30Z", "confirmed"); err != nil {
		t.Fatal(err)
	}
	// Written directly, bypassing the repository's lock and check, an
	// overlapping row is still rejected by the database.
	err := insert(f.biz.ID, "2026-12-14 10:29Z", "2026-12-14 10:59Z", "pending")
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23P01" || pgErr.ConstraintName != "appointments_no_overlap" {
		t.Fatalf("overlapping insert: %v", err)
	}
	for _, ok := range []struct {
		business      int64
		from, until   string
		status, label string
	}{
		{f.biz.ID, "2026-12-14 10:30Z", "2026-12-14 11:00Z", "pending", "touching"},
		{f.biz.ID, "2026-12-14 09:30Z", "2026-12-14 10:00Z", "pending", "touching before"},
		{f.biz.ID, "2026-12-14 10:00Z", "2026-12-14 10:30Z", "cancelled", "cancelled overlap"},
		{f.biz.ID, "2026-12-14 10:00Z", "2026-12-14 10:30Z", "rejected", "rejected overlap"},
		{f.other.ID, "2026-12-14 10:00Z", "2026-12-14 10:30Z", "confirmed", "other business"},
	} {
		if err := insert(ok.business, ok.from, ok.until, ok.status); err != nil {
			t.Errorf("%s: %v", ok.label, err)
		}
	}
	// Re-activating a cancelled appointment into a taken slot fails too.
	if _, err := f.db.ExecContext(ctx, `UPDATE appointments SET status = 'pending' WHERE status = 'cancelled'`); err == nil {
		t.Error("reactivating an overlapping appointment was allowed")
	}
}

func TestConcurrentBookingsForSameSlot(t *testing.T) {
	f := newScheduleFixture(t)
	repo := repository.NewAppointmentRepository(f.db)
	ctx := context.Background()
	ten := time.Date(2026, time.December, 14, 10, 0, 0, 0, time.UTC)

	// Ten customers race for the same slot, and another ten for slots that
	// overlap it by a few minutes. Exactly one booking may win overall.
	const racers = 20
	var wg sync.WaitGroup
	errs := make([]error, racers)
	startLine := make(chan struct{})
	for i := 0; i < racers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			start := ten
			if i%2 == 1 {
				start = ten.Add(time.Duration(i) * time.Minute)
			}
			<-startLine
			errs[i] = repo.CreateIfFree(ctx, f.newAppointment(start))
		}(i)
	}
	close(startLine)
	wg.Wait()

	wins := 0
	for i, err := range errs {
		switch {
		case err == nil:
			wins++
		case !errors.Is(err, models.ErrSlotUnavailable):
			t.Errorf("racer %d: unexpected error %v", i, err)
		}
	}
	if wins != 1 {
		t.Errorf("%d bookings succeeded, want exactly 1", wins)
	}
	var stored int
	f.db.QueryRowContext(ctx, `SELECT count(*) FROM appointments WHERE business_id = $1`, f.biz.ID).Scan(&stored)
	if stored != 1 {
		t.Errorf("%d appointments stored, want 1", stored)
	}
}

func TestServiceWithAppointmentsCannotBeDeleted(t *testing.T) {
	f := newScheduleFixture(t)
	ctx := context.Background()
	if err := repository.NewAppointmentRepository(f.db).CreateIfFree(ctx, f.newAppointment(time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC))); err != nil {
		t.Fatal(err)
	}
	services := repository.NewServiceRepository(f.db)
	if err := services.Delete(ctx, f.biz.ID, f.service.ID); !errors.Is(err, models.ErrServiceInUse) {
		t.Errorf("delete booked service: %v", err)
	}
	if err := services.SetActive(ctx, f.biz.ID, f.service.ID, false); err != nil {
		t.Errorf("deactivating a booked service: %v", err)
	}
}
