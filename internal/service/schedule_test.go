package service_test

import (
	"context"
	"errors"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/nexusknox/bookly/internal/models"
	"github.com/nexusknox/bookly/internal/service"
	"github.com/nexusknox/bookly/internal/testutil"
)

type scheduleFixture struct {
	svc       *service.ScheduleService
	store     *testutil.MemoryStore
	schedules *testutil.MemorySchedules
	clock     *testutil.Clock
	mine      models.Business
	theirs    models.Business
}

// newScheduleFixture creates businesses in Pacific/Auckland. The clock is
// 20:00 UTC on Sunday 13 December 2026, which is already 09:00 on Monday
// 14 December there.
func newScheduleFixture(t *testing.T) scheduleFixture {
	t.Helper()
	store := testutil.NewMemoryStore()
	biz := store.Businesses()
	mine := biz.Add(models.Business{OwnerID: ownerID, Name: "Mine", Slug: "mine", Status: models.BusinessActive, Timezone: "Pacific/Auckland"})
	theirs := biz.Add(models.Business{OwnerID: otherID, Name: "Theirs", Slug: "theirs", Status: models.BusinessActive, Timezone: "UTC"})
	clock := testutil.NewClock(time.Date(2026, time.December, 13, 20, 0, 0, 0, time.UTC))
	return scheduleFixture{
		svc:       service.NewScheduleService(biz, store.Schedules(), testutil.DiscardLogger(), clock.Now),
		store:     store,
		schedules: store.Schedules(),
		clock:     clock,
		mine:      mine,
		theirs:    theirs,
	}
}

func expectFieldError(t *testing.T, err error, field string) {
	t.Helper()
	var ve *service.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("expected validation error on %s, got %v", field, err)
	}
	if ve.Fields[field] == "" {
		t.Errorf("expected error on %s, got %v", field, ve.Fields)
	}
}

func weekdayHours() service.WeeklyHoursInput {
	var in service.WeeklyHoursInput
	for wd := time.Monday; wd <= time.Friday; wd++ {
		in[wd] = service.DayHoursInput{Open: true, Start: "09:00", End: "17:00"}
	}
	return in
}

func TestSaveWeeklyHours(t *testing.T) {
	f := newScheduleFixture(t)
	ctx := context.Background()
	in := weekdayHours()
	in[time.Saturday] = service.DayHoursInput{Open: true, Start: "18:00", End: "00:00"} // until midnight
	in[time.Sunday] = service.DayHoursInput{Open: false, Start: "garbage", End: ""}     // closed: ignored
	if err := f.svc.SaveWeeklyHours(ctx, ownerID, f.mine.ID, in); err != nil {
		t.Fatal(err)
	}
	hours, _ := f.schedules.WeeklyHours(ctx, f.mine.ID)
	if len(hours) != 6 {
		t.Fatalf("stored %d days: %+v", len(hours), hours)
	}
	if sat := hours[5]; sat.Weekday != time.Saturday || sat.StartMinute != 18*60 || sat.EndMinute != models.MinutesPerDay {
		t.Errorf("Saturday = %+v", sat)
	}

	settings, err := f.svc.Settings(ctx, ownerID, f.mine.ID)
	if err != nil {
		t.Fatal(err)
	}
	if settings.Days[0].Weekday != time.Monday || !settings.Days[0].Open || settings.Days[0].Hours() != "09:00–17:00" {
		t.Errorf("Monday = %+v", settings.Days[0])
	}
	if settings.Days[6].Weekday != time.Sunday || settings.Days[6].Open {
		t.Errorf("Sunday = %+v", settings.Days[6])
	}
	// "Today" is the business's local date, not the server's UTC date.
	if settings.Today != models.NewDate(2026, 12, 14) {
		t.Errorf("Today = %s", settings.Today)
	}
}

func TestSaveWeeklyHoursValidation(t *testing.T) {
	f := newScheduleFixture(t)
	ctx := context.Background()
	in := weekdayHours()
	in[time.Tuesday].End = "08:00"
	in[time.Wednesday].Start = "9am"
	err := f.svc.SaveWeeklyHours(ctx, ownerID, f.mine.ID, in)
	expectFieldError(t, err, service.DayField(time.Tuesday))
	expectFieldError(t, err, service.DayField(time.Wednesday))
	if hours, _ := f.schedules.WeeklyHours(ctx, f.mine.ID); len(hours) != 0 {
		t.Error("invalid hours were saved")
	}
}

func TestScheduleOwnership(t *testing.T) {
	f := newScheduleFixture(t)
	ctx := context.Background()
	notFound := func(name string, err error) {
		t.Helper()
		if !errors.Is(err, models.ErrNotFound) {
			t.Errorf("%s on another owner's business: %v", name, err)
		}
	}
	_, err := f.svc.Settings(ctx, ownerID, f.theirs.ID)
	notFound("Settings", err)
	notFound("SaveWeeklyHours", f.svc.SaveWeeklyHours(ctx, ownerID, f.theirs.ID, weekdayHours()))
	_, err = f.svc.AddBreak(ctx, ownerID, f.theirs.ID, service.BreakInput{Weekday: "1", Start: "12:00", End: "13:00"})
	notFound("AddBreak", err)
	_, err = f.svc.AddClosure(ctx, ownerID, f.theirs.ID, service.ClosureInput{StartDate: "2026-12-24"})
	notFound("AddClosure", err)
	_, err = f.svc.AddSpecialHours(ctx, ownerID, f.theirs.ID, service.SpecialHoursInput{Date: "2026-12-24", Start: "10:00", End: "12:00"})
	notFound("AddSpecialHours", err)
	notFound("SaveBookingRules", f.svc.SaveBookingRules(ctx, ownerID, f.theirs.ID, service.InputFromRules(models.DefaultBookingRules)))

	// Items of another business cannot be deleted through one's own.
	if err := f.svc.SaveWeeklyHours(ctx, otherID, f.theirs.ID, weekdayHours()); err != nil {
		t.Fatal(err)
	}
	theirBreak, err := f.svc.AddBreak(ctx, otherID, f.theirs.ID, service.BreakInput{Weekday: "1", Start: "12:00", End: "13:00"})
	if err != nil {
		t.Fatal(err)
	}
	theirClosure, err := f.svc.AddClosure(ctx, otherID, f.theirs.ID, service.ClosureInput{StartDate: "2026-12-24"})
	if err != nil {
		t.Fatal(err)
	}
	theirSpecial, err := f.svc.AddSpecialHours(ctx, otherID, f.theirs.ID, service.SpecialHoursInput{Date: "2026-12-24", Start: "10:00", End: "12:00"})
	if err != nil {
		t.Fatal(err)
	}
	notFound("DeleteBreak", f.svc.DeleteBreak(ctx, ownerID, f.mine.ID, theirBreak.ID))
	notFound("DeleteClosure", f.svc.DeleteClosure(ctx, ownerID, f.mine.ID, theirClosure.ID))
	notFound("DeleteSpecialHours", f.svc.DeleteSpecialHours(ctx, ownerID, f.mine.ID, theirSpecial.ID))
	notFound("DeleteBreak", f.svc.DeleteBreak(ctx, ownerID, f.theirs.ID, theirBreak.ID))
	if breaks, _ := f.schedules.Breaks(ctx, f.theirs.ID); len(breaks) != 1 {
		t.Error("another owner's break was deleted")
	}
}

func TestBreaks(t *testing.T) {
	f := newScheduleFixture(t)
	ctx := context.Background()
	if err := f.svc.SaveWeeklyHours(ctx, ownerID, f.mine.ID, weekdayHours()); err != nil {
		t.Fatal(err)
	}
	br, err := f.svc.AddBreak(ctx, ownerID, f.mine.ID, service.BreakInput{Weekday: "1", Start: "12:00", End: "13:00", Label: " Lunch "})
	if err != nil {
		t.Fatal(err)
	}
	if br.Weekday != time.Monday || br.StartMinute != 720 || br.EndMinute != 780 || br.Label != "Lunch" {
		t.Errorf("break = %+v", br)
	}
	settings, _ := f.svc.Settings(ctx, ownerID, f.mine.ID)
	if len(settings.Days[0].Breaks) != 1 || len(settings.Days[1].Breaks) != 0 {
		t.Errorf("breaks not grouped by day: %+v", settings.Days)
	}

	cases := []struct {
		in    service.BreakInput
		field string
	}{
		{service.BreakInput{Weekday: "7", Start: "12:00", End: "13:00"}, "break_weekday"},
		{service.BreakInput{Weekday: "1", Start: "13:00", End: "12:00"}, "break_start"},
		{service.BreakInput{Weekday: "1", Start: "16:30", End: "17:30"}, "break_start"}, // past closing
		{service.BreakInput{Weekday: "0", Start: "12:00", End: "13:00"}, "break_start"}, // Sunday is closed
		{service.BreakInput{Weekday: "1", Start: "10:00", End: "10:15", Label: string(make([]byte, 61))}, "break_label"},
	}
	for _, c := range cases {
		_, err := f.svc.AddBreak(ctx, ownerID, f.mine.ID, c.in)
		expectFieldError(t, err, c.field)
	}

	for i := 1; i < service.MaxBreaksPerDay; i++ {
		start := models.FormatClock(9*60 + i*30)
		end := models.FormatClock(9*60 + i*30 + 10)
		if _, err := f.svc.AddBreak(ctx, ownerID, f.mine.ID, service.BreakInput{Weekday: "1", Start: start, End: end}); err != nil {
			t.Fatal(err)
		}
	}
	_, err = f.svc.AddBreak(ctx, ownerID, f.mine.ID, service.BreakInput{Weekday: "1", Start: "16:00", End: "16:10"})
	expectFieldError(t, err, "break_weekday")

	if err := f.svc.DeleteBreak(ctx, ownerID, f.mine.ID, br.ID); err != nil {
		t.Fatal(err)
	}
}

func TestClosures(t *testing.T) {
	f := newScheduleFixture(t)
	ctx := context.Background()

	// Today in Auckland is 14 December even though it is the 13th in UTC.
	c, err := f.svc.AddClosure(ctx, ownerID, f.mine.ID, service.ClosureInput{StartDate: "2026-12-14", Reason: " Staff training "})
	if err != nil {
		t.Fatal(err)
	}
	if c.StartDate != c.EndDate || c.Reason != "Staff training" {
		t.Errorf("single-day closure = %+v", c)
	}
	if _, err := f.svc.AddClosure(ctx, ownerID, f.mine.ID, service.ClosureInput{StartDate: "2026-12-24", EndDate: "2027-01-02"}); err != nil {
		t.Fatal(err)
	}
	// Overlapping closures are allowed.
	if _, err := f.svc.AddClosure(ctx, ownerID, f.mine.ID, service.ClosureInput{StartDate: "2026-12-31", EndDate: "2027-01-05"}); err != nil {
		t.Fatal(err)
	}
	settings, _ := f.svc.Settings(ctx, ownerID, f.mine.ID)
	if len(settings.Closures) != 3 {
		t.Errorf("upcoming closures = %d", len(settings.Closures))
	}

	cases := []struct {
		in    service.ClosureInput
		field string
	}{
		{service.ClosureInput{StartDate: ""}, "closure_start"},
		{service.ClosureInput{StartDate: "2026-12-13"}, "closure_start"}, // yesterday in Auckland
		{service.ClosureInput{StartDate: "2029-01-01"}, "closure_start"},
		{service.ClosureInput{StartDate: "2026-12-20", EndDate: "2026-12-19"}, "closure_end"},
		{service.ClosureInput{StartDate: "2026-12-20", EndDate: "2027-12-21"}, "closure_end"},
		{service.ClosureInput{StartDate: "2026-12-20", EndDate: "soon"}, "closure_end"},
	}
	for _, c := range cases {
		_, err := f.svc.AddClosure(ctx, ownerID, f.mine.ID, c.in)
		expectFieldError(t, err, c.field)
	}

	// Past closures drop off the settings page.
	f.clock.Advance(3 * 24 * time.Hour)
	settings, _ = f.svc.Settings(ctx, ownerID, f.mine.ID)
	if len(settings.Closures) != 2 {
		t.Errorf("closures after they passed = %d", len(settings.Closures))
	}
}

func TestSpecialHours(t *testing.T) {
	f := newScheduleFixture(t)
	ctx := context.Background()
	add := func(in service.SpecialHoursInput) (*models.SpecialHours, error) {
		return f.svc.AddSpecialHours(ctx, ownerID, f.mine.ID, in)
	}
	sh, err := add(service.SpecialHoursInput{Date: "2026-12-24", Start: "09:00", End: "12:00", Note: "Christmas Eve"})
	if err != nil {
		t.Fatal(err)
	}
	if sh.StartMinute != 540 || sh.EndMinute != 720 || sh.Date != models.NewDate(2026, 12, 24) {
		t.Errorf("special hours = %+v", sh)
	}
	if _, err := add(service.SpecialHoursInput{Date: "2026-12-24", Start: "14:00", End: "00:00"}); err != nil {
		t.Errorf("second window to midnight: %v", err)
	}
	_, err = add(service.SpecialHoursInput{Date: "2026-12-24", Start: "11:00", End: "15:00"})
	expectFieldError(t, err, "special_start") // overlaps both windows

	cases := []struct {
		in    service.SpecialHoursInput
		field string
	}{
		{service.SpecialHoursInput{Date: "2026-12-13", Start: "09:00", End: "10:00"}, "special_date"},
		{service.SpecialHoursInput{Date: "next week", Start: "09:00", End: "10:00"}, "special_date"},
		{service.SpecialHoursInput{Date: "2026-12-26", Start: "10:00", End: "10:00"}, "special_start"},
		{service.SpecialHoursInput{Date: "2026-12-26", Start: "", End: "10:00"}, "special_start"},
	}
	for _, c := range cases {
		_, err := add(c.in)
		expectFieldError(t, err, c.field)
	}

	for i := 0; i < service.MaxSpecialPerDate; i++ {
		start := models.FormatClock(8*60 + i*60)
		if _, err := add(service.SpecialHoursInput{Date: "2026-12-28", Start: start, End: models.FormatClock(8*60 + i*60 + 30)}); err != nil {
			t.Fatal(err)
		}
	}
	_, err = add(service.SpecialHoursInput{Date: "2026-12-28", Start: "20:00", End: "21:00"})
	expectFieldError(t, err, "special_date")

	settings, _ := f.svc.Settings(ctx, ownerID, f.mine.ID)
	if len(settings.SpecialHours) != 2+service.MaxSpecialPerDate {
		t.Errorf("special hours listed = %d", len(settings.SpecialHours))
	}
	if err := f.svc.DeleteSpecialHours(ctx, ownerID, f.mine.ID, sh.ID); err != nil {
		t.Fatal(err)
	}
}

func TestSaveBookingRules(t *testing.T) {
	f := newScheduleFixture(t)
	ctx := context.Background()
	err := f.svc.SaveBookingRules(ctx, ownerID, f.mine.ID, service.BookingRulesInput{
		MinNoticeMinutes: "120", MaxAdvanceDays: "90", SlotIntervalMinutes: "20"})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := f.store.Businesses().GetByID(ctx, f.mine.ID)
	if b.BookingRules != (models.BookingRules{MinNoticeMinutes: 120, MaxAdvanceDays: 90, SlotIntervalMinutes: 20}) {
		t.Errorf("rules = %+v", b.BookingRules)
	}
	if in := service.InputFromRules(b.BookingRules); in.SlotIntervalMinutes != "20" || in.MinNoticeMinutes != "120" {
		t.Errorf("InputFromRules = %+v", in)
	}

	err = f.svc.SaveBookingRules(ctx, ownerID, f.mine.ID, service.BookingRulesInput{
		MinNoticeMinutes: "-1", MaxAdvanceDays: "0", SlotIntervalMinutes: "3"})
	for _, field := range []string{"min_notice_minutes", "max_advance_days", "slot_interval_minutes"} {
		expectFieldError(t, err, field)
	}
	err = f.svc.SaveBookingRules(ctx, ownerID, f.mine.ID, service.BookingRulesInput{
		MinNoticeMinutes: "43201", MaxAdvanceDays: "731", SlotIntervalMinutes: "241"})
	for _, field := range []string{"min_notice_minutes", "max_advance_days", "slot_interval_minutes"} {
		expectFieldError(t, err, field)
	}
	b, _ = f.store.Businesses().GetByID(ctx, f.mine.ID)
	if b.SlotIntervalMinutes != 20 {
		t.Error("invalid rules were saved")
	}
}
