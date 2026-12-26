package service

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/google/uuid"

	"github.com/kapps45/job-tracker/internal/domain"
)

// ApplicationService holds the business rules of the tracker. Every operation
// is scoped to the owner user id.
type ApplicationService interface {
	Create(ctx context.Context, userID uuid.UUID, in domain.CreateApplicationInput) (domain.Application, error)
	List(ctx context.Context, userID uuid.UUID, status *domain.Status) ([]domain.Application, error)
	GetByID(ctx context.Context, userID, id uuid.UUID) (domain.Application, error)
	Update(ctx context.Context, userID, id uuid.UUID, in domain.UpdateApplicationInput) (domain.Application, error)
	Delete(ctx context.Context, userID, id uuid.UUID) error
}

// ApplicationTx is the transactional port used to lock an application row,
// validate the status transition and apply the update atomically.
type ApplicationTx interface {
	GetApplicationForUpdate(ctx context.Context, userID, id uuid.UUID) (domain.Application, error)
	UpdateApplication(ctx context.Context, userID, id uuid.UUID, in domain.UpdateApplicationInput) (domain.Application, error)
}

// ApplicationRepository is the persistence contract the service depends on.
// Implementations must return domain.ErrNotFound when a row is missing or
// belongs to another user.
// It lives in the service layer so that the dependency points inwards:
// the infrastructure package (postgres) adapts to this contract, not vice versa.
type ApplicationRepository interface {
	Create(ctx context.Context, userID uuid.UUID, in domain.CreateApplicationInput) (domain.Application, error)
	List(ctx context.Context, userID uuid.UUID, status *domain.Status) ([]domain.Application, error)
	GetByID(ctx context.Context, userID, id uuid.UUID) (domain.Application, error)
	Delete(ctx context.Context, userID, id uuid.UUID) error
	// WithinTx runs fn inside a single transaction, rolling back on any error.
	WithinTx(ctx context.Context, fn func(tx ApplicationTx) error) error
}

type applicationService struct {
	repo ApplicationRepository
}

// NewApplicationService builds a service on top of the given repository.
func NewApplicationService(repo ApplicationRepository) ApplicationService {
	return &applicationService{repo: repo}
}

func (s *applicationService) Create(ctx context.Context, userID uuid.UUID, in domain.CreateApplicationInput) (domain.Application, error) {
	if err := validateID(userID); err != nil {
		return domain.Application{}, err
	}
	normalized, err := normalizeCreate(in)
	if err != nil {
		return domain.Application{}, err
	}
	return s.repo.Create(ctx, userID, normalized)
}

func (s *applicationService) List(ctx context.Context, userID uuid.UUID, status *domain.Status) ([]domain.Application, error) {
	if err := validateID(userID); err != nil {
		return nil, err
	}
	if status != nil {
		normalized := domain.Status(strings.TrimSpace(string(*status)))
		if !normalized.Valid() {
			return nil, &domain.ValidationError{Fields: map[string]string{
				"status": statusFieldMessage(),
			}}
		}
		status = &normalized
	}
	return s.repo.List(ctx, userID, status)
}

func (s *applicationService) GetByID(ctx context.Context, userID, id uuid.UUID) (domain.Application, error) {
	if err := validateID(userID); err != nil {
		return domain.Application{}, err
	}
	if err := validateID(id); err != nil {
		return domain.Application{}, err
	}
	return s.repo.GetByID(ctx, userID, id)
}

func (s *applicationService) Update(ctx context.Context, userID, id uuid.UUID, in domain.UpdateApplicationInput) (domain.Application, error) {
	if err := validateID(userID); err != nil {
		return domain.Application{}, err
	}
	if err := validateID(id); err != nil {
		return domain.Application{}, err
	}

	normalized, err := normalizeUpdate(in)
	if err != nil {
		return domain.Application{}, err
	}

	// The row is locked with SELECT ... FOR UPDATE inside a transaction, so the
	// status transition check and the write can not race with a concurrent
	// stage insert or another status update. A nil status keeps the current
	// one and skips the transition check.
	var updated domain.Application
	err = s.repo.WithinTx(ctx, func(tx ApplicationTx) error {
		current, err := tx.GetApplicationForUpdate(ctx, userID, id)
		if err != nil {
			return err
		}

		if normalized.Status != nil {
			if err := ValidateStatusTransition(current.Status, *normalized.Status); err != nil {
				return err
			}
		}

		updated, err = tx.UpdateApplication(ctx, userID, id, normalized)
		return err
	})
	if err != nil {
		return domain.Application{}, err
	}

	return updated, nil
}

func (s *applicationService) Delete(ctx context.Context, userID, id uuid.UUID) error {
	if err := validateID(userID); err != nil {
		return err
	}
	if err := validateID(id); err != nil {
		return err
	}
	return s.repo.Delete(ctx, userID, id)
}

func validateID(id uuid.UUID) error {
	if id == uuid.Nil {
		return fmt.Errorf("%w: id is required", domain.ErrValidation)
	}
	return nil
}

func normalizeCreate(in domain.CreateApplicationInput) (domain.CreateApplicationInput, error) {
	fields := make(map[string]string)

	company := strings.TrimSpace(in.Company)
	if company == "" {
		fields["company"] = "is required"
	}
	position := strings.TrimSpace(in.Position)
	if position == "" {
		fields["position"] = "is required"
	}

	status := domain.Status(strings.TrimSpace(string(in.Status)))
	if status == "" {
		status = domain.StatusApplied
	}
	if !status.Valid() {
		fields["status"] = statusFieldMessage()
	}

	vacancyURL := normalizeVacancyURL(in.VacancyURL, fields)
	validateSalaries(in.SalaryMin, in.SalaryMax, fields)

	if len(fields) > 0 {
		return domain.CreateApplicationInput{}, &domain.ValidationError{Fields: fields}
	}

	in.Company = company
	in.Position = position
	in.VacancyURL = vacancyURL
	in.Status = status
	return in, nil
}

func normalizeUpdate(in domain.UpdateApplicationInput) (domain.UpdateApplicationInput, error) {
	fields := make(map[string]string)

	company := strings.TrimSpace(in.Company)
	if company == "" {
		fields["company"] = "is required"
	}
	position := strings.TrimSpace(in.Position)
	if position == "" {
		fields["position"] = "is required"
	}

	if in.Status != nil {
		status := domain.Status(strings.TrimSpace(string(*in.Status)))
		if status == "" {
			in.Status = nil
		} else if !status.Valid() {
			fields["status"] = statusFieldMessage()
		} else {
			in.Status = &status
		}
	}

	vacancyURL := normalizeVacancyURL(in.VacancyURL, fields)
	validateSalaries(in.SalaryMin, in.SalaryMax, fields)

	if len(fields) > 0 {
		return domain.UpdateApplicationInput{}, &domain.ValidationError{Fields: fields}
	}

	in.Company = company
	in.Position = position
	in.VacancyURL = vacancyURL
	return in, nil
}

func statusFieldMessage() string {
	allowed := make([]string, 0, len(domain.Statuses()))
	for _, s := range domain.Statuses() {
		allowed = append(allowed, s.String())
	}
	return "must be one of: " + strings.Join(allowed, ", ")
}

func normalizeVacancyURL(raw *string, fields map[string]string) *string {
	if raw == nil {
		return nil
	}

	trimmed := strings.TrimSpace(*raw)
	if trimmed == "" {
		return nil
	}

	parsed, err := url.Parse(trimmed)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		fields["vacancy_url"] = "must be an absolute http(s) URL"
		return nil
	}

	return &trimmed
}

func validateSalaries(min, max *int, fields map[string]string) {
	if min != nil && *min < 0 {
		fields["salary_min"] = "must not be negative"
	}
	if max != nil && *max < 0 {
		fields["salary_max"] = "must not be negative"
	}
	if min != nil && max != nil && *min > *max {
		fields["salary_max"] = "must be greater than or equal to salary_min"
	}
}
