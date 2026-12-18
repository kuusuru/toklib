package main

import (
	"encoding/json"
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
	env := newStage2TestEnv(t, "active")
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
	if err := st.ProgressPut(Progress{VideoID: "111", PositionMs: 30_000, DurationMs: 120_000}); err != nil {
		t.Fatal(err)
	}
	s := &Server{st: st}
	eps := []EpisodeView{{ID: "111"}, {ID: "222"}}
	s.applyEpisodeProgress(eps, "")
	if eps[0].WatchedPct != 25 || eps[0].PositionMs != 30_000 {
		t.Fatalf("episode 1 line: %+v", eps[0])
	}
	if eps[1].WatchedPct != 0 {
		t.Fatalf("unwatched episode got a line: %+v", eps[1])
	}
}

// TestDramaPagePlayGoesToPlayer proves the confirmed next-drama link lands on the player,
// not silently on a detail page.
func TestDramaPagePlayGoesToPlayer(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	_, html := env.get(t, "/drama/7715233405928641556?play=1")
	if !strings.Contains(html, `id="watchRoot"`) {
		t.Fatal("drama ?play=1 did not jump to the watch player")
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
	if err := st.ProgressPut(Progress{VideoID: "111", Handle: "kelliezhe005", SeriesID: "s_0123456789", Part: 80, PositionMs: 5000}); err != nil {
		t.Fatal(err)
	}
	if err := st.ProgressPut(Progress{VideoID: "222", Handle: "someone", SeriesID: "s_uncached", Part: 2, PositionMs: 5000}); err != nil {
		t.Fatal(err)
	}
	s := &Server{st: st}
	rec := httptest.NewRecorder()
	s.handleAPILibrary(rec, httptest.NewRequest("GET", "/api/library", nil))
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
