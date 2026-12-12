package validation

import "testing"

func TestParseClock(t *testing.T) {
	valid := map[string]int{"00:00": 0, "09:30": 570, " 17:05 ": 1025, "23:59": 1439, "08:15:00": 495}
	for s, want := range valid {
		if got, ok := ParseClock(s); !ok || got != want {
			t.Errorf("ParseClock(%q) = %d, %v; want %d", s, got, ok, want)
		}
	}
	for _, s := range []string{"", "9:30", "24:00", "12:60", "-1:00", "12:30:15", "noon", "12:3a", "+1:00"} {
		if _, ok := ParseClock(s); ok {
			t.Errorf("ParseClock(%q) accepted", s)
		}
	}
}
