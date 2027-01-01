package cron

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/go-co-op/gocron/v2"

	"github.com/jljl1337/gostarter/pkg/generator"
	"github.com/jljl1337/gostarter/pkg/log"
)

const (
	DefaultMaxAttempts = 1
	DefaultBaseBackoff = time.Second
)

type Service struct {
	scheduler gocron.Scheduler

	mu      sync.Mutex
	running bool
}

func NewService() (*Service, error) {
	scheduler, err := gocron.NewScheduler()
	if err != nil {
		return nil, fmt.Errorf("failed to create scheduler: %w", err)
	}

	return &Service{
		scheduler: scheduler,
	}, nil
}

func (s *Service) AddJob(name string, task func(context.Context) error, options ...JobOption) error {
	if name == "" {
		return fmt.Errorf("job name cannot be empty")
	}

	if task == nil {
		return fmt.Errorf("task cannot be nil")
	}

	job := &Job{
		name:           name,
		task:           task,
		maxAttempts:    DefaultMaxAttempts,
		baseBackoff:    DefaultBaseBackoff,
		rescheduleMode: RescheduleModeSkip,
	}

	for _, option := range options {
		if err := option(job); err != nil {
			return fmt.Errorf("failed to apply job option: %w", err)
		}
	}

	if job.maxAttempts < 1 {
		job.maxAttempts = DefaultMaxAttempts
	}

	if job.baseBackoff < 0 {
		job.baseBackoff = DefaultBaseBackoff
	}

	schedulerOptions := make([]gocron.JobOption, 0, 1)
	switch job.rescheduleMode {
	case RescheduleModeSkip:
		schedulerOptions = append(schedulerOptions, gocron.WithSingletonMode(gocron.LimitModeReschedule))
	case RescheduleModeWait:
		schedulerOptions = append(schedulerOptions, gocron.WithSingletonMode(gocron.LimitModeWait))
	case RescheduleModeStart:
		// No singleton mode: overlapping runs start immediately.
	default:
		return fmt.Errorf("invalid reschedule mode: %d", job.rescheduleMode)
	}

	_, err := s.scheduler.NewJob(
		job.definition,
		gocron.NewTask(func(ctx context.Context) error {
			return s.process(ctx, job)
		}),
		schedulerOptions...,
	)
	if err != nil {
		return fmt.Errorf("failed to add cron job: %w", err)
	}

	return nil
}

// process runs one cron execution until it succeeds, exhausts its attempts, or
// the context is cancelled. Results are only logged, never persisted.
func (s *Service) process(ctx context.Context, job *Job) error {
	failedAttempts := 0

	for {
		taskErr := safeCall(ctx, job.task)

		if taskErr == nil {
			log.Infof("Cron job %q succeeded after %d attempt(s)", job.name, failedAttempts+1)
			return nil
		}

		if ctx.Err() != nil {
			// interrupted by shutdown: not a real failure
			return nil
		}

		failedAttempts++
		if failedAttempts >= job.maxAttempts {
			log.Errorf("Cron job %q failed after %d attempt(s): %v", job.name, failedAttempts, taskErr)
			return taskErr
		}

		delay := generator.Backoff(job.baseBackoff, failedAttempts)
		log.Warnf("Cron job %q failed, retrying in %s (attempt %d/%d): %v", job.name, delay, failedAttempts, job.maxAttempts, taskErr)

		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
	}
}

func safeCall(ctx context.Context, task func(context.Context) error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("task panic: %v", r)
		}
	}()
	return task(ctx)
}

func (s *Service) start() {
	s.scheduler.Start()
	s.mu.Lock()
	s.running = true
	s.mu.Unlock()
}

func (s *Service) isRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

func (s *Service) stop(ctx context.Context) error {
	s.mu.Lock()
	s.running = false
	s.mu.Unlock()
	return s.scheduler.ShutdownWithContext(ctx)
}
