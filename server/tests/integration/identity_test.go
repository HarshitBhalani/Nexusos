//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"github.com/nexusos/nexusos/server/internal/access"
	"github.com/nexusos/nexusos/server/internal/auth"
	"github.com/nexusos/nexusos/server/internal/middleware"
	"github.com/nexusos/nexusos/server/internal/modules/auditlog"
	"github.com/nexusos/nexusos/server/internal/modules/billing"
	"github.com/nexusos/nexusos/server/internal/modules/catalog"
	"github.com/nexusos/nexusos/server/internal/modules/customers"
	"github.com/nexusos/nexusos/server/internal/modules/dataio"
	"github.com/nexusos/nexusos/server/internal/modules/files"
	"github.com/nexusos/nexusos/server/internal/modules/finance"
	"github.com/nexusos/nexusos/server/internal/modules/identity"
	"github.com/nexusos/nexusos/server/internal/modules/inventory"
	"github.com/nexusos/nexusos/server/internal/modules/notifications"
	"github.com/nexusos/nexusos/server/internal/modules/onboarding"
	"github.com/nexusos/nexusos/server/internal/modules/orders"
	"github.com/nexusos/nexusos/server/internal/modules/org"
	"github.com/nexusos/nexusos/server/internal/modules/platform"
	"github.com/nexusos/nexusos/server/internal/modules/pricing"
	"github.com/nexusos/nexusos/server/internal/modules/printing"
	"github.com/nexusos/nexusos/server/internal/modules/receivables"
	"github.com/nexusos/nexusos/server/internal/modules/reports"
	"github.com/nexusos/nexusos/server/internal/modules/search"
	"github.com/nexusos/nexusos/server/internal/modules/system"
	"github.com/nexusos/nexusos/server/internal/modules/taxes"
	"github.com/nexusos/nexusos/server/internal/modules/team"
	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/platform/events"
	"github.com/nexusos/nexusos/server/internal/platform/httpserver"
	"github.com/nexusos/nexusos/server/internal/platform/jobs"
	"github.com/nexusos/nexusos/server/internal/platform/ratelimit"
	"github.com/nexusos/nexusos/server/internal/platform/redisx"
	"github.com/nexusos/nexusos/server/internal/platform/storage"
)

// ───────────────────────────── Harness ─────────────────────────────

// outbox captures emails instead of queueing them.
type outbox struct {
	mu   sync.Mutex
	sent []jobs.Email
}

func (o *outbox) EnqueueEmail(_ context.Context, e jobs.Email) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.sent = append(o.sent, e)
	return nil
}

// last returns the most recent email to `to` with template tpl.
func (o *outbox) last(t *testing.T, to, tpl string) jobs.Email {
	t.Helper()
	o.mu.Lock()
	defer o.mu.Unlock()
	for i := len(o.sent) - 1; i >= 0; i-- {
		if strings.EqualFold(o.sent[i].To, to) && o.sent[i].Template == tpl {
			return o.sent[i]
		}
	}
	t.Fatalf("no %s email to %s", tpl, to)
	return jobs.Email{}
}

func (o *outbox) count(to, tpl string) int {
	o.mu.Lock()
	defer o.mu.Unlock()
	n := 0
	for _, e := range o.sent {
		if strings.EqualFold(e.To, to) && e.Template == tpl {
			n++
		}
	}
	return n
}

type app struct {
	srv         *httptest.Server
	mail        *outbox
	rdb         *redis.Client
	loader      *access.Loader
	appDB       *database.TxManager
	data        *dataio.Service
	finance     *finance.Service
	notif       *notifications.Service
	store       *storage.Local
	tokens      *auth.TokenIssuer
	identitySvc *identity.Service
	log         *slog.Logger
}

// relaxedPolicy keeps the security behaviour but lifts per-IP limits that
// every test request (all from 127.0.0.1) would otherwise share.
func relaxedPolicy() identity.Policy {
	p := identity.DefaultPolicy()
	lift := func(r *ratelimit.Rule) { r.Limit = 10_000 }
	lift(&p.LoginPerIP)
	lift(&p.LoginPerEmail)
	lift(&p.RegisterPerIP)
	lift(&p.VerifyPerIP)
	lift(&p.ForgotPerIP)
	lift(&p.ForgotPerEmail)
	lift(&p.ResetPerIP)
	lift(&p.RefreshPerIP)
	lift(&p.InvitationPerIP)
	p.MaxSendsPerHour = 10_000
	p.ResendCooldown = 0
	return p
}

// teamPolicy has no resend cooldown so tests can resend immediately.
var teamPolicy = team.Policy{InvitationTTL: 7 * 24 * time.Hour, ResendCooldown: 0, MaxSends: 3}

func newApp(t *testing.T, policy identity.Policy) *app {
	t.Helper()
	ctx := testCtx(t)
	log := discardLogger()
	db := pool(t, env.appURL, 8)
	rdb, err := redisx.Connect(ctx, env.redisURL, log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rdb.Close() })
	if err := rdb.FlushDB(ctx).Err(); err != nil { // fresh limits per test
		t.Fatal(err)
	}
	seed, _ := auth.GenerateSeed()
	tokens, err := auth.NewTokenIssuer(seed, "it", 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	otp, err := auth.NewOTPHasher(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	mail := &outbox{}
	txm := database.NewTxManager(db)
	loader := access.NewLoader(txm, rdb)
	svc := identity.NewService(identity.Deps{Tx: txm, Redis: rdb, Tokens: tokens, OTP: otp, Jobs: mail, Log: log,
		Policy: policy, Access: loader})
	sys := system.NewHandler(system.Info{Name: "NexusOS", Version: "test", Environment: "test"}, log)
	store, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	filesSvc := files.NewService(txm, store, storage.NewSigner(bytes.Repeat([]byte{9}, 32)))
	catalogSvc := catalog.NewService(txm).WithLinker(filesSvc)
	customersSvc := customers.NewService(txm)
	pricingSvc := pricing.NewService(txm)
	dataSvc := dataio.NewService(txm, filesSvc, catalogSvc, customersSvc, pricingSvc, nil)
	reportsSvc := reports.NewService(txm, dataSvc)
	dataSvc.SetReportExporter(reportsSvc)
	dataSvc.SetQueue(inlineQueue{dataSvc})
	requirePerm := func(key string) func(http.Handler) http.Handler { return middleware.RequirePermission(key, log) }
	taxesSvc := taxes.NewService(txm, false)
	billingSvc := billing.NewService(txm, taxesSvc, pricingSvc)
	finSvc := finance.NewService(txm, nil)
	notifSvc := notifications.NewService(txm, nil, events.NewRedisBus(rdb), log,
		notifications.WithHeartbeat(150*time.Millisecond))
	platformHandler := platform.NewHandler(platform.NewService(platform.Deps{
		Tx: txm, Pool: db, Redis: rdb, Log: log, StartedAt: time.Now().UTC(),
	}), log, requirePerm)
	router := httpserver.NewRouter(httpserver.Deps{
		Log: log, RequestTimeout: 10 * time.Second, System: sys,
		AllowedOrigins: []string{"http://localhost:5173"},
		Pool:           db, Tokens: tokens,
		Revoked: func(ctx context.Context, c auth.AccessClaims) (bool, error) {
			return svc.IsSessionRevoked(ctx, c.SessionID)
		},
		Access:   loader,
		Identity: identity.NewHandler(svc, log, false),
		Tenant: []httpserver.TenantModule{
			org.NewHandler(org.NewService(txm), log, requirePerm),
			onboarding.NewHandler(onboarding.NewService(txm, loader), log, requirePerm),
			team.NewHandler(team.NewService(team.Deps{Tx: txm, Access: loader, Jobs: mail, Log: log,
				AppBaseURL: "http://localhost:5173", Policy: teamPolicy}), log, requirePerm),
			catalog.NewHandler(catalogSvc, log, requirePerm),
			customers.NewHandler(customersSvc, log, requirePerm),
			pricing.NewHandler(pricingSvc, log, requirePerm),
			inventory.NewHandler(inventory.NewService(txm), log, requirePerm),
			files.NewHandler(filesSvc, log),
			dataio.NewHandler(dataSvc, log),
			taxes.NewHandler(taxesSvc, log, requirePerm),
			billing.NewHandler(billingSvc, log, requirePerm,
				middleware.Idempotency(db, 24*time.Hour, log)),
			orders.NewHandler(orders.NewService(txm, billingSvc), log, requirePerm,
				middleware.Idempotency(db, 24*time.Hour, log)),
			receivables.NewHandler(receivables.NewService(txm), log, requirePerm),
			finance.NewHandler(finSvc, log, requirePerm),
			reports.NewHandler(reportsSvc, log, requirePerm),
			notifications.NewHandler(notifSvc, log),
			search.NewHandler(search.NewService(txm), log),
			printing.NewHandler(printing.NewService(txm), log, requirePerm),
			auditlog.NewHandler(auditlog.NewService(txm), log, requirePerm),
			platformHandler,
		},
		Platform: []httpserver.PlatformModule{platformHandler},
	})
	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)
	return &app{srv: srv, mail: mail, rdb: rdb, loader: loader, appDB: txm, data: dataSvc, finance: finSvc, notif: notifSvc, store: store, tokens: tokens, identitySvc: svc, log: log}
}

type resp struct {
	status  int
	header  http.Header
	Success bool            `json:"success"`
	Data    json.RawMessage `json:"data"`
	Meta    struct {
		Page       int `json:"page"`
		PageSize   int `json:"page_size"`
		Total      int `json:"total"`
		TotalPages int `json:"total_pages"`
	} `json:"meta"`
	Error struct {
		Code    string         `json:"code"`
		Details map[string]any `json:"details"`
	} `json:"error"`
}

type call struct {
	token   string
	cookie  string // nx_rt value
	headers map[string]string
}

func (a *app) do(t *testing.T, method, path string, body any, c call) resp {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, a.srv.URL+"/api/v1"+path, rd)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if c.cookie != "" {
		req.AddCookie(&http.Cookie{Name: "nx_rt", Value: c.cookie})
	}
	for k, v := range c.headers {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	out := resp{status: res.StatusCode, header: res.Header}
	raw, _ := io.ReadAll(res.Body)
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("%s %s: bad JSON %q", method, path, raw)
		}
	}
	return out
}

func (r resp) must(t *testing.T, status int) resp {
	t.Helper()
	if r.status != status {
		t.Fatalf("status %d (%s %v), want %d; data=%s", r.status, r.Error.Code, r.Error.Details, status, r.Data)
	}
	return r
}

func (r resp) code(t *testing.T, status int, code string) {
	t.Helper()
	if r.status != status || r.Error.Code != code {
		t.Fatalf("got %d %q, want %d %q", r.status, r.Error.Code, status, code)
	}
}

func (r resp) into(t *testing.T, v any) {
	t.Helper()
	if err := json.Unmarshal(r.Data, v); err != nil {
		t.Fatalf("decode %s: %v", r.Data, err)
	}
}

func refreshCookie(r resp) string {
	for _, c := range (&http.Response{Header: r.header}).Cookies() {
		if c.Name == "nx_rt" {
			return c.Value
		}
	}
	return ""
}

type session struct {
	AccessToken string    `json:"access_token"`
	SessionID   uuid.UUID `json:"session_id"`
	User        struct {
		ID    uuid.UUID `json:"id"`
		Email string    `json:"email"`
	} `json:"user"`
	Tenant *struct {
		ID   uuid.UUID `json:"id"`
		Slug string    `json:"slug"`
	} `json:"tenant"`
	Memberships []struct {
		MembershipID uuid.UUID `json:"membership_id"`
		IsOwner      bool      `json:"is_owner"`
	} `json:"memberships"`
	cookie string
}

const testPassword = "Saffron-Ledger-42"

var seq int64
var seqMu sync.Mutex

func uniqueEmail(prefix string) string {
	seqMu.Lock()
	defer seqMu.Unlock()
	seq++
	return fmt.Sprintf("%s.%d.%d@example.com", prefix, time.Now().UnixNano()%1_000_000, seq)
}

// signUp registers a new owner and business and returns the session.
func (a *app) signUp(t *testing.T, email, business string) session {
	t.Helper()
	r := a.do(t, "POST", "/auth/register", map[string]any{
		"owner_name": "Test Owner", "email": email, "password": testPassword,
		"business_name": business, "accept_terms": true,
	}, call{headers: map[string]string{"Idempotency-Key": uuid.NewString()}}).must(t, 202)
	var reg struct {
		RegistrationID string `json:"registration_id"`
	}
	r.into(t, &reg)
	code := a.mail.last(t, email, "registration_code").Data["code"]
	v := a.do(t, "POST", "/auth/register/verify", map[string]any{"registration_id": reg.RegistrationID, "code": code}, call{}).must(t, 201)
	var s session
	v.into(t, &s)
	s.cookie = refreshCookie(v)
	if s.cookie == "" || s.Tenant == nil {
		t.Fatalf("verify: missing cookie or tenant: %s", v.Data)
	}
	return s
}

func (a *app) login(t *testing.T, email, password string) session {
	t.Helper()
	r := a.do(t, "POST", "/auth/login", map[string]any{"email": email, "password": password}, call{}).must(t, 200)
	var s session
	r.into(t, &s)
	s.cookie = refreshCookie(r)
	return s
}

var csrf = map[string]string{"X-Requested-With": "nexusos"}

// validGSTIN builds a GSTIN with a correct check digit for a 14-char body.
func validGSTIN(t *testing.T, body string) string {
	t.Helper()
	for _, c := range "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ" {
		if _, ok := org.ValidGSTIN(body + string(c)); ok {
			return body + string(c)
		}
	}
	t.Fatalf("no check digit for %s", body)
	return ""
}

// ───────────────────────────── Tests ─────────────────────────────

func TestRegistrationFlow(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	email := uniqueEmail("reg")
	body := map[string]any{"owner_name": "Ravi Kumar", "email": email, "password": testPassword,
		"business_name": "Ravi & Sons Hardware", "state": "Gujarat", "city": "Surat", "accept_terms": true}

	t.Run("validation", func(t *testing.T) {
		r := a.do(t, "POST", "/auth/register", map[string]any{"owner_name": "", "email": "nope", "password": "password123",
			"business_name": "X", "accept_terms": false}, call{headers: map[string]string{"Idempotency-Key": uuid.NewString()}})
		r.code(t, 422, "VALIDATION_FAILED")
		fields, _ := r.Error.Details["fields"].(map[string]any)
		for _, f := range []string{"owner_name", "email", "password", "business_name", "accept_terms"} {
			if fields[f] == nil {
				t.Errorf("missing field error for %s: %v", f, fields)
			}
		}
		a.do(t, "POST", "/auth/register", body, call{}).code(t, 422, "IDEMPOTENCY_KEY_REQUIRED")
	})

	key := uuid.NewString()
	r := a.do(t, "POST", "/auth/register", body, call{headers: map[string]string{"Idempotency-Key": key}}).must(t, 202)
	var reg struct {
		RegistrationID string `json:"registration_id"`
	}
	r.into(t, &reg)

	t.Run("idempotent replay sends no second email", func(t *testing.T) {
		before := a.mail.count(email, "registration_code")
		rr := a.do(t, "POST", "/auth/register", body, call{headers: map[string]string{"Idempotency-Key": key}}).must(t, 202)
		if rr.header.Get("Idempotent-Replayed") != "true" || string(rr.Data) != string(r.Data) {
			t.Fatalf("not a replay: %s", rr.Data)
		}
		if a.mail.count(email, "registration_code") != before {
			t.Fatal("replay sent another email")
		}
	})

	code := a.mail.last(t, email, "registration_code").Data["code"]
	wrong := "000000"
	if code == wrong {
		wrong = "111111"
	}
	a.do(t, "POST", "/auth/register/verify", map[string]any{"registration_id": reg.RegistrationID, "code": wrong}, call{}).
		code(t, 422, "OTP_INVALID")

	v := a.do(t, "POST", "/auth/register/verify", map[string]any{"registration_id": reg.RegistrationID, "code": code}, call{}).must(t, 201)
	var s session
	v.into(t, &s)
	if s.Tenant == nil || s.Tenant.Slug != "ravi-sons-hardware" || len(s.Memberships) != 1 || !s.Memberships[0].IsOwner {
		t.Fatalf("unexpected session: %s", v.Data)
	}

	t.Run("verify retry returns the same account", func(t *testing.T) {
		v2 := a.do(t, "POST", "/auth/register/verify", map[string]any{"registration_id": reg.RegistrationID, "code": code}, call{}).must(t, 201)
		var s2 session
		v2.into(t, &s2)
		if s2.User.ID != s.User.ID || s2.Tenant.ID != s.Tenant.ID {
			t.Fatal("retry created a different account")
		}
	})

	t.Run("system roles cloned and owner has everything", func(t *testing.T) {
		var roles []struct {
			Key         string   `json:"key"`
			IsOwner     bool     `json:"is_owner"`
			Permissions []string `json:"permissions"`
		}
		a.do(t, "GET", "/roles", nil, call{token: s.AccessToken}).must(t, 200).into(t, &roles)
		if len(roles) != 8 || !roles[0].IsOwner || roles[0].Key != "owner" || len(roles[0].Permissions) < 9 {
			t.Fatalf("roles: %+v", roles)
		}
	})

	t.Run("existing email: same response, no code, never verifiable", func(t *testing.T) {
		rr := a.do(t, "POST", "/auth/register", body, call{headers: map[string]string{"Idempotency-Key": uuid.NewString()}}).must(t, 202)
		var reg2 struct {
			RegistrationID string `json:"registration_id"`
		}
		rr.into(t, &reg2)
		a.mail.last(t, email, "registration_exists")
		a.do(t, "POST", "/auth/register/verify", map[string]any{"registration_id": reg2.RegistrationID, "code": code}, call{}).
			code(t, 422, "OTP_INVALID")
	})

	t.Run("attempts are limited", func(t *testing.T) {
		e2 := uniqueEmail("attempts")
		b2 := map[string]any{"owner_name": "A", "email": e2, "password": testPassword, "business_name": "Attempts Co", "accept_terms": true}
		rr := a.do(t, "POST", "/auth/register", b2, call{headers: map[string]string{"Idempotency-Key": uuid.NewString()}}).must(t, 202)
		var reg3 struct {
			RegistrationID string `json:"registration_id"`
		}
		rr.into(t, &reg3)
		good := a.mail.last(t, e2, "registration_code").Data["code"]
		bad := "123456"
		if good == bad {
			bad = "654321"
		}
		for i := 0; i < 5; i++ {
			a.do(t, "POST", "/auth/register/verify", map[string]any{"registration_id": reg3.RegistrationID, "code": bad}, call{}).
				code(t, 422, "OTP_INVALID")
		}
		a.do(t, "POST", "/auth/register/verify", map[string]any{"registration_id": reg3.RegistrationID, "code": good}, call{}).
			code(t, 429, "OTP_ATTEMPTS_EXCEEDED")
	})
}

func TestTenantIsolation(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	ownerA := a.signUp(t, uniqueEmail("iso-a"), "Alpha Stores")
	ownerB := a.signUp(t, uniqueEmail("iso-b"), "Beta Mart")

	var entA struct {
		ID string `json:"id"`
	}
	a.do(t, "POST", "/business-entities", map[string]any{"legal_name": "Alpha Stores Pvt Ltd", "tax_regime": "gst_regular",
		"tax_id": validGSTIN(t, "24AABCA1234A1Z")}, call{token: ownerA.AccessToken}).must(t, 201).into(t, &entA)
	var brA struct {
		ID string `json:"id"`
	}
	a.do(t, "POST", "/branches", map[string]any{"business_entity_id": entA.ID, "name": "Alpha Main", "code": "MAIN"},
		call{token: ownerA.AccessToken}).must(t, 201).into(t, &brA)

	t.Run("B sees none of A's data", func(t *testing.T) {
		for _, p := range []string{"/business-entities", "/branches"} {
			var list []json.RawMessage
			a.do(t, "GET", p, nil, call{token: ownerB.AccessToken}).must(t, 200).into(t, &list)
			if len(list) != 0 {
				t.Errorf("%s leaked %d rows", p, len(list))
			}
		}
	})

	t.Run("B can't modify A's records by id", func(t *testing.T) {
		a.do(t, "PATCH", "/branches/"+brA.ID, map[string]any{"business_entity_id": entA.ID, "name": "Hacked", "code": "MAIN", "version": 1},
			call{token: ownerB.AccessToken}).code(t, 404, "RESOURCE_NOT_FOUND")
		a.do(t, "PATCH", "/business-entities/"+entA.ID, map[string]any{"legal_name": "Hacked", "tax_regime": "unregistered", "version": 1},
			call{token: ownerB.AccessToken}).code(t, 404, "RESOURCE_NOT_FOUND")
	})

	t.Run("B can't attach a branch to A's entity", func(t *testing.T) {
		r := a.do(t, "POST", "/branches", map[string]any{"business_entity_id": entA.ID, "name": "Sneaky", "code": "SNK"},
			call{token: ownerB.AccessToken})
		r.code(t, 422, "VALIDATION_FAILED")
	})

	t.Run("same GSTIN and branch code are fine across tenants", func(t *testing.T) {
		var entB struct {
			ID string `json:"id"`
		}
		a.do(t, "POST", "/business-entities", map[string]any{"legal_name": "Beta", "tax_regime": "gst_regular",
			"tax_id": validGSTIN(t, "24AABCA1234A1Z")}, call{token: ownerB.AccessToken}).must(t, 201).into(t, &entB)
		a.do(t, "POST", "/branches", map[string]any{"business_entity_id": entB.ID, "name": "Beta Main", "code": "MAIN"},
			call{token: ownerB.AccessToken}).must(t, 201)
	})

	t.Run("RLS blocks reads and writes outside the scoped tenant", func(t *testing.T) {
		ctx := testCtx(t)
		err := a.appDB.WithScopeTx(ctx, ownerB.Tenant.ID, ownerB.User.ID, func(tx pgx.Tx) error {
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM branches WHERE id = $1`, brA.ID).Scan(&n); err != nil {
				return err
			}
			if n != 0 {
				t.Errorf("RLS let tenant B read tenant A's branch")
			}
			tag, err := tx.Exec(ctx, `UPDATE branches SET name = 'x' WHERE id = $1`, brA.ID)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 0 {
				t.Errorf("RLS let tenant B update tenant A's branch")
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		err = a.appDB.WithScopeTx(ctx, ownerB.Tenant.ID, ownerB.User.ID, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO roles (id, tenant_id, key, name) VALUES ($1, $2, 'evil', 'Evil')`,
				uuid.Must(uuid.NewV7()), ownerA.Tenant.ID)
			return err
		})
		if pgCode(err) != "42501" {
			t.Fatalf("insert into another tenant: want RLS violation 42501, got %v", err)
		}
	})

	t.Run("switch to a tenant you don't belong to", func(t *testing.T) {
		a.do(t, "POST", "/auth/switch-tenant", map[string]any{"tenant_id": ownerA.Tenant.ID},
			call{token: ownerB.AccessToken}).code(t, 403, "TENANT_ACCESS_DENIED")
	})
}

// addMember adds userID to tenantID with roleKey via the owner connection
// (member management endpoints arrive in a later phase).
func addMember(t *testing.T, tenantID, userID uuid.UUID, roleKey string, branchIDs ...string) uuid.UUID {
	t.Helper()
	ctx := testCtx(t)
	db := pool(t, env.ownerURL, 1)
	mid := uuid.Must(uuid.NewV7())
	if _, err := db.Exec(ctx, `INSERT INTO memberships (id, tenant_id, user_id) VALUES ($1, $2, $3)`, mid, tenantID, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO membership_roles (tenant_id, membership_id, role_id)
		SELECT $1, $2, id FROM roles WHERE tenant_id = $1 AND key = $3`, tenantID, mid, roleKey); err != nil {
		t.Fatal(err)
	}
	for _, b := range branchIDs {
		if _, err := db.Exec(ctx, `INSERT INTO membership_branches (tenant_id, membership_id, branch_id) VALUES ($1, $2, $3)`,
			tenantID, mid, b); err != nil {
			t.Fatal(err)
		}
	}
	return mid
}

func TestPermissionsAndBranchScope(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	owner := a.signUp(t, uniqueEmail("perm-owner"), "Gamma Retail")
	staffEmail := uniqueEmail("perm-staff")
	staff := a.signUp(t, staffEmail, "Staff Own Shop") // staff has their own tenant too

	var ent struct {
		ID string `json:"id"`
	}
	a.do(t, "POST", "/business-entities", map[string]any{"legal_name": "Gamma", "tax_regime": "unregistered"},
		call{token: owner.AccessToken}).must(t, 201).into(t, &ent)
	var b1, b2 struct {
		ID string `json:"id"`
	}
	a.do(t, "POST", "/branches", map[string]any{"business_entity_id": ent.ID, "name": "One", "code": "ONE"},
		call{token: owner.AccessToken}).must(t, 201).into(t, &b1)
	a.do(t, "POST", "/branches", map[string]any{"business_entity_id": ent.ID, "name": "Two", "code": "TWO"},
		call{token: owner.AccessToken}).must(t, 201).into(t, &b2)

	mid := addMember(t, owner.Tenant.ID, staff.User.ID, "cashier", b1.ID)

	// Staff switches into the owner's tenant.
	var sw session
	a.do(t, "POST", "/auth/switch-tenant", map[string]any{"tenant_id": owner.Tenant.ID},
		call{token: staff.AccessToken}).must(t, 200).into(t, &sw)
	if sw.Tenant == nil || sw.Tenant.ID != owner.Tenant.ID || len(sw.Memberships) != 2 {
		t.Fatalf("switch: %+v", sw)
	}
	tok := sw.AccessToken

	t.Run("cashier lacks manage permissions", func(t *testing.T) {
		a.do(t, "POST", "/branches", map[string]any{"business_entity_id": ent.ID, "name": "Three", "code": "THREE"},
			call{token: tok}).code(t, 403, "FORBIDDEN")
		a.do(t, "GET", "/tenant", nil, call{token: tok}).code(t, 403, "FORBIDDEN")
		a.do(t, "GET", "/roles", nil, call{token: tok}).code(t, 403, "FORBIDDEN")
	})

	t.Run("branch list is limited to assigned branches", func(t *testing.T) {
		var list []struct {
			ID string `json:"id"`
		}
		a.do(t, "GET", "/branches", nil, call{token: tok}).must(t, 200).into(t, &list)
		if len(list) != 1 || list[0].ID != b1.ID {
			t.Fatalf("branches: %+v", list)
		}
		var perms struct {
			Permissions []string `json:"permissions"`
			AllBranches bool     `json:"all_branches"`
			BranchIDs   []string `json:"branch_ids"`
		}
		a.do(t, "GET", "/me/permissions", nil, call{token: tok}).must(t, 200).into(t, &perms)
		if perms.AllBranches || len(perms.BranchIDs) != 1 || !slices.Contains(perms.Permissions, "org.branch.view") ||
			slices.Contains(perms.Permissions, "org.branch.manage") {
			t.Fatalf("permissions: %+v", perms)
		}
	})

	t.Run("permission change makes the token stale", func(t *testing.T) {
		ctx := testCtx(t)
		if _, err := pool(t, env.ownerURL, 1).Exec(ctx, `UPDATE memberships SET perms_version = perms_version + 1 WHERE id = $1`, mid); err != nil {
			t.Fatal(err)
		}
		if err := a.loader.Invalidate(ctx, owner.Tenant.ID, mid); err != nil {
			t.Fatal(err)
		}
		a.do(t, "GET", "/branches", nil, call{token: tok}).code(t, 401, "TOKEN_STALE")
		// Refreshing issues a token with the new version.
		var fresh session
		a.do(t, "POST", "/auth/refresh", nil, call{cookie: staff.cookie, headers: csrf}).must(t, 200).into(t, &fresh)
		if fresh.Tenant == nil || fresh.Tenant.ID != owner.Tenant.ID {
			t.Fatal("refresh lost the active tenant")
		}
		a.do(t, "GET", "/branches", nil, call{token: fresh.AccessToken}).must(t, 200)
	})

	t.Run("suspended membership loses access", func(t *testing.T) {
		ctx := testCtx(t)
		if _, err := pool(t, env.ownerURL, 1).Exec(ctx, `UPDATE memberships SET status = 'suspended' WHERE id = $1`, mid); err != nil {
			t.Fatal(err)
		}
		_ = a.loader.Invalidate(ctx, owner.Tenant.ID, mid)
		staffLogin := a.login(t, staffEmail, testPassword)
		if staffLogin.Tenant == nil || staffLogin.Tenant.ID == owner.Tenant.ID {
			t.Fatal("login must not pick a tenant with a suspended membership")
		}
		a.do(t, "POST", "/auth/switch-tenant", map[string]any{"tenant_id": owner.Tenant.ID},
			call{token: staffLogin.AccessToken}).code(t, 403, "TENANT_ACCESS_DENIED")
	})
}

func TestRefreshRotationAndReuse(t *testing.T) {
	p := relaxedPolicy()
	p.RefreshRaceGrace = 0 // any reuse is theft
	a := newApp(t, p)
	email := uniqueEmail("refresh")
	s := a.signUp(t, email, "Delta Foods")

	a.do(t, "POST", "/auth/refresh", nil, call{cookie: s.cookie}).code(t, 403, "CSRF_CHECK_FAILED")
	a.do(t, "POST", "/auth/refresh", nil, call{cookie: s.cookie,
		headers: map[string]string{"X-Requested-With": "nexusos", "Origin": "https://evil.example"}}).code(t, 403, "CSRF_CHECK_FAILED")

	r1 := a.do(t, "POST", "/auth/refresh", nil, call{cookie: s.cookie,
		headers: map[string]string{"X-Requested-With": "nexusos", "Origin": "http://localhost:5173"}}).must(t, 200)
	next := refreshCookie(r1)
	if next == "" || next == s.cookie {
		t.Fatal("refresh token not rotated")
	}
	var s1 session
	r1.into(t, &s1)

	// Replaying the rotated token revokes the whole session.
	a.do(t, "POST", "/auth/refresh", nil, call{cookie: s.cookie, headers: csrf}).code(t, 401, "SESSION_REVOKED")
	a.do(t, "POST", "/auth/refresh", nil, call{cookie: next, headers: csrf}).code(t, 401, "SESSION_REVOKED")
	a.do(t, "GET", "/me", nil, call{token: s1.AccessToken}).code(t, 401, "SESSION_REVOKED")
	a.mail.last(t, email, "session_revoked_reuse")

	t.Run("logout", func(t *testing.T) {
		s2 := a.login(t, email, testPassword)
		a.do(t, "POST", "/auth/logout", nil, call{cookie: s2.cookie, headers: csrf}).must(t, 204)
		a.do(t, "GET", "/me", nil, call{token: s2.AccessToken}).code(t, 401, "SESSION_REVOKED")
		// Logout deletes the refresh tokens, so the cookie is simply unknown now.
		a.do(t, "POST", "/auth/refresh", nil, call{cookie: s2.cookie, headers: csrf}).code(t, 401, "SESSION_EXPIRED")
		a.do(t, "POST", "/auth/logout", nil, call{cookie: "garbage", headers: csrf}).must(t, 204)
	})
}

func TestRefreshRaceGrace(t *testing.T) {
	a := newApp(t, relaxedPolicy()) // default grace
	s := a.signUp(t, uniqueEmail("race"), "Race Traders")
	r1 := a.do(t, "POST", "/auth/refresh", nil, call{cookie: s.cookie, headers: csrf}).must(t, 200)
	// A second tab presenting the just-rotated token gets a retryable conflict,
	// and the session survives.
	a.do(t, "POST", "/auth/refresh", nil, call{cookie: s.cookie, headers: csrf}).code(t, 409, "REFRESH_RACE")
	a.do(t, "POST", "/auth/refresh", nil, call{cookie: refreshCookie(r1), headers: csrf}).must(t, 200)
}

func TestLoginLockout(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	email := uniqueEmail("lock")
	a.signUp(t, email, "Lockout Ltd")

	for _, who := range []string{email, uniqueEmail("ghost")} {
		for i := 0; i < 9; i++ {
			a.do(t, "POST", "/auth/login", map[string]any{"email": who, "password": "wrong-password"}, call{}).
				code(t, 401, "INVALID_CREDENTIALS")
		}
		r := a.do(t, "POST", "/auth/login", map[string]any{"email": who, "password": "wrong-password"}, call{})
		r.code(t, 429, "ACCOUNT_LOCKED")
		if r.header.Get("Retry-After") == "" {
			t.Error("missing Retry-After")
		}
	}
	// Even the right password is refused while locked.
	a.do(t, "POST", "/auth/login", map[string]any{"email": email, "password": testPassword}, call{}).code(t, 429, "ACCOUNT_LOCKED")
	// Case and spacing don't bypass the lock.
	a.do(t, "POST", "/auth/login", map[string]any{"email": "  " + strings.ToUpper(email), "password": testPassword}, call{}).
		code(t, 429, "ACCOUNT_LOCKED")
}

func TestRateLimitPerIP(t *testing.T) {
	a := newApp(t, identity.DefaultPolicy())
	for i := 0; i < 3; i++ {
		a.do(t, "POST", "/auth/register", map[string]any{"owner_name": "R", "email": uniqueEmail("rl"), "password": testPassword,
			"business_name": "Rate Co", "accept_terms": true}, call{headers: map[string]string{"Idempotency-Key": uuid.NewString()}}).must(t, 202)
	}
	r := a.do(t, "POST", "/auth/register", map[string]any{"owner_name": "R", "email": uniqueEmail("rl"), "password": testPassword,
		"business_name": "Rate Co", "accept_terms": true}, call{headers: map[string]string{"Idempotency-Key": uuid.NewString()}})
	r.code(t, 429, "RATE_LIMITED")
	if r.header.Get("Retry-After") == "" {
		t.Error("missing Retry-After")
	}
}

func TestPasswordResetAndChange(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	email := uniqueEmail("pw")
	first := a.signUp(t, email, "Epsilon Electricals")
	second := a.login(t, email, testPassword)

	// Unknown emails get the same response and no email.
	ghost := uniqueEmail("ghost")
	a.do(t, "POST", "/auth/password/forgot", map[string]any{"email": ghost}, call{}).must(t, 202)
	if a.mail.count(ghost, "password_reset_code") != 0 {
		t.Fatal("sent a reset code to an unknown email")
	}

	a.do(t, "POST", "/auth/password/forgot", map[string]any{"email": email}, call{}).must(t, 202)
	code := a.mail.last(t, email, "password_reset_code").Data["code"]
	a.do(t, "POST", "/auth/password/reset", map[string]any{"email": ghost, "code": code, "new_password": "Monsoon-Abacus-77"}, call{}).
		code(t, 422, "OTP_INVALID")
	a.do(t, "POST", "/auth/password/reset", map[string]any{"email": email, "code": code, "new_password": "Monsoon-Abacus-77"}, call{}).must(t, 204)

	// Every session is signed out; the old password stops working.
	a.do(t, "GET", "/me", nil, call{token: first.AccessToken}).code(t, 401, "SESSION_REVOKED")
	a.do(t, "GET", "/me", nil, call{token: second.AccessToken}).code(t, 401, "SESSION_REVOKED")
	a.do(t, "POST", "/auth/login", map[string]any{"email": email, "password": testPassword}, call{}).code(t, 401, "INVALID_CREDENTIALS")
	a.do(t, "POST", "/auth/password/reset", map[string]any{"email": email, "code": code, "new_password": "Monsoon-Abacus-78"}, call{}).
		code(t, 422, "OTP_INVALID")

	// Change password keeps the current session and ends the others.
	cur := a.login(t, email, "Monsoon-Abacus-77")
	other := a.login(t, email, "Monsoon-Abacus-77")
	a.do(t, "PUT", "/me/password", map[string]any{"current_password": "wrong", "new_password": "Tamarind-Compass-19"},
		call{token: cur.AccessToken}).code(t, 401, "INVALID_CREDENTIALS")
	a.do(t, "PUT", "/me/password", map[string]any{"current_password": "Monsoon-Abacus-77", "new_password": "Tamarind-Compass-19"},
		call{token: cur.AccessToken}).must(t, 204)
	a.do(t, "GET", "/me", nil, call{token: cur.AccessToken}).must(t, 200)
	a.do(t, "GET", "/me", nil, call{token: other.AccessToken}).code(t, 401, "SESSION_REVOKED")

	var sessions []struct {
		ID      uuid.UUID `json:"id"`
		Current bool      `json:"current"`
	}
	a.do(t, "GET", "/me/sessions", nil, call{token: cur.AccessToken}).must(t, 200).into(t, &sessions)
	if len(sessions) != 1 || !sessions[0].Current || sessions[0].ID != cur.SessionID {
		t.Fatalf("sessions: %+v", sessions)
	}
	a.do(t, "DELETE", "/me/sessions/"+uuid.NewString(), nil, call{token: cur.AccessToken}).code(t, 404, "RESOURCE_NOT_FOUND")
}

// inlineQueue runs data tasks synchronously, through the same entry point
// the worker uses (Run builds the tenant context from the task payload).
type inlineQueue struct{ svc *dataio.Service }

func (q inlineQueue) Enqueue(ctx context.Context, taskType string, t dataio.Task) error {
	if err := q.svc.Run(context.WithoutCancel(ctx), taskType, t); err != nil {
		fmt.Println("INLINE TASK FAILED:", taskType, err) // visible in test output
		panic(fmt.Sprintf("task %s failed: %v", taskType, err))
	}
	return nil
}
