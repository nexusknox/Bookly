package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/nexusknox/bookly/internal/models"
)

// ServiceRepository persists the services a business offers. Every method
// that reads or changes a single service is scoped by business ID, so a
// service ID taken from a URL can never reach another business's service.
type ServiceRepository struct {
	db DBTX
}

func NewServiceRepository(db DBTX) *ServiceRepository {
	return &ServiceRepository{db: db}
}

const serviceColumns = `id, business_id, name, description, price_cents, duration_minutes,
	buffer_before_minutes, buffer_after_minutes, is_active, created_at, updated_at`

func scanService(row interface{ Scan(...any) error }) (*models.Service, error) {
	var s models.Service
	err := row.Scan(&s.ID, &s.BusinessID, &s.Name, &s.Description, &s.PriceCents, &s.DurationMinutes,
		&s.BufferBeforeMinutes, &s.BufferAfterMinutes, &s.IsActive, &s.CreatedAt, &s.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// Create inserts s and fills in its ID and timestamps. It returns
// models.ErrDuplicateName when the business already has a service with
// the same name.
func (r *ServiceRepository) Create(ctx context.Context, s *models.Service) error {
	err := r.db.QueryRowContext(ctx, `
		INSERT INTO services (business_id, name, description, price_cents, duration_minutes,
			buffer_before_minutes, buffer_after_minutes, is_active)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING id, created_at, updated_at`,
		s.BusinessID, s.Name, s.Description, s.PriceCents, s.DurationMinutes,
		s.BufferBeforeMinutes, s.BufferAfterMinutes, s.IsActive,
	).Scan(&s.ID, &s.CreatedAt, &s.UpdatedAt)
	if isUniqueViolation(err, "services_business_name_key") {
		return models.ErrDuplicateName
	}
	if err != nil {
		return fmt.Errorf("insert service: %w", err)
	}
	return nil
}

// Get returns the service with id belonging to businessID, or models.ErrNotFound.
func (r *ServiceRepository) Get(ctx context.Context, businessID, id int64) (*models.Service, error) {
	s, err := scanService(r.db.QueryRowContext(ctx,
		`SELECT `+serviceColumns+` FROM services WHERE id = $1 AND business_id = $2`, id, businessID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, models.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("select service: %w", err)
	}
	return s, nil
}

// Update saves the editable fields of s (scoped by s.BusinessID).
func (r *ServiceRepository) Update(ctx context.Context, s *models.Service) error {
	err := r.db.QueryRowContext(ctx, `
		UPDATE services SET name = $3, description = $4, price_cents = $5, duration_minutes = $6,
			buffer_before_minutes = $7, buffer_after_minutes = $8, is_active = $9
		WHERE id = $1 AND business_id = $2
		RETURNING updated_at`,
		s.ID, s.BusinessID, s.Name, s.Description, s.PriceCents, s.DurationMinutes,
		s.BufferBeforeMinutes, s.BufferAfterMinutes, s.IsActive,
	).Scan(&s.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return models.ErrNotFound
	}
	if isUniqueViolation(err, "services_business_name_key") {
		return models.ErrDuplicateName
	}
	if err != nil {
		return fmt.Errorf("update service: %w", err)
	}
	return nil
}

// SetActive activates or deactivates a service.
func (r *ServiceRepository) SetActive(ctx context.Context, businessID, id int64, active bool) error {
	return r.exec(ctx, "set service active",
		`UPDATE services SET is_active = $3 WHERE id = $1 AND business_id = $2`, id, businessID, active)
}

// Delete removes a service. It returns models.ErrServiceInUse when
// appointments reference the service; such services can be deactivated.
func (r *ServiceRepository) Delete(ctx context.Context, businessID, id int64) error {
	err := r.exec(ctx, "delete service", `DELETE FROM services WHERE id = $1 AND business_id = $2`, id, businessID)
	if code, _ := pgCode(err); code == pgForeignKeyViolation {
		return models.ErrServiceInUse
	}
	return err
}

func (r *ServiceRepository) exec(ctx context.Context, op, query string, args ...any) error {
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

// ListByBusiness returns the services of a business ordered by name. With
// activeOnly, inactive services are left out.
func (r *ServiceRepository) ListByBusiness(ctx context.Context, businessID int64, activeOnly bool) ([]models.Service, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+serviceColumns+` FROM services
		WHERE business_id = $1 AND (is_active OR NOT $2)
		ORDER BY lower(name), id`, businessID, activeOnly)
	if err != nil {
		return nil, fmt.Errorf("list services: %w", err)
	}
	defer rows.Close()

	var out []models.Service
	for rows.Next() {
		s, err := scanService(rows)
		if err != nil {
			return nil, fmt.Errorf("scan service: %w", err)
		}
		out = append(out, *s)
	}
	return out, rows.Err()
}
