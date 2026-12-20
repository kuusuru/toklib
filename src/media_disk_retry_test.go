package main

import (
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A stale poster URL (404) or expired signed URL (403) must heal on the first
// hit: serveDiskImage re-resolves the row and retries once, instead of the
// old async-only path that left the first view blank. Non-healable answers
// (500, non-image 200) still pass through untouched.
func TestGate2DiskImageRefreshesStaleAndDeniedOnFirstHit(t *testing.T) {
	coverBytes, _ := base64.StdEncoding.DecodeString(stage2CoverB64)
	var coverHits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/cover/"):
			coverHits.Add(1)
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(coverBytes)
		case strings.HasPrefix(r.URL.Path, "/stale/"):
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("media not found"))
		case strings.HasPrefix(r.URL.Path, "/denied/"):
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte("Access Denied"))
		case strings.HasPrefix(r.URL.Path, "/err/"):
			w.Header().Set("Content-Type", "image/jpeg")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("boom"))
		case strings.HasPrefix(r.URL.Path, "/html/"):
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("<html>login-gated</html>"))
		default:
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	defer upstream.Close()
	t.Setenv("FAKE_MEDIA_BASE", upstream.URL)

	dir := t.TempDir()
	profile := filepath.Join(dir, "profile")
	if err := os.MkdirAll(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "collect.js"), []byte(stage2WorkerScript), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "login-state.json"), []byte(`{"state":"active"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &Config{
		DataDir: dir, ProfileDir: profile,
		CollectorPath: filepath.Join(dir, "collect.js"), CollectorNode: "node", CollectorWorker: true,
		MaxFeedItems: 10, ProfilePages: 3, CollectTimeout: 5 * time.Second,
		MetadataTTL: time.Minute, FeedTTL: time.Minute, RequestTimeout: 5 * time.Second,
		MaxBodyBytes: 8 << 20, MaxUpstreamConcurrency: 2, UpstreamMinInterval: 0,
		MediaCacheDir: filepath.Join(dir, "media-cache"),
	}
	st, err := OpenStore(filepath.Join(dir, "retry.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	up, err := NewUpstream(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer up.Close()
	up.mobileBase, up.webBase = upstream.URL, upstream.URL
	svc := NewService(cfg, up, st)
	srv, err := NewServer(cfg, svc, st)
	if err != nil {
		t.Fatal(err)
	}
	app := httptest.NewServer(srv.Handler())
	defer app.Close()

	get := func(path string) (int, string) {
		resp, err := http.Get(app.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	seed := func(id, urlPath string) {
		if err := st.MediaPut(ProxyStream{Key: "d:" + id, URL: upstream.URL + urlPath, Kind: "image", ContentType: "image/jpeg"}); err != nil {
			t.Fatal(err)
		}
	}

	// 404: stale stored URL must re-resolve and serve the fresh cover on hit 1.
	const mainID = "7715233405928641556"
	seed(mainID, "/stale/"+mainID)
	if status, body := get("/s/d/" + mainID); status != http.StatusOK || body != string(coverBytes) {
		t.Fatalf("404 first hit = %d %q, want 200 fresh cover", status, body)
	}
	if coverHits.Load() != 1 {
		t.Fatalf("cover hits after 404 heal = %d, want 1", coverHits.Load())
	}
	if status, _ := get("/s/d/" + mainID); status != http.StatusOK {
		t.Fatalf("second hit = %d", status)
	}
	if coverHits.Load() != 1 {
		t.Fatalf("cover hits after disk hit = %d, want 1 (disk cache)", coverHits.Load())
	}

	// 403: expired signed URL heals on hit 1, not hit 2.
	const deniedID = "7720000000000000001"
	seed(deniedID, "/denied/"+deniedID)
	if status, body := get("/s/d/" + deniedID); status != http.StatusOK || body != string(coverBytes) {
		t.Fatalf("403 first hit = %d %q, want 200 fresh cover", status, body)
	}

	// 500 and non-image 200 pass through, no refresh, no cache.
	const errID = "7720000000000000002"
	seed(errID, "/err/"+errID)
	if status, body := get("/s/d/" + errID); status != http.StatusInternalServerError || body != "boom" {
		t.Fatalf("500 pass-through = %d %q", status, body)
	}
	const htmlID = "7720000000000000003"
	seed(htmlID, "/html/"+htmlID)
	if status, body := get("/s/d/" + htmlID); status != http.StatusOK || body != "<html>login-gated</html>" {
		t.Fatalf("non-image pass-through = %d %q", status, body)
	}
}

// The last 5 live posters: refresh returns the SAME cover URL but a live
// session cookie. The old retry only fired on URL change, so it never retried
// and stayed 404 on hit 1 and hit 2. Now the refreshed row (same URL, new
// cookie) is retried once, so hit 1 serves the fresh cover.
func TestGate2DiskImageSameURLNewCookieRetries(t *testing.T) {
	coverBytes, _ := base64.StdEncoding.DecodeString(stage2CoverB64)
	var coverHits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/cover/") {
			coverHits.Add(1)
			if !strings.Contains(r.Header.Get("Cookie"), "fake-session-id-value-123456") {
				w.Header().Set("Content-Type", "text/plain")
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte("media not found"))
				return
			}
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(coverBytes)
			return
		}
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer upstream.Close()
	t.Setenv("FAKE_MEDIA_BASE", upstream.URL)

	dir := t.TempDir()
	profile := filepath.Join(dir, "profile")
	if err := os.MkdirAll(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "collect.js"), []byte(stage2WorkerScript), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "login-state.json"), []byte(`{"state":"active"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &Config{
		DataDir: dir, ProfileDir: profile,
		CollectorPath: filepath.Join(dir, "collect.js"), CollectorNode: "node", CollectorWorker: true,
		MaxFeedItems: 10, ProfilePages: 3, CollectTimeout: 5 * time.Second,
		MetadataTTL: time.Minute, FeedTTL: time.Minute, RequestTimeout: 5 * time.Second,
		MaxBodyBytes: 8 << 20, MaxUpstreamConcurrency: 2, UpstreamMinInterval: 0,
		MediaCacheDir: filepath.Join(dir, "media-cache"),
	}
	st, err := OpenStore(filepath.Join(dir, "retry.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	up, err := NewUpstream(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer up.Close()
	up.mobileBase, up.webBase = upstream.URL, upstream.URL
	svc := NewService(cfg, up, st)
	srv, err := NewServer(cfg, svc, st)
	if err != nil {
		t.Fatal(err)
	}
	app := httptest.NewServer(srv.Handler())
	defer app.Close()

	const mainID = "7715233405928641556"
	// Stale row: same URL the refresh will return, but an expired cookie.
	if err := st.MediaPut(ProxyStream{Key: "d:" + mainID, URL: upstream.URL + "/cover/" + mainID + ".jpg", Cookie: "sessionid=stale", Kind: "image", ContentType: "image/jpeg"}); err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(app.URL + "/s/d/" + mainID)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != string(coverBytes) {
		t.Fatalf("same-URL/new-cookie first hit = %d %q, want 200 fresh cover", resp.StatusCode, body)
	}
	// One stale 404 fetch + one refreshed 200 fetch, then disk cache.
	if coverHits.Load() != 2 {
		t.Fatalf("cover hits = %d, want 2 (stale + refreshed retry)", coverHits.Load())
	}
	resp, err = http.Get(app.URL + "/s/d/" + mainID)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || coverHits.Load() != 2 {
		t.Fatalf("second hit = %d, cover hits %d, want 200 and disk hit", resp.StatusCode, coverHits.Load())
	}
}

// The last 5 live posters: the d: cover row itself is dead (detail refresh
// returns the same dead URL), but the first episode's cover (/s/c/) loads.
// serveDiskImage must fall back to the episode cover on first hit and cache
// it under the d: key, instead of passing the 404 through.
func TestGate2DiskImageEpisodeCoverFallback(t *testing.T) {
	coverBytes, _ := base64.StdEncoding.DecodeString(stage2CoverB64)
	var epCoverHits, directHits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/cover/7715280724953156885.jpg"):
			epCoverHits.Add(1)
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(coverBytes)
		case strings.HasPrefix(r.URL.Path, "/dead/"):
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("media not found"))
		case strings.HasPrefix(r.URL.Path, "/cover/"):
			// The drama cover row (and its refresh) stays dead.
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("media not found"))
		case strings.HasPrefix(r.URL.Path, "/direct/"):
			directHits.Add(1)
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(coverBytes)
		default:
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	defer upstream.Close()
	t.Setenv("FAKE_MEDIA_BASE", upstream.URL)

	dir := t.TempDir()
	profile := filepath.Join(dir, "profile")
	if err := os.MkdirAll(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "collect.js"), []byte(stage2WorkerScript), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "login-state.json"), []byte(`{"state":"active"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &Config{
		DataDir: dir, ProfileDir: profile,
		CollectorPath: filepath.Join(dir, "collect.js"), CollectorNode: "node", CollectorWorker: true,
		MaxFeedItems: 10, ProfilePages: 3, CollectTimeout: 5 * time.Second,
		MetadataTTL: time.Minute, FeedTTL: time.Minute, RequestTimeout: 5 * time.Second,
		MaxBodyBytes: 8 << 20, MaxUpstreamConcurrency: 2, UpstreamMinInterval: 0,
		MediaCacheDir: filepath.Join(dir, "media-cache"),
	}
	st, err := OpenStore(filepath.Join(dir, "fallback.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	up, err := NewUpstream(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer up.Close()
	up.mobileBase, up.webBase = upstream.URL, upstream.URL
	svc := NewService(cfg, up, st)
	srv, err := NewServer(cfg, svc, st)
	if err != nil {
		t.Fatal(err)
	}
	app := httptest.NewServer(srv.Handler())
	defer app.Close()

	const mainID = "7715233405928641556"
	if err := st.MediaPut(ProxyStream{Key: "d:" + mainID, URL: upstream.URL + "/dead/" + mainID, Kind: "image", ContentType: "image/jpeg"}); err != nil {
		t.Fatal(err)
	}
	get := func(path string) (int, []byte) {
		resp, err := http.Get(app.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, b
	}
	// First hit: d: 404s, refresh returns the same dead URL, episode cover heals it.
	if status, body := get("/s/d/" + mainID); status != http.StatusOK || string(body) != string(coverBytes) {
		t.Fatalf("fallback first hit = %d %q, want 200 episode cover", status, body)
	}
	if epCoverHits.Load() != 1 {
		t.Fatalf("episode cover hits = %d, want 1", epCoverHits.Load())
	}
	// Second hit is a disk hit under the d: key.
	if status, _ := get("/s/d/" + mainID); status != http.StatusOK || epCoverHits.Load() != 1 {
		t.Fatalf("second hit = %d, episode cover hits %d, want 200 and disk hit", status, epCoverHits.Load())
	}
	// No fallback when the d: row already serves 200.
	const directID = "7720000000000000001"
	if err := st.MediaPut(ProxyStream{Key: "d:" + directID, URL: upstream.URL + "/direct/" + directID, Kind: "image", ContentType: "image/jpeg"}); err != nil {
		t.Fatal(err)
	}
	if status, body := get("/s/d/" + directID); status != http.StatusOK || string(body) != string(coverBytes) || directHits.Load() != 1 {
		t.Fatalf("direct 200 = %d %q, direct hits %d", status, body, directHits.Load())
	}
}
