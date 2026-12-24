package main

import "testing"

func TestWatchedModes(t *testing.T) {
	env := newSignedInStage2TestEnv(t, "active")
	sid := "s_abcdef1234"
	seedSeries(t, env, DramaSeries{ID: sid, Handle: "alpha_haus", Title: "Alpha Drama", Parts: []Part{
		{Number: 1, Label: "Episode 1", Video: Video{ID: fakeEpisodeID(1), HasPlay: true, Duration: 273}},
		{Number: 2, Label: "Episode 2", Video: Video{ID: fakeEpisodeID(2), HasPlay: true, Duration: 273}},
		{Number: 3, Label: "Episode 3", Video: Video{ID: fakeEpisodeID(3), HasPlay: true, Duration: 273, Paid: true}},
		{Number: 4, Label: "Episode 4", Video: Video{ID: fakeEpisodeID(4), HasPlay: true, Duration: 273}},
	}})
	post := func(path string, body map[string]any) map[string]any {
		t.Helper()
		return env.postJSON(t, path, body)
	}
	// previous: eps 1-2 only, paid ep3 skipped
	if out := post("/api/watched", map[string]any{"series_id": sid, "part": 3, "mode": "previous"}); out["marked"] != float64(2) || out["skipped"] != float64(1) {
		t.Fatalf("previous = %v", out)
	}
	for _, n := range []int{1, 2} {
		if p, ok, _ := env.st.ProgressGet(fakeEpisodeID(n), env.profileID); !ok || !progressFinished(p) {
			t.Fatalf("ep %d not finished: %+v %v", n, p, ok)
		}
	}
	if _, ok, _ := env.st.ProgressGet(fakeEpisodeID(4), env.profileID); ok {
		t.Fatal("ep 4 should not be marked by previous")
	}
	// one: only ep 4
	if out := post("/api/watched", map[string]any{"series_id": sid, "part": 4, "mode": "one"}); out["marked"] != float64(1) {
		t.Fatalf("one = %v", out)
	}
	// re-mark is idempotent
	if out := post("/api/watched", map[string]any{"series_id": sid, "part": 4, "mode": "one"}); out["marked"] != float64(1) {
		t.Fatalf("re-mark = %v", out)
	}
	// series: all free (1,2,4) marked again
	if out := post("/api/watched", map[string]any{"series_id": sid, "part": 1, "mode": "series"}); out["marked"] != float64(3) || out["skipped"] != float64(1) {
		t.Fatalf("series = %v", out)
	}
	// series with part 0 (drama page, never watched) marks all free episodes
	if out := post("/api/watched", map[string]any{"series_id": sid, "part": 0, "mode": "series"}); out["marked"] != float64(3) {
		t.Fatalf("series part 0 = %v", out)
	}
	// unmark clears just ep 2
	if out := post("/api/watched/unmark", map[string]any{"series_id": sid, "part": 2}); out["ok"] != true {
		t.Fatalf("unmark = %v", out)
	}
	if _, ok, _ := env.st.ProgressGet(fakeEpisodeID(2), env.profileID); ok {
		t.Fatal("ep 2 should be cleared")
	}
	if _, ok, _ := env.st.ProgressGet(fakeEpisodeID(1), env.profileID); !ok {
		t.Fatal("ep 1 should stay")
	}
	// bad mode / uncached series
	if out := post("/api/watched", map[string]any{"series_id": sid, "part": 1, "mode": "all"}); out["ok"] == true {
		t.Fatalf("bad mode accepted: %v", out)
	}
}
