package main

import (
	"os"
	"strconv"
	"testing"
	"time"
)

// TestDramaLiveHarness boots the stage2 app with a fully populated 116-episode
// drama so an external browser driver can prove the Drama Detail layout, the
// episode range tabs and the poster fallbacks at real viewports. Gated by
// DRAMA_LIVE_HARNESS=1. Writes the app URL to /tmp/opencode/drama-url and exits
// when /tmp/opencode/drama-stop appears.
func TestDramaLiveHarness(t *testing.T) {
	if os.Getenv("DRAMA_LIVE_HARNESS") == "" {
		t.Skip("set DRAMA_LIVE_HARNESS=1 to run the drama detail live harness")
	}
	env := newStage2TestEnv(t, "active")
	const total = 116
	parts := make([]Part, 0, total)
	for n := 1; n <= total; n++ {
		parts = append(parts, Part{
			Number: n,
			Label:  "Episode " + strconv.Itoa(n),
			Video:  Video{ID: fakeEpisodeID(n), HasPlay: n != 2, Paid: n == 2},
		})
	}
	seriesID := dramaSeriesID(catalogMainID)
	if err := env.st.CachePut("series:"+seriesID, DramaSeries{ID: seriesID, Title: "The Heiress He Divorced", Source: "drama", Total: total, Parts: parts}, 7*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("/tmp/opencode/drama-url", []byte(env.app.URL), 0o644); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(8 * time.Minute)
	for time.Now().Before(deadline) {
		if _, err := os.Stat("/tmp/opencode/drama-stop"); err == nil {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatal("harness timed out waiting for /tmp/opencode/drama-stop")
}
