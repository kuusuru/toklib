package main

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

// TestAnonymousGetsNoProfileData is the P2.9 regression: profile 0 holds legacy rows and
// must never be served to signed-out visitors, who cannot write either.
func TestAnonymousGetsNoProfileData(t *testing.T) {
	cookie := testClerkSetup(t, "user_test")
	env := newStage2TestEnv(t, "active")
	env.cookie = cookie
	env.profileID = testProfile(t, env.st, "user_test")

	legacyID := fakeEpisodeID(3)
	if err := env.st.ProgressPut(Progress{VideoID: legacyID, Caption: "legacy progress", SeriesID: dramaSeriesID("7715233405928641556"), Part: 3, PositionMs: 42000, DurationMs: 273000}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.st.BookmarkToggle(Bookmark{Kind: "drama", Key: "7715233405928641556", Label: "Legacy saved drama"}); err != nil {
		t.Fatal(err)
	}

	anonGet := func(path string) (int, string) {
		t.Helper()
		resp, err := http.Get(env.app.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	anonPost := func(path, body string) int {
		t.Helper()
		resp, err := http.Post(env.app.URL+path, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}

	// Reads: no legacy progress, bookmark or resume reaches a signed-out request.
	for _, path := range []string{"/api/library", "/mylist"} {
		if st, body := anonGet(path); st != 200 || strings.Contains(body, "legacy progress") || strings.Contains(body, "Legacy saved drama") {
			t.Fatalf("anonymous %s status=%d leaked legacy rows", path, st)
		}
	}
	if _, body := anonGet("/watch/" + legacyID); strings.Contains(body, `data-start-ms="42000"`) {
		t.Fatal("anonymous watch page resumed from legacy progress")
	}

	// Writes: refused, and nothing new lands on profile 0.
	if st := anonPost("/api/progress", `{"video_id":"`+fakeEpisodeID(4)+`","position_ms":5000,"duration_ms":273000,"part":4}`); st != http.StatusUnauthorized {
		t.Fatalf("anonymous progress save = %d, want 401", st)
	}
	if st := anonPost("/api/bookmark", `{"kind":"drama","key":"7715233405928641556","label":"anon"}`); st != http.StatusUnauthorized {
		t.Fatalf("anonymous bookmark = %d, want 401", st)
	}
	var n int
	if err := env.st.db.QueryRow(`SELECT COUNT(*) FROM progress WHERE profile_id=0`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("profile 0 progress rows = %d %v, want the one legacy row", n, err)
	}

	// The signed-in user does not inherit the legacy rows either, and their own save works.
	if _, body := env.get(t, "/api/library"); strings.Contains(body, "Legacy saved drama") {
		t.Fatal("signed-in user saw legacy rows")
	}
	env.postJSON(t, "/api/progress", map[string]any{"video_id": fakeEpisodeID(5), "position_ms": 6000, "duration_ms": 273000, "part": 5})
	if _, body := env.get(t, "/api/library"); !strings.Contains(body, fakeEpisodeID(5)) {
		t.Fatal("signed-in save did not appear in the library")
	}
}
