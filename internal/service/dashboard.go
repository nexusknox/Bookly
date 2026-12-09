package service

import (
	"context"

	"github.com/nexusknox/bookly/internal/models"
)

// DashboardUserStore is the user data the dashboards read.
type DashboardUserStore interface {
	ListRecent(ctx context.Context, limit int) ([]models.User, error)
	CountByRole(ctx context.Context) (map[models.Role]int, error)
}

// DashboardBusinessStore is the business data the dashboards read.
type DashboardBusinessStore interface {
	ListByOwner(ctx context.Context, ownerID int64) ([]models.Business, error)
	CountByStatus(ctx context.Context) (map[models.BusinessStatus]int, error)
}

// DashboardService assembles the data shown on role dashboards.
type DashboardService struct {
	users      DashboardUserStore
	businesses DashboardBusinessStore
}

func NewDashboardService(users DashboardUserStore, businesses DashboardBusinessStore) *DashboardService {
	return &DashboardService{users: users, businesses: businesses}
}

// OwnerDashboard is shown to business owners.
type OwnerDashboard struct {
	Businesses []models.Business
}

// ForOwner returns dashboard data for a business owner. Only businesses owned
// by ownerID are included.
func (s *DashboardService) ForOwner(ctx context.Context, ownerID int64) (*OwnerDashboard, error) {
	list, err := s.businesses.ListByOwner(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	return &OwnerDashboard{Businesses: list}, nil
}

// AdminDashboard is shown to administrators.
type AdminDashboard struct {
	TotalUsers         int
	UsersByRole        map[models.Role]int
	TotalBusinesses    int
	BusinessesByStatus map[models.BusinessStatus]int
	RecentUsers        []models.User
}

// ForAdmin returns platform-wide counts and recent registrations.
func (s *DashboardService) ForAdmin(ctx context.Context) (*AdminDashboard, error) {
	byRole, err := s.users.CountByRole(ctx)
	if err != nil {
		return nil, err
	}
	byStatus, err := s.businesses.CountByStatus(ctx)
	if err != nil {
		return nil, err
	}
	recent, err := s.users.ListRecent(ctx, 10)
	if err != nil {
		return nil, err
	}
	d := &AdminDashboard{UsersByRole: byRole, BusinessesByStatus: byStatus, RecentUsers: recent}
	for _, n := range byRole {
		d.TotalUsers += n
	}
	for _, n := range byStatus {
		d.TotalBusinesses += n
	}
	return d, nil
}
