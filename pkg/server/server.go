package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/jljl1337/gostarter/pkg/log"
)

const DefaultGracefulShutdownTimeout = 30 * time.Second

type Named interface {
	Name() string
}

type Lifecycle interface {
	Named

	// Start must return once the component is ready. The context only governs
	// the startup phase: it is cancelled when a shutdown signal is received,
	// and must NOT be retained for background work. Long-running goroutines
	// should use a context the component creates itself and cancels in Stop.
	//
	// Stop may be called after a failed or interrupted Start, so it must
	// tolerate partially initialised state.
	Start(context.Context) error

	// Stop releases the component's resources. The context carries the
	// graceful shutdown deadline.
	Stop(context.Context) error
}

// Failable is optionally implemented by lifecycles that can fail after Start has
// returned (for example an HTTP server whose Serve loop dies). A value received
// on the channel takes the whole server down gracefully.
type Failable interface {
	Failed() <-chan error
}

type Option func(*Server) error

// WithGracefulShutdownTimeout sets the shared deadline for stopping all
// lifecycles. Non-positive values are rejected.
func WithGracefulShutdownTimeout(d time.Duration) Option {
	return func(s *Server) error {
		if d <= 0 {
			return fmt.Errorf("graceful shutdown timeout must be positive, got %s", d)
		}
		s.gracefulShutdownTimeout = d
		return nil
	}
}

type Server struct {
	lifecycleList           []Lifecycle
	gracefulShutdownTimeout time.Duration
	stopOnce                sync.Once
}

// NewServer creates a server that starts lifecycles in the given order and
// stops them in reverse order.
func NewServer(lifecycleList []Lifecycle, optionList ...Option) (*Server, error) {
	if lifecycleList == nil {
		return nil, fmt.Errorf("lifecycle list cannot be nil")
	}

	if len(lifecycleList) == 0 {
		return nil, fmt.Errorf("lifecycle list cannot be empty")
	}

	s := &Server{
		lifecycleList:           lifecycleList,
		gracefulShutdownTimeout: DefaultGracefulShutdownTimeout,
	}

	for _, option := range optionList {
		if err := option(s); err != nil {
			return nil, fmt.Errorf("failed to apply server option: %w", err)
		}
	}

	return s, nil
}

// Start starts every lifecycle in order and blocks until SIGINT/SIGTERM is
// received or a Failable lifecycle reports a failure. It then stops every
// lifecycle in reverse order and returns any error.
//
// A signal received during startup cancels the context passed to the
// lifecycles. If a lifecycle fails to start (or startup is interrupted), the
// lifecycles from the failed one back to the first one are stopped and an
// error is returned. It returns an error rather than panicking so the caller
// decides how to exit.
func (s *Server) Start() error {
	sigCtx, stopSignal := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignal()

	// After the first signal, restore default signal behaviour so a second
	// Ctrl+C force-kills the process if something hangs.
	go func() {
		<-sigCtx.Done()
		stopSignal()
	}()

	// 1. Start lifecycles in order.
	for i, lc := range s.lifecycleList {
		// A signal may have arrived while the previous lifecycle was starting.
		// This one hasn't started, so roll back from the previous one.
		if err := sigCtx.Err(); err != nil {
			return errors.Join(
				fmt.Errorf("startup interrupted before lifecycle %q: %w", lc.Name(), context.Cause(sigCtx)),
				s.rollback(i-1),
			)
		}

		log.Infof("Starting lifecycle %q", lc.Name())

		if err := lc.Start(sigCtx); err != nil {
			// Roll back from the failed one (index i) down to the first one.
			return errors.Join(
				fmt.Errorf("failed to start lifecycle %q: %w", lc.Name(), err),
				s.rollback(i),
			)
		}
	}

	// A signal may have arrived while the last lifecycle was starting.
	if sigCtx.Err() != nil {
		log.Infof("Shutdown signal received during startup")
		return s.Stop()
	}

	// 2. Wait for a signal or a runtime failure from any Failable lifecycle.
	failCh, stopWatching := s.watchFailures()
	defer stopWatching()

	var runErr error
	select {
	case <-sigCtx.Done():
		log.Infof("Shutdown signal received")
	case runErr = <-failCh:
		log.Errorf("Lifecycle failed, shutting down: %v", runErr)
	}

	// 3. Graceful shutdown in reverse order.
	return errors.Join(runErr, s.Stop())
}

// Stop stops every lifecycle in reverse order. It is safe to call multiple
// times; only the first call does the work.
func (s *Server) Stop() error {
	var err error
	s.stopOnce.Do(func() {
		err = s.rollback(len(s.lifecycleList) - 1)
	})
	return err
}

// watchFailures fans in the Failed channels of all [Failable] lifecycles. The
// returned function stops the forwarding goroutines.
func (s *Server) watchFailures() (<-chan error, func()) {
	failCh := make(chan error, 1)
	done := make(chan struct{})

	for _, lc := range s.lifecycleList {
		f, ok := lc.(Failable)
		if !ok {
			continue
		}

		go func(name string, ch <-chan error) {
			select {
			case err, ok := <-ch:
				if !ok {
					return
				}
				select {
				case failCh <- fmt.Errorf("lifecycle %q failed: %w", name, err):
				default: // another failure is already pending
				}
			case <-done:
			}
		}(lc.Name(), f.Failed())
	}

	return failCh, func() { close(done) }
}

// rollback stops lifecycles from index `from` down to 0 using a fresh
// shutdown context (never the startup context, which may already be cancelled).
func (s *Server) rollback(from int) error {
	ctx, cancel := context.WithTimeout(context.Background(), s.gracefulShutdownTimeout)
	defer cancel()
	return s.stopLifecycles(ctx, from)
}

// stopLifecycles stops lifecycles from index `from` down to 0. It keeps going
// on failure so every lifecycle gets a chance to clean up.
func (s *Server) stopLifecycles(ctx context.Context, from int) error {
	var errs []error
	for i := from; i >= 0; i-- {
		lc := s.lifecycleList[i]
		log.Infof("Stopping lifecycle %q", lc.Name())

		if err := lc.Stop(ctx); err != nil {
			errs = append(errs, fmt.Errorf("failed to stop lifecycle %q: %w", lc.Name(), err))
		}
	}
	return errors.Join(errs...)
}
