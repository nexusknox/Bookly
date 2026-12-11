package service

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/nexusknox/bookly/internal/models"
	"github.com/nexusknox/bookly/internal/validation"
)

// DirectoryPageSize is the number of businesses per directory page.
const DirectoryPageSize = 12

const maxQueryLen = 100

// DirectoryStore is the business data the public directory reads.
type DirectoryStore interface {
	SearchActive(ctx context.Context, f models.BusinessFilter) ([]models.Business, int, error)
	GetBySlug(ctx context.Context, slug string) (*models.Business, error)
}

// ImageLister lists the gallery images of a business.
type ImageLister interface {
	ListByBusiness(ctx context.Context, businessID int64) ([]models.BusinessImage, error)
}

// DirectoryService powers the public business directory. It only ever
// exposes active businesses and active services.
type DirectoryService struct {
	businesses DirectoryStore
	services   ServiceLister
	images     ImageLister
}

func NewDirectoryService(businesses DirectoryStore, services ServiceLister, images ImageLister) *DirectoryService {
	return &DirectoryService{businesses: businesses, services: services, images: images}
}

// DirectoryQuery is a directory search request.
type DirectoryQuery struct {
	Query    string
	Category string
	Page     int
}

// DirectoryPage is one page of directory results.
type DirectoryPage struct {
	Query      string
	Category   string
	Businesses []models.Business
	Total      int
	Page       int
	TotalPages int
}

// HasPrev reports whether there is a previous page.
func (p *DirectoryPage) HasPrev() bool { return p.Page > 1 }

// HasNext reports whether there is a next page.
func (p *DirectoryPage) HasNext() bool { return p.Page < p.TotalPages }

// PrevPage returns the previous page number.
func (p *DirectoryPage) PrevPage() int { return p.Page - 1 }

// NextPage returns the next page number.
func (p *DirectoryPage) NextPage() int { return p.Page + 1 }

// Search returns active businesses whose name contains q.Query, optionally
// limited to one category. Unknown categories and out-of-range pages are
// normalised rather than rejected, since they come from URLs.
func (s *DirectoryService) Search(ctx context.Context, q DirectoryQuery) (*DirectoryPage, error) {
	q.Query = strings.Join(strings.Fields(q.Query), " ")
	if utf8.RuneCountInString(q.Query) > maxQueryLen {
		q.Query = string([]rune(q.Query)[:maxQueryLen])
	}
	if !models.ValidCategory(q.Category) {
		q.Category = ""
	}
	if q.Page < 1 {
		q.Page = 1
	}
	const maxPage = 10_000 // bounds OFFSET
	if q.Page > maxPage {
		q.Page = maxPage
	}

	list, total, err := s.businesses.SearchActive(ctx, models.BusinessFilter{
		Query:    q.Query,
		Category: q.Category,
		Limit:    DirectoryPageSize,
		Offset:   (q.Page - 1) * DirectoryPageSize,
	})
	if err != nil {
		return nil, err
	}
	return &DirectoryPage{
		Query:      q.Query,
		Category:   q.Category,
		Businesses: list,
		Total:      total,
		Page:       q.Page,
		TotalPages: (total + DirectoryPageSize - 1) / DirectoryPageSize,
	}, nil
}

// BusinessProfile is a public business page.
type BusinessProfile struct {
	Business *models.Business
	Services []models.Service
	Images   []models.BusinessImage
}

// Profile returns the public profile of an active business. Inactive and
// suspended businesses are reported as models.ErrNotFound.
func (s *DirectoryService) Profile(ctx context.Context, slug string) (*BusinessProfile, error) {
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
	images, err := s.images.ListByBusiness(ctx, b.ID)
	if err != nil {
		return nil, err
	}
	return &BusinessProfile{Business: b, Services: services, Images: images}, nil
}
