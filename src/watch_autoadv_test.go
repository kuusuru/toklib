package main

import (
	"os/exec"
	"strings"
	"testing"
)

func TestWatchAutoAdvanceNodeSyntheticBehavior(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not available for auto-advance synthetic tests")
	}
	out, err := exec.Command("node", "watch_autoadv_node_test.js").CombinedOutput()
	if err != nil {
		t.Fatalf("auto-advance synthetic tests failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "auto-advance synthetic tests passed") {
		t.Fatalf("auto-advance synthetic test output unexpected:\n%s", out)
	}
}

func TestWatchAutoAdvanceWiringAndServedSource(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	env.signInMedia(t)

	// The served app.js carries the auto-advance factory and its wiring into the
	// watch player, with the seek-guard rule stated in the source.
	resp, body := getBody(t, env.app.URL+"/static/app.js", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("/static/app.js status=%d", resp.StatusCode)
	}
	js := string(body)
	for _, want := range []string{
		`// WATCH_AUTOADV_BEGIN`, `// WATCH_AUTOADV_END`,
		`function createWatchAutoAdvance(opts)`,
		`const TIP_MS = 2600;`,
		`const UP_NEXT_MS = 5000;`,
		`const KEY = 'toklib:autoadv';`,
		`watchupnext`, `watchupnext-cancel`, `cancelCountdown`,
		`prefers-reduced-motion`, `getNextLabel: () => {`,
		`getVideo: () => video`, `countdownMs: 0`, `data-autoplay-default`, `querySelectorAll('#episodeList a')`, `rebindAutoAdv`,
		`watchAutoAdv.pendingTip();`,
		`if (watchAutoAdv.handleEnded()) return;`,
		`getNextHref: () => {`,
	} {
		if !strings.Contains(js, want) {
			t.Fatalf("served app.js missing %q", want)
		}
	}

	cssResp, cssBody := getBody(t, env.app.URL+"/static/app.css", nil)
	css := string(cssBody)
	if cssResp.StatusCode != 200 || !strings.Contains(css, `.watchupnext.reduced`) {
		t.Fatalf("served app.css missing .watchupnext.reduced rule")
	}
	if !strings.Contains(css, `.watchloading { position: absolute; inset: 0; z-index: 10;`) {
		t.Fatalf("watch loading overlay must sit under the controls (z-index 10)")
	}
	// Slice 3: the control row became a More menu (player.css), so the wrap
	// rule now lives there, not in the shared app.css.
	_ = css
	for _, want := range []string{
		`// WATCH_UNLOCK_BEGIN`, `function createWatchUnlock(opts)`,
		`isAutoplayOn: () => autoplayGate()`,
		`toklib_profile=`, `SameSite=Lax`, `Max-Age=0`,
		`createWatchUnlock({ getElements: () => [videoA, videoB, videoC].filter(Boolean) })`,
	} {
		if !strings.Contains(js, want) {
			t.Fatalf("served app.js missing %q", want)
		}
	}
	// The episode sheet closes before navigating and stops propagation, and sign-out binds outside loadClerk.
	sheetIdx := strings.Index(js, `if (sheet) sheet.addEventListener`)
	if sheetIdx < 0 || !strings.Contains(js[sheetIdx:sheetIdx+300], "ev.stopPropagation();") || !strings.Contains(js[sheetIdx:sheetIdx+300], "closeSheet();\n        go(") {
		t.Fatalf("episode sheet must stopPropagation and close on select")
	}
	if strings.Index(js, `const out = document.getElementById('signOutBtn')`) < strings.Index(js, `.catch(() => flash('Sign-in could not load`) {
		t.Fatalf("sign-out buttons must bind outside loadClerk()")
	}
	if !strings.Contains(js, `navigated = false;`) {
		t.Fatalf("failed sign-in sync must reset navigated")
	}
	if strings.Contains(js, `stage.requestFullscreen`) {
		t.Fatalf("fullscreen must target #watchRoot, not the stage")
	}

	// Episode 3 has a free next (episode 4), so the auto-advance has a real target.
	status, watch3 := env.get(t, "/watch/"+fakeEpisodeID(3))
	if status != 200 {
		t.Fatalf("/watch ep3 status=%d", status)
	}
	if !strings.Contains(watch3, `href="/watch/`+fakeEpisodeID(4)+`" data-act="next"`) {
		t.Fatal("ep3 missing free Next anchor for auto-advance")
	}

	// Episode 1's next is paid: the page renders the locked Next button and no free
	// /watch/ href, so auto-advance must stop with the end card instead.
	status, watch1 := env.get(t, "/watch/"+fakeEpisodeID(1))
	if status != 200 {
		t.Fatalf("/watch ep1 status=%d", status)
	}
	if !strings.Contains(watch1, `data-locked-next="2"`) {
		t.Fatal("ep1 missing locked Next control")
	}
	if strings.Contains(watch1, `data-act="next" href="/watch/`) {
		t.Fatal("ep1 leaked a free next anchor across the paid episode")
	}
}
