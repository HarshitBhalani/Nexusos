package identity

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/nexusos/nexusos/server/internal/access"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/respond"
)

const (
	refreshCookie     = "nx_rt"
	refreshCookiePath = "/api/v1/auth"
)

type Middleware = func(http.Handler) http.Handler

// Guards are the middlewares the routes need, built by the router.
type Guards struct {
	Authenticate  Middleware
	RequireTenant Middleware
	CSRF          Middleware
	Idempotency   Middleware
}

type Handler struct {
	svc          *Service
	log          *slog.Logger
	cookieSecure bool
}

func NewHandler(svc *Service, log *slog.Logger, cookieSecure bool) *Handler {
	return &Handler{svc: svc, log: log, cookieSecure: cookieSecure}
}

func (h *Handler) Routes(r chi.Router, g Guards) {
	r.Route("/auth", func(r chi.Router) {
		r.With(g.Idempotency).Post("/register", h.register)
		r.Post("/register/resend", h.resend)
		r.Post("/register/verify", h.verify)
		r.Post("/login", h.login)
		r.With(g.CSRF).Post("/refresh", h.refresh)
		r.With(g.CSRF).Post("/logout", h.logout)
		r.Post("/password/forgot", h.forgot)
		r.Post("/password/reset", h.reset)
		r.With(g.Authenticate).Post("/switch-tenant", h.switchTenant)
	})
	// Invitation tokens travel in the body, never the URL, so they stay out
	// of access logs.
	r.Route("/invitations", func(r chi.Router) {
		r.Post("/preview", h.previewInvitation)
		r.Post("/accept", h.acceptInvitation)
		r.With(g.Authenticate).Post("/join", h.joinInvitation)
	})
	r.Route("/me", func(r chi.Router) {
		r.Use(g.Authenticate)
		r.Get("/", h.me)
		r.With(g.RequireTenant).Get("/permissions", h.permissions)
		r.With(g.RequireTenant).Get("/branches", h.myBranches)
		r.Get("/preferences", h.preferences)
		r.Put("/preferences", h.updatePreferences)
		r.With(g.RequireTenant).Get("/tables/{key}", h.tablePreferences)
		r.With(g.RequireTenant).Put("/tables/{key}", h.saveTablePreferences)
		r.With(g.RequireTenant).Get("/tours", h.tours)
		r.With(g.RequireTenant).Put("/tours/{key}", h.saveTour)
		r.Get("/sessions", h.sessions)
		r.Delete("/sessions/{id}", h.revokeSession)
		r.Put("/password", h.changePassword)
	})
}

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	respond.Error(w, r, h.log, err)
}

func principal(r *http.Request) access.Principal {
	p, _ := access.PrincipalFrom(r.Context())
	return p
}

func (h *Handler) setRefreshCookie(w http.ResponseWriter, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{Name: refreshCookie, Value: token, Path: refreshCookiePath,
		Expires: expires, MaxAge: int(time.Until(expires).Seconds()),
		HttpOnly: true, Secure: h.cookieSecure, SameSite: http.SameSiteStrictMode})
}

func (h *Handler) clearRefreshCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: refreshCookie, Value: "", Path: refreshCookiePath, MaxAge: -1,
		HttpOnly: true, Secure: h.cookieSecure, SameSite: http.SameSiteStrictMode})
}

func readRefreshCookie(r *http.Request) string {
	c, err := r.Cookie(refreshCookie)
	if err != nil {
		return ""
	}
	return c.Value
}

func (h *Handler) issued(w http.ResponseWriter, status int, out Issued) {
	if out.RefreshToken != "" {
		h.setRefreshCookie(w, out.RefreshToken, out.RefreshExpires)
	}
	w.Header().Set("Cache-Control", "no-store")
	respond.JSON(w, status, out.Session)
}

// ───────────────────────────── Auth ─────────────────────────────

func (h *Handler) register(w http.ResponseWriter, r *http.Request) {
	var in RegisterInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	reg, err := h.svc.Register(r.Context(), in)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSON(w, http.StatusAccepted, reg)
}

type registrationRef struct {
	RegistrationID string `json:"registration_id"`
	Code           string `json:"code"`
}

func parseRegistrationID(raw string) (uuid.UUID, error) {
	id, err := uuid.Parse(raw)
	if err != nil {
		f := httpx.FieldErrors{}
		f.Add("registration_id", "Invalid registration id.")
		return uuid.Nil, f.Err()
	}
	return id, nil
}

func (h *Handler) resend(w http.ResponseWriter, r *http.Request) {
	var in struct {
		RegistrationID string `json:"registration_id"`
	}
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	id, err := parseRegistrationID(in.RegistrationID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	reg, err := h.svc.ResendRegistration(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSON(w, http.StatusAccepted, reg)
}

func (h *Handler) verify(w http.ResponseWriter, r *http.Request) {
	var in registrationRef
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	id, err := parseRegistrationID(in.RegistrationID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out, err := h.svc.VerifyRegistration(r.Context(), id, in.Code)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.issued(w, http.StatusCreated, out)
}

func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	var in LoginInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	out, err := h.svc.Login(r.Context(), in)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.issued(w, http.StatusOK, out)
}

func (h *Handler) refresh(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Refresh(r.Context(), readRefreshCookie(r))
	if err != nil {
		if ae := apperr.From(err); ae.Kind == apperr.KindAuthentication {
			h.clearRefreshCookie(w)
		}
		h.fail(w, r, err)
		return
	}
	h.issued(w, http.StatusOK, out)
}

func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.Logout(r.Context(), readRefreshCookie(r)); err != nil {
		h.fail(w, r, err)
		return
	}
	h.clearRefreshCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) forgot(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email string `json:"email"`
	}
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	if err := h.svc.ForgotPassword(r.Context(), in.Email); err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSON(w, http.StatusAccepted, struct{}{})
}

func (h *Handler) reset(w http.ResponseWriter, r *http.Request) {
	var in ResetInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	if err := h.svc.ResetPassword(r.Context(), in); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) switchTenant(w http.ResponseWriter, r *http.Request) {
	var in struct {
		TenantID string `json:"tenant_id"`
	}
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	tid, err := uuid.Parse(in.TenantID)
	if err != nil {
		h.fail(w, r, apperr.New(apperr.KindAuthorization, "TENANT_ACCESS_DENIED", "You don't have access to this business."))
		return
	}
	p := principal(r)
	out, err := h.svc.SwitchTenant(r.Context(), p.UserID, p.SessionID, tid)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	respond.JSON(w, http.StatusOK, out)
}

// ───────────────────────────── Me ─────────────────────────────

func (h *Handler) me(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	me, err := h.svc.Me(r.Context(), p.UserID, p.TenantID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSON(w, http.StatusOK, me)
}

type myPermissions struct {
	Permissions []string `json:"permissions"`
	IsOwner     bool     `json:"is_owner"`
	AllBranches bool     `json:"all_branches"`
	BranchIDs   []string `json:"branch_ids"`
	// TenantStatus lets the client route to onboarding; EnabledModules
	// decides which workspaces it offers. Everyone needs both, not only
	// holders of tenant.settings.view.
	TenantStatus   string   `json:"tenant_status"`
	EnabledModules []string `json:"enabled_modules"`
}

func (h *Handler) permissions(w http.ResponseWriter, r *http.Request) {
	a, _ := access.From(r.Context())
	out := myPermissions{Permissions: a.Perms.Keys(), IsOwner: a.Perms.IsOwner(),
		AllBranches: a.Perms.AllBranches(), BranchIDs: a.Perms.BranchIDs()}
	if out.Permissions == nil {
		out.Permissions = []string{}
	}
	if out.BranchIDs == nil {
		out.BranchIDs = []string{}
	}
	out.TenantStatus = a.TenantStatus
	modules, err := h.svc.EnabledModules(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out.EnabledModules = modules
	respond.JSON(w, http.StatusOK, out)
}

func (h *Handler) myBranches(w http.ResponseWriter, r *http.Request) {
	a, _ := access.From(r.Context())
	list, err := h.svc.MyBranches(r.Context(), a.Perms.AllBranches(), a.Perms.BranchIDs(),
		r.URL.Query().Get("all") == "true")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSON(w, http.StatusOK, list)
}

func (h *Handler) preferences(w http.ResponseWriter, r *http.Request) {
	p, err := h.svc.Preferences(r.Context(), principal(r).UserID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSON(w, http.StatusOK, p)
}

func (h *Handler) updatePreferences(w http.ResponseWriter, r *http.Request) {
	var in PreferencesUpdate
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	p, err := h.svc.UpdatePreferences(r.Context(), principal(r).UserID, in)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSON(w, http.StatusOK, p)
}

func (h *Handler) sessions(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	list, err := h.svc.Sessions(r.Context(), p.UserID, p.SessionID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSON(w, http.StatusOK, list)
}

func (h *Handler) revokeSession(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLUUID(r, "id")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if err := h.svc.RevokeSession(r.Context(), principal(r).UserID, id); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) changePassword(w http.ResponseWriter, r *http.Request) {
	var in ChangePasswordInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	p := principal(r)
	if err := h.svc.ChangePassword(r.Context(), p.UserID, p.SessionID, in); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) tablePreferences(w http.ResponseWriter, r *http.Request) {
	p, err := h.svc.TablePreferences(r.Context(), chi.URLParam(r, "key"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSON(w, http.StatusOK, p)
}

func (h *Handler) saveTablePreferences(w http.ResponseWriter, r *http.Request) {
	var in TablePreferencesInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	p, err := h.svc.SaveTablePreferences(r.Context(), chi.URLParam(r, "key"), in)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSON(w, http.StatusOK, p)
}

func (h *Handler) tours(w http.ResponseWriter, r *http.Request) {
	t, err := h.svc.Tours(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSON(w, http.StatusOK, t)
}

func (h *Handler) saveTour(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Status string `json:"status"`
	}
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	t, err := h.svc.SaveTour(r.Context(), chi.URLParam(r, "key"), in.Status)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSON(w, http.StatusOK, t)
}

// ───────────────────────────── Invitations ─────────────────────────────

func (h *Handler) previewInvitation(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token string `json:"token"`
	}
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	out, err := h.svc.PreviewInvitation(r.Context(), in.Token)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	respond.JSON(w, http.StatusOK, out)
}

func (h *Handler) acceptInvitation(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token string `json:"token"`
		AcceptInvitationInput
	}
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	out, err := h.svc.AcceptInvitation(r.Context(), in.Token, in.AcceptInvitationInput)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.issued(w, http.StatusCreated, out)
}

func (h *Handler) joinInvitation(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token string `json:"token"`
	}
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	p := principal(r)
	out, err := h.svc.JoinInvitation(r.Context(), p.UserID, p.SessionID, in.Token)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	respond.JSON(w, http.StatusOK, out)
}
