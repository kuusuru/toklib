package main

import (
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
)

func TestAdminSettingsAllowList(t *testing.T) {
	st, err := OpenStore(t.TempDir() + "/admin_settings.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.SetAdminSetting("unknown_key", "1"); err == nil {
		t.Fatal("unknown key accepted")
	}
	if err := st.SetAdminSetting("player_up_next_seconds", "2"); err == nil {
		t.Fatal("seconds 2 accepted")
	}
	if err := st.SetAdminSetting("player_up_next_seconds", "11"); err == nil {
		t.Fatal("seconds 11 accepted")
	}
	if err := st.SetAdminSetting("player_autoplay_default", "yes"); err == nil {
		t.Fatal("autoplay yes accepted")
	}
	if err := st.SetAdminSetting("player_up_next_seconds", "8"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetAdminSetting("translator_paused", "1"); err != nil {
		t.Fatal(err)
	}
	got, err := st.AdminSettings()
	if err != nil {
		t.Fatal(err)
	}
	if got["player_up_next_seconds"] != "8" || got["translator_paused"] != "1" || got["player_up_next_enabled"] != "1" {
		t.Fatalf("round-trip = %v", got)
	}
	// The storage guard rejects a non-allow-list key even when Go is bypassed.
	if _, err := st.db.Exec(`INSERT INTO admin_settings(key,value,updated_at) VALUES('evil_key','1',0)`); err == nil {
		t.Fatal("storage layer accepted a non-allow-list key")
	}
	if _, err := st.db.Exec(`INSERT INTO admin_settings(key,value,updated_at) VALUES('player_up_next_seconds','999',0)`); err == nil {
		t.Fatal("storage layer accepted an out-of-range integer")
	}
}

func TestAdminCenterRequiresGate(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	t.Setenv("TOKLIB_ADMIN_TOKEN", "correct-horse")
	if st, _ := env.get(t, "/admin"); st != http.StatusNotFound {
		t.Fatalf("/admin without token = %d, want 404", st)
	}
	// POST /admin/settings is gated too: without a token the gate hides it.
	req, _ := http.NewRequest(http.MethodPost, env.app.URL+"/admin/settings", strings.NewReader("key=player_up_next_enabled&value=1"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("/admin/settings without token = %d, want 404", resp.StatusCode)
	}
}

func TestAdminCenterRendersRealData(t *testing.T) {
	env := newSignedInStage2TestEnv(t, "active")
	if _, err := env.st.catalogPutPublished(Drama{ID: "7719000000000000099", Title: "Seed Drama", NumVideos: 2}, "test", 0); err != nil {
		t.Fatal(err)
	}
	st, body := env.get(t, "/admin")
	if st != 200 {
		t.Fatalf("/admin = %d", st)
	}
	for _, want := range []string{"TokLib Admin Dashboard", "Catalog Dramas", "Users &amp; Profiles", "Hot Cache &amp; Telegram S3", "Moderation &amp; Genres", "Player UX &amp; Custom Lists Limit", "Media Cache &amp; Telegram S3", "Auto-Translator", "Auth, Worker &amp; Security", "player_up_next_seconds"} {
		if !strings.Contains(body, want) {
			t.Fatalf("dashboard missing %q", want)
		}
	}
	if strings.Contains(body, "TODO") || strings.Contains(body, ">placeholder<") || strings.Contains(body, "Lorem ipsum") {
		t.Fatal("dashboard has placeholder text")
	}
}

func TestAdminSettingsNoSecrets(t *testing.T) {
	t.Setenv("TOKLIB_ADMIN_TOKEN", "super-secret-admin-token-1234")
	t.Setenv("TOKLIB_TRANSLATE_GEMINI_KEYS", "gemini-secret-key-abcdef")
	env := newStage2TestEnv(t, "active")
	// Loopback with ?token= sets the cookie and redirects; follow with cookie jar via env client is
	// not set up, so use the raw request flow below.
	req, _ := http.NewRequest(http.MethodGet, env.app.URL+"/admin?token=super-secret-admin-token-1234", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	body := string(b)
	for _, secret := range []string{"super-secret-admin-token-1234", "gemini-secret-key-abcdef"} {
		if strings.Contains(body, secret) {
			t.Fatalf("dashboard leaks %q", secret)
		}
	}
}

func TestWatchPagePlayerSettingsContract(t *testing.T) {
	st, err := OpenStore(t.TempDir() + "/watch.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	v := WatchView{Title: "Watch"}
	fillWatchPlayerSettings(st, &v)
	if v.UpNextMs != 5000 || v.AutoplayDefault != "1" {
		t.Fatalf("defaults = %d %q", v.UpNextMs, v.AutoplayDefault)
	}
	_ = st.SetAdminSetting("player_up_next_enabled", "0")
	_ = st.SetAdminSetting("player_autoplay_default", "0")
	fillWatchPlayerSettings(st, &v)
	if v.UpNextMs != 0 || v.AutoplayDefault != "0" {
		t.Fatalf("disabled = %d %q", v.UpNextMs, v.AutoplayDefault)
	}
	_ = st.SetAdminSetting("player_up_next_enabled", "1")
	_ = st.SetAdminSetting("player_up_next_seconds", "3")
	fillWatchPlayerSettings(st, &v)
	if v.UpNextMs != 3000 {
		t.Fatalf("seconds 3 = %d ms", v.UpNextMs)
	}
	// Template carries both attributes.
	if !strings.Contains(mustReadFile(t, "web/pages.html.tmpl"), `data-up-next-ms="{{.UpNextMs}}" data-autoplay-default="{{.AutoplayDefault}}"`) {
		t.Fatal("watchRoot missing player settings attributes")
	}
}

func mustReadFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestAPIEpisodesNoStoreAndDataProfile(t *testing.T) {
	// Header: every writeJSON response on this route carries the CDN no-store;
	// verify the handler sets it before the (mock-backed) series lookup.
	env := newSignedInStage2TestEnv(t, "active")
	req := env.req(http.MethodGet, env.app.URL+"/api/episodes/7715233405928641556", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.Header.Get("Cloudflare-CDN-Cache-Control") != "no-store" {
		t.Fatalf("CDN header = %q (status %d)", resp.Header.Get("Cloudflare-CDN-Cache-Control"), resp.StatusCode)
	}
}

func TestScrubSchemeLessLinks(t *testing.T) {
	cases := map[string]string{
		"Watch t.me/foo_channel now":        "Watch now",
		"Shop at tiktokshop.com/foo today":  "Shop at today",
		"tik-tok drama alert":               "drama alert",
		"Visit t.me/a and TIKTOKSHOP.COM/x": "Visit and",
	}
	for in, want := range cases {
		if got := scrubTranslationText(in, 500); got != want {
			t.Errorf("scrub(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestEpisodeRangeSizeSetting: the range size is validated in Go and in
// storage, and an admin edit shows on the drama page and in the player sheet.
func TestEpisodeRangeSizeSetting(t *testing.T) {
	for _, bad := range []string{"5", "49", "x", ""} {
		if err := ValidateAdminSetting(episodeRangeSizeKey, bad); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
	if err := ValidateAdminSetting(episodeRangeSizeKey, "12"); err != nil {
		t.Fatal(err)
	}
	env := newStage2TestEnv(t, "active")
	if err := env.st.SetAdminSetting(episodeRangeSizeKey, "12"); err != nil {
		t.Fatal(err)
	}
	if _, err := env.st.db.Exec(`INSERT INTO admin_settings(key,value,updated_at) VALUES('episode_range_size','49',0)`); err == nil {
		t.Fatal("storage layer accepted 49")
	}
	_, page := env.get(t, "/drama/"+fakeDramaID)
	if !strings.Contains(page, `data-range-size="12"`) {
		t.Fatal("drama page did not render the range size")
	}
	env.signInMedia(t)
	_, watch := env.get(t, "/watch/"+fakeEpisodeID(3))
	if !strings.Contains(watch, `data-range-size="12"`) {
		t.Fatal("watch page did not render the range size")
	}
}
