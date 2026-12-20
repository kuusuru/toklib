package main

import (
	"strings"
	"testing"
)

// TestPublicSurfacesHaveNoTikTok: viewers never see TikTok named as their login or
// viewing origin (Mikaeel's standing product rule). Admin views and backend comments are
// exempt, so app.js is checked for the player strings a viewer reads, not the admin copy.
func TestPublicSurfacesHaveNoTikTok(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	putDrama(t, env.st, Drama{ID: "7719000000000020001", Title: "Copy Drama", Themes: []DramaTag{{Name: "Copy Genre"}}}, "theme:1", 0)
	// The hub payload first, while no watch page has recorded a play yet, so the
	// no-play fallback source is checked too.
	_, home := env.get(t, "/api/home")
	if !strings.Contains(home, `"trending_source":"views"`) || strings.Contains(strings.ToLower(home), "tiktok") {
		t.Fatalf("/api/home trending source is not the plain views fallback")
	}
	html := []string{"/", "/discover", "/mylist", "/signin", "/trending", "/genre/copy-genre", "/drama/7719000000000020001", "/watch/" + fakeVideoID, "/resolve"}
	for _, path := range html {
		status, body := env.get(t, path)
		if status != 200 {
			t.Fatalf("%s status=%d", path, status)
		}
		if strings.Contains(strings.ToLower(body), "tiktok") {
			t.Fatalf("public page %s mentions TikTok", path)
		}
	}
	// Public data surfaces: the hub payload, the account state and the manifest.
	for _, path := range []string{"/api/home", "/api/session", "/manifest.webmanifest"} {
		_, body := env.get(t, path)
		if strings.Contains(strings.ToLower(body), "tiktok") {
			t.Fatalf("public data %s mentions TikTok", path)
		}
	}
	// The compiled hub bundle is what the browser runs.
	hub, err := webFS.ReadFile("web/hub/hub.js")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(string(hub)), "tiktok") {
		t.Fatal("built hub.js mentions TikTok")
	}
	// Viewer-facing player copy in app.js. The admin sign-in copy is exempt.
	app, err := webFS.ReadFile("web/app.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{"Unavailable on TikTok", "TikTok is not serving", "TikTok did not return the rest"} {
		if strings.Contains(string(app), banned) {
			t.Fatalf("app.js still shows viewers %q", banned)
		}
	}
}

// TestHTMLAndServiceWorkerEdgeCacheHeaders: Cloudflare must never edge-cache an HTML shell
// or the service worker, so a deploy cannot leave a stale bundle in front of viewers.
func TestHTMLAndServiceWorkerEdgeCacheHeaders(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	putDrama(t, env.st, Drama{ID: "7719000000000020002", Title: "Header Drama", Themes: []DramaTag{{Name: "Header Genre"}}}, "theme:1", 0)
	for _, path := range []string{"/", "/discover", "/mylist", "/signin", "/trending", "/genre/header-genre", "/drama/7719000000000020002", "/admin", "/admin/login"} {
		resp, _ := getBody(t, env.app.URL+path, nil)
		if got := resp.Header.Get("Cloudflare-CDN-Cache-Control"); got != "no-store" {
			t.Fatalf("%s Cloudflare-CDN-Cache-Control = %q, want no-store", path, got)
		}
	}
	for _, path := range []string{"/", "/sw.js"} {
		resp, _ := getBody(t, env.app.URL+path, nil)
		if got := resp.Header.Get("Cache-Control"); got != "no-cache" {
			t.Fatalf("%s Cache-Control = %q, want no-cache", path, got)
		}
		if got := resp.Header.Get("Cloudflare-CDN-Cache-Control"); got != "no-store" {
			t.Fatalf("%s Cloudflare-CDN-Cache-Control = %q, want no-store", path, got)
		}
	}
}
