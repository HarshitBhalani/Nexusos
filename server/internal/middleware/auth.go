package middleware

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/nexusos/nexusos/server/internal/access"
	"github.com/nexusos/nexusos/server/internal/audit"
	"github.com/nexusos/nexusos/server/internal/auth"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/respond"
	"github.com/nexusos/nexusos/server/internal/tenancy"
)

// ClientInfo records the caller's IP and user agent for rate limits, sessions
// and audit. X-Forwarded-For is honoured only from trusted proxies, reading
// right to left and stopping at the first untrusted hop.
func ClientInfo(trusted []netip.Prefix) func(http.Handler) http.Handler {
	isTrusted := func(a netip.Addr) bool {
		return slices.ContainsFunc(trusted, func(p netip.Prefix) bool { return p.Contains(a) })
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := remoteIP(r.RemoteAddr)
			if ip.IsValid() && isTrusted(ip) {
				hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
				for i := len(hops) - 1; i >= 0; i-- {
					hop, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
					if err != nil {
						break
					}
					ip = hop.Unmap()
					if !isTrusted(ip) {
						break
					}
				}
			}
			ctx := audit.WithClient(r.Context(), audit.Client{IP: ip, UserAgent: r.UserAgent()})
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func remoteIP(remoteAddr string) netip.Addr {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	a, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	return a.Unmap()
}

type RevocationFunc func(ctx context.Context, claims auth.AccessClaims) (bool, error)

func unauthenticated(code, msg string) error {
	return apperr.New(apperr.KindAuthentication, code, msg)
}

// Authenticate requires a valid bearer access token of a live session and
// puts the Principal in the context.
func Authenticate(tokens *auth.TokenIssuer, revoked RevocationFunc, log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := r.Header.Get("Authorization")
			raw, ok := strings.CutPrefix(h, "Bearer ")
			if !ok || raw == "" {
				respond.Error(w, r, log, unauthenticated("UNAUTHENTICATED", "Sign in to continue."))
				return
			}
			claims, err := tokens.Parse(raw)
			if errors.Is(err, auth.ErrTokenExpired) {
				respond.Error(w, r, log, unauthenticated("TOKEN_EXPIRED", "Your access token has expired."))
				return
			}
			if err != nil {
				respond.Error(w, r, log, unauthenticated("UNAUTHENTICATED", "Sign in to continue."))
				return
			}
			userID, err := claims.UserID()
			if err != nil {
				respond.Error(w, r, log, unauthenticated("UNAUTHENTICATED", "Sign in to continue."))
				return
			}
			isRevoked, err := revoked(r.Context(), claims)
			if err != nil {
				respond.Error(w, r, log, apperr.New(apperr.KindUnavailable, "SERVICE_UNAVAILABLE",
					"The service is temporarily unavailable.").WithCause(err))
				return
			}
			if isRevoked {
				respond.Error(w, r, log, unauthenticated("SESSION_REVOKED", "This session was signed out. Please sign in again."))
				return
			}
			p := access.Principal{UserID: userID, SessionID: claims.SessionID, PermsVersion: claims.PermsVersion}
			if claims.TenantID != nil && claims.MembershipID != nil {
				p.TenantID, p.MembershipID = *claims.TenantID, *claims.MembershipID
			}
			next.ServeHTTP(w, r.WithContext(access.WithPrincipal(r.Context(), p)))
		})
	}
}

// RequireTenant requires an active tenant in the token, loads the caller's
// access and sets the tenancy context used by WithTenantTx. Must run after
// Authenticate.
func RequireTenant(loader *access.Loader, log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p, ok := access.PrincipalFrom(r.Context())
			if !ok {
				respond.Error(w, r, log, unauthenticated("UNAUTHENTICATED", "Sign in to continue."))
				return
			}
			if grantHdr := strings.TrimSpace(r.Header.Get("X-Support-Grant-ID")); grantHdr != "" {
				grantID, err := uuid.Parse(grantHdr)
				if err != nil {
					respond.Error(w, r, log, apperr.New(apperr.KindAuthorization, "SUPPORT_ACCESS_DENIED",
						"Support access grant is invalid, expired, or revoked."))
					return
				}
				a, err := loader.LoadSupportGrant(r.Context(), grantID, p.UserID, r.Method, r.URL.Path)
				switch {
				case errors.Is(err, access.ErrSupportDenied):
					respond.Error(w, r, log, apperr.New(apperr.KindAuthorization, "SUPPORT_ACCESS_DENIED",
						"Support access grant is invalid, expired, or revoked."))
					return
				case errors.Is(err, access.ErrSupportReadOnly):
					respond.Error(w, r, log, apperr.New(apperr.KindAuthorization, "SUPPORT_READ_ONLY",
						"This support grant is read-only."))
					return
				case errors.Is(err, access.ErrSupportTenantClosed):
					respond.Error(w, r, log, apperr.New(apperr.KindAuthorization, "TENANT_SUSPENDED",
						"This business is closed."))
					return
				case err != nil:
					respond.Error(w, r, log, err)
					return
				}
				ctx := access.WithAccess(r.Context(), a)
				ctx = tenancy.With(ctx, tenancy.Context{
					TenantID:       a.TenantID,
					UserID:         p.UserID,
					SessionID:      p.SessionID,
					SupportGrantID: a.SupportGrantID,
					SupportScope:   a.SupportScope,
				})
				next.ServeHTTP(w, r.WithContext(ctx))
				return
			}
			if p.TenantID == [16]byte{} {
				respond.Error(w, r, log, apperr.New(apperr.KindAuthorization, "TENANT_REQUIRED",
					"Select a business to continue."))
				return
			}
			a, err := loader.Load(r.Context(), p.TenantID, p.UserID, p.MembershipID)
			if errors.Is(err, access.ErrNoMembership) {
				respond.Error(w, r, log, apperr.New(apperr.KindAuthorization, "TENANT_ACCESS_DENIED",
					"You don't have access to this business."))
				return
			}
			if err != nil {
				respond.Error(w, r, log, err)
				return
			}
			switch {
			case a.Status != "active":
				respond.Error(w, r, log, apperr.New(apperr.KindAuthorization, "TENANT_ACCESS_DENIED",
					"You don't have access to this business."))
				return
			case a.TenantStatus != "active" && a.TenantStatus != "onboarding":
				respond.Error(w, r, log, apperr.New(apperr.KindAuthorization, "TENANT_SUSPENDED",
					"This business is not active."))
				return
			case a.PermsVersion != p.PermsVersion:
				// Roles changed since the token was issued: the client refreshes.
				respond.Error(w, r, log, unauthenticated("TOKEN_STALE", "Your permissions changed. Refresh your session."))
				return
			}
			ctx := access.WithAccess(r.Context(), a)
			ctx = tenancy.With(ctx, tenancy.Context{TenantID: p.TenantID, UserID: p.UserID, MembershipID: p.MembershipID, SessionID: p.SessionID})
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// RequirePermission requires a permission in the active tenant. Branch-level
// checks happen in the handler, which knows the branch.
func RequirePermission(key string, log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			a, ok := access.From(r.Context())
			if !ok || !a.Perms.Has(key) {
				respond.Error(w, r, log, apperr.New(apperr.KindAuthorization, "FORBIDDEN",
					"You don't have permission to do this.").WithDetails(map[string]any{"permission": key}))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// CSRF protects cookie-authenticated endpoints: the request must carry
// X-Requested-With: nexusos (not settable cross-site without CORS approval)
// and, when present, an allowed Origin.
func CSRF(allowedOrigins []string, log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ok := r.Header.Get("X-Requested-With") == "nexusos"
			if origin := r.Header.Get("Origin"); ok && origin != "" {
				ok = slices.Contains(allowedOrigins, origin) || sameOrigin(r, origin)
			}
			if !ok {
				respond.Error(w, r, log, apperr.New(apperr.KindAuthorization, "CSRF_CHECK_FAILED",
					"The request was blocked by a security check."))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// sameOrigin accepts requests from the origin serving the API itself
// (the SPA behind the same host via a reverse proxy).
func sameOrigin(r *http.Request, origin string) bool {
	host, ok := strings.CutPrefix(origin, "https://")
	if !ok {
		host, ok = strings.CutPrefix(origin, "http://")
	}
	return ok && host == r.Host
}
