package identity

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/tenancy"
)

// Table preferences (doc 03 "Tables"): per user and tenant, the column
// layout and saved views of one table. The web app owns their meaning; the
// server checks shape and size only.

const (
	maxTableColumns = 60
	maxSavedViews   = 20
	maxViewQuery    = 2000
)

var (
	tableKeyPattern  = regexp.MustCompile(`^[a-z][a-z0-9_]{0,29}(\.[a-z][a-z0-9_]{0,29}){0,2}$`)
	columnKeyPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)
	viewIDPattern    = regexp.MustCompile(`^[A-Za-z0-9-]{1,40}$`)
)

type TableColumn struct {
	Key     string `json:"key"`
	Visible bool   `json:"visible"`
	Width   *int   `json:"width"`
}

type SavedView struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Query string `json:"query"`
}

type TablePreferences struct {
	TableKey   string        `json:"table_key"`
	Columns    []TableColumn `json:"columns"`
	SavedViews []SavedView   `json:"saved_views"`
	UpdatedAt  *time.Time    `json:"updated_at"`
}

type TablePreferencesInput struct {
	Columns    []TableColumn `json:"columns"`
	SavedViews []SavedView   `json:"saved_views"`
}

func errNoTable() error { return apperr.NotFound("No such table.") }

// TablePreferences returns the caller's settings for a table, or empty ones.
func (s *Service) TablePreferences(ctx context.Context, key string) (TablePreferences, error) {
	if !tableKeyPattern.MatchString(key) {
		return TablePreferences{}, errNoTable()
	}
	p := TablePreferences{TableKey: key, Columns: []TableColumn{}, SavedViews: []SavedView{}}
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var updated time.Time
		err := tx.QueryRow(ctx, `SELECT columns, saved_views, updated_at FROM table_preferences
			WHERE tenant_id = app_current_tenant() AND user_id = $1 AND table_key = $2`, userOf(ctx), key).
			Scan(&p.Columns, &p.SavedViews, &updated)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		p.UpdatedAt = &updated
		return err
	})
	return p, err
}

// SaveTablePreferences replaces the caller's settings for a table.
func (s *Service) SaveTablePreferences(ctx context.Context, key string, in TablePreferencesInput) (TablePreferences, error) {
	if !tableKeyPattern.MatchString(key) {
		return TablePreferences{}, errNoTable()
	}
	if err := normaliseTablePreferences(&in); err != nil {
		return TablePreferences{}, err
	}
	p := TablePreferences{TableKey: key, Columns: in.Columns, SavedViews: in.SavedViews}
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var updated time.Time
		err := tx.QueryRow(ctx, `
			INSERT INTO table_preferences (tenant_id, user_id, table_key, columns, saved_views)
			VALUES (app_current_tenant(), $1, $2, $3, $4)
			ON CONFLICT (tenant_id, user_id, table_key)
			DO UPDATE SET columns = EXCLUDED.columns, saved_views = EXCLUDED.saved_views
			RETURNING updated_at`, userOf(ctx), key, in.Columns, in.SavedViews).Scan(&updated)
		p.UpdatedAt = &updated
		return err
	})
	return p, err
}

func userOf(ctx context.Context) any {
	tc, _ := tenancy.From(ctx)
	return tc.UserID
}

func normaliseTablePreferences(in *TablePreferencesInput) error {
	f := httpx.FieldErrors{}
	if in.Columns == nil {
		in.Columns = []TableColumn{}
	}
	if in.SavedViews == nil {
		in.SavedViews = []SavedView{}
	}
	if len(in.Columns) > maxTableColumns {
		f.Add("columns", fmt.Sprintf("At most %d columns.", maxTableColumns))
	}
	seen := map[string]bool{}
	for i, c := range in.Columns {
		field := fmt.Sprintf("columns[%d]", i)
		switch {
		case !columnKeyPattern.MatchString(c.Key):
			f.Add(field+".key", "Use lower-case letters, digits and underscores.")
		case seen[c.Key]:
			f.Add(field+".key", "Each column can appear once.")
		}
		seen[c.Key] = true
		if c.Width != nil && (*c.Width < 40 || *c.Width > 1200) {
			f.Add(field+".width", "Use 40–1200 pixels.")
		}
	}
	if len(in.SavedViews) > maxSavedViews {
		f.Add("saved_views", fmt.Sprintf("At most %d saved views.", maxSavedViews))
	}
	ids, names := map[string]bool{}, map[string]bool{}
	for i := range in.SavedViews {
		v := &in.SavedViews[i]
		field := fmt.Sprintf("saved_views[%d]", i)
		v.Name = strings.TrimSpace(v.Name)
		v.Query = strings.TrimPrefix(strings.TrimSpace(v.Query), "?")
		switch {
		case !viewIDPattern.MatchString(v.ID):
			f.Add(field+".id", "Use 1–40 letters, digits or hyphens.")
		case ids[v.ID]:
			f.Add(field+".id", "Each view needs its own id.")
		}
		ids[v.ID] = true
		lower := strings.ToLower(v.Name)
		switch {
		case v.Name == "" || len([]rune(v.Name)) > 60:
			f.Add(field+".name", "Use 1–60 characters.")
		case names[lower]:
			f.Add(field+".name", "A view with this name already exists.")
		}
		names[lower] = true
		if len(v.Query) > maxViewQuery || strings.IndexFunc(v.Query, unicode.IsControl) >= 0 {
			f.Add(field+".query", fmt.Sprintf("Use at most %d printable characters.", maxViewQuery))
		}
	}
	return f.Err()
}

// EnabledModules returns the active tenant's enabled workspaces.
func (s *Service) EnabledModules(ctx context.Context) ([]string, error) {
	out := []string{}
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT enabled_modules FROM tenant_settings WHERE tenant_id = app_current_tenant()`).Scan(&out)
	})
	if out == nil {
		out = []string{}
	}
	return out, err
}

// MyBranch is a branch the caller may work in.
type MyBranch struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Code      string `json:"code"`
	IsDefault bool   `json:"is_default"`
	// Accessible is false for branches listed only as a counterpart (a
	// transfer's destination), where the caller can't work.
	Accessible bool `json:"accessible"`
}

// MyBranches lists the active branches the caller may work in (all of them,
// or the membership's branch list), default first. Every member needs it to
// pick a branch, not only holders of org.branch.view. With everyBranch it
// lists every active branch of the tenant (names only), marking which are
// accessible, so a transfer can name its destination.
func (s *Service) MyBranches(ctx context.Context, all bool, ids []string, everyBranch bool) ([]MyBranch, error) {
	out := []MyBranch{}
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id::text, name, code, is_default, ($1 OR id::text = ANY($2)) FROM branches
			WHERE archived_at IS NULL AND ($3 OR $1 OR id::text = ANY($2))
			ORDER BY is_default DESC, name`, all, ids, everyBranch)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (MyBranch, error) {
			var b MyBranch
			err := r.Scan(&b.ID, &b.Name, &b.Code, &b.IsDefault, &b.Accessible)
			return b, err
		})
		return err
	})
	if out == nil {
		out = []MyBranch{}
	}
	return out, err
}
