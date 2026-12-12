// Package render parses and executes html/template pages.
package render

import (
	"bytes"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/nexusknox/bookly/internal/models"
	"github.com/nexusknox/bookly/internal/validation"
)

// PageData is the value passed to every template.
type PageData struct {
	Title       string
	CurrentUser *models.User
	// Form holds submitted values to re-populate forms after errors.
	Form map[string]string
	// Errors holds per-field validation messages.
	Errors validation.Errors
	// Alert is a general message shown above the page content.
	Alert     string
	AlertKind string // success | danger | info | warning
	// Data is page-specific content.
	Data any
	Year int
}

// Renderer holds one parsed template set per page. Each set contains the
// base layout, all partials and the page itself, so page blocks never collide.
type Renderer struct {
	pages  map[string]*template.Template
	logger *slog.Logger
}

// New parses templates from fsys. Layouts live in layouts/, partials in
// partials/ and pages in pages/. Pages are addressed by file name without
// extension, e.g. "login".
func New(fsys fs.FS, logger *slog.Logger) (*Renderer, error) {
	shared, err := globAll(fsys, "layouts/*.html", "partials/*.html")
	if err != nil {
		return nil, err
	}
	pageFiles, err := fs.Glob(fsys, "pages/*.html")
	if err != nil {
		return nil, err
	}
	if len(pageFiles) == 0 {
		return nil, fmt.Errorf("no page templates found")
	}

	r := &Renderer{pages: map[string]*template.Template{}, logger: logger}
	for _, pf := range pageFiles {
		name := strings.TrimSuffix(path.Base(pf), ".html")
		files := append(append([]string{}, shared...), pf)
		t, err := template.New(name).Funcs(funcs).ParseFS(fsys, files...)
		if err != nil {
			return nil, fmt.Errorf("parse page %s: %w", name, err)
		}
		r.pages[name] = t
	}
	return r, nil
}

func globAll(fsys fs.FS, patterns ...string) ([]string, error) {
	var out []string
	for _, p := range patterns {
		m, err := fs.Glob(fsys, p)
		if err != nil {
			return nil, err
		}
		out = append(out, m...)
	}
	return out, nil
}

// Render executes the named page with the "base" layout. Output is buffered
// so a template error yields a clean 500 instead of a half-written page.
func (r *Renderer) Render(w http.ResponseWriter, status int, page string, data *PageData) {
	t, ok := r.pages[page]
	if !ok {
		r.logger.Error("unknown template", "page", page)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	if data == nil {
		data = &PageData{}
	}
	if data.Year == 0 {
		data.Year = time.Now().Year()
	}

	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "base", data); err != nil {
		r.logger.Error("render template", "page", page, "err", err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}

// Has reports whether a page template exists.
func (r *Renderer) Has(page string) bool {
	_, ok := r.pages[page]
	return ok
}

var funcs = template.FuncMap{
	"date": func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.Format("2 Jan 2006")
	},
	"datetime": func(t *time.Time) string {
		if t == nil || t.IsZero() {
			return "—"
		}
		return t.Format("2 Jan 2006 15:04")
	},
	"isRole": func(u *models.User, role string) bool {
		return u != nil && string(u.Role) == role
	},
	"clock":         models.FormatClock,
	"clockInput":    models.ClockInput,
	"slotTime":      func(t time.Time) string { return t.Format("15:04") },
	"weekdays":      func() []time.Weekday { return models.WeekdayOrder },
	"money":         models.FormatMoney,
	"minutes":       models.FormatMinutes,
	"categoryLabel": models.CategoryLabel,
	"categories":    func() []models.Category { return models.Categories },
	"currencies":    func() []string { return models.Currencies },
	"timezones":     func() []string { return commonTimezones },
	"field":         newField,
	"initial": func(s string) string {
		for _, r := range s {
			return strings.ToUpper(string(r))
		}
		return ""
	},
}

// Field describes one form input for the "textInput" partial.
type Field struct {
	Name      string
	Label     string
	Type      string
	Value     string
	Error     string
	MaxLength int
	Required  bool
	Help      string
}

// newField builds a Field whose value and error come from the page's
// submitted form and validation errors.
func newField(p *PageData, name, label, typ string, maxLength int, required bool, help string) Field {
	return Field{
		Name: name, Label: label, Type: typ, Value: p.Form[name], Error: p.Errors[name],
		MaxLength: maxLength, Required: required, Help: help,
	}
}

// commonTimezones are suggested in the business form. Any IANA zone is
// accepted; this list only feeds the input's autocomplete.
var commonTimezones = []string{
	"UTC",
	"Africa/Accra", "Africa/Cairo", "Africa/Johannesburg", "Africa/Lagos", "Africa/Nairobi",
	"America/Chicago", "America/Denver", "America/Los_Angeles", "America/Mexico_City",
	"America/New_York", "America/Sao_Paulo", "America/Toronto",
	"Asia/Dubai", "Asia/Kolkata", "Asia/Singapore", "Asia/Tokyo",
	"Australia/Melbourne", "Australia/Sydney",
	"Europe/Berlin", "Europe/London", "Europe/Madrid", "Europe/Paris", "Europe/Zurich",
	"Pacific/Auckland",
}
