package transport

import "net/http"

type Router interface {
	Route() []Route
}

type Route struct {
	Pattern string
	Handler http.Handler
}
