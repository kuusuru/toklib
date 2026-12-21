package main

import (
	"os/exec"
	"strings"
	"testing"
)

func TestInstallCaptureNodeBehavior(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not available for install capture synthetic test")
	}
	out, err := exec.Command("node", "install_node_test.js").CombinedOutput()
	if err != nil {
		t.Fatalf("install capture synthetic test failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "install capture synthetic tests passed") {
		t.Fatalf("install capture output unexpected:\n%s", out)
	}
}

// The Chrome install offer must be captured before the deferred app scripts run,
// and Android must always have a manual path when Chrome never offers one.
func TestInstallCaptureServedEarly(t *testing.T) {
	env := newStage2TestEnv(t, "active")

	resp, body := getBody(t, env.app.URL+"/static/install.js", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("/static/install.js status=%d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "text/javascript") {
		t.Fatalf("install.js content-type = %q", ct)
	}
	js := string(body)
	for _, want := range []string{`beforeinstallprompt`, `ev.preventDefault()`, `window.TokLibInstall`, `appinstalled`} {
		if !strings.Contains(js, want) {
			t.Fatalf("install.js missing %q", want)
		}
	}

	// The head loads it synchronously, before the deferred hub and app bundles.
	resp, page := getBody(t, env.app.URL+"/", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("/ status=%d", resp.StatusCode)
	}
	html := string(page)
	installAt := strings.Index(html, `src="/static/install.js`)
	hubAt := strings.Index(html, `/static/hub/hub.js`)
	appAt := strings.Index(html, `src="/static/app.js`)
	if installAt < 0 || hubAt < 0 || appAt < 0 || !(installAt < hubAt && installAt < appAt) {
		t.Fatalf("install.js must load before hub.js and app.js (install=%d hub=%d app=%d)", installAt, hubAt, appAt)
	}

	// The manifest keeps the installable shape Chrome checks.
	resp, manifest := getBody(t, env.app.URL+"/manifest.webmanifest", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("manifest status=%d", resp.StatusCode)
	}
	for _, want := range []string{`"id": "/"`, `"start_url": "/"`, `"display": "standalone"`, `192x192`, `512x512`} {
		if !strings.Contains(string(manifest), want) {
			t.Fatalf("manifest missing %q", want)
		}
	}
}
