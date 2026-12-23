package httphandler

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kapps45/job-tracker/internal/domain"
)

type fakeService struct {
	apps map[uuid.UUID]domain.Application
	fail error
}

func (f *fakeService) Create(_ context.Context, in domain.CreateApplicationInput) (domain.Application, error) {
	if f.fail != nil {
		return domain.Application{}, f.fail
	}
	if strings.TrimSpace(in.Company) == "" || strings.TrimSpace(in.Position) == "" {
		return domain.Application{}, domain.ErrValidation
	}
	app := domain.Application{ID: uuid.New(), Company: in.Company, Position: in.Position, Status: domain.StatusApplied}
	f.apps[app.ID] = app
	return app, nil
}

func (f *fakeService) List(context.Context) ([]domain.Application, error) {
	if f.fail != nil {
		return nil, f.fail
	}
	out := make([]domain.Application, 0, len(f.apps))
	for _, a := range f.apps {
		out = append(out, a)
	}
	return out, nil
}

func (f *fakeService) GetByID(_ context.Context, id uuid.UUID) (domain.Application, error) {
	if f.fail != nil {
		return domain.Application{}, f.fail
	}
	app, ok := f.apps[id]
	if !ok {
		return domain.Application{}, domain.ErrNotFound
	}
	return app, nil
}

func (f *fakeService) Update(_ context.Context, id uuid.UUID, in domain.UpdateApplicationInput) (domain.Application, error) {
	app, ok := f.apps[id]
	if !ok {
		return domain.Application{}, domain.ErrNotFound
	}
	app.Company, app.Position = in.Company, in.Position
	return app, nil
}

func (f *fakeService) Delete(_ context.Context, id uuid.UUID) error {
	if _, ok := f.apps[id]; !ok {
		return domain.ErrNotFound
	}
	delete(f.apps, id)
	return nil
}

func TestRoutes(t *testing.T) {
	svc := &fakeService{apps: map[uuid.UUID]domain.Application{}}
	router := NewRouter(svc, slog.New(slog.NewTextHandler(io.Discard, nil)))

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
	if rec := do(http.MethodGet, "/applications", ""); rec.Code != http.StatusOK {
		t.Fatalf("list: got %d", rec.Code)
	}
	if rec := do(http.MethodGet, "/applications/not-a-uuid", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad id: got %d", rec.Code)
	}
	if rec := do(http.MethodGet, "/applications/"+uuid.NewString(), ""); rec.Code != http.StatusNotFound {
		t.Fatalf("missing: got %d", rec.Code)
	}

	var id string
	for k := range svc.apps {
		id = k.String()
	}
	if rec := do(http.MethodPut, "/applications/"+id, `{"company":"Acme","position":"Senior"}`); rec.Code != http.StatusOK {
		t.Fatalf("update: got %d", rec.Code)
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

func TestPanicRecovered(t *testing.T) {
	svc := &fakeService{apps: map[uuid.UUID]domain.Application{}, fail: errors.New("boom")}
	router := NewRouter(svc, slog.New(slog.NewTextHandler(io.Discard, nil)))
	req := httptest.NewRequest(http.MethodGet, "/applications/"+uuid.NewString(), nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("unexpected status: %d", rec.Code)
	}
}
