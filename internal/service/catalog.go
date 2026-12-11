package service

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/nexusknox/bookly/internal/models"
	"github.com/nexusknox/bookly/internal/validation"
)

// Service limits, mirrored by CHECK constraints in the services table.
const (
	MinServiceMinutes = 5
	MaxServiceMinutes = 720
	MaxBufferMinutes  = 240
	MaxPriceCents     = 100_000_000
)

// ServiceStore is the service persistence the catalog needs. Every method
// addressing one service is scoped by business ID.
type ServiceStore interface {
	ServiceLister
	Create(ctx context.Context, s *models.Service) error
	Get(ctx context.Context, businessID, id int64) (*models.Service, error)
	Update(ctx context.Context, s *models.Service) error
	SetActive(ctx context.Context, businessID, id int64, active bool) error
	Delete(ctx context.Context, businessID, id int64) error
}

// BusinessGetter loads a business by ID.
type BusinessGetter interface {
	GetByID(ctx context.Context, id int64) (*models.Business, error)
}

// CatalogService lets owners manage the services their businesses offer.
// Like BusinessService, it checks ownership on every call and reports
// models.ErrNotFound for businesses or services the owner does not own.
type CatalogService struct {
	businesses BusinessGetter
	services   ServiceStore
}

func NewCatalogService(businesses BusinessGetter, services ServiceStore) *CatalogService {
	return &CatalogService{businesses: businesses, services: services}
}

// ServiceInput is the data submitted on the service form. Numbers arrive
// as strings so the service can report precise validation messages.
type ServiceInput struct {
	Name                string
	Description         string
	Price               string
	DurationMinutes     string
	BufferBeforeMinutes string
	BufferAfterMinutes  string
	Active              bool
}

// InputFromService returns form values for editing svc.
func InputFromService(svc *models.Service) ServiceInput {
	return ServiceInput{
		Name:                svc.Name,
		Description:         svc.Description,
		Price:               validation.FormatMoneyInput(svc.PriceCents),
		DurationMinutes:     strconv.Itoa(svc.DurationMinutes),
		BufferBeforeMinutes: strconv.Itoa(svc.BufferBeforeMinutes),
		BufferAfterMinutes:  strconv.Itoa(svc.BufferAfterMinutes),
		Active:              svc.IsActive,
	}
}

// parse validates in and copies it into svc.
func (in *ServiceInput) parse(svc *models.Service) error {
	in.Name = strings.TrimSpace(in.Name)
	in.Description = strings.ReplaceAll(strings.TrimSpace(in.Description), "\r\n", "\n")

	v := validation.New()
	v.Check(validation.LengthBetween(in.Name, 1, 120), "name", "Enter a service name (up to 120 characters).")
	v.Check(validation.LengthBetween(in.Description, 0, 2000), "description", "Keep the description under 2000 characters.")

	price, err := validation.ParseMoney(in.Price)
	v.Check(err == nil && price <= MaxPriceCents, "price", "Enter a price such as 25 or 25.50.")

	duration, ok := validation.ParseInt(in.DurationMinutes)
	v.Check(ok && duration >= MinServiceMinutes && duration <= MaxServiceMinutes, "duration_minutes",
		"Duration must be between 5 and 720 minutes.")

	before, ok := optionalInt(in.BufferBeforeMinutes)
	v.Check(ok && before >= 0 && before <= MaxBufferMinutes, "buffer_before_minutes",
		"Preparation time must be between 0 and 240 minutes.")
	after, ok := optionalInt(in.BufferAfterMinutes)
	v.Check(ok && after >= 0 && after <= MaxBufferMinutes, "buffer_after_minutes",
		"Buffer time must be between 0 and 240 minutes.")

	if !v.Valid() {
		return &ValidationError{Fields: v.Errors}
	}
	svc.Name, svc.Description, svc.PriceCents = in.Name, in.Description, price
	svc.DurationMinutes, svc.BufferBeforeMinutes, svc.BufferAfterMinutes = duration, before, after
	svc.IsActive = in.Active
	return nil
}

// optionalInt parses s, treating an empty value as zero.
func optionalInt(s string) (int, bool) {
	if strings.TrimSpace(s) == "" {
		return 0, true
	}
	return validation.ParseInt(s)
}

func duplicateServiceName(err error) error {
	if errors.Is(err, models.ErrDuplicateName) {
		return &ValidationError{Fields: validation.Errors{"name": "You already offer a service with this name."}}
	}
	return err
}

// Create adds a service to a business owned by ownerID.
func (c *CatalogService) Create(ctx context.Context, ownerID, businessID int64, in ServiceInput) (*models.Service, error) {
	b, err := owned(ctx, c.businesses, ownerID, businessID)
	if err != nil {
		return nil, err
	}
	svc := &models.Service{BusinessID: b.ID}
	if err := in.parse(svc); err != nil {
		return nil, err
	}
	if err := c.services.Create(ctx, svc); err != nil {
		return nil, duplicateServiceName(err)
	}
	return svc, nil
}

// Get returns a business owned by ownerID and one of its services.
func (c *CatalogService) Get(ctx context.Context, ownerID, businessID, serviceID int64) (*models.Business, *models.Service, error) {
	b, err := owned(ctx, c.businesses, ownerID, businessID)
	if err != nil {
		return nil, nil, err
	}
	svc, err := c.services.Get(ctx, b.ID, serviceID)
	if err != nil {
		return nil, nil, err
	}
	return b, svc, nil
}

// Update edits a service of a business owned by ownerID.
func (c *CatalogService) Update(ctx context.Context, ownerID, businessID, serviceID int64, in ServiceInput) (*models.Service, error) {
	_, svc, err := c.Get(ctx, ownerID, businessID, serviceID)
	if err != nil {
		return nil, err
	}
	if err := in.parse(svc); err != nil {
		return nil, err
	}
	if err := c.services.Update(ctx, svc); err != nil {
		return nil, duplicateServiceName(err)
	}
	return svc, nil
}

// SetActive activates or deactivates a service. Inactive services stay in
// the owner's list but are hidden from customers.
func (c *CatalogService) SetActive(ctx context.Context, ownerID, businessID, serviceID int64, active bool) error {
	b, err := owned(ctx, c.businesses, ownerID, businessID)
	if err != nil {
		return err
	}
	return c.services.SetActive(ctx, b.ID, serviceID, active)
}

// Delete permanently removes a service of a business owned by ownerID.
func (c *CatalogService) Delete(ctx context.Context, ownerID, businessID, serviceID int64) error {
	b, err := owned(ctx, c.businesses, ownerID, businessID)
	if err != nil {
		return err
	}
	return c.services.Delete(ctx, b.ID, serviceID)
}
