package jobs

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"
)

type Action string

const (
	ActionStart   Action = "start"
	ActionStop    Action = "stop"
	ActionRestart Action = "restart"
)

type JobState string

const (
	StateQueued    JobState = "queued"
	StateRunning   JobState = "running"
	StateSucceeded JobState = "succeeded"
	StateFailed    JobState = "failed"
	StateTimedOut  JobState = "timed_out"
	StateRejected  JobState = "rejected"
)

type Job struct {
	ID         string     `json:"job_id"`
	Unit       string     `json:"unit"`
	Action     Action     `json:"action"`
	State      JobState   `json:"state"`
	QueuedAt   time.Time  `json:"queued_at"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	ExitCode   *int       `json:"exit_code,omitempty"`
	Stdout     string     `json:"stdout,omitempty"`
	Stderr     string     `json:"stderr,omitempty"`
	Error      string     `json:"error,omitempty"`
}

type RunResult struct {
	ExitCode int
	Stdout   string
	Stderr   string
}

type Runner interface {
	Run(ctx context.Context, action Action, unit string) (RunResult, error)
}

type Observer interface {
	ObserveAction(action Action, state JobState, duration time.Duration)
	ObserveQueue(inflight int, queued int)
}

type Config struct {
	CommandTimeout  time.Duration
	MaxPerUnitQueue int
	MaxTotalJobs    int
	Retention       time.Duration
	CleanupInterval time.Duration
}

var (
	ErrUnitQueueFull = errors.New("unit queue full")
	ErrJobStoreFull  = errors.New("job store full")
	ErrInvalidAction = errors.New("invalid action")
)

func ParseAction(raw string) (Action, error) {
	switch Action(raw) {
	case ActionStart, ActionStop, ActionRestart:
		return Action(raw), nil
	default:
		return "", fmt.Errorf("%w: %s", ErrInvalidAction, raw)
	}
}

func (j Job) IsFinished() bool {
	switch j.State {
	case StateSucceeded, StateFailed, StateTimedOut, StateRejected:
		return true
	default:
		return false
	}
}

func copyJob(j *Job) Job {
	cp := *j
	if j.StartedAt != nil {
		t := *j.StartedAt
		cp.StartedAt = &t
	}
	if j.FinishedAt != nil {
		t := *j.FinishedAt
		cp.FinishedAt = &t
	}
	if j.ExitCode != nil {
		code := *j.ExitCode
		cp.ExitCode = &code
	}
	return cp
}

var idSeq uint64

func nextJobID(now time.Time) string {
	return fmt.Sprintf("job-%d-%06d", now.UnixNano(), atomic.AddUint64(&idSeq, 1))
}
