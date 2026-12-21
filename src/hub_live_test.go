package main

import (
	"os"
	"testing"
	"time"
)

// TestHubLiveHarness boots the stage2 hub app with seeded Continue and catalog rows and
// holds it open while an external browser driver runs against it. Gated by
// HUB_LIVE_HARNESS=1. Writes the app URL to /tmp/opencode/hub-url and exits when
// /tmp/opencode/hub-stop appears.
func TestHubLiveHarness(t *testing.T) {
	if os.Getenv("HUB_LIVE_HARNESS") == "" {
		t.Skip("set HUB_LIVE_HARNESS=1 to run the hub live harness")
	}
	env := newStage2TestEnv(t, "active")
	seriesID := dramaSeriesID("7715233405928641556")
	if err := env.st.CachePut("series:"+seriesID, DramaSeries{ID: seriesID, Title: "The Heiress He Divorced"}, 7*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := env.st.ProgressPut(Progress{VideoID: fakeEpisodeID(80), Handle: "kelliezhe005", Caption: "EP80", SeriesID: seriesID, Part: 80, PositionMs: 96_000, DurationMs: 273_000}); err != nil {
		t.Fatal(err)
	}
	older := Drama{ID: "7719000000000000101", Title: "Older Drama", NumVideos: 10, Cover: "/s/d/7719000000000000101", LabelNew: true}
	newer := Drama{ID: "7719000000000000102", Title: "Newer Drama", NumVideos: 12, Cover: "/s/d/7719000000000000102", LabelNew: true}
	for _, d := range []Drama{older, newer} {
		if _, err := env.st.catalogPutPublished(d, "theme:9", 0); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().Unix()
	// Pin distinct first-seen dates: the newer drama must come first in the New section.
	if _, err := env.st.db.Exec(`UPDATE drama_catalog SET first_seen=? WHERE id=?`, now-10*86400, older.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := env.st.db.Exec(`UPDATE drama_catalog SET first_seen=? WHERE id=?`, now-86400, newer.ID); err != nil {
		t.Fatal(err)
	}
	// A publish time on one row proves the Released label, the other keeps the fallback.
	if err := env.st.CatalogSetReleaseAt(newer.ID, now-3*86400); err != nil {
		t.Fatal(err)
	}
	// A cached series with real resolution and engagement makes the newer drama HQ.
	if err := env.st.CachePut("series:"+dramaSeriesID(newer.ID), DramaSeries{ID: dramaSeriesID(newer.ID), Title: newer.Title, Parts: []Part{{Number: 1, Video: Video{ID: fakeEpisodeID(1), Height: 1080, Stats: Stats{Plays: 100000, Likes: 8000}}}}}, 7*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	// Century Club: 250 and 116 episodes belong, 99 does not; the biggest saga leads and the
	// HQ badge follows the same quality tier as every other card.
	centuryMajor := Drama{ID: "7719000000000000103", Title: "Saga Master", NumVideos: 250, Cover: "/s/d/7719000000000000103"}
	centuryMid := Drama{ID: "7719000000000000104", Title: "Long Runner", NumVideos: 116, Cover: "/s/d/7719000000000000104"}
	centuryShort := Drama{ID: "7719000000000000105", Title: "Almost Century", NumVideos: 99, Cover: "/s/d/7719000000000000105"}
	for _, d := range []Drama{centuryMid, centuryMajor, centuryShort} {
		if _, err := env.st.catalogPutPublished(d, "theme:10", 0); err != nil {
			t.Fatal(err)
		}
	}
	if err := env.st.CachePut("series:"+dramaSeriesID(centuryMajor.ID), DramaSeries{ID: dramaSeriesID(centuryMajor.ID), Title: centuryMajor.Title, Parts: []Part{{Number: 1, Video: Video{ID: fakeEpisodeID(2), Height: 1080, Stats: Stats{Plays: 200000, Likes: 16000}}}}}, 7*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	// The same series re-listed under another id and account: one card per shelf, the best
	// rank kept, and the rank numbers close up after the dropped copy.
	twinTheme := []DramaTag{{ID: "twin", Name: "Twin Flame Saga"}}
	twinA := Drama{ID: "7719000000000000106", Title: "Twin Flame", NumVideos: 120, Cover: "/s/d/7719000000000000106", Themes: twinTheme}
	twinB := Drama{ID: "7719000000000000107", Title: "twin flame!", NumVideos: 120, Cover: "/s/d/7719000000000000107", Themes: twinTheme}
	third := Drama{ID: "7719000000000000108", Title: "Third Drama", NumVideos: 20, Cover: "/s/d/7719000000000000108"}
	for _, put := range []struct {
		d    Drama
		rank int
	}{{twinB, 2}, {twinA, 1}, {third, 3}} {
		if _, err := env.st.catalogPutPublished(put.d, "theme:7", put.rank); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile("/tmp/opencode/hub-url", []byte(env.app.URL), 0o644); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(8 * time.Minute)
	for time.Now().Before(deadline) {
		if _, err := os.Stat("/tmp/opencode/hub-stop"); err == nil {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatal("harness timed out waiting for /tmp/opencode/hub-stop")
}
