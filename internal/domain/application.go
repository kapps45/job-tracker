package domain

import (
	"time"

	"github.com/google/uuid"
)

// Status is the stage of an application in the hiring pipeline.
type Status string

const (
	StatusApplied   Status = "applied"
	StatusScreening Status = "screening"
	StatusTechnical Status = "technical"
	StatusFinal     Status = "final"
	StatusOffer     Status = "offer"
	StatusRejected  Status = "rejected"
)

// Valid reports whether the status is one of the supported pipeline stages.
func (s Status) Valid() bool {
	switch s {
	case StatusApplied, StatusScreening, StatusTechnical, StatusFinal, StatusOffer, StatusRejected:
		return true
	default:
		return false
	}
}

// String implements fmt.Stringer.
func (s Status) String() string {
	return string(s)
}

// Statuses returns all supported statuses. The slice is freshly allocated on
// every call, so callers can not mutate shared state.
func Statuses() []Status {
	return []Status{
		StatusApplied,
		StatusScreening,
		StatusTechnical,
		StatusFinal,
		StatusOffer,
		StatusRejected,
	}
}

// Application is a single job application.
type Application struct {
	ID         uuid.UUID
	UserID     uuid.UUID
	Company    string
	Position   string
	VacancyURL *string
	SalaryMin  *int
	SalaryMax  *int
	Status     Status
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// CreateApplicationInput is the data required to store a new application.
// An empty Status means the default status (applied).
type CreateApplicationInput struct {
	Company    string
	Position   string
	VacancyURL *string
	SalaryMin  *int
	SalaryMax  *int
	Status     Status
}

// UpdateApplicationInput replaces the mutable fields of an application.
// A nil Status keeps the current status unchanged.
type UpdateApplicationInput struct {
	Company    string
	Position   string
	VacancyURL *string
	SalaryMin  *int
	SalaryMax  *int
	Status     *Status
}
