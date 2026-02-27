package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"dev-agent/internal/jobs"
	"dev-agent/internal/systemctl"
)

type Scheduler interface {
	Enqueue(action jobs.Action, unit string) (jobs.Job, error)
	Get(jobID string) (jobs.Job, bool)
}

type StatusProvider interface {
	Status(ctx context.Context, unit string) (systemctl.UnitStatus, error)
}

type Handlers struct {
	scheduler Scheduler
	status    StatusProvider
	logger    *slog.Logger
}

func NewHandlers(scheduler Scheduler, status StatusProvider, logger *slog.Logger) *Handlers {
	if logger == nil {
		logger = slog.Default()
	}
	return &Handlers{scheduler: scheduler, status: status, logger: logger}
}

type errorResponse struct {
	Code    string      `json:"code"`
	Message string      `json:"message"`
	Details interface{} `json:"details,omitempty"`
}

func (h *Handlers) Healthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *Handlers) Units(w http.ResponseWriter, r *http.Request) {
	unit, operation, ok := parseUnitPath(r.URL.Path)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "route not found", nil)
		return
	}

	if !systemctl.IsValidUnitName(unit) {
		writeError(w, http.StatusBadRequest, "invalid_unit", "invalid unit name", nil)
		return
	}

	switch operation {
	case "status":
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "only GET supported", nil)
			return
		}
		h.handleStatus(w, r, unit)
	case "start", "stop", "restart":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "only POST supported", nil)
			return
		}
		h.handleAction(w, unit, operation)
	default:
		writeError(w, http.StatusNotFound, "not_found", "route not found", nil)
	}
}

func (h *Handlers) JobByID(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "only GET supported", nil)
		return
	}

	jobID, ok := parseJobPath(r.URL.Path)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "route not found", nil)
		return
	}

	job, found := h.scheduler.Get(jobID)
	if !found {
		writeError(w, http.StatusNotFound, "job_not_found", "job was not found", nil)
		return
	}

	writeJSON(w, http.StatusOK, job)
}

func (h *Handlers) handleAction(w http.ResponseWriter, unit string, actionRaw string) {
	action, err := jobs.ParseAction(actionRaw)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_action", "invalid action", nil)
		return
	}

	job, err := h.scheduler.Enqueue(action, unit)
	if err != nil {
		switch {
		case errors.Is(err, jobs.ErrUnitQueueFull):
			writeError(w, http.StatusTooManyRequests, "queue_full", "unit queue is full", nil)
		case errors.Is(err, jobs.ErrJobStoreFull):
			writeError(w, http.StatusServiceUnavailable, "capacity_reached", "job store capacity reached", nil)
		default:
			h.logger.Error("failed to enqueue job", "unit", unit, "action", action, "error", err)
			writeError(w, http.StatusInternalServerError, "internal_error", "failed to enqueue job", nil)
		}
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

func (h *Handlers) handleStatus(w http.ResponseWriter, r *http.Request, unit string) {
	status, err := h.status.Status(r.Context(), unit)
	if err != nil {
		if errors.Is(err, systemctl.ErrUnitNotFound) {
			writeError(w, http.StatusNotFound, "unit_not_found", "unit not found", nil)
			return
		}
		h.logger.Error("failed to get unit status", "unit", unit, "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to get unit status", nil)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func parseUnitPath(path string) (unit string, operation string, ok bool) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) != 4 {
		return "", "", false
	}
	if parts[0] != "v1" || parts[1] != "units" {
		return "", "", false
	}
	if parts[2] == "" || parts[3] == "" {
		return "", "", false
	}
	return parts[2], parts[3], true
}

func parseJobPath(path string) (jobID string, ok bool) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) != 3 {
		return "", false
	}
	if parts[0] != "v1" || parts[1] != "jobs" || parts[2] == "" {
		return "", false
	}
	return parts[2], true
}

func writeError(w http.ResponseWriter, status int, code string, message string, details interface{}) {
	writeJSON(w, status, errorResponse{Code: code, Message: message, Details: details})
}

func writeJSON(w http.ResponseWriter, status int, payload interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
