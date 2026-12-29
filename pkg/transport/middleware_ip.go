package transport

import (
	"context"
	"net"
	"net/http"
	"strings"
)

type clientIPContextKey struct{}

// ClientIPFromContext returns the client IP address stored in the context by
// an IP extraction middleware. The boolean is false if no IP was extracted.
func ClientIPFromContext(ctx context.Context) (string, bool) {
	ip, ok := ctx.Value(clientIPContextKey{}).(string)
	return ip, ok
}

// ClientIPFromRemoteAddr returns middleware that extracts the client IP from
// the connection's remote address.
func ClientIPFromRemoteAddr() Middleware {
	return extractClientIP(func(r *http.Request) string {
		return clientIPFromRemoteAddr(r.RemoteAddr)
	})
}

// ClientIPFromXForwardedFor returns middleware that extracts the first valid
// client IP from the X-Forwarded-For header. Only use this middleware when the
// server is behind a trusted proxy, because clients can spoof the header.
func ClientIPFromXForwardedFor() Middleware {
	return ClientIPFromHeader("X-Forwarded-For")
}

// ClientIPFromXRealIP returns middleware that extracts the first valid client
// IP from the X-Real-IP header. Only use this middleware when the server is
// behind a trusted proxy, because clients can spoof the header.
func ClientIPFromXRealIP() Middleware {
	return ClientIPFromHeader("X-Real-IP")
}

// ClientIPFromHeader returns middleware that extracts the first valid IP from
// the named header, including comma-separated values. Only use this middleware
// with headers set by a trusted proxy, because clients can spoof headers.
func ClientIPFromHeader(name string) Middleware {
	return extractClientIP(func(r *http.Request) string {
		return clientIPFromHeader(r, name)
	})
}

func extractClientIP(extract func(*http.Request) string) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, ok := ClientIPFromContext(r.Context()); !ok {
				if ip := extract(r); ip != "" {
					ctx := context.WithValue(r.Context(), clientIPContextKey{}, ip)
					r = r.WithContext(ctx)
				}
			}

			next.ServeHTTP(w, r)
		})
	}
}

func clientIPFromHeader(r *http.Request, name string) string {
	for _, value := range r.Header.Values(name) {
		for candidate := range strings.SplitSeq(value, ",") {
			if ip := parseClientIP(candidate); ip != "" {
				return ip
			}
		}
	}

	return ""
}

func clientIPFromRemoteAddr(remoteAddr string) string {
	if host, _, err := net.SplitHostPort(strings.TrimSpace(remoteAddr)); err == nil {
		return parseClientIP(host)
	}

	return parseClientIP(remoteAddr)
}

func parseClientIP(value string) string {
	ip := strings.TrimSpace(value)
	if net.ParseIP(ip) == nil {
		return ""
	}

	return ip
}
