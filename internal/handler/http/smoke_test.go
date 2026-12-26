package httphandler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/kapps45/job-tracker/internal/domain"
	"github.com/kapps45/job-tracker/internal/service"
)

const testJWTSecret = "test-secret"

type fakeService struct {
	mu   sync.RWMutex
	apps map[uuid.UUID]domain.Application
	fail error
}

func (f *fakeService) setFail(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail = err
}

func (f *fakeService) getFail() error {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.fail
}

func (f *fakeService) Create(_ context.Context, userID uuid.UUID, in domain.CreateApplicationInput) (domain.Application, error) {
	if err := f.getFail(); err != nil {
		return domain.Application{}, err
	}
	fields := map[string]string{}
	if strings.TrimSpace(in.Company) == "" {
		fields["company"] = "is required"
	}
	if strings.TrimSpace(in.Position) == "" {
		fields["position"] = "is required"
	}
	if len(fields) > 0 {
		return domain.Application{}, &domain.ValidationError{Fields: fields}
	}

	status := in.Status
	if status == "" {
		status = domain.StatusApplied
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	app := domain.Application{ID: uuid.New(), UserID: userID, Company: in.Company, Position: in.Position, Status: status}
	f.apps[app.ID] = app
	return app, nil
}

func (f *fakeService) List(_ context.Context, userID uuid.UUID, status *domain.Status) ([]domain.Application, error) {
	if err := f.getFail(); err != nil {
		return nil, err
	}
	if status != nil && !status.Valid() {
		return nil, &domain.ValidationError{Fields: map[string]string{"status": "must be one of: applied, screening, technical, final, offer, rejected"}}
	}

	f.mu.RLock()
	defer f.mu.RUnlock()
	out := make([]domain.Application, 0, len(f.apps))
	for _, a := range f.apps {
		if a.UserID == userID && (status == nil || a.Status == *status) {
			out = append(out, a)
		}
	}
	return out, nil
}

func (f *fakeService) GetByID(_ context.Context, userID, id uuid.UUID) (domain.Application, error) {
	if err := f.getFail(); err != nil {
		return domain.Application{}, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()
	app, ok := f.apps[id]
	if !ok || app.UserID != userID {
		return domain.Application{}, domain.ErrNotFound
	}
	return app, nil
}

func (f *fakeService) Update(_ context.Context, userID, id uuid.UUID, in domain.UpdateApplicationInput) (domain.Application, error) {
	if err := f.getFail(); err != nil {
		return domain.Application{}, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	app, ok := f.apps[id]
	if !ok || app.UserID != userID {
		return domain.Application{}, domain.ErrNotFound
	}
	app.Company, app.Position = in.Company, in.Position
	if in.Status != nil {
		if err := service.ValidateStatusTransition(app.Status, *in.Status); err != nil {
			return domain.Application{}, err
		}
		app.Status = *in.Status
	}
	f.apps[id] = app
	return app, nil
}

func (f *fakeService) Delete(_ context.Context, userID, id uuid.UUID) error {
	if err := f.getFail(); err != nil {
		return err
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	app, ok := f.apps[id]
	if !ok || app.UserID != userID {
		return domain.ErrNotFound
	}
	delete(f.apps, id)
	return nil
}

func (f *fakeService) onlyID(t *testing.T) string {
	t.Helper()
	f.mu.RLock()
	defer f.mu.RUnlock()
	for k := range f.apps {
		return k.String()
	}
	t.Fatal("no applications stored")
	return ""
}

type fakeAuthService struct {
	mu    sync.Mutex
	users map[string]domain.User
	token string
}

func newFakeAuthService() *fakeAuthService {
	return &fakeAuthService{users: map[string]domain.User{}, token: "issued-token"}
}

func (f *fakeAuthService) Register(_ context.Context, in domain.RegisterInput) (domain.User, error) {
	if err := validateFakeCredentials(in.Email, in.Password); err != nil {
		return domain.User{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, exists := f.users[in.Email]; exists {
		return domain.User{}, domain.ErrConflict
	}
	user := domain.User{ID: uuid.New(), Email: in.Email}
	f.users[in.Email] = user
	return user, nil
}

func (f *fakeAuthService) Login(_ context.Context, in domain.LoginInput) (string, error) {
	if err := validateFakeCredentials(in.Email, in.Password); err != nil {
		return "", err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	user, exists := f.users[in.Email]
	if !exists || in.Password != "password" {
		return "", domain.ErrUnauthorized
	}
	return f.token + ":" + user.ID.String(), nil
}

func validateFakeCredentials(email, password string) error {
	fields := map[string]string{}
	if strings.TrimSpace(email) == "" {
		fields["email"] = "is required"
	} else if !strings.Contains(email, "@") {
		fields["email"] = "must be a valid email address"
	}
	if len(password) < 8 {
		fields["password"] = "must be at least 8 characters"
	}
	if len(fields) > 0 {
		return &domain.ValidationError{Fields: fields}
	}
	return nil
}

type fakeStageService struct {
	apps   *fakeService
	mu     sync.Mutex
	stages map[uuid.UUID][]domain.Stage
	fail   error
}

func newFakeStageService(apps *fakeService) *fakeStageService {
	return &fakeStageService{apps: apps, stages: map[uuid.UUID][]domain.Stage{}}
}

func (f *fakeStageService) Create(_ context.Context, userID, applicationID uuid.UUID, in domain.CreateStageInput) (domain.Stage, error) {
	if f.fail != nil {
		return domain.Stage{}, f.fail
	}
	if !in.StageType.Valid() {
		return domain.Stage{}, &domain.ValidationError{Fields: map[string]string{"stage_type": "must be one of: screening, technical, final, offer, rejected"}}
	}
	if in.StageDate.IsZero() {
		return domain.Stage{}, &domain.ValidationError{Fields: map[string]string{"stage_date": "is required"}}
	}
	newStatus, ok := domain.StatusForStageType(in.StageType)
	if !ok {
		return domain.Stage{}, &domain.ValidationError{Fields: map[string]string{"stage_type": "invalid"}}
	}

	f.apps.mu.Lock()
	defer f.apps.mu.Unlock()
	app, ok := f.apps.apps[applicationID]
	if !ok || app.UserID != userID {
		return domain.Stage{}, domain.ErrNotFound
	}
	if err := service.ValidateStatusTransition(app.Status, newStatus); err != nil {
		return domain.Stage{}, err
	}

	stage := domain.Stage{
		ID:            uuid.New(),
		ApplicationID: applicationID,
		StageType:     in.StageType,
		StageDate:     in.StageDate,
		Result:        in.Result,
		Notes:         in.Notes,
	}
	f.mu.Lock()
	f.stages[applicationID] = append(f.stages[applicationID], stage)
	f.mu.Unlock()

	app.Status = newStatus
	f.apps.apps[applicationID] = app
	return stage, nil
}

func (f *fakeStageService) List(_ context.Context, userID, applicationID uuid.UUID) ([]domain.Stage, error) {
	if f.fail != nil {
		return nil, f.fail
	}
	f.apps.mu.RLock()
	app, ok := f.apps.apps[applicationID]
	f.apps.mu.RUnlock()
	if !ok || app.UserID != userID {
		return nil, domain.ErrNotFound
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	out := append([]domain.Stage(nil), f.stages[applicationID]...)
	return out, nil
}

func newTestRouter(svc *fakeService, auth service.AuthService) (http.Handler, *service.TokenManager) {
	tokens := service.NewTokenManager(testJWTSecret)
	router := NewRouter(svc, newFakeStageService(svc), auth, tokens, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return router, tokens
}

func bearerToken(t *testing.T, tokens *service.TokenManager, userID uuid.UUID) string {
	t.Helper()
	token, err := tokens.Generate(userID)
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}
	return "Bearer " + token
}

func TestRoutes(t *testing.T) {
	userID := uuid.New()
	svc := &fakeService{apps: map[uuid.UUID]domain.Application{}}
	router, tokens := newTestRouter(svc, newFakeAuthService())
	authHeader := bearerToken(t, tokens, userID)

	do := func(method, path, body string) *httptest.ResponseRecorder {
		return doRequest(t, router, authHeader, method, path, body)
	}

	if rec := do(http.MethodPost, "/applications", `{"company":"Acme","position":"Go Dev"}`); rec.Code != http.StatusCreated {
		t.Fatalf("create: got %d body %s", rec.Code, rec.Body)
	}
	if rec := do(http.MethodPost, "/applications", `{"company":"Acme"}`); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("validation: got %d body %s", rec.Code, rec.Body)
	} else {
		errResp := decodeErrorResponse(t, rec)
		if errResp.Error.Code != "VALIDATION_ERROR" {
			t.Fatalf("validation code = %q", errResp.Error.Code)
		}
		if errResp.Error.Fields["position"] == "" {
			t.Fatalf("validation missing position field: %s", rec.Body)
		}
	}
	if rec := do(http.MethodPost, "/applications", `{`); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad json: got %d", rec.Code)
	} else if errResp := decodeErrorResponse(t, rec); errResp.Error.Code != "BAD_REQUEST" {
		t.Fatalf("bad json code = %q", errResp.Error.Code)
	}
	if rec := do(http.MethodPost, "/applications", `{"company":"Acme","position":"Go Dev","unknown":1}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field: got %d", rec.Code)
	}
	if rec := do(http.MethodPost, "/applications", `{"company":"Acme","position":"Go Dev"}{"company":"Other"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("trailing json: got %d", rec.Code)
	}
	if rec := do(http.MethodPost, "/applications", `{"company":"Acme","position":"Go Dev"} trailing`); rec.Code != http.StatusBadRequest {
		t.Fatalf("trailing garbage: got %d", rec.Code)
	}
	if rec := do(http.MethodGet, "/applications", ""); rec.Code != http.StatusOK {
		t.Fatalf("list: got %d", rec.Code)
	}
	if rec := do(http.MethodGet, "/applications/not-a-uuid", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad id: got %d", rec.Code)
	}
	if rec := do(http.MethodGet, "/applications/"+uuid.NewString(), ""); rec.Code != http.StatusNotFound {
		t.Fatalf("missing: got %d", rec.Code)
	}

	id := svc.onlyID(t)
	if rec := do(http.MethodPut, "/applications/"+id, `{"company":"Acme","position":"Senior"}`); rec.Code != http.StatusOK {
		t.Fatalf("update: got %d body %s", rec.Code, rec.Body)
	}
	if rec := do(http.MethodPut, "/applications/"+id, `{"company":"Acme","position":"Senior","bogus":true}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("update unknown field: got %d", rec.Code)
	}
	if rec := do(http.MethodPatch, "/applications", `{}`); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("unsupported method: got %d", rec.Code)
	}

	// Another user can not see, update or delete the application.
	otherHeader := bearerToken(t, tokens, uuid.New())
	if rec := doRequest(t, router, otherHeader, http.MethodGet, "/applications/"+id, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("foreign get: got %d", rec.Code)
	}
	if rec := doRequest(t, router, otherHeader, http.MethodPut, "/applications/"+id, `{"company":"Acme","position":"Senior"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("foreign update: got %d", rec.Code)
	}
	if rec := doRequest(t, router, otherHeader, http.MethodDelete, "/applications/"+id, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("foreign delete: got %d", rec.Code)
	}
	if rec := doRequest(t, router, otherHeader, http.MethodGet, "/applications", ""); rec.Code != http.StatusOK {
		t.Fatalf("foreign list: got %d", rec.Code)
	} else if !strings.Contains(rec.Body.String(), `"total":0`) {
		t.Fatalf("foreign list leaked rows: %s", rec.Body)
	}

	if rec := do(http.MethodDelete, "/applications/"+id, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: got %d", rec.Code)
	}
	if rec := do(http.MethodDelete, "/applications/"+id, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("delete missing: got %d", rec.Code)
	}
}

func TestStageEndpoints(t *testing.T) {
	userID := uuid.New()
	svc := &fakeService{apps: map[uuid.UUID]domain.Application{}}
	router, tokens := newTestRouter(svc, newFakeAuthService())
	authHeader := bearerToken(t, tokens, userID)

	rec := doRequest(t, router, authHeader, http.MethodPost, "/applications",
		`{"company":"Acme","position":"Go Dev"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create application: got %d body %s", rec.Code, rec.Body)
	}
	var created applicationResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode application: %v", err)
	}
	appPath := "/applications/" + created.ID.String() + "/stages"

	rec = doRequest(t, router, authHeader, http.MethodPost, appPath,
		`{"stage_type":"screening","stage_date":"2026-01-02T15:04:05Z","notes":"call"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create stage: got %d body %s", rec.Code, rec.Body)
	}
	var stage stageResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &stage); err != nil {
		t.Fatalf("decode stage: %v", err)
	}
	if stage.StageType != "screening" || stage.ApplicationID != created.ID {
		t.Fatalf("unexpected stage: %+v", stage)
	}

	// The application status follows the stage type.
	rec = doRequest(t, router, authHeader, http.MethodGet, "/applications/"+created.ID.String(), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("get application: got %d", rec.Code)
	}
	var updated applicationResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode application: %v", err)
	}
	if updated.Status != "screening" {
		t.Fatalf("application status = %q, want screening", updated.Status)
	}

	// Backwards transition is rejected with 422 in the unified error format.
	rec = doRequest(t, router, authHeader, http.MethodPost, appPath,
		`{"stage_type":"screening","stage_date":"2026-01-03T15:04:05Z"}`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("backwards transition: got %d body %s", rec.Code, rec.Body)
	}
	errResp := decodeErrorResponse(t, rec)
	if errResp.Error.Code != "VALIDATION_ERROR" || errResp.Error.Fields["status"] == "" {
		t.Fatalf("unexpected transition error: %s", rec.Body)
	}

	// Invalid stage date format is rejected with 422.
	rec = doRequest(t, router, authHeader, http.MethodPost, appPath,
		`{"stage_type":"technical","stage_date":"not-a-date"}`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad date: got %d body %s", rec.Code, rec.Body)
	}

	// Unknown stage type is rejected.
	rec = doRequest(t, router, authHeader, http.MethodPost, appPath,
		`{"stage_type":"bogus","stage_date":"2026-01-03T15:04:05Z"}`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bogus stage type: got %d body %s", rec.Code, rec.Body)
	}

	// List stages of the application.
	rec = doRequest(t, router, authHeader, http.MethodGet, appPath, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list stages: got %d body %s", rec.Code, rec.Body)
	}
	var list stageListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode stage list: %v", err)
	}
	if list.Total != 1 || len(list.Stages) != 1 {
		t.Fatalf("unexpected stage list: %+v", list)
	}

	// Another user can not create or read stages of this application.
	otherHeader := bearerToken(t, tokens, uuid.New())
	rec = doRequest(t, router, otherHeader, http.MethodPost, appPath,
		`{"stage_type":"technical","stage_date":"2026-01-03T15:04:05Z"}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("foreign create stage: got %d body %s", rec.Code, rec.Body)
	}
	rec = doRequest(t, router, otherHeader, http.MethodGet, appPath, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("foreign list stages: got %d body %s", rec.Code, rec.Body)
	}

	// Missing application returns 404.
	rec = doRequest(t, router, authHeader, http.MethodGet, "/applications/"+uuid.NewString()+"/stages", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing application stages: got %d body %s", rec.Code, rec.Body)
	}

	// Invalid application id returns 400.
	rec = doRequest(t, router, authHeader, http.MethodGet, "/applications/not-a-uuid/stages", "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad stage application id: got %d body %s", rec.Code, rec.Body)
	}
}

func TestRouterErrorsUseJSONFormat(t *testing.T) {
	svc := &fakeService{apps: map[uuid.UUID]domain.Application{}}
	router, tokens := newTestRouter(svc, newFakeAuthService())
	authHeader := bearerToken(t, tokens, uuid.New())

	cases := []struct {
		name   string
		method string
		path   string
		status int
		code   string
	}{
		{name: "not found route", method: http.MethodGet, path: "/no-such-route", status: http.StatusNotFound, code: "NOT_FOUND"},
		{name: "method not allowed", method: http.MethodPatch, path: "/applications", status: http.StatusMethodNotAllowed, code: "METHOD_NOT_ALLOWED"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := doRequest(t, router, authHeader, tc.method, tc.path, "")
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d (body %s)", rec.Code, tc.status, rec.Body)
			}
			if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
				t.Fatalf("Content-Type = %q, want application/json", ct)
			}
			errResp := decodeErrorResponse(t, rec)
			if errResp.Error.Code != tc.code || errResp.Error.Message == "" {
				t.Fatalf("error = %+v, want code %q", errResp.Error, tc.code)
			}
		})
	}
}

func TestUpdateRejectsStatusRollback(t *testing.T) {
	userID := uuid.New()
	svc := &fakeService{apps: map[uuid.UUID]domain.Application{}}
	router, tokens := newTestRouter(svc, newFakeAuthService())
	authHeader := bearerToken(t, tokens, userID)

	rec := doRequest(t, router, authHeader, http.MethodPost, "/applications",
		`{"company":"Acme","position":"Go Dev"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: got %d body %s", rec.Code, rec.Body)
	}
	var created applicationResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode application: %v", err)
	}
	path := "/applications/" + created.ID.String()

	rec = doRequest(t, router, authHeader, http.MethodPut, path,
		`{"company":"Acme","position":"Go Dev","status":"technical"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("forward transition: got %d body %s", rec.Code, rec.Body)
	}

	rec = doRequest(t, router, authHeader, http.MethodPut, path,
		`{"company":"Acme","position":"Go Dev","status":"screening"}`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("rollback: got %d body %s", rec.Code, rec.Body)
	}
	errResp := decodeErrorResponse(t, rec)
	if errResp.Error.Code != "VALIDATION_ERROR" || errResp.Error.Fields["status"] == "" {
		t.Fatalf("unexpected rollback error: %s", rec.Body)
	}
}

func TestAuthRequired(t *testing.T) {
	svc := &fakeService{apps: map[uuid.UUID]domain.Application{}}
	router, tokens := newTestRouter(svc, newFakeAuthService())

	cases := []struct {
		name   string
		header string
	}{
		{name: "missing", header: ""},
		{name: "wrong scheme", header: "Token abc"},
		{name: "empty token", header: "Bearer "},
		{name: "garbage token", header: "Bearer not-a-jwt"},
		{name: "other secret", header: "Bearer " + mustToken(t, service.NewTokenManager("other"), uuid.New())},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := doRequest(t, router, tc.header, http.MethodGet, "/applications", "")
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("get: got %d body %s", rec.Code, rec.Body)
			}
			rec = doRequest(t, router, tc.header, http.MethodPost, "/applications", `{"company":"Acme","position":"Go Dev"}`)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("post: got %d body %s", rec.Code, rec.Body)
			}
		})
	}

	// Sanity: a valid token still works.
	rec := doRequest(t, router, bearerToken(t, tokens, uuid.New()), http.MethodGet, "/applications", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("valid token: got %d", rec.Code)
	}
}

func TestAuthEndpoints(t *testing.T) {
	svc := &fakeService{apps: map[uuid.UUID]domain.Application{}}
	auth := newFakeAuthService()
	router, _ := newTestRouter(svc, auth)

	rec := doRequest(t, router, "", http.MethodPost, "/auth/register",
		`{"email":"user@example.com","password":"password"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("register: got %d body %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "password") {
		t.Fatalf("register response leaked password: %s", rec.Body)
	}

	rec = doRequest(t, router, "", http.MethodPost, "/auth/register",
		`{"email":"user@example.com","password":"password"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("duplicate register: got %d body %s", rec.Code, rec.Body)
	}

	rec = doRequest(t, router, "", http.MethodPost, "/auth/register", `{`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad register json: got %d", rec.Code)
	}

	rec = doRequest(t, router, "", http.MethodPost, "/auth/login",
		`{"email":"user@example.com","password":"password"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("login: got %d body %s", rec.Code, rec.Body)
	}
	var payload map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode login response: %v", err)
	}
	if payload["token"] == "" {
		t.Fatalf("login response has no token: %s", rec.Body)
	}

	rec = doRequest(t, router, "", http.MethodPost, "/auth/register",
		`{"email":"not-an-email","password":"short"}`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid register: got %d body %s", rec.Code, rec.Body)
	}
	errResp := decodeErrorResponse(t, rec)
	if errResp.Error.Code != "VALIDATION_ERROR" ||
		errResp.Error.Fields["email"] == "" ||
		errResp.Error.Fields["password"] == "" {
		t.Fatalf("invalid register error: %s", rec.Body)
	}

	rec = doRequest(t, router, "", http.MethodPost, "/auth/login",
		`{"email":"user@example.com","password":"wrong-password"}`)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password: got %d body %s", rec.Code, rec.Body)
	}
	rec = doRequest(t, router, "", http.MethodPost, "/auth/login",
		`{"email":"missing@example.com","password":"password"}`)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unknown email: got %d body %s", rec.Code, rec.Body)
	}
}

func TestServiceError(t *testing.T) {
	svc := &fakeService{apps: map[uuid.UUID]domain.Application{}, fail: errors.New("boom")}
	router, tokens := newTestRouter(svc, newFakeAuthService())
	rec := doRequest(t, router, bearerToken(t, tokens, uuid.New()), http.MethodGet, "/applications/"+uuid.NewString(), "")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("unexpected status: %d", rec.Code)
	}
}

func TestContextCanceled(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{name: "canceled", err: context.Canceled},
		{name: "deadline", err: context.DeadlineExceeded},
		{name: "wrapped", err: errors.Join(errors.New("db"), context.Canceled)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &fakeService{apps: map[uuid.UUID]domain.Application{}, fail: tc.err}
			router, tokens := newTestRouter(svc, newFakeAuthService())
			rec := doRequest(t, router, bearerToken(t, tokens, uuid.New()), http.MethodGet, "/applications/"+uuid.NewString(), "")
			if rec.Code != http.StatusRequestTimeout {
				t.Fatalf("unexpected status: %d body %s", rec.Code, rec.Body)
			}
		})
	}
}

func TestListFilterByStatus(t *testing.T) {
	userID := uuid.New()
	svc := &fakeService{apps: map[uuid.UUID]domain.Application{}}
	router, tokens := newTestRouter(svc, newFakeAuthService())
	authHeader := bearerToken(t, tokens, userID)

	if rec := doRequest(t, router, authHeader, http.MethodPost, "/applications",
		`{"company":"Acme","position":"Go Dev","status":"applied"}`); rec.Code != http.StatusCreated {
		t.Fatalf("create applied: got %d body %s", rec.Code, rec.Body)
	}
	if rec := doRequest(t, router, authHeader, http.MethodPost, "/applications",
		`{"company":"Beta","position":"Backend","status":"technical"}`); rec.Code != http.StatusCreated {
		t.Fatalf("create technical: got %d body %s", rec.Code, rec.Body)
	}

	rec := doRequest(t, router, authHeader, http.MethodGet, "/applications?status=technical", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("filtered list: got %d body %s", rec.Code, rec.Body)
	}
	var list listResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if list.Total != 1 || len(list.Applications) != 1 || list.Applications[0].Company != "Beta" {
		t.Fatalf("filtered list = %+v", list)
	}

	rec = doRequest(t, router, authHeader, http.MethodGet, "/applications", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("unfiltered list: got %d body %s", rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if list.Total != 2 {
		t.Fatalf("unfiltered total = %d", list.Total)
	}

	rec = doRequest(t, router, authHeader, http.MethodGet, "/applications?status=bogus", "")
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown status filter: got %d body %s", rec.Code, rec.Body)
	}
	errResp := decodeErrorResponse(t, rec)
	if errResp.Error.Code != "VALIDATION_ERROR" || errResp.Error.Fields["status"] == "" {
		t.Fatalf("unknown status error: %s", rec.Body)
	}
}

func decodeErrorResponse(t *testing.T, rec *httptest.ResponseRecorder) errorResponse {
	t.Helper()
	var resp errorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode error response: %v (body %s)", err, rec.Body)
	}
	return resp
}

func doRequest(t *testing.T, router http.Handler, authHeader, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func mustToken(t *testing.T, tokens *service.TokenManager, userID uuid.UUID) string {
	t.Helper()
	token, err := tokens.Generate(userID)
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}
	return token
}
