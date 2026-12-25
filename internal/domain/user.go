package domain

import (
	"time"

	"github.com/google/uuid"
)

// User is a registered owner of job applications.
type User struct {
	ID           uuid.UUID
	Email        string
	PasswordHash string
	CreatedAt    time.Time
}

// RegisterInput is the data required to create a new user.
type RegisterInput struct {
	Email    string
	Password string
}

// LoginInput is the data required to authenticate an existing user.
type LoginInput struct {
	Email    string
	Password string
}
