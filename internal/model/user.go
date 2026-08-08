package model

import (
	"time"

	"github.com/google/uuid"
)

type Role string

const (
	RoleOperator   Role = "operator"
	RoleAdmin      Role = "admin"
	RoleSuperadmin Role = "superadmin"
)

type User struct {
	ID           uuid.UUID
	Username     string
	PasswordHash string
	Role         Role
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

type AuthenticatedUser struct {
	ID       uuid.UUID
	Username string
	Role     Role
}
