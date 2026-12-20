package main

import (
	"encoding/json"
	"os"
	"strconv"
	"testing"
	"time"
)

// TestPlayerLiveHarness boots the stage2 app with a signed-in 116-episode drama
// and saved positions, so an external browser driver can prove the player theater
// layout, drawer, range tabs and controls. Gated by PLAYER_LIVE_HARNESS=1. Writes
// the app URL and the test session cookie to /tmp/opencode and exits when
// /tmp/opencode/player-stop appears.
func TestPlayerLiveHarness(t *testing.T) {
	if os.Getenv("PLAYER_LIVE_HARNESS") == "" {
		t.Skip("set PLAYER_LIVE_HARNESS=1 to run the player live harness")
	}
	env := newSignedInStage2TestEnv(t, "active")
	const total = 116
	parts := make([]Part, 0, total)
	for n := 1; n <= total; n++ {
		parts = append(parts, Part{
			Number: n,
			Label:  "Episode " + strconv.Itoa(n),
			Video:  Video{ID: fakeEpisodeID(n), HasPlay: n != 2, Paid: n == 2, Duration: 273},
		})
	}
	seriesID := dramaSeriesID(catalogMainID)
	if err := env.st.CachePut("series:"+seriesID, DramaSeries{ID: seriesID, Title: "The Heiress He Divorced", Source: "drama", Total: total, Parts: parts}, 7*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	// Episode 12 watched, episode 40 half way: the drawer shows both states and
	// opens on the range that holds the current episode.
	for _, p := range []Progress{
		{VideoID: fakeEpisodeID(12), SeriesID: seriesID, Part: 12, PositionMs: 272000, DurationMs: 273000},
		{VideoID: fakeEpisodeID(40), SeriesID: seriesID, Part: 40, PositionMs: 136000, DurationMs: 273000},
	} {
		if err := env.st.ProgressPut(p, env.profileID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := env.st.db.Exec(`UPDATE progress SET updated_at=? WHERE video_id=?`, time.Now().Unix()-600, fakeEpisodeID(12)); err != nil {
		t.Fatal(err)
	}
	cookie, _ := json.Marshal(map[string]string{"name": env.cookie.Name, "value": env.cookie.Value})
	if err := os.WriteFile("/tmp/opencode/player-cookie.json", cookie, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("/tmp/opencode/player-url", []byte(env.app.URL), 0o644); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(8 * time.Minute)
	for time.Now().Before(deadline) {
		if _, err := os.Stat("/tmp/opencode/player-stop"); err == nil {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatal("harness timed out waiting for /tmp/opencode/player-stop")
}
