package service

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/kapps45/job-tracker/internal/domain"
)

type fakeApplicationRepo struct {
	lastStatus *domain.Status
	created    domain.CreateApplicationInput
}

func (f *fakeApplicationRepo) Create(_ context.Context, userID uuid.UUID, in domain.CreateApplicationInput) (domain.Application, error) {
	f.created = in
	return domain.Application{ID: uuid.New(), UserID: userID, Company: in.Company, Position: in.Position, Status: in.Status}, nil
}

func (f *fakeApplicationRepo) List(_ context.Context, _ uuid.UUID, status *domain.Status) ([]domain.Application, error) {
	f.lastStatus = status
	return nil, nil
}

func (f *fakeApplicationRepo) GetByID(context.Context, uuid.UUID, uuid.UUID) (domain.Application, error) {
	return domain.Application{}, nil
}

func (f *fakeApplicationRepo) Update(_ context.Context, userID, id uuid.UUID, in domain.UpdateApplicationInput) (domain.Application, error) {
	return domain.Application{ID: id, UserID: userID, Company: in.Company, Position: in.Position}, nil
}

func (f *fakeApplicationRepo) Delete(context.Context, uuid.UUID, uuid.UUID) error {
	return nil
}

func TestCreateValidationCollectsAllFields(t *testing.T) {
	svc := NewApplicationService(&fakeApplicationRepo{})
	badURL := "ftp://example.com"
	negMin, negMax := -1, -2

	_, err := svc.Create(context.Background(), uuid.New(), domain.CreateApplicationInput{
		Company:    "   ",
		Position:   "",
		VacancyURL: &badURL,
		SalaryMin:  &negMin,
		SalaryMax:  &negMax,
		Status:     "bogus",
	})

	var validationErr *domain.ValidationError
	if !errors.As(err, &validationErr) {
		t.Fatalf("expected ValidationError, got %v", err)
	}
	for _, field := range []string{"company", "position", "vacancy_url", "salary_min", "salary_max", "status"} {
		if validationErr.Fields[field] == "" {
			t.Errorf("missing error for field %q: %+v", field, validationErr.Fields)
		}
	}
}

func TestCreateDefaultsStatusToApplied(t *testing.T) {
	repo := &fakeApplicationRepo{}
	svc := NewApplicationService(repo)

	_, err := svc.Create(context.Background(), uuid.New(), domain.CreateApplicationInput{
		Company:  " Acme ",
		Position: " Go Dev ",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if repo.created.Status != domain.StatusApplied {
		t.Fatalf("status = %q, want applied", repo.created.Status)
	}
	if repo.created.Company != "Acme" || repo.created.Position != "Go Dev" {
		t.Fatalf("fields not trimmed: %+v", repo.created)
	}
}

func TestUpdateValidation(t *testing.T) {
	svc := NewApplicationService(&fakeApplicationRepo{})
	status := domain.Status("bogus")
	min, max := 100, 50

	_, err := svc.Update(context.Background(), uuid.New(), uuid.New(), domain.UpdateApplicationInput{
		Company:   "",
		Position:  "",
		Status:    &status,
		SalaryMin: &min,
		SalaryMax: &max,
	})

	var validationErr *domain.ValidationError
	if !errors.As(err, &validationErr) {
		t.Fatalf("expected ValidationError, got %v", err)
	}
	for _, field := range []string{"company", "position", "status", "salary_max"} {
		if validationErr.Fields[field] == "" {
			t.Errorf("missing error for field %q: %+v", field, validationErr.Fields)
		}
	}
}

func TestListRejectsUnknownStatus(t *testing.T) {
	svc := NewApplicationService(&fakeApplicationRepo{})
	status := domain.Status("bogus")

	_, err := svc.List(context.Background(), uuid.New(), &status)
	var validationErr *domain.ValidationError
	if !errors.As(err, &validationErr) {
		t.Fatalf("expected ValidationError, got %v", err)
	}
	if validationErr.Fields["status"] == "" {
		t.Fatalf("expected status field error, got %+v", validationErr.Fields)
	}
}

func TestListPassesValidStatusToRepository(t *testing.T) {
	repo := &fakeApplicationRepo{}
	svc := NewApplicationService(repo)
	status := domain.StatusTechnical

	if _, err := svc.List(context.Background(), uuid.New(), &status); err != nil {
		t.Fatalf("list: %v", err)
	}
	if repo.lastStatus == nil || *repo.lastStatus != domain.StatusTechnical {
		t.Fatalf("status not passed to repo: %v", repo.lastStatus)
	}
}
