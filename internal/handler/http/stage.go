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

// createStageRequest is the JSON payload of POST /applications/{id}/stages.
type createStageRequest struct {
	StageType string  `json:"stage_type"`
	StageDate string  `json:"stage_date"`
	Result    *string `json:"result"`
	Notes     *string `json:"notes"`
}

func (req createStageRequest) toInput() (domain.CreateStageInput, error) {
	in := domain.CreateStageInput{
		StageType: domain.StageType(strings.TrimSpace(req.StageType)),
		Result:    req.Result,
		Notes:     req.Notes,
	}

	rawDate := strings.TrimSpace(req.StageDate)
	if rawDate == "" {
		// Leave zero time so the service reports the required field error.
		return in, nil
	}

	parsed, err := time.Parse(time.RFC3339, rawDate)
	if err != nil {
		return domain.CreateStageInput{}, &domain.ValidationError{Fields: map[string]string{
			"stage_date": "must be an RFC3339 timestamp",
		}}
	}
	in.StageDate = parsed
	return in, nil
}

// stageResponse is the JSON representation of a stored interview stage.
type stageResponse struct {
	ID            uuid.UUID `json:"id"`
	ApplicationID uuid.UUID `json:"application_id"`
	StageType     string    `json:"stage_type"`
	StageDate     time.Time `json:"stage_date"`
	Result        *string   `json:"result"`
	Notes         *string   `json:"notes"`
	CreatedAt     time.Time `json:"created_at"`
}

func newStageResponse(stage domain.Stage) stageResponse {
	return stageResponse{
		ID:            stage.ID,
		ApplicationID: stage.ApplicationID,
		StageType:     stage.StageType.String(),
		StageDate:     stage.StageDate,
		Result:        stage.Result,
		Notes:         stage.Notes,
		CreatedAt:     stage.CreatedAt,
	}
}

// stageListResponse wraps the collection to keep room for pagination metadata.
type stageListResponse struct {
	Stages []stageResponse `json:"stages"`
	Total  int             `json:"total"`
}

type stageHandler struct {
	svc    service.StageService
	logger *slog.Logger
}

func (h *stageHandler) create(w http.ResponseWriter, r *http.Request) {
	userID, ok := userIDFromContext(r.Context())
	if !ok {
		writeStatusError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	applicationID, err := parseID(r)
	if err != nil {
		writeStatusError(w, http.StatusBadRequest, err.Error())
		return
	}

	var req createStageRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeStatusError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}

	in, err := req.toInput()
	if err != nil {
		writeServiceError(w, h.logger, err)
		return
	}

	stage, err := h.svc.Create(r.Context(), userID, applicationID, in)
	if err != nil {
		writeServiceError(w, h.logger, err)
		return
	}

	writeJSON(w, http.StatusCreated, newStageResponse(stage))
}

func (h *stageHandler) list(w http.ResponseWriter, r *http.Request) {
	userID, ok := userIDFromContext(r.Context())
	if !ok {
		writeStatusError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	applicationID, err := parseID(r)
	if err != nil {
		writeStatusError(w, http.StatusBadRequest, err.Error())
		return
	}

	stages, err := h.svc.List(r.Context(), userID, applicationID)
	if err != nil {
		writeServiceError(w, h.logger, err)
		return
	}

	items := make([]stageResponse, 0, len(stages))
	for _, stage := range stages {
		items = append(items, newStageResponse(stage))
	}

	writeJSON(w, http.StatusOK, stageListResponse{Stages: items, Total: len(items)})
}
