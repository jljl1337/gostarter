package transport

import (
	"net/http"
	"strconv"
	"strings"
)

const (
	DefaultAllowedOrigins = "*"
	DefaultAllowedMethods = "GET, POST, PUT, PATCH, DELETE, OPTIONS"
	DefaultAllowedHeaders = "Accept, Authorization, Content-Type"
	DefaultMaxAgeMin      = 600
)

type CORSConfig struct {
	AllowedOrigins   []string // If empty, defaults to "*"
	AllowedMethods   []string // If empty, defaults to "GET, POST, PUT, PATCH, DELETE, OPTIONS"
	AllowedHeaders   []string // If empty, defaults to "Accept, Authorization, Content-Type"
	AllowCredentials bool
	MaxAgeMin        int // If zero or negative, defaults to 600 (10 minutes)
}

type CORSOption func(*CORSConfig)

func WithCORSAllowedOrigins(origins ...string) CORSOption {
	return func(cfg *CORSConfig) {
		cfg.AllowedOrigins = append([]string(nil), origins...)
	}
}

func WithCORSAllowedMethods(methods ...string) CORSOption {
	return func(cfg *CORSConfig) {
		cfg.AllowedMethods = append([]string(nil), methods...)
	}
}

func WithCORSAllowedHeaders(headers ...string) CORSOption {
	return func(cfg *CORSConfig) {
		cfg.AllowedHeaders = append([]string(nil), headers...)
	}
}

func WithCORSAllowCredentials(allow bool) CORSOption {
	return func(cfg *CORSConfig) {
		cfg.AllowCredentials = allow
	}
}

func WithCORSMaxAgeMin(min int) CORSOption {
	return func(cfg *CORSConfig) {
		cfg.MaxAgeMin = min
	}
}

// CORS middleware sets the appropriate CORS headers and handles preflight
// OPTIONS requests. See [CORSConfig] for available fields and options.
func CORS(options ...CORSOption) Middleware {
	var cfg CORSConfig
	for _, option := range options {
		option(&cfg)
	}

	originsValue := DefaultAllowedOrigins
	if len(cfg.AllowedOrigins) > 0 {
		originsValue = strings.Join(cfg.AllowedOrigins, ", ")
	}

	methodsValue := DefaultAllowedMethods
	if len(cfg.AllowedMethods) > 0 {
		methodsValue = strings.Join(cfg.AllowedMethods, ", ")
	}

	headersValue := DefaultAllowedHeaders
	if len(cfg.AllowedHeaders) > 0 {
		headersValue = strings.Join(cfg.AllowedHeaders, ", ")
	}

	allowCredentialsValue := "false"
	if cfg.AllowCredentials {
		allowCredentialsValue = "true"
	}

	maxAgeMin := DefaultMaxAgeMin
	if cfg.MaxAgeMin > 0 {
		maxAgeMin = cfg.MaxAgeMin
	}
	maxAgeMinValue := strconv.Itoa(maxAgeMin)

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Set CORS headers
			w.Header().Set("Access-Control-Allow-Origin", originsValue)
			w.Header().Set("Access-Control-Allow-Methods", methodsValue)
			w.Header().Set("Access-Control-Allow-Headers", headersValue)
			w.Header().Set("Access-Control-Allow-Credentials", allowCredentialsValue)
			w.Header().Set("Access-Control-Max-Age", maxAgeMinValue)

			// Handle preflight OPTIONS requests
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}

			// Proceed with the next handler
			next.ServeHTTP(w, r)
		})
	}
}
