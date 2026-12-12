package service

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/nexusknox/bookly/internal/availability"
	"github.com/nexusknox/bookly/internal/models"
	"github.com/nexusknox/bookly/internal/validation"
)

// ErrNotCustomer is returned when someone other than an active customer
// tries to book.
var ErrNotCustomer = errors.New("only customers can book appointments")

// nextOpenSearchDays bounds the search for the next date with free slots.
const nextOpenSearchDays = 14

// maxNotesLen limits customer notes on an appointment.
const maxNotesLen = 1000

// AvailabilityBusinessStore loads businesses by ID or slug.
type AvailabilityBusinessStore interface {
	BusinessGetter
	GetBySlug(ctx context.Context, slug string) (*models.Business, error)
}

// AvailabilityServiceStore loads the services of a business.
type AvailabilityServiceStore interface {
	ServiceLister
	Get(ctx context.Context, businessID, id int64) (*models.Service, error)
}

// AppointmentStore reads appointments that occupy time and creates new
// ones safely.
type AppointmentStore interface {
	// ListBlocking returns the pending and confirmed appointments of a
	// business whose blocked time overlaps [from, to).
	ListBlocking(ctx context.Context, businessID int64, from, to time.Time) ([]models.Appointment, error)
	// CreateIfFree atomically checks that the appointment's blocked time
	// is free and inserts it, or returns models.ErrSlotUnavailable.
	CreateIfFree(ctx context.Context, a *models.Appointment) error
}

// AvailabilityService connects the availability engine to stored data. It
// computes the slots customers can book and reserves them without double
// booking. It holds no HTTP concerns, so the booking flow can reuse it.
type AvailabilityService struct {
	businesses   AvailabilityBusinessStore
	services     AvailabilityServiceStore
	schedules    ScheduleReader
	appointments AppointmentStore
	logger       *slog.Logger
	now          func() time.Time
}

// NewAvailabilityService builds an AvailabilityService. now may be nil (time.Now).
func NewAvailabilityService(businesses AvailabilityBusinessStore, services AvailabilityServiceStore,
	schedules ScheduleReader, appointments AppointmentStore, logger *slog.Logger, now func() time.Time) *AvailabilityService {
	if now == nil {
		now = time.Now
	}
	return &AvailabilityService{businesses: businesses, services: services, schedules: schedules,
		appointments: appointments, logger: logger, now: now}
}

// schedule builds the engine schedule of b with the closures and special
// hours that affect dates from..to.
func (s *AvailabilityService) schedule(ctx context.Context, b *models.Business, from, to models.Date) (*availability.Schedule, error) {
	hours, err := s.schedules.WeeklyHours(ctx, b.ID)
	if err != nil {
		return nil, err
	}
	breaks, err := s.schedules.Breaks(ctx, b.ID)
	if err != nil {
		return nil, err
	}
	closures, err := s.schedules.Closures(ctx, b.ID, from, to)
	if err != nil {
		return nil, err
	}
	special, err := s.schedules.SpecialHours(ctx, b.ID, from, to)
	if err != nil {
		return nil, err
	}

	sched := &availability.Schedule{
		Location: b.TimeLocation(),
		Closures: closures,
		Special:  map[models.Date][]availability.Range{},
		Rules:    availability.RulesFrom(b.BookingRules),
	}
	for _, h := range hours {
		sched.Weekly[h.Weekday] = append(sched.Weekly[h.Weekday], availability.Range{Start: h.StartMinute, End: h.EndMinute})
	}
	for _, br := range breaks {
		sched.Breaks[br.Weekday] = append(sched.Breaks[br.Weekday], availability.Range{Start: br.StartMinute, End: br.EndMinute})
	}
	for _, sh := range special {
		sched.Special[sh.Date] = append(sched.Special[sh.Date], availability.Range{Start: sh.StartMinute, End: sh.EndMinute})
	}
	return sched, nil
}

// busy returns the time occupied by bookings of b between from and to.
func (s *AvailabilityService) busy(ctx context.Context, businessID int64, from, to time.Time) ([]availability.Interval, error) {
	appts, err := s.appointments.ListBlocking(ctx, businessID, from, to)
	if err != nil {
		return nil, err
	}
	out := make([]availability.Interval, len(appts))
	for i, a := range appts {
		out[i] = availability.Interval{Start: a.BlockedFrom, End: a.BlockedUntil}
	}
	return out, nil
}

// PublicAvailability is the data of the public availability page.
type PublicAvailability struct {
	Business *models.Business
	// Services are the active services; Service is the selected one (nil
	// when the business has none).
	Services []models.Service
	Service  *models.Service
	Date     models.Date
	Today    models.Date
	LastDate models.Date
	Day      availability.Day
	// PrevDate and NextDate link to neighbouring bookable dates (nil at
	// the edges of the booking window).
	PrevDate *models.Date
	NextDate *models.Date
	// NextOpen is the next date with free slots when Date has none, if one
	// exists within two weeks.
	NextOpen *models.Date
}

// ForCustomers returns the free slots of one service of an active business
// on a date. serviceID 0 selects the first service. dateParam is
// YYYY-MM-DD; empty, invalid or past dates show today. Inactive businesses
// and unknown or inactive services are reported as models.ErrNotFound.
func (s *AvailabilityService) ForCustomers(ctx context.Context, slug string, serviceID int64, dateParam string) (*PublicAvailability, error) {
	if slug == "" || len(slug) > maxSlugLen || validation.Slugify(slug, maxSlugLen) != slug {
		return nil, models.ErrNotFound
	}
	b, err := s.businesses.GetBySlug(ctx, slug)
	if err != nil {
		return nil, err
	}
	if !b.IsActive() {
		return nil, models.ErrNotFound
	}
	services, err := s.services.ListByBusiness(ctx, b.ID, true)
	if err != nil {
		return nil, err
	}

	now := s.now()
	loc := b.TimeLocation()
	today := models.DateOf(now.In(loc))
	page := &PublicAvailability{Business: b, Services: services, Today: today}
	page.LastDate = today.AddDays(max(b.MaxAdvanceDays, 0))

	page.Date = today
	if d, err := models.ParseDate(dateParam); err == nil && !d.Before(today) {
		page.Date = d
	}
	for i := range services {
		if services[i].ID == serviceID || (serviceID == 0 && i == 0) {
			page.Service = &services[i]
		}
	}
	if page.Service == nil {
		if serviceID != 0 {
			return nil, models.ErrNotFound
		}
		return page, nil // no services to show
	}
	if prev := page.Date.AddDays(-1); !prev.Before(today) {
		page.PrevDate = &prev
	}
	if next := page.Date.AddDays(1); !next.After(page.LastDate) {
		page.NextDate = &next
	}

	// Load everything for the date and the following two weeks at once, so
	// the next open date can be found without further queries.
	searchTo := page.Date.AddDays(nextOpenSearchDays)
	if searchTo.After(page.LastDate) {
		searchTo = page.LastDate
	}
	if searchTo.Before(page.Date) {
		searchTo = page.Date
	}
	sched, err := s.schedule(ctx, b, page.Date, searchTo)
	if err != nil {
		return nil, err
	}
	busy, err := s.busy(ctx, b.ID, sched.DayBounds(page.Date).Start, sched.DayBounds(searchTo).End)
	if err != nil {
		return nil, err
	}
	svc := availability.ServiceFrom(page.Service)
	page.Day = sched.Day(page.Date, svc, now, busy)
	if page.Day.Status != availability.StatusOpen {
		for d := page.Date.AddDays(1); !d.After(searchTo); d = d.AddDays(1) {
			if sched.Day(d, svc, now, busy).Status == availability.StatusOpen {
				page.NextOpen = &d
				break
			}
		}
	}
	return page, nil
}

// ReserveInput requests an appointment.
type ReserveInput struct {
	BusinessID int64
	ServiceID  int64
	Start      time.Time
	Notes      string
}

// Reserve books an appointment for customer, as a pending request. The
// start must be one of the slots the availability engine offers for the
// service (ignoring other bookings); the store then checks for conflicting
// bookings and inserts the appointment atomically, so two customers racing
// for the same time cannot both succeed. It returns
// models.ErrSlotUnavailable when the time is outside availability or taken.
func (s *AvailabilityService) Reserve(ctx context.Context, customer *models.User, in ReserveInput) (*models.Appointment, error) {
	if customer == nil || customer.Role != models.RoleCustomer || !customer.IsActive() {
		return nil, ErrNotCustomer
	}
	in.Notes = strings.ReplaceAll(strings.TrimSpace(in.Notes), "\r\n", "\n")
	if !validation.LengthBetween(in.Notes, 0, maxNotesLen) {
		return nil, &ValidationError{Fields: validation.Errors{"notes": "Keep your notes under 1000 characters."}}
	}
	b, err := s.businesses.GetByID(ctx, in.BusinessID)
	if err != nil {
		return nil, err
	}
	if !b.IsActive() {
		return nil, models.ErrNotFound
	}
	svc, err := s.services.Get(ctx, b.ID, in.ServiceID)
	if err != nil {
		return nil, err
	}
	if !svc.IsActive {
		return nil, models.ErrNotFound
	}

	date := models.DateOf(in.Start.In(b.TimeLocation()))
	sched, err := s.schedule(ctx, b, date, date)
	if err != nil {
		return nil, err
	}
	slot, ok := sched.SlotAt(in.Start, availability.ServiceFrom(svc), s.now(), nil)
	if !ok {
		return nil, models.ErrSlotUnavailable
	}

	appt := &models.Appointment{
		BusinessID: b.ID, ServiceID: svc.ID, CustomerID: customer.ID,
		ServiceName: svc.Name, PriceCents: svc.PriceCents, Currency: b.Currency,
		DurationMinutes: svc.DurationMinutes, BufferBeforeMinutes: svc.BufferBeforeMinutes,
		BufferAfterMinutes: svc.BufferAfterMinutes,
		StartsAt:           slot.Start, EndsAt: slot.End,
		BlockedFrom: slot.Blocked.Start, BlockedUntil: slot.Blocked.End,
		Status: models.AppointmentPending, CustomerNotes: in.Notes,
	}
	if err := s.appointments.CreateIfFree(ctx, appt); err != nil {
		return nil, err
	}
	s.logger.InfoContext(ctx, "appointment requested", "appointment_id", appt.ID, "business_id", b.ID,
		"service_id", svc.ID, "customer_id", customer.ID, "starts_at", appt.StartsAt.UTC())
	return appt, nil
}
