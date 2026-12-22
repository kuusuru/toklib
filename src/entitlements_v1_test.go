package main

import (
	"strings"
	"testing"
)

// TestPaywallEntitlementGatesPlayback proves the paywall setting and a local
// grant decide whether a play link is issued: with the paywall on and no
// grant, a free episode beyond the free limit gets no link; a drama grant
// restores it. No card data is involved.
func TestPaywallEntitlementGatesPlayback(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	env.signInMedia(t)
	if err := env.st.SetAdminSetting(paywallEnabledKey, "1"); err != nil {
		t.Fatal(err)
	}
	if err := env.st.SetAdminSetting(freeEpisodeLimitKey, "1"); err != nil {
		t.Fatal(err)
	}
	path := "/api/video/" + fakeEpisodeID(3)
	play := func() string {
		t.Helper()
		got := env.getJSON(t, path)
		v, _ := got["video"].(map[string]any)
		p, _ := v["play"].(string)
		return p
	}
	if p := play(); p != "" {
		t.Fatalf("paywalled episode got a play link: %q", p)
	}
	var userID int64
	if err := env.st.db.QueryRow(`SELECT user_id FROM profiles WHERE id=?`, env.profileID).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	if _, err := env.st.GrantEntitlement(userID, env.profileID, "drama", fakeDramaID, 0); err != nil {
		t.Fatal(err)
	}
	if p := play(); !strings.HasPrefix(p, "/s/v/"+fakeEpisodeID(3)+"?") {
		t.Fatalf("granted episode play = %q", p)
	}
}

// TestAPIV1AliasesShareHandlersAndGates proves /api/v1 answers exactly like
// /api (same handlers, same auth) and that playback stays 401 anonymous.
func TestAPIV1AliasesShareHandlersAndGates(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	for _, pair := range [][2]string{
		{"/api/home", "/api/v1/home"},
		{"/api/config", "/api/v1/config"},
		{"/api/session", "/api/v1/session"},
	} {
		st1, body1 := env.get(t, pair[0])
		st2, body2 := env.get(t, pair[1])
		if st1 != st2 {
			t.Fatalf("%s = %d but %s = %d", pair[0], st1, pair[1], st2)
		}
		if strings.HasPrefix(body1, "{") && strings.HasPrefix(body2, "{") {
			// JSON surfaces must be byte-identical: same handler, same data.
			if body1 != body2 {
				t.Fatalf("%s and %s bodies differ", pair[0], pair[1])
			}
		}
	}
	if st, body := env.get(t, "/api/v1/video/"+fakeVideoID); st != 401 {
		t.Fatalf("/api/v1/video anonymous = %d %s, want 401", st, body)
	}
	if st, body := env.get(t, "/api/v1/prefetch/"+fakeVideoID); st != 401 {
		t.Fatalf("/api/v1/prefetch anonymous = %d %s, want 401", st, body)
	}
}
