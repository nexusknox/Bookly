package validation

import "testing"

func TestSlugify(t *testing.T) {
	cases := map[string]string{
		"Fresh Cuts Barbershop":     "fresh-cuts-barbershop",
		"  Dr. Smith & Sons, LLC ":  "dr-smith-sons-llc",
		"Café Zürich":               "caf-z-rich",
		"---":                       "",
		"A1 -- B2":                  "a1-b2",
		"abcdefghij abcdefghij xyz": "abcdefghij-abcdefghij",
	}
	for in, want := range cases {
		if got := Slugify(in, 21); got != want {
			t.Errorf("Slugify(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseMoney(t *testing.T) {
	ok := map[string]int64{"0": 0, "25": 2500, "25.5": 2550, "25.05": 2505, " 1,250.00 ": 125000, "999999999.99": 99999999999}
	for in, want := range ok {
		got, err := ParseMoney(in)
		if err != nil || got != want {
			t.Errorf("ParseMoney(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", "-5", "1.234", "abc", "1e3", ".5", "1.", "1234567890"} {
		if _, err := ParseMoney(in); err == nil {
			t.Errorf("ParseMoney(%q) should fail", in)
		}
	}
	if FormatMoneyInput(2505) != "25.05" || FormatMoneyInput(0) != "0.00" {
		t.Error("FormatMoneyInput")
	}
}

func TestIsHTTPURL(t *testing.T) {
	for _, s := range []string{"https://example.com", "http://example.com/path?q=1"} {
		if !IsHTTPURL(s) {
			t.Errorf("%q should be valid", s)
		}
	}
	for _, s := range []string{"javascript:alert(1)", "example.com", "ftp://example.com", "https://", "https://user:pw@example.com", "https://exa mple.com"} {
		if IsHTTPURL(s) {
			t.Errorf("%q should be invalid", s)
		}
	}
}

func TestIsPhone(t *testing.T) {
	for _, s := range []string{"+254 712 345 678", "(555) 123-4567", "020.123.4567"} {
		if !IsPhone(s) {
			t.Errorf("%q should be valid", s)
		}
	}
	for _, s := range []string{"1234", "call me", "+1 (555) <script>", "1234567890123456"} {
		if IsPhone(s) {
			t.Errorf("%q should be invalid", s)
		}
	}
}

func TestIsTimezone(t *testing.T) {
	for _, s := range []string{"UTC", "Africa/Nairobi", "America/New_York", "Europe/London"} {
		if !IsTimezone(s) {
			t.Errorf("%q should be valid", s)
		}
	}
	for _, s := range []string{"", "Local", "Mars/Olympus", "../../etc/passwd"} {
		if IsTimezone(s) {
			t.Errorf("%q should be invalid", s)
		}
	}
}
