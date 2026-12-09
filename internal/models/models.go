// Package models defines the domain types shared across the application.
package models

import (
	"errors"
	"time"
)

// Role is a user's primary role on the platform.
type Role string

const (
	RoleCustomer      Role = "customer"
	RoleBusinessOwner Role = "business_owner"
	RoleAdmin         Role = "admin"
)

// Valid reports whether r is a known role.
func (r Role) Valid() bool {
	switch r {
	case RoleCustomer, RoleBusinessOwner, RoleAdmin:
		return true
	}
	return false
}

// SelfRegisterable reports whether users may choose this role when signing up.
// Administrators are created only through the CLI.
func (r Role) SelfRegisterable() bool {
	return r == RoleCustomer || r == RoleBusinessOwner
}

// Label returns a human-readable role name.
func (r Role) Label() string {
	switch r {
	case RoleCustomer:
		return "Customer"
	case RoleBusinessOwner:
		return "Business owner"
	case RoleAdmin:
		return "Administrator"
	}
	return string(r)
}

// DashboardPath returns the landing page for users with this role.
func (r Role) DashboardPath() string {
	switch r {
	case RoleBusinessOwner:
		return "/dashboard/business"
	case RoleAdmin:
		return "/admin"
	default:
		return "/dashboard/customer"
	}
}

// UserStatus controls whether an account can sign in.
type UserStatus string

const (
	UserActive    UserStatus = "active"
	UserSuspended UserStatus = "suspended"
)

// User is a registered account.
type User struct {
	ID           int64
	Email        string
	FullName     string
	PasswordHash string
	Role         Role
	Status       UserStatus
	LastLoginAt  *time.Time
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// IsActive reports whether the user may sign in.
func (u *User) IsActive() bool { return u.Status == UserActive }

// Session is a server-side login session. The raw token lives only in the
// user's cookie; the database stores its SHA-256 hash.
type Session struct {
	ID        int64
	TokenHash []byte
	UserID    int64
	IPAddress string
	UserAgent string
	ExpiresAt time.Time
	CreatedAt time.Time
	UpdatedAt time.Time
}

// BusinessStatus controls a business's visibility.
type BusinessStatus string

const (
	BusinessActive    BusinessStatus = "active"
	BusinessInactive  BusinessStatus = "inactive"
	BusinessSuspended BusinessStatus = "suspended"
)

// Business is a service provider's profile.
type Business struct {
	ID          int64
	OwnerID     int64
	Name        string
	Slug        string
	Category    string
	Description string
	Email       string
	Phone       string
	Address     string
	City        string
	Country     string
	Timezone    string
	Status      BusinessStatus
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Common errors returned by repositories and services.
var (
	ErrNotFound       = errors.New("not found")
	ErrDuplicateEmail = errors.New("email already registered")
)
