package main

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func catalogRow(id string, views int64) CatalogRow {
	return CatalogRow{Drama: Drama{ID: id, Title: "Drama " + id, Views: views}}
}

// TestRankTrending: real 7-day plays decide first, TikTok views are the fallback, ties are
// stable by id, and the limit is honoured. Fixed data, no store.
func TestRankTrending(t *testing.T) {
	rows := []CatalogRow{
		catalogRow("10001", 900),
		catalogRow("10002", 500),
		catalogRow("10003", 700),
		catalogRow("10004", 100),
	}
	plays := map[string]int{"10004": 3, "10002": 1}
	got := rankTrending(rows, plays, 3)
	ids := []string{}
	for _, r := range got {
		ids = append(ids, r.ID)
	}
	// 10004 leads on plays, 10002 next on its single play, 10001 is the best view fallback.
	want := []string{"10004", "10002", "10001"}
	if strings.Join(ids, ",") != strings.Join(want, ",") {
		t.Fatalf("rank = %v, want %v", ids, want)
	}
	// No plays at all: pure view order.
	got = rankTrending(rows, nil, 2)
	if len(got) != 2 || got[0].ID != "10001" || got[1].ID != "10003" {
		t.Fatalf("views fallback = %+v", got)
	}
	// Equal plays and views: id decides, deterministically.
	tie := rankTrending([]CatalogRow{catalogRow("20002", 10), catalogRow("20001", 10)}, nil, 0)
	if tie[0].ID != "20001" || tie[1].ID != "20002" {
		t.Fatalf("tie order = %+v", tie)
	}
}

// TestRecordPlay: one play per episode per 30 minutes, older plays drop out of the 7-day
// window, and counts group by drama.
func TestRecordPlay(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	now := time.Now()
	if err := env.st.RecordPlay("d1", "v1", now); err != nil {
		t.Fatal(err)
	}
	if err := env.st.RecordPlay("d1", "v1", now.Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := env.st.RecordPlay("d1", "v2", now.Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := env.st.RecordPlay("d2", "v3", now.Add(31*time.Minute)); err != nil {
		t.Fatal(err)
	}
	counts, err := env.st.PlayCountsSince(now.Add(-7 * 24 * time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if counts["d1"] != 2 || counts["d2"] != 1 {
		t.Fatalf("counts = %v, want d1=2 d2=1", counts)
	}
	// A window that starts after the first plays drops them: only the +10 and +31 rows stay.
	counts, _ = env.st.PlayCountsSince(now.Add(5 * time.Minute))
	if counts["d1"] != 1 || counts["d2"] != 1 {
		t.Fatalf("narrow window counts = %v", counts)
	}
}

// TestRecordPlayFromWatchRequest: only a real, playable watch-page open counts; prefetch
// (Sec-Fetch-Dest: empty), paid episodes and repeats inside the dedupe window do not.
func TestRecordPlayFromWatchRequest(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	srv := &Server{st: env.st}
	video := Video{ID: fakeEpisodeID(1), DramaID: "7719000000000000801"}
	open := func() {
		srv.recordPlay(httptest.NewRequest("GET", "/watch/"+video.ID, nil), video)
	}
	open()
	open()
	if n := playRows(t, env.st); n != 1 {
		t.Fatalf("plays after two opens = %d, want 1 (dedupe)", n)
	}
	prefetch := httptest.NewRequest("GET", "/watch/"+video.ID, nil)
	prefetch.Header.Set("Sec-Fetch-Dest", "empty")
	srv.recordPlay(prefetch, Video{ID: fakeEpisodeID(2), DramaID: video.DramaID})
	if n := playRows(t, env.st); n != 1 {
		t.Fatalf("plays after prefetch = %d, want 1", n)
	}
	paid := video
	paid.Paid = true
	srv.recordPlay(httptest.NewRequest("GET", "/watch/"+video.ID, nil), paid)
	if n := playRows(t, env.st); n != 1 {
		t.Fatalf("plays after paid = %d, want 1", n)
	}
	// HEAD and browser prefetch hints (Sec-Purpose/Purpose) are not plays either.
	srv.recordPlay(httptest.NewRequest("HEAD", "/watch/"+video.ID, nil), Video{ID: fakeEpisodeID(3), DramaID: video.DramaID})
	byPurpose := httptest.NewRequest("GET", "/watch/"+video.ID, nil)
	byPurpose.Header.Set("Sec-Purpose", "prefetch")
	srv.recordPlay(byPurpose, Video{ID: fakeEpisodeID(4), DramaID: video.DramaID})
	byLegacyPurpose := httptest.NewRequest("GET", "/watch/"+video.ID, nil)
	byLegacyPurpose.Header.Set("Purpose", "prefetch")
	srv.recordPlay(byLegacyPurpose, Video{ID: fakeEpisodeID(5), DramaID: video.DramaID})
	if n := playRows(t, env.st); n != 1 {
		t.Fatalf("plays after HEAD/prefetch = %d, want 1", n)
	}
}

// TestPlayRetention: old plays are pruned on the next accepted play and can no longer rank.
func TestPlayRetention(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	now := time.Now()
	if err := env.st.RecordPlay("d-old", "v-old", now.Add(-100*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := env.st.RecordPlay("d-new", "v-new", now); err != nil {
		t.Fatal(err)
	}
	var old int
	if err := env.st.db.QueryRow(`SELECT COUNT(*) FROM play_events WHERE video_id='v-old'`).Scan(&old); err != nil {
		t.Fatal(err)
	}
	if old != 0 {
		t.Fatalf("expired play row = %d, want pruned", old)
	}
}

func playRows(t *testing.T, st *Store) int {
	t.Helper()
	var n int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM play_events`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestTrendingPageAndHome: the page ranks the catalog, a real play lifts its drama to rank
// 1, and /api/home carries the same honest source label.
func TestTrendingPageAndHome(t *testing.T) {
	env := newStage2TestEnv(t, "anonymous")
	putDrama(t, env.st, Drama{ID: "7719000000000000901", Title: "High View Drama", Cover: "/s/d/7719000000000000901", Views: 5000}, "theme:1", 0)
	putDrama(t, env.st, Drama{ID: "7719000000000000902", Title: "Low View Drama", Cover: "/s/d/7719000000000000902", Views: 10}, "theme:1", 0)

	status, page := env.get(t, "/trending")
	if status != 200 || !strings.Contains(page, "Most watched right now") {
		t.Fatalf("/trending status=%d", status)
	}
	if strings.Index(page, "High View Drama") > strings.Index(page, "Low View Drama") {
		t.Fatal("view fallback order is wrong on /trending")
	}
	if err := env.st.RecordPlay("7719000000000000902", "7719000000000000999", time.Now()); err != nil {
		t.Fatal(err)
	}
	_, page = env.get(t, "/trending")
	if !strings.Contains(page, "Most played in the last 7 days") {
		t.Fatal("/trending does not switch to the plays label")
	}
	if strings.Index(page, "Low View Drama") > strings.Index(page, "High View Drama") {
		t.Fatal("played drama is not first on /trending")
	}

	status, body := env.get(t, "/api/home")
	if status != 200 {
		t.Fatalf("/api/home status=%d", status)
	}
	var home HomeDataResp
	if err := json.Unmarshal([]byte(body), &home); err != nil {
		t.Fatal(err)
	}
	if home.TrendingSrc != "plays_7d" || len(home.Trending) == 0 || home.Trending[0].ID != "7719000000000000902" {
		t.Fatalf("home trending = source:%q items:%+v", home.TrendingSrc, home.Trending)
	}
}
