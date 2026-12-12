package availability

import (
	"reflect"
	"strings"
	"testing"
	"time"
	_ "time/tzdata" // make IANA zones available on every test machine

	"github.com/nexusknox/bookly/internal/models"
)

func hm(h, m int) int { return h*60 + m }

func mustLoad(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// officeHours is a Monday–Friday 09:00–17:00 schedule in loc with 30-minute
// slots, no minimum notice and a 30-day booking window.
func officeHours(loc *time.Location) *Schedule {
	s := &Schedule{
		Location: loc,
		Rules:    Rules{SlotInterval: 30 * time.Minute, MaxAdvanceDays: 30},
	}
	for wd := time.Monday; wd <= time.Friday; wd++ {
		s.Weekly[wd] = []Range{{hm(9, 0), hm(17, 0)}}
	}
	return s
}

func minutes(n int) time.Duration { return time.Duration(n) * time.Minute }

func svc(duration, before, after int) Service {
	return Service{Duration: minutes(duration), BufferBefore: minutes(before), BufferAfter: minutes(after)}
}

// starts lists slot start times as local "15:04".
func starts(d Day) []string {
	out := make([]string, len(d.Slots))
	for i, s := range d.Slots {
		out[i] = s.Start.Format("15:04")
	}
	return out
}

func at(loc *time.Location, y int, mo time.Month, d, h, m int) time.Time {
	return time.Date(y, mo, d, h, m, 0, 0, loc)
}

var (
	monday  = models.NewDate(2026, time.December, 14)
	tuesday = monday.AddDays(1)
	sunday  = monday.AddDays(6)
	// Sunday 13 December 2026, 08:00 UTC: before the test week starts.
	weekStart = time.Date(2026, time.December, 13, 8, 0, 0, 0, time.UTC)
)

func expectStarts(t *testing.T, d Day, want ...string) {
	t.Helper()
	if got := starts(d); !reflect.DeepEqual(got, want) {
		t.Errorf("slots = %v\nwant    %v", got, want)
	}
}

func TestNormalWorkingDay(t *testing.T) {
	s := officeHours(time.UTC)
	d := s.Day(monday, svc(60, 0, 0), weekStart, nil)
	if d.Status != StatusOpen || len(d.Slots) != 15 {
		t.Fatalf("status %s, %d slots: %v", d.Status, len(d.Slots), starts(d))
	}
	first, last := d.Slots[0], d.Slots[len(d.Slots)-1]
	if !first.Start.Equal(at(time.UTC, 2026, 12, 14, 9, 0)) || !first.End.Equal(at(time.UTC, 2026, 12, 14, 10, 0)) {
		t.Errorf("first slot %v–%v", first.Start, first.End)
	}
	if !last.Start.Equal(at(time.UTC, 2026, 12, 14, 16, 0)) || !last.End.Equal(at(time.UTC, 2026, 12, 14, 17, 0)) {
		t.Errorf("last slot %v–%v", last.Start, last.End)
	}
	if first.Blocked != (Interval{first.Start, first.End}) {
		t.Errorf("blocked without buffers = %+v", first.Blocked)
	}
}

func TestSlotIntervalIsConfigurable(t *testing.T) {
	s := officeHours(time.UTC)
	s.Rules.SlotInterval = 20 * time.Minute
	d := s.Day(monday, svc(45, 0, 0), weekStart, nil)
	got := starts(d)
	if got[0] != "09:00" || got[1] != "09:20" || got[len(got)-1] != "16:00" || len(got) != 22 {
		t.Errorf("20-minute grid: %v", got)
	}

	// Without an interval, slots are spaced by the service duration.
	s.Rules.SlotInterval = 0
	expectStarts(t, s.Day(monday, svc(90, 0, 0), weekStart, nil), "09:00", "10:30", "12:00", "13:30", "15:00")
}

func TestBreakPeriods(t *testing.T) {
	s := officeHours(time.UTC)
	s.Breaks[time.Monday] = []Range{{hm(12, 0), hm(13, 0)}}
	d := s.Day(monday, svc(60, 0, 0), weekStart, nil)
	got := strings.Join(starts(d), " ")
	want := "09:00 09:30 10:00 10:30 11:00 13:00 13:30 14:00 14:30 15:00 15:30 16:00"
	if got != want {
		t.Errorf("slots = %s\nwant    %s", got, want)
	}

	// The slot grid restarts where the break ends.
	s.Breaks[time.Monday] = []Range{{hm(12, 0), hm(12, 45)}}
	got = strings.Join(starts(s.Day(monday, svc(30, 0, 0), weekStart, nil)), " ")
	if !strings.Contains(got, "11:30 12:45 13:15") || strings.Contains(got, "12:00") {
		t.Errorf("grid after break: %s", got)
	}

	// Breaks only apply to their weekday.
	if len(s.Day(tuesday, svc(60, 0, 0), weekStart, nil).Slots) != 15 {
		t.Error("Monday break affected Tuesday")
	}
}

func TestBufferTimesFitInsideWorkingHours(t *testing.T) {
	s := officeHours(time.UTC)
	s.Rules.SlotInterval = 15 * time.Minute
	d := s.Day(monday, svc(30, 15, 10), weekStart, nil)
	got := starts(d)
	// 15 minutes of preparation must fit after opening, and 10 minutes of
	// clean-up before closing.
	if got[0] != "09:15" || got[len(got)-1] != "16:15" {
		t.Errorf("first/last = %s/%s", got[0], got[len(got)-1])
	}
	first := d.Slots[0]
	if !first.Blocked.Start.Equal(at(time.UTC, 2026, 12, 14, 9, 0)) || !first.Blocked.End.Equal(at(time.UTC, 2026, 12, 14, 9, 55)) {
		t.Errorf("blocked = %+v", first.Blocked)
	}

	// Buffers may not reach into a break either.
	s.Breaks[time.Monday] = []Range{{hm(12, 0), hm(13, 0)}}
	for _, slot := range s.Day(monday, svc(30, 15, 10), weekStart, nil).Slots {
		brk := Interval{at(time.UTC, 2026, 12, 14, 12, 0), at(time.UTC, 2026, 12, 14, 13, 0)}
		if slot.Blocked.Overlaps(brk) {
			t.Errorf("slot %s overlaps the break", slot.Start.Format("15:04"))
		}
	}
}

func TestDifferentServiceDurations(t *testing.T) {
	s := officeHours(time.UTC)
	s.Rules.SlotInterval = 60 * time.Minute
	cases := []struct {
		duration int
		want     int
	}{{15, 8}, {60, 8}, {90, 7}, {240, 5}, {480, 1}}
	for _, c := range cases {
		if got := len(s.Day(monday, svc(c.duration, 0, 0), weekStart, nil).Slots); got != c.want {
			t.Errorf("%d-minute service: %d slots, want %d", c.duration, got, c.want)
		}
	}
	// Longer than the whole window: the day is open but nothing fits.
	if d := s.Day(monday, svc(540, 0, 0), weekStart, nil); d.Status != StatusNoTimes || len(d.Slots) != 0 {
		t.Errorf("9-hour service: %s %v", d.Status, starts(d))
	}
}

func TestExistingBookingsBlockSlots(t *testing.T) {
	s := officeHours(time.UTC)
	busy := []Interval{{at(time.UTC, 2026, 12, 14, 10, 0), at(time.UTC, 2026, 12, 14, 11, 0)}}
	got := starts(s.Day(monday, svc(60, 0, 0), weekStart, busy))
	for _, blocked := range []string{"09:30", "10:00", "10:30"} {
		for _, g := range got {
			if g == blocked {
				t.Errorf("slot %s overlaps the booking", blocked)
			}
		}
	}
	// Back-to-back appointments are allowed.
	if got[0] != "09:00" || got[1] != "11:00" {
		t.Errorf("slots around booking: %v", got)
	}

	// The new appointment's own buffers count too: a 30-minute service with
	// 15 minutes of clean-up at 09:30 would run into the 10:00 booking.
	got = starts(s.Day(monday, svc(30, 0, 15), weekStart, busy))
	if got[0] != "09:00" || got[1] != "11:00" {
		t.Errorf("with clean-up buffer: %v", got)
	}
}

func TestOverlappingBookings(t *testing.T) {
	s := officeHours(time.UTC)
	// A pending request and a confirmed appointment that overlap each other
	// (for example, written before a schedule change) are both respected.
	busy := []Interval{
		{at(time.UTC, 2026, 12, 14, 9, 0), at(time.UTC, 2026, 12, 14, 10, 30)},
		{at(time.UTC, 2026, 12, 14, 10, 0), at(time.UTC, 2026, 12, 14, 12, 0)},
		{at(time.UTC, 2026, 12, 14, 11, 0), at(time.UTC, 2026, 12, 14, 11, 30)},
	}
	got := starts(s.Day(monday, svc(60, 0, 0), weekStart, busy))
	if got[0] != "12:00" {
		t.Errorf("first free slot = %v, want 12:00", got)
	}
}

func TestFullyBookedDay(t *testing.T) {
	s := officeHours(time.UTC)
	busy := []Interval{
		{at(time.UTC, 2026, 12, 14, 9, 0), at(time.UTC, 2026, 12, 14, 13, 0)},
		{at(time.UTC, 2026, 12, 14, 13, 0), at(time.UTC, 2026, 12, 14, 17, 0)},
	}
	d := s.Day(monday, svc(30, 0, 0), weekStart, busy)
	if d.Status != StatusFullyBooked || len(d.Slots) != 0 {
		t.Errorf("status %s, slots %v", d.Status, starts(d))
	}
	// A gap too short for the service is still fully booked.
	busy[1].Start = at(time.UTC, 2026, 12, 14, 13, 30)
	if d := s.Day(monday, svc(60, 0, 0), weekStart, busy); d.Status != StatusFullyBooked {
		t.Errorf("short gap: %s %v", d.Status, starts(d))
	}
	// A booking on another day does not matter.
	if d := s.Day(tuesday, svc(30, 0, 0), weekStart, busy); d.Status != StatusOpen {
		t.Errorf("Tuesday: %s", d.Status)
	}
}

func TestClosedWeekday(t *testing.T) {
	s := officeHours(time.UTC)
	if d := s.Day(sunday, svc(30, 0, 0), weekStart, nil); d.Status != StatusClosed || len(d.Slots) != 0 {
		t.Errorf("Sunday: %s %v", d.Status, starts(d))
	}
}

func TestUnavailableDates(t *testing.T) {
	s := officeHours(time.UTC)
	s.Closures = []models.Closure{
		{StartDate: models.NewDate(2026, 12, 24), EndDate: models.NewDate(2026, 12, 26)},
		// Overlaps the first closure.
		{StartDate: models.NewDate(2026, 12, 25), EndDate: models.NewDate(2026, 12, 28)},
		{StartDate: monday, EndDate: monday},
	}
	for d := models.NewDate(2026, 12, 24); !d.After(models.NewDate(2026, 12, 28)); d = d.AddDays(1) {
		if got := s.Day(d, svc(30, 0, 0), weekStart, nil); got.Status != StatusClosed {
			t.Errorf("%s: %s", d, got.Status)
		}
	}
	if got := s.Day(monday, svc(30, 0, 0), weekStart, nil); got.Status != StatusClosed {
		t.Errorf("single-day closure: %s", got.Status)
	}
	if got := s.Day(models.NewDate(2026, 12, 29), svc(30, 0, 0), weekStart, nil); got.Status != StatusOpen {
		t.Errorf("day after closures: %s", got.Status)
	}
}

func TestSpecialHours(t *testing.T) {
	s := officeHours(time.UTC)
	s.Breaks[time.Monday] = []Range{{hm(12, 0), hm(13, 0)}}
	s.Special = map[models.Date][]Range{
		// Replaces Monday's hours and its break.
		monday: {{hm(14, 0), hm(15, 0)}, {hm(10, 0), hm(12, 30)}},
		// Opens a normally closed Sunday.
		sunday: {{hm(11, 0), hm(13, 0)}},
	}
	expectStarts(t, s.Day(monday, svc(60, 0, 0), weekStart, nil), "10:00", "10:30", "11:00", "11:30", "14:00")
	expectStarts(t, s.Day(sunday, svc(60, 0, 0), weekStart, nil), "11:00", "11:30", "12:00")

	// Overlapping special windows on the same date are merged.
	s.Special[tuesday] = []Range{{hm(9, 0), hm(10, 0)}, {hm(9, 30), hm(11, 0)}}
	expectStarts(t, s.Day(tuesday, svc(120, 0, 0), weekStart, nil), "09:00")

	// A closure beats special hours.
	s.Closures = []models.Closure{{StartDate: sunday, EndDate: sunday}}
	if got := s.Day(sunday, svc(60, 0, 0), weekStart, nil); got.Status != StatusClosed {
		t.Errorf("closure over special hours: %s", got.Status)
	}
}

func TestMinimumAdvanceNotice(t *testing.T) {
	s := officeHours(time.UTC)
	now := at(time.UTC, 2026, 12, 14, 10, 10)

	expectStarts(t, s.Day(monday, svc(60, 0, 0), now, nil),
		"10:30", "11:00", "11:30", "12:00", "12:30", "13:00", "13:30", "14:00", "14:30", "15:00", "15:30", "16:00")

	s.Rules.MinNotice = time.Hour
	got := starts(s.Day(monday, svc(60, 0, 0), now, nil))
	if got[0] != "11:30" {
		t.Errorf("with 1 h notice first slot = %s", got[0])
	}

	// A slot exactly at the notice boundary is allowed.
	s.Rules.MinNotice = 50 * time.Minute
	if got := starts(s.Day(monday, svc(60, 0, 0), now, nil)); got[0] != "11:00" {
		t.Errorf("boundary: first slot = %s", got[0])
	}

	// Late in the day nothing is left, which is not the same as booked out.
	s.Rules.MinNotice = time.Hour
	late := at(time.UTC, 2026, 12, 14, 16, 30)
	if d := s.Day(monday, svc(30, 0, 0), late, nil); d.Status != StatusNoTimes {
		t.Errorf("late in the day: %s %v", d.Status, starts(d))
	}

	// Notice longer than a day pushes into the next day.
	s.Rules.MinNotice = 26 * time.Hour
	if d := s.Day(tuesday, svc(60, 0, 0), now, nil); starts(d)[0] != "12:30" {
		t.Errorf("26 h notice: %v", starts(d))
	}
}

func TestMaximumAdvanceWindowAndPastDates(t *testing.T) {
	s := officeHours(time.UTC)
	now := at(time.UTC, 2026, 12, 14, 8, 0)

	if d := s.Day(monday.AddDays(-7), svc(30, 0, 0), now, nil); d.Status != StatusPast {
		t.Errorf("last week: %s", d.Status)
	}
	last := s.LastBookableDate(now)
	if last != monday.AddDays(30) {
		t.Errorf("last bookable date = %s", last)
	}
	if d := s.Day(last, svc(30, 0, 0), now, nil); d.Status != StatusOpen { // a Wednesday
		t.Errorf("last day of window: %s", d.Status)
	}
	if d := s.Day(last.AddDays(1), svc(30, 0, 0), now, nil); d.Status != StatusTooFar || len(d.Slots) != 0 {
		t.Errorf("beyond window: %s", d.Status)
	}

	s.Rules.MaxAdvanceDays = 0
	if d := s.Day(monday, svc(30, 0, 0), now, nil); d.Status != StatusOpen {
		t.Errorf("same-day only, today: %s", d.Status)
	}
	if d := s.Day(tuesday, svc(30, 0, 0), now, nil); d.Status != StatusTooFar {
		t.Errorf("same-day only, tomorrow: %s", d.Status)
	}
}

func TestTimezoneBoundaries(t *testing.T) {
	auckland := mustLoad(t, "Pacific/Auckland") // UTC+13 in December
	s := officeHours(auckland)
	// 20:00 UTC on Sunday 13 December is 09:00 on Monday 14 December in
	// Auckland, so "today" for the business is already Monday.
	now := time.Date(2026, time.December, 13, 20, 0, 0, 0, time.UTC)
	if today := s.Today(now); today != monday {
		t.Fatalf("today = %s, want %s", today, monday)
	}
	if d := s.Day(models.NewDate(2026, 12, 13), svc(60, 0, 0), now, nil); d.Status != StatusPast {
		t.Errorf("Sunday 13th (still the UTC date): %s", d.Status)
	}

	// A booking stored in UTC blocks the right local hour.
	busy := []Interval{{time.Date(2026, 12, 13, 21, 0, 0, 0, time.UTC), time.Date(2026, 12, 13, 22, 0, 0, 0, time.UTC)}}
	d := s.Day(monday, svc(60, 0, 0), now, busy)
	got := starts(d)
	if got[0] != "09:00" || got[1] != "11:00" {
		t.Errorf("Auckland slots = %v", got)
	}
	if want := time.Date(2026, 12, 13, 20, 0, 0, 0, time.UTC); !d.Slots[0].Start.Equal(want) {
		t.Errorf("09:00 Auckland = %v, want %v", d.Slots[0].Start.UTC(), want)
	}
	if d.Slots[0].Start.Location() != auckland {
		t.Error("slots should be expressed in the business's time zone")
	}

	// West of UTC: 06:00 UTC on Tuesday is still Monday evening in Los
	// Angeles, so Monday is bookable there (if hours remained) and the
	// advance window is counted from Monday.
	la := mustLoad(t, "America/Los_Angeles")
	s = officeHours(la)
	now = time.Date(2026, time.December, 15, 6, 0, 0, 0, time.UTC)
	if today := s.Today(now); today != monday {
		t.Errorf("LA today = %s", today)
	}
	if s.LastBookableDate(now) != monday.AddDays(30) {
		t.Errorf("LA last date = %s", s.LastBookableDate(now))
	}
	if d := s.Day(monday, svc(30, 0, 0), now, nil); d.Status != StatusNoTimes {
		t.Errorf("LA Monday evening: %s", d.Status)
	}
	if d := s.Day(tuesday, svc(30, 0, 0), now, nil); d.Status != StatusOpen ||
		!d.Slots[0].Start.Equal(time.Date(2026, 12, 15, 17, 0, 0, 0, time.UTC)) {
		t.Errorf("LA Tuesday first slot = %v", d.Slots)
	}
}

func TestDaylightSavingSpringForward(t *testing.T) {
	ny := mustLoad(t, "America/New_York")
	dst := models.NewDate(2026, time.March, 8) // clocks go 02:00 → 03:00
	s := &Schedule{Location: ny, Rules: Rules{SlotInterval: time.Hour, MaxAdvanceDays: 30}}
	s.Weekly[time.Sunday] = []Range{{hm(0, 0), hm(6, 0)}}
	s.Weekly[time.Saturday] = []Range{{hm(9, 0), hm(17, 0)}}
	now := time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC)

	if b := s.DayBounds(dst); b.End.Sub(b.Start) != 23*time.Hour {
		t.Errorf("spring-forward day lasts %v", b.End.Sub(b.Start))
	}

	// 02:00 does not exist that night, so it is never offered, and the
	// window 00:00–06:00 is really only five hours long.
	d := s.Day(dst, svc(60, 0, 0), now, nil)
	expectStarts(t, d, "00:00", "01:00", "03:00", "04:00", "05:00")
	if got := d.Slots[1].End.In(ny).Format("15:04 MST"); got != "03:00 EDT" {
		t.Errorf("01:00 appointment ends at %s", got)
	}
	for _, slot := range d.Slots {
		if slot.End.Sub(slot.Start) != time.Hour {
			t.Errorf("slot %s lasts %v", slot.Start, slot.End.Sub(slot.Start))
		}
	}

	// A normal 09:00 opening shifts by one hour in UTC across the change.
	sat := s.Day(dst.AddDays(-1), svc(60, 0, 0), now, nil)
	if !sat.Slots[0].Start.Equal(time.Date(2026, 3, 7, 14, 0, 0, 0, time.UTC)) {
		t.Errorf("Saturday 09:00 EST = %v", sat.Slots[0].Start.UTC())
	}
	nextSat := s.Day(dst.AddDays(6), svc(60, 0, 0), now, nil)
	if !nextSat.Slots[0].Start.Equal(time.Date(2026, 3, 14, 13, 0, 0, 0, time.UTC)) {
		t.Errorf("Saturday 09:00 EDT = %v", nextSat.Slots[0].Start.UTC())
	}
}

func TestDaylightSavingFallBack(t *testing.T) {
	ny := mustLoad(t, "America/New_York")
	dst := models.NewDate(2026, time.November, 1) // clocks go 02:00 → 01:00
	s := &Schedule{Location: ny, Rules: Rules{SlotInterval: time.Hour, MaxAdvanceDays: 30}}
	s.Weekly[time.Sunday] = []Range{{hm(0, 0), hm(4, 0)}}
	now := time.Date(2026, time.October, 25, 0, 0, 0, 0, time.UTC)

	if b := s.DayBounds(dst); b.End.Sub(b.Start) != 25*time.Hour {
		t.Errorf("fall-back day lasts %v", b.End.Sub(b.Start))
	}
	d := s.Day(dst, svc(60, 0, 0), now, nil)
	// 01:00 occurs twice; it is offered once, at its first occurrence.
	expectStarts(t, d, "00:00", "01:00", "02:00", "03:00")
	want := []time.Time{
		time.Date(2026, 11, 1, 4, 0, 0, 0, time.UTC), // 00:00 EDT
		time.Date(2026, 11, 1, 5, 0, 0, 0, time.UTC), // 01:00 EDT
		time.Date(2026, 11, 1, 7, 0, 0, 0, time.UTC), // 02:00 EST
		time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC), // 03:00 EST
	}
	for i, w := range want {
		if !d.Slots[i].Start.Equal(w) {
			t.Errorf("slot %d = %v, want %v", i, d.Slots[i].Start.UTC(), w)
		}
	}
	// A booking during the repeated hour (01:00–02:00 EST) does not touch
	// the 01:00 EDT slot; one that starts during 01:00 EDT does.
	busy := []Interval{{time.Date(2026, 11, 1, 6, 0, 0, 0, time.UTC), time.Date(2026, 11, 1, 7, 0, 0, 0, time.UTC)}}
	expectStarts(t, s.Day(dst, svc(60, 0, 0), now, busy), "00:00", "01:00", "02:00", "03:00")
	busy[0].Start = time.Date(2026, 11, 1, 5, 30, 0, 0, time.UTC)
	expectStarts(t, s.Day(dst, svc(60, 0, 0), now, busy), "00:00", "02:00", "03:00")
}

func TestWindowEndingAtMidnight(t *testing.T) {
	s := &Schedule{Location: time.UTC, Rules: Rules{SlotInterval: time.Hour, MaxAdvanceDays: 30}}
	s.Weekly[time.Saturday] = []Range{{hm(20, 0), models.MinutesPerDay}}
	sat := monday.AddDays(5)
	d := s.Day(sat, svc(60, 0, 0), weekStart, nil)
	expectStarts(t, d, "20:00", "21:00", "22:00", "23:00")
	if last := d.Slots[3]; !last.End.Equal(time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("last slot ends %v", last.End)
	}
}

func TestSlotAt(t *testing.T) {
	ny := mustLoad(t, "America/New_York")
	s := officeHours(ny)
	service := svc(60, 0, 0)
	start := at(ny, 2026, 12, 14, 10, 0)

	if slot, ok := s.SlotAt(start, service, weekStart, nil); !ok || !slot.End.Equal(start.Add(time.Hour)) {
		t.Errorf("valid slot rejected: %v %v", slot, ok)
	}
	// The same instant expressed in UTC is the same slot.
	if _, ok := s.SlotAt(start.UTC(), service, weekStart, nil); !ok {
		t.Error("UTC representation rejected")
	}
	if _, ok := s.SlotAt(start.Add(10*time.Minute), service, weekStart, nil); ok {
		t.Error("off-grid start accepted")
	}
	if _, ok := s.SlotAt(at(ny, 2026, 12, 14, 16, 30), service, weekStart, nil); ok {
		t.Error("start running past closing accepted")
	}
	if _, ok := s.SlotAt(at(ny, 2026, 12, 13, 10, 0), service, weekStart, nil); ok {
		t.Error("closed day accepted")
	}
	busy := []Interval{{start.Add(30 * time.Minute), start.Add(90 * time.Minute)}}
	if _, ok := s.SlotAt(start, service, weekStart, busy); ok {
		t.Error("taken slot accepted")
	}
}

func TestNormalizeAndSubtract(t *testing.T) {
	got := normalize([]Range{{600, 700}, {-10, 30}, {650, 800}, {800, 900}, {1000, 2000}, {50, 50}})
	want := []Range{{0, 30}, {600, 900}, {1000, models.MinutesPerDay}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("normalize = %v", got)
	}
	got = subtract([]Range{{540, 1020}}, []Range{{480, 560}, {720, 780}, {1000, 1100}})
	want = []Range{{560, 720}, {780, 1000}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("subtract = %v", got)
	}
	if got := subtract([]Range{{540, 600}}, []Range{{500, 700}}); len(got) != 0 {
		t.Errorf("fully cut = %v", got)
	}
}

func TestWallTimeInDSTGap(t *testing.T) {
	ny := mustLoad(t, "America/New_York")
	got, exact := wallTime(models.NewDate(2026, time.March, 8), hm(2, 30), ny)
	if exact || !got.Equal(time.Date(2026, 3, 8, 7, 0, 0, 0, time.UTC)) {
		t.Errorf("02:30 in the gap = %v (exact %v), want the 03:00 EDT transition", got.UTC(), exact)
	}
	got, exact = wallTime(models.NewDate(2026, time.November, 1), hm(1, 30), ny)
	if !exact || !got.Equal(time.Date(2026, 11, 1, 5, 30, 0, 0, time.UTC)) {
		t.Errorf("repeated 01:30 = %v, want the first (EDT) occurrence", got.UTC())
	}
}

func TestRulesAndServiceConversion(t *testing.T) {
	r := RulesFrom(models.BookingRules{MinNoticeMinutes: 90, MaxAdvanceDays: 14, SlotIntervalMinutes: 20})
	if r.MinNotice != 90*time.Minute || r.MaxAdvanceDays != 14 || r.SlotInterval != 20*time.Minute {
		t.Errorf("RulesFrom = %+v", r)
	}
	sv := ServiceFrom(&models.Service{DurationMinutes: 45, BufferBeforeMinutes: 5, BufferAfterMinutes: 10})
	if sv != svc(45, 5, 10) {
		t.Errorf("ServiceFrom = %+v", sv)
	}
}
