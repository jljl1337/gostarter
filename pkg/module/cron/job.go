package cron

import (
	"context"
	"time"

	"github.com/go-co-op/gocron/v2"
)

type RescheduleMode int

const (
	RescheduleModeSkip RescheduleMode = iota
	RescheduleModeWait
	RescheduleModeStart
)

type Job struct {
	name           string
	definition     gocron.JobDefinition
	task           func(context.Context) error
	maxAttempts    int
	baseBackoff    time.Duration
	rescheduleMode RescheduleMode
}

type CronSchedule struct {
	CronTab     string
	WithSeconds bool
}

type JobOption func(*Job) error

func WithCronSchedule(cronSchedule CronSchedule) JobOption {
	return func(job *Job) error {
		job.definition = gocron.CronJob(cronSchedule.CronTab, cronSchedule.WithSeconds)
		return nil
	}
}

// WithDuration schedules the job at a fixed interval.
func WithDuration(d time.Duration) JobOption {
	return func(job *Job) error {
		job.definition = gocron.DurationJob(d)
		return nil
	}
}

// WithRandomDuration schedules the job at a random interval between min and max.
func WithRandomDuration(min, max time.Duration) JobOption {
	return func(job *Job) error {
		job.definition = gocron.DurationRandomJob(min, max)
		return nil
	}
}

// WithMaxAttempts sets the total number of attempts (first run included).
func WithMaxAttempts(n int) JobOption {
	return func(job *Job) error {
		job.maxAttempts = n
		return nil
	}
}

// WithBaseBackoff sets the delay before the first retry; it doubles on every retry.
func WithBaseBackoff(d time.Duration) JobOption {
	return func(job *Job) error {
		job.baseBackoff = d
		return nil
	}
}

// WithRescheduleMode sets what happens when the job is triggered while a
// previous run is still in progress.
func WithRescheduleMode(mode RescheduleMode) JobOption {
	return func(job *Job) error {
		job.rescheduleMode = mode
		return nil
	}
}
