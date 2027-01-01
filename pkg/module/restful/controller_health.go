package restful

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/jljl1337/gostarter/pkg/log"
	"github.com/jljl1337/gostarter/pkg/transport"
)

const DefaultReadinessTimeout = 2 * time.Second

// ReadinessChecker reports whether a component is ready to serve traffic.
// Implementations should honor the context deadline.
type ReadinessChecker interface {
	Name() string
	Ready(ctx context.Context) error
}

type healthResponse struct {
	Status string            `json:"status"`
	Checks map[string]string `json:"checks,omitempty"`
}

type readinessResult struct {
	index int
	err   error
}

// WithRootLivezRoute registers the root-level liveness probe. /livez always
// reports the HTTP server as alive.
func WithRootLivezRoute() ControllerOption {
	return func(s *Controller) error {
		return WithRootRoute(transport.Route{
			Pattern: "GET /livez",
			Handler: http.HandlerFunc(s.livez),
		})(s)
	}
}

// WithRootReadyzRoute registers the root-level readiness probe. /readyz runs
// all given readiness checkers and reports 503 when the server is not serving
// or any check fails.
func WithRootReadyzRoute(checkers ...ReadinessChecker) ControllerOption {
	return func(s *Controller) error {
		if len(checkers) == 0 {
			log.Warnf("Given readiness checkers is empty, /readyz will only check the HTTP server state.")
		}

		seen := make(map[string]struct{}, len(checkers))
		for _, checker := range checkers {
			if checker == nil {
				return fmt.Errorf("readiness checker cannot be nil")
			}
			name := checker.Name()
			if _, exists := seen[name]; exists {
				return fmt.Errorf("duplicate readiness checker name %q", name)
			}
			seen[name] = struct{}{}
		}

		s.readinessCheckers = checkers
		return WithRootRoute(transport.Route{
			Pattern: "GET /readyz",
			Handler: http.HandlerFunc(s.readyz),
		})(s)
	}
}

// WithReadinessTimeout sets the shared deadline for all readiness checks.
func WithReadinessTimeout(timeout time.Duration) ControllerOption {
	return func(s *Controller) error {
		if timeout <= 0 {
			return fmt.Errorf("readiness timeout must be positive, got %s", timeout)
		}
		s.readinessTimeout = timeout
		return nil
	}
}

func (s *Controller) livez(w http.ResponseWriter, r *http.Request) {
	transport.WriteJSON(w, http.StatusOK, healthResponse{Status: "ok"})
}

func (s *Controller) readyz(w http.ResponseWriter, r *http.Request) {
	if !s.ready.Load() {
		transport.WriteJSON(w, http.StatusServiceUnavailable, healthResponse{
			Status: "unavailable",
			Checks: map[string]string{"server": "not ready"},
		})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), s.readinessTimeout)
	defer cancel()

	ch := make(chan readinessResult, len(s.readinessCheckers))
	for i, checker := range s.readinessCheckers {
		go func(index int, c ReadinessChecker) {
			ch <- readinessResult{index: index, err: c.Ready(ctx)}
		}(i, checker)
	}

	errs := make([]error, len(s.readinessCheckers))
	completed := make([]bool, len(s.readinessCheckers))
	pending := len(s.readinessCheckers)
	for pending > 0 {
		select {
		case result := <-ch:
			errs[result.index] = result.err
			completed[result.index] = true
			pending--
		case <-ctx.Done():
			for i := range errs {
				if !completed[i] {
					errs[i] = ctx.Err()
				}
			}
			pending = 0
		}
	}

	checks := make(map[string]string, len(s.readinessCheckers))
	status := "ok"
	statusCode := http.StatusOK
	for i, checker := range s.readinessCheckers {
		if errs[i] != nil {
			checks[checker.Name()] = errs[i].Error()
			status = "unavailable"
			statusCode = http.StatusServiceUnavailable
			log.Debugf("Readiness check %q failed: %v", checker.Name(), errs[i])
			continue
		}
		checks[checker.Name()] = "ok"
	}

	transport.WriteJSON(w, statusCode, healthResponse{Status: status, Checks: checks})
}
