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
	if strings.TrimSpace(in.Company) == "" || strings.TrimSpace(in.Position) == "" {
		return domain.Application{}, domain.ErrValidation
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	app := domain.Application{ID: uuid.New(), UserID: userID, Company: in.Company, Position: in.Position, Status: domain.StatusApplied}
	f.apps[app.ID] = app
	return app, nil
}

func (f *fakeService) List(_ context.Context, userID uuid.UUID) ([]domain.Application, error) {
	if err := f.getFail(); err != nil {
		return nil, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()
	out := make([]domain.Application, 0, len(f.apps))
	for _, a := range f.apps {
		if a.UserID == userID {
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
	f.mu.Lock()
	defer f.mu.Unlock()
	user, exists := f.users[in.Email]
	if !exists || in.Password != "password" {
		return "", domain.ErrUnauthorized
	}
	return f.token + ":" + user.ID.String(), nil
}

func newTestRouter(svc *fakeService, auth service.AuthService) (http.Handler, *service.TokenManager) {
	tokens := service.NewTokenManager(testJWTSecret)
	router := NewRouter(svc, auth, tokens, slog.New(slog.NewTextHandler(io.Discard, nil)))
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
	if rec := do(http.MethodPost, "/applications", `{"company":"Acme"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("validation: got %d", rec.Code)
	}
	if rec := do(http.MethodPost, "/applications", `{`); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad json: got %d", rec.Code)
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

	rec = doRequest(t, router, "", http.MethodPost, "/auth/login",
		`{"email":"user@example.com","password":"wrong"}`)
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
