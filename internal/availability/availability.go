// Package availability calculates the appointment slots a business can
// offer. It is pure computation: callers load the schedule, rules and
// existing bookings and pass them in, so the engine is independent of HTTP
// and the database and is easy to test.
//
// Working hours are wall-clock times in the business's time zone. For each
// date they are converted to absolute instants, which handles daylight
// saving time: on a 23-hour day the skipped hour offers no slots, and on a
// 25-hour day a window spans its real length.
package availability

import (
	"sort"
	"time"

	"github.com/nexusknox/bookly/internal/models"
)

// Range is a span of wall-clock minutes after local midnight, [Start, End).
// End may be models.MinutesPerDay (midnight at the end of the day).
type Range struct {
	Start int
	End   int
}

// Interval is a span of absolute time, [Start, End).
type Interval struct {
	Start time.Time
	End   time.Time
}

// Overlaps reports whether i and o share any time. Touching intervals
// (one ends when the other starts) do not overlap.
func (i Interval) Overlaps(o Interval) bool {
	return i.Start.Before(o.End) && o.Start.Before(i.End)
}

// Rules restrict when bookings may be made.
type Rules struct {
	// SlotInterval is the spacing of offered start times. When zero or
	// negative, slots are spaced by the service duration.
	SlotInterval time.Duration
	// MinNotice is the minimum time between now and an appointment's start.
	MinNotice time.Duration
	// MaxAdvanceDays is the last bookable date, counted in days from today
	// in the business's time zone (0 means only today).
	MaxAdvanceDays int
}

// RulesFrom converts stored booking rules.
func RulesFrom(r models.BookingRules) Rules {
	return Rules{
		SlotInterval:   time.Duration(r.SlotIntervalMinutes) * time.Minute,
		MinNotice:      time.Duration(r.MinNoticeMinutes) * time.Minute,
		MaxAdvanceDays: r.MaxAdvanceDays,
	}
}

// Schedule describes when a business works.
type Schedule struct {
	// Location is the business's time zone. Nil means UTC.
	Location *time.Location
	// Weekly holds the regular opening windows, indexed by time.Weekday.
	Weekly [7][]Range
	// Breaks are removed from the regular windows of their weekday.
	Breaks [7][]Range
	// Closures are inclusive date ranges with no availability. They take
	// precedence over everything else and may overlap each other.
	Closures []models.Closure
	// Special replaces the regular windows and breaks on specific dates.
	Special map[models.Date][]Range
	Rules   Rules
}

// Service is the part of a service that determines the time it occupies.
type Service struct {
	Duration     time.Duration
	BufferBefore time.Duration
	BufferAfter  time.Duration
}

// ServiceFrom converts a stored service.
func ServiceFrom(s *models.Service) Service {
	return Service{
		Duration:     time.Duration(s.DurationMinutes) * time.Minute,
		BufferBefore: time.Duration(s.BufferBeforeMinutes) * time.Minute,
		BufferAfter:  time.Duration(s.BufferAfterMinutes) * time.Minute,
	}
}

// Slot is an offered appointment time.
type Slot struct {
	// Start and End bound the appointment itself.
	Start time.Time
	End   time.Time
	// Blocked additionally includes the preparation and clean-up buffers.
	Blocked Interval
}

// Status explains the outcome for a day.
type Status string

const (
	// StatusOpen means at least one slot is available.
	StatusOpen Status = "open"
	// StatusPast means the date is before today.
	StatusPast Status = "past"
	// StatusTooFar means the date is beyond the advance booking window.
	StatusTooFar Status = "too_far"
	// StatusClosed means the business does not work that day.
	StatusClosed Status = "closed"
	// StatusNoTimes means the business works that day but no slot fits,
	// even ignoring bookings: the service is too long for the opening
	// windows or the remaining time is within the minimum notice.
	StatusNoTimes Status = "no_times"
	// StatusFullyBooked means slots would exist but bookings take them all.
	StatusFullyBooked Status = "fully_booked"
)

// Day is the availability of one date.
type Day struct {
	Date   models.Date
	Status Status
	Slots  []Slot
}

func (s *Schedule) location() *time.Location {
	if s.Location == nil {
		return time.UTC
	}
	return s.Location
}

// Today returns the current date in the business's time zone.
func (s *Schedule) Today(now time.Time) models.Date {
	return models.DateOf(now.In(s.location()))
}

// LastBookableDate returns the latest date customers may book.
func (s *Schedule) LastBookableDate(now time.Time) models.Date {
	days := s.Rules.MaxAdvanceDays
	if days < 0 {
		days = 0
	}
	return s.Today(now).AddDays(days)
}

// closed reports whether any closure covers d.
func (s *Schedule) closed(d models.Date) bool {
	for _, c := range s.Closures {
		if c.Covers(d) {
			return true
		}
	}
	return false
}

// WorkingRanges returns the opening windows of d after applying closures,
// special hours and breaks. The result is sorted and non-overlapping.
func (s *Schedule) WorkingRanges(d models.Date) []Range {
	if s.closed(d) {
		return nil
	}
	if special, ok := s.Special[d]; ok && len(special) > 0 {
		return normalize(special)
	}
	wd := d.Weekday()
	return subtract(normalize(s.Weekly[wd]), normalize(s.Breaks[wd]))
}

// Day returns the slots available on date d for svc, given the current
// time and the intervals already occupied by bookings (including their
// buffers). A slot is offered when:
//
//   - its start lies on the slot grid, which begins at each window's start;
//   - the appointment and its buffers fit inside one working window, so
//     preparation and clean-up never fall outside working hours or into a
//     break;
//   - it starts at least MinNotice after now, on a date no later than the
//     advance booking window allows;
//   - its blocked time does not overlap any busy interval.
func (s *Schedule) Day(d models.Date, svc Service, now time.Time, busy []Interval) Day {
	day := Day{Date: d}
	today := s.Today(now)
	switch {
	case d.Before(today):
		day.Status = StatusPast
		return day
	case d.After(s.LastBookableDate(now)):
		day.Status = StatusTooFar
		return day
	}
	ranges := s.WorkingRanges(d)
	if len(ranges) == 0 || svc.Duration <= 0 {
		day.Status = StatusClosed
		return day
	}

	loc := s.location()
	step := s.Rules.SlotInterval
	if step <= 0 {
		step = svc.Duration
	}
	stepMinutes := int(step / time.Minute)
	if stepMinutes < 1 {
		stepMinutes = 1
	}
	earliest := now.Add(s.Rules.MinNotice)

	possible := 0
	for _, r := range ranges {
		window := Interval{Start: instant(d, r.Start, loc), End: instant(d, r.End, loc)}
		for m := r.Start; m < r.End; m += stepMinutes {
			start, exact := wallTime(d, m, loc)
			if !exact {
				continue // this wall-clock time does not exist (DST gap)
			}
			slot := Slot{Start: start, End: start.Add(svc.Duration)}
			slot.Blocked = Interval{Start: start.Add(-svc.BufferBefore), End: slot.End.Add(svc.BufferAfter)}
			if slot.Blocked.Start.Before(window.Start) || slot.Blocked.End.After(window.End) {
				continue
			}
			if start.Before(earliest) {
				continue
			}
			possible++
			if overlapsAny(slot.Blocked, busy) {
				continue
			}
			day.Slots = append(day.Slots, slot)
		}
	}

	switch {
	case len(day.Slots) > 0:
		day.Status = StatusOpen
	case possible > 0:
		day.Status = StatusFullyBooked
	default:
		day.Status = StatusNoTimes
	}
	return day
}

// SlotAt returns the slot starting exactly at start, if it is available.
// It is how a requested booking time is validated against the schedule.
func (s *Schedule) SlotAt(start time.Time, svc Service, now time.Time, busy []Interval) (Slot, bool) {
	d := models.DateOf(start.In(s.location()))
	for _, slot := range s.Day(d, svc, now, busy).Slots {
		if slot.Start.Equal(start) {
			return slot, true
		}
	}
	return Slot{}, false
}

// DayBounds returns the absolute start and end of date d in the business's
// time zone. Days are 23, 24 or 25 hours long around DST changes.
func (s *Schedule) DayBounds(d models.Date) Interval {
	loc := s.location()
	return Interval{Start: instant(d, 0, loc), End: instant(d, models.MinutesPerDay, loc)}
}

func overlapsAny(i Interval, busy []Interval) bool {
	for _, b := range busy {
		if i.Overlaps(b) {
			return true
		}
	}
	return false
}

// normalize clips ranges to the day, drops empty ones, sorts them and
// merges overlapping or touching ranges.
func normalize(in []Range) []Range {
	rs := make([]Range, 0, len(in))
	for _, r := range in {
		r.Start = max(r.Start, 0)
		r.End = min(r.End, models.MinutesPerDay)
		if r.Start < r.End {
			rs = append(rs, r)
		}
	}
	sort.Slice(rs, func(i, j int) bool { return rs[i].Start < rs[j].Start })
	out := rs[:0]
	for _, r := range rs {
		if n := len(out); n > 0 && r.Start <= out[n-1].End {
			out[n-1].End = max(out[n-1].End, r.End)
			continue
		}
		out = append(out, r)
	}
	return out
}

// subtract removes the (normalized) cut ranges from the (normalized) base ranges.
func subtract(base, cut []Range) []Range {
	var out []Range
	for _, b := range base {
		pieces := []Range{b}
		for _, c := range cut {
			var next []Range
			for _, p := range pieces {
				if c.End <= p.Start || c.Start >= p.End {
					next = append(next, p)
					continue
				}
				if c.Start > p.Start {
					next = append(next, Range{p.Start, c.Start})
				}
				if c.End < p.End {
					next = append(next, Range{c.End, p.End})
				}
			}
			pieces = next
		}
		out = append(out, pieces...)
	}
	return out
}

// instant converts a wall-clock minute on date d to an absolute time. A
// wall time skipped by a DST change maps to the moment of the change, so a
// window starting or ending in the gap still has a sensible boundary.
func instant(d models.Date, minute int, loc *time.Location) time.Time {
	t, _ := wallTime(d, minute, loc)
	return t
}

// wallTime converts a wall-clock minute on date d (minute may be 1440 for
// the following midnight) to an absolute time and reports whether that
// wall time exists. When a DST change repeats the time, the earlier
// instant is returned. When it skips the time, the moment of the change is
// returned with exact == false.
func wallTime(d models.Date, minute int, loc *time.Location) (t time.Time, exact bool) {
	d = d.AddDays(minute / models.MinutesPerDay)
	minute %= models.MinutesPerDay
	hour, mins := minute/60, minute%60
	want := time.Date(d.Year, d.Month, d.Day, hour, mins, 0, 0, time.UTC)

	t = time.Date(d.Year, d.Month, d.Day, hour, mins, 0, 0, loc)
	got := wallClock(t)
	if got.Equal(want) {
		return earliestOccurrence(t, want), true
	}
	// Skipped by a DST change: return the transition instant, which is a
	// boundary of the zone period t landed in.
	start, end := t.ZoneBounds()
	if got.After(want) && !start.IsZero() {
		return start, false
	}
	if !end.IsZero() {
		return end, false
	}
	return t, false
}

// earliestOccurrence returns the first instant whose wall clock reads want,
// given t which reads want. It differs from t only when the clocks were
// turned back and want occurs twice.
func earliestOccurrence(t, want time.Time) time.Time {
	start, _ := t.ZoneBounds()
	if start.IsZero() {
		return t
	}
	_, offset := t.Zone()
	_, prevOffset := start.Add(-time.Nanosecond).Zone()
	if prevOffset <= offset {
		return t
	}
	earlier := t.Add(-time.Duration(prevOffset-offset) * time.Second)
	if earlier.Before(start) && wallClock(earlier).Equal(want) {
		return earlier
	}
	return t
}

// wallClock returns t's local date and clock reading as a UTC time, for
// comparing wall-clock readings.
func wallClock(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), time.UTC)
}
