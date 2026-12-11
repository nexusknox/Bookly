package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/nexusknox/bookly/internal/models"
)

// BusinessImageRepository persists gallery image metadata. Methods that
// address a single image are scoped by business ID.
type BusinessImageRepository struct {
	db DBTX
}

func NewBusinessImageRepository(db DBTX) *BusinessImageRepository {
	return &BusinessImageRepository{db: db}
}

const imageColumns = `id, business_id, filename, content_type, size_bytes, width, height, caption, created_at, updated_at`

// Create inserts img and fills in its ID and timestamps.
func (r *BusinessImageRepository) Create(ctx context.Context, img *models.BusinessImage) error {
	err := r.db.QueryRowContext(ctx, `
		INSERT INTO business_images (business_id, filename, content_type, size_bytes, width, height, caption)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, created_at, updated_at`,
		img.BusinessID, img.Filename, img.ContentType, img.SizeBytes, img.Width, img.Height, img.Caption,
	).Scan(&img.ID, &img.CreatedAt, &img.UpdatedAt)
	if err != nil {
		return fmt.Errorf("insert business image: %w", err)
	}
	return nil
}

// Delete removes an image and returns its file name so the caller can
// remove the file. It returns models.ErrNotFound if the image does not
// belong to businessID.
func (r *BusinessImageRepository) Delete(ctx context.Context, businessID, id int64) (string, error) {
	var filename string
	err := r.db.QueryRowContext(ctx,
		`DELETE FROM business_images WHERE id = $1 AND business_id = $2 RETURNING filename`, id, businessID,
	).Scan(&filename)
	if errors.Is(err, sql.ErrNoRows) {
		return "", models.ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("delete business image: %w", err)
	}
	return filename, nil
}

// ListByBusiness returns a business's images, oldest first.
func (r *BusinessImageRepository) ListByBusiness(ctx context.Context, businessID int64) ([]models.BusinessImage, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+imageColumns+` FROM business_images
		WHERE business_id = $1 ORDER BY created_at, id`, businessID)
	if err != nil {
		return nil, fmt.Errorf("list business images: %w", err)
	}
	defer rows.Close()

	var out []models.BusinessImage
	for rows.Next() {
		var i models.BusinessImage
		if err := rows.Scan(&i.ID, &i.BusinessID, &i.Filename, &i.ContentType, &i.SizeBytes,
			&i.Width, &i.Height, &i.Caption, &i.CreatedAt, &i.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan business image: %w", err)
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// CountByBusiness returns how many images a business has.
func (r *BusinessImageRepository) CountByBusiness(ctx context.Context, businessID int64) (int, error) {
	var n int
	if err := r.db.QueryRowContext(ctx,
		`SELECT count(*) FROM business_images WHERE business_id = $1`, businessID).Scan(&n); err != nil {
		return 0, fmt.Errorf("count business images: %w", err)
	}
	return n, nil
}
