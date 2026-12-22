package main

import (
	"os/exec"
	"strings"
	"testing"
)

func TestPrefetchSchedulerNodeSyntheticBehavior(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not available for synthetic scheduler tests")
	}
	out, err := exec.Command("node", "prefetch_node_test.js").CombinedOutput()
	if err != nil {
		t.Fatalf("prefetch scheduler tests failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "All 6 prefetch scheduler tests passed") {
		t.Fatalf("prefetch scheduler output unexpected:\n%s", out)
	}
}

func TestWatchPreloadAndLinkPrefetchWiring(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	env.get(t, "/watch/"+fakeEpisodeID(1))
	resp, body := getBody(t, env.app.URL+"/static/app.js", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("app.js status=%d", resp.StatusCode)
	}
	js := string(body)
	for _, want := range []string{
		"// WATCH_PRELOAD_BEGIN", "function createWatchNextPreload(opts)",
		"const threshold = opts.threshold == null ? 0.15 : Number(opts.threshold);",
		"fetchMedia(getNextPlay() || ('/s/v/' + nextId), { headers: { Range: 'bytes=0-1' }, priority: 'low'",
		"fetchPage(nextHref, { priority: 'low'",
		"watchPreload.abort('pagehide')",
		"watchPreload.maybeStart(video.currentTime / dur)",
		"window.__toklibWatchPerf",
		// Link prefetch
		"// LINK_PREFETCH_BEGIN", "function createLinkPrefetch(opts)",
		"const ttlMs = opts.ttlMs == null ? 45000 : Number(opts.ttlMs);",
		"const maxInFlight = opts.maxInFlight == null ? 3 : Number(opts.maxInFlight);",
		"p.startsWith('/s/') || p.startsWith('/api/')",
		"/^(mailto|tel|javascript):/i",
		"['pointerover', 'touchstart', 'focusin']",
		"et === 'slow-2g' || et === '2g'",
		"[?&]noprefetch=1",
	} {
		if !strings.Contains(js, want) {
			t.Fatalf("served app.js missing %q", want)
		}
	}
	// Media is never prefetched on hover.
	start := strings.Index(js, "// LINK_PREFETCH_BEGIN")
	end := strings.Index(js, "// LINK_PREFETCH_END")
	if start < 0 || end <= start {
		t.Fatal("link prefetch markers missing")
	}
	block := js[start:end]
	if strings.Contains(block, "fetch('/s/") || strings.Contains(block, "'/s/v/") {
		t.Fatal("link prefetch block must never fetch media")
	}
}
