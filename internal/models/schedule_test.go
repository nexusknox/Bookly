package models

import (
	"testing"
	"time"
)

func TestDateArithmeticAndParsing(t *testing.T) {
	d, err := ParseDate("2026-12-31")
	if err != nil {
		t.Fatal(err)
	}
	if d.String() != "2026-12-31" || d.Weekday() != time.Thursday {
		t.Errorf("parsed %v (%v)", d, d.Weekday())
	}
	if next := d.AddDays(1); next != (Date{2027, time.January, 1}) {
		t.Errorf("AddDays(1) = %v", next)
	}
	if d.DaysUntil(d.AddDays(-40)) != -40 || !d.After(d.AddDays(-1)) || !d.Before(d.AddDays(1)) {
		t.Error("comparisons broken")
	}
	// Leap day and month overflow normalise like time.Date.
	if NewDate(2028, time.February, 30) != (Date{2028, time.March, 1}) {
		t.Error("NewDate did not normalise")
	}
	for _, bad := range []string{"", "2026-13-01", "2026-02-30", "14/12/2026", "2026-1-1"} {
		if _, err := ParseDate(bad); err == nil {
			t.Errorf("ParseDate(%q) accepted", bad)
		}
	}
	if d.Label() != "Thu 31 Dec 2026" || d.LongLabel() != "Thursday 31 December 2026" {
		t.Errorf("labels %q %q", d.Label(), d.LongLabel())
	}
}

func TestDateDaysUntilAcrossDST(t *testing.T) {
	// Date arithmetic is done in UTC, so DST changes never produce 23- or
	// 25-hour "days".
	if got := NewDate(2026, time.March, 1).DaysUntil(NewDate(2026, time.April, 1)); got != 31 {
		t.Errorf("DaysUntil = %d, want 31", got)
	}
}

func TestDateScanAndValue(t *testing.T) {
	var d Date
	loc := time.FixedZone("UTC+13", 13*3600)
	if err := d.Scan(time.Date(2026, 12, 14, 0, 0, 0, 0, loc)); err != nil || d != (Date{2026, time.December, 14}) {
		t.Errorf("scan time = %v, %v", d, err)
	}
	if err := d.Scan("2027-01-02"); err != nil || d.String() != "2027-01-02" {
		t.Errorf("scan string = %v, %v", d, err)
	}
	if err := d.Scan(42); err == nil {
		t.Error("scanning an int should fail")
	}
	if v, _ := d.Value(); v != "2027-01-02" {
		t.Errorf("Value = %v", v)
	}
}

func TestClockFormatting(t *testing.T) {
	cases := map[int][2]string{0: {"00:00", "00:00"}, 545: {"09:05", "09:05"}, 1440: {"24:00", "00:00"}}
	for m, want := range cases {
		if FormatClock(m) != want[0] || ClockInput(m) != want[1] {
			t.Errorf("%d: %q %q", m, FormatClock(m), ClockInput(m))
		}
	}
}

func TestClosureCovers(t *testing.T) {
	c := Closure{StartDate: NewDate(2026, 12, 24), EndDate: NewDate(2026, 12, 26)}
	if !c.Covers(NewDate(2026, 12, 24)) || !c.Covers(NewDate(2026, 12, 26)) || c.Covers(NewDate(2026, 12, 27)) {
		t.Error("Covers boundaries wrong")
	}
	if c.Days() != 3 {
		t.Errorf("Days = %d", c.Days())
	}
}

func TestAppointmentStatusBlocksTime(t *testing.T) {
	for s, want := range map[AppointmentStatus]bool{
		AppointmentPending: true, AppointmentConfirmed: true, AppointmentRejected: false,
		AppointmentCancelled: false, AppointmentCompleted: false, AppointmentNoShow: false,
	} {
		if s.BlocksTime() != want {
			t.Errorf("%s.BlocksTime() = %v", s, !want)
		}
	}
}

func TestBusinessTimeLocation(t *testing.T) {
	b := Business{Timezone: "Africa/Nairobi"}
	if b.TimeLocation().String() != "Africa/Nairobi" {
		t.Error("valid zone not loaded")
	}
	b.Timezone = "Not/AZone"
	if b.TimeLocation() != time.UTC {
		t.Error("invalid zone should fall back to UTC")
	}
}
