package restful

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jljl1337/gostarter/pkg/log"
	"github.com/jljl1337/gostarter/pkg/transport"
)

const (
	DefaultPort    = 3000
	DefaultAPIPath = "/api"
)

// Controller is an HTTP server that implements server.Lifecycle (and server.Failable).
type Controller struct {
	httpServer     *http.Server
	ip             string
	port           int
	socketPath     string
	socketPerm     os.FileMode
	rootHandler    http.Handler
	rootMux        *http.ServeMux
	rootMiddleware transport.Middleware
	apiPath        string
	apiHandler     http.Handler
	apiMux         *http.ServeMux
	apiMiddleware  transport.Middleware
	errCh          chan error

	ready             atomic.Bool
	readinessCheckers []ReadinessChecker
	readinessTimeout  time.Duration
}

func NewController(options ...ControllerOption) (*Controller, error) {
	s := &Controller{
		rootMux:          http.NewServeMux(),
		apiPath:          DefaultAPIPath,
		apiMux:           http.NewServeMux(),
		port:             DefaultPort,
		errCh:            make(chan error, 1),
		readinessTimeout: DefaultReadinessTimeout,
	}

	for _, option := range options {
		if err := option(s); err != nil {
			return nil, fmt.Errorf("failed to apply restful controller option: %w", err)
		}
	}

	if s.rootHandler == nil {
		if s.apiHandler == nil {
			s.apiHandler = s.apiMux
		}

		if s.apiMiddleware != nil {
			s.apiHandler = s.apiMiddleware(s.apiHandler)
		}

		s.rootMux.Handle(s.apiPath+"/", http.StripPrefix(s.apiPath, s.apiHandler))

		s.rootHandler = s.rootMux
	}

	if s.rootMiddleware != nil {
		s.rootHandler = s.rootMiddleware(s.rootHandler)
	}

	s.httpServer = &http.Server{
		Handler: s.rootHandler,
	}

	return s, nil
}

type ControllerOption func(*Controller) error

func WithIP(ip string) ControllerOption {
	return func(s *Controller) error {
		if ip == "" {
			log.Warnf("Given IP address is empty, this option is no-op and the server will listen on all interfaces.")
		}

		s.ip = ip
		return nil
	}
}

// WithPort makes the server listen on a TCP port. Ignored if a socket path is set.
func WithPort(port int) ControllerOption {
	return func(s *Controller) error {
		if port < 0 || port > 65535 {
			return fmt.Errorf("invalid port %d", port)
		}
		s.port = port
		return nil
	}
}

// WithSocket makes the server listen on a unix socket instead of a TCP port.
// A zero perm leaves the socket's default permissions untouched.
func WithSocket(path string, perm os.FileMode) ControllerOption {
	return func(s *Controller) error {
		if path == "" {
			return fmt.Errorf("socket path must not be empty")
		}
		s.socketPath = path
		s.socketPerm = perm
		return nil
	}
}

func WithRootSite(siteFS fs.FS) ControllerOption {
	siteRouter := transport.NewSiteRouter("/", siteFS)
	return WithRootRouter(siteRouter)
}

func WithRootHandler(handler http.Handler) ControllerOption {
	return func(s *Controller) error {
		if handler == nil {
			log.Warnf("Given root handler is nil, this option is no-op and the server will use the default mux.")
		}

		s.rootHandler = handler
		return nil
	}
}

func WithRootRouter(routers ...transport.Router) ControllerOption {
	var routes []transport.Route
	for _, r := range routers {
		routes = append(routes, r.Route()...)
	}

	return WithRootRoute(routes...)
}

func WithRootRoute(routes ...transport.Route) ControllerOption {
	return func(s *Controller) error {
		if len(routes) == 0 {
			log.Warnf("Given routes is empty, this option is no-op and the root mux will not be populated.")
		}

		for _, handler := range routes {
			s.rootMux.Handle(handler.Pattern, handler.Handler)
		}

		return nil
	}
}

func WithRootMiddleware(middlewares ...transport.Middleware) ControllerOption {
	return func(s *Controller) error {
		if middlewares == nil {
			log.Warnf("Given middlewares is nil, this option is no-op and the root mux will not be wrapped.")
		}

		if len(middlewares) == 0 {
			log.Warnf("Given middlewares is empty, this option is no-op and the root mux will not be wrapped.")
		}

		s.rootMiddleware = transport.CreateStack(middlewares...)
		return nil
	}
}

// WithAPIPath sets the base path under which all API routes are mounted.
func WithAPIPath(path string) ControllerOption {
	return func(s *Controller) error {
		path = strings.TrimSuffix(path, "/")
		if path == "" {
			log.Warnf("Given API path is empty, the server will mount API routes at the root.")
		}

		s.apiPath = path
		return nil
	}
}

func WithAPIJSONRoute(pattern string, statusCode int, body any) ControllerOption {
	return WithAPIRoute(transport.JSONRoute(pattern, statusCode, body))
}

func WithAPITextRoute(pattern string, statusCode int, body string) ControllerOption {
	return WithAPIRoute(transport.TextRoute(pattern, statusCode, body))
}

func WithAPIHandler(handler http.Handler) ControllerOption {
	return func(s *Controller) error {
		if handler == nil {
			log.Warnf("Given API handler is nil, this option is no-op and the API mux will be used as the handler.")
		}

		s.apiHandler = handler
		return nil
	}
}

func WithAPIRouter(routers ...transport.Router) ControllerOption {
	var routes []transport.Route
	for _, r := range routers {
		routes = append(routes, r.Route()...)
	}

	return WithAPIRoute(routes...)
}

func WithAPIRoute(routes ...transport.Route) ControllerOption {
	return func(s *Controller) error {
		if len(routes) == 0 {
			log.Warnf("Given API routes is empty, this option is no-op and the API mux will not be populated.")
		}

		for _, handler := range routes {
			s.apiMux.Handle(handler.Pattern, handler.Handler)
		}

		return nil
	}
}

// WithAPIMiddleware wraps the API handler with the given middleware.
func WithAPIMiddleware(middlewares ...transport.Middleware) ControllerOption {
	return func(s *Controller) error {
		if middlewares == nil {
			log.Warnf("Given middlewares is nil, this option is no-op and the API mux will not be wrapped.")
		}

		if len(middlewares) == 0 {
			log.Warnf("Given middlewares is empty, this option is no-op and the API mux will not be wrapped.")
		}

		s.apiMiddleware = transport.CreateStack(middlewares...)
		return nil
	}
}

func (s *Controller) Name() string {
	return "restful"
}

// Start binds the listener and serves in the background. It returns once the
// listener is bound. Failures of the serve loop after that are reported on
// the channel returned by Failed.
func (s *Controller) Start(ctx context.Context) error {
	listener, err := s.listener(ctx)
	if err != nil {
		return err
	}

	s.ready.Store(true)

	go func() {
		log.Infof("http server listening on %s", listener.Addr())
		defer s.ready.Store(false)
		if err := s.httpServer.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.errCh <- err // buffered, size 1
		}
	}()

	return nil
}

// Stop gracefully drains connections until ctx expires, then forces them closed.
// It is a no-op if Start never got as far as creating the http server.
func (s *Controller) Stop(ctx context.Context) error {
	s.ready.Store(false)

	if s.httpServer == nil {
		return nil
	}

	if err := s.httpServer.Shutdown(ctx); err != nil {
		_ = s.httpServer.Close() // force-close whatever is still open
		return fmt.Errorf("graceful shutdown failed: %w", err)
	}
	return nil
}

// Failed receives an error if the serve loop dies after Start has returned.
func (s *Controller) Failed() <-chan error { return s.errCh }

func (s *Controller) listener(ctx context.Context) (net.Listener, error) {
	var lc net.ListenConfig

	// Listen on TCP port by default if no socket path is set.
	if s.socketPath == "" {
		addr := s.ip + ":" + strconv.Itoa(s.port)
		l, err := lc.Listen(ctx, "tcp", addr)
		if err != nil {
			return nil, fmt.Errorf("failed to listen on %q: %w", addr, err)
		}

		return l, nil
	}

	// Listen on unix socket if specified.

	// Remove a stale socket file left by a previous run.
	if err := os.Remove(s.socketPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("failed to remove stale socket %q: %w", s.socketPath, err)
	}

	l, err := lc.Listen(ctx, "unix", s.socketPath)
	if err != nil {
		return nil, fmt.Errorf("failed to listen on socket %q: %w", s.socketPath, err)
	}

	if s.socketPerm != 0 {
		if err := os.Chmod(s.socketPath, s.socketPerm); err != nil {
			_ = l.Close()
			return nil, fmt.Errorf("failed to chmod socket %q: %w", s.socketPath, err)
		}
	}

	return l, nil
}
