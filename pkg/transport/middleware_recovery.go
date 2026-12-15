package transport

import (
	"net/http"
)

func Recovery() Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if recovered := recover(); recovered != nil {
					WriteInternalErrorf(w, "server panic: %v", recovered)
				}
			}()

			next.ServeHTTP(w, r)
		})
	}
}
