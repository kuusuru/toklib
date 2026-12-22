package main

import (
	"strings"
	"testing"
)

// Firefox's controls-less UA widget paints a native PiP toggle at the video's right edge. The
// player keeps PiP available (disablepictureinpicture would remove it entirely, proven with
// requestPictureInPicture -> InvalidStateError in Firefox 157), so it isolates the rail above
// any native chrome instead. The rail floats over the video (Mikaeel 18 Dec: the old
// padding-right rail lane pushed the video off-centre with a black bar), so the video fills
// and centres the full stage.
func TestWatchPlayerFirefoxPiPToggleIsolation(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	env.signInMedia(t)
	status, html := env.get(t, "/watch/"+fakeEpisodeID(1))
	if status != 200 {
		t.Fatalf("/watch status=%d", status)
	}
	if !strings.Contains(html, `controlslist="nopictureinpicture"`) {
		t.Fatal("watch video is missing controlslist=nopictureinpicture")
	}
	if strings.Contains(html, "disablepictureinpicture") {
		t.Fatal("watch video disables PiP entirely; the context-menu PiP must stay available")
	}

	_, css := env.get(t, "/static/app.css")
	for _, want := range []string{
		".watchstage { position: absolute; inset: 0; z-index: 1; display: flex; align-items: center; justify-content: center; background: #000; }",
		".watchrail { position: absolute; right: .6rem; top: 50%; transform: translateY(-50%); z-index: 24; isolation: isolate;",
		"pointer-events: none; }",
		".watchrail .railbtn, .watchrail button, .watchrail a { pointer-events: auto; }",
		".watchstage.playing .playcircle { opacity: 0; pointer-events: none; }",
		".pauseflash {",
		".railico svg {",
		".wctl svg {",
		".watchadvance {",
		"white-space: nowrap;",
		"bottom: calc(7rem + env(safe-area-inset-bottom, 0px))",
		".watchadvance.fade { opacity: 0; }",
		".watchroot.uihidden .watchrail, .watchroot.uihidden .watchbottom { opacity: 0; pointer-events: none; }",
	} {
		if !strings.Contains(css, want) {
			t.Fatalf("watch CSS missing %q", want)
		}
	}
	if strings.Contains(css, "padding-right: 4.35rem") {
		t.Fatal("watch stage still reserves the rail lane; the video must fill and centre the full stage")
	}
	if !strings.Contains(css, ".watchvideo { width: 100%; height: 100%; object-fit: contain; background: #000; transition: opacity .18s ease; }") {
		t.Fatal("watch video box rule changed unexpectedly")
	}
	// Monochrome inline SVG everywhere the old emoji glyphs used to paint blue in Firefox.
	for _, want := range []string{
		`id="watchPauseFlash" class="pauseflash"`,
		`<svg viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><polygon points="7 4 20 12 7 20 7 4"/></svg>`,
		`id="watchFullscreen" class="dockbtn dockbtn-icon"`,
		`id="watchContinuous" class="dockbtn dockbtn-icon on"`,
		`id="watchLikeBtn"`,
		// The glyph-only button must carry intrinsic size too, so it never renders as
		// an empty pill when a engine drops the CSS rule (Mikaeel's phone, 18 Dec).
		`<svg width="17" height="17" viewBox="0 0 24 24" fill="none"`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("watch HTML missing %q", want)
		}
	}
	for _, emoji := range []string{"⏮", "⏭", "⏸"} {
		if strings.Contains(html, emoji) {
			t.Fatalf("watch HTML still carries emoji glyph %q; rail and play controls must be inline SVG", emoji)
		}
	}
	// ep1 has no Prev anchor and its Next is the locked paid ep2 (no end-card bigplay):
	// play circle, pause flash and the rail Next glyph.
	if n := strings.Count(html, `<svg viewBox="0 0 24 24" fill="currentColor"`); n < 3 {
		t.Fatalf("watch HTML has %d inline SVG icons; want play circle, pause flash and rail next glyphs", n)
	}
	if !strings.Contains(html, `<polygon points="5.4 4.6 15 12 5.4 19.4"/>`) {
		t.Fatal("watch rail Next is not the inline SVG skip-forward icon")
	}
}

// Mikaeel 18 Dec: the speed ladder must reach 3x at the top while keeping the existing
// steps; the home feed keeps its ladder and the watch player gains 0.75x (brief 4.3).
func TestWatchSpeedLadderReaches3x(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	_, js := env.get(t, "/static/app.js")
	// The home feed controller moved to the page-scoped admin-feed.js (overhaul), so the
	// feed ladder is asserted there while the watch ladder stays in the shell app.js.
	_, feedJS := env.get(t, "/static/admin-feed.js")
	if n := strings.Count(feedJS, "const speeds = [1, 1.25, 1.5, 2, 3];"); n != 1 {
		t.Fatalf("admin-feed.js has %d feed speed ladders; want 1", n)
	}
	if n := strings.Count(js, "const speeds = [0.75, 1, 1.25, 1.5, 2, 3];"); n != 1 {
		t.Fatalf("app.js has %d watch speed ladders; want 1 starting at 0.75x and reaching 3x", n)
	}
	if !strings.Contains(js, "let speedIdx = 1, muted = false") {
		t.Fatal("watch player must start on 1x inside the extended ladder")
	}
}
