package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

func TestOnboardingPicksAndForYou(t *testing.T) {
	env := newSignedInStage2TestEnv(t, "active")
	putDrama(t, env.st, Drama{ID: "7719000000000000401", Title: "Romance One", Cover: "https://example.com/r.jpg", Themes: []DramaTag{{Name: "Romance"}}}, "theme:1", 1)
	putDrama(t, env.st, Drama{ID: "7719000000000000402", Title: "Comedy One", Cover: "https://example.com/c.jpg", Themes: []DramaTag{{Name: "Comedy"}}}, "theme:1", 1)
	romance, ok := genreByName(t, env.st, "Romance")
	if !ok {
		t.Fatal("romance genre missing")
	}

	// No picks yet: no For You shelf.
	if got := env.svc.ForYouForProfile(env.profileID); len(got) != 0 {
		t.Fatalf("ForYou without picks = %d items, want 0", len(got))
	}

	// Pick romance only (plus a bogus id that must be dropped).
	body := `{"genre_ids":[` + strconv.FormatInt(romance.ID, 10) + `,99999]}`
	req := env.req(http.MethodPost, env.app.URL+"/api/onboarding/genres", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST onboarding = %d", resp.StatusCode)
	}
	picks, err := env.st.ProfileGenres(env.profileID)
	if err != nil || len(picks) != 1 || picks[0] != romance.ID {
		t.Fatalf("stored picks = %v (err %v), want [%d]", picks, err, romance.ID)
	}
	// For You returns only the picked genre.
	for _, it := range env.svc.ForYouForProfile(env.profileID) {
		if it.ID != "7719000000000000401" {
			t.Fatalf("ForYou contains %s, want only romance drama", it.ID)
		}
	}
	// Other user isolation: fresh profile has no picks and no shelf.
	u2, err := env.st.UpsertUser("user_onboarding_other")
	if err != nil {
		t.Fatal(err)
	}
	p2, err := env.st.CreateProfile(u2.ID, "Other")
	if err != nil {
		t.Fatal(err)
	}
	if got := env.svc.ForYouForProfile(p2.ID); len(got) != 0 {
		t.Fatalf("other profile ForYou = %d, want 0", len(got))
	}
	if picks, _ := env.st.ProfileGenres(p2.ID); len(picks) != 0 {
		t.Fatalf("other profile picks = %v, want none", picks)
	}
	// Clearing picks (skip/retriable) removes the shelf again.
	req = env.req(http.MethodPost, env.app.URL+"/api/onboarding/genres", strings.NewReader(`{"genre_ids":[]}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got := env.svc.ForYouForProfile(env.profileID); len(got) != 0 {
		t.Fatalf("ForYou after clear = %d, want 0", len(got))
	}
}

func TestAssignOnboardingGenreImagesTiers(t *testing.T) {
	genres := []Genre{{ID: 1, Slug: "one", Name: "One"}, {ID: 2, Slug: "two", Name: "Two"}, {ID: 3, Slug: "three", Name: "Three"}, {ID: 4, Slug: "four", Name: "Four"}, {ID: 5, Slug: "five", Name: "Five"}}
	fallback := "/static/onboarding-fallback.jpg"
	got := assignOnboardingGenreImages(genres, []string{"a", "b", "c"}, map[int64][]string{
		1: {"a", "b"},
		2: {"a"},
		4: {"a", "b", "c"},
		5: {"b"},
	}, fallback)
	want := []string{"/s/d/a?w=720", "/s/d/b?w=720", "/s/d/c?w=720", "/s/d/a?w=720", "/s/d/a?w=720"}
	for i, g := range got {
		if g.Image != want[i] {
			t.Fatalf("genre %d image = %q, want %q", g.ID, g.Image, want[i])
		}
	}
	// No covered drama anywhere: every genre still gets a non-empty local fallback.
	empty := assignOnboardingGenreImages(genres[:2], nil, nil, fallback)
	for _, g := range empty {
		if g.Image != fallback {
			t.Fatalf("empty catalog image = %q, want %q", g.Image, fallback)
		}
	}
}

func TestOnboardingGenreArtworkAPI(t *testing.T) {
	env := newSignedInStage2TestEnv(t, "active")
	putDrama(t, env.st, Drama{ID: "7719000000000000501", Title: "Shared Hit", Cover: "https://cdn.example/501.jpg", Views: 900, Themes: []DramaTag{{Name: "Alpha"}, {Name: "Beta"}}}, "theme:1", 1)
	putDrama(t, env.st, Drama{ID: "7719000000000000502", Title: "Alpha Second", Cover: "https://cdn.example/502.jpg", Views: 400, Themes: []DramaTag{{Name: "Alpha"}}}, "theme:1", 1)
	putDrama(t, env.st, Drama{ID: "7719000000000000503", Title: "Uncovered Hit", Views: 9999, Themes: []DramaTag{{Name: "Alpha"}, {Name: "Beta"}}}, "theme:1", 1)
	putDrama(t, env.st, Drama{ID: "7719000000000000504", Title: "Quarantined Hit", Cover: "https://cdn.example/504.jpg", Views: 8000, Themes: []DramaTag{{Name: "Gamma"}}}, "theme:1", 1)
	if _, _, err := env.st.CatalogHQOverride("7719000000000000504", "quarantine", "test fixture"); err != nil {
		t.Fatal(err)
	}
	if _, err := env.st.db.Exec(`INSERT INTO genres(slug,name,created_at,updated_at) VALUES('empty','Empty',1,1)`); err != nil {
		t.Fatal(err)
	}
	// Store media for the expected poster so the returned URL serves a real JPEG.
	if err := env.st.MediaPut(ProxyStream{Key: "d:7719000000000000501", URL: env.upstream.URL + "/cover/7719000000000000501.jpg", Kind: "image", ContentType: "image/jpeg"}); err != nil {
		t.Fatal(err)
	}

	type apiGenre struct {
		ID    int64  `json:"id"`
		Slug  string `json:"slug"`
		Name  string `json:"name"`
		Count int    `json:"count"`
		Image string `json:"image"`
	}
	status, body := env.get(t, "/api/onboarding/genres")
	if status != http.StatusOK {
		t.Fatalf("GET onboarding genres = %d body=%s", status, body)
	}
	var first struct {
		Genres []apiGenre `json:"genres"`
		Picks  []int64    `json:"picks"`
	}
	if err := json.Unmarshal([]byte(body), &first); err != nil {
		t.Fatalf("decode onboarding genres: %v body=%s", err, body)
	}
	if len(first.Genres) != 4 {
		t.Fatalf("genres = %+v, want Alpha, Beta, Gamma, Empty", first.Genres)
	}
	wantBySlug := map[string]string{
		"alpha": "/s/d/7719000000000000501?w=720",
		"beta":  "/s/d/7719000000000000502?w=720",
		"gamma": "/s/d/7719000000000000501?w=720",
		"empty": "/s/d/7719000000000000501?w=720",
	}
	seen := map[string]bool{}
	for _, g := range first.Genres {
		if g.Image == "" {
			t.Fatalf("genre %q has empty image", g.Name)
		}
		if strings.Contains(g.Image, "504") {
			t.Fatalf("genre %q used quarantined/uncovered drama: %q", g.Name, g.Image)
		}
		if want := wantBySlug[g.Slug]; g.Image != want {
			t.Fatalf("genre %q image = %q, want %q", g.Name, g.Image, want)
		}
		if g.Slug == "alpha" || g.Slug == "beta" {
			if seen[g.Image] {
				t.Fatalf("genre %q reused image %q", g.Name, g.Image)
			}
			seen[g.Image] = true
		}
	}
	if first.Picks == nil || len(first.Picks) != 0 {
		t.Fatalf("picks = %#v, want empty array", first.Picks)
	}
	// Deterministic across calls.
	_, again := env.get(t, "/api/onboarding/genres")
	var second struct {
		Genres []apiGenre `json:"genres"`
	}
	if err := json.Unmarshal([]byte(again), &second); err != nil {
		t.Fatal(err)
	}
	for i := range first.Genres {
		if first.Genres[i].Image != second.Genres[i].Image {
			t.Fatalf("nondeterministic image for %q: %q vs %q", first.Genres[i].Name, first.Genres[i].Image, second.Genres[i].Image)
		}
	}

	// Returned image serves real same-origin JPEG bytes.
	resp, err := http.DefaultClient.Do(env.req(http.MethodGet, env.app.URL+first.Genres[0].Image, nil))
	if err != nil {
		t.Fatal(err)
	}
	cover, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/jpeg" || !bytes.HasPrefix(cover, []byte{0xff, 0xd8}) {
		t.Fatalf("image GET = %d %q len=%d, want 200 image/jpeg", resp.StatusCode, resp.Header.Get("Content-Type"), len(cover))
	}
}

func TestOnboardingGenreArtworkPrefersCachedMedia(t *testing.T) {
	env := newSignedInStage2TestEnv(t, "active")
	uncached := "7719000000000000601" // higher views, no cached poster
	cached := "7719000000000000602"   // lower views, cached poster media
	putDrama(t, env.st, Drama{ID: uncached, Title: "Cold Hit", Cover: "https://cdn.example/601.jpg", Views: 900, Themes: []DramaTag{{Name: "Alpha"}, {Name: "Beta"}}}, "theme:1", 1)
	putDrama(t, env.st, Drama{ID: cached, Title: "Warm Hit", Cover: "https://cdn.example/602.jpg", Views: 400, Themes: []DramaTag{{Name: "Alpha"}, {Name: "Beta"}, {Name: "Gamma"}}}, "theme:1", 1)
	if err := env.st.MediaPut(ProxyStream{Key: "d:" + cached, URL: env.upstream.URL + "/cover/602.jpg", Kind: "image", ContentType: "image/jpeg"}); err != nil {
		t.Fatal(err)
	}
	status, body := env.get(t, "/api/onboarding/genres")
	if status != http.StatusOK {
		t.Fatalf("GET onboarding genres = %d body=%s", status, body)
	}
	var out struct {
		Genres []struct {
			Slug  string `json:"slug"`
			Image string `json:"image"`
		} `json:"genres"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"alpha": "/s/d/" + cached + "?w=720",   // cached preferred over higher-view cold hit
		"beta":  "/s/d/" + uncached + "?w=720", // cached one taken: unique unused covered fallback
		"gamma": "/s/d/" + cached + "?w=720",   // all covered used: cached reused before cold hit
	}
	if len(out.Genres) != len(want) {
		t.Fatalf("genres = %+v, want %d", out.Genres, len(want))
	}
	for _, g := range out.Genres {
		if g.Image != want[g.Slug] {
			t.Fatalf("genre %q image = %q, want %q", g.Slug, g.Image, want[g.Slug])
		}
	}
}

func TestOnboardingGenreArtworkEmptyCatalogFallback(t *testing.T) {
	env := newSignedInStage2TestEnv(t, "active")
	if _, err := env.st.db.Exec(`INSERT INTO genres(slug,name,created_at,updated_at) VALUES('solo','Solo',1,1)`); err != nil {
		t.Fatal(err)
	}
	status, body := env.get(t, "/api/onboarding/genres")
	if status != http.StatusOK {
		t.Fatalf("GET onboarding genres = %d body=%s", status, body)
	}
	var out struct {
		Genres []struct {
			Slug  string `json:"slug"`
			Image string `json:"image"`
		} `json:"genres"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Genres) != 1 || out.Genres[0].Image == "" {
		t.Fatalf("empty catalog genres = %+v, want one genre with non-empty image", out.Genres)
	}
	fallback := assetURL("onboarding-fallback.jpg")
	if out.Genres[0].Image != fallback {
		t.Fatalf("empty catalog image = %q, want %q", out.Genres[0].Image, fallback)
	}
	resp, err := http.Get(env.app.URL + fallback)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/jpeg" || !bytes.HasPrefix(b, []byte{0xff, 0xd8}) {
		t.Fatalf("fallback GET = %d %q len=%d, want 200 image/jpeg", resp.StatusCode, resp.Header.Get("Content-Type"), len(b))
	}
}
