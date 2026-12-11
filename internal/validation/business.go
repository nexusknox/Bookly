package validation

import (
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	// Embed the IANA time zone database so timezone validation behaves the
	// same on every host, including minimal containers and Windows.
	_ "time/tzdata"
)

// Slugify turns s into a URL-friendly slug made of lower-case ASCII letters,
// digits and single hyphens, at most maxLen bytes long. Accented Latin
// letters are not transliterated; they are treated as separators. The
// result may be empty.
func Slugify(s string, maxLen int) string {
	var b strings.Builder
	pendingHyphen := false
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			if pendingHyphen && b.Len() > 0 {
				b.WriteByte('-')
			}
			pendingHyphen = false
			b.WriteRune(r)
			continue
		}
		pendingHyphen = true
	}
	out := b.String()
	if len(out) > maxLen {
		out = strings.TrimRight(out[:maxLen], "-")
	}
	return out
}

// ErrInvalidMoney is returned by ParseMoney for malformed amounts.
var ErrInvalidMoney = errors.New("invalid amount")

var moneyRe = regexp.MustCompile(`^\d{1,9}(\.\d{1,2})?$`)

// ParseMoney parses a non-negative decimal amount such as "25", "25.5" or
// "1,250.00" into minor units (cents).
func ParseMoney(s string) (int64, error) {
	s = strings.ReplaceAll(strings.TrimSpace(s), ",", "")
	if !moneyRe.MatchString(s) {
		return 0, ErrInvalidMoney
	}
	whole, frac, _ := strings.Cut(s, ".")
	w, err := strconv.ParseInt(whole, 10, 64)
	if err != nil {
		return 0, ErrInvalidMoney
	}
	for len(frac) < 2 {
		frac += "0"
	}
	f, err := strconv.ParseInt(frac, 10, 64)
	if err != nil {
		return 0, ErrInvalidMoney
	}
	return w*100 + f, nil
}

// FormatMoneyInput renders cents as a plain decimal for form inputs, e.g. "25.50".
func FormatMoneyInput(cents int64) string {
	return strconv.FormatInt(cents/100, 10) + "." + leftPad(strconv.FormatInt(cents%100, 10), 2)
}

func leftPad(s string, n int) string {
	for len(s) < n {
		s = "0" + s
	}
	return s
}

// IsHTTPURL reports whether s is an absolute http or https URL with a host.
func IsHTTPURL(s string) bool {
	if len(s) > 200 || strings.ContainsAny(s, " \t\r\n") {
		return false
	}
	u, err := url.Parse(s)
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil
}

var phoneRe = regexp.MustCompile(`^\+?[0-9 ()./-]{5,30}$`)

// IsPhone reports whether s looks like a phone number: digits with optional
// leading +, spaces, dots, dashes and parentheses, containing 5–15 digits.
func IsPhone(s string) bool {
	if !phoneRe.MatchString(s) {
		return false
	}
	digits := 0
	for _, r := range s {
		if unicode.IsDigit(r) {
			digits++
		}
	}
	return digits >= 5 && digits <= 15
}

// IsTimezone reports whether s is a named IANA time zone such as
// "Africa/Nairobi" or "UTC". "Local" and the empty string are rejected.
func IsTimezone(s string) bool {
	if s == "" || s == "Local" || len(s) > 64 {
		return false
	}
	_, err := time.LoadLocation(s)
	return err == nil
}

// ParseInt parses a base-10 integer, ignoring surrounding whitespace.
func ParseInt(s string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	return n, err == nil
}
