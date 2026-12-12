package service

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/nexusknox/bookly/internal/models"
	"github.com/nexusknox/bookly/internal/validation"
)

// Schedule limits. The numeric booking-rule limits are mirrored by CHECK
// constraints in the businesses table.
const (
	MaxBreaksPerDay      = 6
	MaxSpecialPerDate    = 4
	MaxClosureDays       = 366 // longest closure, in days
	MaxScheduleAheadDays = 730 // how far ahead closures and special hours may be set
	MaxMinNoticeMinutes  = 43200
	MaxAdvanceDaysLimit  = 730
	MinSlotInterval      = 5
	MaxSlotInterval      = 240
)

// ScheduleStore is the schedule persistence. Every method addressing one
// row is scoped by business ID.
type ScheduleStore interface {
	ScheduleReader
	ReplaceWeeklyHours(ctx context.Context, businessID int64, hours []models.WorkingHours) error
	CreateBreak(ctx context.Context, b *models.BreakPeriod) error
	DeleteBreak(ctx context.Context, businessID, id int64) error
	CreateClosure(ctx context.Context, c *models.Closure) error
	DeleteClosure(ctx context.Context, businessID, id int64) error
	CreateSpecialHours(ctx context.Context, s *models.SpecialHours) error
	DeleteSpecialHours(ctx context.Context, businessID, id int64) error
}

// ScheduleReader reads the schedule of a business.
type ScheduleReader interface {
	WeeklyHours(ctx context.Context, businessID int64) ([]models.WorkingHours, error)
	Breaks(ctx context.Context, businessID int64) ([]models.BreakPeriod, error)
	Closures(ctx context.Context, businessID int64, from, to models.Date) ([]models.Closure, error)
	SpecialHours(ctx context.Context, businessID int64, from, to models.Date) ([]models.SpecialHours, error)
}

// BookingRulesStore loads businesses and saves their booking rules.
type BookingRulesStore interface {
	BusinessGetter
	SetBookingRules(ctx context.Context, id, ownerID int64, rules models.BookingRules) error
}

// ScheduleService lets owners configure when their businesses take
// bookings: weekly hours, breaks, closures, special hours and booking
// rules. Like the other owner services, it reports models.ErrNotFound for
// businesses the owner does not own.
type ScheduleService struct {
	businesses BookingRulesStore
	schedules  ScheduleStore
	logger     *slog.Logger
	now        func() time.Time
}

// NewScheduleService builds a ScheduleService. now may be nil (time.Now).
func NewScheduleService(businesses BookingRulesStore, schedules ScheduleStore, logger *slog.Logger,
	now func() time.Time) *ScheduleService {
	if now == nil {
		now = time.Now
	}
	return &ScheduleService{businesses: businesses, schedules: schedules, logger: logger, now: now}
}

// today returns the current date in the business's time zone.
func (s *ScheduleService) today(b *models.Business) models.Date {
	return models.DateOf(s.now().In(b.TimeLocation()))
}

// DaySchedule is one weekday on the schedule page.
type DaySchedule struct {
	Weekday     time.Weekday
	Open        bool
	StartMinute int
	EndMinute   int
	Breaks      []models.BreakPeriod
}

// Name returns the weekday name, e.g. "Monday".
func (d DaySchedule) Name() string { return d.Weekday.String() }

// Hours renders the opening window, e.g. "09:00–17:00".
func (d DaySchedule) Hours() string {
	return models.FormatClock(d.StartMinute) + "–" + models.FormatClock(d.EndMinute)
}

// ScheduleSettings is everything shown on a business's schedule page.
type ScheduleSettings struct {
	Business *models.Business
	// Days lists the weekdays Monday first.
	Days         []DaySchedule
	Closures     []models.Closure
	SpecialHours []models.SpecialHours
	Today        models.Date
	MaxDate      models.Date
}

// Settings returns the schedule of a business owned by ownerID, with the
// closures and special hours from today onwards.
func (s *ScheduleService) Settings(ctx context.Context, ownerID, businessID int64) (*ScheduleSettings, error) {
	b, err := owned(ctx, s.businesses, ownerID, businessID)
	if err != nil {
		return nil, err
	}
	hours, err := s.schedules.WeeklyHours(ctx, b.ID)
	if err != nil {
		return nil, err
	}
	breaks, err := s.schedules.Breaks(ctx, b.ID)
	if err != nil {
		return nil, err
	}
	today := s.today(b)
	maxDate := today.AddDays(MaxScheduleAheadDays)
	closures, err := s.schedules.Closures(ctx, b.ID, today, maxDate.AddDays(MaxClosureDays))
	if err != nil {
		return nil, err
	}
	special, err := s.schedules.SpecialHours(ctx, b.ID, today, maxDate)
	if err != nil {
		return nil, err
	}

	settings := &ScheduleSettings{Business: b, Closures: closures, SpecialHours: special, Today: today, MaxDate: maxDate,
		Days: make([]DaySchedule, len(models.WeekdayOrder))}
	byDay := map[time.Weekday]*DaySchedule{}
	for i, wd := range models.WeekdayOrder {
		settings.Days[i].Weekday = wd
		byDay[wd] = &settings.Days[i]
	}
	for _, h := range hours {
		d := byDay[h.Weekday]
		d.Open, d.StartMinute, d.EndMinute = true, h.StartMinute, h.EndMinute
	}
	for _, br := range breaks {
		byDay[br.Weekday].Breaks = append(byDay[br.Weekday].Breaks, br)
	}
	return settings, nil
}

// --- weekly hours ---

// DayHoursInput is one weekday row of the weekly hours form.
type DayHoursInput struct {
	Open  bool
	Start string
	End   string
}

// WeeklyHoursInput holds the weekly hours form, indexed by time.Weekday.
type WeeklyHoursInput [7]DayHoursInput

// DayField returns the form field name used for a weekday's errors.
func DayField(wd time.Weekday) string { return fmt.Sprintf("day_%d", int(wd)) }

// parseTimeRange parses opening and closing times. A closing time of 00:00
// means midnight at the end of the day.
func parseTimeRange(start, end string) (startMin, endMin int, ok bool) {
	startMin, ok1 := validation.ParseClock(start)
	endMin, ok2 := validation.ParseClock(end)
	if endMin == 0 {
		endMin = models.MinutesPerDay
	}
	return startMin, endMin, ok1 && ok2 && startMin < endMin
}

// SaveWeeklyHours validates and replaces the weekly opening hours of a
// business owned by ownerID.
func (s *ScheduleService) SaveWeeklyHours(ctx context.Context, ownerID, businessID int64, in WeeklyHoursInput) error {
	b, err := owned(ctx, s.businesses, ownerID, businessID)
	if err != nil {
		return err
	}
	v := validation.New()
	var hours []models.WorkingHours
	for wd := time.Sunday; wd <= time.Saturday; wd++ {
		day := in[wd]
		if !day.Open {
			continue
		}
		start, end, ok := parseTimeRange(day.Start, day.End)
		v.Check(ok, DayField(wd), "Enter an opening and a closing time, with closing after opening.")
		hours = append(hours, models.WorkingHours{BusinessID: b.ID, Weekday: wd, StartMinute: start, EndMinute: end})
	}
	if !v.Valid() {
		return &ValidationError{Fields: v.Errors}
	}
	if err := s.schedules.ReplaceWeeklyHours(ctx, b.ID, hours); err != nil {
		return err
	}
	s.logger.InfoContext(ctx, "working hours saved", "business_id", b.ID, "open_days", len(hours))
	return nil
}

// --- breaks ---

// BreakInput is the add-break form.
type BreakInput struct {
	Weekday string
	Start   string
	End     string
	Label   string
}

// AddBreak adds a recurring break to a business owned by ownerID. The break
// must fall within that weekday's opening hours.
func (s *ScheduleService) AddBreak(ctx context.Context, ownerID, businessID int64, in BreakInput) (*models.BreakPeriod, error) {
	b, err := owned(ctx, s.businesses, ownerID, businessID)
	if err != nil {
		return nil, err
	}
	in.Label = strings.TrimSpace(in.Label)
	v := validation.New()
	wdNum, ok := validation.ParseInt(in.Weekday)
	v.Check(ok && wdNum >= 0 && wdNum <= 6, "break_weekday", "Choose a day.")
	start, end, ok := parseTimeRange(in.Start, in.End)
	v.Check(ok, "break_start", "Enter a start and an end time, with the end after the start.")
	v.Check(validation.LengthBetween(in.Label, 0, 60), "break_label", "Keep the label under 60 characters.")
	if !v.Valid() {
		return nil, &ValidationError{Fields: v.Errors}
	}
	wd := time.Weekday(wdNum)

	hours, err := s.schedules.WeeklyHours(ctx, b.ID)
	if err != nil {
		return nil, err
	}
	within := false
	for _, h := range hours {
		within = within || (h.Weekday == wd && start >= h.StartMinute && end <= h.EndMinute)
	}
	if !within {
		return nil, &ValidationError{Fields: validation.Errors{
			"break_start": fmt.Sprintf("Breaks must fall within the opening hours for %s.", wd)}}
	}
	breaks, err := s.schedules.Breaks(ctx, b.ID)
	if err != nil {
		return nil, err
	}
	count := 0
	for _, br := range breaks {
		if br.Weekday == wd {
			count++
		}
	}
	if count >= MaxBreaksPerDay {
		return nil, &ValidationError{Fields: validation.Errors{
			"break_weekday": fmt.Sprintf("You can add up to %d breaks per day.", MaxBreaksPerDay)}}
	}

	br := &models.BreakPeriod{BusinessID: b.ID, Weekday: wd, StartMinute: start, EndMinute: end, Label: in.Label}
	if err := s.schedules.CreateBreak(ctx, br); err != nil {
		return nil, err
	}
	return br, nil
}

// DeleteBreak removes a break of a business owned by ownerID.
func (s *ScheduleService) DeleteBreak(ctx context.Context, ownerID, businessID, breakID int64) error {
	b, err := owned(ctx, s.businesses, ownerID, businessID)
	if err != nil {
		return err
	}
	return s.schedules.DeleteBreak(ctx, b.ID, breakID)
}

// --- closures ---

// ClosureInput is the add-closure form. EndDate may be empty for a single day.
type ClosureInput struct {
	StartDate string
	EndDate   string
	Reason    string
}

// AddClosure marks a range of dates as unavailable for a business owned by
// ownerID. Closures may overlap; dates must not be in the past.
func (s *ScheduleService) AddClosure(ctx context.Context, ownerID, businessID int64, in ClosureInput) (*models.Closure, error) {
	b, err := owned(ctx, s.businesses, ownerID, businessID)
	if err != nil {
		return nil, err
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if strings.TrimSpace(in.EndDate) == "" {
		in.EndDate = in.StartDate
	}
	today := s.today(b)
	v := validation.New()
	start, err1 := models.ParseDate(strings.TrimSpace(in.StartDate))
	end, err2 := models.ParseDate(strings.TrimSpace(in.EndDate))
	switch {
	case err1 != nil:
		v.Add("closure_start", "Choose the first day of the closure.")
	case start.Before(today):
		v.Add("closure_start", "The closure cannot start in the past.")
	case start.After(today.AddDays(MaxScheduleAheadDays)):
		v.Add("closure_start", "Closures can be planned up to two years ahead.")
	}
	switch {
	case err2 != nil:
		v.Add("closure_end", "Choose the last day of the closure.")
	case err1 == nil && end.Before(start):
		v.Add("closure_end", "The last day cannot be before the first day.")
	case err1 == nil && start.DaysUntil(end)+1 > MaxClosureDays:
		v.Add("closure_end", "A closure can last at most a year. Add another one for longer periods.")
	}
	v.Check(validation.LengthBetween(in.Reason, 0, 200), "closure_reason", "Keep the reason under 200 characters.")
	if !v.Valid() {
		return nil, &ValidationError{Fields: v.Errors}
	}
	c := &models.Closure{BusinessID: b.ID, StartDate: start, EndDate: end, Reason: in.Reason}
	if err := s.schedules.CreateClosure(ctx, c); err != nil {
		return nil, err
	}
	s.logger.InfoContext(ctx, "closure added", "business_id", b.ID, "from", start.String(), "to", end.String())
	return c, nil
}

// DeleteClosure removes a closure of a business owned by ownerID.
func (s *ScheduleService) DeleteClosure(ctx context.Context, ownerID, businessID, closureID int64) error {
	b, err := owned(ctx, s.businesses, ownerID, businessID)
	if err != nil {
		return err
	}
	return s.schedules.DeleteClosure(ctx, b.ID, closureID)
}

// --- special hours ---

// SpecialHoursInput is the add-special-hours form.
type SpecialHoursInput struct {
	Date  string
	Start string
	End   string
	Note  string
}

// AddSpecialHours adds an opening window for a specific date to a business
// owned by ownerID. A date may have several windows, which must not
// overlap; together they replace that weekday's regular hours and breaks.
func (s *ScheduleService) AddSpecialHours(ctx context.Context, ownerID, businessID int64, in SpecialHoursInput) (*models.SpecialHours, error) {
	b, err := owned(ctx, s.businesses, ownerID, businessID)
	if err != nil {
		return nil, err
	}
	in.Note = strings.TrimSpace(in.Note)
	today := s.today(b)
	v := validation.New()
	date, derr := models.ParseDate(strings.TrimSpace(in.Date))
	switch {
	case derr != nil:
		v.Add("special_date", "Choose a date.")
	case date.Before(today):
		v.Add("special_date", "The date cannot be in the past.")
	case date.After(today.AddDays(MaxScheduleAheadDays)):
		v.Add("special_date", "Special hours can be planned up to two years ahead.")
	}
	start, end, ok := parseTimeRange(in.Start, in.End)
	v.Check(ok, "special_start", "Enter an opening and a closing time, with closing after opening.")
	v.Check(validation.LengthBetween(in.Note, 0, 200), "special_note", "Keep the note under 200 characters.")
	if !v.Valid() {
		return nil, &ValidationError{Fields: v.Errors}
	}

	existing, err := s.schedules.SpecialHours(ctx, b.ID, date, date)
	if err != nil {
		return nil, err
	}
	if len(existing) >= MaxSpecialPerDate {
		return nil, &ValidationError{Fields: validation.Errors{
			"special_date": fmt.Sprintf("A date can have up to %d opening windows.", MaxSpecialPerDate)}}
	}
	for _, e := range existing {
		if start < e.EndMinute && e.StartMinute < end {
			return nil, &ValidationError{Fields: validation.Errors{
				"special_start": fmt.Sprintf("This overlaps the %s window already set for that date.", e.TimeLabel())}}
		}
	}

	sh := &models.SpecialHours{BusinessID: b.ID, Date: date, StartMinute: start, EndMinute: end, Note: in.Note}
	if err := s.schedules.CreateSpecialHours(ctx, sh); err != nil {
		return nil, err
	}
	s.logger.InfoContext(ctx, "special hours added", "business_id", b.ID, "date", date.String())
	return sh, nil
}

// DeleteSpecialHours removes a special opening window of a business owned by ownerID.
func (s *ScheduleService) DeleteSpecialHours(ctx context.Context, ownerID, businessID, id int64) error {
	b, err := owned(ctx, s.businesses, ownerID, businessID)
	if err != nil {
		return err
	}
	return s.schedules.DeleteSpecialHours(ctx, b.ID, id)
}

// --- booking rules ---

// BookingRulesInput is the booking rules form.
type BookingRulesInput struct {
	MinNoticeMinutes    string
	MaxAdvanceDays      string
	SlotIntervalMinutes string
}

// InputFromRules returns form values for editing r.
func InputFromRules(r models.BookingRules) BookingRulesInput {
	return BookingRulesInput{
		MinNoticeMinutes:    strconv.Itoa(r.MinNoticeMinutes),
		MaxAdvanceDays:      strconv.Itoa(r.MaxAdvanceDays),
		SlotIntervalMinutes: strconv.Itoa(r.SlotIntervalMinutes),
	}
}

// SaveBookingRules validates and saves the booking rules of a business
// owned by ownerID.
func (s *ScheduleService) SaveBookingRules(ctx context.Context, ownerID, businessID int64, in BookingRulesInput) error {
	b, err := owned(ctx, s.businesses, ownerID, businessID)
	if err != nil {
		return err
	}
	v := validation.New()
	notice, ok := validation.ParseInt(in.MinNoticeMinutes)
	v.Check(ok && notice >= 0 && notice <= MaxMinNoticeMinutes, "min_notice_minutes",
		"Minimum notice must be between 0 and 43200 minutes (30 days).")
	advance, ok := validation.ParseInt(in.MaxAdvanceDays)
	v.Check(ok && advance >= 1 && advance <= MaxAdvanceDaysLimit, "max_advance_days",
		"The booking window must be between 1 and 730 days.")
	interval, ok := validation.ParseInt(in.SlotIntervalMinutes)
	v.Check(ok && interval >= MinSlotInterval && interval <= MaxSlotInterval, "slot_interval_minutes",
		"The slot interval must be between 5 and 240 minutes.")
	if !v.Valid() {
		return &ValidationError{Fields: v.Errors}
	}
	rules := models.BookingRules{MinNoticeMinutes: notice, MaxAdvanceDays: advance, SlotIntervalMinutes: interval}
	if err := s.businesses.SetBookingRules(ctx, b.ID, ownerID, rules); err != nil {
		return err
	}
	s.logger.InfoContext(ctx, "booking rules saved", "business_id", b.ID,
		"min_notice_minutes", notice, "max_advance_days", advance, "slot_interval_minutes", interval)
	return nil
}
