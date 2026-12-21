package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestIOSRangePatterns drives the byte patterns iOS Safari actually sends against a cold
// (still filling) episode: a two-byte probe, the whole file as bytes=0-, a mid-file open
// range, a suffix range, and an unsatisfiable one.
func TestIOSRangePatterns(t *testing.T) {
	env := newMediaCacheEnv(t, 1<<20, true)
	total := int64(len(env.content))
	cases := []struct {
		name      string
		header    string
		status    int
		want      []byte
		contentAt string
	}{
		{"probe", "bytes=0-1", http.StatusPartialContent, env.content[:2], fmt.Sprintf("bytes 0-1/%d", total)},
		{"whole", "bytes=0-", http.StatusPartialContent, env.content, fmt.Sprintf("bytes 0-%d/%d", total-1, total)},
		{"mid-open", "bytes=65536-", http.StatusPartialContent, env.content[65536:], fmt.Sprintf("bytes 65536-%d/%d", total-1, total)},
		{"suffix", "bytes=-100", http.StatusPartialContent, env.content[total-100:], fmt.Sprintf("bytes %d-%d/%d", total-100, total-1, total)},
	}
	for i, tc := range cases {
		id := fmt.Sprintf("78100000000000000%02d", i)
		env.addMedia(id, "slow")
		resp, body := env.do(http.MethodGet, id, map[string]string{"Range": tc.header})
		if resp.StatusCode != tc.status {
			t.Fatalf("%s: status=%d, want %d", tc.name, resp.StatusCode, tc.status)
		}
		if !bytes.Equal(body, tc.want) {
			t.Fatalf("%s: body %d bytes, want %d", tc.name, len(body), len(tc.want))
		}
		if got := resp.Header.Get("Content-Range"); got != tc.contentAt {
			t.Fatalf("%s: Content-Range=%q, want %q", tc.name, got, tc.contentAt)
		}
		if got := resp.Header.Get("Accept-Ranges"); got != "bytes" {
			t.Fatalf("%s: Accept-Ranges=%q", tc.name, got)
		}
	}

	// Unsatisfiable: a 416 with the total, never a 200 or an empty 206.
	id := "7810000000000000099"
	env.addMedia(id, "slow")
	resp, _ := env.do(http.MethodGet, id, map[string]string{"Range": fmt.Sprintf("bytes=%d-", total)})
	if resp.StatusCode != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("unsatisfiable status=%d, want 416", resp.StatusCode)
	}
	if got, want := resp.Header.Get("Content-Range"), fmt.Sprintf("bytes */%d", total); got != want {
		t.Fatalf("unsatisfiable Content-Range=%q, want %q", got, want)
	}
}

// shortCold answers a range read with fewer bytes than it promised: the player must detect
// it, not silently serve a truncated episode as if it were complete.
type shortCold struct {
	*fakeCold
	deliver int64
}

func (s *shortCold) OpenRange(_ context.Context, key string, start, length int64) (io.ReadCloser, BlobMeta, bool, error) {
	b, ok := s.getObject(key)
	if !ok {
		return nil, BlobMeta{}, false, nil
	}
	n := int64(len(b)) - start
	if n <= 0 {
		return nil, BlobMeta{}, false, nil
	}
	if s.deliver >= 0 && s.deliver < n {
		n = s.deliver
	}
	return io.NopCloser(bytes.NewReader(b[start : start+n])), BlobMeta{Key: key, Size: int64(len(b)), ContentType: "video/mp4"}, true, nil
}

func TestColdServeVerifiesDeliveredLength(t *testing.T) {
	env := newMediaCacheEnv(t, 1<<20, true)
	cold := &shortCold{fakeCold: newFakeCold(), deliver: 10}
	payload := bytes.Repeat([]byte("x"), 4096)
	cold.putDirect("v:7820000000000000001", payload, "video/mp4")
	env.svc.mediaCache.EnableCold(cold)
	env.addMedia("7820000000000000001", "media")

	// A truncated body is a client-visible error, not a clean 206: read it raw, because
	// the helper would fail on the short Content-Length.
	req, _ := http.NewRequest(http.MethodGet, env.app.URL+"/s/v/7820000000000000001", nil)
	req.Header.Set("Range", "bytes=0-999")
	raw, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Body.Close()
	if raw.StatusCode != http.StatusPartialContent {
		t.Fatalf("status=%d, want 206", raw.StatusCode)
	}
	body, readErr := io.ReadAll(raw.Body)
	if len(body) != 10 || readErr == nil {
		t.Fatalf("body=%d bytes err=%v, want the 10 delivered bytes and a read error", len(body), readErr)
	}
	if got := env.svc.mediaCache.coldShort.Load(); got != 1 {
		t.Fatalf("coldShort=%d, want 1 (the short body must be detected)", got)
	}

	// Nothing readable at all: 502, not an empty 206.
	env2 := newMediaCacheEnv(t, 1<<20, true)
	cold2 := &shortCold{fakeCold: newFakeCold(), deliver: 0}
	cold2.putDirect("v:7820000000000000002", payload, "video/mp4")
	env2.svc.mediaCache.EnableCold(cold2)
	env2.addMedia("7820000000000000002", "media")
	resp2, _ := env2.do(http.MethodGet, "7820000000000000002", map[string]string{"Range": "bytes=0-999"})
	if resp2.StatusCode != http.StatusBadGateway {
		t.Fatalf("empty cold body status=%d, want 502", resp2.StatusCode)
	}
}

// TestS3OpenRangeChecksGatewayLies: a gateway that answers a mid-file Range with the whole
// object as 200 must still deliver exactly the requested window.
func TestS3OpenRangeChecksGatewayLies(t *testing.T) {
	payload := bytes.Repeat([]byte("0123456789"), 1000) // 10,000 bytes
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			w.WriteHeader(http.StatusOK)
			return
		}
		// Deliberately ignore Range and answer 200 with everything.
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}))
	defer srv.Close()
	st, err := NewS3Store(S3Config{Endpoint: srv.URL, Bucket: "toklib", Region: "us-east-1", Prefix: "toklib/", AccessKey: "a", SecretKey: "b"}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rc, _, ok, err := st.OpenRange(context.Background(), "v:1", 100, 50)
	if err != nil || !ok {
		t.Fatalf("open range: ok=%v err=%v", ok, err)
	}
	defer rc.Close()
	got, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload[100:150]) {
		t.Fatalf("got %d bytes %q..., want bytes 100-149", len(got), got[:min(8, len(got))])
	}
}

// TestFillCancelledWithNoReader: a fill nobody reads is cancelled after the idle window and
// its temp file is aborted.
func TestFillCancelledWithNoReader(t *testing.T) {
	old := idleFillCancel
	idleFillCancel = 300 * time.Millisecond
	defer func() { idleFillCancel = old }()

	dir := t.TempDir()
	store, err := NewLocalDiskStore(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	cache := NewMediaCache(store, time.Minute, 2)
	defer cache.Close()
	release := make(chan struct{})
	defer close(release)
	var fetchCtx context.Context
	fill, ok := cache.beginFill("7811000000000000001", "v:7811000000000000001", func(ctx context.Context) (*http.Response, error) {
		fetchCtx = ctx
		// A real response body fails its read when the request context ends; this one
		// does the same so the test measures the cancellation, not the fake.
		body := io.NopCloser(io.MultiReader(strings.NewReader("partial"), readerFunc(func(p []byte) (int, error) {
			select {
			case <-fetchCtx.Done():
				return 0, fetchCtx.Err()
			case <-release:
				return 0, io.EOF
			case <-time.After(20 * time.Millisecond):
				return 0, nil
			}
		})))
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"video/mp4"}}, ContentLength: 100, Body: body}, nil
	})
	if !ok {
		t.Fatal("fill did not start")
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		fill.mu.Lock()
		done, err := fill.done, fill.err
		fill.mu.Unlock()
		if done {
			if err == nil {
				t.Fatal("fill finished successfully with no reader; it should have been cancelled")
			}
			entries, _ := os.ReadDir(dir)
			for _, e := range entries {
				if strings.HasPrefix(e.Name(), ".tmp-") {
					t.Fatalf("cancelled fill left its temp file %s behind", e.Name())
				}
			}
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("fill was not cancelled after the idle window")
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

// TestEvictionSkipsPinnedBlob: an open blob is never unlinked under its reader.
func TestEvictionSkipsPinnedBlob(t *testing.T) {
	store, err := NewLocalDiskStore(t.TempDir(), 2500)
	if err != nil {
		t.Fatal(err)
	}
	put := func(key string) {
		w, err := store.Create(key)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(bytes.Repeat([]byte("a"), 1000)); err != nil {
			t.Fatal(err)
		}
		if err := w.Commit("video/mp4"); err != nil {
			t.Fatal(err)
		}
	}
	put("v:pinned")
	f, _, ok, err := store.Open("v:pinned")
	if err != nil || !ok {
		t.Fatalf("open pinned: ok=%v err=%v", ok, err)
	}
	put("v:b")
	put("v:c") // over capacity, evicts the oldest unpinned
	if _, ok, _ := store.Stat("v:pinned"); !ok {
		t.Fatal("pinned blob was evicted while open")
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	put("v:d")
	if _, ok, _ := store.Stat("v:pinned"); ok {
		t.Fatal("unpinned blob was not evicted after Close")
	}
}

// TestMinFreeFloorEvicts: the cache gives space back when the volume drops under the floor.
func TestMinFreeFloorEvicts(t *testing.T) {
	store, err := NewLocalDiskStore(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	w, err := store.Create("v:a")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write(bytes.Repeat([]byte("a"), 1000))
	if err := w.Commit("video/mp4"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := store.Stat("v:a"); !ok {
		t.Fatal("blob missing before the floor was set")
	}
	// A floor above any real free space: the next commit must evict what it can.
	store.SetMinFreeBytes(1 << 62)
	w2, err := store.Create("v:b")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w2.Write(bytes.Repeat([]byte("b"), 1000))
	if err := w2.Commit("video/mp4"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := store.Stat("v:a"); ok {
		t.Fatal("old blob survived a commit under the free-space floor")
	}
	if _, ok, _ := store.Stat("v:b"); !ok {
		t.Fatal("the blob just committed must not be evicted")
	}
}

// guard against an unused import when the file is trimmed later.
var _ = sync.Mutex{}
var _ = filepath.Join
