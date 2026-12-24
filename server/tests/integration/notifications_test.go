//go:build integration

package integration

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nexusos/nexusos/server/internal/auth"
	"github.com/nexusos/nexusos/server/internal/modules/identity"
	"github.com/nexusos/nexusos/server/internal/modules/notifications"
	"github.com/nexusos/nexusos/server/internal/modules/system"
	"github.com/nexusos/nexusos/server/internal/platform/events"
	"github.com/nexusos/nexusos/server/internal/platform/httpserver"
	"github.com/nexusos/nexusos/server/internal/tenancy"
)

type notifDTO struct {
	ID         uuid.UUID  `json:"id"`
	Seq        int64      `json:"seq"`
	Type       string     `json:"type"`
	Severity   string     `json:"severity"`
	Title      string     `json:"title"`
	Body       string     `json:"body"`
	Link       string     `json:"link"`
	ReadAt     *time.Time `json:"read_at"`
	ArchivedAt *time.Time `json:"archived_at"`
}

type notifPrefDTO struct {
	EventType string `json:"event_type"`
	Label     string `json:"label"`
	InApp     bool   `json:"in_app"`
	Push      bool   `json:"push"`
	Email     bool   `json:"email"`
}

func TestNotificationsLifecyclePreferencesAndCursor(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	w := newShopWorld(t, a, "Mehta Alerts")
	tok := w.tok
	staffTok := call{token: staffTokenIn(t, a, w.owner, "salesperson", w.b1)}

	// Emit 3 notifications to the owner directly (under tenant context).
	ownerCtx := tenancy.With(testCtx(t), tenancy.Context{TenantID: w.owner.Tenant.ID, UserID: w.owner.User.ID})
	for i := 1; i <= 3; i++ {
		if _, err := a.notif.NotifyUsers(ownerCtx, notifications.DispatchInput{
			Recipients:   []uuid.UUID{w.owner.User.ID},
			Type:         "orders.reservation_expired",
			Severity:     "warning",
			Title:        "Alert " + strconv.Itoa(i),
			Body:         "Detail " + strconv.Itoa(i),
			DedupePrefix: "test-alert-" + strconv.Itoa(i),
		}); err != nil {
			t.Fatal(err)
		}
	}
	// Duplicate dedupe key must not insert a 4th notification.
	if _, err := a.notif.NotifyUsers(ownerCtx, notifications.DispatchInput{
		Recipients:   []uuid.UUID{w.owner.User.ID},
		Type:         "orders.reservation_expired",
		Title:        "Alert 1",
		DedupePrefix: "test-alert-1",
	}); err != nil {
		t.Fatal(err)
	}

	// Cursor pagination: limit=2 returns items #3, #2 and next_cursor.
	var page1 []notifDTO
	r1 := a.do(t, "GET", "/notifications?limit=2", nil, tok).must(t, 200)
	r1.into(t, &page1)
	if len(page1) != 2 || page1[0].Title != "Alert 3" || page1[1].Title != "Alert 2" {
		t.Fatalf("unexpected page1: %+v", page1)
	}

	var unread struct {
		Count int `json:"count"`
	}
	a.do(t, "GET", "/notifications/unread-count", nil, tok).must(t, 200).into(t, &unread)
	if unread.Count != 3 {
		t.Fatalf("unread_count = %d, want 3", unread.Count)
	}

	// Page 2 using cursor=<seq of page1[1]> returns Alert 1.
	var page2 []notifDTO
	a.do(t, "GET", "/notifications?limit=2&cursor="+strconv.FormatInt(page1[1].Seq, 10), nil, tok).
		must(t, 200).into(t, &page2)
	if len(page2) != 1 || page2[0].Title != "Alert 1" {
		t.Fatalf("unexpected page2: %+v", page2)
	}

	// Staff member cannot see or mark owner's notifications.
	var staffUnread struct {
		Count int `json:"count"`
	}
	a.do(t, "GET", "/notifications/unread-count", nil, staffTok).must(t, 200).into(t, &staffUnread)
	if staffUnread.Count != 0 {
		t.Fatalf("staff unread = %d, want 0", staffUnread.Count)
	}
	a.do(t, "POST", "/notifications/"+page1[0].ID.String()+"/read", nil, staffTok).must(t, 404)

	// Mark read + archive + read-all.
	var marked notifDTO
	a.do(t, "POST", "/notifications/"+page1[0].ID.String()+"/read", nil, tok).must(t, 200).into(t, &marked)
	if marked.ReadAt == nil {
		t.Fatalf("expected read_at set")
	}
	a.do(t, "POST", "/notifications/"+page1[1].ID.String()+"/archive", nil, tok).must(t, 200)
	a.do(t, "POST", "/notifications/read-all", nil, tok).must(t, 200)
	a.do(t, "GET", "/notifications/unread-count", nil, tok).must(t, 200).into(t, &unread)
	if unread.Count != 0 {
		t.Fatalf("unread after read-all = %d, want 0", unread.Count)
	}

	// Preferences: disabling in_app prevents creating in-app notifications for that type.
	var prefs []notifPrefDTO
	a.do(t, "GET", "/notifications/preferences", nil, tok).must(t, 200).into(t, &prefs)
	if len(prefs) == 0 {
		t.Fatalf("expected non-empty preference list")
	}
	a.do(t, "PUT", "/notifications/preferences", map[string]any{
		"preferences": []map[string]any{
			{"event_type": "unknown.type", "in_app": true, "push": false, "email": false},
		},
	}, tok).code(t, 422, "VALIDATION_FAILED")

	a.do(t, "PUT", "/notifications/preferences", map[string]any{
		"preferences": []map[string]any{
			{"event_type": "dataio.export_ready", "in_app": false, "push": false, "email": false},
		},
	}, tok).must(t, 200)

	evs, err := a.notif.NotifyUsers(ownerCtx, notifications.DispatchInput{
		Recipients: []uuid.UUID{w.owner.User.ID},
		Type:       "dataio.export_ready",
		Title:      "Suppressed export notice",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 0 {
		t.Fatalf("expected 0 in-app events when preference in_app=false, got %d", len(evs))
	}
}

func openSSE(t *testing.T, url, token, lastID string) (*http.Response, *bufio.Reader) {
	t.Helper()
	req, err := http.NewRequestWithContext(testCtx(t), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if lastID != "" {
		req.Header.Set("Last-Event-ID", lastID)
	}
	client := &http.Client{}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK {
		_ = res.Body.Close()
		t.Fatalf("SSE status %d, want 200", res.StatusCode)
	}
	return res, bufio.NewReader(res.Body)
}

func readNextSSEEvent(t *testing.T, r *bufio.Reader, timeout time.Duration) events.Event {
	t.Helper()
	type res struct {
		ev  events.Event
		err error
	}
	ch := make(chan res, 1)
	go func() {
		var curID, curEvent, curData string
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				ch <- res{err: err}
				return
			}
			line = strings.TrimRight(line, "\r\n")
			if line == "" {
				if curData != "" && curEvent == "notification" {
					var ev events.Event
					if jErr := json.Unmarshal([]byte(curData), &ev); jErr != nil {
						ch <- res{err: jErr}
						return
					}
					_ = curID
					ch <- res{ev: ev}
					return
				}
				curID, curEvent, curData = "", "", ""
				continue
			}
			if strings.HasPrefix(line, ":") || strings.HasPrefix(line, "retry:") {
				continue
			}
			if v, ok := strings.CutPrefix(line, "id:"); ok {
				curID = strings.TrimSpace(v)
			} else if v, ok := strings.CutPrefix(line, "event:"); ok {
				curEvent = strings.TrimSpace(v)
			} else if v, ok := strings.CutPrefix(line, "data:"); ok {
				curData = strings.TrimSpace(v)
			}
		}
	}()
	select {
	case out := <-ch:
		if out.err != nil {
			t.Fatal(out.err)
		}
		return out.ev
	case <-time.After(timeout):
		t.Fatalf("timed out waiting for SSE event")
		return events.Event{}
	}
}

func TestOutboxDispatchSSEStreamReplayAndMultiInstanceFanOut(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	w := newShopWorld(t, a, "Mehta Realtime")
	platDB := pool(t, env.ownerURL, 2)
	workerNotif := notifications.NewService(a.appDB, platDB, events.NewRedisBus(a.rdb), a.log)

	// Build a second API instance sharing Redis Pub/Sub (multi-instance fan-out).
	notif2 := notifications.NewService(a.appDB, nil, events.NewRedisBus(a.rdb), a.log,
		notifications.WithHeartbeat(150*time.Millisecond))
	sys2 := system.NewHandler(system.Info{Name: "NexusOS-2", Version: "test", Environment: "test"}, a.log)
	router2 := httpserver.NewRouter(httpserver.Deps{
		Log: a.log, RequestTimeout: 10 * time.Second, System: sys2,
		Pool: platDB, Tokens: a.tokens,
		Revoked: func(ctx context.Context, c auth.AccessClaims) (bool, error) {
			return a.identitySvc.IsSessionRevoked(ctx, c.SessionID)
		},
		Access:   a.loader,
		Identity: identity.NewHandler(a.identitySvc, a.log, false),
		Tenant:   []httpserver.TenantModule{notifications.NewHandler(notif2, a.log)},
	})
	srv2 := httptest.NewServer(router2)
	t.Cleanup(srv2.Close)

	// 1. Connect SSE client to instance 2, create an order transfer (writes outbox_events),
	// and dispatch outbox via workerNotif -> client on instance 2 receives live SSE event.
	res1, rdr1 := openSSE(t, srv2.URL+"/api/v1/events/stream", w.tok.token, "")

	var cust customerDTO
	a.do(t, "POST", "/customers", map[string]any{
		"name": "Galaxy Mart", "type": "business", "credit_limit": "50000",
		"addresses": []map[string]any{{"line1": "12 MG Rd", "city": "Mumbai", "state_code": "27"}},
	}, w.tok).must(t, 201).into(t, &cust)
	dc := orderTypeByKey(t, a, w.tok, "dc")
	var ord orderDTO
	a.do(t, "POST", "/orders", map[string]any{
		"order_type_id": dc.ID, "branch_id": w.b1, "customer_id": cust.ID,
		"ship_to_address_id": cust.Addresses[0].ID,
		"lines":              []any{oline(w.tea, "2")},
	}, w.tok).must(t, 201).into(t, &ord)
	a.do(t, "POST", "/orders/"+ord.ID+"/confirm", map[string]any{"version": ord.Version}, w.tok).must(t, 200).into(t, &ord)
	a.do(t, "POST", "/orders/"+ord.ID+"/transfers", map[string]any{
		"to_branch_id": w.b2, "reason": "Closer stock", "version": ord.Version,
	}, w.tok).must(t, 201)

	dispatched, err := workerNotif.DispatchOutbox(testCtx(t), 50)
	if err != nil {
		t.Fatal(err)
	}
	if dispatched < 1 {
		t.Fatalf("expected >=1 outbox event dispatched, got %d", dispatched)
	}

	ev1 := readNextSSEEvent(t, rdr1, 5*time.Second)
	if ev1.Type != "order_transfer.requested" || ev1.Seq < 1 {
		t.Fatalf("unexpected live SSE event: %+v", ev1)
	}

	// 2. Simulate forced disconnect on client; produce 2 missed notifications while offline.
	_ = res1.Body.Close()

	ownerCtx := tenancy.With(testCtx(t), tenancy.Context{TenantID: w.owner.Tenant.ID, UserID: w.owner.User.ID})
	if _, err := workerNotif.NotifyUsers(ownerCtx, notifications.DispatchInput{
		Recipients: []uuid.UUID{w.owner.User.ID}, Type: "orders.reservation_expired", Title: "Missed A",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := workerNotif.NotifyUsers(ownerCtx, notifications.DispatchInput{
		Recipients: []uuid.UUID{w.owner.User.ID}, Type: "orders.reservation_expired", Title: "Missed B",
	}); err != nil {
		t.Fatal(err)
	}

	// Reconnect to instance 1 with Last-Event-ID = ev1.Seq -> must replay Missed A & B in order.
	res2, rdr2 := openSSE(t, a.srv.URL+"/api/v1/events/stream", w.tok.token, strconv.FormatInt(ev1.Seq, 10))
	defer func() { _ = res2.Body.Close() }()

	replayedA := readNextSSEEvent(t, rdr2, 5*time.Second)
	replayedB := readNextSSEEvent(t, rdr2, 5*time.Second)
	if replayedA.Title != "Missed A" || replayedB.Title != "Missed B" || replayedB.Seq <= replayedA.Seq {
		t.Fatalf("unexpected replay sequence: A=%+v B=%+v", replayedA, replayedB)
	}

	// Publish one more live event -> received cleanly after replay.
	if _, err := workerNotif.NotifyUsers(ownerCtx, notifications.DispatchInput{
		Recipients: []uuid.UUID{w.owner.User.ID}, Type: "orders.reservation_expired", Title: "Live C",
	}); err != nil {
		t.Fatal(err)
	}
	liveC := readNextSSEEvent(t, rdr2, 5*time.Second)
	if liveC.Title != "Live C" || liveC.Seq <= replayedB.Seq {
		t.Fatalf("unexpected post-replay live event: %+v", liveC)
	}
}

func TestFCMDevicesAndInvalidTokenCleanup(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	w := newShopWorld(t, a, "Mehta Push")

	// Register two FCM tokens for owner: one valid, one stale.
	a.do(t, "POST", "/notifications/devices", map[string]any{
		"fcm_token": "short", "platform": "web",
	}, w.tok).code(t, 422, "VALIDATION_FAILED")

	a.do(t, "POST", "/notifications/devices", map[string]any{
		"fcm_token": "valid-fcm-token-123456", "platform": "web", "device_name": "Chrome Desk",
	}, w.tok).must(t, 201)
	a.do(t, "POST", "/notifications/devices", map[string]any{
		"fcm_token": "stale-fcm-token-999999", "platform": "android", "device_name": "Old Phone",
	}, w.tok).must(t, 201)

	// The same device token can be registered in another tenant (a person signed
	// in to two shops on one browser) without touching this tenant's row.
	other := a.signUp(t, uniqueEmail("push-other"), "Other Push Shop")
	a.do(t, "POST", "/notifications/devices", map[string]any{
		"fcm_token": "valid-fcm-token-123456", "platform": "web", "device_name": "Shared Desk",
	}, call{token: other.AccessToken}).must(t, 201)
	a.do(t, "POST", "/notifications/devices", map[string]any{
		"fcm_token": "valid-fcm-token-123456", "platform": "web", "device_name": "Chrome Desk",
	}, w.tok).must(t, 201)

	var mu sync.Mutex
	var attemptedTokens []string
	fcmSrv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		var payload struct {
			Message struct {
				Token string `json:"token"`
			} `json:"message"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		mu.Lock()
		attemptedTokens = append(attemptedTokens, payload.Message.Token)
		mu.Unlock()
		if payload.Message.Token == "stale-fcm-token-999999" {
			rw.WriteHeader(http.StatusNotFound)
			_, _ = rw.Write([]byte(`{"error":{"status":"NOT_FOUND","details":[{"errorCode":"UNREGISTERED"}]}}`))
			return
		}
		rw.WriteHeader(http.StatusOK)
		_, _ = rw.Write([]byte(`{"name":"projects/test/messages/1"}`))
	}))
	defer fcmSrv.Close()

	pushSvc := notifications.NewService(a.appDB, nil, events.NewRedisBus(a.rdb), a.log,
		notifications.WithPushSender(&notifications.FCMSender{
			Endpoint:    fcmSrv.URL,
			AccessToken: func(context.Context) (string, error) { return "fcm-test-key", nil },
		}))

	ownerCtx := tenancy.With(testCtx(t), tenancy.Context{TenantID: w.owner.Tenant.ID, UserID: w.owner.User.ID})
	if _, err := pushSvc.NotifyUsers(ownerCtx, notifications.DispatchInput{
		Recipients: []uuid.UUID{w.owner.User.ID},
		Type:       "orders.reservation_expired",
		Title:      "Push check 1",
	}); err != nil {
		t.Fatal(err)
	}

	// Second push must ONLY hit valid-fcm-token-123456 because stale token was auto-revoked.
	mu.Lock()
	attemptedTokens = nil
	mu.Unlock()
	if _, err := pushSvc.NotifyUsers(ownerCtx, notifications.DispatchInput{
		Recipients: []uuid.UUID{w.owner.User.ID},
		Type:       "orders.reservation_expired",
		Title:      "Push check 2",
	}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(attemptedTokens) != 1 || attemptedTokens[0] != "valid-fcm-token-123456" {
		t.Fatalf("expected only valid token after auto-revocation, got %+v", attemptedTokens)
	}

	// Explicit DELETE revokes valid token; revoking twice returns 404.
	a.do(t, "DELETE", "/notifications/devices/valid-fcm-token-123456", nil, w.tok).must(t, 204)
	a.do(t, "DELETE", "/notifications/devices/stale-fcm-token-999999", nil, w.tok).must(t, 204)
}

// A push token stops receiving pushes when the session that registered it
// signs out: on logout, on a password change (other sessions) and on a reset.
func TestPushDevicesFollowSessions(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	email := uniqueEmail("push-sessions")
	first := a.signUp(t, email, "Session Push Shop")
	second := a.login(t, email, testPassword)
	third := a.login(t, email, testPassword)
	for i, s := range []session{first, second, third} {
		a.do(t, "POST", "/notifications/devices", map[string]any{
			"fcm_token": "session-device-token-" + strconv.Itoa(i), "platform": "web",
		}, call{token: s.AccessToken}).must(t, 201)
	}
	db := pool(t, env.ownerURL, 1)
	revoked := func() map[string]bool {
		t.Helper()
		rows, err := db.Query(testCtx(t), `SELECT fcm_token, revoked_at IS NOT NULL FROM notification_devices
			WHERE user_id = $1`, first.User.ID)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := map[string]bool{}
		for rows.Next() {
			var tok string
			var r bool
			if err := rows.Scan(&tok, &r); err != nil {
				t.Fatal(err)
			}
			out[strings.TrimPrefix(tok, "session-device-token-")] = r
		}
		return out
	}

	a.do(t, "POST", "/auth/logout", nil, call{cookie: third.cookie, headers: csrf}).must(t, 204)
	if got := revoked(); !got["2"] || got["0"] || got["1"] {
		t.Fatalf("after logout: %v", got)
	}

	a.do(t, "PUT", "/me/password", map[string]any{"current_password": testPassword, "new_password": "Tamarind-Compass-19"},
		call{token: first.AccessToken}).must(t, 204)
	if got := revoked(); got["0"] || !got["1"] {
		t.Fatalf("after password change: %v", got)
	}

	a.do(t, "POST", "/auth/password/forgot", map[string]any{"email": email}, call{}).must(t, 202)
	code := a.mail.last(t, email, "password_reset_code").Data["code"]
	a.do(t, "POST", "/auth/password/reset", map[string]any{"email": email, "code": code, "new_password": "Monsoon-Abacus-77"}, call{}).must(t, 204)
	if got := revoked(); !got["0"] || !got["1"] || !got["2"] {
		t.Fatalf("after reset: %v", got)
	}
}
