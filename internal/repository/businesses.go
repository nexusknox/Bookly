package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/nexusknox/bookly/internal/models"
)

// BusinessRepository persists businesses.
type BusinessRepository struct {
	db DBTX
}

func NewBusinessRepository(db DBTX) *BusinessRepository {
	return &BusinessRepository{db: db}
}

const businessColumns = `id, owner_id, name, slug, category, description, email, phone, website,
	address, city, region, postal_code, country, timezone, currency, logo_filename, status,
	min_notice_minutes, max_advance_days, slot_interval_minutes, created_at, updated_at`

func scanBusiness(row interface{ Scan(...any) error }) (*models.Business, error) {
	var b models.Business
	err := row.Scan(&b.ID, &b.OwnerID, &b.Name, &b.Slug, &b.Category, &b.Description, &b.Email,
		&b.Phone, &b.Website, &b.Address, &b.City, &b.Region, &b.PostalCode, &b.Country,
		&b.Timezone, &b.Currency, &b.LogoFilename, &b.Status,
		&b.MinNoticeMinutes, &b.MaxAdvanceDays, &b.SlotIntervalMinutes, &b.CreatedAt, &b.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &b, nil
}

func (r *BusinessRepository) list(ctx context.Context, query string, args ...any) ([]models.Business, error) {
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list businesses: %w", err)
	}
	defer rows.Close()

	var out []models.Business
	for rows.Next() {
		b, err := scanBusiness(rows)
		if err != nil {
			return nil, fmt.Errorf("scan business: %w", err)
		}
		out = append(out, *b)
	}
	return out, rows.Err()
}

func (r *BusinessRepository) one(ctx context.Context, query string, args ...any) (*models.Business, error) {
	b, err := scanBusiness(r.db.QueryRowContext(ctx, query, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, models.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("select business: %w", err)
	}
	return b, nil
}

// Create inserts b and fills in its ID, status, default booking rules and
// timestamps. It returns models.ErrDuplicateSlug when the slug is taken.
func (r *BusinessRepository) Create(ctx context.Context, b *models.Business) error {
	if b.Status == "" {
		b.Status = models.BusinessActive
	}
	err := r.db.QueryRowContext(ctx, `
		INSERT INTO businesses (owner_id, name, slug, category, description, email, phone, website,
			address, city, region, postal_code, country, timezone, currency, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
		RETURNING id, min_notice_minutes, max_advance_days, slot_interval_minutes, created_at, updated_at`,
		b.OwnerID, b.Name, b.Slug, b.Category, b.Description, b.Email, b.Phone, b.Website,
		b.Address, b.City, b.Region, b.PostalCode, b.Country, b.Timezone, b.Currency, b.Status,
	).Scan(&b.ID, &b.MinNoticeMinutes, &b.MaxAdvanceDays, &b.SlotIntervalMinutes, &b.CreatedAt, &b.UpdatedAt)
	if isUniqueViolation(err, "businesses_slug_key") {
		return models.ErrDuplicateSlug
	}
	if err != nil {
		return fmt.Errorf("insert business: %w", err)
	}
	return nil
}

// GetByID returns models.ErrNotFound if no business has this ID.
func (r *BusinessRepository) GetByID(ctx context.Context, id int64) (*models.Business, error) {
	return r.one(ctx, `SELECT `+businessColumns+` FROM businesses WHERE id = $1`, id)
}

// GetBySlug returns models.ErrNotFound if no business has this slug.
func (r *BusinessRepository) GetBySlug(ctx context.Context, slug string) (*models.Business, error) {
	return r.one(ctx, `SELECT `+businessColumns+` FROM businesses WHERE slug = $1`, slug)
}

// Update saves the editable profile fields of b. The owner is part of the
// WHERE clause, so a business can only be changed through its owner; it
// returns models.ErrNotFound otherwise. Slug, status and logo are changed by
// their own methods.
func (r *BusinessRepository) Update(ctx context.Context, b *models.Business) error {
	err := r.db.QueryRowContext(ctx, `
		UPDATE businesses SET name = $3, category = $4, description = $5, email = $6, phone = $7,
			website = $8, address = $9, city = $10, region = $11, postal_code = $12, country = $13,
			timezone = $14, currency = $15
		WHERE id = $1 AND owner_id = $2
		RETURNING updated_at`,
		b.ID, b.OwnerID, b.Name, b.Category, b.Description, b.Email, b.Phone, b.Website,
		b.Address, b.City, b.Region, b.PostalCode, b.Country, b.Timezone, b.Currency,
	).Scan(&b.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return models.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("update business: %w", err)
	}
	return nil
}

// SetStatus changes the status of a business owned by ownerID. A suspended
// business is never changed here: suspension is lifted by an administrator.
func (r *BusinessRepository) SetStatus(ctx context.Context, id, ownerID int64, status models.BusinessStatus) error {
	return r.execOwned(ctx, "set business status",
		`UPDATE businesses SET status = $3 WHERE id = $1 AND owner_id = $2 AND status <> 'suspended'`,
		id, ownerID, status)
}

// SetLogo records the logo file name ("" removes it) for a business owned by ownerID.
func (r *BusinessRepository) SetLogo(ctx context.Context, id, ownerID int64, filename string) error {
	return r.execOwned(ctx, "set business logo",
		`UPDATE businesses SET logo_filename = $3 WHERE id = $1 AND owner_id = $2`, id, ownerID, filename)
}

// SetBookingRules saves the booking restrictions of a business owned by ownerID.
func (r *BusinessRepository) SetBookingRules(ctx context.Context, id, ownerID int64, rules models.BookingRules) error {
	return r.execOwned(ctx, "set booking rules", `
		UPDATE businesses SET min_notice_minutes = $3, max_advance_days = $4, slot_interval_minutes = $5
		WHERE id = $1 AND owner_id = $2`,
		id, ownerID, rules.MinNoticeMinutes, rules.MaxAdvanceDays, rules.SlotIntervalMinutes)
}

func (r *BusinessRepository) execOwned(ctx context.Context, op, query string, args ...any) error {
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

// ListByOwner returns every business owned by ownerID, newest first.
func (r *BusinessRepository) ListByOwner(ctx context.Context, ownerID int64) ([]models.Business, error) {
	return r.list(ctx,
		`SELECT `+businessColumns+` FROM businesses WHERE owner_id = $1 ORDER BY created_at DESC, id DESC`, ownerID)
}

// CountByStatus returns the number of businesses per status.
func (r *BusinessRepository) CountByStatus(ctx context.Context) (map[models.BusinessStatus]int, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT status, count(*) FROM businesses GROUP BY status`)
	if err != nil {
		return nil, fmt.Errorf("count businesses: %w", err)
	}
	defer rows.Close()

	counts := map[models.BusinessStatus]int{}
	for rows.Next() {
		var s models.BusinessStatus
		var n int
		if err := rows.Scan(&s, &n); err != nil {
			return nil, err
		}
		counts[s] = n
	}
	return counts, rows.Err()
}

const directoryWhere = ` WHERE status = 'active'
	AND ($1 = '' OR name ILIKE '%' || $1 || '%' ESCAPE '\')
	AND ($2 = '' OR category = $2)`

// SearchActive returns one page of active businesses matching f, ordered by
// name, together with the total number of matches.
func (r *BusinessRepository) SearchActive(ctx context.Context, f models.BusinessFilter) ([]models.Business, int, error) {
	pattern := escapeLike(f.Query)
	var total int
	if err := r.db.QueryRowContext(ctx, `SELECT count(*) FROM businesses`+directoryWhere,
		pattern, f.Category).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count directory: %w", err)
	}
	if total == 0 {
		return nil, 0, nil
	}
	list, err := r.list(ctx, `SELECT `+businessColumns+` FROM businesses`+directoryWhere+`
		ORDER BY lower(name), id LIMIT $3 OFFSET $4`, pattern, f.Category, f.Limit, f.Offset)
	if err != nil {
		return nil, 0, err
	}
	return list, total, nil
}

// escapeLike escapes the LIKE wildcards % and _ (and the escape character
// itself) so user input is matched literally.
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}
