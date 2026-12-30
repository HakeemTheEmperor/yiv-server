// Package web is the HTTP layer: router, middleware, and handlers. It is the
// outermost layer and depends on the services below it (decisions/0009). For
// now it exposes only a health check; routes grow in later build steps.
package web

import "net/http"

// Router builds the application's http.Handler. Dependencies (services, auth)
// will be threaded through here as the API grows.
func Router() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", handleHealthz)
	return mux
}

// handleHealthz is a liveness probe: it always returns 200.
func handleHealthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}
