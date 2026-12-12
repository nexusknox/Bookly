package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/nexusknox/bookly/internal/models"
)

// ScheduleRepository persists a business's working hours, breaks, closures
// and special hours. Every query is scoped by business ID.
type ScheduleRepository struct {
	db DBTX
}

func NewScheduleRepository(db DBTX) *ScheduleRepository {
	return &ScheduleRepository{db: db}
}

// WeeklyHours returns the regular opening windows of a business, ordered
// by weekday. Weekdays without a window are closed.
func (r *ScheduleRepository) WeeklyHours(ctx context.Context, businessID int64) ([]models.WorkingHours, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT business_id, weekday, start_minute, end_minute
		FROM business_hours WHERE business_id = $1 ORDER BY weekday`, businessID)
	if err != nil {
		return nil, fmt.Errorf("list working hours: %w", err)
	}
	defer rows.Close()

	var out []models.WorkingHours
	for rows.Next() {
		var h models.WorkingHours
		var wd int
		if err := rows.Scan(&h.BusinessID, &wd, &h.StartMinute, &h.EndMinute); err != nil {
			return nil, fmt.Errorf("scan working hours: %w", err)
		}
		h.Weekday = time.Weekday(wd)
		out = append(out, h)
	}
	return out, rows.Err()
}

// ReplaceWeeklyHours atomically replaces all regular opening windows of a
// business with hours.
func (r *ScheduleRepository) ReplaceWeeklyHours(ctx context.Context, businessID int64, hours []models.WorkingHours) error {
	return inTx(ctx, r.db, func(tx DBTX) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM business_hours WHERE business_id = $1`, businessID); err != nil {
			return fmt.Errorf("clear working hours: %w", err)
		}
		for _, h := range hours {
			if _, err := tx.ExecContext(ctx, `INSERT INTO business_hours (business_id, weekday, start_minute, end_minute)
				VALUES ($1, $2, $3, $4)`, businessID, int(h.Weekday), h.StartMinute, h.EndMinute); err != nil {
				return fmt.Errorf("insert working hours: %w", err)
			}
		}
		return nil
	})
}

// Breaks returns the recurring breaks of a business ordered by weekday and time.
func (r *ScheduleRepository) Breaks(ctx context.Context, businessID int64) ([]models.BreakPeriod, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id, business_id, weekday, start_minute, end_minute, label, created_at
		FROM business_breaks WHERE business_id = $1 ORDER BY weekday, start_minute, id`, businessID)
	if err != nil {
		return nil, fmt.Errorf("list breaks: %w", err)
	}
	defer rows.Close()

	var out []models.BreakPeriod
	for rows.Next() {
		var b models.BreakPeriod
		var wd int
		if err := rows.Scan(&b.ID, &b.BusinessID, &wd, &b.StartMinute, &b.EndMinute, &b.Label, &b.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan break: %w", err)
		}
		b.Weekday = time.Weekday(wd)
		out = append(out, b)
	}
	return out, rows.Err()
}

// CreateBreak inserts b and fills in its ID and creation time.
func (r *ScheduleRepository) CreateBreak(ctx context.Context, b *models.BreakPeriod) error {
	err := r.db.QueryRowContext(ctx, `INSERT INTO business_breaks (business_id, weekday, start_minute, end_minute, label)
		VALUES ($1, $2, $3, $4, $5) RETURNING id, created_at`,
		b.BusinessID, int(b.Weekday), b.StartMinute, b.EndMinute, b.Label).Scan(&b.ID, &b.CreatedAt)
	if err != nil {
		return fmt.Errorf("insert break: %w", err)
	}
	return nil
}

// DeleteBreak removes a break of businessID.
func (r *ScheduleRepository) DeleteBreak(ctx context.Context, businessID, id int64) error {
	return r.deleteScoped(ctx, "delete break", `DELETE FROM business_breaks WHERE id = $1 AND business_id = $2`, id, businessID)
}

// Closures returns the closures of a business that overlap the inclusive
// date range [from, to], ordered by start date.
func (r *ScheduleRepository) Closures(ctx context.Context, businessID int64, from, to models.Date) ([]models.Closure, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id, business_id, start_date, end_date, reason, created_at
		FROM business_closures
		WHERE business_id = $1 AND end_date >= $2::date AND start_date <= $3::date
		ORDER BY start_date, end_date, id`, businessID, from, to)
	if err != nil {
		return nil, fmt.Errorf("list closures: %w", err)
	}
	defer rows.Close()

	var out []models.Closure
	for rows.Next() {
		var c models.Closure
		if err := rows.Scan(&c.ID, &c.BusinessID, &c.StartDate, &c.EndDate, &c.Reason, &c.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan closure: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// CreateClosure inserts c and fills in its ID and creation time.
func (r *ScheduleRepository) CreateClosure(ctx context.Context, c *models.Closure) error {
	err := r.db.QueryRowContext(ctx, `INSERT INTO business_closures (business_id, start_date, end_date, reason)
		VALUES ($1, $2::date, $3::date, $4) RETURNING id, created_at`,
		c.BusinessID, c.StartDate, c.EndDate, c.Reason).Scan(&c.ID, &c.CreatedAt)
	if err != nil {
		return fmt.Errorf("insert closure: %w", err)
	}
	return nil
}

// DeleteClosure removes a closure of businessID.
func (r *ScheduleRepository) DeleteClosure(ctx context.Context, businessID, id int64) error {
	return r.deleteScoped(ctx, "delete closure", `DELETE FROM business_closures WHERE id = $1 AND business_id = $2`, id, businessID)
}

// SpecialHours returns the special opening windows of a business on dates
// in the inclusive range [from, to], ordered by date and time.
func (r *ScheduleRepository) SpecialHours(ctx context.Context, businessID int64, from, to models.Date) ([]models.SpecialHours, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id, business_id, on_date, start_minute, end_minute, note, created_at
		FROM business_special_hours
		WHERE business_id = $1 AND on_date BETWEEN $2::date AND $3::date
		ORDER BY on_date, start_minute, id`, businessID, from, to)
	if err != nil {
		return nil, fmt.Errorf("list special hours: %w", err)
	}
	defer rows.Close()

	var out []models.SpecialHours
	for rows.Next() {
		var s models.SpecialHours
		if err := rows.Scan(&s.ID, &s.BusinessID, &s.Date, &s.StartMinute, &s.EndMinute, &s.Note, &s.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan special hours: %w", err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// CreateSpecialHours inserts s and fills in its ID and creation time.
func (r *ScheduleRepository) CreateSpecialHours(ctx context.Context, s *models.SpecialHours) error {
	err := r.db.QueryRowContext(ctx, `INSERT INTO business_special_hours (business_id, on_date, start_minute, end_minute, note)
		VALUES ($1, $2::date, $3, $4, $5) RETURNING id, created_at`,
		s.BusinessID, s.Date, s.StartMinute, s.EndMinute, s.Note).Scan(&s.ID, &s.CreatedAt)
	if err != nil {
		return fmt.Errorf("insert special hours: %w", err)
	}
	return nil
}

// DeleteSpecialHours removes a special opening window of businessID.
func (r *ScheduleRepository) DeleteSpecialHours(ctx context.Context, businessID, id int64) error {
	return r.deleteScoped(ctx, "delete special hours",
		`DELETE FROM business_special_hours WHERE id = $1 AND business_id = $2`, id, businessID)
}

func (r *ScheduleRepository) deleteScoped(ctx context.Context, op, query string, args ...any) error {
	res, err := r.db.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	if n == 0 {
		return models.ErrNotFound
	}
	return nil
}
