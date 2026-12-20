package main

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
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

// Round 2: cached drama rows have no first_episode_id, so the fallback must
// derive the first episode from the episode list (Videos[0]) instead of
// giving up. Detail returns firstEpisodeID:"" + a dead cover; episodes mode
// returns one episode whose cover loads.
func TestGate2DiskImageEpisodeDerivedFromList(t *testing.T) {
	coverBytes, _ := base64.StdEncoding.DecodeString(stage2CoverB64)
	var epCoverHits atomic.Int32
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
		default:
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	defer upstream.Close()
	t.Setenv("FAKE_MEDIA_BASE", upstream.URL)

	const workerScript = `'use strict';
const fs = require('fs');
const path = require('path');
const readline = require('readline');
const calls = path.join(__dirname, 'calls.log');
const mediaBase = process.env.FAKE_MEDIA_BASE || 'https://v16-webapp-prime.tiktok.com';
const dramaID = '7715233405928641556';
const epID = '7715280724953156885';
const cookie = [{ name: 'sessionid', value: 'fake-session-id-value-123456', domain: '.tiktok.com' }];
const epItem = () => ({
  id: epID, desc: 'Episode 1', createTime: 1797400000, isAd: false,
  author: { id: '9', uniqueId: 'skybridgetv_ca_01', nickname: 'Skybridge TV' },
  stats: { diggCount: 1, commentCount: 1, shareCount: 1, playCount: 1 },
  video: { duration: 273, width: 576, height: 1024, cover: mediaBase + '/cover/' + epID + '.jpg', playAddr: mediaBase + '/video/' + epID + '.mp4', downloadAddr: '', playable: true, bitrateInfo: [{ Bitrate: 1 }] },
  dramaInfo: { dramaID, dramaName: 'Fallback Drama', numVideos: 1, isLimitedFree: true, DramaVideoData: { EpisodeNumber: 1 } },
});
const drama = { id: dramaID, name: 'Fallback Drama', desc: 'desc', cover: mediaBase + '/dead/' + dramaID + '.jpg', authorUID: '9', authorHandle: 'skybridgetv_ca_01', authorNickname: 'Skybridge TV', authorAvatar: mediaBase + '/avatar.jpg', numVideos: 1, numWatched: '1', totalDuration: '1800', isLimitedFree: false, labelHot: false, labelNew: false, firstEpisodeID: '', themes: [] };
const rl = readline.createInterface({ input: process.stdin });
rl.on('line', (line) => {
  let r = {}; try { r = JSON.parse(line); } catch (e) { return; }
  const reply = (o) => { o.id = r.id; process.stdout.write(JSON.stringify(o) + '\n'); };
  fs.appendFileSync(calls, JSON.stringify({ mode: r.mode || r.cmd || '', arg: r.arg || '', useSession: !!r.useSession }) + '\n');
  if (r.mode === 'dramas' && r.useSession && r.op === 'detail' && String(r.arg) === dramaID) {
    return reply({ ok: true, kind: 'drama_detail', drama, cookies: cookie, user_agent: 'FakeUA/1.0' });
  }
  if (r.mode === 'episodes' && r.useSession && String(r.arg) === dramaID) {
    return reply({ ok: true, kind: 'episodes', items: [epItem()], drama_id: r.arg, total: 1, pages: 1, incomplete: false, warning: '', cookies: cookie, user_agent: 'FakeUA/1.0' });
  }
  if (r.mode === 'video' && r.useSession && String(r.arg) === epID) {
    return reply({ ok: true, kind: 'video', items: [epItem()], creator: { id: '9', uniqueId: 'skybridgetv_ca_01', nickname: 'Skybridge TV' }, playlist: '', cookies: cookie, user_agent: 'FakeUA/1.0', has_more: false });
  }
  return reply({ ok: false, error: 'unexpected command' });
});
`
	dir := t.TempDir()
	profile := filepath.Join(dir, "profile")
	if err := os.MkdirAll(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "collect.js"), []byte(workerScript), 0o600); err != nil {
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
	st, err := OpenStore(filepath.Join(dir, "derived.db"))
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

	const dramaID = "7715233405928641556"
	if err := st.MediaPut(ProxyStream{Key: "d:" + dramaID, URL: upstream.URL + "/dead/" + dramaID, Kind: "image", ContentType: "image/jpeg"}); err != nil {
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
	if status, body := get("/s/d/" + dramaID); status != http.StatusOK || string(body) != string(coverBytes) {
		t.Fatalf("derived first hit = %d %q, want 200 episode cover", status, body)
	}
	calls, _ := os.ReadFile(filepath.Join(dir, "calls.log"))
	if !strings.Contains(string(calls), `"mode":"episodes"`) {
		t.Fatalf("episodes mode not called: %s", calls)
	}
	if status, _ := get("/s/d/" + dramaID); status != http.StatusOK || epCoverHits.Load() != 1 {
		t.Fatalf("second hit = %d, episode cover hits %d, want 200 and disk hit", status, epCoverHits.Load())
	}
}

// Oversize posters (8.6-9.7MB, over the 8MiB generic cap) must compress to a
// permanent master instead of 404ing: first hit stores it, ?w=320 serves from
// it within budget, and once the upstream is dead the poster still serves.
func TestCompressPosterMasterPNG(t *testing.T) {
	// Upstream covers are PNG 2048x2730: compressPosterMaster must decode
	// PNG, not just JPEG, and emit a JPEG master <=1080 wide / <=250KB.
	img := image.NewRGBA(image.Rect(0, 0, 2000, 2600))
	seed := uint32(0x51ab3d9)
	next := func() uint32 { seed ^= seed << 13; seed ^= seed >> 17; seed ^= seed << 5; return seed }
	for y := range 2600 {
		for x := range 2000 {
			// Photo-like: gradient base with bounded noise, not white noise.
			img.SetRGBA(x, y, color.RGBA{R: uint8(80 + x%80 + int(next()%40)), G: uint8(90 + y%70 + int(next()%40)), B: uint8(100 + int(next()%40)), A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	out := compressPosterMaster(buf.Bytes())
	if len(out) > 250<<10 {
		t.Fatalf("PNG master = %d bytes, want <=250KB", len(out))
	}
	decoded, err := jpeg.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("PNG master does not decode as JPEG: %v", err)
	}
	if decoded.Bounds().Dx() > 1080 {
		t.Fatalf("PNG master width = %d, want <=1080", decoded.Bounds().Dx())
	}
}

func TestGate2DiskImagePosterMasterStore(t *testing.T) {
	// Synthetic noisy 4000x3000 JPEG, >8MiB at q95 (noise compresses poorly,
	// like a real photo poster).
	img := image.NewRGBA(image.Rect(0, 0, 4000, 3000))
	seed := uint32(0x9e3779b9)
	next := func() uint32 { seed ^= seed << 13; seed ^= seed >> 17; seed ^= seed << 5; return seed }
	for y := 0; y < 3000; y++ {
		for x := 0; x < 4000; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(next()), G: uint8(next()), B: uint8(next()), A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	big := buf.Bytes()
	if len(big) <= 8<<20 {
		t.Fatalf("synthetic poster = %d bytes, want >8MiB", len(big))
	}
	var upstreamHits atomic.Int32
	var dead atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		if dead.Load() {
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("media not found"))
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(big)
	}))
	defer upstream.Close()

	dir := t.TempDir()
	cfg := &Config{
		DataDir: dir, ProfileDir: filepath.Join(dir, "profile"),
		MaxBodyBytes: 8 << 20, RequestTimeout: 10 * time.Second,
		MediaCacheDir: filepath.Join(dir, "media-cache"),
	}
	st, err := OpenStore(filepath.Join(dir, "master.db"))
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

	const id = "7688212294971216916"
	if err := st.MediaPut(ProxyStream{Key: "d:" + id, URL: upstream.URL + "/cover/" + id + ".jpg", Kind: "image", ContentType: "image/jpeg"}); err != nil {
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
	// First hit: compresses and serves a small master, not the 9MB original.
	status, body := get("/s/d/" + id)
	if status != http.StatusOK {
		t.Fatalf("first hit = %d, want 200", status)
	}
	if len(body) > 250<<10 {
		t.Fatalf("first hit served %d bytes, want compressed <=250KB", len(body))
	}
	master, err := jpeg.Decode(bytes.NewReader(body))
	if err != nil || master.Bounds().Dx() > 1080 {
		t.Fatalf("first hit width = %v (err %v), want <=1080", master.Bounds(), err)
	}
	if stored := svc.posterStore.get("d:" + id); stored == nil || len(stored) > 250<<10 {
		t.Fatalf("stored master = %d bytes, want present and <=250KB", len(stored))
	}
	// ?w=320 within budget.
	if status, body := get("/s/d/" + id + "?w=320"); status != http.StatusOK || len(body) > 40<<10 {
		t.Fatalf("?w=320 = %d, %d bytes, want 200 and <=40KB", status, len(body))
	}
	// Upstream dies: poster still serves from the permanent store.
	hits := upstreamHits.Load()
	dead.Store(true)
	if status, body := get("/s/d/" + id); status != http.StatusOK || len(body) == 0 || upstreamHits.Load() != hits {
		t.Fatalf("dead upstream hit = %d, %d bytes, upstream hits %d -> %d, want 200 from store, no fetch", status, len(body), hits, upstreamHits.Load())
	}
}
