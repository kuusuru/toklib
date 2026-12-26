package main

import (
	"os/exec"
	"strings"
	"testing"
)

func TestWatchGestureNodeSyntheticBehavior(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not available for synthetic gesture tests")
	}
	out, err := exec.Command("node", "watch_gesture_node_test.js").CombinedOutput()
	if err != nil {
		t.Fatalf("watch gesture synthetic tests failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "watch gesture synthetic tests passed") {
		t.Fatalf("watch gesture synthetic test output unexpected:\n%s", out)
	}
}

func TestWatchNextGestureReusesExistingNextAndPaidStop(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	env.signInMedia(t)

	// Episode 1 has paid episode 2 as next: server renders the existing locked Next button,
	// never a free /watch/ or /s/v/ route for the paid episode.
	status, watch1 := env.get(t, "/watch/"+fakeEpisodeID(1))
	if status != 200 {
		t.Fatalf("/watch ep1 status=%d", status)
	}
	for _, want := range []string{
		`id="watchRoot"`, `data-act="next"`, `data-locked-next="2"`,
		`aria-label="Next episode locked"`, `id="episodeSheet"`, `id="watchContinuous"`,
	} {
		if !strings.Contains(watch1, want) {
			t.Fatalf("ep1 watch page missing %q", want)
		}
	}
	for _, forbidden := range []string{
		`href="/watch/` + fakeEpisodeID(2) + `"`,
		`/s/v/` + fakeEpisodeID(2),
		`data-act="next" href="/watch/`,
		`data-act="prev"`,
	} {
		if strings.Contains(watch1, forbidden) {
			t.Fatalf("ep1 watch page leaked paid next %q", forbidden)
		}
	}

	// Paid episode 2 itself never renders a video/player or next gesture surface.
	status, watch2 := env.get(t, "/watch/"+fakeEpisodeID(2))
	if status != 200 || !strings.Contains(watch2, "Paid episode — skipped") {
		t.Fatalf("paid ep2 status=%d missing locked copy", status)
	}
	for _, forbidden := range []string{`<video`, `id="watchRoot"`, `id="watchVideo"`, `id="watchScrub"`, `/s/v/` + fakeEpisodeID(2)} {
		if strings.Contains(watch2, forbidden) {
			t.Fatalf("paid watch page leaked %q", forbidden)
		}
	}

	// Episode 3 has free episode 4 as next: existing Next anchor points at the next /watch/{id}.
	status, watch3 := env.get(t, "/watch/"+fakeEpisodeID(3))
	if status != 200 {
		t.Fatalf("/watch ep3 status=%d", status)
	}
	if !strings.Contains(watch3, `href="/watch/`+fakeEpisodeID(4)+`" data-act="next"`) {
		t.Fatal("ep3 missing existing free Next anchor to episode 4")
	}
	if strings.Contains(watch3, `data-locked-next`) {
		t.Fatal("ep3 unexpectedly has a locked next control")
	}

	// Episode 4's immediately preceding episode is the free episode 3, so the rail
	// exposes a real Prev anchor computed from the ordered series list.
	status, watch4 := env.get(t, "/watch/"+fakeEpisodeID(4))
	if status != 200 {
		t.Fatalf("/watch ep4 status=%d", status)
	}
	if !strings.Contains(watch4, `href="/watch/`+fakeEpisodeID(3)+`" data-act="prev"`) {
		t.Fatal("ep4 missing Prev anchor to episode 3")
	}
	// Episode 3's preceding episode is paid episode 2, so no Prev anchor is rendered.
	if strings.Contains(watch3, `data-act="prev"`) {
		t.Fatal("ep3 unexpectedly has a Prev anchor across the paid episode 2")
	}

	// Last episode has no Next control or next link in the end card, so a gesture must stay put.
	status, watchLast := env.get(t, "/watch/"+fakeEpisodeID(116))
	if status != 200 {
		t.Fatalf("/watch ep116 status=%d", status)
	}
	for _, want := range []string{`id="watchRoot"`, `data-episode="116"`, `You finished this episode`} {
		if !strings.Contains(watchLast, want) {
			t.Fatalf("ep116 watch page missing %q", want)
		}
	}
	for _, forbidden := range []string{`data-act="next"`, `data-locked-next`, `class="bigplay" href="/watch/`} {
		if strings.Contains(watchLast, forbidden) {
			t.Fatalf("last episode watch page unexpectedly has %q", forbidden)
		}
	}

	// The served app.js carries the gesture factory wired to the existing watch Next control,
	// with the thresholds and exclusions the synthetic Node suite exercises.
	resp, body := getBody(t, env.app.URL+"/static/app.js", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("/static/app.js status=%d", resp.StatusCode)
	}
	js := string(body)
	for _, want := range []string{
		`// WATCH_GESTURE_BEGIN`, `function createWatchNextGestures(opts)`,
		`const ARM_DELAY_MS = 500;`, `const SWIPE_MIN_PX = 64;`, `const SWIPE_DOMINANCE = 1.5;`,
		`const WHEEL_THRESHOLD_PX = 80;`, `const WHEEL_GESTURE_GAP_MS = 220;`,
		`const LOCKED_COOLDOWN_MS = 450;`,
		`#watchScrub, .watchbottom, .watchrail, .watchtop, #watchPlayBtn, .wctl, .railbtn, #episodeSheet, #episodeBackdrop, #sheetMore, #endCard, .endcard, button, a, input, select, textarea`,
		`control.click();`, `createWatchNextGestures({`,
		`getNextControl: () => root.querySelector('[data-act="next"]')`,
		`getPrevControl: () => root.querySelector('a[data-act="prev"][href]')`,
		`isSheetOpen: () => !!(sheet && !sheet.hidden && sheet.getAttribute('aria-modal') !== 'false')`,
		`watchGestures.bind();`,
	} {
		if !strings.Contains(js, want) {
			t.Fatalf("served app.js missing %q", want)
		}
	}
	start := strings.Index(js, "// WATCH_GESTURE_BEGIN")
	end := strings.Index(js, "// WATCH_GESTURE_END")
	if start < 0 || end <= start {
		t.Fatal("gesture marker block missing from app.js")
	}
	block := js[start:end]
	for _, banned := range []string{"scrollIntoView", "behavior: 'smooth'", "requestAnimationFrame"} {
		if strings.Contains(block, banned) {
			t.Fatalf("watch gesture block contains forced animation %q", banned)
		}
	}
	// Non-watch scrolling keeps its existing reduced-motion handling.
	_, css := getBody(t, env.app.URL+"/static/app.css", nil)
	if !strings.Contains(string(css), "@media (prefers-reduced-motion: reduce)") {
		t.Fatal("reduced-motion CSS rule missing")
	}
}
