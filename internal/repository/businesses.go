package repository

import (
	"context"
	"fmt"

	"github.com/nexusknox/bookly/internal/models"
)

// BusinessRepository persists businesses. Phase 1 needs only read access for
// dashboards; create/update arrive with business management in Phase 2.
type BusinessRepository struct {
	db DBTX
}

func NewBusinessRepository(db DBTX) *BusinessRepository {
	return &BusinessRepository{db: db}
}

const businessColumns = `id, owner_id, name, slug, category, description, email, phone,
	address, city, country, timezone, status, created_at, updated_at`

// ListByOwner returns every business owned by ownerID, newest first.
func (r *BusinessRepository) ListByOwner(ctx context.Context, ownerID int64) ([]models.Business, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+businessColumns+` FROM businesses WHERE owner_id = $1 ORDER BY created_at DESC, id DESC`, ownerID)
	if err != nil {
		return nil, fmt.Errorf("list businesses: %w", err)
	}
	defer rows.Close()

	var out []models.Business
	for rows.Next() {
		var b models.Business
		if err := rows.Scan(&b.ID, &b.OwnerID, &b.Name, &b.Slug, &b.Category, &b.Description, &b.Email,
			&b.Phone, &b.Address, &b.City, &b.Country, &b.Timezone, &b.Status, &b.CreatedAt, &b.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan business: %w", err)
		}
		out = append(out, b)
	}
	return out, rows.Err()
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
