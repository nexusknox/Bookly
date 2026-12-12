package models

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"time"
)

// MinutesPerDay is the number of minutes in a calendar day. Times of day
// are stored as minutes after local midnight; 1440 means "midnight at the
// end of the day".
const MinutesPerDay = 24 * 60

// Date is a calendar date without a time or time zone, such as a holiday.
// It is stored in PostgreSQL DATE columns.
type Date struct {
	Year  int
	Month time.Month
	Day   int
}

const dateLayout = "2006-01-02"

// NewDate returns the date y-m-d, normalising out-of-range values the way
// time.Date does (e.g. 31 April becomes 1 May).
func NewDate(y int, m time.Month, d int) Date {
	return DateOf(time.Date(y, m, d, 0, 0, 0, 0, time.UTC))
}

// DateOf returns the calendar date of t in t's own location.
func DateOf(t time.Time) Date {
	y, m, d := t.Date()
	return Date{Year: y, Month: m, Day: d}
}

// ParseDate parses a date in YYYY-MM-DD form.
func ParseDate(s string) (Date, error) {
	t, err := time.Parse(dateLayout, s)
	if err != nil {
		return Date{}, fmt.Errorf("invalid date %q", s)
	}
	return DateOf(t), nil
}

// utc returns midnight UTC on d; it is used for date arithmetic only.
func (d Date) utc() time.Time { return time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, time.UTC) }

// IsZero reports whether d is the zero Date.
func (d Date) IsZero() bool { return d == Date{} }

// String returns the date as YYYY-MM-DD.
func (d Date) String() string { return d.utc().Format(dateLayout) }

// Label returns the date for display, e.g. "Mon 14 Dec 2026".
func (d Date) Label() string { return d.utc().Format("Mon 2 Jan 2006") }

// LongLabel returns the date for headings, e.g. "Monday 14 December 2026".
func (d Date) LongLabel() string { return d.utc().Format("Monday 2 January 2006") }

// Weekday returns the day of the week of d.
func (d Date) Weekday() time.Weekday { return d.utc().Weekday() }

// AddDays returns d plus n days (n may be negative).
func (d Date) AddDays(n int) Date { return DateOf(d.utc().AddDate(0, 0, n)) }

// DaysUntil returns the number of days from d to o (negative if o is earlier).
func (d Date) DaysUntil(o Date) int { return int(o.utc().Sub(d.utc()).Hours() / 24) }

// Before reports whether d is earlier than o.
func (d Date) Before(o Date) bool { return d.utc().Before(o.utc()) }

// After reports whether d is later than o.
func (d Date) After(o Date) bool { return d.utc().After(o.utc()) }

// Scan implements sql.Scanner for DATE columns.
func (d *Date) Scan(src any) error {
	switch v := src.(type) {
	case time.Time:
		*d = DateOf(v)
		return nil
	case string:
		p, err := ParseDate(v)
		*d = p
		return err
	case []byte:
		p, err := ParseDate(string(v))
		*d = p
		return err
	}
	return fmt.Errorf("cannot scan %T into Date", src)
}

// Value implements driver.Valuer. Dates are sent as YYYY-MM-DD text so the
// database never reinterprets them in a session time zone.
func (d Date) Value() (driver.Value, error) { return d.String(), nil }

// FormatClock renders minutes after midnight as "HH:MM" (1440 is "24:00").
func FormatClock(minutes int) string {
	return fmt.Sprintf("%02d:%02d", minutes/60, minutes%60)
}

// ClockInput renders minutes after midnight for an <input type="time">,
// which cannot show 24:00; the end of the day is shown as 00:00.
func ClockInput(minutes int) string {
	return FormatClock(minutes % MinutesPerDay)
}

// WeekdayOrder lists weekdays Monday first, the order used on screen.
var WeekdayOrder = []time.Weekday{
	time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday, time.Saturday, time.Sunday,
}

// WorkingHours is the regular opening window of a business on one weekday.
type WorkingHours struct {
	BusinessID  int64
	Weekday     time.Weekday
	StartMinute int
	EndMinute   int
}

// Label renders the window, e.g. "09:00–17:00".
func (h WorkingHours) Label() string {
	return FormatClock(h.StartMinute) + "–" + FormatClock(h.EndMinute)
}

// BreakPeriod is a recurring break within a weekday's working hours.
type BreakPeriod struct {
	ID          int64
	BusinessID  int64
	Weekday     time.Weekday
	StartMinute int
	EndMinute   int
	Label       string
	CreatedAt   time.Time
}

// TimeLabel renders the break, e.g. "12:00–13:00".
func (b BreakPeriod) TimeLabel() string {
	return FormatClock(b.StartMinute) + "–" + FormatClock(b.EndMinute)
}

// Closure is a range of dates (both inclusive) on which a business takes no
// bookings, such as a public holiday or a vacation.
type Closure struct {
	ID         int64
	BusinessID int64
	StartDate  Date
	EndDate    Date
	Reason     string
	CreatedAt  time.Time
}

// Covers reports whether d falls within the closure.
func (c Closure) Covers(d Date) bool { return !d.Before(c.StartDate) && !d.After(c.EndDate) }

// Days returns the number of days in the closure.
func (c Closure) Days() int { return c.StartDate.DaysUntil(c.EndDate) + 1 }

// SpecialHours is an opening window for one specific date. When a date has
// special hours, they replace the regular hours and breaks of that weekday.
type SpecialHours struct {
	ID          int64
	BusinessID  int64
	Date        Date
	StartMinute int
	EndMinute   int
	Note        string
	CreatedAt   time.Time
}

// TimeLabel renders the window, e.g. "10:00–14:00".
func (s SpecialHours) TimeLabel() string {
	return FormatClock(s.StartMinute) + "–" + FormatClock(s.EndMinute)
}

// BookingRules restrict when customers may book a business.
type BookingRules struct {
	// MinNoticeMinutes is how long before its start an appointment must be booked.
	MinNoticeMinutes int
	// MaxAdvanceDays is how many days ahead (counted from today in the
	// business's time zone) customers may book.
	MaxAdvanceDays int
	// SlotIntervalMinutes is the spacing of the start times offered.
	SlotIntervalMinutes int
}

// DefaultBookingRules mirror the column defaults in the businesses table.
var DefaultBookingRules = BookingRules{MinNoticeMinutes: 60, MaxAdvanceDays: 60, SlotIntervalMinutes: 15}

// AppointmentStatus is the lifecycle state of an appointment.
type AppointmentStatus string

const (
	AppointmentPending   AppointmentStatus = "pending"
	AppointmentConfirmed AppointmentStatus = "confirmed"
	AppointmentRejected  AppointmentStatus = "rejected"
	AppointmentCancelled AppointmentStatus = "cancelled"
	AppointmentCompleted AppointmentStatus = "completed"
	AppointmentNoShow    AppointmentStatus = "no_show"
)

// BlocksTime reports whether an appointment in this status occupies the
// business's time. Pending requests do, so two customers cannot request
// the same slot.
func (s AppointmentStatus) BlocksTime() bool {
	return s == AppointmentPending || s == AppointmentConfirmed
}

// Appointment is a booked time with a business. The service details are a
// snapshot taken at booking time.
type Appointment struct {
	ID                  int64
	BusinessID          int64
	ServiceID           int64
	CustomerID          int64
	ServiceName         string
	PriceCents          int64
	Currency            string
	DurationMinutes     int
	BufferBeforeMinutes int
	BufferAfterMinutes  int
	StartsAt            time.Time
	EndsAt              time.Time
	// BlockedFrom and BlockedUntil include the preparation and clean-up
	// buffers; this is the time no other appointment may overlap.
	BlockedFrom   time.Time
	BlockedUntil  time.Time
	Status        AppointmentStatus
	CustomerNotes string
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// Scheduling errors.
var (
	// ErrSlotUnavailable means the requested time is outside the business's
	// availability or was taken by another booking.
	ErrSlotUnavailable = errors.New("time slot is not available")
	// ErrServiceInUse means a service cannot be deleted because appointments
	// reference it.
	ErrServiceInUse = errors.New("service has appointments")
)
