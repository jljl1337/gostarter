package transport

import (
	"net/http"
	"slices"
)

type Middleware func(http.Handler) http.Handler

// CreateStack creates a middleware stack from the provided list of middleware
// functions. The first middleware in the list will be the outermost, and the
// last middleware will be the innermost.
func CreateStack(middlewareList ...Middleware) Middleware {
	return func(next http.Handler) http.Handler {
		for _, middleware := range slices.Backward(middlewareList) {
			next = middleware(next)
		}

		return next
	}
}
