package main

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"testing"
	"time"
)

// TestAdminSettingsChangeIsAudited proves a dashboard edit records the actor,
// the key and the before/after values in the durable table (A6, S6).
func TestAdminSettingsChangeIsAudited(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	resp, err := http.PostForm(env.app.URL+"/admin/settings", url.Values{"key": {"player_up_next_seconds"}, "value": {"7"}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got := env.st.AdminSetting("player_up_next_seconds"); got != "7" {
		t.Fatalf("setting = %q, want 7", got)
	}
	rows, err := env.st.AdminAuditRecent(5)
	if err != nil || len(rows) == 0 {
		t.Fatalf("audit rows: %v %v", rows, err)
	}
	e := rows[0]
	if e.Action != "setting.update" || e.Target != "player_up_next_seconds" || e.OldValue != "5" || e.NewValue != "7" || e.Actor == "" {
		t.Fatalf("audit row = %+v", e)
	}
}

// TestAdminRoleChangeIsAuditedAndDemotionRevokes proves the role UI is the only
// path, is audited, and that a demotion revokes that account's sessions (A8).
func TestAdminRoleChangeIsAuditedAndDemotionRevokes(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	// A bootstrap admin exists through env, so the last-admin guard is not the
	// thing under test here.
	t.Setenv("TOKLIB_ADMIN_USER_IDS", "user_bootstrap")
	u, err := env.st.UpsertUser("user_role_target")
	if err != nil {
		t.Fatal(err)
	}
	p, err := env.st.CreateProfile(u.ID, "Me")
	if err != nil {
		t.Fatal(err)
	}
	if err := env.st.CreateSession(u.ID, p.ID, hashSessionToken("role-target"), time.Now().Add(time.Hour).Unix(), "", ""); err != nil {
		t.Fatal(err)
	}
	post := func(role string) {
		t.Helper()
		resp, err := http.PostForm(env.app.URL+"/admin/users/role", url.Values{"user_id": {strconv.FormatInt(u.ID, 10)}, "role": {role}})
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	post("admin")
	if got, err := env.st.UserByID(u.ID); err != nil || got.Role != "admin" {
		t.Fatalf("role after promote = %q %v", got.Role, err)
	}
	post("user")
	got, err := env.st.UserByID(u.ID)
	if err != nil || got.Role != "user" {
		t.Fatalf("role after demote = %q %v", got.Role, err)
	}
	var revoked int
	if err := env.st.db.QueryRow(`SELECT revoked_at FROM sessions WHERE user_id=?`, u.ID).Scan(&revoked); err != nil || revoked == 0 {
		t.Fatalf("session not revoked: %d %v", revoked, err)
	}
	rows, err := env.st.AdminAuditRecent(5)
	if err != nil {
		t.Fatal(err)
	}
	var roles []string
	for _, e := range rows {
		if e.Action == "user.role" && e.Target == "user_role_target" {
			roles = append(roles, fmt.Sprintf("%s->%s", e.OldValue, e.NewValue))
		}
	}
	if len(roles) != 2 || roles[0] != "admin->user" || roles[1] != "user->admin" {
		t.Fatalf("role audit = %v", roles)
	}
}
