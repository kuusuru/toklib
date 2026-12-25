package main

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

func TestProfilePageAuthAndGate(t *testing.T) {
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	// Anonymous redirects to /signin and API returns 401.
	anonEnv := newStage2TestEnv(t, "active")
	req, _ := http.NewRequest(http.MethodGet, anonEnv.app.URL+"/profile", nil)
	resp, err := noFollow.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/signin" {
		t.Fatalf("anon /profile = %d loc=%q, want 302 /signin", resp.StatusCode, resp.Header.Get("Location"))
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("anon /profile Cache-Control = %q, want no-store", cc)
	}
	if cf := resp.Header.Get("Cloudflare-CDN-Cache-Control"); cf != "no-store" {
		t.Fatalf("anon /profile Cloudflare-CDN-Cache-Control = %q, want no-store", cf)
	}
	apiResp, err := http.Get(anonEnv.app.URL + "/api/profile/stats")
	if err != nil {
		t.Fatal(err)
	}
	apiResp.Body.Close()
	if apiResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anon /api/profile/stats = %d, want 401", apiResp.StatusCode)
	}

	// Signed in without remembered profile cookie bounces to /profiles.
	env := newSignedInStage2TestEnv(t, "active")
	req2 := env.req(http.MethodGet, env.app.URL+"/profile", nil)
	resp2, err := noFollow.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusFound || resp2.Header.Get("Location") != "/profiles" {
		t.Fatalf("signed-in no-cookie /profile = %d loc=%q, want 302 /profiles", resp2.StatusCode, resp2.Header.Get("Location"))
	}
}

func TestProfileStatsLiveComputationAndIsolation(t *testing.T) {
	env := newSignedInStage2TestEnv(t, "active")
	u, err := env.st.UpsertUser("user_test")
	if err != nil {
		t.Fatal(err)
	}
	other, err := env.st.CreateProfile(u.ID, "Kids")
	if err != nil {
		t.Fatal(err)
	}

	// Seed two real dramas with genres: d1 has 2 episodes (finished), d2 has 10 episodes (1 watched).
	d1 := Drama{
		ID: "7719000000000030001", Title: "Alpha Romance", NumVideos: 2, Views: 5000,
		Themes: []DramaTag{{Name: "Romance"}, {Name: "CEO"}},
	}
	d2 := Drama{
		ID: "7719000000000030002", Title: "Beta Thriller", NumVideos: 10, Views: 8000,
		Themes: []DramaTag{{Name: "Thriller"}},
	}
	putDrama(t, env.st, d1, "theme:1", 1)
	putDrama(t, env.st, d2, "theme:2", 2)

	sid1 := dramaSeriesID(d1.ID)
	sid2 := dramaSeriesID(d2.ID)
	// d1: both episodes finished (1,800,000 ms each = 1h total, clamp test on ep2 position > duration)
	if err := env.st.ProgressPut(Progress{VideoID: "7719000000000040001", SeriesID: sid1, Part: 1, PositionMs: 1_800_000, DurationMs: 1_800_000}, env.profileID); err != nil {
		t.Fatal(err)
	}
	if err := env.st.ProgressPut(Progress{VideoID: "7719000000000040002", SeriesID: sid1, Part: 2, PositionMs: 9_999_999, DurationMs: 1_800_000}, env.profileID); err != nil {
		t.Fatal(err)
	}
	// d2: 1 episode half-watched (1,800,000 ms = 0.5h) -> total 1.5h, 3 distinct eps, 1 finished drama
	if err := env.st.ProgressPut(Progress{VideoID: "7719000000000040003", SeriesID: sid2, Part: 1, PositionMs: 1_800_000, DurationMs: 3_600_000}, env.profileID); err != nil {
		t.Fatal(err)
	}

	req := env.req(http.MethodGet, env.app.URL+"/api/profile/stats", nil)
	req.AddCookie(&http.Cookie{Name: profileCookieName, Value: strconv.FormatInt(env.profileID, 10)})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("/api/profile/stats status=%d", resp.StatusCode)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", cc)
	}
	var payload struct {
		OK              bool               `json:"ok"`
		Stats           ProfileWatchStats  `json:"stats"`
		FavouriteGenres []ProfileGenreStat `json:"favourite_genres"`
		HasPrivacyPage  bool               `json:"has_privacy_page"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatal(err)
	}
	if payload.Stats.EpisodesWatched != 3 {
		t.Fatalf("episodes_watched = %d, want 3", payload.Stats.EpisodesWatched)
	}
	if payload.Stats.DramasFinished != 1 {
		t.Fatalf("dramas_finished = %d, want 1", payload.Stats.DramasFinished)
	}
	if payload.Stats.HoursWatched != 1.5 || payload.Stats.HoursLabel != "1.5" {
		t.Fatalf("hours_watched = %+v, want 1.5", payload.Stats)
	}
	if len(payload.FavouriteGenres) < 3 {
		t.Fatalf("favourite_genres = %+v, want >=3", payload.FavouriteGenres)
	}
	if payload.FavouriteGenres[0].Count != 2 {
		t.Fatalf("top genre count = %+v, want 2", payload.FavouriteGenres[0])
	}

	// Second profile is strictly isolated (all zeros, empty genres).
	statsOther, favOther, err := env.st.ProfileStats(other.ID)
	if err != nil {
		t.Fatal(err)
	}
	if statsOther.EpisodesWatched != 0 || statsOther.DramasFinished != 0 || statsOther.HoursWatched != 0 || len(favOther) != 0 {
		t.Fatalf("other profile leaked stats=%+v favs=%+v", statsOther, favOther)
	}

	// Rendered /profile HTML contains real destinations and zero blocked/fake items.
	pageReq := env.req(http.MethodGet, env.app.URL+"/profile", nil)
	pageReq.AddCookie(&http.Cookie{Name: profileCookieName, Value: strconv.FormatInt(env.profileID, 10)})
	pageResp, err := http.DefaultClient.Do(pageReq)
	if err != nil {
		t.Fatal(err)
	}
	defer pageResp.Body.Close()
	if pageResp.StatusCode != 200 {
		t.Fatalf("/profile status=%d", pageResp.StatusCode)
	}
	if cc := pageResp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("/profile Cache-Control = %q, want no-store", cc)
	}
	buf := make([]byte, 0, 16384)
	tmp := make([]byte, 4096)
	for {
		n, rerr := pageResp.Body.Read(tmp)
		if n > 0 {
			buf = append(buf, tmp[:n]...)
		}
		if rerr != nil {
			break
		}
	}
	html := string(buf)
	for _, want := range []string{
		`Switch profile`, `href="/profiles"`,
		`Episodes watched`, `Dramas finished`, `Hours watched`,
		`Favourite genres`, `href="/discover?genre=`,
		`href="/help"`, `Sign out`,
		assetURL("playback-settings.js"), assetURL("profile.js"),
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("/profile missing %q", want)
		}
	}
	if payload.HasPrivacyPage && !strings.Contains(html, `href="/pages/privacy"`) {
		t.Fatal("/profile missing /pages/privacy link when privacy page is public")
	}
	for _, unwanted := range []string{"Notifications", "Membership", "Two-factor", "2FA", "Subtitles", "TikTok", "Video quality"} {
		if strings.Contains(html, unwanted) {
			t.Fatalf("/profile must not render blocked/fake item %q", unwanted)
		}
	}
}
