package httphandler

import (
	"context"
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
)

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

func (f *fakeService) Create(_ context.Context, in domain.CreateApplicationInput) (domain.Application, error) {
	if err := f.getFail(); err != nil {
		return domain.Application{}, err
	}
	if strings.TrimSpace(in.Company) == "" || strings.TrimSpace(in.Position) == "" {
		return domain.Application{}, domain.ErrValidation
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	app := domain.Application{ID: uuid.New(), Company: in.Company, Position: in.Position, Status: domain.StatusApplied}
	f.apps[app.ID] = app
	return app, nil
}

func (f *fakeService) List(context.Context) ([]domain.Application, error) {
	if err := f.getFail(); err != nil {
		return nil, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()
	out := make([]domain.Application, 0, len(f.apps))
	for _, a := range f.apps {
		out = append(out, a)
	}
	return out, nil
}

func (f *fakeService) GetByID(_ context.Context, id uuid.UUID) (domain.Application, error) {
	if err := f.getFail(); err != nil {
		return domain.Application{}, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()
	app, ok := f.apps[id]
	if !ok {
		return domain.Application{}, domain.ErrNotFound
	}
	return app, nil
}

func (f *fakeService) Update(_ context.Context, id uuid.UUID, in domain.UpdateApplicationInput) (domain.Application, error) {
	if err := f.getFail(); err != nil {
		return domain.Application{}, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	app, ok := f.apps[id]
	if !ok {
		return domain.Application{}, domain.ErrNotFound
	}
	app.Company, app.Position = in.Company, in.Position
	if in.Status != nil {
		app.Status = *in.Status
	}
	f.apps[id] = app
	return app, nil
}

func (f *fakeService) Delete(_ context.Context, id uuid.UUID) error {
	if err := f.getFail(); err != nil {
		return err
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.apps[id]; !ok {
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

func newTestRouter(svc *fakeService) http.Handler {
	return NewRouter(svc, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func TestRoutes(t *testing.T) {
	svc := &fakeService{apps: map[uuid.UUID]domain.Application{}}
	router := newTestRouter(svc)

	do := func(method, path, body string) *httptest.ResponseRecorder {
		var reader io.Reader
		if body != "" {
			reader = strings.NewReader(body)
		}
		req := httptest.NewRequest(method, path, reader)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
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
	if rec := do(http.MethodDelete, "/applications/"+id, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: got %d", rec.Code)
	}
	if rec := do(http.MethodDelete, "/applications/"+id, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("delete missing: got %d", rec.Code)
	}

	if rec := do(http.MethodPatch, "/applications", `{}`); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("unsupported method: got %d", rec.Code)
	}
}

func TestServiceError(t *testing.T) {
	svc := &fakeService{apps: map[uuid.UUID]domain.Application{}, fail: errors.New("boom")}
	router := newTestRouter(svc)
	req := httptest.NewRequest(http.MethodGet, "/applications/"+uuid.NewString(), nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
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
			router := newTestRouter(svc)
			req := httptest.NewRequest(http.MethodGet, "/applications/"+uuid.NewString(), nil)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != http.StatusRequestTimeout {
				t.Fatalf("unexpected status: %d body %s", rec.Code, rec.Body)
			}
		})
	}
}
