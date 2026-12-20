package main

import (
	"os/exec"
	"strings"
	"testing"
)

func TestWatchUnavailableNodeSyntheticBehavior(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not available for unavailable-panel synthetic tests")
	}
	out, err := exec.Command("node", "watch_unavail_node_test.js").CombinedOutput()
	if err != nil {
		t.Fatalf("unavailable-panel synthetic tests failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "unavailable synthetic tests passed") {
		t.Fatalf("unavailable-panel test output unexpected:\n%s", out)
	}
}

func TestWatchUnavailableWiringAndServedSource(t *testing.T) {
	env := newStage2TestEnv(t, "active")

	resp, body := getBody(t, env.app.URL+"/static/app.js", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("/static/app.js status=%d", resp.StatusCode)
	}
	js := string(body)
	for _, want := range []string{
		`// WATCH_UNAVAIL_BEGIN`, `// WATCH_UNAVAIL_END`,
		`function createWatchUnavailable(opts)`,
		`panel.className = 'unavailpanel'`,
		`function onPlayingActive() { hideLoading(); watchUnavailable.hide(); }`,
		`function onMediaError() { hideLoading(); setPlayIcon(false); watchUnavailable.show(); }`,
		`['playing', onPlayingActive],`,
		`['error', onMediaError],`,
	} {
		if !strings.Contains(js, want) {
			t.Fatalf("served app.js missing %q", want)
		}
	}

	_, css := env.get(t, "/static/app.css")
	for _, want := range []string{`.unavailpanel`, `.unavailpanel[hidden]`, `.unavailretry`, `.unavailnext[hidden]`} {
		if !strings.Contains(css, want) {
			t.Fatalf("served app.css missing %q", want)
		}
	}
}
