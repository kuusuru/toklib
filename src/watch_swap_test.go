package main

import (
	"os/exec"
	"strings"
	"testing"
)

func TestWatchSwapNodeSyntheticBehavior(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not available for swap synthetic tests")
	}
	out, err := exec.Command("node", "watch_swap_node_test.js").CombinedOutput()
	if err != nil {
		t.Fatalf("swap synthetic tests failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "swap synthetic tests passed") {
		t.Fatalf("swap synthetic test output unexpected:\n%s", out)
	}
}

func TestWatchSwapWiringAndServedSource(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	env.signInMedia(t)

	resp, body := getBody(t, env.app.URL+"/static/app.js", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("/static/app.js status=%d", resp.StatusCode)
	}
	js := string(body)
	for _, want := range []string{
		`// WATCH_SWAP_BEGIN`, `// WATCH_SWAP_END`,
		`function createWatchSwap(opts)`,
		`const SPINNER_MS = 300;`,
		`const FADE_MS = 180;`,
		`history.pushState({ toklibWatch: true }, '', href)`,
		`window.addEventListener('popstate'`,
		`go(location.pathname + location.search, { pop: true })`,
		`a[data-act="prev"][href], a[data-act="next"][href], a.epbtn[href^="/watch/"], #endCard a.bigplay[href^="/watch/"]`,
		`const took = watchContinuous.promote(href, opt);`,
		`if (!took) watchSwap.swap(href, opt);`,
	} {
		if !strings.Contains(js, want) {
			t.Fatalf("served app.js missing %q", want)
		}
	}

	// The crossfade and spinner are opacity/transform only and yield to reduced motion.
	_, css := env.get(t, "/static/app.css")
	for _, want := range []string{
		`.watchvideo.fading { opacity: 0; }`,
		`.watchswapspin`,
		`@media (prefers-reduced-motion: reduce)`,
	} {
		if !strings.Contains(css, want) {
			t.Fatalf("served app.css missing %q", want)
		}
	}

	// Episode 3 is a real swap target: it carries the data attributes the swap mirrors.
	status, watch3 := env.get(t, "/watch/"+fakeEpisodeID(3))
	if status != 200 {
		t.Fatalf("/watch ep3 status=%d", status)
	}
	for _, want := range []string{
		`id="watchRoot"`,
		`data-id="` + fakeEpisodeID(3) + `"`,
		`data-episode="3"`,
		`id="episodeList"`,
	} {
		if !strings.Contains(watch3, want) {
			t.Fatalf("ep3 watch page missing %q", want)
		}
	}
}
