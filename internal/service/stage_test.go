package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kapps45/job-tracker/internal/domain"
)

func TestValidateStatusTransitionAllPairs(t *testing.T) {
	// The expected transition matrix. True means the transition is allowed.
	allowed := map[domain.Status][]domain.Status{
		domain.StatusApplied:   {domain.StatusScreening, domain.StatusTechnical, domain.StatusFinal, domain.StatusOffer, domain.StatusRejected},
		domain.StatusScreening: {domain.StatusTechnical, domain.StatusFinal, domain.StatusOffer, domain.StatusRejected},
		domain.StatusTechnical: {domain.StatusFinal, domain.StatusOffer, domain.StatusRejected},
		domain.StatusFinal:     {domain.StatusOffer, domain.StatusRejected},
		domain.StatusOffer:     {},
		domain.StatusRejected:  {},
	}

	for _, from := range domain.Statuses() {
		for _, to := range domain.Statuses() {
			expectOK := containsStatus(allowed[from], to)
			err := ValidateStatusTransition(from, to)

			if expectOK {
				if err != nil {
					t.Errorf("%s -> %s: expected allowed, got %v", from, to, err)
				}
				continue
			}

			var validationErr *domain.ValidationError
			if !errors.As(err, &validationErr) {
				t.Errorf("%s -> %s: expected ValidationError, got %v", from, to, err)
				continue
			}
			if validationErr.Fields["status"] == "" {
				t.Errorf("%s -> %s: expected status field error, got %+v", from, to, validationErr.Fields)
			}
		}
	}
}

func TestValidateStatusTransitionRejectsUnknownStatuses(t *testing.T) {
	for _, tc := range []struct{ from, to domain.Status }{
		{"bogus", domain.StatusScreening},
		{domain.StatusApplied, "bogus"},
		{"bogus", "bogus"},
	} {
		err := ValidateStatusTransition(tc.from, tc.to)
		var validationErr *domain.ValidationError
		if !errors.As(err, &validationErr) {
			t.Errorf("%q -> %q: expected ValidationError, got %v", tc.from, tc.to, err)
		}
	}
}

func containsStatus(list []domain.Status, s domain.Status) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}

type fakeStageRepo struct {
	app        domain.Application
	appErr     error
	stages     []domain.Stage
	listErr    error
	createErr  error
	lastInput  domain.CreateStageInput
	newStatus  domain.Status
	createCnt  int
	updateCnt  int
	txAwareApp uuid.UUID
}

func (f *fakeStageRepo) WithinTx(ctx context.Context, fn func(tx StageTx) error) error {
	return fn(&fakeStageTx{repo: f, ctx: ctx})
}

func (f *fakeStageRepo) ListByApplication(_ context.Context, _, _ uuid.UUID) ([]domain.Stage, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.stages, nil
}

type fakeStageTx struct {
	repo *fakeStageRepo
	ctx  context.Context
}

func (t *fakeStageTx) GetApplicationForUpdate(_ context.Context, _, _ uuid.UUID) (domain.Application, error) {
	if t.repo.appErr != nil {
		return domain.Application{}, t.repo.appErr
	}
	return t.repo.app, nil
}

func (t *fakeStageTx) CreateStage(_ context.Context, applicationID uuid.UUID, in domain.CreateStageInput) (domain.Stage, error) {
	if t.repo.createErr != nil {
		return domain.Stage{}, t.repo.createErr
	}
	t.repo.createCnt++
	t.repo.lastInput = in
	return domain.Stage{
		ID:            uuid.New(),
		ApplicationID: applicationID,
		StageType:     in.StageType,
		StageDate:     in.StageDate,
		Result:        in.Result,
		Notes:         in.Notes,
		CreatedAt:     time.Now(),
	}, nil
}

func (t *fakeStageTx) UpdateApplicationStatus(_ context.Context, _ uuid.UUID, status domain.Status) (domain.Application, error) {
	t.repo.updateCnt++
	t.repo.newStatus = status
	return domain.Application{Status: status}, nil
}

func validStageInput(stageType domain.StageType) domain.CreateStageInput {
	return domain.CreateStageInput{
		StageType: stageType,
		StageDate: time.Date(2026, 1, 2, 15, 4, 5, 0, time.UTC),
	}
}

func TestStageServiceCreateUpdatesApplicationStatus(t *testing.T) {
	repo := &fakeStageRepo{app: domain.Application{ID: uuid.New(), Status: domain.StatusApplied}}
	svc := NewStageService(repo)

	stage, err := svc.Create(context.Background(), uuid.New(), repo.app.ID, validStageInput(domain.StageTypeScreening))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if stage.StageType != domain.StageTypeScreening {
		t.Fatalf("stage type = %q", stage.StageType)
	}
	if repo.createCnt != 1 || repo.updateCnt != 1 {
		t.Fatalf("createCnt=%d updateCnt=%d, want 1/1", repo.createCnt, repo.updateCnt)
	}
	if repo.newStatus != domain.StatusScreening {
		t.Fatalf("updated status = %q, want screening", repo.newStatus)
	}
}

func TestStageServiceCreateRejectedFromAnyActiveStatus(t *testing.T) {
	for _, from := range []domain.Status{
		domain.StatusApplied,
		domain.StatusScreening,
		domain.StatusTechnical,
		domain.StatusFinal,
	} {
		t.Run(string(from), func(t *testing.T) {
			repo := &fakeStageRepo{app: domain.Application{ID: uuid.New(), Status: from}}
			svc := NewStageService(repo)

			if _, err := svc.Create(context.Background(), uuid.New(), repo.app.ID, validStageInput(domain.StageTypeRejected)); err != nil {
				t.Fatalf("rejected from %s: %v", from, err)
			}
			if repo.newStatus != domain.StatusRejected {
				t.Fatalf("updated status = %q, want rejected", repo.newStatus)
			}
		})
	}
}

func TestStageServiceCreateRejectsInvalidTransitions(t *testing.T) {
	cases := []struct {
		name string
		from domain.Status
		to   domain.StageType
	}{
		{name: "offer to rejected", from: domain.StatusOffer, to: domain.StageTypeRejected},
		{name: "offer to offer", from: domain.StatusOffer, to: domain.StageTypeOffer},
		{name: "rejected to offer", from: domain.StatusRejected, to: domain.StageTypeOffer},
		{name: "rejected to rejected", from: domain.StatusRejected, to: domain.StageTypeRejected},
		{name: "technical to screening", from: domain.StatusTechnical, to: domain.StageTypeScreening},
		{name: "technical to technical", from: domain.StatusTechnical, to: domain.StageTypeTechnical},
		{name: "final to technical", from: domain.StatusFinal, to: domain.StageTypeTechnical},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeStageRepo{app: domain.Application{ID: uuid.New(), Status: tc.from}}
			svc := NewStageService(repo)

			_, err := svc.Create(context.Background(), uuid.New(), repo.app.ID, validStageInput(tc.to))

			var validationErr *domain.ValidationError
			if !errors.As(err, &validationErr) {
				t.Fatalf("expected ValidationError, got %v", err)
			}
			if validationErr.Fields["status"] == "" {
				t.Fatalf("expected status field error, got %+v", validationErr.Fields)
			}
			if repo.createCnt != 0 || repo.updateCnt != 0 {
				t.Fatalf("no writes expected on invalid transition: createCnt=%d updateCnt=%d", repo.createCnt, repo.updateCnt)
			}
		})
	}
}

func TestStageServiceCreateNotFound(t *testing.T) {
	repo := &fakeStageRepo{appErr: domain.ErrNotFound}
	svc := NewStageService(repo)

	_, err := svc.Create(context.Background(), uuid.New(), uuid.New(), validStageInput(domain.StageTypeScreening))
	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	if repo.createCnt != 0 || repo.updateCnt != 0 {
		t.Fatalf("no writes expected when application is missing")
	}
}

func TestStageServiceCreateValidation(t *testing.T) {
	repo := &fakeStageRepo{app: domain.Application{ID: uuid.New(), Status: domain.StatusApplied}}
	svc := NewStageService(repo)

	in := domain.CreateStageInput{StageType: "bogus"}
	_, err := svc.Create(context.Background(), uuid.New(), repo.app.ID, in)

	var validationErr *domain.ValidationError
	if !errors.As(err, &validationErr) {
		t.Fatalf("expected ValidationError, got %v", err)
	}
	if validationErr.Fields["stage_type"] == "" || validationErr.Fields["stage_date"] == "" {
		t.Fatalf("expected stage_type and stage_date errors, got %+v", validationErr.Fields)
	}
	if repo.createCnt != 0 || repo.updateCnt != 0 {
		t.Fatalf("no writes expected on validation failure")
	}
}

func TestStageServiceCreateNormalizesOptionalFields(t *testing.T) {
	repo := &fakeStageRepo{app: domain.Application{ID: uuid.New(), Status: domain.StatusScreening}}
	svc := NewStageService(repo)

	in := validStageInput(domain.StageTypeTechnical)
	empty, notes := "   ", " good talk "
	in.Result = &empty
	in.Notes = &notes

	if _, err := svc.Create(context.Background(), uuid.New(), repo.app.ID, in); err != nil {
		t.Fatalf("create: %v", err)
	}
	if repo.lastInput.Result != nil {
		t.Fatalf("empty result should become nil, got %q", *repo.lastInput.Result)
	}
	if repo.lastInput.Notes == nil || *repo.lastInput.Notes != "good talk" {
		t.Fatalf("notes = %v", repo.lastInput.Notes)
	}
}

func TestStageServiceList(t *testing.T) {
	repo := &fakeStageRepo{stages: []domain.Stage{{ID: uuid.New()}}}
	svc := NewStageService(repo)

	stages, err := svc.List(context.Background(), uuid.New(), uuid.New())
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(stages) != 1 {
		t.Fatalf("stages = %d, want 1", len(stages))
	}
}
