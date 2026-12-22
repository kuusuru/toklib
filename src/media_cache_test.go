package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type mediaCacheEnv struct {
	t            *testing.T
	cfg          *Config
	cacheDir     string
	upstream     *httptest.Server
	content      []byte
	calls        *atomic.Int64
	st           *Store
	up           *Upstream
	svc          *Service
	app          *httptest.Server
	srv          *Server
	mediaCookie  *http.Cookie
	mediaProfile int64
}

func newMediaCacheEnv(t *testing.T, capacity int64, enable bool) *mediaCacheEnv {
	t.Helper()
	content := bytes.Repeat([]byte("0123456789abcdef"), 8192) // 128 KiB
	var calls atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch {
		case strings.Contains(r.URL.Path, "/slow/"):
			w.Header().Set("Content-Type", "video/mp4")
			w.Header().Set("Content-Length", strconv.Itoa(len(content)))
			fl, _ := w.(http.Flusher)
			for i := 0; i < len(content); i += 2048 {
				end := min(i+2048, len(content))
				_, _ = w.Write(content[i:end])
				if fl != nil {
					fl.Flush()
				}
				time.Sleep(8 * time.Millisecond)
			}
		case strings.Contains(r.URL.Path, "/broken/"):
			w.Header().Set("Content-Type", "video/mp4")
			w.Header().Set("Content-Length", "10000")
			_, _ = w.Write(bytes.Repeat([]byte("B"), 1000))
		case strings.Contains(r.URL.Path, "/denied/"):
			http.Error(w, "denied", http.StatusForbidden)
		default:
			w.Header().Set("Content-Type", "video/mp4")
			http.ServeContent(w, r, "video.mp4", time.Time{}, bytes.NewReader(content))
		}
	}))
	dataDir := t.TempDir()
	cacheDir := filepath.Join(dataDir, "media-cache")
	cfg := &Config{
		Addr: "127.0.0.1:0", DataDir: dataDir,
		MediaCache: enable, MediaCacheDir: cacheDir, MediaCacheBytes: capacity,
		MediaCacheFills: 4, MediaCacheFillTimeout: 30 * time.Second,
		MetadataTTL: time.Minute, RequestTimeout: 5 * time.Second,
		MaxUpstreamConcurrency: 2, UpstreamMinInterval: 0, MaxBodyBytes: 8 << 20,
	}
	st, err := OpenStore(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	up, err := NewUpstream(cfg)
	if err != nil {
		t.Fatal(err)
	}
	up.mobileBase, up.webBase = upstream.URL, upstream.URL
	svc := NewService(cfg, up, st)
	srv, err := NewServer(cfg, svc, st)
	if err != nil {
		t.Fatal(err)
	}
	app := httptest.NewServer(srv.Handler())
	env := &mediaCacheEnv{t: t, cfg: cfg, cacheDir: cacheDir, upstream: upstream, content: content, calls: &calls, st: st, up: up, svc: svc, app: app, srv: srv}
	t.Cleanup(func() {
		app.Close()
		_ = svc.Close()
		_ = st.Close()
		upstream.Close()
	})
	return env
}

func (e *mediaCacheEnv) addMedia(id, kind string) {
	e.t.Helper()
	if err := e.st.MediaPut(ProxyStream{Key: "v:" + id, URL: e.upstream.URL + "/" + kind + "/" + id + ".mp4", Kind: "video", ContentType: "video/mp4"}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *mediaCacheEnv) signedRequest(method, id string, hdr map[string]string) *http.Request {
	e.t.Helper()
	if e.mediaCookie == nil {
		e.mediaCookie, e.mediaProfile = newMediaSession(e.t, e.st, "cache")
	}
	req, err := http.NewRequest(method, e.app.URL+signMediaPath(e.srv, id, e.mediaProfile), nil)
	if err != nil {
		e.t.Fatal(err)
	}
	req.AddCookie(e.mediaCookie)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	return req
}

func (e *mediaCacheEnv) do(method, id string, hdr map[string]string) (*http.Response, []byte) {
	e.t.Helper()
	req := e.signedRequest(method, id, hdr)
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatal(err)
	}
	return resp, body
}

func (e *mediaCacheEnv) waitCached(id string) {
	e.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok, _ := e.svc.mediaCache.Store().Stat("v:" + id); ok {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	e.t.Fatalf("cache entry for %s was not committed", id)
}

func (e *mediaCacheEnv) waitFillFailed() {
	e.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if e.svc.mediaCache.fillFails.Load() > 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	e.t.Fatalf("fill failure was not recorded")
}

func (e *mediaCacheEnv) cacheFileKinds() (bins, temps int) {
	entries, _ := os.ReadDir(e.cacheDir)
	for _, ent := range entries {
		switch {
		case strings.HasPrefix(ent.Name(), ".tmp-"):
			temps++
		case strings.HasSuffix(ent.Name(), ".bin"):
			bins++
		}
	}
	return bins, temps
}

func TestMediaCacheRangeSeekingFromCommittedFile(t *testing.T) {
	env := newMediaCacheEnv(t, 1<<20, true)
	id := "7800000000000000001"
	env.addMedia(id, "media")
	total := int64(len(env.content))

	resp, body := env.do(http.MethodGet, id, map[string]string{"Range": "bytes=0-99"})
	if resp.StatusCode != http.StatusPartialContent || len(body) != 100 || !bytes.Equal(body, env.content[:100]) {
		t.Fatalf("first range status=%d len=%d", resp.StatusCode, len(body))
	}
	if got, want := resp.Header.Get("Content-Range"), fmt.Sprintf("bytes 0-99/%d", total); got != want {
		t.Fatalf("first Content-Range = %q, want %q", got, want)
	}
	if resp.Header.Get("Content-Type") != "video/mp4" || resp.Header.Get("Accept-Ranges") != "bytes" {
		t.Fatalf("first headers ct=%q ranges=%q", resp.Header.Get("Content-Type"), resp.Header.Get("Accept-Ranges"))
	}
	env.waitCached(id)
	if calls := env.calls.Load(); calls != 1 {
		t.Fatalf("upstream calls after fill = %d, want 1", calls)
	}

	// Full representation.
	resp, body = env.do(http.MethodGet, id, nil)
	if resp.StatusCode != http.StatusOK || int64(len(body)) != total || !bytes.Equal(body, env.content) || resp.Header.Get("Content-Length") != strconv.FormatInt(total, 10) {
		t.Fatalf("full GET status=%d len=%d cl=%q", resp.StatusCode, len(body), resp.Header.Get("Content-Length"))
	}
	// Middle range.
	resp, body = env.do(http.MethodGet, id, map[string]string{"Range": "bytes=1000-1099"})
	if resp.StatusCode != http.StatusPartialContent || !bytes.Equal(body, env.content[1000:1100]) || resp.Header.Get("Content-Range") != fmt.Sprintf("bytes 1000-1099/%d", total) {
		t.Fatalf("mid range status=%d cr=%q len=%d", resp.StatusCode, resp.Header.Get("Content-Range"), len(body))
	}
	// Open-ended range.
	resp, body = env.do(http.MethodGet, id, map[string]string{"Range": "bytes=1000-"})
	if resp.StatusCode != http.StatusPartialContent || int64(len(body)) != total-1000 || !bytes.Equal(body, env.content[1000:]) || resp.Header.Get("Content-Range") != fmt.Sprintf("bytes 1000-%d/%d", total-1, total) {
		t.Fatalf("open range status=%d cr=%q len=%d", resp.StatusCode, resp.Header.Get("Content-Range"), len(body))
	}
	// Suffix range.
	resp, body = env.do(http.MethodGet, id, map[string]string{"Range": "bytes=-100"})
	if resp.StatusCode != http.StatusPartialContent || !bytes.Equal(body, env.content[total-100:]) || resp.Header.Get("Content-Range") != fmt.Sprintf("bytes %d-%d/%d", total-100, total-1, total) {
		t.Fatalf("suffix range status=%d cr=%q len=%d", resp.StatusCode, resp.Header.Get("Content-Range"), len(body))
	}
	// End past EOF clamps to the last byte.
	resp, body = env.do(http.MethodGet, id, map[string]string{"Range": fmt.Sprintf("bytes=%d-%d", total-10, total+50)})
	if resp.StatusCode != http.StatusPartialContent || int64(len(body)) != 10 || !bytes.Equal(body, env.content[total-10:]) || resp.Header.Get("Content-Range") != fmt.Sprintf("bytes %d-%d/%d", total-10, total-1, total) {
		t.Fatalf("clamped range status=%d cr=%q len=%d", resp.StatusCode, resp.Header.Get("Content-Range"), len(body))
	}
	// Unsatisfiable start.
	resp, body = env.do(http.MethodGet, id, map[string]string{"Range": fmt.Sprintf("bytes=%d-", total)})
	if resp.StatusCode != http.StatusRequestedRangeNotSatisfiable || resp.Header.Get("Content-Range") != fmt.Sprintf("bytes */%d", total) {
		t.Fatalf("416 status=%d cr=%q len=%d", resp.StatusCode, resp.Header.Get("Content-Range"), len(body))
	}
	// HEAD keeps range headers but sends no body.
	resp, body = env.do(http.MethodHead, id, map[string]string{"Range": "bytes=0-99"})
	if resp.StatusCode != http.StatusPartialContent || len(body) != 0 || resp.Header.Get("Content-Length") != "100" || resp.Header.Get("Content-Range") != fmt.Sprintf("bytes 0-99/%d", total) {
		t.Fatalf("HEAD range status=%d len=%d cl=%q cr=%q", resp.StatusCode, len(body), resp.Header.Get("Content-Length"), resp.Header.Get("Content-Range"))
	}
	if calls := env.calls.Load(); calls != 1 {
		t.Fatalf("cached ranges made %d upstream calls, want 1 total", calls)
	}
}

// TestMediaCacheOpenRangeStreamsFromGrowingFill is the cold-start fix: a browser asks for
// the whole episode as bytes=0-, and the answer must start streaming from the growing fill
// instead of waiting until every byte is written. The /slow/ upstream needs ~512 ms for the
// file, so first bytes in well under that prove the request is not waiting for the end.
func TestMediaCacheOpenRangeStreamsFromGrowingFill(t *testing.T) {
	env := newMediaCacheEnv(t, 1<<20, true)
	id := "7800000000000000031"
	env.addMedia(id, "slow")
	t0 := time.Now()
	req := env.signedRequest(http.MethodGet, id, map[string]string{"Range": "bytes=0-"})
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	// A satisfiable Range always gets 206, bytes=0- included: iOS decides it may scrub
	// by the status, and a 200 makes it treat the answer as a non-seekable stream.
	if resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("open range status=%d, want 206", resp.StatusCode)
	}
	if resp.ContentLength != int64(len(env.content)) {
		t.Fatalf("open range Content-Length=%d, want %d", resp.ContentLength, len(env.content))
	}
	if got, want := resp.Header.Get("Content-Range"), fmt.Sprintf("bytes 0-%d/%d", len(env.content)-1, len(env.content)); got != want {
		t.Fatalf("open range Content-Range=%q, want %q", got, want)
	}
	if got := resp.Header.Get("Accept-Ranges"); got != "bytes" {
		t.Fatalf("open range Accept-Ranges=%q", got)
	}
	first := make([]byte, 4096)
	if _, err := io.ReadFull(resp.Body, first); err != nil {
		t.Fatal(err)
	}
	if ms := time.Since(t0).Milliseconds(); ms >= 250 {
		t.Fatalf("first 4096 bytes took %d ms; open range still waits for the whole fill (~512 ms)", ms)
	}
	rest, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(append(first, rest...), env.content) {
		t.Fatal("streamed open-range body differs from the source")
	}
}

// TestMediaCacheOpenRangeFromOffset: bytes=X- answers 206 with the right Content-Range and
// streams the tail byte-identically.
func TestMediaCacheOpenRangeFromOffset(t *testing.T) {
	env := newMediaCacheEnv(t, 1<<20, true)
	id := "7800000000000000032"
	env.addMedia(id, "media")
	const start = 65536
	total := int64(len(env.content))
	resp, body := env.do(http.MethodGet, id, map[string]string{"Range": fmt.Sprintf("bytes=%d-", start)})
	if resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("status=%d, want 206", resp.StatusCode)
	}
	if got, want := resp.Header.Get("Content-Range"), fmt.Sprintf("bytes %d-%d/%d", start, total-1, total); got != want {
		t.Fatalf("Content-Range=%q, want %q", got, want)
	}
	if got, want := resp.Header.Get("Content-Length"), strconv.FormatInt(total-start, 10); got != want {
		t.Fatalf("Content-Length=%q, want %q", got, want)
	}
	if !bytes.Equal(body, env.content[start:]) {
		t.Fatal("open range from offset is not byte-identical")
	}
}

func TestMediaCacheSingleFlightServesGrowingFile(t *testing.T) {
	env := newMediaCacheEnv(t, 1<<20, true)
	id := "7800000000000000002"
	env.addMedia(id, "slow")
	type result struct {
		start, end int
		status     int
		body       []byte
	}
	ranges := [][2]int{{0, 1023}, {4096, 5119}, {8192, 9215}}
	out := make(chan result, len(ranges))
	var wg sync.WaitGroup
	for _, rg := range ranges {
		wg.Add(1)
		go func(start, end int) {
			defer wg.Done()
			resp, body := env.do(http.MethodGet, id, map[string]string{"Range": fmt.Sprintf("bytes=%d-%d", start, end)})
			out <- result{start: start, end: end, status: resp.StatusCode, body: body}
		}(rg[0], rg[1])
	}
	wg.Wait()
	close(out)
	for res := range out {
		if res.status != http.StatusPartialContent || !bytes.Equal(res.body, env.content[res.start:res.end+1]) {
			t.Fatalf("range %d-%d status=%d len=%d", res.start, res.end, res.status, len(res.body))
		}
	}
	if calls := env.calls.Load(); calls != 1 {
		t.Fatalf("concurrent ranges made %d upstream calls, want 1", calls)
	}
	env.waitCached(id)
}

func TestMediaCacheFailedFillLeavesNoBlobOrTemp(t *testing.T) {
	env := newMediaCacheEnv(t, 1<<20, true)
	id := "7800000000000000003"
	env.addMedia(id, "broken")
	// The upstream is deliberately truncated, so the client response itself may end early;
	// what matters is that no partial blob is published and the next request retries upstream.
	req := env.signedRequest(http.MethodGet, id, map[string]string{"Range": "bytes=0-99"})
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent && resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("broken fill status = %d", resp.StatusCode)
	}
	env.waitFillFailed()
	if bins, temps := env.cacheFileKinds(); bins != 0 || temps != 0 {
		t.Fatalf("failed fill left files: bins=%d temps=%d", bins, temps)
	}
	before := env.calls.Load()
	req2 := env.signedRequest(http.MethodGet, id, map[string]string{"Range": "bytes=0-99"})
	resp2, err := (&http.Client{Timeout: 30 * time.Second}).Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(resp2.Body)
	resp2.Body.Close()
	if env.calls.Load() == before {
		t.Fatal("failed fill was treated as cached; upstream was not retried")
	}
	if _, ok, _ := env.svc.mediaCache.Store().Stat("v:" + id); ok {
		t.Fatal("failed fill produced a visible cache entry")
	}
}

func TestMediaCachePaidVideoRejectedBeforeCacheOrUpstream(t *testing.T) {
	env := newMediaCacheEnv(t, 1<<20, true)
	id := "7800000000000000004"
	env.addMedia(id, "media")
	if err := env.st.CachePut("video:"+id, Video{ID: id, Paid: true}, time.Minute); err != nil {
		t.Fatal(err)
	}
	resp, _ := env.do(http.MethodGet, id, map[string]string{"Range": "bytes=0-99"})
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("paid media status = %d, want 404", resp.StatusCode)
	}
	if calls := env.calls.Load(); calls != 0 {
		t.Fatalf("paid media made %d upstream calls, want 0", calls)
	}
	if bins, temps := env.cacheFileKinds(); bins != 0 || temps != 0 {
		t.Fatalf("paid media left cache files: bins=%d temps=%d", bins, temps)
	}
	// Even a pre-existing cache blob is never served for a paid id.
	if w, err := env.svc.mediaCache.Store().Create("v:" + id); err == nil {
		_, _ = w.Write([]byte("paid-bytes"))
		_ = w.Commit("video/mp4")
	}
	resp, body := env.do(http.MethodGet, id, nil)
	if resp.StatusCode != http.StatusNotFound || bytes.Contains(body, []byte("paid-bytes")) {
		t.Fatalf("paid cached media served: status=%d body=%q", resp.StatusCode, body)
	}
}

func TestMediaCacheDisabledKeepsExistingProxyBehavior(t *testing.T) {
	env := newMediaCacheEnv(t, 1<<20, false)
	id := "7800000000000000005"
	env.addMedia(id, "media")
	resp, body := env.do(http.MethodGet, id, map[string]string{"Range": "bytes=0-99"})
	if resp.StatusCode != http.StatusPartialContent || len(body) != 100 || !bytes.Equal(body, env.content[:100]) {
		t.Fatalf("disabled cache range status=%d len=%d", resp.StatusCode, len(body))
	}
	if calls := env.calls.Load(); calls != 1 {
		t.Fatalf("disabled cache upstream calls = %d", calls)
	}
	if _, err := os.Stat(env.cacheDir); !os.IsNotExist(err) {
		t.Fatalf("disabled cache created %s: %v", env.cacheDir, err)
	}
}

func TestMediaCacheStatsAndManualPurge(t *testing.T) {
	env := newMediaCacheEnv(t, 1<<20, true)
	id := "7800000000000000006"
	env.addMedia(id, "media")
	env.do(http.MethodGet, id, map[string]string{"Range": "bytes=0-99"})
	env.waitCached(id)
	total := int64(len(env.content))

	getStats := func() map[string]any {
		r, err := http.Get(env.app.URL + "/api/cache/stats")
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		var out struct {
			OK    bool           `json:"ok"`
			Cache map[string]any `json:"cache"`
		}
		if err := json.NewDecoder(r.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		if !out.OK || out.Cache["enabled"] != true {
			t.Fatalf("stats = %+v", out)
		}
		return out.Cache
	}
	stats := getStats()
	if stats["entries"].(float64) != 1 || int64(stats["used_bytes"].(float64)) != total || int64(stats["capacity_bytes"].(float64)) != 1<<20 {
		t.Fatalf("cache stats = %+v", stats)
	}
	if stats["fills"].(float64) < 1 || stats["first_watch_count"].(float64) < 1 {
		t.Fatalf("cache metrics = %+v", stats)
	}

	// Confirm is required; a bare purge must not delete anything.
	req, _ := http.NewRequest(http.MethodPost, env.app.URL+"/api/cache/purge", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusBadRequest {
		t.Fatalf("unconfirmed purge status = %d", r.StatusCode)
	}
	if bins, _ := env.cacheFileKinds(); bins != 1 {
		t.Fatalf("unconfirmed purge removed files: bins=%d", bins)
	}

	req, _ = http.NewRequest(http.MethodPost, env.app.URL+"/api/cache/purge", strings.NewReader(`{"confirm":true}`))
	req.Header.Set("Content-Type", "application/json")
	r, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var purged struct {
		OK      bool           `json:"ok"`
		Removed int            `json:"removed"`
		Cache   map[string]any `json:"cache"`
	}
	_ = json.NewDecoder(r.Body).Decode(&purged)
	r.Body.Close()
	if r.StatusCode != http.StatusOK || !purged.OK || purged.Removed != 1 {
		t.Fatalf("purge = %d %+v", r.StatusCode, purged)
	}
	stats = getStats()
	if stats["entries"].(float64) != 0 || stats["used_bytes"].(float64) != 0 {
		t.Fatalf("stats after purge = %+v", stats)
	}
}

func fakeMediaResponse(body []byte) *http.Response {
	return &http.Response{
		StatusCode:    http.StatusOK,
		Status:        "200 OK",
		Header:        http.Header{"Content-Type": {"video/mp4"}, "Content-Length": {strconv.Itoa(len(body))}},
		Body:          io.NopCloser(bytes.NewReader(body)),
		ContentLength: int64(len(body)),
	}
}

func TestMediaCacheSurvivesRestartWithoutUpstream(t *testing.T) {
	dir := t.TempDir()
	payload := bytes.Repeat([]byte("restart-media"), 4096)
	id := "7800000000000000007"

	store1, err := NewLocalDiskStore(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	cache1 := NewMediaCache(store1, time.Minute, 2)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://local/s/v/"+id, nil)
	if !cache1.Serve(rec, req, id, func(context.Context) (*http.Response, error) { return fakeMediaResponse(payload), nil }) {
		t.Fatal("first serve from upstream failed")
	}
	if !bytes.Equal(rec.Body.Bytes(), payload) {
		t.Fatal("first serve body mismatch")
	}
	if err := cache1.Close(); err != nil {
		t.Fatal(err)
	}

	store2, err := NewLocalDiskStore(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	cache2 := NewMediaCache(store2, time.Minute, 2)
	defer cache2.Close()
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "http://local/s/v/"+id, nil)
	served := cache2.Serve(rec2, req2, id, func(context.Context) (*http.Response, error) {
		t.Fatal("upstream called after restart; cache was not used")
		return nil, nil
	})
	if !served || !bytes.Equal(rec2.Body.Bytes(), payload) {
		t.Fatalf("restart serve = %v len=%d", served, rec2.Body.Len())
	}
}

type fakeCold struct {
	mu        sync.Mutex
	objs      map[string][]byte
	ct        map[string]string
	gets      int
	puts      int
	statFails int // transient HEAD failures before a Stat can succeed
}

func newFakeCold() *fakeCold {
	return &fakeCold{objs: map[string][]byte{}, ct: map[string]string{}}
}

func (f *fakeCold) putDirect(key string, b []byte, ct string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.objs[key] = append([]byte(nil), b...)
	f.ct[key] = ct
}

func (f *fakeCold) getObject(key string) ([]byte, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.objs[key]
	return append([]byte(nil), b...), ok
}

func (f *fakeCold) getCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.gets
}

func (f *fakeCold) putCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.puts
}

func (f *fakeCold) Stat(_ context.Context, key string) (BlobMeta, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.statFails > 0 {
		f.statFails--
		return BlobMeta{}, false, fmt.Errorf("transient cold HEAD failure")
	}
	b, ok := f.objs[key]
	if !ok {
		return BlobMeta{}, false, nil
	}
	return BlobMeta{Key: key, Size: int64(len(b)), ContentType: f.ct[key], LastUsed: time.Now()}, true, nil
}

func (f *fakeCold) OpenRange(_ context.Context, key string, start, length int64) (io.ReadCloser, BlobMeta, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.objs[key]
	if !ok {
		return nil, BlobMeta{}, false, nil
	}
	f.gets++
	if start < 0 || start >= int64(len(b)) {
		return nil, BlobMeta{}, false, nil
	}
	end := int64(len(b)) - 1
	if length > 0 && start+length-1 < end {
		end = start + length - 1
	}
	return io.NopCloser(bytes.NewReader(b[start : end+1])), BlobMeta{Key: key, Size: int64(len(b)), ContentType: f.ct[key]}, true, nil
}

func (f *fakeCold) PutObject(_ context.Context, key string, body io.ReadSeeker, size int64, ct string) error {
	b, err := io.ReadAll(body)
	if err != nil {
		return err
	}
	if int64(len(b)) != size {
		return fmt.Errorf("size mismatch %d != %d", len(b), size)
	}
	f.putDirect(key, b, ct)
	f.mu.Lock()
	f.puts++
	f.mu.Unlock()
	return nil
}

func (f *fakeCold) Remove(key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.objs, key)
	return nil
}

func (e *mediaCacheEnv) waitLocalBlob(id string) {
	e.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok, _ := e.svc.mediaCache.Store().Stat("v:" + id); ok {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	e.t.Fatal("local promotion did not finish")
}

func waitColdObject(t *testing.T, cold *fakeCold, key string, want []byte) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if got, ok := cold.getObject(key); ok {
			if !bytes.Equal(got, want) {
				t.Fatalf("cold object differs: got %d bytes want %d", len(got), len(want))
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("cold upload did not finish")
}

func TestMediaCacheColdTierServesRangeAndPromotes(t *testing.T) {
	env := newMediaCacheEnv(t, 1<<20, true)
	id := "7800000000000000008"
	env.addMedia(id, "media")
	cold := newFakeCold()
	cold.putDirect("v:"+id, env.content, "video/mp4")
	env.svc.mediaCache.EnableCold(cold)
	resp, body := env.do(http.MethodGet, id, map[string]string{"Range": "bytes=0-99"})
	if resp.StatusCode != http.StatusPartialContent || !bytes.Equal(body, env.content[:100]) {
		t.Fatalf("cold range status=%d len=%d", resp.StatusCode, len(body))
	}
	if resp.Header.Get("Content-Range") != fmt.Sprintf("bytes 0-99/%d", len(env.content)) {
		t.Fatalf("cold Content-Range = %q", resp.Header.Get("Content-Range"))
	}
	if cold.getCount() == 0 {
		t.Fatal("cold tier was not read")
	}
	env.waitLocalBlob(id)
	gets := cold.getCount()
	resp, body = env.do(http.MethodGet, id, map[string]string{"Range": "bytes=1000-1099"})
	if resp.StatusCode != http.StatusPartialContent || !bytes.Equal(body, env.content[1000:1100]) {
		t.Fatalf("promoted range status=%d len=%d", resp.StatusCode, len(body))
	}
	if cold.getCount() != gets {
		t.Fatal("promoted object was read from cold again instead of local")
	}
	stats := env.svc.mediaCache.Stats()
	if stats["cold_hits"].(int64) < 1 || stats["promotes_ok"].(int64) < 1 {
		t.Fatalf("cold metrics = %+v", stats)
	}
}

func TestMediaCacheUploadsCommittedFillToColdTier(t *testing.T) {
	env := newMediaCacheEnv(t, 1<<20, true)
	id := "7800000000000000009"
	env.addMedia(id, "media")
	cold := newFakeCold()
	env.svc.mediaCache.EnableCold(cold)
	env.do(http.MethodGet, id, map[string]string{"Range": "bytes=0-99"})
	waitColdObject(t, cold, "v:"+id, env.content)
	if cold.putCount() < 1 {
		t.Fatal("upload not counted")
	}
}

func TestMediaCachePaidNeverTouchesColdTier(t *testing.T) {
	env := newMediaCacheEnv(t, 1<<20, true)
	id := "7800000000000000010"
	env.addMedia(id, "media")
	if err := env.st.CachePut("video:"+id, Video{ID: id, Paid: true}, time.Minute); err != nil {
		t.Fatal(err)
	}
	cold := newFakeCold()
	cold.putDirect("v:"+id, env.content, "video/mp4")
	env.svc.mediaCache.EnableCold(cold)
	resp, _ := env.do(http.MethodGet, id, map[string]string{"Range": "bytes=0-99"})
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("paid status = %d", resp.StatusCode)
	}
	if cold.getCount() != 0 {
		t.Fatal("paid id was read from the cold tier")
	}
}

// TestMediaDeniedRetriesColdTierOnce is the member's guard: the upstream URL is denied, the
// first cold HEAD fails transiently, and the post-denial retry must still serve the episode
// from the Telegram tier instead of showing a dead player.
func TestMediaDeniedRetriesColdTierOnce(t *testing.T) {
	env := newMediaCacheEnv(t, 1<<20, true)
	id := "7800000000000000011"
	if err := env.st.MediaPut(ProxyStream{Key: "v:" + id, URL: env.upstream.URL + "/denied/" + id + ".mp4", Kind: "video", ContentType: "video/mp4"}); err != nil {
		t.Fatal(err)
	}
	cold := newFakeCold()
	cold.putDirect("v:"+id, env.content, "video/mp4")
	cold.statFails = 1 // the pre-fetch cold check misses; only the retry can find the object
	env.svc.mediaCache.EnableCold(cold)
	resp, body := env.do(http.MethodGet, id, map[string]string{"Range": "bytes=0-99"})
	if resp.StatusCode != http.StatusPartialContent || !bytes.Equal(body, env.content[:100]) {
		t.Fatalf("cold fallback status=%d len=%d", resp.StatusCode, len(body))
	}
	if cold.getCount() == 0 {
		t.Fatal("cold tier was not read on the retry")
	}
}

// TestMediaUnavailableSignalsPlayer: when the upstream denies and no repair can produce a
// playable URL, the answer says unavailable (the player shows the panel, not a dead video).
func TestMediaUnavailableSignalsPlayer(t *testing.T) {
	oldWait, oldTimeout := mediaRefreshWait, mediaRefreshTimeout
	mediaRefreshWait, mediaRefreshTimeout = 100*time.Millisecond, 200*time.Millisecond
	t.Cleanup(func() { mediaRefreshWait, mediaRefreshTimeout = oldWait, oldTimeout })
	env := newMediaCacheEnv(t, 1<<20, true)
	id := "7800000000000000012"
	if err := env.st.MediaPut(ProxyStream{Key: "v:" + id, URL: env.upstream.URL + "/denied/" + id + ".mp4", Kind: "video", ContentType: "video/mp4"}); err != nil {
		t.Fatal(err)
	}
	resp, _ := env.do(http.MethodGet, id, map[string]string{"Range": "bytes=0-99"})
	if resp.StatusCode != http.StatusNotFound || resp.Header.Get("X-Toklib-Media") != "unavailable" {
		t.Fatalf("status=%d header=%q", resp.StatusCode, resp.Header.Get("X-Toklib-Media"))
	}
	if resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("unavailable cache-control = %q", resp.Header.Get("Cache-Control"))
	}
}
