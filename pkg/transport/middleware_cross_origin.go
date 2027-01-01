package transport

import "net/http"

type CrossOriginProtectionOption func(*http.CrossOriginProtection) error

// WithCrossOriginTrustedOrigin trusts requests whose Origin header exactly
// matches the given origin (for example "https://example.com").
func WithCrossOriginTrustedOrigin(origin string) CrossOriginProtectionOption {
	return func(c *http.CrossOriginProtection) error {
		return c.AddTrustedOrigin(origin)
	}
}

// WithCrossOriginBypassPattern permits all requests matching the given
// [http.ServeMux] pattern without cross-origin checks.
func WithCrossOriginBypassPattern(pattern string) CrossOriginProtectionOption {
	return func(c *http.CrossOriginProtection) error {
		c.AddInsecureBypassPattern(pattern)
		return nil
	}
}

// WithCrossOriginDenyHandler sets the handler invoked when a request is
// rejected by cross-origin protection.
func WithCrossOriginDenyHandler(handler http.Handler) CrossOriginProtectionOption {
	return func(c *http.CrossOriginProtection) error {
		c.SetDenyHandler(handler)
		return nil
	}
}

// CrossOriginProtection returns middleware that rejects non-safe cross-origin
// browser requests using [http.CrossOriginProtection].
func CrossOriginProtection(options ...CrossOriginProtectionOption) (Middleware, error) {
	protection := http.NewCrossOriginProtection()

	for _, option := range options {
		if err := option(protection); err != nil {
			return nil, err
		}
	}

	return func(next http.Handler) http.Handler {
		return protection.Handler(next)
	}, nil
}
