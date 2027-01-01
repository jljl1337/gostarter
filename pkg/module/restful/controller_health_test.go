package restful

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type fakeChecker struct {
	name  string
	ready func(ctx context.Context) error
}

func (c fakeChecker) Name() string { return c.name }

func (c fakeChecker) Ready(ctx context.Context) error {
	if c.ready == nil {
		return nil
	}
	return c.ready(ctx)
}

func newTestController(t *testing.T, options ...ControllerOption) *Controller {
	t.Helper()

	controller, err := NewController(options...)
	if err != nil {
		t.Fatalf("NewController() error = %v", err)
	}
	return controller
}

func doRequest(controller *Controller, method, target string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	controller.httpServer.Handler.ServeHTTP(recorder, httptest.NewRequest(method, target, nil))
	return recorder
}

func TestLivezReturnsOK(t *testing.T) {
	controller := newTestController(t,
		WithRootLivezRoute(),
		WithRootReadyzRoute(fakeChecker{
			name: "database",
			ready: func(ctx context.Context) error {
				return errors.New("database is down")
			},
		}),
	)

	recorder := doRequest(controller, http.MethodGet, "/livez")
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET /livez status = %d, want %d", recorder.Code, http.StatusOK)
	}

	var body healthResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode /livez response: %v", err)
	}
	if body.Status != "ok" {
		t.Fatalf("/livez status = %q, want ok", body.Status)
	}
}

func TestReadyzReturnsServiceUnavailableBeforeStart(t *testing.T) {
	controller := newTestController(t, WithRootReadyzRoute())

	recorder := doRequest(controller, http.MethodGet, "/readyz")
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET /readyz status = %d, want %d", recorder.Code, http.StatusServiceUnavailable)
	}
}

func TestReadyzReturnsOKWhenAllChecksPass(t *testing.T) {
	controller := newTestController(t,
		WithRootReadyzRoute(
			fakeChecker{name: "database"},
			fakeChecker{name: "queue"},
		),
	)
	controller.ready.Store(true)

	recorder := doRequest(controller, http.MethodGet, "/readyz")
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET /readyz status = %d, want %d", recorder.Code, http.StatusOK)
	}

	var body healthResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode /readyz response: %v", err)
	}
	if body.Status != "ok" {
		t.Fatalf("/readyz status = %q, want ok", body.Status)
	}
	if body.Checks["database"] != "ok" || body.Checks["queue"] != "ok" {
		t.Fatalf("/readyz checks = %v, want all ok", body.Checks)
	}
}

func TestReadyzReturnsServiceUnavailableWhenCheckFails(t *testing.T) {
	controller := newTestController(t,
		WithRootReadyzRoute(
			fakeChecker{
				name: "database",
				ready: func(ctx context.Context) error {
					return errors.New("connection refused")
				},
			},
			fakeChecker{name: "queue"},
		),
	)
	controller.ready.Store(true)

	recorder := doRequest(controller, http.MethodGet, "/readyz")
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET /readyz status = %d, want %d", recorder.Code, http.StatusServiceUnavailable)
	}

	var body healthResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode /readyz response: %v", err)
	}
	if body.Status != "unavailable" {
		t.Fatalf("/readyz status = %q, want unavailable", body.Status)
	}
	if body.Checks["database"] != "connection refused" {
		t.Fatalf("/readyz database check = %q, want connection refused", body.Checks["database"])
	}
	if body.Checks["queue"] != "ok" {
		t.Fatalf("/readyz queue check = %q, want ok", body.Checks["queue"])
	}
}

func TestReadyzTimesOutHungCheck(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })

	controller := newTestController(t,
		WithRootReadyzRoute(fakeChecker{
			name: "slow",
			ready: func(ctx context.Context) error {
				<-release
				return ctx.Err()
			},
		}),
		WithReadinessTimeout(20*time.Millisecond),
	)
	controller.ready.Store(true)

	start := time.Now()
	recorder := doRequest(controller, http.MethodGet, "/readyz")
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("GET /readyz took %s, expected prompt timeout", elapsed)
	}
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET /readyz status = %d, want %d", recorder.Code, http.StatusServiceUnavailable)
	}
	if !strings.Contains(recorder.Body.String(), context.DeadlineExceeded.Error()) {
		t.Fatalf("GET /readyz body = %s, want deadline exceeded", recorder.Body.String())
	}
}

func TestHealthRoutesAreNotUnderAPIPath(t *testing.T) {
	controller := newTestController(t, WithRootLivezRoute(), WithRootReadyzRoute())

	if recorder := doRequest(controller, http.MethodGet, "/api/livez"); recorder.Code != http.StatusNotFound {
		t.Fatalf("GET /api/livez status = %d, want %d", recorder.Code, http.StatusNotFound)
	}
	if recorder := doRequest(controller, http.MethodGet, "/api/health"); recorder.Code != http.StatusNotFound {
		t.Fatalf("GET /api/health status = %d, want %d", recorder.Code, http.StatusNotFound)
	}
}

func TestHealthRouteOptionsRejectInvalidCheckers(t *testing.T) {
	if _, err := NewController(WithRootReadyzRoute(nil)); err == nil {
		t.Fatal("NewController() with nil checker error = nil, want error")
	}

	if _, err := NewController(WithRootReadyzRoute(
		fakeChecker{name: "database"},
		fakeChecker{name: "database"},
	)); err == nil {
		t.Fatal("NewController() with duplicate checker name error = nil, want error")
	}

	if _, err := NewController(WithReadinessTimeout(0)); err == nil {
		t.Fatal("NewController() with zero readiness timeout error = nil, want error")
	}
}

func TestReadyzTracksControllerLifecycle(t *testing.T) {
	controller := newTestController(t,
		WithPort(0),
		WithRootReadyzRoute(fakeChecker{name: "database"}),
	)

	if err := controller.Start(context.Background()); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	t.Cleanup(func() {
		_ = controller.Stop(context.Background())
	})

	if recorder := doRequest(controller, http.MethodGet, "/readyz"); recorder.Code != http.StatusOK {
		t.Fatalf("GET /readyz after Start status = %d, want %d", recorder.Code, http.StatusOK)
	}

	if err := controller.Stop(context.Background()); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
	if recorder := doRequest(controller, http.MethodGet, "/readyz"); recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET /readyz after Stop status = %d, want %d", recorder.Code, http.StatusServiceUnavailable)
	}
}
