package testutil

import (
	"context"
	"sort"
	"time"

	"github.com/nexusknox/bookly/internal/models"
)

// --- booking rules (continued from memcatalog.go) ---

func (b *MemoryBusinesses) SetBookingRules(_ context.Context, id, ownerID int64, rules models.BookingRules) error {
	b.m.mu.Lock()
	defer b.m.mu.Unlock()
	biz := b.owned(id, ownerID)
	if biz == nil {
		return models.ErrNotFound
	}
	biz.BookingRules = rules
	return nil
}

// --- schedules ---

// MemorySchedules implements the schedule store in memory.
type MemorySchedules struct{ m *MemoryStore }

func (m *MemoryStore) Schedules() *MemorySchedules { return &MemorySchedules{m: m} }

func (s *MemorySchedules) WeeklyHours(_ context.Context, businessID int64) ([]models.WorkingHours, error) {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	out := append([]models.WorkingHours(nil), s.m.hours[businessID]...)
	sort.Slice(out, func(i, j int) bool { return out[i].Weekday < out[j].Weekday })
	return out, nil
}

func (s *MemorySchedules) ReplaceWeeklyHours(_ context.Context, businessID int64, hours []models.WorkingHours) error {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	out := make([]models.WorkingHours, len(hours))
	for i, h := range hours {
		h.BusinessID = businessID
		out[i] = h
	}
	s.m.hours[businessID] = out
	return nil
}

func (s *MemorySchedules) Breaks(_ context.Context, businessID int64) ([]models.BreakPeriod, error) {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	var out []models.BreakPeriod
	for _, b := range s.m.breaks {
		if b.BusinessID == businessID {
			out = append(out, b)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Weekday != out[j].Weekday {
			return out[i].Weekday < out[j].Weekday
		}
		return out[i].StartMinute < out[j].StartMinute
	})
	return out, nil
}

func (s *MemorySchedules) CreateBreak(_ context.Context, b *models.BreakPeriod) error {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	b.ID, b.CreatedAt = s.m.id(), time.Now()
	s.m.breaks = append(s.m.breaks, *b)
	return nil
}

func (s *MemorySchedules) DeleteBreak(_ context.Context, businessID, id int64) error {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	for i, b := range s.m.breaks {
		if b.ID == id && b.BusinessID == businessID {
			s.m.breaks = append(s.m.breaks[:i], s.m.breaks[i+1:]...)
			return nil
		}
	}
	return models.ErrNotFound
}

func (s *MemorySchedules) Closures(_ context.Context, businessID int64, from, to models.Date) ([]models.Closure, error) {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	var out []models.Closure
	for _, c := range s.m.closures {
		if c.BusinessID == businessID && !c.EndDate.Before(from) && !c.StartDate.After(to) {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartDate.Before(out[j].StartDate) })
	return out, nil
}

func (s *MemorySchedules) CreateClosure(_ context.Context, c *models.Closure) error {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	c.ID, c.CreatedAt = s.m.id(), time.Now()
	s.m.closures = append(s.m.closures, *c)
	return nil
}

func (s *MemorySchedules) DeleteClosure(_ context.Context, businessID, id int64) error {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	for i, c := range s.m.closures {
		if c.ID == id && c.BusinessID == businessID {
			s.m.closures = append(s.m.closures[:i], s.m.closures[i+1:]...)
			return nil
		}
	}
	return models.ErrNotFound
}

func (s *MemorySchedules) SpecialHours(_ context.Context, businessID int64, from, to models.Date) ([]models.SpecialHours, error) {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	var out []models.SpecialHours
	for _, sh := range s.m.special {
		if sh.BusinessID == businessID && !sh.Date.Before(from) && !sh.Date.After(to) {
			out = append(out, sh)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Date != out[j].Date {
			return out[i].Date.Before(out[j].Date)
		}
		return out[i].StartMinute < out[j].StartMinute
	})
	return out, nil
}

func (s *MemorySchedules) CreateSpecialHours(_ context.Context, sh *models.SpecialHours) error {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	sh.ID, sh.CreatedAt = s.m.id(), time.Now()
	s.m.special = append(s.m.special, *sh)
	return nil
}

func (s *MemorySchedules) DeleteSpecialHours(_ context.Context, businessID, id int64) error {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	for i, sh := range s.m.special {
		if sh.ID == id && sh.BusinessID == businessID {
			s.m.special = append(s.m.special[:i], s.m.special[i+1:]...)
			return nil
		}
	}
	return models.ErrNotFound
}

// --- appointments ---

// MemoryAppointments implements the appointment store in memory. The
// store's mutex makes CreateIfFree's check-and-insert atomic, mirroring the
// row lock and exclusion constraint of the SQL repository.
type MemoryAppointments struct{ m *MemoryStore }

func (m *MemoryStore) Appointments() *MemoryAppointments { return &MemoryAppointments{m: m} }

func (s *MemoryAppointments) ListBlocking(_ context.Context, businessID int64, from, to time.Time) ([]models.Appointment, error) {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	var out []models.Appointment
	for _, a := range s.m.appointments {
		if a.BusinessID == businessID && a.Status.BlocksTime() && a.BlockedFrom.Before(to) && a.BlockedUntil.After(from) {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartsAt.Before(out[j].StartsAt) })
	return out, nil
}

func (s *MemoryAppointments) CreateIfFree(_ context.Context, a *models.Appointment) error {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	found := false
	for _, b := range s.m.businesses {
		found = found || b.ID == a.BusinessID
	}
	if !found {
		return models.ErrNotFound
	}
	for _, e := range s.m.appointments {
		if e.BusinessID == a.BusinessID && e.Status.BlocksTime() &&
			e.BlockedFrom.Before(a.BlockedUntil) && a.BlockedFrom.Before(e.BlockedUntil) {
			return models.ErrSlotUnavailable
		}
	}
	if a.Status == "" {
		a.Status = models.AppointmentPending
	}
	a.ID, a.CreatedAt = s.m.id(), time.Now()
	a.UpdatedAt = a.CreatedAt
	s.m.appointments = append(s.m.appointments, *a)
	return nil
}

// All returns every stored appointment (test helper).
func (s *MemoryAppointments) All() []models.Appointment {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	return append([]models.Appointment(nil), s.m.appointments...)
}
