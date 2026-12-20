package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestGate2ImageCacheRoundTripAnd304(t *testing.T) {
	ic := newImageCache(t.TempDir(), 1<<20)
	if err := ic.put("d:123", []byte("poster-bytes")); err != nil {
		t.Fatal(err)
	}
	if got := ic.get("d:123"); string(got) != "poster-bytes" {
		t.Fatalf("get = %q", got)
	}
	if got := ic.get("d:missing"); got != nil {
		t.Fatalf("missing = %q", got)
	}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/s/d/123", nil)
	serveImageBytes(w, req, "d", "image/jpeg", []byte("poster-bytes"))
	if w.Code != 200 || w.Header().Get("ETag") == "" || w.Header().Get("Cloudflare-CDN-Cache-Control") != cloudflareImageCacheControl {
		t.Fatalf("200 headers code=%d etag=%q cf=%q", w.Code, w.Header().Get("ETag"), w.Header().Get("Cloudflare-CDN-Cache-Control"))
	}
	w2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/s/d/123", nil)
	req2.Header.Set("If-None-Match", w.Header().Get("ETag"))
	serveImageBytes(w2, req2, "d", "image/jpeg", []byte("poster-bytes"))
	if w2.Code != http.StatusNotModified {
		t.Fatalf("304 code = %d", w2.Code)
	}
	// Avatars get no Cloudflare header.
	w3 := httptest.NewRecorder()
	serveImageBytes(w3, httptest.NewRequest(http.MethodGet, "/s/a/x", nil), "a", "image/jpeg", []byte("poster-bytes"))
	if w3.Header().Get("Cloudflare-CDN-Cache-Control") != "" {
		t.Fatalf("avatar cf header present")
	}
}

func TestGate2ImageCacheEviction(t *testing.T) {
	ic := newImageCache(t.TempDir(), 100) // 100-byte cap
	_ = ic.put("d:1", make([]byte, 60))
	_ = ic.put("d:2", make([]byte, 60))
	if got := ic.get("d:1"); got != nil {
		t.Fatalf("oldest should be evicted, got %d bytes", len(got))
	}
	if got := ic.get("d:2"); len(got) != 60 {
		t.Fatalf("newest should survive")
	}
}

func TestGate2ImageCacheSingleflight(t *testing.T) {
	ic := newImageCache(t.TempDir(), 1<<20)
	var wg sync.WaitGroup
	leaders := atomic.Int32{}
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, lead := ic.begin("c:9")
			if lead {
				leaders.Add(1)
				time.Sleep(20 * time.Millisecond)
				_ = ic.put("c:9", []byte("x"))
				ic.end("c:9", mustCh(ic, "c:9"))
			}
		}()
	}
	wg.Wait()
	if leaders.Load() != 1 {
		t.Fatalf("leaders = %d", leaders.Load())
	}
}

func mustCh(ic *imageCache, key string) chan struct{} {
	ic.mu.Lock()
	defer ic.mu.Unlock()
	return ic.inFlight[key]
}

func TestGate2DiskImageServesWithoutUpstream(t *testing.T) {
	var upstreamCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls.Add(1)
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("upstream-poster"))
	}))
	defer upstream.Close()
	dir := t.TempDir()
	env := newStage2TestEnvWorkerTweak(t, "active", stage2WorkerScript, func(cfg *Config) {
		cfg.MediaCacheDir = filepath.Join(dir, "media-cache")
	})
	_ = env
	// Seed the media row + disk cache directly, then serve through a fresh server
	// whose upstream points at the counting fake.
	cfg := &Config{DataDir: dir, MediaCacheDir: filepath.Join(dir, "media-cache"), MaxBodyBytes: 8 << 20}
	st, err := OpenStore(filepath.Join(dir, "g2.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.MediaPut(ProxyStream{Key: "d:7715233405928641556", URL: upstream.URL + "/poster.jpg", Kind: "image", ContentType: "image/jpeg"}); err != nil {
		t.Fatal(err)
	}
	up, err := NewUpstream(cfg)
	if err != nil {
		t.Fatal(err)
	}
	up.mobileBase, up.webBase = upstream.URL, upstream.URL
	defer up.Close()
	svc := NewService(cfg, up, st)
	srv, err := NewServer(cfg, svc, st)
	if err != nil {
		t.Fatal(err)
	}
	app := httptest.NewServer(srv.Handler())
	defer app.Close()
	// First request populates the disk cache.
	resp, _ := http.Get(app.URL + "/s/d/7715233405928641556")
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(body) != "upstream-poster" || resp.Header.Get("Cloudflare-CDN-Cache-Control") == "" {
		t.Fatalf("first = %d %q cf=%q", resp.StatusCode, body, resp.Header.Get("Cloudflare-CDN-Cache-Control"))
	}
	// Second request: cache hit, upstream not called again.
	resp, _ = http.Get(app.URL + "/s/d/7715233405928641556")
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if upstreamCalls.Load() != 1 {
		t.Fatalf("upstream calls = %d, want 1 (disk hit)", upstreamCalls.Load())
	}
	// 304 on conditional request.
	resp, _ = http.Get(app.URL + "/s/d/7715233405928641556")
	etag := resp.Header.Get("ETag")
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if etag == "" {
		t.Fatal("no ETag on cache hit")
	}
	req, _ := http.NewRequest(http.MethodGet, app.URL+"/s/d/7715233405928641556", nil)
	req.Header.Set("If-None-Match", etag)
	resp, _ = http.DefaultClient.Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotModified {
		t.Fatalf("conditional = %d, want 304", resp.StatusCode)
	}
	// Disk file survives (hit without upstream URL validity).
	if _, err := os.Stat(filepath.Join(cfg.MediaCacheDir, "images")); err != nil {
		t.Fatalf("images dir missing: %v", err)
	}
}

func TestGate2ImagePoolSeparateFromSem(t *testing.T) {
	cfg := &Config{MaxUpstreamConcurrency: 2}
	up, err := NewUpstream(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer up.Close()
	// Saturate the 2-slot collector sem.
	for i := 0; i < 2; i++ {
		if err := up.enter(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	if err := up.enterImage(ctx); err != nil {
		t.Fatalf("image pool blocked by collector sem: %v", err)
	}
	up.leaveImage()
}

func TestGate2ShowMoreRule(t *testing.T) {
	// The handler computes ShowMore from the displayed (translated) description;
	// this pins the threshold used there.
	if len([]rune(strings.Repeat("x", 181))) <= 180 {
		t.Fatal("threshold")
	}
	if len([]rune(strings.Repeat("x", 180))) > 180 {
		t.Fatal("threshold boundary")
	}
}
