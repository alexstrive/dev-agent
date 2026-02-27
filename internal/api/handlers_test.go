package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"dev-agent/internal/api"
	"dev-agent/internal/files"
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

type fakeFileService struct {
	readResult   files.ReadResult
	writeResult  files.WriteResult
	readErr      error
	writeErr     error
	lastReadPath string
}

func (f *fakeFileService) ReadText(path string) (files.ReadResult, error) {
	f.lastReadPath = path
	if f.readErr != nil {
		return files.ReadResult{}, f.readErr
	}
	return f.readResult, nil
}

func (f *fakeFileService) WriteText(_ string, _ string) (files.WriteResult, error) {
	if f.writeErr != nil {
		return files.WriteResult{}, f.writeErr
	}
	return f.writeResult, nil
}

func decodeBody(t *testing.T, body io.Reader, out interface{}) {
	t.Helper()
	if err := json.NewDecoder(body).Decode(out); err != nil {
		t.Fatalf("decode response: %v", err)
	}
}

func TestPostActionReturnsAccepted(t *testing.T) {
	scheduler := &fakeScheduler{}
	h := api.NewHandlers(scheduler, fakeStatus{}, nil, slog.Default())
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
	h := api.NewHandlers(&fakeScheduler{}, fakeStatus{}, nil, slog.Default())
	router := api.NewRouter(h, nil, nil)

	req := httptest.NewRequest(http.MethodPost, "/v1/units/bad%20unit.service/restart", nil)
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rr.Code)
	}
}

func TestGetMissingJobReturnsNotFound(t *testing.T) {
	h := api.NewHandlers(&fakeScheduler{jobs: map[string]jobs.Job{}}, fakeStatus{}, nil, slog.Default())
	router := api.NewRouter(h, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/v1/jobs/missing", nil)
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)

	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rr.Code)
	}
}

func TestStatusEndpoint(t *testing.T) {
	h := api.NewHandlers(&fakeScheduler{}, fakeStatus{status: systemctl.UnitStatus{ID: "nginx.service", ActiveState: "active"}}, nil, slog.Default())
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
	h := api.NewHandlers(&fakeScheduler{}, fakeStatus{err: systemctl.ErrUnitNotFound}, nil, slog.Default())
	router := api.NewRouter(h, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/v1/units/missing.service/status", nil)
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)

	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rr.Code)
	}
}

func TestQueueFullMaps429(t *testing.T) {
	h := api.NewHandlers(&fakeScheduler{enqueueErr: jobs.ErrUnitQueueFull}, fakeStatus{}, nil, slog.Default())
	router := api.NewRouter(h, nil, nil)

	req := httptest.NewRequest(http.MethodPost, "/v1/units/nginx.service/start", nil)
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)

	if rr.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429, got %d", rr.Code)
	}
}

func TestInternalErrorMaps500(t *testing.T) {
	h := api.NewHandlers(&fakeScheduler{enqueueErr: errors.New("boom")}, fakeStatus{}, nil, slog.Default())
	router := api.NewRouter(h, nil, nil)

	req := httptest.NewRequest(http.MethodPost, "/v1/units/nginx.service/start", nil)
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)

	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", rr.Code)
	}
}

func TestFilesReadSuccess(t *testing.T) {
	fsvc := &fakeFileService{
		readResult: files.ReadResult{
			Path:      "/etc/dev-agent/config.yaml",
			Content:   "a: b\n",
			SizeBytes: 5,
			SHA256:    "hash",
			MTime:     time.Unix(0, 0).UTC(),
			Mode:      fs.FileMode(0o640),
		},
	}
	h := api.NewHandlers(&fakeScheduler{}, fakeStatus{}, fsvc, slog.Default())
	router := api.NewRouter(h, nil, nil)

	req := httptest.NewRequest(http.MethodPost, "/v1/files/read", bytes.NewBufferString(`{"path":"/etc/dev-agent/config.yaml"}`))
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rr.Code)
	}
	var body map[string]interface{}
	decodeBody(t, rr.Body, &body)
	if body["path"] != "/etc/dev-agent/config.yaml" {
		t.Fatalf("unexpected path: %+v", body)
	}
	if body["encoding"] != "utf-8" {
		t.Fatalf("unexpected encoding: %+v", body)
	}
}

func TestFilesWriteSuccess(t *testing.T) {
	fsvc := &fakeFileService{
		writeResult: files.WriteResult{
			Path:      "/etc/dev-agent/config.yaml",
			Created:   true,
			SizeBytes: 4,
			SHA256:    "hash",
			MTime:     time.Unix(0, 0).UTC(),
			Mode:      fs.FileMode(0o640),
		},
	}
	h := api.NewHandlers(&fakeScheduler{}, fakeStatus{}, fsvc, slog.Default())
	router := api.NewRouter(h, nil, nil)

	req := httptest.NewRequest(http.MethodPost, "/v1/files/write", bytes.NewBufferString(`{"path":"/etc/dev-agent/config.yaml","content":"data"}`))
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rr.Code)
	}
	var body map[string]interface{}
	decodeBody(t, rr.Body, &body)
	if created, ok := body["created"].(bool); !ok || !created {
		t.Fatalf("expected created=true, got %+v", body)
	}
}

func TestFilesReadPathNotAllowedMaps403(t *testing.T) {
	fsvc := &fakeFileService{readErr: files.ErrPathNotAllowed}
	h := api.NewHandlers(&fakeScheduler{}, fakeStatus{}, fsvc, slog.Default())
	router := api.NewRouter(h, nil, nil)

	req := httptest.NewRequest(http.MethodPost, "/v1/files/read", bytes.NewBufferString(`{"path":"/etc/shadow"}`))
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)

	if rr.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", rr.Code)
	}
}

func TestFilesReadDisabledReturnsNotFound(t *testing.T) {
	h := api.NewHandlers(&fakeScheduler{}, fakeStatus{}, nil, slog.Default())
	router := api.NewRouter(h, nil, nil)

	req := httptest.NewRequest(http.MethodPost, "/v1/files/read", bytes.NewBufferString(`{"path":"/etc/dev-agent/config.yaml"}`))
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)

	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rr.Code)
	}
}
