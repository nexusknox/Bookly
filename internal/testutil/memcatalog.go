package testutil

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/nexusknox/bookly/internal/models"
)

// --- businesses (continued from memstore.go) ---

func (b *MemoryBusinesses) Create(_ context.Context, biz *models.Business) error {
	b.m.mu.Lock()
	defer b.m.mu.Unlock()
	for _, existing := range b.m.businesses {
		if existing.Slug == biz.Slug {
			return models.ErrDuplicateSlug
		}
	}
	if biz.Status == "" {
		biz.Status = models.BusinessActive
	}
	biz.BookingRules = models.DefaultBookingRules
	biz.ID = b.m.id()
	biz.CreatedAt = time.Now()
	biz.UpdatedAt = biz.CreatedAt
	b.m.businesses = append(b.m.businesses, *biz)
	return nil
}

func (b *MemoryBusinesses) find(id int64) *models.Business {
	for i := range b.m.businesses {
		if b.m.businesses[i].ID == id {
			return &b.m.businesses[i]
		}
	}
	return nil
}

func (b *MemoryBusinesses) GetByID(_ context.Context, id int64) (*models.Business, error) {
	b.m.mu.Lock()
	defer b.m.mu.Unlock()
	if biz := b.find(id); biz != nil {
		cp := *biz
		return &cp, nil
	}
	return nil, models.ErrNotFound
}

func (b *MemoryBusinesses) GetBySlug(_ context.Context, slug string) (*models.Business, error) {
	b.m.mu.Lock()
	defer b.m.mu.Unlock()
	for _, biz := range b.m.businesses {
		if biz.Slug == slug {
			cp := biz
			return &cp, nil
		}
	}
	return nil, models.ErrNotFound
}

// owned returns the stored business if ownerID owns it (mirrors the
// owner-scoped WHERE clauses of the SQL repository).
func (b *MemoryBusinesses) owned(id, ownerID int64) *models.Business {
	biz := b.find(id)
	if biz == nil || biz.OwnerID != ownerID {
		return nil
	}
	return biz
}

func (b *MemoryBusinesses) Update(_ context.Context, in *models.Business) error {
	b.m.mu.Lock()
	defer b.m.mu.Unlock()
	biz := b.owned(in.ID, in.OwnerID)
	if biz == nil {
		return models.ErrNotFound
	}
	slug, status, logo, rules, created := biz.Slug, biz.Status, biz.LogoFilename, biz.BookingRules, biz.CreatedAt
	*biz = *in
	biz.Slug, biz.Status, biz.LogoFilename, biz.BookingRules, biz.CreatedAt = slug, status, logo, rules, created
	biz.UpdatedAt = time.Now()
	return nil
}

func (b *MemoryBusinesses) SetStatus(_ context.Context, id, ownerID int64, status models.BusinessStatus) error {
	b.m.mu.Lock()
	defer b.m.mu.Unlock()
	biz := b.owned(id, ownerID)
	if biz == nil || biz.Status == models.BusinessSuspended {
		return models.ErrNotFound
	}
	biz.Status = status
	return nil
}

func (b *MemoryBusinesses) SetLogo(_ context.Context, id, ownerID int64, filename string) error {
	b.m.mu.Lock()
	defer b.m.mu.Unlock()
	biz := b.owned(id, ownerID)
	if biz == nil {
		return models.ErrNotFound
	}
	biz.LogoFilename = filename
	return nil
}

func (b *MemoryBusinesses) SearchActive(_ context.Context, f models.BusinessFilter) ([]models.Business, int, error) {
	b.m.mu.Lock()
	defer b.m.mu.Unlock()
	var matches []models.Business
	q := strings.ToLower(f.Query)
	for _, biz := range b.m.businesses {
		if biz.Status != models.BusinessActive ||
			(f.Category != "" && biz.Category != f.Category) ||
			!strings.Contains(strings.ToLower(biz.Name), q) {
			continue
		}
		matches = append(matches, biz)
	}
	sort.Slice(matches, func(i, j int) bool {
		a, c := strings.ToLower(matches[i].Name), strings.ToLower(matches[j].Name)
		if a != c {
			return a < c
		}
		return matches[i].ID < matches[j].ID
	})
	total := len(matches)
	if f.Offset >= total {
		return nil, total, nil
	}
	matches = matches[f.Offset:]
	if f.Limit > 0 && len(matches) > f.Limit {
		matches = matches[:f.Limit]
	}
	return matches, total, nil
}

// --- services ---

// MemoryServices implements the service store in memory.
type MemoryServices struct{ m *MemoryStore }

func (m *MemoryStore) Services() *MemoryServices { return &MemoryServices{m: m} }

func (s *MemoryServices) duplicate(svc *models.Service) bool {
	for _, existing := range s.m.services {
		if existing.BusinessID == svc.BusinessID && existing.ID != svc.ID &&
			strings.EqualFold(existing.Name, svc.Name) {
			return true
		}
	}
	return false
}

func (s *MemoryServices) Create(_ context.Context, svc *models.Service) error {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	if s.duplicate(svc) {
		return models.ErrDuplicateName
	}
	svc.ID = s.m.id()
	svc.CreatedAt = time.Now()
	svc.UpdatedAt = svc.CreatedAt
	cp := *svc
	s.m.services = append(s.m.services, &cp)
	return nil
}

func (s *MemoryServices) find(businessID, id int64) *models.Service {
	for _, svc := range s.m.services {
		if svc.ID == id && svc.BusinessID == businessID {
			return svc
		}
	}
	return nil
}

func (s *MemoryServices) Get(_ context.Context, businessID, id int64) (*models.Service, error) {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	if svc := s.find(businessID, id); svc != nil {
		cp := *svc
		return &cp, nil
	}
	return nil, models.ErrNotFound
}

func (s *MemoryServices) Update(_ context.Context, in *models.Service) error {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	svc := s.find(in.BusinessID, in.ID)
	if svc == nil {
		return models.ErrNotFound
	}
	if s.duplicate(in) {
		return models.ErrDuplicateName
	}
	created := svc.CreatedAt
	*svc = *in
	svc.CreatedAt, svc.UpdatedAt = created, time.Now()
	return nil
}

func (s *MemoryServices) SetActive(_ context.Context, businessID, id int64, active bool) error {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	svc := s.find(businessID, id)
	if svc == nil {
		return models.ErrNotFound
	}
	svc.IsActive = active
	return nil
}

func (s *MemoryServices) Delete(_ context.Context, businessID, id int64) error {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	for i, svc := range s.m.services {
		if svc.ID == id && svc.BusinessID == businessID {
			for _, a := range s.m.appointments {
				if a.ServiceID == id {
					return models.ErrServiceInUse
				}
			}
			s.m.services = append(s.m.services[:i], s.m.services[i+1:]...)
			return nil
		}
	}
	return models.ErrNotFound
}

func (s *MemoryServices) ListByBusiness(_ context.Context, businessID int64, activeOnly bool) ([]models.Service, error) {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	var out []models.Service
	for _, svc := range s.m.services {
		if svc.BusinessID == businessID && (svc.IsActive || !activeOnly) {
			out = append(out, *svc)
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, nil
}

// --- business images ---

// MemoryImages implements the business image store in memory.
type MemoryImages struct{ m *MemoryStore }

func (m *MemoryStore) Images() *MemoryImages { return &MemoryImages{m: m} }

func (s *MemoryImages) Create(_ context.Context, img *models.BusinessImage) error {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	img.ID = s.m.id()
	img.CreatedAt = time.Now()
	img.UpdatedAt = img.CreatedAt
	cp := *img
	s.m.images = append(s.m.images, &cp)
	return nil
}

func (s *MemoryImages) Delete(_ context.Context, businessID, id int64) (string, error) {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	for i, img := range s.m.images {
		if img.ID == id && img.BusinessID == businessID {
			s.m.images = append(s.m.images[:i], s.m.images[i+1:]...)
			return img.Filename, nil
		}
	}
	return "", models.ErrNotFound
}

func (s *MemoryImages) ListByBusiness(_ context.Context, businessID int64) ([]models.BusinessImage, error) {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	var out []models.BusinessImage
	for _, img := range s.m.images {
		if img.BusinessID == businessID {
			out = append(out, *img)
		}
	}
	return out, nil
}

func (s *MemoryImages) CountByBusiness(ctx context.Context, businessID int64) (int, error) {
	list, err := s.ListByBusiness(ctx, businessID)
	return len(list), err
}
