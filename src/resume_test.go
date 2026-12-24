package main

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestResumePositionMs pins the resume rule: a real mid-episode position resumes, while a
// barely-started or almost-finished episode restarts instead of skipping content.
func TestResumePositionMs(t *testing.T) {
	cases := []struct {
		name     string
		pos      int64
		duration int
		savedDur int64
		want     int64
	}{
		{"mid episode", 42_000, 120, 0, 42_000},
		{"barely started", 1_500, 120, 0, 0},
		{"exactly at the floor", 3_000, 120, 0, 3_000},
		{"near the end", 119_000, 120, 0, 0},
		{"last five percent", 116_000, 120, 0, 0},
		{"unknown duration still resumes", 42_000, 0, 0, 42_000},
		{"no duration, near nothing", 900, 0, 0, 0},
		{"saved duration near end", 119_000, 0, 120_000, 0},
		{"saved duration mid", 42_000, 0, 120_000, 42_000},
		{"implausible unknown position", 5 * 3600 * 1000, 0, 0, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := resumePositionMs(Progress{PositionMs: c.pos, DurationMs: c.savedDur}, c.duration); got != c.want {
				t.Fatalf("resumePositionMs(%d, %d, dur %d)=%d, want %d", c.pos, c.duration, c.savedDur, got, c.want)
			}
		})
	}
}

// TestProgressGetRoundTrip proves the per-episode lookup used by resume returns exactly the
// last saved position, and reports absence cleanly.
func TestProgressGetRoundTrip(t *testing.T) {
	st, err := OpenStore(filepath.Join(t.TempDir(), "resume.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if _, ok, err := st.ProgressGet("7715280724953156885"); err != nil || ok {
		t.Fatalf("empty store: ok=%v err=%v", ok, err)
	}
	if err := st.ProgressPut(Progress{VideoID: "7715280724953156885", SeriesID: "s_0123456789", Part: 3, PositionMs: 42_000, DurationMs: 120_000}); err != nil {
		t.Fatal(err)
	}
	p, ok, err := st.ProgressGet("7715280724953156885")
	if err != nil || !ok {
		t.Fatalf("lookup: ok=%v err=%v", ok, err)
	}
	if p.PositionMs != 42_000 || p.Part != 3 || p.SeriesID != "s_0123456789" {
		t.Fatalf("got %+v", p)
	}
}

// TestWatchPageResumesPageLevel proves the whole round trip on the real page: a saved
// position comes back as data-start-ms, and a near-finished one does not.
func TestWatchPageResumesPageLevel(t *testing.T) {
	env := newSignedInStage2TestEnv(t, "active")
	id := fakeEpisodeID(1)
	if status, _ := env.get(t, "/watch/"+id); status != 200 {
		t.Fatalf("watch page status=%d", status)
	}
	env.postJSON(t, "/api/progress", map[string]any{"video_id": id, "position_ms": 42_000, "duration_ms": 273_000, "part": 1})
	_, html := env.get(t, "/watch/"+id)
	if !strings.Contains(html, `data-start-ms="42000"`) {
		t.Fatal("saved position did not come back as data-start-ms")
	}
	env.postJSON(t, "/api/progress", map[string]any{"video_id": id, "position_ms": 272_500, "duration_ms": 273_000, "part": 1})
	_, html = env.get(t, "/watch/"+id)
	if !strings.Contains(html, `data-start-ms="0"`) {
		t.Fatal("near-finished position should not resume")
	}
}

// TestColdPrefetchStartRateLimit proves a burst of distinct dramas is capped per minute.
func TestColdPrefetchStartRateLimit(t *testing.T) {
	p := &dramaColdPrefetch{}
	now := time.Unix(1_000_000, 0)
	for i := 0; i < maxStartsPerMinute; i++ {
		if !p.allowStart(now) {
			t.Fatalf("start %d refused under the cap", i)
		}
	}
	if p.allowStart(now) {
		t.Fatal("start over the cap was allowed")
	}
	if !p.allowStart(now.Add(time.Minute + time.Second)) {
		t.Fatal("the cap did not slide after a minute")
	}
}

// TestEpisodeProgressLines proves the episode list gets the watched share from progress.
func TestEpisodeProgressLines(t *testing.T) {
	st, err := OpenStore(filepath.Join(t.TempDir(), "lines.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	profile := testProfile(t, st, "user_test")
	if err := st.ProgressPut(Progress{VideoID: "111", PositionMs: 30_000, DurationMs: 120_000}, profile); err != nil {
		t.Fatal(err)
	}
	s := &Server{st: st}
	eps := []EpisodeView{{ID: "111"}, {ID: "222"}}
	s.applyEpisodeProgress(eps, "", profile)
	if eps[0].WatchedPct != 25 || eps[0].PositionMs != 30_000 {
		t.Fatalf("episode 1 line: %+v", eps[0])
	}
	if eps[1].WatchedPct != 0 {
		t.Fatalf("unwatched episode got a line: %+v", eps[1])
	}
	// A near-end save is Finished (same rule as Continue), a mid-episode save is not.
	if err := st.ProgressPut(Progress{VideoID: "333", PositionMs: 118_000, DurationMs: 120_000}, profile); err != nil {
		t.Fatal(err)
	}
	eps2 := []EpisodeView{{ID: "333"}, {ID: "444"}}
	s.applyEpisodeProgress(eps2, "", profile)
	if !eps2[0].Finished || eps2[0].WatchedPct != 98 {
		t.Fatalf("near-end episode should be finished: %+v", eps2[0])
	}
	if eps2[1].Finished {
		t.Fatalf("unwatched episode marked finished: %+v", eps2[1])
	}
	// The API part maps carry the same progress.
	parts := []map[string]any{{"video": map[string]any{"id": "333"}}, {"video": map[string]any{"id": "444"}}}
	s.applyAPIProgress(parts, "", profile)
	if parts[0]["watched_pct"] != 98 || parts[0]["finished"] != true || parts[1]["watched_pct"] != nil || parts[1]["finished"] != nil {
		t.Fatalf("api progress: %+v %+v", parts[0], parts[1])
	}
}

// TestProgressPutIsMonotonic proves a stale save after a finished one cannot
// move the episode backwards (the flip's position-0 start arriving late, a
// 5 s timeupdate), while a genuinely later position still advances.
func TestProgressPutIsMonotonic(t *testing.T) {
	st, err := OpenStore(filepath.Join(t.TempDir(), "mono.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	profile := testProfile(t, st, "user_test")
	put := func(pos int64) {
		if err := st.ProgressPut(Progress{VideoID: "ep1", SeriesID: "s_1", Part: 1, PositionMs: pos, DurationMs: 120_000}, profile); err != nil {
			t.Fatal(err)
		}
	}
	put(118_000)
	put(0)
	put(30_000)
	got, ok, err := st.ProgressGet("ep1", profile)
	if err != nil || !ok {
		t.Fatalf("get: ok=%v err=%v", ok, err)
	}
	if got.PositionMs != 118_000 {
		t.Fatalf("stale saves moved position: %d, want 118000", got.PositionMs)
	}
	put(119_500)
	got, _, _ = st.ProgressGet("ep1", profile)
	if got.PositionMs != 119_500 {
		t.Fatalf("forward save did not advance: %d, want 119500", got.PositionMs)
	}
}

// TestEpisodeProgressBeyondGlobalWindow proves per-series lookup: 205 newer
// rows in other series push a global recency-200 window past the target, but
// the target episode still gets its tick.
func TestEpisodeProgressBeyondGlobalWindow(t *testing.T) {
	st, err := OpenStore(filepath.Join(t.TempDir(), "window.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	profile := testProfile(t, st, "user_test")
	for i := range 205 {
		id := fmt.Sprintf("other-%d", i)
		if err := st.ProgressPut(Progress{VideoID: id, SeriesID: "s_other", Part: i + 1, PositionMs: 10_000, DurationMs: 120_000}, profile); err != nil {
			t.Fatal(err)
		}
		if _, err := st.db.Exec(`UPDATE progress SET updated_at=? WHERE video_id=?`, 2000+i, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.ProgressPut(Progress{VideoID: "target", SeriesID: "s_target", Part: 1, PositionMs: 118_000, DurationMs: 120_000}, profile); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`UPDATE progress SET updated_at=1 WHERE video_id='target'`); err != nil {
		t.Fatal(err)
	}
	s := &Server{st: st}
	eps := []EpisodeView{{ID: "target"}, {ID: "unseen"}}
	s.applyEpisodeProgress(eps, "s_target", profile)
	if !eps[0].Finished || eps[0].WatchedPct != 98 || eps[0].PositionMs != 118_000 {
		t.Fatalf("target beyond global window lost its tick: %+v", eps[0])
	}
	if eps[1].Finished {
		t.Fatalf("unseen episode marked finished: %+v", eps[1])
	}
}

// TestDramaPagePlayGoesToPlayer proves the confirmed next-drama link lands on the player,
// not silently on a detail page.
func TestDramaPagePlayGoesToPlayer(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	env.signInMedia(t)
	_, html := env.get(t, "/drama/7715233405928641556?play=1")
	if !strings.Contains(html, `id="watchRoot"`) {
		t.Fatal("drama ?play=1 did not jump to the watch player")
	}
}

// TestDramaPageMarksEpisodeProgress proves the episode grid gets the same saved-position
// states as the player: the current episode is labelled Continue and carries its share.
func TestDramaPageMarksEpisodeProgress(t *testing.T) {
	env := newSignedInStage2TestEnv(t, "active")
	if err := env.st.ProgressPut(Progress{VideoID: fakeEpisodeID(5), SeriesID: dramaSeriesID(catalogMainID), Part: 5, PositionMs: 100000, DurationMs: 273000}, env.profileID); err != nil {
		t.Fatal(err)
	}
	st, html := env.get(t, "/drama/"+catalogMainID)
	for _, want := range []string{
		"Resume episode 5",
		`aria-label="Episode 5, continue watching"`,
		`--p:36%`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("drama page status=%d missing %q", st, want)
		}
	}
}

// TestLibraryContinueCarriesDramaTitle proves the Continue row is fed the drama title
// from the cached series, not the poster's handle, and falls back cleanly when uncached.
func TestLibraryContinueCarriesDramaTitle(t *testing.T) {
	st, err := OpenStore(filepath.Join(t.TempDir(), "lib.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.CachePut("series:s_0123456789", DramaSeries{ID: "s_0123456789", Title: "The Heiress He Divorced"}, 7*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	s, cookie, profile := signedInServer(t, st)
	if err := st.ProgressPut(Progress{VideoID: "111", Handle: "kelliezhe005", SeriesID: "s_0123456789", Part: 80, PositionMs: 5000}, profile); err != nil {
		t.Fatal(err)
	}
	if err := st.ProgressPut(Progress{VideoID: "222", Handle: "someone", SeriesID: "s_uncached", Part: 2, PositionMs: 5000}, profile); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/library", nil)
	req.AddCookie(cookie)
	s.handleAPILibrary(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status %d", rec.Code)
	}
	var body struct {
		Continue []ContinueItem `json:"continue"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Continue) != 2 {
		t.Fatalf("got %d items", len(body.Continue))
	}
	byID := map[string]ContinueItem{}
	for _, c := range body.Continue {
		byID[c.VideoID] = c
	}
	if got := byID["111"].Title; got != "The Heiress He Divorced" {
		t.Fatalf("title=%q", got)
	}
	if got := byID["222"].Title; got != "" {
		t.Fatalf("uncached series should have no title, got %q", got)
	}
}

// TestLibraryContinueOneCardPerSeries proves Continue watching collapses episodes of one
// series to the newest save, and re-listings under another id by their normalised title.
func TestLibraryContinueOneCardPerSeries(t *testing.T) {
	st, err := OpenStore(filepath.Join(t.TempDir(), "lib.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for id, title := range map[string]string{"s_aaa": "The Heiress He Divorced", "s_bbb": "Twin Flame", "s_ccc": "twin flame!"} {
		if err := st.CachePut("series:"+id, DramaSeries{ID: id, Title: title}, 7*24*time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	s, cookie, profile := signedInServer(t, st)
	puts := []Progress{
		{VideoID: "111", SeriesID: "s_aaa", Part: 80, PositionMs: 1000},
		{VideoID: "222", SeriesID: "s_aaa", Part: 81, PositionMs: 2000},
		{VideoID: "333", SeriesID: "s_bbb", Part: 1, PositionMs: 3000},
		{VideoID: "444", SeriesID: "s_ccc", Part: 2, PositionMs: 4000},
	}
	for _, p := range puts {
		if err := st.ProgressPut(p, profile); err != nil {
			t.Fatal(err)
		}
	}
	// Pin the save order: 444 newest, then 222, 111, 333 oldest.
	now := time.Now().Unix()
	for id, ts := range map[string]int64{"444": now, "222": now - 10, "111": now - 20, "333": now - 30} {
		if _, err := st.db.Exec(`UPDATE progress SET updated_at=? WHERE video_id=?`, ts, id); err != nil {
			t.Fatal(err)
		}
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/library", nil)
	req.AddCookie(cookie)
	s.handleAPILibrary(rec, req)
	var body struct {
		Continue []ContinueItem `json:"continue"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Continue) != 2 || body.Continue[0].VideoID != "444" || body.Continue[1].VideoID != "222" {
		t.Fatalf("continue = %+v", body.Continue)
	}
}
