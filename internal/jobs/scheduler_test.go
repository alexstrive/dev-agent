package jobs_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"dev-agent/internal/jobs"
)

type fakeRunner struct {
	delay time.Duration
	fail  bool

	mu           sync.Mutex
	unitRunning  map[string]int
	maxUnit      map[string]int
	totalRunning int
	maxTotal     int
	order        []string
}

func newFakeRunner(delay time.Duration, fail bool) *fakeRunner {
	return &fakeRunner{
		delay:       delay,
		fail:        fail,
		unitRunning: make(map[string]int),
		maxUnit:     make(map[string]int),
	}
}

func (f *fakeRunner) Run(ctx context.Context, action jobs.Action, unit string) (jobs.RunResult, error) {
	f.mu.Lock()
	f.unitRunning[unit]++
	if f.unitRunning[unit] > f.maxUnit[unit] {
		f.maxUnit[unit] = f.unitRunning[unit]
	}
	f.totalRunning++
	if f.totalRunning > f.maxTotal {
		f.maxTotal = f.totalRunning
	}
	f.order = append(f.order, string(action)+":"+unit)
	f.mu.Unlock()

	defer func() {
		f.mu.Lock()
		f.unitRunning[unit]--
		f.totalRunning--
		f.mu.Unlock()
	}()

	select {
	case <-time.After(f.delay):
	case <-ctx.Done():
		return jobs.RunResult{ExitCode: -1}, ctx.Err()
	}

	if f.fail {
		return jobs.RunResult{ExitCode: 1, Stderr: "failed"}, errors.New("command failed")
	}
	return jobs.RunResult{ExitCode: 0, Stdout: "ok"}, nil
}

func testSchedulerConfig(timeout time.Duration, maxPerUnit int) jobs.Config {
	return jobs.Config{
		CommandTimeout:  timeout,
		MaxPerUnitQueue: maxPerUnit,
		MaxTotalJobs:    100,
		Retention:       time.Hour,
		CleanupInterval: time.Hour,
	}
}

func waitForFinalState(t *testing.T, s *jobs.Scheduler, id string) jobs.Job {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		job, ok := s.Get(id)
		if ok && job.IsFinished() {
			return job
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("job %s did not finish before timeout", id)
	return jobs.Job{}
}

func TestSchedulerSerializesByUnit(t *testing.T) {
	runner := newFakeRunner(80*time.Millisecond, false)
	s := jobs.NewScheduler(testSchedulerConfig(2*time.Second, 10), runner, nil)
	defer s.Close()

	j1, err := s.Enqueue(jobs.ActionRestart, "nginx.service")
	if err != nil {
		t.Fatalf("enqueue j1: %v", err)
	}
	j2, err := s.Enqueue(jobs.ActionStart, "nginx.service")
	if err != nil {
		t.Fatalf("enqueue j2: %v", err)
	}

	_ = waitForFinalState(t, s, j1.ID)
	_ = waitForFinalState(t, s, j2.ID)

	runner.mu.Lock()
	defer runner.mu.Unlock()
	if runner.maxUnit["nginx.service"] != 1 {
		t.Fatalf("expected max concurrency 1 per unit, got %d", runner.maxUnit["nginx.service"])
	}
	if len(runner.order) < 2 || runner.order[0] != "restart:nginx.service" || runner.order[1] != "start:nginx.service" {
		t.Fatalf("expected FIFO order, got %#v", runner.order)
	}
}

func TestSchedulerAllowsCrossUnitParallel(t *testing.T) {
	runner := newFakeRunner(120*time.Millisecond, false)
	s := jobs.NewScheduler(testSchedulerConfig(2*time.Second, 10), runner, nil)
	defer s.Close()

	j1, err := s.Enqueue(jobs.ActionRestart, "nginx.service")
	if err != nil {
		t.Fatalf("enqueue j1: %v", err)
	}
	j2, err := s.Enqueue(jobs.ActionRestart, "sshd.service")
	if err != nil {
		t.Fatalf("enqueue j2: %v", err)
	}
	_ = waitForFinalState(t, s, j1.ID)
	_ = waitForFinalState(t, s, j2.ID)

	runner.mu.Lock()
	defer runner.mu.Unlock()
	if runner.maxTotal < 2 {
		t.Fatalf("expected parallel execution across units, maxTotal=%d", runner.maxTotal)
	}
}

func TestSchedulerQueueFull(t *testing.T) {
	runner := newFakeRunner(250*time.Millisecond, false)
	s := jobs.NewScheduler(testSchedulerConfig(2*time.Second, 1), runner, nil)
	defer s.Close()

	j1, err := s.Enqueue(jobs.ActionStart, "nginx.service")
	if err != nil {
		t.Fatalf("enqueue first job: %v", err)
	}
	_, err = s.Enqueue(jobs.ActionStop, "nginx.service")
	if !errors.Is(err, jobs.ErrUnitQueueFull) {
		t.Fatalf("expected ErrUnitQueueFull, got %v", err)
	}
	_ = waitForFinalState(t, s, j1.ID)
}

func TestSchedulerTimeout(t *testing.T) {
	runner := newFakeRunner(250*time.Millisecond, false)
	s := jobs.NewScheduler(testSchedulerConfig(50*time.Millisecond, 10), runner, nil)
	defer s.Close()

	j, err := s.Enqueue(jobs.ActionRestart, "nginx.service")
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	finished := waitForFinalState(t, s, j.ID)
	if finished.State != jobs.StateTimedOut {
		t.Fatalf("expected timed out state, got %s", finished.State)
	}
}
