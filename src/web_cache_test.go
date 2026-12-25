package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
)

func TestServiceWorkerCacheVersionedAndFreshInstall(t *testing.T) {
	if !regexp.MustCompile(`^[0-9a-f]{12}$`).MatchString(shellVersion) {
		t.Fatalf("shellVersion = %q, want 12 hex chars", shellVersion)
	}
	// The hash changes when any embedded asset changes, including sw.js logic.
	base := fstest.MapFS{
		"web/app.css":              &fstest.MapFile{Data: []byte("body{}")},
		"web/app.js":               &fstest.MapFile{Data: []byte("console.log(1)")},
		"web/sw.js":                &fstest.MapFile{Data: []byte("const CACHE = 'toklib-shell-v5-__SW_VERSION__';")},
		"web/pages.html.tmpl":      &fstest.MapFile{Data: []byte("<html></html>")},
		"web/icons/icon-192.png":   &fstest.MapFile{Data: []byte("png")},
		"web/manifest.webmanifest": &fstest.MapFile{Data: []byte("{}")},
	}
	v1 := computeShellVersion(base)
	changedCSS := fstest.MapFS{}
	for k, v := range base {
		changedCSS[k] = &fstest.MapFile{Data: append([]byte(nil), v.Data...)}
	}
	changedCSS["web/app.css"].Data = []byte("body{color:red}")
	if v2 := computeShellVersion(changedCSS); v2 == v1 {
		t.Fatalf("cache version did not change after CSS content changed: %q", v2)
	}
	changedSW := fstest.MapFS{}
	for k, v := range base {
		changedSW[k] = &fstest.MapFile{Data: append([]byte(nil), v.Data...)}
	}
	changedSW["web/sw.js"].Data = []byte("const CACHE = 'toklib-shell-v5-__SW_VERSION__';\nself.addEventListener('install', () => {});")
	if v3 := computeShellVersion(changedSW); v3 == v1 {
		t.Fatalf("cache version did not change after sw.js content changed: %q", v3)
	}

	env := newTestEnv(t, "")
	resp, body := getBody(t, env.app.URL+"/sw.js", nil)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Service-Worker-Allowed") != "/" || resp.Header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("/sw.js status=%d allowed=%q cache=%q", resp.StatusCode, resp.Header.Get("Service-Worker-Allowed"), resp.Header.Get("Cache-Control"))
	}
	sw := string(body)
	wantCache := "const CACHE = 'toklib-shell-v5-" + shellVersion + "';"
	if !strings.Contains(sw, wantCache) {
		t.Fatalf("sw.js missing content-derived cache name %q", wantCache)
	}
	if strings.Contains(sw, swVersionPlaceholder) {
		t.Fatal("served sw.js still contains version placeholder")
	}
	for _, want := range []string{
		"cache: 'reload'", "cache: 'no-cache'", "self.skipWaiting()", "self.clients.claim()",
		"url.pathname.startsWith('/s/')", "url.pathname.startsWith('/api/')",
	} {
		if !strings.Contains(sw, want) {
			t.Fatalf("sw.js missing %q", want)
		}
	}
	if strings.Contains(sw, "c.addAll(SHELL)") || strings.Contains(sw, "caches.match(req).then((hit) => hit || fetch(req))") {
		t.Fatal("sw.js still installs or serves the old cache-first shell")
	}
	// The offline fallback must keep the versioned query string: ignoreSearch would serve a
	// stale hub bundle under a newer ?v=.
	if strings.Contains(sw, "ignoreSearch") {
		t.Fatal("sw.js still ignores version query strings")
	}
	sum := sha256.Sum256(body)
	wantETag := `"` + hex.EncodeToString(sum[:]) + `"`
	if resp.Header.Get("ETag") != wantETag {
		t.Fatalf("sw.js ETag = %q, want %q", resp.Header.Get("ETag"), wantETag)
	}
}

func TestStaticAssetsNoCacheETagAndVersionedHTML(t *testing.T) {
	env := newTestEnv(t, "")
	for _, name := range []string{"app.css", "app.js"} {
		resp, body := getBody(t, env.app.URL+"/static/"+name, nil)
		if resp.StatusCode != http.StatusOK || resp.Header.Get("Cache-Control") != "no-cache" {
			t.Fatalf("%s status=%d cache=%q", name, resp.StatusCode, resp.Header.Get("Cache-Control"))
		}
		etag := resp.Header.Get("ETag")
		if !regexp.MustCompile(`^"[0-9a-f]{64}"$`).MatchString(etag) {
			t.Fatalf("%s ETag = %q", name, etag)
		}
		vresp, vbody := getBody(t, env.app.URL+assetURL(name), nil)
		if vresp.StatusCode != http.StatusOK || vresp.Header.Get("Cache-Control") != "public, max-age=31536000, immutable" || vresp.Header.Get("ETag") != etag || !bytes.Equal(body, vbody) {
			t.Fatalf("%s versioned URL status=%d cache=%q etag=%q bodyMatch=%v", name, vresp.StatusCode, vresp.Header.Get("Cache-Control"), vresp.Header.Get("ETag"), bytes.Equal(body, vbody))
		}
		bad, _ := getBody(t, env.app.URL+"/static/"+name+"?v=stale", nil)
		if bad.Header.Get("Cache-Control") != "no-cache" {
			t.Fatalf("%s stale ?v= must stay no-cache, got %q", name, bad.Header.Get("Cache-Control"))
		}
		resp304, body304 := getBody(t, env.app.URL+"/static/"+name, map[string]string{"If-None-Match": etag})
		if resp304.StatusCode != http.StatusNotModified || len(body304) != 0 || resp304.Header.Get("Cache-Control") != "no-cache" || resp304.Header.Get("ETag") != etag {
			t.Fatalf("%s conditional GET status=%d len=%d cache=%q", name, resp304.StatusCode, len(body304), resp304.Header.Get("Cache-Control"))
		}
		weak304, _ := getBody(t, env.app.URL+"/static/"+name, map[string]string{"If-None-Match": `"other", W/` + etag})
		if weak304.StatusCode != http.StatusNotModified {
			t.Fatalf("%s weak/data-list ETag status=%d, want 304", name, weak304.StatusCode)
		}
	}

	_, htmlBytes := getBody(t, env.app.URL+"/discover", nil)
	html := string(htmlBytes)
	if !strings.Contains(html, `href="`+assetURL("app.css")+`"`) || !strings.Contains(html, `src="`+assetURL("app.js")+`"`) {
		t.Fatalf("discover HTML missing versioned asset links %q / %q", assetURL("app.css"), assetURL("app.js"))
	}
	for _, stale := range []string{`href="/static/app.css"`, `src="/static/app.js"`} {
		if strings.Contains(html, stale) {
			t.Fatalf("discover HTML still references unversioned asset %q", stale)
		}
	}
}

func TestDiscoverCardsArePlainAnchorsWithoutOverlay(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	env.signInProfile(t)
	status, html := env.get(t, "/discover")
	if status != 200 {
		t.Fatalf("/discover status=%d", status)
	}
	cardRe := regexp.MustCompile(`<a class="dramacard" href="(/drama/[0-9]+)">`)
	matches := cardRe.FindAllStringSubmatch(html, -1)
	if len(matches) < 2 {
		t.Fatalf("discover plain drama anchors = %d, want >=2", len(matches))
	}
	for _, m := range matches {
		if !regexp.MustCompile(`^/drama/[0-9]+$`).MatchString(m[1]) {
			t.Fatalf("discover card href = %q", m[1])
		}
	}
	if strings.Contains(html, "javascript:") || strings.Contains(html, "onclick=") {
		t.Fatal("discover cards unexpectedly depend on inline JS")
	}
	for _, overlay := range []string{`id="drawer"`, `class="drawer"`, `class="sheetbackdrop"`, `id="episodeBackdrop"`, `id="endCard"`} {
		if strings.Contains(html, overlay) {
			t.Fatalf("discover markup contains overlay %q", overlay)
		}
	}

	_, css := env.get(t, "/static/app.css")
	cardRule := regexp.MustCompile(`(?s)\.dramacard\s*\{[^}]*\}`).FindString(css)
	if cardRule == "" || strings.Contains(cardRule, "pointer-events: none") || strings.Contains(cardRule, "pointer-events:none") {
		t.Fatalf("unexpected .dramacard CSS rule: %q", cardRule)
	}
	if !strings.Contains(css, ".discwrap { position: relative; z-index: 1;") {
		t.Fatal("discover content wrapper layering guard missing")
	}
}
