package domain

import (
	"time"

	"github.com/google/uuid"
)

// StageType is the kind of an interview stage.
type StageType string

const (
	StageTypeScreening StageType = "screening"
	StageTypeTechnical StageType = "technical"
	StageTypeFinal     StageType = "final"
	StageTypeOffer     StageType = "offer"
	StageTypeRejected  StageType = "rejected"
)

// Valid reports whether the stage type is supported.
func (t StageType) Valid() bool {
	switch t {
	case StageTypeScreening, StageTypeTechnical, StageTypeFinal, StageTypeOffer, StageTypeRejected:
		return true
	default:
		return false
	}
}

// String implements fmt.Stringer.
func (t StageType) String() string {
	return string(t)
}

// StageTypes returns all supported stage types.
func StageTypes() []StageType {
	return []StageType{
		StageTypeScreening,
		StageTypeTechnical,
		StageTypeFinal,
		StageTypeOffer,
		StageTypeRejected,
	}
}

// StatusForStageType maps a stage type to the application status it implies.
func StatusForStageType(t StageType) (Status, bool) {
	switch t {
	case StageTypeScreening:
		return StatusScreening, true
	case StageTypeTechnical:
		return StatusTechnical, true
	case StageTypeFinal:
		return StatusFinal, true
	case StageTypeOffer:
		return StatusOffer, true
	case StageTypeRejected:
		return StatusRejected, true
	default:
		return "", false
	}
}

// Stage is a single interview stage of an application.
type Stage struct {
	ID            uuid.UUID
	ApplicationID uuid.UUID
	StageType     StageType
	StageDate     time.Time
	Result        *string
	Notes         *string
	CreatedAt     time.Time
}

// CreateStageInput is the data required to store a new stage.
type CreateStageInput struct {
	StageType StageType
	StageDate time.Time
	Result    *string
	Notes     *string
}
