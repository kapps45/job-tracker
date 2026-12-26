package httphandler

import (
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/kapps45/job-tracker/internal/domain"
	"github.com/kapps45/job-tracker/internal/service"
)

// NewRouter wires the HTTP routes together with the middleware chain.
// Public auth routes are open; every /applications* route is wrapped with
// AuthMiddleware.
func NewRouter(svc service.ApplicationService, stageSvc service.StageService, auth service.AuthService, tokens *service.TokenManager, logger *slog.Logger) http.Handler {
	h := &applicationHandler{svc: svc, logger: logger}
	s := &stageHandler{svc: stageSvc, logger: logger}
	a := &authHandler{svc: auth, logger: logger}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /auth/register", a.register)
	mux.HandleFunc("POST /auth/login", a.login)

	requireAuth := AuthMiddleware(tokens)
	mux.Handle("POST /applications", requireAuth(http.HandlerFunc(h.create)))
	mux.Handle("GET /applications", requireAuth(http.HandlerFunc(h.list)))
	mux.Handle("GET /applications/{id}", requireAuth(http.HandlerFunc(h.get)))
	mux.Handle("PUT /applications/{id}", requireAuth(http.HandlerFunc(h.update)))
	mux.Handle("DELETE /applications/{id}", requireAuth(http.HandlerFunc(h.delete)))
	mux.Handle("POST /applications/{id}/stages", requireAuth(http.HandlerFunc(s.create)))
	mux.Handle("GET /applications/{id}/stages", requireAuth(http.HandlerFunc(s.list)))

	return logRequests(logger, recoverPanics(logger, jsonRouterErrors(mux)))
}

// jsonRouterErrors rewrites the plain-text 404 and 405 responses produced by
// http.ServeMux itself into the unified JSON error format. Responses whose
// handlers already chose JSON (Content-Type: application/json) are left as-is.
func jsonRouterErrors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(&routerErrorWriter{ResponseWriter: w}, r)
	})
}

type routerErrorWriter struct {
	http.ResponseWriter
	wroteHeader bool
	intercept   bool
}

func (w *routerErrorWriter) WriteHeader(status int) {
	if w.wroteHeader {
		return
	}
	w.wroteHeader = true

	if status == http.StatusNotFound || status == http.StatusMethodNotAllowed {
		if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			w.intercept = true
			message := "not found"
			if status == http.StatusMethodNotAllowed {
				message = "method not allowed"
			}
			writeStatusError(w.ResponseWriter, status, message)
			return
		}
	}

	w.ResponseWriter.WriteHeader(status)
}

func (w *routerErrorWriter) Write(b []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if w.intercept {
		// Swallow the mux's plain-text body after the JSON error was written.
		return len(b), nil
	}
	return w.ResponseWriter.Write(b)
}

type applicationHandler struct {
	svc    service.ApplicationService
	logger *slog.Logger
}

func (h *applicationHandler) create(w http.ResponseWriter, r *http.Request) {
	userID, ok := userIDFromContext(r.Context())
	if !ok {
		writeStatusError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	var req createRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeStatusError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}

	app, err := h.svc.Create(r.Context(), userID, req.toInput())
	if err != nil {
		h.writeServiceError(w, err)
		return
	}

	writeJSON(w, http.StatusCreated, newApplicationResponse(app))
}

func (h *applicationHandler) list(w http.ResponseWriter, r *http.Request) {
	userID, ok := userIDFromContext(r.Context())
	if !ok {
		writeStatusError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	var status *domain.Status
	if values, present := r.URL.Query()["status"]; present {
		value := ""
		if len(values) > 0 {
			value = values[0]
		}
		s := domain.Status(strings.TrimSpace(value))
		status = &s
	}

	apps, err := h.svc.List(r.Context(), userID, status)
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
	userID, ok := userIDFromContext(r.Context())
	if !ok {
		writeStatusError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	id, err := parseID(r)
	if err != nil {
		writeStatusError(w, http.StatusBadRequest, err.Error())
		return
	}

	app, err := h.svc.GetByID(r.Context(), userID, id)
	if err != nil {
		h.writeServiceError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, newApplicationResponse(app))
}

func (h *applicationHandler) update(w http.ResponseWriter, r *http.Request) {
	userID, ok := userIDFromContext(r.Context())
	if !ok {
		writeStatusError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	id, err := parseID(r)
	if err != nil {
		writeStatusError(w, http.StatusBadRequest, err.Error())
		return
	}

	var req updateRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeStatusError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}

	app, err := h.svc.Update(r.Context(), userID, id, req.toInput())
	if err != nil {
		h.writeServiceError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, newApplicationResponse(app))
}

func (h *applicationHandler) delete(w http.ResponseWriter, r *http.Request) {
	userID, ok := userIDFromContext(r.Context())
	if !ok {
		writeStatusError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	id, err := parseID(r)
	if err != nil {
		writeStatusError(w, http.StatusBadRequest, err.Error())
		return
	}

	if err := h.svc.Delete(r.Context(), userID, id); err != nil {
		h.writeServiceError(w, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *applicationHandler) writeServiceError(w http.ResponseWriter, err error) {
	writeServiceError(w, h.logger, err)
}

// writeServiceError logs the error according to its severity and writes the
// unified error response mapped from the domain error.
func writeServiceError(w http.ResponseWriter, logger *slog.Logger, err error) {
	mapped := mapDomainError(err)
	switch {
	case isContextError(err):
		logger.Warn("request canceled or timed out", "error", err)
	case mapped.status == http.StatusInternalServerError:
		logger.Error("request failed", "error", err)
	}
	writeAPIError(w, mapped)
}

func parseID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return uuid.Nil, errInvalidID
	}
	return id, nil
}

type authHandler struct {
	svc    service.AuthService
	logger *slog.Logger
}

type credentialsRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type registerResponse struct {
	ID        uuid.UUID `json:"id"`
	Email     string    `json:"email"`
	CreatedAt time.Time `json:"created_at"`
}

type loginResponse struct {
	Token string `json:"token"`
}

func (h *authHandler) register(w http.ResponseWriter, r *http.Request) {
	var req credentialsRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeStatusError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}

	user, err := h.svc.Register(r.Context(), domain.RegisterInput{
		Email:    req.Email,
		Password: req.Password,
	})
	if err != nil {
		h.writeAuthError(w, err)
		return
	}

	writeJSON(w, http.StatusCreated, registerResponse{
		ID:        user.ID,
		Email:     user.Email,
		CreatedAt: user.CreatedAt,
	})
}

func (h *authHandler) login(w http.ResponseWriter, r *http.Request) {
	var req credentialsRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeStatusError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}

	token, err := h.svc.Login(r.Context(), domain.LoginInput{
		Email:    req.Email,
		Password: req.Password,
	})
	if err != nil {
		h.writeAuthError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, loginResponse{Token: token})
}

func (h *authHandler) writeAuthError(w http.ResponseWriter, err error) {
	writeServiceError(w, h.logger, err)
}
