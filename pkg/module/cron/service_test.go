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
