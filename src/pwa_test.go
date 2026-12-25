package main

import (
	"os/exec"
	"strings"
	"testing"
)

// The pure install/update/notify decisions in web/pwa.js are checked in a bare node
// sandbox: platform detection, install-offer visibility and cooldown, the iOS vs
// Android install mode, and the install-only notifications gate.
func TestPWADecisionsNodeBehavior(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not available for PWA decision synthetic test")
	}
	out, err := exec.Command("node", "pwa_node_test.js").CombinedOutput()
	if err != nil {
		t.Fatalf("PWA decision synthetic test failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "pwa decision synthetic tests passed") {
		t.Fatalf("PWA decision output unexpected:\n%s", out)
	}
}

// Every public page loads pwa.js after app.js, and the layer actually arrives with a
// JavaScript content type.
func TestPWAScriptServedOnPages(t *testing.T) {
	env := newStage2TestEnv(t, "active")

	resp, js := getBody(t, env.app.URL+"/static/"+assetURL("pwa.js")[len("/static/"):], nil)
	if resp.StatusCode != 200 {
		t.Fatalf("/static/pwa.js status=%d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "javascript") {
		t.Fatalf("pwa.js content-type = %q", ct)
	}
	body := string(js)
	for _, want := range []string{"TokLibPWA", "toklib:sw-activated", "beforeinstallprompt", "display-mode: standalone"} {
		if !strings.Contains(body, want) {
			t.Fatalf("pwa.js missing %q", want)
		}
	}

	for _, path := range []string{"/", "/discover"} {
		_, page := getBody(t, env.app.URL+path, nil)
		appAt := strings.Index(string(page), `src="/static/app.js`)
		pwaAt := strings.Index(string(page), `src="/static/pwa.js`)
		if appAt < 0 || pwaAt < 0 || pwaAt < appAt {
			t.Fatalf("%s must load pwa.js after app.js (app=%d pwa=%d)", path, appAt, pwaAt)
		}
	}
}

// The splash route serves the embedded launch images and refuses anything else.
func TestSplashRouteServesLaunchImagesAndRejectsTraversal(t *testing.T) {
	env := newStage2TestEnv(t, "active")

	for _, name := range []string{"splash-1170x2532-3x.png", "splash-1290x2796-3x.png", "splash-1284x2778-3x.png"} {
		resp, body := getBody(t, env.app.URL+"/splash/"+name, nil)
		if resp.StatusCode != 200 || len(body) == 0 {
			t.Fatalf("/splash/%s status=%d len=%d", name, resp.StatusCode, len(body))
		}
		if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "image/png") {
			t.Fatalf("/splash/%s content-type = %q", name, ct)
		}
		if resp.Header.Get("Cache-Control") == "" {
			t.Fatalf("/splash/%s has no cache header", name)
		}
	}
	for _, bad := range []string{"manifest.webmanifest", "splash-..%2F..%2Fweb.go", "not-a-splash.png", "splash-1x1.png"} {
		resp, _ := getBody(t, env.app.URL+"/splash/"+bad, nil)
		if resp.StatusCode != 404 {
			t.Fatalf("/splash/%s status=%d, want 404", bad, resp.StatusCode)
		}
	}
}

// The manifest declares both maskable sizes and the home index wires the iOS launch
// images plus the mask icon.
func TestManifestMaskableAndIOSLaunchImages(t *testing.T) {
	env := newStage2TestEnv(t, "active")

	_, manifest := getBody(t, env.app.URL+"/manifest.webmanifest", nil)
	m := string(manifest)
	for _, want := range []string{
		`/icons/icon-maskable-192.png`, `"sizes": "192x192"`,
		`/icons/icon-maskable-512.png`, `"purpose": "maskable"`,
		`"display_override"`, `"categories"`,
	} {
		if !strings.Contains(m, want) {
			t.Fatalf("manifest missing %q", want)
		}
	}

	_, home := getBody(t, env.app.URL+"/", nil)
	h := string(home)
	for _, want := range []string{
		`rel="apple-touch-startup-image"`,
		`/splash/splash-1170x2532-3x.png`,
		`/splash/splash-1290x2796-3x.png`,
	} {
		if !strings.Contains(h, want) {
			t.Fatalf("home page missing %q", want)
		}
	}

	// Every icon the manifest names must be served.
	for _, name := range []string{"icon-192.png", "icon-512.png", "icon-maskable-192.png", "icon-maskable-512.png", "apple-touch-icon.png"} {
		resp, body := getBody(t, env.app.URL+"/icons/"+name, nil)
		if resp.StatusCode != 200 || len(body) == 0 {
			t.Fatalf("/icons/%s status=%d len=%d", name, resp.StatusCode, len(body))
		}
	}
}

// The service worker announces its shell version on activate so pwa.js can offer a
// reload, and still carries the offline fallback.
func TestSWAnnouncesVersionAndKeepsOfflineFallback(t *testing.T) {
	env := newStage2TestEnv(t, "active")

	_, sw := getBody(t, env.app.URL+"/sw.js", nil)
	s := string(sw)
	for _, want := range []string{
		"toklib:sw-activated", "announceVersion", "function offlineNav", "You are offline",
		"self.clients.claim()", "self.skipWaiting()",
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("sw.js missing %q", want)
		}
	}
}

// The service worker and the manifest must both revalidate and stay out of the edge
// cache: a stale worker keeps serving the previous shell and a stale manifest keeps
// the old icons.
func TestSWAndManifestRevalidateAndBypassEdgeCache(t *testing.T) {
	env := newStage2TestEnv(t, "active")

	for _, path := range []string{"/sw.js", "/manifest.webmanifest"} {
		resp, body := getBody(t, env.app.URL+path, nil)
		if resp.StatusCode != 200 || len(body) == 0 {
			t.Fatalf("%s status=%d len=%d", path, resp.StatusCode, len(body))
		}
		if got := resp.Header.Get("Cache-Control"); got != "no-cache" {
			t.Fatalf("%s Cache-Control = %q, want no-cache", path, got)
		}
		if got := resp.Header.Get("Cloudflare-CDN-Cache-Control"); got != "no-store" {
			t.Fatalf("%s Cloudflare-CDN-Cache-Control = %q, want no-store", path, got)
		}
		if resp.Header.Get("ETag") == "" {
			t.Fatalf("%s has no ETag", path)
		}
	}
}
