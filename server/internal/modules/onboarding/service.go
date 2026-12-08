// Package onboarding tracks the setup wizard of a new business (doc 08):
// step status, autosaved drafts, completing and skipping steps, launching
// the business, and the setup checklist shown after launch.
//
// Steps write their real records through the owning modules' endpoints
// (PATCH /tenant, /business-entities, /branches, catalogue, customers, team).
// Completing a step checks that those records exist, so the wizard state can
// never claim more than the data shows.
package onboarding

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/audit"
	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/tenancy"
)

// MaxDraftBytes caps an autosaved draft.
const MaxDraftBytes = 32 << 10

// check returns a problem when the step's records are missing or invalid.
type check func(ctx context.Context, tx pgx.Tx) (string, error)

type stepDef struct {
	Key      string
	Required bool
	check    check
}

// Steps in wizard order. Printing and notification steps arrive with the
// features they configure (doc 08 lists them; they are not offered before).
var steps = []stepDef{
	{Key: "business_profile", Required: true, check: exists(
		`SELECT state IS NOT NULL FROM tenants WHERE id = app_current_tenant()`,
		"Add the state where the business is based.")},
	{Key: "entities_tax", Required: true, check: exists(
		`SELECT EXISTS (SELECT 1 FROM business_entities WHERE is_default AND archived_at IS NULL)`,
		"Add the business entity: its legal name and GST registration.")},
	{Key: "branches", Required: true, check: exists(
		`SELECT EXISTS (SELECT 1 FROM branches WHERE is_default AND status = 'active' AND archived_at IS NULL)`,
		"Add at least one active branch and make it the default.")},
	{Key: "modules", Required: true},
	{Key: "products"},
	{Key: "customers"},
	{Key: "team"},
	{Key: "preferences"},
}

func exists(query, problem string) check {
	return func(ctx context.Context, tx pgx.Tx) (string, error) {
		var ok bool
		if err := tx.QueryRow(ctx, query).Scan(&ok); err != nil {
			return "", err
		}
		if ok {
			return "", nil
		}
		return problem, nil
	}
}

func lookup(key string) (stepDef, bool) {
	for _, s := range steps {
		if s.Key == key {
			return s, true
		}
	}
	return stepDef{}, false
}

// Invalidator drops cached access, which carries the tenant status.
type Invalidator interface {
	Invalidate(ctx context.Context, tenantID, membershipID uuid.UUID) error
}

type Service struct {
	tx     *database.TxManager
	access Invalidator
}

func NewService(tx *database.TxManager, access Invalidator) *Service {
	return &Service{tx: tx, access: access}
}

// Step is one wizard step as the client sees it.
type Step struct {
	Key      string `json:"key"`
	Required bool   `json:"required"`
	// pending, completed, skipped, or action_required (completed, but its
	// records are no longer valid).
	Status      string          `json:"status"`
	Problem     *string         `json:"problem"`
	Draft       json.RawMessage `json:"draft"`
	CompletedAt *time.Time      `json:"completed_at"`
}

// State is the whole wizard. CurrentStep is where the client should resume;
// "review" when only launching is left; null when nothing is left.
type State struct {
	Status       string     `json:"status"`
	TenantStatus string     `json:"tenant_status"`
	CurrentStep  *string    `json:"current_step"`
	StartedAt    *time.Time `json:"started_at"`
	CompletedAt  *time.Time `json:"completed_at"`
	Steps        []Step     `json:"steps"`
}

func tc(ctx context.Context) tenancy.Context {
	t, _ := tenancy.From(ctx)
	return t
}

func errNoStep() error { return apperr.NotFound("No such setup step.") }

func (s *Service) State(ctx context.Context) (State, error) {
	var st State
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var err error
		st, err = load(ctx, tx)
		return err
	})
	return st, err
}

func load(ctx context.Context, tx pgx.Tx) (State, error) {
	var st State
	if err := tx.QueryRow(ctx, `SELECT status FROM tenants WHERE id = app_current_tenant()`).Scan(&st.TenantStatus); err != nil {
		return st, err
	}
	err := tx.QueryRow(ctx, `SELECT started_at, completed_at FROM onboarding_progress`).Scan(&st.StartedAt, &st.CompletedAt)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return st, err
	}
	type row struct {
		status      string
		data        []byte
		completedAt *time.Time
	}
	stored := map[string]row{}
	rows, err := tx.Query(ctx, `SELECT step_key, status, data, completed_at FROM onboarding_steps`)
	if err != nil {
		return st, err
	}
	for rows.Next() {
		var k string
		var r row
		if err := rows.Scan(&k, &r.status, &r.data, &r.completedAt); err != nil {
			rows.Close()
			return st, err
		}
		stored[k] = r
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return st, err
	}

	actionRequired := false
	for _, d := range steps {
		r, ok := stored[d.Key]
		step := Step{Key: d.Key, Required: d.Required, Status: "pending", Draft: json.RawMessage(`{}`)}
		if ok {
			step.Status, step.CompletedAt = r.status, r.completedAt
			if len(r.data) > 0 {
				step.Draft = r.data
			}
		}
		if step.Status == "completed" && d.check != nil {
			problem, err := d.check(ctx, tx)
			if err != nil {
				return st, err
			}
			if problem != "" {
				step.Status, step.Problem = "action_required", &problem
				actionRequired = true
			}
		}
		st.Steps = append(st.Steps, step)
	}

	launched := st.TenantStatus != "onboarding"
	switch {
	case actionRequired:
		st.Status = "action_required"
	case launched:
		st.Status = "completed"
	case st.StartedAt == nil:
		st.Status = "not_started"
	default:
		st.Status = "in_progress"
	}
	st.CurrentStep = currentStep(st.Steps, launched)
	return st, nil
}

func currentStep(list []Step, launched bool) *string {
	for _, s := range list {
		if s.Required && s.Status != "completed" {
			return &s.Key
		}
	}
	for _, s := range list {
		if s.Status == "pending" {
			return &s.Key
		}
	}
	if !launched {
		review := "review"
		return &review
	}
	return nil
}

// touch records that setup has started.
func touch(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID) error {
	_, err := tx.Exec(ctx, `INSERT INTO onboarding_progress (tenant_id) VALUES ($1) ON CONFLICT (tenant_id) DO NOTHING`, tenantID)
	return err
}

// SaveDraft stores partial form values for a step (autosave). It never
// changes the step's status.
func (s *Service) SaveDraft(ctx context.Context, key string, data json.RawMessage) (Step, error) {
	if _, ok := lookup(key); !ok {
		return Step{}, errNoStep()
	}
	f := httpx.FieldErrors{}
	var obj map[string]any
	if len(data) == 0 || json.Unmarshal(data, &obj) != nil || obj == nil {
		f.Add("data", "Send the draft as a JSON object.")
	} else if len(data) > MaxDraftBytes {
		f.Add("data", "The draft is too large (32 KB at most).")
	}
	if err := f.Err(); err != nil {
		return Step{}, err
	}
	var out Step
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		c := tc(ctx)
		if err := touch(ctx, tx, c.TenantID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO onboarding_steps (tenant_id, step_key, data, updated_by) VALUES ($1, $2, $3, $4)
			ON CONFLICT (tenant_id, step_key) DO UPDATE SET data = EXCLUDED.data, updated_by = EXCLUDED.updated_by`,
			c.TenantID, key, []byte(data), c.UserID); err != nil {
			return err
		}
		st, err := load(ctx, tx)
		if err != nil {
			return err
		}
		out = findStep(st, key)
		return nil
	})
	return out, err
}

func findStep(st State, key string) Step {
	i := slices.IndexFunc(st.Steps, func(s Step) bool { return s.Key == key })
	return st.Steps[i]
}

// Complete marks a step done after checking its records, and clears its draft.
// Completing again is allowed (the step's records may have been edited).
func (s *Service) Complete(ctx context.Context, key string) (State, error) {
	d, ok := lookup(key)
	if !ok {
		return State{}, errNoStep()
	}
	var st State
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		c := tc(ctx)
		if d.check != nil {
			problem, err := d.check(ctx, tx)
			if err != nil {
				return err
			}
			if problem != "" {
				return apperr.Conflict("STEP_INCOMPLETE", problem).WithDetails(map[string]any{"step": key})
			}
		}
		if err := touch(ctx, tx, c.TenantID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO onboarding_steps (tenant_id, step_key, status, completed_at, updated_by) VALUES ($1, $2, 'completed', now(), $3)
			ON CONFLICT (tenant_id, step_key) DO UPDATE SET status = 'completed', data = '{}', completed_at = now(),
			  updated_by = EXCLUDED.updated_by`, c.TenantID, key, c.UserID); err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, audit.Entry{TenantID: c.TenantID, ActorID: c.UserID,
			Action: "onboarding.step_completed", EntityType: "tenant", EntityID: c.TenantID,
			After: map[string]string{"step": key}}); err != nil {
			return err
		}
		var err error
		st, err = load(ctx, tx)
		return err
	})
	return st, err
}

// Skip leaves an optional step for later; it shows on the setup checklist.
func (s *Service) Skip(ctx context.Context, key string) (State, error) {
	d, ok := lookup(key)
	if !ok {
		return State{}, errNoStep()
	}
	if d.Required {
		return State{}, apperr.Conflict("STEP_REQUIRED", "This step is required and can't be skipped.")
	}
	var st State
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		c := tc(ctx)
		if err := touch(ctx, tx, c.TenantID); err != nil {
			return err
		}
		// A completed step stays completed.
		if _, err := tx.Exec(ctx, `
			INSERT INTO onboarding_steps (tenant_id, step_key, status, updated_by) VALUES ($1, $2, 'skipped', $3)
			ON CONFLICT (tenant_id, step_key) DO UPDATE SET
			  status = CASE WHEN onboarding_steps.status = 'completed' THEN 'completed' ELSE 'skipped' END,
			  updated_by = EXCLUDED.updated_by`, c.TenantID, key, c.UserID); err != nil {
			return err
		}
		var err error
		st, err = load(ctx, tx)
		return err
	})
	return st, err
}

// Launch finishes setup: every required step must be completed and still
// valid. The business becomes active. Launching again is a no-op.
func (s *Service) Launch(ctx context.Context) (State, error) {
	var st State
	var members []uuid.UUID
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		c := tc(ctx)
		var status string
		if err := tx.QueryRow(ctx, `SELECT status FROM tenants WHERE id = app_current_tenant() FOR UPDATE`).Scan(&status); err != nil {
			return err
		}
		current, err := load(ctx, tx)
		if err != nil {
			return err
		}
		if status != "onboarding" {
			st = current
			return nil
		}
		var missing []string
		for _, step := range current.Steps {
			if step.Required && step.Status != "completed" {
				missing = append(missing, step.Key)
			}
		}
		if len(missing) > 0 {
			return apperr.Conflict("ONBOARDING_INCOMPLETE", "Finish the required steps first.").
				WithDetails(map[string]any{"steps": missing})
		}
		if _, err := tx.Exec(ctx, `UPDATE tenants SET status = 'active', version = version + 1 WHERE id = app_current_tenant()`); err != nil {
			return err
		}
		if err := touch(ctx, tx, c.TenantID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE onboarding_progress SET completed_at = now(), completed_by = $1`, c.UserID); err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, audit.Entry{TenantID: c.TenantID, ActorID: c.UserID,
			Action: "tenant.launched", EntityType: "tenant", EntityID: c.TenantID,
			Before: map[string]string{"status": "onboarding"}, After: map[string]string{"status": "active"}}); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT id FROM memberships WHERE tenant_id = app_current_tenant()`)
		if err != nil {
			return err
		}
		if members, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID]); err != nil {
			return err
		}
		st, err = load(ctx, tx)
		return err
	})
	if err != nil {
		return State{}, err
	}
	// Cached access carries the tenant status; refresh it now rather than in a minute.
	for _, m := range members {
		_ = s.access.Invalidate(ctx, tc(ctx).TenantID, m) // best effort: the cache expires anyway
	}
	return st, nil
}

// ChecklistItem is one setup task shown after launch.
type ChecklistItem struct {
	Key   string `json:"key"`
	Title string `json:"title"`
	Done  bool   `json:"done"`
	// Path is the page that does it, relative to the management workspace.
	Path string `json:"path"`
}

type Checklist struct {
	Dismissed bool            `json:"dismissed"`
	Items     []ChecklistItem `json:"items"`
}

// Checklist lists what is still worth setting up, from real data.
func (s *Service) Checklist(ctx context.Context) (Checklist, error) {
	var out Checklist
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var dismissed *time.Time
		err := tx.QueryRow(ctx, `SELECT checklist_dismissed_at FROM onboarding_progress`).Scan(&dismissed)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		out.Dismissed = dismissed != nil
		var products, customers, members, priceLists int
		if err := tx.QueryRow(ctx, `SELECT
			(SELECT count(*) FROM products WHERE archived_at IS NULL),
			(SELECT count(*) FROM customers WHERE archived_at IS NULL),
			(SELECT count(*) FROM memberships WHERE tenant_id = app_current_tenant() AND status = 'active'),
			(SELECT count(*) FROM price_lists WHERE archived_at IS NULL)`).
			Scan(&products, &customers, &members, &priceLists); err != nil {
			return err
		}
		st, err := load(ctx, tx)
		if err != nil {
			return err
		}
		for _, step := range st.Steps {
			if step.Status == "action_required" && step.Problem != nil {
				out.Items = append(out.Items, ChecklistItem{Key: "fix_" + step.Key, Title: *step.Problem, Path: "onboarding"})
			}
		}
		out.Items = append(out.Items,
			ChecklistItem{Key: "products", Title: "Add your products", Done: products > 0, Path: "catalog/products"},
			ChecklistItem{Key: "customers", Title: "Add your customers", Done: customers > 0, Path: "customers"},
			ChecklistItem{Key: "team", Title: "Invite your team", Done: members > 1, Path: "settings/team"},
			ChecklistItem{Key: "price_lists", Title: "Set up price lists or offers", Done: priceLists > 0, Path: "pricing/price-lists"},
		)
		return nil
	})
	return out, err
}

// DismissChecklist hides the checklist from the dashboard.
func (s *Service) DismissChecklist(ctx context.Context) error {
	return s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		c := tc(ctx)
		if err := touch(ctx, tx, c.TenantID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE onboarding_progress SET checklist_dismissed_at = now() WHERE checklist_dismissed_at IS NULL`)
		return err
	})
}
