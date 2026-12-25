package httphandler

import (
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"github.com/kapps45/job-tracker/internal/service"
)

// NewRouter wires the HTTP routes together with the middleware chain.
func NewRouter(svc service.ApplicationService, logger *slog.Logger) http.Handler {
	h := &applicationHandler{svc: svc, logger: logger}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /applications", h.create)
	mux.HandleFunc("GET /applications", h.list)
	mux.HandleFunc("GET /applications/{id}", h.get)
	mux.HandleFunc("PUT /applications/{id}", h.update)
	mux.HandleFunc("DELETE /applications/{id}", h.delete)

	return logRequests(logger, recoverPanics(logger, mux))
}

type applicationHandler struct {
	svc    service.ApplicationService
	logger *slog.Logger
}

func (h *applicationHandler) create(w http.ResponseWriter, r *http.Request) {
	var req createRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}

	app, err := h.svc.Create(r.Context(), req.toInput())
	if err != nil {
		h.writeServiceError(w, err)
		return
	}

	writeJSON(w, http.StatusCreated, newApplicationResponse(app))
}

func (h *applicationHandler) list(w http.ResponseWriter, r *http.Request) {
	apps, err := h.svc.List(r.Context())
	if err != nil {
		h.writeServiceError(w, err)
		return
	}

	items := make([]applicationResponse, 0, len(apps))
	for _, app := range apps {
		items = append(items, newApplicationResponse(app))
	}

	writeJSON(w, http.StatusOK, listResponse{Applications: items, Total: len(items)})
}

func (h *applicationHandler) get(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	app, err := h.svc.GetByID(r.Context(), id)
	if err != nil {
		h.writeServiceError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, newApplicationResponse(app))
}

func (h *applicationHandler) update(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	var req updateRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}

	app, err := h.svc.Update(r.Context(), id, req.toInput())
	if err != nil {
		h.writeServiceError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, newApplicationResponse(app))
}

func (h *applicationHandler) delete(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	if err := h.svc.Delete(r.Context(), id); err != nil {
		h.writeServiceError(w, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *applicationHandler) writeServiceError(w http.ResponseWriter, err error) {
	status, message := httpStatusForError(err)
	switch {
	case isContextError(err):
		h.logger.Warn("request canceled or timed out", "error", err)
	case status == http.StatusInternalServerError:
		h.logger.Error("request failed", "error", err)
	}
	writeError(w, status, message)
}

func parseID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return uuid.Nil, errInvalidID
	}
	return id, nil
}
