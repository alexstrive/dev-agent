package jobs

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"
)

type Scheduler struct {
	runner Runner
	cfg    Config
	clock  func() time.Time

	mu           sync.RWMutex
	jobs         map[string]*Job
	unitQueues   map[string][]string
	unitWorkers  map[string]bool
	unitPending  map[string]int
	queuedCount  int
	runningCount int

	observer Observer
	stopCh   chan struct{}
	wg       sync.WaitGroup
}

func NewScheduler(cfg Config, runner Runner, observer Observer) *Scheduler {
	if cfg.CleanupInterval <= 0 {
		cfg.CleanupInterval = time.Minute
	}
	s := &Scheduler{
		runner:      runner,
		cfg:         cfg,
		clock:       time.Now,
		jobs:        make(map[string]*Job),
		unitQueues:  make(map[string][]string),
		unitWorkers: make(map[string]bool),
		unitPending: make(map[string]int),
		observer:    observer,
		stopCh:      make(chan struct{}),
	}
	s.wg.Add(1)
	go s.cleanupLoop()
	return s
}

func (s *Scheduler) Close() {
	close(s.stopCh)
	s.wg.Wait()
}

func (s *Scheduler) Enqueue(action Action, unit string) (Job, error) {
	if _, err := ParseAction(string(action)); err != nil {
		return Job{}, err
	}

	now := s.clock()
	id := nextJobID(now)

	s.mu.Lock()
	s.pruneLocked(now)
	if len(s.jobs) >= s.cfg.MaxTotalJobs {
		s.mu.Unlock()
		return Job{}, ErrJobStoreFull
	}
	if s.unitPending[unit] >= s.cfg.MaxPerUnitQueue {
		s.mu.Unlock()
		return Job{}, ErrUnitQueueFull
	}

	job := &Job{
		ID:       id,
		Unit:     unit,
		Action:   action,
		State:    StateQueued,
		QueuedAt: now,
	}
	s.jobs[id] = job
	s.unitQueues[unit] = append(s.unitQueues[unit], id)
	s.unitPending[unit]++
	s.queuedCount++

	startWorker := !s.unitWorkers[unit]
	if startWorker {
		s.unitWorkers[unit] = true
	}
	inflight, queued := s.runningCount, s.queuedCount
	jobCopy := copyJob(job)
	s.mu.Unlock()

	s.observeQueue(inflight, queued)
	if startWorker {
		go s.runUnitWorker(unit)
	}
	return jobCopy, nil
}

func (s *Scheduler) Get(jobID string) (Job, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	job, ok := s.jobs[jobID]
	if !ok {
		return Job{}, false
	}
	return copyJob(job), true
}

func (s *Scheduler) runUnitWorker(unit string) {
	for {
		s.mu.Lock()
		queue := s.unitQueues[unit]
		if len(queue) == 0 {
			delete(s.unitWorkers, unit)
			s.mu.Unlock()
			return
		}

		jobID := queue[0]
		s.unitQueues[unit] = queue[1:]
		job := s.jobs[jobID]

		start := s.clock()
		job.State = StateRunning
		job.StartedAt = &start
		s.queuedCount--
		s.runningCount++
		inflight, queued := s.runningCount, s.queuedCount
		s.mu.Unlock()
		s.observeQueue(inflight, queued)

		ctx, cancel := context.WithTimeout(context.Background(), s.cfg.CommandTimeout)
		result, runErr := s.runner.Run(ctx, job.Action, job.Unit)
		timedOut := errors.Is(ctx.Err(), context.DeadlineExceeded)
		cancel()

		finish := s.clock()
		duration := finish.Sub(start)

		s.mu.Lock()
		job.FinishedAt = &finish
		if result.ExitCode != 0 || runErr != nil {
			exitCode := result.ExitCode
			job.ExitCode = &exitCode
		} else {
			exitCode := 0
			job.ExitCode = &exitCode
		}
		job.Stdout = result.Stdout
		job.Stderr = result.Stderr

		if timedOut {
			job.State = StateTimedOut
			job.Error = context.DeadlineExceeded.Error()
		} else if runErr != nil {
			job.State = StateFailed
			job.Error = runErr.Error()
		} else {
			job.State = StateSucceeded
			job.Error = ""
		}

		s.runningCount--
		s.unitPending[unit]--
		if s.unitPending[unit] <= 0 {
			delete(s.unitPending, unit)
		}
		state := job.State
		inflight, queued = s.runningCount, s.queuedCount
		s.mu.Unlock()

		s.observeAction(job.Action, state, duration)
		s.observeQueue(inflight, queued)
	}
}

func (s *Scheduler) cleanupLoop() {
	defer s.wg.Done()
	ticker := time.NewTicker(s.cfg.CleanupInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			s.mu.Lock()
			s.pruneLocked(s.clock())
			s.mu.Unlock()
		case <-s.stopCh:
			return
		}
	}
}

func (s *Scheduler) pruneLocked(now time.Time) {
	for id, job := range s.jobs {
		if !job.IsFinished() || job.FinishedAt == nil {
			continue
		}
		if now.Sub(*job.FinishedAt) > s.cfg.Retention {
			delete(s.jobs, id)
		}
	}

	if len(s.jobs) <= s.cfg.MaxTotalJobs {
		return
	}

	type candidate struct {
		id       string
		finished time.Time
	}
	candidates := make([]candidate, 0, len(s.jobs))
	for id, job := range s.jobs {
		if !job.IsFinished() || job.FinishedAt == nil {
			continue
		}
		candidates = append(candidates, candidate{id: id, finished: *job.FinishedAt})
	}
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].finished.Before(candidates[j].finished)
	})
	for _, c := range candidates {
		if len(s.jobs) <= s.cfg.MaxTotalJobs {
			break
		}
		delete(s.jobs, c.id)
	}
}

func (s *Scheduler) observeAction(action Action, state JobState, duration time.Duration) {
	if s.observer == nil {
		return
	}
	s.observer.ObserveAction(action, state, duration)
}

func (s *Scheduler) observeQueue(inflight int, queued int) {
	if s.observer == nil {
		return
	}
	s.observer.ObserveQueue(inflight, queued)
}
