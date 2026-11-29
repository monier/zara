package controllers

import (
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"zara/api/internal/framework/httpx"
)

// RouterDeps is everything the router needs, built at the composition root.
type RouterDeps struct {
	Logger *slog.Logger
	Health *HealthController
	// WebApp serves the built single-page app for every path outside /api.
	WebApp http.Handler
}

// NewRouter returns the whole HTTP surface: the API under /api (never shadowed by the web app, and
// answering unknown routes with the envelope) and the web app everywhere else.
func NewRouter(deps RouterDeps) http.Handler {
	root := chi.NewRouter()
	root.Use(httpx.SecurityHeaders, httpx.RequestLogger(deps.Logger), httpx.Recoverer(deps.Logger))

	root.Route("/api", func(api chi.Router) {
		api.Use(httpx.NoStore)
		api.NotFound(func(w http.ResponseWriter, _ *http.Request) {
			httpx.Failure(w, http.StatusNotFound, httpx.CodeNotFound, "No such route.")
		})
		api.MethodNotAllowed(func(w http.ResponseWriter, _ *http.Request) {
			httpx.Failure(w, http.StatusMethodNotAllowed, httpx.CodeMethodNotAllowed, "Method not allowed.")
		})

		api.Route("/v1", func(v1 chi.Router) {
			v1.Get("/health", deps.Health.Health)
			v1.Get("/ready", deps.Health.Ready)
		})
	})

	root.Handle("/*", deps.WebApp)
	return root
}
