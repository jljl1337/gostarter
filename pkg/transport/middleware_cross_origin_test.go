package transport

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func newCrossOriginTestMiddleware(t *testing.T, options ...CrossOriginProtectionOption) http.Handler {
	t.Helper()

	middleware, err := CrossOriginProtection(options...)
	if err != nil {
		t.Fatalf("failed to create middleware: %v", err)
	}

	return middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
}

func TestCrossOriginProtection(t *testing.T) {
	t.Run("same-origin allowed", func(t *testing.T) {
		handler := newCrossOriginTestMiddleware(t)

		req := httptest.NewRequest(http.MethodPost, "http://example.com/", nil)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("expected %d, got %d", http.StatusNoContent, rec.Code)
		}
	})

	t.Run("safe method allowed cross-site", func(t *testing.T) {
		handler := newCrossOriginTestMiddleware(t)

		req := httptest.NewRequest(http.MethodGet, "http://example.com/", nil)
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("expected %d, got %d", http.StatusNoContent, rec.Code)
		}
	})

	t.Run("cross-origin rejected", func(t *testing.T) {
		handler := newCrossOriginTestMiddleware(t)

		req := httptest.NewRequest(http.MethodPost, "http://example.com/", nil)
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected %d, got %d", http.StatusForbidden, rec.Code)
		}
	})

	t.Run("trusted origin allowed", func(t *testing.T) {
		handler := newCrossOriginTestMiddleware(t, WithCrossOriginTrustedOrigin("https://trusted.example"))

		req := httptest.NewRequest(http.MethodPost, "http://example.com/", nil)
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		req.Header.Set("Origin", "https://trusted.example")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("expected %d, got %d", http.StatusNoContent, rec.Code)
		}
	})

	t.Run("bypass pattern allowed", func(t *testing.T) {
		handler := newCrossOriginTestMiddleware(t, WithCrossOriginBypassPattern("/public/"))

		req := httptest.NewRequest(http.MethodPost, "http://example.com/public/webhook", nil)
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("expected %d, got %d", http.StatusNoContent, rec.Code)
		}
	})

	t.Run("invalid trusted origin errors", func(t *testing.T) {
		if _, err := CrossOriginProtection(WithCrossOriginTrustedOrigin("example.com")); err == nil {
			t.Fatal("expected an error, got nil")
		}
	})

	t.Run("custom deny handler", func(t *testing.T) {
		denyHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusTeapot)
		})
		handler := newCrossOriginTestMiddleware(t, WithCrossOriginDenyHandler(denyHandler))

		req := httptest.NewRequest(http.MethodPost, "http://example.com/", nil)
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusTeapot {
			t.Fatalf("expected %d, got %d", http.StatusTeapot, rec.Code)
		}
	})
}
