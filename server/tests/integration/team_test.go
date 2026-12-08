//go:build integration

package integration

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

type roleDTO struct {
	ID          string   `json:"id"`
	Key         string   `json:"key"`
	Name        string   `json:"name"`
	IsSystem    bool     `json:"is_system"`
	IsOwner     bool     `json:"is_owner"`
	Permissions []string `json:"permissions"`
	Version     int      `json:"version"`
}

type memberDTO struct {
	MembershipID   string                 `json:"membership_id"`
	User           struct{ Email string } `json:"user"`
	Status         string                 `json:"status"`
	IsOwner        bool                   `json:"is_owner"`
	IsAccountOwner bool                   `json:"is_account_owner"`
	IsYou          bool                   `json:"is_you"`
	Roles          []struct{ Key string } `json:"roles"`
	AllBranches    bool                   `json:"all_branches"`
	BranchIDs      []string               `json:"branch_ids"`
	Version        int                    `json:"version"`
}

type invitationDTO struct {
	ID        string                 `json:"id"`
	Email     string                 `json:"email"`
	Status    string                 `json:"status"`
	SendCount int                    `json:"send_count"`
	Roles     []struct{ Key string } `json:"roles"`
}

type previewDTO struct {
	Business      string   `json:"business"`
	InvitedBy     string   `json:"invited_by"`
	EmailHint     string   `json:"email_hint"`
	Roles         []string `json:"roles"`
	AccountExists bool     `json:"account_exists"`
}

// inviteToken extracts the token from the last invitation email to `to`.
func (a *app) inviteToken(t *testing.T, to string) string {
	t.Helper()
	link := a.mail.last(t, to, "team_invitation").Data["link"]
	const prefix = "http://localhost:5173/invite/"
	if !strings.HasPrefix(link, prefix) {
		t.Fatalf("invitation link %q", link)
	}
	return strings.TrimPrefix(link, prefix)
}

func TestTeam(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	ownerEmail := uniqueEmail("team-owner")
	owner := a.signUp(t, ownerEmail, "Team Traders")
	own := call{token: owner.AccessToken}

	var ent struct{ ID string }
	a.do(t, "POST", "/business-entities", map[string]any{"legal_name": "Team Traders", "tax_regime": "unregistered"}, own).
		must(t, 201).into(t, &ent)
	var b1, b2 struct{ ID string }
	a.do(t, "POST", "/branches", map[string]any{"business_entity_id": ent.ID, "name": "North", "code": "NOR"}, own).must(t, 201).into(t, &b1)
	a.do(t, "POST", "/branches", map[string]any{"business_entity_id": ent.ID, "name": "South", "code": "SOU"}, own).must(t, 201).into(t, &b2)

	roles := func(t *testing.T, c call) map[string]roleDTO {
		t.Helper()
		var list []roleDTO
		a.do(t, "GET", "/roles", nil, c).must(t, 200).into(t, &list)
		out := map[string]roleDTO{}
		for _, r := range list {
			out[r.Key] = r
		}
		return out
	}
	members := func(t *testing.T, c call) map[string]memberDTO {
		t.Helper()
		var list []memberDTO
		a.do(t, "GET", "/team/members", nil, c).must(t, 200).into(t, &list)
		out := map[string]memberDTO{}
		for _, m := range list {
			out[strings.ToLower(m.User.Email)] = m
		}
		return out
	}
	r := roles(t, own)
	invite := func(c call, email string, roleIDs []string, all bool, branches ...string) resp {
		if branches == nil {
			branches = []string{}
		}
		return a.do(t, "POST", "/team/invitations", map[string]any{"email": email, "role_ids": roleIDs,
			"all_branches": all, "branch_ids": branches}, c)
	}

	// ── A new person accepts with a new account. ──
	adminEmail := uniqueEmail("team-admin")
	var adminSess session
	t.Run("invite and accept with a new account", func(t *testing.T) {
		var inv invitationDTO
		invite(own, adminEmail, []string{r["admin"].ID}, true).must(t, 201).into(t, &inv)
		if inv.Status != "pending" || inv.SendCount != 1 || len(inv.Roles) != 1 || inv.Roles[0].Key != "admin" {
			t.Fatalf("invitation: %+v", inv)
		}
		token := a.inviteToken(t, adminEmail)

		var p previewDTO
		a.do(t, "POST", "/invitations/preview", map[string]any{"token": token}, call{}).must(t, 200).into(t, &p)
		if p.Business != "Team Traders" || p.AccountExists || !slices.Equal(p.Roles, []string{"Admin"}) ||
			strings.Contains(p.EmailHint, adminEmail[1:strings.Index(adminEmail, "@")]) {
			t.Fatalf("preview: %+v", p)
		}

		res := a.do(t, "POST", "/invitations/accept", map[string]any{"token": token, "name": "Asha Admin", "password": "password"}, call{})
		res.code(t, 422, "VALIDATION_FAILED")
		res = a.do(t, "POST", "/invitations/accept", map[string]any{"token": token, "name": "Asha Admin", "password": testPassword}, call{}).must(t, 201)
		res.into(t, &adminSess)
		if adminSess.Tenant == nil || adminSess.Tenant.ID != owner.Tenant.ID || refreshCookie(res) == "" {
			t.Fatalf("accept session: %s", res.Data)
		}
		// Single use.
		a.do(t, "POST", "/invitations/accept", map[string]any{"token": token, "name": "X", "password": testPassword}, call{}).
			code(t, 404, "INVITATION_INVALID")
		a.do(t, "POST", "/invitations/preview", map[string]any{"token": "nope"}, call{}).code(t, 404, "INVITATION_INVALID")
		// The new member can sign in.
		a.login(t, adminEmail, testPassword)
		// Already a member now.
		invite(own, adminEmail, []string{r["cashier"].ID}, true).code(t, 409, "ALREADY_MEMBER")
	})

	// ── An existing NexusOS user joins. ──
	staffEmail := uniqueEmail("team-staff")
	staff := a.signUp(t, staffEmail, "Staff Side Shop")
	var staffTok string
	t.Run("an existing user joins with their own account", func(t *testing.T) {
		invite(own, staffEmail, []string{r["cashier"].ID}, false, b1.ID).must(t, 201)
		invite(own, staffEmail, []string{r["cashier"].ID}, false, b1.ID).code(t, 409, "INVITATION_EXISTS")
		token := a.inviteToken(t, staffEmail)

		var p previewDTO
		a.do(t, "POST", "/invitations/preview", map[string]any{"token": token}, call{}).must(t, 200).into(t, &p)
		if !p.AccountExists {
			t.Fatalf("preview should know the account exists: %+v", p)
		}
		a.do(t, "POST", "/invitations/accept", map[string]any{"token": token, "name": "Sam", "password": testPassword}, call{}).
			code(t, 409, "ACCOUNT_EXISTS")
		// Someone else's account can't use the link.
		a.do(t, "POST", "/invitations/join", map[string]any{"token": token}, call{token: adminSess.AccessToken}).
			code(t, 403, "INVITATION_EMAIL_MISMATCH")
		a.do(t, "POST", "/invitations/join", map[string]any{"token": token}, call{}).code(t, 401, "UNAUTHENTICATED")

		var sw session
		a.do(t, "POST", "/invitations/join", map[string]any{"token": token}, call{token: staff.AccessToken}).must(t, 200).into(t, &sw)
		if sw.Tenant == nil || sw.Tenant.ID != owner.Tenant.ID || len(sw.Memberships) != 2 {
			t.Fatalf("join: %+v", sw)
		}
		staffTok = sw.AccessToken
		// Branch-scoped cashier: sees only North.
		var branches []struct{ ID string }
		a.do(t, "GET", "/branches", nil, call{token: staffTok}).must(t, 200).into(t, &branches)
		if len(branches) != 1 || branches[0].ID != b1.ID {
			t.Fatalf("cashier branches: %+v", branches)
		}
		a.do(t, "GET", "/team/members", nil, call{token: staffTok}).code(t, 403, "FORBIDDEN")
	})

	t.Run("member list", func(t *testing.T) {
		ms := members(t, own)
		o, ad, st := ms[strings.ToLower(ownerEmail)], ms[strings.ToLower(adminEmail)], ms[strings.ToLower(staffEmail)]
		if !o.IsYou || !o.IsOwner || !o.IsAccountOwner || !o.AllBranches {
			t.Fatalf("owner: %+v", o)
		}
		if ad.IsYou || !ad.AllBranches || ad.Roles[0].Key != "admin" || ad.Status != "active" {
			t.Fatalf("admin: %+v", ad)
		}
		if st.AllBranches || !slices.Equal(st.BranchIDs, []string{b1.ID}) || st.Roles[0].Key != "cashier" {
			t.Fatalf("staff: %+v", st)
		}
	})

	t.Run("guards on who can be changed", func(t *testing.T) {
		ms := members(t, own)
		o := ms[strings.ToLower(ownerEmail)]
		a.do(t, "POST", "/team/members/"+o.MembershipID+"/suspend", nil, own).code(t, 409, "CANNOT_CHANGE_OWN_ACCESS")
		adm := call{token: adminSess.AccessToken}
		a.do(t, "POST", "/team/members/"+o.MembershipID+"/suspend", nil, adm).code(t, 409, "ACCOUNT_OWNER")
		// Admins can't hand out the owner role.
		invite(adm, uniqueEmail("x"), []string{r["owner"].ID}, true).code(t, 403, "OWNER_ONLY")
	})

	t.Run("changing access makes old tokens stale", func(t *testing.T) {
		st := members(t, own)[strings.ToLower(staffEmail)]
		body := map[string]any{"role_ids": []string{r["salesperson"].ID}, "all_branches": false,
			"branch_ids": []string{b2.ID}, "version": st.Version + 5}
		a.do(t, "PATCH", "/team/members/"+st.MembershipID, body, own).code(t, 409, "VERSION_CONFLICT")
		body["version"] = st.Version
		body["branch_ids"] = []string{uuid.NewString()}
		a.do(t, "PATCH", "/team/members/"+st.MembershipID, body, own).code(t, 422, "VALIDATION_FAILED")
		body["branch_ids"] = []string{b2.ID}
		var m memberDTO
		a.do(t, "PATCH", "/team/members/"+st.MembershipID, body, own).must(t, 200).into(t, &m)
		if m.Roles[0].Key != "salesperson" || !slices.Equal(m.BranchIDs, []string{b2.ID}) || m.Version != st.Version+1 {
			t.Fatalf("updated: %+v", m)
		}
		a.do(t, "GET", "/branches", nil, call{token: staffTok}).code(t, 401, "TOKEN_STALE")
	})

	// ── A branch-limited team lead with a custom role. ──
	var lead call
	var leadRole roleDTO
	t.Run("custom role and no privilege escalation", func(t *testing.T) {
		in := map[string]any{"name": "Team Lead", "description": "Hires counter staff",
			"permissions": []string{"team.member.view", "team.member.manage", "team.invitation.manage", "customers.customer.view"}}
		a.do(t, "POST", "/roles", in, own).must(t, 201).into(t, &leadRole)
		if leadRole.Key != "team_lead" || leadRole.IsSystem || len(leadRole.Permissions) != 4 || leadRole.Version != 1 {
			t.Fatalf("role: %+v", leadRole)
		}
		a.do(t, "POST", "/roles", in, own).code(t, 409, "ROLE_NAME_TAKEN")
		a.do(t, "POST", "/roles", map[string]any{"name": "Bad", "permissions": []string{"nope.nope.nope"}}, own).
			code(t, 422, "VALIDATION_FAILED")

		leadEmail := uniqueEmail("team-lead")
		invite(own, leadEmail, []string{leadRole.ID}, false, b1.ID).must(t, 201)
		var ls session
		a.do(t, "POST", "/invitations/accept", map[string]any{"token": a.inviteToken(t, leadEmail), "name": "Lee Lead",
			"password": testPassword}, call{}).must(t, 201).into(t, &ls)
		lead = call{token: ls.AccessToken}

		// Can't grant what they don't hold, or outside their branch.
		invite(lead, uniqueEmail("x"), []string{r["cashier"].ID}, false, b1.ID).code(t, 403, "PERMISSION_ESCALATION")
		invite(lead, uniqueEmail("x"), []string{leadRole.ID}, true).code(t, 403, "BRANCH_SCOPE")
		invite(lead, uniqueEmail("x"), []string{leadRole.ID}, false, b2.ID).code(t, 403, "BRANCH_SCOPE")
		invite(lead, uniqueEmail("x"), []string{leadRole.ID}, false, b1.ID).must(t, 201)
		// Can't manage someone with more access.
		ad := members(t, own)[strings.ToLower(adminEmail)]
		a.do(t, "POST", "/team/members/"+ad.MembershipID+"/suspend", nil, lead).code(t, 403, "MEMBER_OUTRANKS_YOU")
		// Can't create roles at all.
		a.do(t, "POST", "/roles", in, lead).code(t, 403, "FORBIDDEN")
	})

	t.Run("role edits and deletes", func(t *testing.T) {
		rs := roles(t, own)
		a.do(t, "PATCH", "/roles/"+rs["owner"].ID, map[string]any{"name": "Boss", "version": 1}, own).code(t, 409, "ROLE_LOCKED")
		a.do(t, "DELETE", "/roles/"+rs["cashier"].ID, nil, own).code(t, 409, "ROLE_LOCKED")
		a.do(t, "DELETE", "/roles/"+leadRole.ID, nil, own).code(t, 409, "ROLE_IN_USE")
		a.do(t, "PATCH", "/roles/"+leadRole.ID, map[string]any{"version": 9}, own).code(t, 409, "VERSION_CONFLICT")

		var up roleDTO
		a.do(t, "PATCH", "/roles/"+leadRole.ID, map[string]any{"version": 1,
			"permissions": []string{"team.member.view", "customers.customer.view"}}, own).must(t, 200).into(t, &up)
		if up.Version != 2 || len(up.Permissions) != 2 || up.Name != "Team Lead" {
			t.Fatalf("updated role: %+v", up)
		}
		// Holders of the role must refresh.
		a.do(t, "GET", "/team/members", nil, lead).code(t, 401, "TOKEN_STALE")

		var tmp roleDTO
		a.do(t, "POST", "/roles", map[string]any{"name": "Temp", "permissions": []string{"customers.customer.view"}}, own).
			must(t, 201).into(t, &tmp)
		a.do(t, "DELETE", "/roles/"+tmp.ID, nil, own).must(t, 204)
		if _, ok := roles(t, own)["temp"]; ok {
			t.Fatal("deleted role still listed")
		}
	})

	t.Run("resend, revoke and send limit", func(t *testing.T) {
		email := uniqueEmail("team-resend")
		var inv invitationDTO
		invite(own, email, []string{r["cashier"].ID}, true).must(t, 201).into(t, &inv)
		first := a.inviteToken(t, email)
		a.do(t, "POST", "/team/invitations/"+inv.ID+"/resend", nil, own).must(t, 200).into(t, &inv)
		second := a.inviteToken(t, email)
		if inv.SendCount != 2 || first == second {
			t.Fatalf("resend: %+v", inv)
		}
		a.do(t, "POST", "/invitations/preview", map[string]any{"token": first}, call{}).code(t, 404, "INVITATION_INVALID")
		a.do(t, "POST", "/team/invitations/"+inv.ID+"/resend", nil, own).must(t, 200)
		a.do(t, "POST", "/team/invitations/"+inv.ID+"/resend", nil, own).code(t, 429, "INVITATION_SEND_LIMIT")

		a.do(t, "POST", "/team/invitations/"+inv.ID+"/revoke", nil, own).must(t, 200).into(t, &inv)
		if inv.Status != "revoked" {
			t.Fatalf("revoke: %+v", inv)
		}
		a.do(t, "POST", "/invitations/preview", map[string]any{"token": a.inviteToken(t, email)}, call{}).code(t, 404, "INVITATION_INVALID")
		a.do(t, "POST", "/team/invitations/"+inv.ID+"/revoke", nil, own).code(t, 409, "INVITATION_NOT_PENDING")
		// A new invitation can follow a revoked one.
		invite(own, email, []string{r["cashier"].ID}, true).must(t, 201)

		var list []invitationDTO
		a.do(t, "GET", "/team/invitations?status=revoked", nil, own).must(t, 200).into(t, &list)
		if len(list) != 1 || list[0].ID != inv.ID {
			t.Fatalf("revoked list: %+v", list)
		}
	})

	t.Run("suspend, remove and re-invite", func(t *testing.T) {
		st := members(t, own)[strings.ToLower(staffEmail)]
		var m memberDTO
		a.do(t, "POST", "/team/members/"+st.MembershipID+"/suspend", nil, own).must(t, 200).into(t, &m)
		if m.Status != "suspended" {
			t.Fatalf("suspend: %+v", m)
		}
		a.do(t, "POST", "/team/members/"+st.MembershipID+"/suspend", nil, own).code(t, 409, "INVALID_STATUS")
		a.do(t, "POST", "/auth/switch-tenant", map[string]any{"tenant_id": owner.Tenant.ID},
			call{token: staff.AccessToken}).code(t, 403, "TENANT_ACCESS_DENIED")
		a.do(t, "POST", "/team/members/"+st.MembershipID+"/activate", nil, own).must(t, 200)
		a.do(t, "POST", "/team/members/"+st.MembershipID+"/remove", nil, own).must(t, 204)
		if _, listed := members(t, own)[strings.ToLower(staffEmail)]; listed {
			t.Fatal("removed member still listed")
		}

		// Re-inviting reactivates the same membership with the new access.
		invite(own, staffEmail, []string{r["accountant"].ID}, true).must(t, 201)
		var sw session
		a.do(t, "POST", "/invitations/join", map[string]any{"token": a.inviteToken(t, staffEmail)},
			call{token: staff.AccessToken}).must(t, 200).into(t, &sw)
		back := members(t, own)[strings.ToLower(staffEmail)]
		if back.MembershipID != st.MembershipID || back.Status != "active" || back.Roles[0].Key != "accountant" || !back.AllBranches {
			t.Fatalf("rejoined: %+v", back)
		}
		a.do(t, "GET", "/branches", nil, call{token: sw.AccessToken}).must(t, 200)
	})

	t.Run("other tenants can't see this team", func(t *testing.T) {
		other := a.signUp(t, uniqueEmail("team-other"), "Other Co")
		oc := call{token: other.AccessToken}
		st := members(t, own)[strings.ToLower(staffEmail)]
		a.do(t, "GET", "/team/members/"+st.MembershipID, nil, oc).code(t, 404, "RESOURCE_NOT_FOUND")
		a.do(t, "POST", "/team/members/"+st.MembershipID+"/suspend", nil, oc).code(t, 404, "RESOURCE_NOT_FOUND")
		ms := members(t, oc)
		if len(ms) != 1 {
			t.Fatalf("other tenant sees %d members", len(ms))
		}
		var invs []invitationDTO
		a.do(t, "GET", "/team/invitations", nil, oc).must(t, 200).into(t, &invs)
		if len(invs) != 0 {
			t.Fatalf("other tenant sees invitations: %+v", invs)
		}
	})
}
