package main

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func mustSetting(t *testing.T, st *Store, key, value string) {
	t.Helper()
	if err := st.SetAdminSetting(key, value); err != nil {
		t.Fatalf("set %s=%q: %v", key, value, err)
	}
}

// TestFeaturedShelfSettingsValidation: the three keys are allow-listed, the genre
// must resolve to a real canonical slug, the label is capped and control-free, and
// nothing outside the list is ever stored.
func TestFeaturedShelfSettingsValidation(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	putDrama(t, env.st, Drama{
		ID: "7719000000000000401", Title: "Christmas Bride", Cover: "/s/d/7719000000000000401",
		Themes: []DramaTag{{Name: "Christmas"}},
	}, "theme:1", 1)

	if err := env.st.SetAdminSetting(featuredShelfGenreKey, "not-a-real-genre"); err == nil {
		t.Fatal("unknown genre was accepted")
	}
	if got := env.st.AdminSetting(featuredShelfGenreKey); got != "" {
		t.Fatalf("rejected genre was stored: %q", got)
	}
	mustSetting(t, env.st, featuredShelfGenreKey, "christmas")

	if err := env.st.SetAdminSetting("evil_key", "1"); err == nil {
		t.Fatal("unknown setting key was accepted")
	}
	if err := env.st.SetAdminSetting(featuredShelfLabelKey, strings.Repeat("x", featuredShelfLabelMax+1)); err == nil {
		t.Fatal("over-long label was accepted")
	}
	if err := env.st.SetAdminSetting(featuredShelfLabelKey, "bad\x00label"); err == nil {
		t.Fatal("control character in label was accepted")
	}
	if err := env.st.SetAdminSetting(featuredShelfEnabledKey, "2"); err == nil {
		t.Fatal("non-boolean enable value was accepted")
	}
	mustSetting(t, env.st, featuredShelfLabelKey, "Holiday Spotlight")
}

// TestFeaturedShelfInHomeData: off by default, absent with no/unknown genre, and
// present as its own rail once enabled; disabling removes it again.
func TestFeaturedShelfInHomeData(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	putDrama(t, env.st, Drama{
		ID: "7719000000000000402", Title: "Christmas Bride 2", Cover: "/s/d/7719000000000000402",
		Themes: []DramaTag{{Name: "Christmas"}},
	}, "theme:1", 1)

	ctx := context.Background()
	if resp := env.svc.HomeData(ctx); resp.Featured != nil {
		t.Fatalf("shelf present while disabled: %+v", resp.Featured)
	}

	// Enabled but with no genre: still nothing.
	mustSetting(t, env.st, featuredShelfEnabledKey, "1")
	if resp := env.svc.HomeData(ctx); resp.Featured != nil {
		t.Fatalf("shelf present without a genre: %+v", resp.Featured)
	}

	mustSetting(t, env.st, featuredShelfGenreKey, "christmas")
	resp := env.svc.HomeData(ctx)
	if resp.Featured == nil {
		t.Fatal("shelf missing when enabled with a real genre")
	}
	if resp.Featured.Name != "Christmas" || resp.Featured.Slug != "christmas" {
		t.Fatalf("shelf = %+v, want the Christmas genre rail", resp.Featured)
	}
	found := false
	for _, it := range resp.Featured.Items {
		if it.ID == "7719000000000000402" {
			found = true
		}
	}
	if !found || len(resp.Featured.Items) == 0 {
		t.Fatalf("shelf items = %+v, want the seeded drama", resp.Featured.Items)
	}
	// The ordinary genre rails are untouched by the shelf.
	if len(resp.Genres) == 0 {
		t.Fatal("ordinary genre rails disappeared")
	}

	mustSetting(t, env.st, featuredShelfLabelKey, "Holiday Spotlight")
	if resp := env.svc.HomeData(ctx); resp.Featured == nil || resp.Featured.Name != "Holiday Spotlight" {
		t.Fatalf("custom label not applied: %+v", resp.Featured)
	}

	mustSetting(t, env.st, featuredShelfEnabledKey, "0")
	if resp := env.svc.HomeData(ctx); resp.Featured != nil {
		t.Fatalf("shelf still present after disable: %+v", resp.Featured)
	}
}

// TestAdminSettingChangeInvalidatesHomeCache: /api/home is cached for 30s, so the
// admin POST must drop that cache or a new shelf waits half a minute to appear.
func TestAdminSettingChangeInvalidatesHomeCache(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	putDrama(t, env.st, Drama{
		ID: "7719000000000000403", Title: "Christmas Bride 3", Cover: "/s/d/7719000000000000403",
		Themes: []DramaTag{{Name: "Christmas"}},
	}, "theme:1", 1)

	body, err := env.svc.homeJSON(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), `"featured"`) {
		t.Fatalf("cached home already has a shelf before enabling: %s", body)
	}

	post := func(key, value string) {
		t.Helper()
		resp, err := http.PostForm(env.app.URL+"/admin/settings", url.Values{"key": {key}, "value": {value}})
		if err != nil {
			t.Fatalf("post %s: %v", key, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("post %s=%s: status %d", key, value, resp.StatusCode)
		}
	}
	post(featuredShelfGenreKey, "christmas")
	post(featuredShelfEnabledKey, "1")

	body, err = env.svc.homeJSON(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"featured"`) {
		t.Fatalf("home cache survived the setting change; shelf absent: %s", body)
	}
}

// TestFeaturedShelfLabelEscapedInAdmin: the label is stored as typed and escaped
// by the template, so markup can never become live HTML in the admin page.
func TestFeaturedShelfLabelEscapedInAdmin(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	putDrama(t, env.st, Drama{
		ID: "7719000000000000404", Title: "Christmas Bride 4", Cover: "/s/d/7719000000000000404",
		Themes: []DramaTag{{Name: "Christmas"}},
	}, "theme:1", 1)
	mustSetting(t, env.st, featuredShelfGenreKey, "christmas")
	mustSetting(t, env.st, featuredShelfLabelKey, "<b>Holiday</b>")

	status, page := env.get(t, "/admin")
	if status != http.StatusOK {
		t.Fatalf("/admin status = %d", status)
	}
	if strings.Contains(page, "<b>Holiday</b>") {
		t.Fatal("label rendered as raw HTML")
	}
	if !strings.Contains(page, "&lt;b&gt;Holiday&lt;/b&gt;") {
		t.Fatal("escaped label not found in the admin page")
	}
}
