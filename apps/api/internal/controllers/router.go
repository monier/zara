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
	// AdminSettings serves the instance settings (plan section 9.1).
	AdminSettings *AdminSettingsController
	// AdminJobs serves the retention jobs' administration (plan sections 5 and 9.2).
	AdminJobs *AdminJobsController
	// Vaults serves the owner routes and the owner stream (plan sections 5 and 7).
	Vaults *VaultsController
	// SSO serves the single sign-on navigations (plan section 5).
	SSO *SSOController
	// AdminOIDCProviders serves the single sign-on provider administration.
	AdminOIDCProviders *AdminOIDCProvidersController
	// Share serves the viewer routes and the viewer stream (plan sections 5, 6.2 and 7).
	Share *ShareController
	// WebApp serves the built single-page app for every path outside /api.
	WebApp http.Handler
}

// NewRouter returns the whole HTTP surface: the API under /api (never shadowed by the web app, and
// answering unknown routes with the envelope) and the web app everywhere else.
//
// Access: health, readiness, config and the single sign-on navigations are public; prelogin, register and login are public but
// rate-limited; every other route needs a session; vaults need Vault-Read / Vault-Write (and are
// the owner's own), administration needs Global-ReadWrite. An account that must change its password
// reaches only /auth/me, /auth/keys and /auth/logout.
// Every write needs the anti-forgery header (httpx.CSRFHeader).
func NewRouter(deps RouterDeps) http.Handler {
	root := chi.NewRouter()
	root.Use(httpx.SecurityHeaders, httpx.RequestLogger(deps.Logger), httpx.Recoverer(deps.Logger))

	root.Route("/api", func(api chi.Router) {
		// A refused request body is read to its end (bounded by the longest chunk) so the refusal
		// reaches the client instead of a connection reset (httpx.DrainUnreadBody).
		api.Use(httpx.NoStore, httpx.DrainUnreadBody(services.MaxChunkCiphertextSize))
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

			// Single sign-on: browser navigations answered with redirects. The start stores a
			// single-use handshake; the callback consumes it on whichever instance it lands.
			v1.Get("/auth/oidc/{providerId}/start", deps.SSO.Start)
			v1.Get("/auth/oidc/callback", deps.SSO.Callback)

			// Viewer routes: no account, addressed by tag, read-only (no route changes content).
			// hello and unlock are writes of the attempt counters only, behind the anti-forgery
			// header; the viewer session cookie is scoped to the vault's own path.
			v1.Route("/share/{tag}", func(share chi.Router) {
				share.With(httpx.RequireCSRFHeader).Post("/hello", deps.Share.Hello)
				share.With(httpx.RequireCSRFHeader).Post("/unlock", deps.Share.Unlock)
				share.Get("/", deps.Share.Read)
				share.Get("/items/{itemId}", deps.Share.ReadItem)
				share.Get("/items/{itemId}/chunks/{n}", deps.Share.Chunk)
				share.Get("/events", deps.Share.Events)
			})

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

				// Owner routes: Vault-Read for reads, Vault-Write for changes; ownership is the service's.
				// Plan section 5's PATCH /vaults/{id} is PUT (name and expiry together).
				authed.Route("/vaults", func(vaults chi.Router) {
					read := deps.Auth.RequirePermission(services.PermissionVaultRead)
					write := deps.Auth.RequirePermission(services.PermissionVaultWrite)
					vaults.With(read).Get("/", deps.Vaults.List)
					vaults.With(read).Get("/{id}", deps.Vaults.Get)
					vaults.With(read).Get("/{id}/events", deps.Vaults.Events)
					vaults.With(read).Get("/{id}/items/{itemId}", deps.Vaults.GetItem)
					vaults.With(read).Get("/{id}/items/{itemId}/upload", deps.Vaults.Upload)
					vaults.With(read).Get("/{id}/items/{itemId}/chunks/{n}", deps.Vaults.GetChunk)
					vaults.Group(func(writes chi.Router) {
						writes.Use(write, httpx.RequireCSRFHeader)
						writes.Post("/", deps.Vaults.Create)
						writes.Put("/{id}", deps.Vaults.Update)
						writes.Delete("/{id}", deps.Vaults.Delete)
						writes.Post("/{id}/rotate", deps.Vaults.Rotate)
						writes.Post("/{id}/ack", deps.Vaults.Ack)
						writes.Post("/{id}/items", deps.Vaults.CreateItem)
						writes.Put("/{id}/items/order", deps.Vaults.ReorderItems)
						writes.Put("/{id}/items/{itemId}", deps.Vaults.UpdateItem)
						writes.Delete("/{id}/items/{itemId}", deps.Vaults.DeleteItem)
						writes.Put("/{id}/items/{itemId}/chunks/{n}", deps.Vaults.PutChunk)
						writes.Post("/{id}/items/{itemId}/complete", deps.Vaults.Complete)
					})
				})

				// Administration: Global-ReadWrite on every route; writes also need the anti-forgery
				// header. Plan section 5's PATCH routes are PUT (full replacement).
				authed.Route("/admin", func(admin chi.Router) {
					admin.Use(deps.Auth.RequirePermission(services.PermissionGlobalReadWrite))
					admin.Get("/users", deps.AdminUsers.List)
					admin.Get("/settings", deps.AdminSettings.Get)
					admin.Get("/jobs", deps.AdminJobs.List)
					admin.Get("/job-runs", deps.AdminJobs.Runs)
					admin.Get("/job-runs/{id}", deps.AdminJobs.Run)
					admin.Get("/oidc-providers", deps.AdminOIDCProviders.List)
					admin.Group(func(writes chi.Router) {
						writes.Use(httpx.RequireCSRFHeader)
						writes.Post("/users", deps.AdminUsers.Create)
						writes.Put("/users/{id}", deps.AdminUsers.Update)
						writes.Delete("/users/{id}", deps.AdminUsers.Delete)
						writes.Post("/users/{id}/approve", deps.AdminUsers.Approve)
						writes.Post("/users/{id}/reset-password", deps.AdminUsers.ResetPassword)
						writes.Put("/settings", deps.AdminSettings.Put)
						writes.Put("/jobs/{key}", deps.AdminJobs.SetEnabled)
						writes.Post("/jobs/{key}/run", deps.AdminJobs.RunNow)
						writes.Post("/oidc-providers", deps.AdminOIDCProviders.Create)
						writes.Put("/oidc-providers/{id}", deps.AdminOIDCProviders.Update)
						writes.Delete("/oidc-providers/{id}", deps.AdminOIDCProviders.Delete)
					})
				})
			})
		})
	})

	root.Handle("/*", deps.WebApp)
	return root
}
