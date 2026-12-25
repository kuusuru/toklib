package main

import (
	"os/exec"
	"strings"
	"testing"
)

func TestPlaybackSettingsNodeBehavior(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not available for playback settings synthetic test")
	}
	out, err := exec.Command("node", "playback_settings_node_test.js").CombinedOutput()
	if err != nil {
		t.Fatalf("playback settings synthetic test failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "playback settings synthetic tests passed") {
		t.Fatalf("unexpected output:\n%s", out)
	}
}

func TestWatchRendersPlaybackSettingsTrigger(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	env.signInMedia(t)
	status, html := env.get(t, "/watch/"+fakeEpisodeID(1))
	if status != 200 {
		t.Fatalf("/watch status=%d", status)
	}
	for _, want := range []string{
		`id="watchSettingsBtn"`,
		`aria-label="Playback settings"`,
		`aria-controls="playbackSettingsSheet"`,
		assetURL("playback-settings.js"),
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("/watch missing %q", want)
		}
	}
	for _, unwanted := range []string{"Subtitles", "Captions"} {
		if strings.Contains(html, unwanted) {
			t.Fatalf("/watch must not render fake %q control", unwanted)
		}
	}
	resp, js := getBody(t, env.app.URL+assetURL("playback-settings.js"), nil)
	if resp.StatusCode != 200 {
		t.Fatalf("playback-settings.js status=%d", resp.StatusCode)
	}
	for _, want := range []string{`role', 'dialog'`, `aria-modal', 'true'`, `'Escape'`, `'Tab'`, `Autoplay next episode`, `Playback speed`, `Playback settings`} {
		if !strings.Contains(string(js), want) {
			t.Fatalf("playback-settings.js missing %q", want)
		}
	}
}
