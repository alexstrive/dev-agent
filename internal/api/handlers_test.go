package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"dev-agent/internal/api"
	"dev-agent/internal/jobs"
	"dev-agent/internal/systemctl"
)

type fakeScheduler struct {
	enqueueErr error
	jobs       map[string]jobs.Job
}

func (f *fakeScheduler) Enqueue(action jobs.Action, unit string) (jobs.Job, error) {
	if f.enqueueErr != nil {
		return jobs.Job{}, f.enqueueErr
	}
	if f.jobs == nil {
		f.jobs = make(map[string]jobs.Job)
	}
	j := jobs.Job{
		ID:       "job-1",
		Unit:     unit,
		Action:   action,
		State:    jobs.StateQueued,
		QueuedAt: time.Now(),
	}
	f.jobs[j.ID] = j
	return j, nil
}

func (f *fakeScheduler) Get(jobID string) (jobs.Job, bool) {
	j, ok := f.jobs[jobID]
	return j, ok
}

type fakeStatus struct {
	status systemctl.UnitStatus
	err    error
}

func (f fakeStatus) Status(context.Context, string) (systemctl.UnitStatus, error) {
	if f.err != nil {
		return systemctl.UnitStatus{}, f.err
	}
	return f.status, nil
}

func decodeBody(t *testing.T, body io.Reader, out interface{}) {
	t.Helper()
	if err := json.NewDecoder(body).Decode(out); err != nil {
		t.Fatalf("decode response: %v", err)
	}
}

func TestPostActionReturnsAccepted(t *testing.T) {
	scheduler := &fakeScheduler{}
	h := api.NewHandlers(scheduler, fakeStatus{}, slog.Default())
	router := api.NewRouter(h, nil, nil)

	req := httptest.NewRequest(http.MethodPost, "/v1/units/nginx.service/restart", nil)
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)

	if rr.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d", rr.Code)
	}
	var job jobs.Job
	decodeBody(t, rr.Body, &job)
	if job.ID == "" || job.Action != jobs.ActionRestart {
		t.Fatalf("unexpected job response: %+v", job)
	}
}

func TestInvalidUnitReturnsBadRequest(t *testing.T) {
	h := api.NewHandlers(&fakeScheduler{}, fakeStatus{}, slog.Default())
	router := api.NewRouter(h, nil, nil)

	req := httptest.NewRequest(http.MethodPost, "/v1/units/bad%20unit.service/restart", nil)
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rr.Code)
	}
}

func TestGetMissingJobReturnsNotFound(t *testing.T) {
	h := api.NewHandlers(&fakeScheduler{jobs: map[string]jobs.Job{}}, fakeStatus{}, slog.Default())
	router := api.NewRouter(h, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/v1/jobs/missing", nil)
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)

	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rr.Code)
	}
}

func TestStatusEndpoint(t *testing.T) {
	h := api.NewHandlers(&fakeScheduler{}, fakeStatus{status: systemctl.UnitStatus{ID: "nginx.service", ActiveState: "active"}}, slog.Default())
	router := api.NewRouter(h, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/v1/units/nginx.service/status", nil)
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rr.Code)
	}
	var status systemctl.UnitStatus
	decodeBody(t, rr.Body, &status)
	if status.ID != "nginx.service" {
		t.Fatalf("unexpected status payload: %+v", status)
	}
}

func TestStatusUnknownUnit(t *testing.T) {
	h := api.NewHandlers(&fakeScheduler{}, fakeStatus{err: systemctl.ErrUnitNotFound}, slog.Default())
	router := api.NewRouter(h, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/v1/units/missing.service/status", nil)
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)

	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rr.Code)
	}
}

func TestQueueFullMaps429(t *testing.T) {
	h := api.NewHandlers(&fakeScheduler{enqueueErr: jobs.ErrUnitQueueFull}, fakeStatus{}, slog.Default())
	router := api.NewRouter(h, nil, nil)

	req := httptest.NewRequest(http.MethodPost, "/v1/units/nginx.service/start", nil)
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)

	if rr.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429, got %d", rr.Code)
	}
}

func TestInternalErrorMaps500(t *testing.T) {
	h := api.NewHandlers(&fakeScheduler{enqueueErr: errors.New("boom")}, fakeStatus{}, slog.Default())
	router := api.NewRouter(h, nil, nil)

	req := httptest.NewRequest(http.MethodPost, "/v1/units/nginx.service/start", nil)
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)

	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", rr.Code)
	}
}
