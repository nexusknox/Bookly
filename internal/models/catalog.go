package models

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Category is a business category shown in the directory filter.
type Category struct {
	Slug  string
	Label string
}

// Categories is the fixed list of business categories, in display order.
var Categories = []Category{
	{"barbershop", "Barbershop"},
	{"hair_salon", "Hair salon"},
	{"beauty", "Beauty & nails"},
	{"spa", "Spa & massage"},
	{"dental", "Dental clinic"},
	{"medical", "Medical & health"},
	{"fitness", "Fitness & wellness"},
	{"tutoring", "Tutoring & lessons"},
	{"consulting", "Consulting"},
	{"other", "Other"},
}

// ValidCategory reports whether slug is a known category.
func ValidCategory(slug string) bool {
	for _, c := range Categories {
		if c.Slug == slug {
			return true
		}
	}
	return false
}

// CategoryLabel returns the label for slug, or slug itself when unknown.
func CategoryLabel(slug string) string {
	for _, c := range Categories {
		if c.Slug == slug {
			return c.Label
		}
	}
	return slug
}

// Currencies lists the ISO 4217 currencies a business may price in. All of
// them use two minor-unit digits, which is what Money formatting assumes.
var Currencies = []string{"USD", "EUR", "GBP", "CAD", "AUD", "NZD", "CHF", "KES", "NGN", "GHS", "ZAR", "INR", "AED"}

// ValidCurrency reports whether code is a supported currency.
func ValidCurrency(code string) bool {
	for _, c := range Currencies {
		if c == code {
			return true
		}
	}
	return false
}

var currencySymbols = map[string]string{"USD": "$", "EUR": "€", "GBP": "£"}

// FormatMoney renders an amount in minor units, e.g. 2550 USD → "$25.50"
// and 150000 KES → "KES 1,500.00".
func FormatMoney(cents int64, currency string) string {
	neg := cents < 0
	if neg {
		cents = -cents
	}
	whole := strconv.FormatInt(cents/100, 10)
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "," + whole[i:]
	}
	amount := fmt.Sprintf("%s.%02d", whole, cents%100)
	sign := ""
	if neg {
		sign = "-"
	}
	if sym, ok := currencySymbols[currency]; ok {
		return sign + sym + amount
	}
	return sign + strings.TrimSpace(currency+" "+amount)
}

// UploadURL returns the public URL of an uploaded file name, or "".
func UploadURL(filename string) string {
	if filename == "" {
		return ""
	}
	return "/uploads/" + filename
}

// Service is something a business offers, such as "Haircut".
type Service struct {
	ID                  int64
	BusinessID          int64
	Name                string
	Description         string
	PriceCents          int64
	DurationMinutes     int
	BufferBeforeMinutes int
	BufferAfterMinutes  int
	IsActive            bool
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

// Duration returns the appointment length.
func (s *Service) Duration() time.Duration {
	return time.Duration(s.DurationMinutes) * time.Minute
}

// DurationLabel renders the duration as e.g. "45 min" or "1 h 30 min".
func (s *Service) DurationLabel() string { return FormatMinutes(s.DurationMinutes) }

// FormatMinutes renders a number of minutes as e.g. "45 min" or "1 h 30 min".
func FormatMinutes(m int) string {
	h, rem := m/60, m%60
	switch {
	case h == 0:
		return fmt.Sprintf("%d min", rem)
	case rem == 0:
		return fmt.Sprintf("%d h", h)
	default:
		return fmt.Sprintf("%d h %d min", h, rem)
	}
}

// BusinessImage is a gallery picture belonging to a business.
type BusinessImage struct {
	ID          int64
	BusinessID  int64
	Filename    string
	ContentType string
	SizeBytes   int64
	Width       int
	Height      int
	Caption     string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// URL returns the public URL of the image.
func (i *BusinessImage) URL() string { return UploadURL(i.Filename) }

// BusinessFilter selects businesses for the public directory. Only active
// businesses are ever returned.
type BusinessFilter struct {
	// Query matches anywhere in the business name, case-insensitively.
	Query    string
	Category string
	Limit    int
	Offset   int
}
