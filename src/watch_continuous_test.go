package main

import (
	"os/exec"
	"strings"
	"testing"
)

func TestWatchContinuousNodeSyntheticBehavior(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not available for continuous-playback synthetic tests")
	}
	out, err := exec.Command("node", "watch_continuous_node_test.js").CombinedOutput()
	if err != nil {
		t.Fatalf("continuous synthetic tests failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "continuous synthetic tests passed") {
		t.Fatalf("continuous synthetic test output unexpected:\n%s", out)
	}
}

func TestWatchContinuousWiringAndServedSource(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	env.signInMedia(t)

	resp, body := getBody(t, env.app.URL+"/static/app.js", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("/static/app.js status=%d", resp.StatusCode)
	}
	js := string(body)
	for _, want := range []string{
		`// WATCH_CONTINUOUS_BEGIN`, `// WATCH_CONTINUOUS_END`,
		`function createWatchContinuous(opts)`,
		`const SETTINGS_KEY = 'toklib:continuous';`,
		`const START_AT = 0.10;`,
		`const REMAINING_S = 15;`,
		`const READY_STATE = 3;`,
		`function go(href, opt)`,
		`const took = watchContinuous.promote(href, opt);`,
		`preparePage: (href) => watchSwap.prepare(href)`,
		`commitPage: (prep, o) => watchSwap.commit(prep, o)`,
		`watchContinuous.maybeWarm(video.currentTime / dur, dur - video.currentTime)`,
		`delayMs: 0,`,
		`countdownMs: 0,`,
		`function createWatchUnlock(opts)`, `const watchUnlock = createWatchUnlock({ getElements: () => [videoA, videoB, videoC].filter(Boolean) })`,
		`flipWatchdog`,
	} {
		if !strings.Contains(js, want) {
			t.Fatalf("served app.js missing %q", want)
		}
	}
	// iPhone fullscreen must stay in-page: the native video player cannot show the
	// next-episode controls or the seamless handover.
	pj, pbody := getBody(t, env.app.URL+"/static/player.js", nil)
	if pj.StatusCode != 200 {
		t.Fatalf("/static/player.js status=%d", pj.StatusCode)
	}
	playerJS := string(pbody)
	if !strings.Contains(playerJS, `root.requestFullscreen({ navigationUI: 'hide' })`) {
		t.Fatalf("served player.js missing the element-fullscreen path")
	}
	for _, src := range []string{js, playerJS} {
		if strings.Contains(src, "video.webkitEnterFullscreen()") {
			t.Fatalf("served player code still enters native iOS video fullscreen")
		}
	}

	// The watch page carries the standby element and the autoplay toggle.
	status, page := env.get(t, "/watch/"+fakeEpisodeID(3))
	if status != 200 {
		t.Fatalf("/watch ep3 status=%d", status)
	}
	for _, want := range []string{`id="watchVideoB"`, `class="watchvideo standby"`, `id="watchContinuous"`, `aria-pressed="true"`,
		`preload="auto"`, `id="watchLoading"`, `Loading episode…`} {
		if !strings.Contains(page, want) {
			t.Fatalf("watch page missing %q", want)
		}
	}

	// The standby styling and the on-state of the toggle are served.
	_, css := env.get(t, "/static/app.css")
	for _, want := range []string{`.watchvideo.standby`, `.watchvideo.active`, `.wctl.on`, `.watchloading`, `.watchloading-spinner`} {
		if !strings.Contains(css, want) {
			t.Fatalf("served app.css missing %q", want)
		}
	}
}
