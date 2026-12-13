// Package httpserver assembles the HTTP router and runs the server.
package httpserver

import (
	"log/slog"
	"net/http"
	"net/netip"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/cors"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nexusos/nexusos/server/api"
	"github.com/nexusos/nexusos/server/internal/access"
	"github.com/nexusos/nexusos/server/internal/auth"
	"github.com/nexusos/nexusos/server/internal/middleware"
	"github.com/nexusos/nexusos/server/internal/modules/identity"
	"github.com/nexusos/nexusos/server/internal/modules/system"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/respond"
)

// maxJSONBody is the default request body cap (doc 14).
const maxJSONBody = 1 << 20

type Deps struct {
	Log            *slog.Logger
	AllowedOrigins []string
	TrustedProxies []netip.Prefix
	RequestTimeout time.Duration
	System         *system.Handler

	Pool     *pgxpool.Pool
	Tokens   *auth.TokenIssuer
	Revoked  middleware.RevocationFunc
	Access   *access.Loader
	Identity *identity.Handler
	// Tenant lists modules whose routes need an authenticated user and an active tenant.
	Tenant []TenantModule
	// Platform lists modules mounted behind authentication for platform admins.
	Platform []PlatformModule
}

// NewRouter builds the full route tree with the standard middleware chain.
func NewRouter(d Deps) http.Handler {
	r := chi.NewRouter()

	r.Use(middleware.RequestID)
	r.Use(middleware.ClientInfo(d.TrustedProxies))
	r.Use(middleware.Recoverer(d.Log))
	r.Use(middleware.AccessLog(d.Log))
	r.Use(middleware.SecurityHeaders)
	r.Use(cors.Handler(cors.Options{
		AllowedOrigins:   d.AllowedOrigins,
		AllowedMethods:   []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete},
		AllowedHeaders:   []string{"Authorization", "Content-Type", "X-Request-ID", "X-Branch-ID", "Idempotency-Key", "If-Match", "X-Requested-With", "Last-Event-ID", "X-Support-Grant-ID"},
		ExposedHeaders:   []string{"X-Request-ID", "ETag", "Retry-After", "Idempotent-Replayed"},
		AllowCredentials: true,
		MaxAge:           600,
	}))
	r.NotFound(func(w http.ResponseWriter, req *http.Request) {
		respond.Error(w, req, d.Log, apperr.NotFound("The requested resource was not found."))
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, req *http.Request) {
		respond.Error(w, req, d.Log, apperr.New(apperr.KindMethodNotAllowed, "METHOD_NOT_ALLOWED",
			"This method is not allowed for the requested resource."))
	})

	d.System.RegisterProbes(r)

	r.Route("/api/v1", func(root chi.Router) {
		// Signed-URL routes (files) bring their own limits and auth; SSE streams
		// are long-lived, so neither wraps with the REST request deadline.
		for _, m := range d.Tenant {
			if p, ok := m.(PublicModule); ok {
				p.PublicRoutes(root)
			}
		}
		if d.Identity != nil {
			authn := middleware.Authenticate(d.Tokens, d.Revoked, d.Log)
			tenant := middleware.RequireTenant(d.Access, d.Log)
			root.Group(func(stream chi.Router) {
				stream.Use(authn, tenant)
				for _, m := range d.Tenant {
					if sm, ok := m.(StreamModule); ok {
						sm.StreamRoutes(stream)
					}
				}
			})
		}
		root.Group(func(api1 chi.Router) {
			api1.Use(middleware.Deadline(d.RequestTimeout))
			api1.Use(middleware.BodyLimit(maxJSONBody))
			api1.Get("/openapi.yaml", serveOpenAPI)
			d.System.RegisterAPI(api1)

			if d.Identity == nil { // system-only router (probe tests)
				return
			}
			authn := middleware.Authenticate(d.Tokens, d.Revoked, d.Log)
			tenant := middleware.RequireTenant(d.Access, d.Log)
			d.Identity.Routes(api1, identity.Guards{
				Authenticate:  authn,
				RequireTenant: tenant,
				CSRF:          middleware.CSRF(d.AllowedOrigins, d.Log),
				Idempotency:   middleware.Idempotency(d.Pool, 24*time.Hour, d.Log),
			})
			api1.Group(func(tr chi.Router) {
				tr.Use(authn, tenant)
				for _, m := range d.Tenant {
					m.Routes(tr)
				}
			})
			api1.Group(func(pr chi.Router) {
				pr.Use(authn)
				for _, m := range d.Platform {
					m.PlatformRoutes(pr)
				}
			})
		})
	})

	return r
}

func serveOpenAPI(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=300")
	_, _ = w.Write(api.OpenAPISpec)
}

// TenantModule registers routes that run after Authenticate and RequireTenant.
type TenantModule interface {
	Routes(r chi.Router)
}

// PublicModule is a TenantModule that also serves unauthenticated routes
// (signed URLs). They are mounted without the JSON body limit.
type PublicModule interface {
	PublicRoutes(r chi.Router)
}

// StreamModule is a TenantModule serving authenticated long-lived streams (SSE)
// without per-request deadline timeouts.
type StreamModule interface {
	StreamRoutes(r chi.Router)
}

// PlatformModule registers routes for platform administrators (no active tenant required).
type PlatformModule interface {
	PlatformRoutes(r chi.Router)
}
