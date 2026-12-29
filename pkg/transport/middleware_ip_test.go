package transport

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func extractedClientIP(middleware Middleware, req *http.Request) string {
	var got string
	handler := middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, _ = ClientIPFromContext(r.Context())
	}))
	handler.ServeHTTP(httptest.NewRecorder(), req)

	return got
}

func TestClientIPFromRemoteAddr(t *testing.T) {
	tests := []struct {
		name       string
		remoteAddr string
		want       string
	}{
		{name: "ipv4 with port", remoteAddr: "192.0.2.1:1234", want: "192.0.2.1"},
		{name: "ipv6 with port", remoteAddr: "[2001:db8::1]:443", want: "2001:db8::1"},
		{name: "ipv4 without port", remoteAddr: "198.51.100.4", want: "198.51.100.4"},
		{name: "malformed", remoteAddr: "not-an-ip:1234", want: ""},
		{name: "empty", remoteAddr: "", want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = tt.remoteAddr

			if got := extractedClientIP(ClientIPFromRemoteAddr(), req); got != tt.want {
				t.Errorf("expected %q, got %q", tt.want, got)
			}
		})
	}
}

func TestClientIPFromHeader(t *testing.T) {
	tests := []struct {
		name   string
		header string
		values []string
		want   string
	}{
		{
			name:   "single x-forwarded-for",
			header: "X-Forwarded-For",
			values: []string{"203.0.113.9"},
			want:   "203.0.113.9",
		},
		{
			name:   "multiple x-forwarded-for",
			header: "X-Forwarded-For",
			values: []string{"203.0.113.9, 70.41.3.18"},
			want:   "203.0.113.9",
		},
		{
			name:   "spaced x-forwarded-for",
			header: "X-Forwarded-For",
			values: []string{" 203.0.113.9 , 70.41.3.18 "},
			want:   "203.0.113.9",
		},
		{
			name:   "invalid entry before valid entry",
			header: "X-Forwarded-For",
			values: []string{"unknown, 203.0.113.9, 70.41.3.18"},
			want:   "203.0.113.9",
		},
		{
			name:   "multiple header values",
			header: "X-Forwarded-For",
			values: []string{"invalid", "2001:db8::1, 70.41.3.18"},
			want:   "2001:db8::1",
		},
		{
			name:   "invalid entry",
			header: "X-Forwarded-For",
			values: []string{"invalid"},
			want:   "",
		},
		{
			name:   "missing header",
			header: "X-Forwarded-For",
			want:   "",
		},
		{
			name:   "x-real-ip",
			header: "X-Real-IP",
			values: []string{"198.51.100.7"},
			want:   "198.51.100.7",
		},
		{
			name:   "custom header",
			header: "CF-Connecting-IP",
			values: []string{"192.0.2.44"},
			want:   "192.0.2.44",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			for _, value := range tt.values {
				req.Header.Add(tt.header, value)
			}

			var middleware Middleware
			switch tt.header {
			case "X-Forwarded-For":
				middleware = ClientIPFromXForwardedFor()
			case "X-Real-IP":
				middleware = ClientIPFromXRealIP()
			default:
				middleware = ClientIPFromHeader(tt.header)
			}

			if got := extractedClientIP(middleware, req); got != tt.want {
				t.Errorf("expected %q, got %q", tt.want, got)
			}
		})
	}
}

func TestClientIPMiddlewarePriority(t *testing.T) {
	middleware := CreateStack(
		ClientIPFromXForwardedFor(),
		ClientIPFromXRealIP(),
		ClientIPFromRemoteAddr(),
	)

	tests := []struct {
		name       string
		xff        string
		xRealIP    string
		remoteAddr string
		want       string
	}{
		{
			name:       "x-forwarded-for wins",
			xff:        "203.0.113.9",
			xRealIP:    "198.51.100.7",
			remoteAddr: "192.0.2.1:1234",
			want:       "203.0.113.9",
		},
		{
			name:       "x-real-ip fallback",
			xRealIP:    "198.51.100.7",
			remoteAddr: "192.0.2.1:1234",
			want:       "198.51.100.7",
		},
		{
			name:       "remote address fallback",
			remoteAddr: "192.0.2.1:1234",
			want:       "192.0.2.1",
		},
		{
			name:       "invalid header falls through",
			xff:        "invalid",
			xRealIP:    "198.51.100.7",
			remoteAddr: "192.0.2.1:1234",
			want:       "198.51.100.7",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = tt.remoteAddr
			if tt.xff != "" {
				req.Header.Set("X-Forwarded-For", tt.xff)
			}
			if tt.xRealIP != "" {
				req.Header.Set("X-Real-IP", tt.xRealIP)
			}

			if got := extractedClientIP(middleware, req); got != tt.want {
				t.Errorf("expected %q, got %q", tt.want, got)
			}
		})
	}
}

func TestClientIPWithoutMiddleware(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	req.RemoteAddr = "192.0.2.1:1234"

	if ip, ok := ClientIPFromContext(req.Context()); ok || ip != "" {
		t.Errorf("expected no IP, got %q (ok=%t)", ip, ok)
	}
}
