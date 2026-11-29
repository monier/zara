package controllers

import (
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"zara/api/internal/framework/httpx"
	"zara/api/internal/services"
)

// RouterDeps is everything the router needs, built at the composition root.
type RouterDeps struct {
	Logger     *slog.Logger
	Health     *HealthController
	Auth       *AuthMiddleware
	Config     *ConfigController
	Account    *AuthController
	AdminUsers *AdminUsersController
	// WebApp serves the built single-page app for every path outside /api.
	WebApp http.Handler
}

// NewRouter returns the whole HTTP surface: the API under /api (never shadowed by the web app, and
// answering unknown routes with the envelope) and the web app everywhere else.
//
// Access: health, readiness and config are public; prelogin, register and login are public but
// rate-limited; every other route needs a session, and administration needs Global-ReadWrite.
// Every write needs the anti-forgery header (httpx.CSRFHeader).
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
			v1.Get("/config", deps.Config.Get)

			v1.Group(func(authed chi.Router) {
				authed.Use(deps.Auth.Authenticate)

				authed.Group(func(writes chi.Router) {
					writes.Use(httpx.RequireCSRFHeader)
					writes.Post("/auth/prelogin", deps.Account.Prelogin)
					writes.Post("/auth/register", deps.Account.Register)
					writes.Post("/auth/login", deps.Account.Login)
					writes.Post("/auth/logout", deps.Account.Logout)
					writes.With(deps.Auth.RequireSession).Put("/auth/keys", deps.Account.SetKeys)
				})

				authed.With(deps.Auth.RequireSession).Get("/auth/me", deps.Account.Me)
				authed.With(deps.Auth.RequirePermission(services.PermissionGlobalReadWrite)).Get("/admin/users", deps.AdminUsers.List)
			})
		})
	})

	root.Handle("/*", deps.WebApp)
	return root
}
