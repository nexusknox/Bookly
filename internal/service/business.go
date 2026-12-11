package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/nexusknox/bookly/internal/models"
	"github.com/nexusknox/bookly/internal/storage"
	"github.com/nexusknox/bookly/internal/validation"
)

// Business management errors.
var (
	ErrNotBusinessOwner  = errors.New("only business owners can manage businesses")
	ErrBusinessSuspended = errors.New("business is suspended")
)

const (
	// MaxBusinessImages caps the gallery size of one business.
	MaxBusinessImages = 12
	maxSlugLen        = 60
	maxSlugAttempts   = 20
)

// BusinessStore is the business persistence the business service needs.
// Writes are scoped by owner ID.
type BusinessStore interface {
	Create(ctx context.Context, b *models.Business) error
	GetByID(ctx context.Context, id int64) (*models.Business, error)
	Update(ctx context.Context, b *models.Business) error
	SetStatus(ctx context.Context, id, ownerID int64, status models.BusinessStatus) error
	SetLogo(ctx context.Context, id, ownerID int64, filename string) error
	ListByOwner(ctx context.Context, ownerID int64) ([]models.Business, error)
}

// ServiceLister lists the services of a business.
type ServiceLister interface {
	ListByBusiness(ctx context.Context, businessID int64, activeOnly bool) ([]models.Service, error)
}

// BusinessImageStore is the gallery image persistence.
type BusinessImageStore interface {
	Create(ctx context.Context, img *models.BusinessImage) error
	Delete(ctx context.Context, businessID, id int64) (string, error)
	ListByBusiness(ctx context.Context, businessID int64) ([]models.BusinessImage, error)
	CountByBusiness(ctx context.Context, businessID int64) (int, error)
}

// ImageFiles stores uploaded image files.
type ImageFiles interface {
	Save(r io.Reader) (*storage.SavedImage, error)
	Delete(name string) error
}

// BusinessService lets owners create and manage their business profiles,
// logos and galleries. Every method that takes an owner ID verifies that
// the business belongs to that owner and reports models.ErrNotFound
// otherwise, so other owners' businesses are indistinguishable from
// missing ones.
type BusinessService struct {
	businesses BusinessStore
	services   ServiceLister
	images     BusinessImageStore
	files      ImageFiles
	logger     *slog.Logger
}

func NewBusinessService(businesses BusinessStore, services ServiceLister, images BusinessImageStore,
	files ImageFiles, logger *slog.Logger) *BusinessService {
	return &BusinessService{businesses: businesses, services: services, images: images, files: files, logger: logger}
}

// BusinessInput is the data submitted on the business profile form.
type BusinessInput struct {
	Name        string
	Category    string
	Description string
	Email       string
	Phone       string
	Website     string
	Address     string
	City        string
	Region      string
	PostalCode  string
	Country     string
	Timezone    string
	Currency    string
}

func (in *BusinessInput) normalize() {
	for _, f := range []*string{&in.Name, &in.Category, &in.Description, &in.Phone, &in.Website,
		&in.Address, &in.City, &in.Region, &in.PostalCode, &in.Country, &in.Timezone, &in.Currency} {
		*f = strings.TrimSpace(*f)
	}
	in.Description = strings.ReplaceAll(in.Description, "\r\n", "\n")
	in.Email = validation.NormalizeEmail(in.Email)
	in.Currency = strings.ToUpper(in.Currency)
}

func (in *BusinessInput) validate() error {
	v := validation.New()
	v.Check(validation.LengthBetween(in.Name, 2, 120), "name", "Enter a business name (2–120 characters).")
	v.Check(models.ValidCategory(in.Category), "category", "Choose a category.")
	v.Check(validation.LengthBetween(in.Description, 0, 2000), "description", "Keep the description under 2000 characters.")
	v.Check(in.Email == "" || validation.IsEmail(in.Email), "email", "Enter a valid email address.")
	v.Check(in.Phone == "" || validation.IsPhone(in.Phone), "phone", "Enter a valid phone number.")
	v.Check(in.Website == "" || validation.IsHTTPURL(in.Website), "website", "Enter a full web address starting with http:// or https://.")
	v.Check(validation.LengthBetween(in.Address, 0, 200), "address", "Keep the address under 200 characters.")
	v.Check(validation.LengthBetween(in.City, 0, 100), "city", "Keep the city under 100 characters.")
	v.Check(validation.LengthBetween(in.Region, 0, 100), "region", "Keep the region under 100 characters.")
	v.Check(validation.LengthBetween(in.PostalCode, 0, 20), "postal_code", "Keep the postal code under 20 characters.")
	v.Check(validation.LengthBetween(in.Country, 0, 100), "country", "Keep the country under 100 characters.")
	v.Check(validation.IsTimezone(in.Timezone), "timezone", "Choose a valid time zone, e.g. Africa/Nairobi.")
	v.Check(models.ValidCurrency(in.Currency), "currency", "Choose a supported currency.")
	if !v.Valid() {
		return &ValidationError{Fields: v.Errors}
	}
	return nil
}

func (in *BusinessInput) apply(b *models.Business) {
	b.Name, b.Category, b.Description = in.Name, in.Category, in.Description
	b.Email, b.Phone, b.Website = in.Email, in.Phone, in.Website
	b.Address, b.City, b.Region, b.PostalCode, b.Country = in.Address, in.City, in.Region, in.PostalCode, in.Country
	b.Timezone, b.Currency = in.Timezone, in.Currency
}

// InputFromBusiness returns form values for editing b.
func InputFromBusiness(b *models.Business) BusinessInput {
	return BusinessInput{
		Name: b.Name, Category: b.Category, Description: b.Description, Email: b.Email,
		Phone: b.Phone, Website: b.Website, Address: b.Address, City: b.City, Region: b.Region,
		PostalCode: b.PostalCode, Country: b.Country, Timezone: b.Timezone, Currency: b.Currency,
	}
}

// Create validates input and creates an active business owned by owner.
// A unique URL slug is derived from the name.
func (s *BusinessService) Create(ctx context.Context, owner *models.User, in BusinessInput) (*models.Business, error) {
	if owner == nil || owner.Role != models.RoleBusinessOwner {
		return nil, ErrNotBusinessOwner
	}
	in.normalize()
	if err := in.validate(); err != nil {
		return nil, err
	}
	b := &models.Business{OwnerID: owner.ID, Status: models.BusinessActive}
	in.apply(b)

	base := validation.Slugify(in.Name, maxSlugLen)
	if base == "" {
		base = "business"
	}
	for attempt := 1; attempt <= maxSlugAttempts+1; attempt++ {
		slug, err := candidateSlug(base, attempt)
		if err != nil {
			return nil, err
		}
		b.Slug = slug
		err = s.businesses.Create(ctx, b)
		if errors.Is(err, models.ErrDuplicateSlug) {
			continue
		}
		if err != nil {
			return nil, err
		}
		s.logger.InfoContext(ctx, "business created", "business_id", b.ID, "owner_id", owner.ID)
		return b, nil
	}
	return nil, fmt.Errorf("could not find a free slug for %q", base)
}

// candidateSlug returns base, then base-2 … base-N, and finally base with
// a random suffix, always within maxSlugLen.
func candidateSlug(base string, attempt int) (string, error) {
	if attempt == 1 {
		return base, nil
	}
	suffix := fmt.Sprintf("-%d", attempt)
	if attempt > maxSlugAttempts {
		var b [4]byte
		if _, err := rand.Read(b[:]); err != nil {
			return "", err
		}
		suffix = "-" + hex.EncodeToString(b[:])
	}
	if len(base)+len(suffix) > maxSlugLen {
		base = strings.TrimRight(base[:maxSlugLen-len(suffix)], "-")
	}
	return base + suffix, nil
}

// owned loads a business and checks that ownerID owns it.
func owned(ctx context.Context, store interface {
	GetByID(ctx context.Context, id int64) (*models.Business, error)
}, ownerID, businessID int64) (*models.Business, error) {
	b, err := store.GetByID(ctx, businessID)
	if err != nil {
		return nil, err
	}
	if b.OwnerID != ownerID {
		return nil, models.ErrNotFound
	}
	return b, nil
}

// Get returns a business owned by ownerID.
func (s *BusinessService) Get(ctx context.Context, ownerID, businessID int64) (*models.Business, error) {
	return owned(ctx, s.businesses, ownerID, businessID)
}

// ListForOwner returns the businesses owned by ownerID.
func (s *BusinessService) ListForOwner(ctx context.Context, ownerID int64) ([]models.Business, error) {
	return s.businesses.ListByOwner(ctx, ownerID)
}

// ManagedBusiness is everything shown on a business's management page.
type ManagedBusiness struct {
	Business  *models.Business
	Services  []models.Service
	Images    []models.BusinessImage
	MaxImages int
}

// CanAddImages reports whether the gallery has room for another image.
func (m *ManagedBusiness) CanAddImages() bool { return len(m.Images) < m.MaxImages }

// Manage returns a business owned by ownerID with all of its services
// (including inactive ones) and images.
func (s *BusinessService) Manage(ctx context.Context, ownerID, businessID int64) (*ManagedBusiness, error) {
	b, err := owned(ctx, s.businesses, ownerID, businessID)
	if err != nil {
		return nil, err
	}
	services, err := s.services.ListByBusiness(ctx, b.ID, false)
	if err != nil {
		return nil, err
	}
	images, err := s.images.ListByBusiness(ctx, b.ID)
	if err != nil {
		return nil, err
	}
	return &ManagedBusiness{Business: b, Services: services, Images: images, MaxImages: MaxBusinessImages}, nil
}

// Update validates input and saves the profile of a business owned by
// ownerID. The slug is kept so existing links keep working.
func (s *BusinessService) Update(ctx context.Context, ownerID, businessID int64, in BusinessInput) (*models.Business, error) {
	b, err := owned(ctx, s.businesses, ownerID, businessID)
	if err != nil {
		return nil, err
	}
	in.normalize()
	if err := in.validate(); err != nil {
		return nil, err
	}
	in.apply(b)
	if err := s.businesses.Update(ctx, b); err != nil {
		return nil, err
	}
	s.logger.InfoContext(ctx, "business updated", "business_id", b.ID, "owner_id", ownerID)
	return b, nil
}

// SetActive activates or deactivates a business owned by ownerID. Inactive
// businesses are hidden from the public directory. A suspended business
// cannot be changed by its owner.
func (s *BusinessService) SetActive(ctx context.Context, ownerID, businessID int64, active bool) error {
	b, err := owned(ctx, s.businesses, ownerID, businessID)
	if err != nil {
		return err
	}
	if b.IsSuspended() {
		return ErrBusinessSuspended
	}
	status := models.BusinessInactive
	if active {
		status = models.BusinessActive
	}
	if err := s.businesses.SetStatus(ctx, b.ID, ownerID, status); err != nil {
		return err
	}
	s.logger.InfoContext(ctx, "business status changed", "business_id", b.ID, "status", status)
	return nil
}

// SetLogo stores the uploaded image as the logo of a business owned by
// ownerID, replacing any previous logo.
func (s *BusinessService) SetLogo(ctx context.Context, ownerID, businessID int64, r io.Reader) error {
	b, err := owned(ctx, s.businesses, ownerID, businessID)
	if err != nil {
		return err
	}
	saved, err := s.files.Save(r)
	if err != nil {
		return uploadError("logo", err)
	}
	if err := s.businesses.SetLogo(ctx, b.ID, ownerID, saved.Filename); err != nil {
		s.deleteFile(ctx, saved.Filename)
		return err
	}
	if b.LogoFilename != "" {
		s.deleteFile(ctx, b.LogoFilename)
	}
	return nil
}

// RemoveLogo removes the logo of a business owned by ownerID.
func (s *BusinessService) RemoveLogo(ctx context.Context, ownerID, businessID int64) error {
	b, err := owned(ctx, s.businesses, ownerID, businessID)
	if err != nil {
		return err
	}
	if b.LogoFilename == "" {
		return nil
	}
	if err := s.businesses.SetLogo(ctx, b.ID, ownerID, ""); err != nil {
		return err
	}
	s.deleteFile(ctx, b.LogoFilename)
	return nil
}

// AddImage stores an uploaded gallery image for a business owned by ownerID.
func (s *BusinessService) AddImage(ctx context.Context, ownerID, businessID int64, r io.Reader, caption string) (*models.BusinessImage, error) {
	b, err := owned(ctx, s.businesses, ownerID, businessID)
	if err != nil {
		return nil, err
	}
	caption = strings.TrimSpace(caption)
	if !validation.LengthBetween(caption, 0, 200) {
		return nil, &ValidationError{Fields: validation.Errors{"caption": "Keep the caption under 200 characters."}}
	}
	n, err := s.images.CountByBusiness(ctx, b.ID)
	if err != nil {
		return nil, err
	}
	if n >= MaxBusinessImages {
		return nil, &ValidationError{Fields: validation.Errors{
			"image": fmt.Sprintf("You can upload up to %d images. Delete one to add another.", MaxBusinessImages)}}
	}
	saved, err := s.files.Save(r)
	if err != nil {
		return nil, uploadError("image", err)
	}
	img := &models.BusinessImage{
		BusinessID: b.ID, Filename: saved.Filename, ContentType: saved.ContentType,
		SizeBytes: saved.Size, Width: saved.Width, Height: saved.Height, Caption: caption,
	}
	if err := s.images.Create(ctx, img); err != nil {
		s.deleteFile(ctx, saved.Filename)
		return nil, err
	}
	s.logger.InfoContext(ctx, "business image added", "business_id", b.ID, "image_id", img.ID)
	return img, nil
}

// DeleteImage removes a gallery image of a business owned by ownerID.
func (s *BusinessService) DeleteImage(ctx context.Context, ownerID, businessID, imageID int64) error {
	b, err := owned(ctx, s.businesses, ownerID, businessID)
	if err != nil {
		return err
	}
	filename, err := s.images.Delete(ctx, b.ID, imageID)
	if err != nil {
		return err
	}
	s.deleteFile(ctx, filename)
	return nil
}

// deleteFile removes a stored file. Failure only leaves an orphaned file,
// so it is logged rather than returned.
func (s *BusinessService) deleteFile(ctx context.Context, name string) {
	if err := s.files.Delete(name); err != nil {
		s.logger.WarnContext(ctx, "could not delete image file", "file", name, "err", err)
	}
}

// uploadError converts storage errors into validation errors on field.
func uploadError(field string, err error) error {
	var msg string
	switch {
	case errors.Is(err, storage.ErrEmptyFile):
		msg = "Choose an image to upload."
	case errors.Is(err, storage.ErrTooLarge):
		msg = "The image is too large."
	case errors.Is(err, storage.ErrUnsupportedImage):
		msg = "Upload a JPEG, PNG or WebP image."
	case errors.Is(err, storage.ErrImageDimensions):
		msg = fmt.Sprintf("Images must be at most %d×%d pixels.", storage.MaxImageSide, storage.MaxImageSide)
	default:
		return err
	}
	return &ValidationError{Fields: validation.Errors{field: msg}}
}
