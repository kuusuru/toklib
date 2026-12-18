package main

import (
	"os"
	"testing"
	"time"
)

// TestFirefoxWatchLiveHarness boots the stage2 watch app and holds it open while an
// external Firefox driver runs against it. Gated by FF_LIVE_HARNESS=1 so the normal
// suite skips it. Writes the app URL to /tmp/opencode/ff-url and exits when
// /tmp/opencode/ff-stop appears.
func TestFirefoxWatchLiveHarness(t *testing.T) {
	if os.Getenv("FF_LIVE_HARNESS") == "" {
		t.Skip("set FF_LIVE_HARNESS=1 to run the Firefox watch live harness")
	}
	env := newStage2TestEnv(t, "active")
	if err := os.WriteFile("/tmp/opencode/ff-url", []byte(env.app.URL), 0o644); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(8 * time.Minute)
	for time.Now().Before(deadline) {
		if _, err := os.Stat("/tmp/opencode/ff-stop"); err == nil {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatal("harness timed out waiting for /tmp/opencode/ff-stop")
}
