package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dev-agent/internal/api"
	"dev-agent/internal/files"
	"dev-agent/internal/jobs"
	"dev-agent/internal/systemctl"
)

type fakeExecutor struct {
	delayByAction map[string]time.Duration
	failAction    map[string]bool
}

func (f fakeExecutor) Run(ctx context.Context, name string, args ...string) (systemctl.Result, error) {
	if name != "systemctl" || len(args) == 0 {
		return systemctl.Result{ExitCode: 1, Stderr: "invalid command"}, errors.New("invalid command")
	}

	if args[0] == "show" {
		if len(args) < 2 {
			return systemctl.Result{ExitCode: 1, Stderr: "missing unit"}, errors.New("missing unit")
		}
		unit := args[1]
		if unit == "missing.service" {
			return systemctl.Result{ExitCode: 1, Stderr: "Unit missing.service could not be found."}, errors.New("not found")
		}
		out := fmt.Sprintf("Id=%s\nLoadState=loaded\nActiveState=active\nSubState=running\nUnitFileState=enabled\nDescription=Test unit\n", unit)
		return systemctl.Result{ExitCode: 0, Stdout: out}, nil
	}

	action := args[0]
	if d := f.delayByAction[action]; d > 0 {
		select {
		case <-time.After(d):
		case <-ctx.Done():
			return systemctl.Result{ExitCode: -1, Stderr: ctx.Err().Error()}, ctx.Err()
		}
	}
	if f.failAction[action] {
		return systemctl.Result{ExitCode: 1, Stderr: "failed"}, errors.New("command failed")
	}
	return systemctl.Result{ExitCode: 0, Stdout: "ok"}, nil
}

type runnerAdapter struct {
	client *systemctl.Client
}

func (r runnerAdapter) Run(ctx context.Context, action jobs.Action, unit string) (jobs.RunResult, error) {
	res, err := r.client.ExecuteAction(ctx, string(action), unit)
	return jobs.RunResult{ExitCode: res.ExitCode, Stdout: res.Stdout, Stderr: res.Stderr}, err
}

func newTestServer(t *testing.T, exec fakeExecutor, timeout time.Duration, fileService api.FileService) (*httptest.Server, *jobs.Scheduler) {
	t.Helper()
	client := systemctl.NewClient(exec)
	scheduler := jobs.NewScheduler(jobs.Config{
		CommandTimeout:  timeout,
		MaxPerUnitQueue: 10,
		MaxTotalJobs:    100,
		Retention:       time.Hour,
		CleanupInterval: time.Hour,
	}, runnerAdapter{client: client}, nil)
	h := api.NewHandlers(scheduler, client, fileService, slog.Default())
	router := api.NewRouter(h, nil, nil)
	return httptest.NewServer(router), scheduler
}

func decode[T any](t *testing.T, body io.Reader) T {
	t.Helper()
	var out T
	if err := json.NewDecoder(body).Decode(&out); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	return out
}

func waitForJobState(t *testing.T, baseURL string, jobID string) jobs.Job {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get(baseURL + "/v1/jobs/" + jobID)
		if err != nil {
			t.Fatalf("get job: %v", err)
		}
		job := decode[jobs.Job](t, resp.Body)
		_ = resp.Body.Close()
		if job.IsFinished() {
			return job
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("job %s did not finish", jobID)
	return jobs.Job{}
}

func TestIntegrationJobSuccessFailureAndTimeout(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		srv, scheduler := newTestServer(t, fakeExecutor{}, 2*time.Second, nil)
		defer srv.Close()
		defer scheduler.Close()

		resp, err := http.Post(srv.URL+"/v1/units/nginx.service/restart", "application/json", nil)
		if err != nil {
			t.Fatalf("post restart: %v", err)
		}
		if resp.StatusCode != http.StatusAccepted {
			t.Fatalf("expected 202, got %d", resp.StatusCode)
		}
		job := decode[jobs.Job](t, resp.Body)
		_ = resp.Body.Close()

		finished := waitForJobState(t, srv.URL, job.ID)
		if finished.State != jobs.StateSucceeded {
			t.Fatalf("expected succeeded state, got %s", finished.State)
		}
	})

	t.Run("failed", func(t *testing.T) {
		srv, scheduler := newTestServer(t, fakeExecutor{failAction: map[string]bool{"restart": true}}, 2*time.Second, nil)
		defer srv.Close()
		defer scheduler.Close()

		resp, err := http.Post(srv.URL+"/v1/units/nginx.service/restart", "application/json", nil)
		if err != nil {
			t.Fatalf("post restart: %v", err)
		}
		job := decode[jobs.Job](t, resp.Body)
		_ = resp.Body.Close()

		finished := waitForJobState(t, srv.URL, job.ID)
		if finished.State != jobs.StateFailed {
			t.Fatalf("expected failed state, got %s", finished.State)
		}
	})

	t.Run("timeout", func(t *testing.T) {
		srv, scheduler := newTestServer(t, fakeExecutor{delayByAction: map[string]time.Duration{"restart": 200 * time.Millisecond}}, 50*time.Millisecond, nil)
		defer srv.Close()
		defer scheduler.Close()

		resp, err := http.Post(srv.URL+"/v1/units/nginx.service/restart", "application/json", nil)
		if err != nil {
			t.Fatalf("post restart: %v", err)
		}
		job := decode[jobs.Job](t, resp.Body)
		_ = resp.Body.Close()

		finished := waitForJobState(t, srv.URL, job.ID)
		if finished.State != jobs.StateTimedOut {
			t.Fatalf("expected timed_out state, got %s", finished.State)
		}
	})
}

func TestIntegrationStatusEndpoint(t *testing.T) {
	srv, scheduler := newTestServer(t, fakeExecutor{}, 2*time.Second, nil)
	defer srv.Close()
	defer scheduler.Close()

	resp, err := http.Get(srv.URL + "/v1/units/nginx.service/status")
	if err != nil {
		t.Fatalf("get status: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	status := decode[systemctl.UnitStatus](t, resp.Body)
	_ = resp.Body.Close()
	if status.ActiveState != "active" {
		t.Fatalf("unexpected status: %+v", status)
	}
}

func TestIntegrationFileReadWrite(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "config.yaml")
	if err := os.WriteFile(target, []byte("k: v\n"), 0o640); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	fileService, err := files.NewService([]string{root}, 10*1024*1024)
	if err != nil {
		t.Fatalf("new file service: %v", err)
	}

	srv, scheduler := newTestServer(t, fakeExecutor{}, 2*time.Second, fileService)
	defer srv.Close()
	defer scheduler.Close()

	readResp, err := http.Post(srv.URL+"/v1/files/read", "application/json", strings.NewReader(fmt.Sprintf(`{"path":%q}`, target)))
	if err != nil {
		t.Fatalf("read request: %v", err)
	}
	if readResp.StatusCode != http.StatusOK {
		t.Fatalf("expected read status 200, got %d", readResp.StatusCode)
	}
	_ = readResp.Body.Close()

	writeResp, err := http.Post(srv.URL+"/v1/files/write", "application/json", strings.NewReader(fmt.Sprintf(`{"path":%q,"content":"changed: true\n"}`, target)))
	if err != nil {
		t.Fatalf("write request: %v", err)
	}
	if writeResp.StatusCode != http.StatusOK {
		t.Fatalf("expected write status 200, got %d", writeResp.StatusCode)
	}
	_ = writeResp.Body.Close()

	b, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read written file: %v", err)
	}
	if string(b) != "changed: true\n" {
		t.Fatalf("unexpected file content: %q", string(b))
	}
}
