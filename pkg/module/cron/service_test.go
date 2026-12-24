package cron

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestProcessRetriesUntilSuccess(t *testing.T) {
	attempts := 0
	err := (&Service{}).process(context.Background(), &Job{
		name: "retry-success",
		task: func(ctx context.Context) error {
			attempts++
			if attempts < 3 {
				return errors.New("transient failure")
			}
			return nil
		},
		maxAttempts: 3,
		baseBackoff: time.Millisecond,
	})

	if err != nil {
		t.Fatalf("expected success, got error: %v", err)
	}
	if attempts != 3 {
		t.Fatalf("expected 3 attempts, got %d", attempts)
	}
}

func TestProcessFailsAfterMaxAttempts(t *testing.T) {
	errTest := errors.New("permanent failure")
	attempts := 0
	err := (&Service{}).process(context.Background(), &Job{
		name: "retry-failure",
		task: func(ctx context.Context) error {
			attempts++
			return errTest
		},
		maxAttempts: 2,
		baseBackoff: time.Millisecond,
	})

	if !errors.Is(err, errTest) {
		t.Fatalf("expected error %v, got %v", errTest, err)
	}
	if attempts != 2 {
		t.Fatalf("expected 2 attempts, got %d", attempts)
	}
}

func TestProcessRecoversFromPanic(t *testing.T) {
	attempts := 0
	err := (&Service{}).process(context.Background(), &Job{
		name: "panic-recovery",
		task: func(ctx context.Context) error {
			attempts++
			if attempts == 1 {
				panic("boom")
			}
			return nil
		},
		maxAttempts: 2,
		baseBackoff: time.Millisecond,
	})

	if err != nil {
		t.Fatalf("expected success after panic recovery, got error: %v", err)
	}
	if attempts != 2 {
		t.Fatalf("expected 2 attempts, got %d", attempts)
	}
}

func TestProcessStopsOnContextCancellationDuringBackoff(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	attempts := 0
	start := time.Now()
	err := (&Service{}).process(ctx, &Job{
		name: "context-cancel",
		task: func(ctx context.Context) error {
			attempts++
			time.AfterFunc(10*time.Millisecond, cancel)
			return errors.New("failure")
		},
		maxAttempts: 3,
		baseBackoff: time.Hour,
	})

	if err != nil {
		t.Fatalf("expected nil on cancellation, got error: %v", err)
	}
	if attempts != 1 {
		t.Fatalf("expected 1 attempt, got %d", attempts)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("expected prompt return on cancellation, took %s", elapsed)
	}
}

func TestAddJobValidatesName(t *testing.T) {
	err := (&Service{}).AddJob("", func(ctx context.Context) error {
		return nil
	})
	if err == nil {
		t.Fatal("expected an error for empty job name")
	}
}

func TestWithRescheduleMode(t *testing.T) {
	tests := []struct {
		name string
		mode RescheduleMode
	}{
		{name: "skip", mode: RescheduleModeSkip},
		{name: "wait", mode: RescheduleModeWait},
		{name: "start", mode: RescheduleModeStart},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			job := &Job{}
			if err := WithRescheduleMode(tt.mode)(job); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if job.rescheduleMode != tt.mode {
				t.Fatalf("expected mode %d, got %d", tt.mode, job.rescheduleMode)
			}
		})
	}
}

func TestAddJobRejectsInvalidRescheduleMode(t *testing.T) {
	err := (&Service{}).AddJob(
		"invalid-mode",
		func(ctx context.Context) error {
			return nil
		},
		WithRescheduleMode(RescheduleMode(99)),
	)
	if err == nil {
		t.Fatal("expected an error for invalid reschedule mode")
	}
}

func TestDurationOptions(t *testing.T) {
	job := &Job{}
	if err := WithDuration(time.Second)(job); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if job.definition == nil {
		t.Fatal("expected duration definition to be set")
	}

	job = &Job{}
	if err := WithRandomDuration(time.Second, 2*time.Second)(job); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if job.definition == nil {
		t.Fatal("expected random duration definition to be set")
	}
}

func TestAddJobRejectsInvalidDuration(t *testing.T) {
	noop := func(ctx context.Context) error {
		return nil
	}

	s, err := NewService()
	if err != nil {
		t.Fatalf("failed to create service: %v", err)
	}

	if err := s.AddJob("invalid-duration", noop, WithDuration(0)); err == nil {
		t.Fatal("expected an error for zero duration")
	}

	if err := s.AddJob("invalid-random-duration", noop, WithRandomDuration(time.Second, time.Second)); err == nil {
		t.Fatal("expected an error for invalid random duration range")
	}
}
