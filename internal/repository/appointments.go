package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/nexusknox/bookly/internal/models"
)

// AppointmentRepository persists appointments.
type AppointmentRepository struct {
	db DBTX
}

func NewAppointmentRepository(db DBTX) *AppointmentRepository {
	return &AppointmentRepository{db: db}
}

const appointmentColumns = `id, business_id, service_id, customer_id, service_name, price_cents, currency,
	duration_minutes, buffer_before_minutes, buffer_after_minutes, starts_at, ends_at,
	blocked_from, blocked_until, status, customer_notes, created_at, updated_at`

// blockingStatuses is the SQL list of statuses that occupy time. It must
// match models.AppointmentStatus.BlocksTime and the exclusion constraint.
const blockingStatuses = `('pending', 'confirmed')`

func scanAppointment(row interface{ Scan(...any) error }) (*models.Appointment, error) {
	var a models.Appointment
	err := row.Scan(&a.ID, &a.BusinessID, &a.ServiceID, &a.CustomerID, &a.ServiceName, &a.PriceCents,
		&a.Currency, &a.DurationMinutes, &a.BufferBeforeMinutes, &a.BufferAfterMinutes, &a.StartsAt,
		&a.EndsAt, &a.BlockedFrom, &a.BlockedUntil, &a.Status, &a.CustomerNotes, &a.CreatedAt, &a.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// ListBlocking returns the pending and confirmed appointments of a business
// whose blocked time overlaps [from, to), ordered by start time.
func (r *AppointmentRepository) ListBlocking(ctx context.Context, businessID int64, from, to time.Time) ([]models.Appointment, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+appointmentColumns+` FROM appointments
		WHERE business_id = $1 AND status IN `+blockingStatuses+`
		  AND blocked_from < $3 AND blocked_until > $2
		ORDER BY starts_at, id`, businessID, from, to)
	if err != nil {
		return nil, fmt.Errorf("list appointments: %w", err)
	}
	defer rows.Close()

	var out []models.Appointment
	for rows.Next() {
		a, err := scanAppointment(rows)
		if err != nil {
			return nil, fmt.Errorf("scan appointment: %w", err)
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

// Get returns the appointment with id belonging to businessID, or models.ErrNotFound.
func (r *AppointmentRepository) Get(ctx context.Context, businessID, id int64) (*models.Appointment, error) {
	a, err := scanAppointment(r.db.QueryRowContext(ctx,
		`SELECT `+appointmentColumns+` FROM appointments WHERE id = $1 AND business_id = $2`, id, businessID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, models.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("select appointment: %w", err)
	}
	return a, nil
}

// CreateIfFree inserts a in a transaction, but only if its blocked time is
// still free. It returns models.ErrSlotUnavailable when another pending or
// confirmed appointment overlaps it, and models.ErrNotFound when the
// business does not exist.
//
// Concurrent bookings are made safe in two layers:
//
//  1. The business row is locked (FOR NO KEY UPDATE) for the transaction,
//     so bookings for one business are checked and inserted one at a time,
//     while bookings for other businesses proceed in parallel. The overlap
//     check therefore sees every committed competitor.
//  2. The appointments_no_overlap exclusion constraint rejects overlapping
//     rows regardless of how they are written, as a final guarantee.
func (r *AppointmentRepository) CreateIfFree(ctx context.Context, a *models.Appointment) error {
	if a.Status == "" {
		a.Status = models.AppointmentPending
	}
	return inTx(ctx, r.db, func(tx DBTX) error {
		var locked int64
		err := tx.QueryRowContext(ctx, `SELECT id FROM businesses WHERE id = $1 FOR NO KEY UPDATE`, a.BusinessID).Scan(&locked)
		if errors.Is(err, sql.ErrNoRows) {
			return models.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock business: %w", err)
		}

		var taken bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (
				SELECT 1 FROM appointments
				WHERE business_id = $1 AND status IN `+blockingStatuses+`
				  AND blocked_from < $3 AND blocked_until > $2)`,
			a.BusinessID, a.BlockedFrom, a.BlockedUntil).Scan(&taken); err != nil {
			return fmt.Errorf("check overlap: %w", err)
		}
		if taken {
			return models.ErrSlotUnavailable
		}

		err = tx.QueryRowContext(ctx, `
			INSERT INTO appointments (business_id, service_id, customer_id, service_name, price_cents, currency,
				duration_minutes, buffer_before_minutes, buffer_after_minutes, starts_at, ends_at,
				blocked_from, blocked_until, status, customer_notes)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
			RETURNING id, created_at, updated_at`,
			a.BusinessID, a.ServiceID, a.CustomerID, a.ServiceName, a.PriceCents, a.Currency,
			a.DurationMinutes, a.BufferBeforeMinutes, a.BufferAfterMinutes, a.StartsAt, a.EndsAt,
			a.BlockedFrom, a.BlockedUntil, a.Status, a.CustomerNotes,
		).Scan(&a.ID, &a.CreatedAt, &a.UpdatedAt)
		if code, _ := pgCode(err); code == pgExclusionViolation {
			return models.ErrSlotUnavailable
		}
		if err != nil {
			return fmt.Errorf("insert appointment: %w", err)
		}
		return nil
	})
}
