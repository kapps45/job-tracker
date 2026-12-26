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
	existing   domain.Application
	updated    bool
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

func (f *fakeApplicationRepo) Delete(context.Context, uuid.UUID, uuid.UUID) error {
	return nil
}

func (f *fakeApplicationRepo) WithinTx(_ context.Context, fn func(tx ApplicationTx) error) error {
	return fn(&fakeApplicationTx{repo: f})
}

type fakeApplicationTx struct {
	repo *fakeApplicationRepo
}

func (t *fakeApplicationTx) GetApplicationForUpdate(context.Context, uuid.UUID, uuid.UUID) (domain.Application, error) {
	return t.repo.existing, nil
}

func (t *fakeApplicationTx) UpdateApplication(_ context.Context, userID, id uuid.UUID, in domain.UpdateApplicationInput) (domain.Application, error) {
	t.repo.updated = true
	app := t.repo.existing
	app.ID = id
	app.UserID = userID
	app.Company = in.Company
	app.Position = in.Position
	if in.Status != nil {
		app.Status = *in.Status
	}
	return app, nil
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

func TestUpdateRejectsStatusRollback(t *testing.T) {
	repo := &fakeApplicationRepo{existing: domain.Application{ID: uuid.New(), Status: domain.StatusTechnical}}
	svc := NewApplicationService(repo)
	status := domain.StatusScreening

	_, err := svc.Update(context.Background(), uuid.New(), repo.existing.ID, domain.UpdateApplicationInput{
		Company:  "Acme",
		Position: "Go Dev",
		Status:   &status,
	})

	var validationErr *domain.ValidationError
	if !errors.As(err, &validationErr) {
		t.Fatalf("expected ValidationError, got %v", err)
	}
	if validationErr.Fields["status"] == "" {
		t.Fatalf("expected status field error, got %+v", validationErr.Fields)
	}
	if repo.updated {
		t.Fatal("update must not be written on invalid transition")
	}
}

func TestUpdateAllowsForwardStatusTransition(t *testing.T) {
	repo := &fakeApplicationRepo{existing: domain.Application{ID: uuid.New(), Status: domain.StatusApplied}}
	svc := NewApplicationService(repo)
	status := domain.StatusTechnical

	app, err := svc.Update(context.Background(), uuid.New(), repo.existing.ID, domain.UpdateApplicationInput{
		Company:  "Acme",
		Position: "Go Dev",
		Status:   &status,
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if !repo.updated || app.Status != domain.StatusTechnical {
		t.Fatalf("update not applied: updated=%v status=%q", repo.updated, app.Status)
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
