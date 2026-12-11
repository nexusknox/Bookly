package models

import "testing"

func TestFormatMoney(t *testing.T) {
	cases := []struct {
		cents    int64
		currency string
		want     string
	}{
		{0, "USD", "$0.00"},
		{2550, "USD", "$25.50"},
		{5, "EUR", "€0.05"},
		{150000, "KES", "KES 1,500.00"},
		{123456789, "GBP", "£1,234,567.89"},
		{-1999, "USD", "-$19.99"},
	}
	for _, c := range cases {
		if got := FormatMoney(c.cents, c.currency); got != c.want {
			t.Errorf("FormatMoney(%d, %s) = %q, want %q", c.cents, c.currency, got, c.want)
		}
	}
}

func TestFormatMinutes(t *testing.T) {
	for m, want := range map[int]string{5: "5 min", 60: "1 h", 90: "1 h 30 min", 125: "2 h 5 min"} {
		if got := FormatMinutes(m); got != want {
			t.Errorf("FormatMinutes(%d) = %q, want %q", m, got, want)
		}
	}
}

func TestCategoriesAndCurrencies(t *testing.T) {
	if !ValidCategory("barbershop") || ValidCategory("casino") {
		t.Error("ValidCategory")
	}
	if CategoryLabel("dental") != "Dental clinic" || CategoryLabel("legacy") != "legacy" {
		t.Error("CategoryLabel")
	}
	if !ValidCurrency("KES") || ValidCurrency("usd") || ValidCurrency("XYZ") {
		t.Error("ValidCurrency")
	}
}

func TestBusinessHelpers(t *testing.T) {
	b := Business{City: "Nairobi", Country: "Kenya", Status: BusinessActive, LogoFilename: "abc.png"}
	if b.Location() != "Nairobi, Kenya" {
		t.Errorf("Location = %q", b.Location())
	}
	if !b.IsActive() || b.IsSuspended() || b.LogoURL() != "/uploads/abc.png" {
		t.Error("status/logo helpers")
	}
	if (&Business{}).LogoURL() != "" {
		t.Error("empty logo should have no URL")
	}
}
