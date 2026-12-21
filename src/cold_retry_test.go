package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// coldRetryEnv is the smallest real stack for the uploader: a real Store, a real Upstream
// pointed at a local media server, and a cold store (the fake Telegram bucket by default).
type coldRetryEnv struct {
	st   *Store
	pre  *dramaColdPrefetch
	blob ColdBlobStore
	base string
}

func newColdRetryEnv(t *testing.T, media http.HandlerFunc, cold ColdBlobStore) *coldRetryEnv {
	t.Helper()
	srv := httptest.NewServer(media)
	t.Cleanup(srv.Close)
	cfg := &Config{
		Addr: "127.0.0.1:0", DataDir: t.TempDir(),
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
	up.mobileBase, up.webBase = srv.URL, srv.URL
	svc := NewService(cfg, up, st)
	t.Cleanup(func() {
		_ = svc.Close()
		_ = st.Close()
	})
	if cold == nil {
		cold = newFakeCold()
	}
	p := newDramaColdPrefetch(svc, cold, 1, 4)
	t.Cleanup(p.close)
	return &coldRetryEnv{st: st, pre: p, blob: cold, base: srv.URL}
}

// seed stores the episode metadata, its media row and its ledger entries.
func (e *coldRetryEnv) seed(t *testing.T, id, dramaID, mediaURL string) {
	t.Helper()
	if err := e.st.CachePut("video:"+id, Video{ID: id}, time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := e.st.MediaPut(ProxyStream{Key: "v:" + id, URL: mediaURL, Kind: "video", ContentType: "video/mp4"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.ArchiveBeginDrama(dramaID, []string{id}, time.Now()); err != nil {
		t.Fatal(err)
	}
}

func ledgerRow(t *testing.T, st *Store, id string) (status string, attempts int) {
	t.Helper()
	if err := st.db.QueryRow(`SELECT status,attempts FROM cold_archive WHERE episode_id=?`, id).Scan(&status, &attempts); err != nil {
		t.Fatal(err)
	}
	return status, attempts
}

// TestColdUploadReResolvesExpiredURLOnce: a 403 on the stored URL re-resolves the episode
// exactly once and the retry uploads it.
func TestColdUploadReResolvesExpiredURLOnce(t *testing.T) {
	payload := bytes.Repeat([]byte("m"), 2048)
	var hits atomic.Int64
	env := newColdRetryEnv(t, func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			http.Error(w, "expired signature", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write(payload)
	}, nil)
	const id, drama = "7830000000000000001", "7715233405928641556"
	env.seed(t, id, drama, env.base+"/media/"+id)
	var resolves atomic.Int64
	env.pre.resolveVideo = func(_ context.Context, vid string) (*Video, error) {
		resolves.Add(1)
		return &Video{ID: vid}, nil
	}

	env.pre.process(coldJob{episodeID: id, dramaID: drama})

	if got := resolves.Load(); got != 1 {
		t.Fatalf("re-resolves=%d, want exactly 1", got)
	}
	if got := env.pre.Stats().Uploaded; got != 1 {
		t.Fatalf("uploaded=%d, want 1 (stats %+v)", got, env.pre.Stats())
	}
	if got := hits.Load(); got != 2 {
		t.Fatalf("upstream hits=%d, want the 403 and the retry", got)
	}
	if obj, ok := env.blob.(*fakeCold).getObject("v:" + id); !ok || len(obj) != len(payload) {
		t.Fatalf("bucket object ok=%v len=%d, want %d bytes", ok, len(obj), len(payload))
	}
	if status, _ := ledgerRow(t, env.st, id); status != archiveDone {
		t.Fatalf("ledger status=%q, want %q", status, archiveDone)
	}
}

// flakyCold rate-limits the first fail429 uploads the way the tg-s3 gateway does.
type flakyCold struct {
	*fakeCold
	mu      sync.Mutex
	fail429 int
	puts    int
}

func (f *flakyCold) PutObject(ctx context.Context, key string, body io.ReadSeeker, size int64, ct string) error {
	f.mu.Lock()
	f.puts++
	n := f.fail429
	if n > 0 {
		f.fail429--
	}
	f.mu.Unlock()
	if n > 0 {
		return &ColdRetryError{Status: http.StatusTooManyRequests, RetryAfter: 5 * time.Millisecond, Detail: "flood wait"}
	}
	return f.fakeCold.PutObject(ctx, key, body, size, ct)
}

func (f *flakyCold) putCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.puts
}

// TestColdUploadBacksOffOnTelegram429: one rate limit is retried after the backoff and
// the attempt is recorded in the ledger.
func TestColdUploadBacksOffOnTelegram429(t *testing.T) {
	oldBase, oldAttempts := coldFloodBaseDelay, coldFloodAttempts
	coldFloodBaseDelay, coldFloodAttempts = 5*time.Millisecond, 3
	defer func() { coldFloodBaseDelay, coldFloodAttempts = oldBase, oldAttempts }()

	media := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write(bytes.Repeat([]byte("m"), 1024))
	}
	cold := &flakyCold{fakeCold: newFakeCold(), fail429: 1}
	env := newColdRetryEnv(t, media, cold)
	const id, drama = "7830000000000000002", "7715233405928641557"
	env.seed(t, id, drama, env.base+"/media/"+id)

	start := time.Now()
	env.pre.process(coldJob{episodeID: id, dramaID: drama})
	if elapsed := time.Since(start); elapsed < 5*time.Millisecond {
		t.Fatalf("finished in %s, no backoff was applied", elapsed)
	}
	if got := env.pre.Stats().Uploaded; got != 1 {
		t.Fatalf("uploaded=%d, want 1 after the retry (stats %+v)", got, env.pre.Stats())
	}
	if got := cold.putCount(); got != 2 {
		t.Fatalf("PUTs=%d, want the 429 and the successful retry", got)
	}
	if status, attempts := ledgerRow(t, env.st, id); status != archiveDone || attempts < 1 {
		t.Fatalf("ledger status=%q attempts=%d, want %q with the rate-limit attempt recorded", status, attempts, archiveDone)
	}
}

// TestColdUploadStopsAfterCapped429Retries: a bucket that always rate-limits ends as a
// failure, not an endless loop.
func TestColdUploadStopsAfterCapped429Retries(t *testing.T) {
	oldBase, oldAttempts := coldFloodBaseDelay, coldFloodAttempts
	coldFloodBaseDelay, coldFloodAttempts = time.Millisecond, 2
	defer func() { coldFloodBaseDelay, coldFloodAttempts = oldBase, oldAttempts }()

	media := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write(bytes.Repeat([]byte("m"), 1024))
	}
	cold := &flakyCold{fakeCold: newFakeCold(), fail429: 1000}
	env := newColdRetryEnv(t, media, cold)
	const id, drama = "7830000000000000003", "7715233405928641558"
	env.seed(t, id, drama, env.base+"/media/"+id)

	start := time.Now()
	env.pre.process(coldJob{episodeID: id, dramaID: drama})
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("capped retries took %s, they should be short", elapsed)
	}
	if got := cold.putCount(); got != coldFloodAttempts+1 {
		t.Fatalf("PUTs=%d, want %d (first try plus the capped retries)", got, coldFloodAttempts+1)
	}
	if got := env.pre.Stats().Failed; got != 1 {
		t.Fatalf("failed=%d, want 1", got)
	}
	if status, _ := ledgerRow(t, env.st, id); status != archiveFailed {
		t.Fatalf("ledger status=%q, want %q", status, archiveFailed)
	}
}

// TestColdBackoffHonoursRetryAfter: the server's delay is used, with jitter, and capped.
func TestColdBackoffHonoursRetryAfter(t *testing.T) {
	if d := coldBackoff(0, 30*time.Second); d < 30*time.Second || d >= 30*time.Second+30*time.Second/4+time.Millisecond {
		t.Fatalf("retry-after 30s gave %s", d)
	}
	if d := coldBackoff(0, time.Hour); d != coldFloodMaxDelay {
		t.Fatalf("retry-after 1h gave %s, want the cap %s", d, coldFloodMaxDelay)
	}
	for i := 0; i < 20; i++ {
		if d := coldBackoff(3, 0); d <= 0 || d > coldFloodMaxDelay {
			t.Fatalf("exponential attempt 3 gave %s", d)
		}
	}
}
