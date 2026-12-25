package httphandler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/kapps45/job-tracker/internal/domain"
)

const maxRequestBodyBytes = 1 << 20 // 1 MiB

var errInvalidID = errors.New("invalid application id: expected UUID")

// createRequest is the JSON payload of POST /applications.
type createRequest struct {
	Company    string  `json:"company"`
	Position   string  `json:"position"`
	VacancyURL *string `json:"vacancy_url"`
	SalaryMin  *int    `json:"salary_min"`
	SalaryMax  *int    `json:"salary_max"`
	Status     string  `json:"status"`
}

func (req createRequest) toInput() domain.CreateApplicationInput {
	return domain.CreateApplicationInput{
		Company:    req.Company,
		Position:   req.Position,
		VacancyURL: req.VacancyURL,
		SalaryMin:  req.SalaryMin,
		SalaryMax:  req.SalaryMax,
		Status:     domain.Status(strings.TrimSpace(req.Status)),
	}
}

// updateRequest is the JSON payload of PUT /applications/{id}.
// An omitted status keeps the current one.
type updateRequest struct {
	Company    string  `json:"company"`
	Position   string  `json:"position"`
	VacancyURL *string `json:"vacancy_url"`
	SalaryMin  *int    `json:"salary_min"`
	SalaryMax  *int    `json:"salary_max"`
	Status     *string `json:"status"`
}

func (req updateRequest) toInput() domain.UpdateApplicationInput {
	in := domain.UpdateApplicationInput{
		Company:    req.Company,
		Position:   req.Position,
		VacancyURL: req.VacancyURL,
		SalaryMin:  req.SalaryMin,
		SalaryMax:  req.SalaryMax,
	}
	if req.Status != nil {
		status := domain.Status(strings.TrimSpace(*req.Status))
		in.Status = &status
	}
	return in
}

// applicationResponse is the JSON representation of a stored application.
type applicationResponse struct {
	ID         uuid.UUID `json:"id"`
	Company    string    `json:"company"`
	Position   string    `json:"position"`
	VacancyURL *string   `json:"vacancy_url"`
	SalaryMin  *int      `json:"salary_min"`
	SalaryMax  *int      `json:"salary_max"`
	Status     string    `json:"status"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func newApplicationResponse(app domain.Application) applicationResponse {
	return applicationResponse{
		ID:         app.ID,
		Company:    app.Company,
		Position:   app.Position,
		VacancyURL: app.VacancyURL,
		SalaryMin:  app.SalaryMin,
		SalaryMax:  app.SalaryMax,
		Status:     app.Status.String(),
		CreatedAt:  app.CreatedAt,
		UpdatedAt:  app.UpdatedAt,
	}
}

// listResponse wraps the collection to keep room for pagination metadata later.
type listResponse struct {
	Applications []applicationResponse `json:"applications"`
	Total        int                   `json:"total"`
}

type errorResponse struct {
	Error string `json:"error"`
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	body, err := json.Marshal(payload)
	if err != nil {
		// Marshalling of internal structs can not fail; keep the client informed
		// with a plain 500 if it ever does.
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"internal server error"}`))
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, errorResponse{Error: message})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)

	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(dst); err != nil {
		var tooLarge *http.MaxBytesError
		switch {
		case errors.As(err, &tooLarge):
			return fmt.Errorf("body exceeds %d bytes", maxRequestBodyBytes)
		case errors.Is(err, io.EOF):
			return errors.New("body is empty")
		default:
			return err
		}
	}

	// Reject anything after the first JSON value: a second object, a stray
	// token or trailing garbage must not be silently ignored.
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("body must contain a single JSON object")
		}
		return fmt.Errorf("unexpected trailing data: %w", err)
	}

	return nil
}

// isContextError reports whether err stems from cancellation or timeout of the
// request context, which is a client-side condition rather than a server bug.
func isContextError(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// httpStatusForError maps domain errors to HTTP status codes and client-facing
// messages. Unknown errors are reported as 500 without leaking internals.
func httpStatusForError(err error) (int, string) {
	switch {
	case isContextError(err):
		return http.StatusRequestTimeout, "request canceled or timed out"
	case errors.Is(err, domain.ErrNotFound):
		return http.StatusNotFound, "application not found"
	case errors.Is(err, domain.ErrValidation):
		message := strings.TrimPrefix(err.Error(), domain.ErrValidation.Error()+": ")
		return http.StatusBadRequest, message
	case errors.Is(err, domain.ErrConflict):
		return http.StatusConflict, "email is already registered"
	case errors.Is(err, domain.ErrUnauthorized):
		message := strings.TrimPrefix(err.Error(), domain.ErrUnauthorized.Error()+": ")
		if message == err.Error() {
			message = "unauthorized"
		}
		return http.StatusUnauthorized, message
	default:
		return http.StatusInternalServerError, "internal server error"
	}
}
