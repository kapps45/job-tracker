package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/kapps45/job-tracker/internal/domain"
)

// StageService manages interview stages and keeps the application status in
// sync with them.
type StageService interface {
	Create(ctx context.Context, userID, applicationID uuid.UUID, in domain.CreateStageInput) (domain.Stage, error)
	List(ctx context.Context, userID, applicationID uuid.UUID) ([]domain.Stage, error)
}

// StageTx is the transactional port the service uses to read and lock an
// application, insert a stage and move the application status atomically.
type StageTx interface {
	GetApplicationForUpdate(ctx context.Context, userID, applicationID uuid.UUID) (domain.Application, error)
	CreateStage(ctx context.Context, applicationID uuid.UUID, in domain.CreateStageInput) (domain.Stage, error)
	UpdateApplicationStatus(ctx context.Context, applicationID uuid.UUID, status domain.Status) (domain.Application, error)
}

// StageRepository is the persistence contract for stages. WithinTx runs fn
// inside a single database transaction, rolling back on any error.
type StageRepository interface {
	WithinTx(ctx context.Context, fn func(tx StageTx) error) error
	ListByApplication(ctx context.Context, userID, applicationID uuid.UUID) ([]domain.Stage, error)
}

type stageService struct {
	repo StageRepository
}

// NewStageService builds the stage service on top of the given repository.
func NewStageService(repo StageRepository) StageService {
	return &stageService{repo: repo}
}

func (s *stageService) Create(ctx context.Context, userID, applicationID uuid.UUID, in domain.CreateStageInput) (domain.Stage, error) {
	if err := validateID(userID); err != nil {
		return domain.Stage{}, err
	}
	if err := validateID(applicationID); err != nil {
		return domain.Stage{}, err
	}

	normalized, err := normalizeStageCreate(in)
	if err != nil {
		return domain.Stage{}, err
	}

	newStatus, ok := domain.StatusForStageType(normalized.StageType)
	if !ok {
		return domain.Stage{}, &domain.ValidationError{Fields: map[string]string{
			"stage_type": stageTypeFieldMessage(),
		}}
	}

	var created domain.Stage
	err = s.repo.WithinTx(ctx, func(tx StageTx) error {
		app, err := tx.GetApplicationForUpdate(ctx, userID, applicationID)
		if err != nil {
			return err
		}

		if err := ValidateStatusTransition(app.Status, newStatus); err != nil {
			return err
		}

		stage, err := tx.CreateStage(ctx, applicationID, normalized)
		if err != nil {
			return err
		}

		if _, err := tx.UpdateApplicationStatus(ctx, applicationID, newStatus); err != nil {
			return err
		}

		created = stage
		return nil
	})
	if err != nil {
		return domain.Stage{}, err
	}

	return created, nil
}

func (s *stageService) List(ctx context.Context, userID, applicationID uuid.UUID) ([]domain.Stage, error) {
	if err := validateID(userID); err != nil {
		return nil, err
	}
	if err := validateID(applicationID); err != nil {
		return nil, err
	}
	return s.repo.ListByApplication(ctx, userID, applicationID)
}

// ValidateStatusTransition enforces the forward-only status funnel:
// applied -> screening -> technical -> final -> offer.
// rejected may be set from any status except offer and rejected; offer and
// rejected are terminal.
func ValidateStatusTransition(from, to domain.Status) error {
	if !from.Valid() || !to.Valid() {
		return &domain.ValidationError{Fields: map[string]string{
			"status": statusFieldMessage(),
		}}
	}

	if from == to {
		return invalidTransition(from, to)
	}

	if from == domain.StatusOffer || from == domain.StatusRejected {
		return invalidTransition(from, to)
	}

	if to == domain.StatusRejected {
		return nil
	}

	if statusRank(to) <= statusRank(from) {
		return invalidTransition(from, to)
	}

	return nil
}

func statusRank(s domain.Status) int {
	switch s {
	case domain.StatusApplied:
		return 1
	case domain.StatusScreening:
		return 2
	case domain.StatusTechnical:
		return 3
	case domain.StatusFinal:
		return 4
	case domain.StatusOffer:
		return 5
	default:
		return 0
	}
}

func invalidTransition(from, to domain.Status) error {
	return &domain.ValidationError{Fields: map[string]string{
		"status": fmt.Sprintf("cannot transition from %s to %s", from, to),
	}}
}

func normalizeStageCreate(in domain.CreateStageInput) (domain.CreateStageInput, error) {
	fields := make(map[string]string)

	stageType := domain.StageType(strings.TrimSpace(string(in.StageType)))
	if stageType == "" {
		fields["stage_type"] = "is required"
	} else if !stageType.Valid() {
		fields["stage_type"] = stageTypeFieldMessage()
	}

	if in.StageDate.IsZero() {
		fields["stage_date"] = "is required"
	}

	if len(fields) > 0 {
		return domain.CreateStageInput{}, &domain.ValidationError{Fields: fields}
	}

	in.StageType = stageType
	in.Result = normalizeOptionalText(in.Result)
	in.Notes = normalizeOptionalText(in.Notes)
	return in, nil
}

func normalizeOptionalText(raw *string) *string {
	if raw == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*raw)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}

func stageTypeFieldMessage() string {
	allowed := make([]string, 0, len(domain.StageTypes()))
	for _, t := range domain.StageTypes() {
		allowed = append(allowed, t.String())
	}
	return "must be one of: " + strings.Join(allowed, ", ")
}
