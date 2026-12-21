package transport

import (
	"net/http"
)

type Router interface {
	Route() []Route
}

type Route struct {
	Pattern string
	Handler http.Handler
}

func HealthCheckRoute() Route {
	return Route{
		Pattern: "/health",
		Handler: HealthCheckHandler(),
	}
}

func HealthCheckHandler() http.Handler {
	return TextHandler(http.StatusOK, "OK")
}

func JSONRoute(pattern string, statusCode int, body any) Route {
	return Route{
		Pattern: pattern,
		Handler: JSONHandler(statusCode, body),
	}
}

func JSONHandler(statusCode int, body any) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		WriteJSON(w, statusCode, body)
	})
}

func TextRoute(pattern string, statusCode int, body string) Route {
	return Route{
		Pattern: pattern,
		Handler: TextHandler(statusCode, body),
	}
}

func TextHandler(statusCode int, body string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		WriteText(w, statusCode, body)
	})
}
