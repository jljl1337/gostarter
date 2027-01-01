package transport

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCORSDefaults(t *testing.T) {
	handler := CORS()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	req := httptest.NewRequest(http.MethodGet, "http://example.com/", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected %d, got %d", http.StatusNoContent, rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != DefaultAllowedOrigins {
		t.Fatalf("expected origin %q, got %q", DefaultAllowedOrigins, got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Methods"); got != DefaultAllowedMethods {
		t.Fatalf("expected methods %q, got %q", DefaultAllowedMethods, got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Headers"); got != DefaultAllowedHeaders {
		t.Fatalf("expected headers %q, got %q", DefaultAllowedHeaders, got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != "false" {
		t.Fatalf("expected credentials %q, got %q", "false", got)
	}
	if got := rec.Header().Get("Access-Control-Max-Age"); got != "600" {
		t.Fatalf("expected max age %q, got %q", "600", got)
	}
}

func TestCORSOptions(t *testing.T) {
	handler := CORS(
		WithCORSAllowedOrigins("https://example.com", "https://other.example"),
		WithCORSAllowedMethods(http.MethodGet, http.MethodPost),
		WithCORSAllowedHeaders("Accept", "Content-Type"),
		WithCORSAllowCredentials(true),
		WithCORSMaxAgeMin(120),
	)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("next handler should not be called for preflight")
	}))

	req := httptest.NewRequest(http.MethodOptions, "http://example.com/", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected %d, got %d", http.StatusNoContent, rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "https://example.com, https://other.example" {
		t.Fatalf("unexpected origin header %q", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Methods"); got != "GET, POST" {
		t.Fatalf("unexpected methods header %q", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Headers"); got != "Accept, Content-Type" {
		t.Fatalf("unexpected headers header %q", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != "true" {
		t.Fatalf("unexpected credentials header %q", got)
	}
	if got := rec.Header().Get("Access-Control-Max-Age"); got != "120" {
		t.Fatalf("unexpected max age header %q", got)
	}
}
