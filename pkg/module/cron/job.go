package cron

import (
	"context"
	"time"

	"github.com/go-co-op/gocron/v2"
)

type Job struct {
	name        string
	definition  gocron.JobDefinition
	task        func(context.Context) error
	maxAttempts int
	baseBackoff time.Duration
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
