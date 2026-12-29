package transport

import (
	"net/http"
	"time"

	"github.com/jljl1337/gostarter/pkg/log"
)

// responseWriter wraps http.ResponseWriter to capture status code
type responseWriter struct {
	http.ResponseWriter
	statusCode int
}

func (rw *responseWriter) WriteHeader(code int) {
	rw.statusCode = code
	rw.ResponseWriter.WriteHeader(code)
}

// Logging middleware logs all requests
func Logging(skipPaths ...string) Middleware {
	skipPathSet := make(map[string]bool)
	for _, path := range skipPaths {
		skipPathSet[path] = true
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if skipPathSet[r.URL.Path] {
				next.ServeHTTP(w, r)
				return
			}

			start := time.Now()

			// Create a response writer wrapper to capture status code
			wrapped := &responseWriter{ResponseWriter: w, statusCode: http.StatusOK}

			next.ServeHTTP(wrapped, r)

			duration := time.Since(start)
			ip, ok := ClientIPFromContext(r.Context())
			if !ok {
				ip = "unknown"
			}

			log.Infof(
				"%-6s %d %s %s %s",
				r.Method,
				wrapped.statusCode,
				r.RequestURI,
				duration,
				ip,
			)
		})
	}
}
