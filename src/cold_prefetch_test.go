package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"testing"
	"time"
)

// coldTestEnv builds the stage2 app with the local media cache and the cold tier enabled
// against the in-process fake S3, so the whole-drama upload runs end to end.
func coldTestEnv(t *testing.T, tweak func(*Config)) (*stage2TestEnv, *fakeS3) {
	t.Helper()
	fake, srv := newFakeS3(t)
	env := newStage2TestEnvWorkerTweak(t, "active", stage2WorkerScript, func(cfg *Config) {
		cfg.MediaCache = true
		cfg.MediaCacheDir = filepath.Join(cfg.DataDir, "media")
		cfg.MediaCacheBytes = 64 << 20
		cfg.S3Endpoint = srv.URL
		cfg.S3Bucket = "toklib"
		cfg.S3Region = "us-east-1"
		cfg.S3Prefix = "toklib/"
		access := filepath.Join(cfg.DataDir, "s3.access")
		secret := filepath.Join(cfg.DataDir, "s3.secret")
		if err := os.WriteFile(access, []byte("test-access-key"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(secret, []byte("test-secret-key"), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg.S3AccessKeyFile = access
		cfg.S3SecretKeyFile = secret
		cfg.ColdPrefetchWorkers = 2
		cfg.ColdPrefetchQueue = 256
		if tweak != nil {
			tweak(cfg)
		}
	})
	return env, fake
}

func fakeObjectCount(f *fakeS3) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.objects)
}

func getRange(t *testing.T, url string, rng string, cookie *http.Cookie) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if rng != "" {
		req.Header.Set("Range", rng)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

// waitColdPrefetch waits until the resolved episode list has been enqueued (want ids) and
// every enqueued id has been processed (uploaded, skipped or failed).
func waitColdPrefetch(t *testing.T, p *dramaColdPrefetch, want int, timeout time.Duration) ColdPrefetchStats {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		st := p.Stats()
		if st.Enqueued >= int64(want) && st.Uploaded+st.Skipped+st.Failed+st.Locked == st.Enqueued {
			return st
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("cold prefetch did not finish within %s: %+v", timeout, p.Stats())
	return ColdPrefetchStats{}
}

// TestDramaColdPrefetchWholeDrama proves the new Telegram-tier logic end to end: one
// episode is watched, every episode of the drama is uploaded in the background, and a
// never-watched episode then serves from the cold tier after the local cache is purged.
func TestDramaColdPrefetchWholeDrama(t *testing.T) {
	env, fake := coldTestEnv(t, nil)
	if env.svc.coldPre == nil {
		t.Fatal("cold prefetcher not wired despite an enabled cold tier")
	}
	// Open the watch page: resolves the drama series and its episode list.
	if status, _ := env.get(t, "/watch/"+fakeEpisodeID(1)); status != 200 {
		t.Fatalf("watch page status=%d", status)
	}
	series, err := env.svc.DramaSeriesByID(context.Background(), "7715233405928641556", &Drama{ID: "7715233405928641556"}, false)
	if err != nil || series == nil {
		t.Fatalf("series: %v %v", series, err)
	}
	want := len(series.Parts)

	// Watch episode 1: this media request starts the drama.
	cookie, _ := env.mediaAuth(t)
	status, body := getRange(t, env.app.URL+env.mediaPath(t, fakeEpisodeID(1)), "", cookie)
	if status != 200 || len(body) == 0 {
		t.Fatalf("episode 1 media status=%d len=%d", status, len(body))
	}

	st := waitColdPrefetch(t, env.svc.coldPre, want, 90*time.Second)
	if st.Dropped != 0 {
		t.Fatalf("drops with the default queue: %+v", st)
	}
	if st.Locked != 1 || st.Failed != 0 {
		t.Fatalf("want exactly the 1 paid episode locked and no failures, got %+v", st)
	}
	if got := fakeObjectCount(fake); got != want-1 {
		t.Fatalf("bucket object count=%d, want %d (all episodes but the paid one)", got, want-1)
	}

	// Purge local: the watched episode goes, and the never-watched one was never local.
	watched := "v:" + fakeEpisodeID(1)
	if err := env.svc.mediaCache.store.Remove(watched); err != nil {
		t.Fatalf("purge local: %v", err)
	}
	probe := "v:" + fakeEpisodeID(5)
	if _, ok, _ := env.svc.mediaCache.store.Stat(probe); ok {
		t.Fatal("episode 5 is unexpectedly in the local cache")
	}
	beforeEnqueued := env.svc.coldPre.Stats().Enqueued

	// Play a never-watched episode: it must come from the cold tier (206 Range).
	status, body = getRange(t, env.app.URL+env.mediaPath(t, fakeEpisodeID(5)), "bytes=0-99", cookie)
	if status != http.StatusPartialContent || len(body) != 100 {
		t.Fatalf("cold episode status=%d len=%d", status, len(body))
	}
	tiny, _ := base64.StdEncoding.DecodeString(stage2TinyMP4B64)
	if !bytes.Equal(body, tiny[:100]) {
		t.Fatal("cold-served bytes differ from the upstream media")
	}
	if hits := env.svc.mediaCache.coldHits.Load(); hits != 1 {
		t.Fatalf("cold hits=%d, want 1 (served from tg-s3, not upstream)", hits)
	}
	// One trigger per drama: a later episode does not re-enqueue the drama.
	if after := env.svc.coldPre.Stats().Enqueued; after != beforeEnqueued {
		t.Fatalf("drama re-enqueued on a later episode: %d -> %d", beforeEnqueued, after)
	}
	// The existing promote path still copies the cold object back into the local cache.
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, ok, _ := env.svc.mediaCache.store.Stat(probe); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("cold read did not promote episode 5 back into the local cache")
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// TestDramaColdPrefetchSkipsExisting proves the bucket check: an object already in tg-s3
// is never uploaded again.
func TestDramaColdPrefetchSkipsExisting(t *testing.T) {
	env, fake := coldTestEnv(t, nil)
	if status, _ := env.get(t, "/watch/"+fakeEpisodeID(1)); status != 200 {
		t.Fatalf("watch page status=%d", status)
	}
	ep3 := "v:" + fakeEpisodeID(3)
	fake.mu.Lock()
	fake.objects["toklib/"+hex.EncodeToString([]byte(ep3))] = fakeS3Object{data: []byte("already-there"), ct: "video/mp4", mod: time.Now()}
	fake.mu.Unlock()

	cookie2, _ := env.mediaAuth(t)
	status, _ := getRange(t, env.app.URL+env.mediaPath(t, fakeEpisodeID(1)), "", cookie2)
	if status != 200 {
		t.Fatalf("episode 1 media status=%d", status)
	}
	series, _ := env.svc.DramaSeriesByID(context.Background(), "7715233405928641556", &Drama{ID: "7715233405928641556"}, false)
	st := waitColdPrefetch(t, env.svc.coldPre, len(series.Parts), 90*time.Second)
	if st.Skipped < 1 {
		t.Fatalf("pre-existing bucket object was not skipped: %+v", st)
	}
	fake.mu.Lock()
	obj := fake.objects["toklib/"+hex.EncodeToString([]byte(ep3))]
	fake.mu.Unlock()
	if string(obj.data) != "already-there" {
		t.Fatal("pre-existing bucket object was overwritten")
	}
}

// TestBookmarkDramaPreWarmsColdTier proves watch-later: saving a drama, without watching
// anything, enqueues the whole drama through the same enqueue-on-start path.
func TestBookmarkDramaPreWarmsColdTier(t *testing.T) {
	cookie := testClerkSetup(t, "user_test")
	env, _ := coldTestEnv(t, nil)
	env.cookie = cookie
	if env.svc.coldPre == nil {
		t.Fatal("cold prefetcher not wired despite an enabled cold tier")
	}
	out := env.postJSON(t, "/api/bookmark", map[string]string{"kind": "drama", "key": "7715233405928641556", "label": "Saved drama"})
	if added, _ := out["added"].(bool); !added {
		t.Fatalf("bookmark was not added: %v", out)
	}
	series, err := env.svc.DramaSeriesByID(context.Background(), "7715233405928641556", &Drama{ID: "7715233405928641556"}, false)
	if err != nil || series == nil {
		t.Fatalf("series: %v %v", series, err)
	}
	st := waitColdPrefetch(t, env.svc.coldPre, len(series.Parts), 90*time.Second)
	if st.Uploaded == 0 {
		t.Fatalf("saved drama uploaded nothing: %+v", st)
	}
	if st.Dropped != 0 {
		t.Fatalf("saved drama dropped episodes: %+v", st)
	}
}

// TestRedactURLs proves a signed media URL in a transport error never reaches the log.
func TestRedactURLs(t *testing.T) {
	err := fmt.Errorf("Get \"https://cdn.tiktok.com/video?sig=supersecret\": dial tcp: timeout")
	got := redactURLs(err)
	if strings.Contains(got, "supersecret") || strings.Contains(got, "cdn.tiktok.com") {
		t.Fatalf("URL survived redaction: %q", got)
	}
	if !strings.Contains(got, "<url>") || !strings.Contains(got, "timeout") {
		t.Fatalf("redaction lost the useful part: %q", got)
	}
}

// blockingCold blocks every PUT until released, so the bounded queue can be observed.
type blockingCold struct{ release chan struct{} }

func (b *blockingCold) Stat(context.Context, string) (BlobMeta, bool, error) {
	return BlobMeta{}, false, nil
}
func (b *blockingCold) OpenRange(context.Context, string, int64, int64) (io.ReadCloser, BlobMeta, bool, error) {
	return nil, BlobMeta{}, false, nil
}
func (b *blockingCold) PutObject(_ context.Context, _ string, _ io.ReadSeeker, _ int64, _ string) error {
	<-b.release
	return nil
}
func (b *blockingCold) Remove(string) error { return nil }

// TestDramaColdPrefetchReportsDrops proves a full queue drops visibly instead of silently
// and never blocks the request path.
func TestDramaColdPrefetchReportsDrops(t *testing.T) {
	env, _ := coldTestEnv(t, nil)
	if status, _ := env.get(t, "/watch/"+fakeEpisodeID(1)); status != 200 {
		t.Fatalf("watch page status=%d", status)
	}
	block := &blockingCold{release: make(chan struct{})}
	p := newDramaColdPrefetch(env.svc, block, 1, 1)
	p.start("7715233405928641556")
	deadline := time.Now().Add(20 * time.Second)
	for {
		st := p.Stats()
		if st.Dropped > 0 {
			// The bound is queue capacity plus the one worker; the exact count at the
			// first snapshot with drops depends on worker timing, so only the bound is asserted.
			if st.Enqueued > 2 {
				t.Fatalf("queue bound not respected: %+v", st)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no drops reported: %+v", st)
		}
		time.Sleep(20 * time.Millisecond)
	}
	close(block.release)
	p.close()
}
