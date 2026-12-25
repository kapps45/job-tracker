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
	List(ctx context.Context, userID uuid.UUID) ([]domain.Application, error)
	GetByID(ctx context.Context, userID, id uuid.UUID) (domain.Application, error)
	Update(ctx context.Context, userID, id uuid.UUID, in domain.UpdateApplicationInput) (domain.Application, error)
	Delete(ctx context.Context, userID, id uuid.UUID) error
}

// ApplicationRepository is the persistence contract the service depends on.
// Implementations must return domain.ErrNotFound when a row is missing or
// belongs to another user.
// It lives in the service layer so that the dependency points inwards:
// the infrastructure package (postgres) adapts to this contract, not vice versa.
type ApplicationRepository interface {
	Create(ctx context.Context, userID uuid.UUID, in domain.CreateApplicationInput) (domain.Application, error)
	List(ctx context.Context, userID uuid.UUID) ([]domain.Application, error)
	GetByID(ctx context.Context, userID, id uuid.UUID) (domain.Application, error)
	Update(ctx context.Context, userID, id uuid.UUID, in domain.UpdateApplicationInput) (domain.Application, error)
	Delete(ctx context.Context, userID, id uuid.UUID) error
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

func (s *applicationService) List(ctx context.Context, userID uuid.UUID) ([]domain.Application, error) {
	if err := validateID(userID); err != nil {
		return nil, err
	}
	return s.repo.List(ctx, userID)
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

	// A nil status (or any nil optional field) is carried over by the
	// repository via COALESCE, so the whole update is a single atomic
	// statement: no read-modify-write window and no lost concurrent updates.
	return s.repo.Update(ctx, userID, id, normalized)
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
	company, err := requiredField("company", in.Company)
	if err != nil {
		return domain.CreateApplicationInput{}, err
	}
	position, err := requiredField("position", in.Position)
	if err != nil {
		return domain.CreateApplicationInput{}, err
	}

	status := in.Status
	if status == "" {
		status = domain.StatusApplied
	}
	if !status.Valid() {
		return domain.CreateApplicationInput{}, invalidStatusError(status)
	}

	vacancyURL, err := normalizeVacancyURL(in.VacancyURL)
	if err != nil {
		return domain.CreateApplicationInput{}, err
	}
	if err := validateSalaries(in.SalaryMin, in.SalaryMax); err != nil {
		return domain.CreateApplicationInput{}, err
	}

	in.Company = company
	in.Position = position
	in.VacancyURL = vacancyURL
	in.Status = status
	return in, nil
}

func normalizeUpdate(in domain.UpdateApplicationInput) (domain.UpdateApplicationInput, error) {
	company, err := requiredField("company", in.Company)
	if err != nil {
		return domain.UpdateApplicationInput{}, err
	}
	position, err := requiredField("position", in.Position)
	if err != nil {
		return domain.UpdateApplicationInput{}, err
	}

	if in.Status != nil {
		status := domain.Status(strings.TrimSpace(string(*in.Status)))
		if status == "" {
			in.Status = nil
		} else if !status.Valid() {
			return domain.UpdateApplicationInput{}, invalidStatusError(status)
		} else {
			in.Status = &status
		}
	}

	vacancyURL, err := normalizeVacancyURL(in.VacancyURL)
	if err != nil {
		return domain.UpdateApplicationInput{}, err
	}
	if err := validateSalaries(in.SalaryMin, in.SalaryMax); err != nil {
		return domain.UpdateApplicationInput{}, err
	}

	in.Company = company
	in.Position = position
	in.VacancyURL = vacancyURL
	return in, nil
}

func requiredField(name, value string) (string, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "", fmt.Errorf("%w: %s is required", domain.ErrValidation, name)
	}
	return trimmed, nil
}

func invalidStatusError(status domain.Status) error {
	allowed := make([]string, 0, len(domain.Statuses()))
	for _, s := range domain.Statuses() {
		allowed = append(allowed, s.String())
	}
	return fmt.Errorf("%w: status %q is not supported, allowed values: %s",
		domain.ErrValidation, status, strings.Join(allowed, ", "))
}

func normalizeVacancyURL(raw *string) (*string, error) {
	if raw == nil {
		return nil, nil
	}

	trimmed := strings.TrimSpace(*raw)
	if trimmed == "" {
		return nil, nil
	}

	parsed, err := url.Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("%w: vacancy_url is not a valid URL", domain.ErrValidation)
	}
	if (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, fmt.Errorf("%w: vacancy_url must be an absolute http(s) URL", domain.ErrValidation)
	}

	return &trimmed, nil
}

func validateSalaries(min, max *int) error {
	if min != nil && *min < 0 {
		return fmt.Errorf("%w: salary_min must not be negative", domain.ErrValidation)
	}
	if max != nil && *max < 0 {
		return fmt.Errorf("%w: salary_max must not be negative", domain.ErrValidation)
	}
	if min != nil && max != nil && *min > *max {
		return fmt.Errorf("%w: salary_min must not be greater than salary_max", domain.ErrValidation)
	}
	return nil
}
