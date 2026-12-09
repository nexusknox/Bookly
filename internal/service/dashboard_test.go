package service_test

import (
	"context"
	"testing"

	"github.com/nexusknox/bookly/internal/models"
	"github.com/nexusknox/bookly/internal/service"
	"github.com/nexusknox/bookly/internal/testutil"
)

func TestOwnerDashboardOnlyShowsOwnBusinesses(t *testing.T) {
	store := testutil.NewMemoryStore()
	biz := store.Businesses()
	biz.Add(models.Business{OwnerID: 1, Name: "Mine", Status: models.BusinessActive})
	biz.Add(models.Business{OwnerID: 2, Name: "Theirs", Status: models.BusinessActive})

	svc := service.NewDashboardService(store, biz)
	d, err := svc.ForOwner(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Businesses) != 1 || d.Businesses[0].Name != "Mine" {
		t.Errorf("unexpected businesses: %+v", d.Businesses)
	}
}

func TestAdminDashboardCounts(t *testing.T) {
	store := testutil.NewMemoryStore()
	ctx := context.Background()
	for i, role := range []models.Role{models.RoleCustomer, models.RoleCustomer, models.RoleBusinessOwner} {
		store.Create(ctx, &models.User{Email: string(rune('a'+i)) + "@x.io", Role: role})
	}
	biz := store.Businesses()
	biz.Add(models.Business{Status: models.BusinessActive})
	biz.Add(models.Business{Status: models.BusinessSuspended})

	d, err := service.NewDashboardService(store, biz).ForAdmin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if d.TotalUsers != 3 || d.Customers != 2 || d.BusinessOwners != 1 {
		t.Errorf("user counts wrong: %+v", d)
	}
	if d.TotalBusinesses != 2 || d.SuspendedBusinesses != 1 || d.ActiveBusinesses != 1 {
		t.Errorf("business counts wrong: %+v", d)
	}
	if len(d.RecentUsers) != 3 {
		t.Errorf("recent users = %d", len(d.RecentUsers))
	}
}
