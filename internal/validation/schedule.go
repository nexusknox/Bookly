package validation

import (
	"strconv"
	"strings"
)

// ParseClock parses a time of day such as "09:30" (as sent by an
// <input type="time">) into minutes after midnight, 0–1439. A trailing
// ":00" seconds part is accepted; other seconds are rejected because
// schedules have minute precision.
func ParseClock(s string) (int, bool) {
	s = strings.TrimSpace(s)
	parts := strings.Split(s, ":")
	if len(parts) == 3 {
		if parts[2] != "00" {
			return 0, false
		}
		parts = parts[:2]
	}
	if len(parts) != 2 || !twoDigits(parts[0]) || !twoDigits(parts[1]) {
		return 0, false
	}
	h, _ := strconv.Atoi(parts[0])
	m, _ := strconv.Atoi(parts[1])
	if h > 23 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

func twoDigits(s string) bool {
	return len(s) == 2 && s[0] >= '0' && s[0] <= '9' && s[1] >= '0' && s[1] <= '9'
}
