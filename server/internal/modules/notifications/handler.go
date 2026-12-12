package notifications

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/respond"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
)

type Handler struct {
	svc *Service
	log *slog.Logger
}

func NewHandler(svc *Service, log *slog.Logger) *Handler {
	return &Handler{svc: svc, log: log}
}

func (h *Handler) Routes(r chi.Router) {
	r.Get("/notifications", h.list)
	r.Get("/notifications/unread-count", h.unreadCount)
	r.Post("/notifications/read-all", h.readAll)
	r.Post("/notifications/{id}/read", h.markRead)
	r.Post("/notifications/{id}/archive", h.archive)
	r.Get("/notifications/preferences", h.preferences)
	r.Put("/notifications/preferences", h.updatePreferences)
	r.Post("/notifications/devices", h.registerDevice)
	r.Delete("/notifications/devices/{token}", h.revokeDevice)
}

// StreamRoutes registers the long-lived SSE endpoint outside per-request deadlines.
func (h *Handler) StreamRoutes(r chi.Router) {
	r.Get("/events/stream", h.stream)
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var f ListFilter
	if raw := strings.TrimSpace(q.Get("cursor")); raw != "" {
		c, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || c < 1 {
			respond.Error(w, r, h.log, rowops.FieldErr("cursor", "Invalid cursor."))
			return
		}
		f.Cursor = &c
	}
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		l, err := strconv.Atoi(raw)
		if err != nil || l < 1 {
			respond.Error(w, r, h.log, rowops.FieldErr("limit", "Invalid limit."))
			return
		}
		f.Limit = l
	}
	f.UnreadOnly = q.Get("unread_only") == "true"
	f.Archived = q.Get("archived") == "true"

	items, meta, err := h.svc.List(r.Context(), f)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSONWithMeta(w, http.StatusOK, items, meta)
}

func (h *Handler) unreadCount(w http.ResponseWriter, r *http.Request) {
	count, err := h.svc.UnreadCount(r.Context())
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSON(w, http.StatusOK, map[string]int{"count": count})
}

func (h *Handler) markRead(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		respond.Error(w, r, h.log, apperr.NotFound("Notification not found."))
		return
	}
	out, err := h.svc.MarkRead(r.Context(), id)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSON(w, http.StatusOK, out)
}

func (h *Handler) archive(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		respond.Error(w, r, h.log, apperr.NotFound("Notification not found."))
		return
	}
	out, err := h.svc.Archive(r.Context(), id)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSON(w, http.StatusOK, out)
}

func (h *Handler) readAll(w http.ResponseWriter, r *http.Request) {
	updated, err := h.svc.MarkAllRead(r.Context())
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSON(w, http.StatusOK, map[string]int{"updated": updated})
}

func (h *Handler) preferences(w http.ResponseWriter, r *http.Request) {
	prefs, err := h.svc.Preferences(r.Context())
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSON(w, http.StatusOK, prefs)
}

type preferencesPayload struct {
	Preferences []PreferenceInput `json:"preferences"`
}

func (h *Handler) updatePreferences(w http.ResponseWriter, r *http.Request) {
	var in preferencesPayload
	if err := httpx.DecodeJSON(r, &in); err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	prefs, err := h.svc.UpdatePreferences(r.Context(), in.Preferences)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSON(w, http.StatusOK, prefs)
}

func (h *Handler) registerDevice(w http.ResponseWriter, r *http.Request) {
	var in RegisterDeviceInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	dev, err := h.svc.RegisterDevice(r.Context(), in)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSON(w, http.StatusCreated, dev)
}

func (h *Handler) revokeDevice(w http.ResponseWriter, r *http.Request) {
	tok := chi.URLParam(r, "token")
	if err := h.svc.RevokeDevice(r.Context(), tok); err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) stream(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	t := rowops.Tenancy(ctx)

	var lastSeq int64
	hasLastID := false
	rawLast := strings.TrimSpace(r.Header.Get("Last-Event-ID"))
	if rawLast == "" {
		rawLast = strings.TrimSpace(r.URL.Query().Get("last_event_id"))
	}
	if rawLast != "" {
		parsed, err := strconv.ParseInt(rawLast, 10, 64)
		if err != nil || parsed < 0 {
			respond.Error(w, r, h.log, rowops.FieldErr("last_event_id", "Invalid Last-Event-ID."))
			return
		}
		lastSeq = parsed
		hasLastID = true
	}

	// Subscribe to Redis before replaying DB rows so no event published in the gap is lost.
	subCh, stop := h.svc.bus.Subscribe(ctx, t.TenantID, t.UserID)
	defer stop()

	var replay []byte
	var maxSentSeq int64
	if hasLastID {
		missed, err := h.svc.ReplaySince(ctx, lastSeq, 200)
		if err != nil {
			respond.Error(w, r, h.log, err)
			return
		}
		for _, ev := range missed {
			data, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			replay = append(replay, []byte(fmt.Sprintf("id: %d\nevent: notification\ndata: %s\n\n", ev.Seq, data))...)
			if ev.Seq > maxSentSeq {
				maxSentSeq = ev.Seq
			}
		}
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	rc := http.NewResponseController(w)
	_, _ = w.Write([]byte("retry: 3000\n: connected\n\n"))
	if len(replay) > 0 {
		_, _ = w.Write(replay)
	}
	_ = rc.Flush()

	ticker := time.NewTicker(h.svc.heartbeat)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := w.Write([]byte(": heartbeat\n\n")); err != nil {
				return
			}
			_ = rc.Flush()
		case ev, ok := <-subCh:
			if !ok {
				return
			}
			if hasLastID && ev.Seq <= maxSentSeq {
				continue
			}
			data, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			maxSentSeq = ev.Seq
			if _, err := fmt.Fprintf(w, "id: %d\nevent: notification\ndata: %s\n\n", ev.Seq, data); err != nil {
				return
			}
			_ = rc.Flush()
		}
	}
}
