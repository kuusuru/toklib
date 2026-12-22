package main

import (
	"fmt"
	"regexp"
	"strconv"
	"testing"
	"time"
)

// seedProgress writes one progress row with an explicit updated_at so the Continue
// ordering is deterministic (ProgressPut would stamp every row with the same second).
func seedProgress(t *testing.T, env *stage2TestEnv, p Progress, updatedAt int64) {
	t.Helper()
	if err := env.st.ProgressPut(p, env.profileID); err != nil {
		t.Fatal(err)
	}
	if _, err := env.st.db.Exec(`UPDATE progress SET updated_at=? WHERE video_id=?`, updatedAt, p.VideoID); err != nil {
		t.Fatal(err)
	}
}

func seedSeries(t *testing.T, env *stage2TestEnv, ds DramaSeries) {
	t.Helper()
	if err := env.st.CachePut("series:"+ds.ID, ds, time.Minute); err != nil {
		t.Fatal(err)
	}
}

func continueByTitle(t *testing.T, env *stage2TestEnv) map[string]map[string]any {
	t.Helper()
	out := env.getJSON(t, "/api/library")
	raw, ok := out["continue"].([]any)
	if !ok {
		t.Fatalf("continue missing from /api/library: %v", out)
	}
	byTitle := make(map[string]map[string]any, len(raw))
	for _, it := range raw {
		m, _ := it.(map[string]any)
		title, _ := m["title"].(string)
		byTitle[title] = m
	}
	return byTitle
}

// TestLibraryContinueSkipsFinishedEpisodes is item 5: Continue never opens a finished
// episode at ?t=duration. It prefers the newest unfinished row of the series, else the
// next free episode from the local series cache, and drops a series with nothing left.
func TestLibraryContinueSkipsFinishedEpisodes(t *testing.T) {
	env := newSignedInStage2TestEnv(t, "active")

	// Alpha: episode 1 finished more recently than episode 3 at 10 s. The card must be ep3.
	alpha := "s_alpha000000000001"
	seedSeries(t, env, DramaSeries{ID: alpha, Handle: "alpha_haus", Title: "Alpha Drama", Parts: []Part{
		{Number: 1, Label: "Episode 1", Video: Video{ID: fakeEpisodeID(1), HasPlay: true, Duration: 273}},
		{Number: 3, Label: "Episode 3", Video: Video{ID: fakeEpisodeID(3), HasPlay: true, Duration: 273}},
	}})
	seedProgress(t, env, Progress{VideoID: fakeEpisodeID(3), SeriesID: alpha, Part: 3, PositionMs: 10000, DurationMs: 273000}, 100)
	seedProgress(t, env, Progress{VideoID: fakeEpisodeID(1), SeriesID: alpha, Part: 1, PositionMs: 273000, DurationMs: 273000}, 200)

	// Beta: only ep10 is finished; the cached series knows ep11, so the card moves to ep11.
	beta := "s_beta0000000000002"
	seedSeries(t, env, DramaSeries{ID: beta, Handle: "beta_haus", Title: "Beta Drama", Parts: []Part{
		{Number: 10, Label: "Episode 10", Video: Video{ID: fakeEpisodeID(10), HasPlay: true, Duration: 273}},
		{Number: 11, Label: "Episode 11", Video: Video{ID: fakeEpisodeID(11), HasPlay: true, Duration: 273}},
	}})
	seedProgress(t, env, Progress{VideoID: fakeEpisodeID(10), SeriesID: beta, Part: 10, PositionMs: 273000, DurationMs: 273000}, 150)

	// Gamma: finished, no cached series, so there is no next episode to point at: dropped.
	gamma := "s_gamma000000000003"
	seedProgress(t, env, Progress{VideoID: fakeEpisodeID(20), SeriesID: gamma, Part: 20, PositionMs: 273000, DurationMs: 273000}, 120)

	byTitle := continueByTitle(t, env)
	if _, ok := byTitle["Gamma Drama"]; ok {
		t.Fatal("a finished series with no next episode must leave Continue")
	}
	if _, ok := byTitle["Alpha Drama"]; !ok {
		t.Fatal("Alpha Drama missing from Continue")
	}
	A := byTitle["Alpha Drama"]
	if A["video_id"] != fakeEpisodeID(3) || A["part"] != float64(3) {
		t.Fatalf("Alpha card = ep%v %v, want the unfinished ep3", A["part"], A["video_id"])
	}
	if A["episode_total"] != float64(2) {
		t.Fatalf("Alpha card episode_total = %v, want 2 from the cached series", A["episode_total"])
	}
	if _, ok := byTitle["Beta Drama"]; !ok {
		t.Fatal("Beta Drama missing from Continue")
	}
	B := byTitle["Beta Drama"]
	if B["video_id"] != fakeEpisodeID(11) || B["part"] != float64(11) || B["position_ms"] != float64(0) {
		t.Fatalf("Beta card = %v ep%v at %v, want ep11 at 0", B["video_id"], B["part"], B["position_ms"])
	}
}

// TestWatchExplicitStartNearEndIsDropped: ?t= goes through the same rule as a saved
// position, so a stale link at the end never seeks to the last quarter second.
func TestWatchExplicitStartNearEndIsDropped(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	env.signInMedia(t)
	startOf := func(path string) int64 {
		t.Helper()
		status, page := env.get(t, path)
		if status != 200 {
			t.Fatalf("%s status=%d", path, status)
		}
		m := reStartMs.FindStringSubmatch(page)
		if m == nil {
			t.Fatalf("%s has no data-start-ms", path)
		}
		n, _ := strconv.ParseInt(m[1], 10, 64)
		return n
	}
	eps := fakeEpisodeID(3)
	if got := startOf("/watch/" + eps + "?t=120000"); got != 120000 {
		t.Fatalf("mid-episode ?t= = %d, want 120000", got)
	}
	if got := startOf(fmt.Sprintf("/watch/%s?t=%d", eps, 273000-500)); got != 0 {
		t.Fatalf("near-end ?t= = %d, want 0 (dropped)", got)
	}
	// An implausible position with an unknown duration is dropped too.
	if got := startOf(fmt.Sprintf("/watch/%s?t=%d", eps, 5*3600*1000)); got != 0 {
		t.Fatalf("implausible ?t= = %d, want 0 (dropped)", got)
	}
}

var reStartMs = regexp.MustCompile(`data-start-ms="(-?[0-9]+)"`)
