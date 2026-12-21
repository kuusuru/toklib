package main

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeS3Object struct {
	data []byte
	ct   string
	mod  time.Time
}

type fakeS3 struct {
	mu      sync.Mutex
	objects map[string]fakeS3Object
	auths   []string
	ranges  []string
}

func newFakeS3(t *testing.T) (*fakeS3, *httptest.Server) {
	f := &fakeS3{objects: map[string]fakeS3Object{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if !strings.HasPrefix(auth, "AWS4-HMAC-SHA256 ") || r.Header.Get("x-amz-date") == "" || r.Header.Get("x-amz-content-sha256") == "" {
			http.Error(w, "unsigned", http.StatusForbidden)
			return
		}
		f.mu.Lock()
		f.auths = append(f.auths, auth)
		if rg := r.Header.Get("Range"); rg != "" {
			f.ranges = append(f.ranges, rg)
		}
		f.mu.Unlock()
		key := strings.TrimPrefix(r.URL.Path, "/toklib/")
		f.mu.Lock()
		obj, ok := f.objects[key]
		f.mu.Unlock()
		switch r.Method {
		case http.MethodHead:
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", obj.ct)
			w.Header().Set("Content-Length", strconv.Itoa(len(obj.data)))
			w.Header().Set("Last-Modified", obj.mod.UTC().Format(http.TimeFormat))
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			if r.URL.Query().Get("list-type") == "2" {
				type content struct {
					Key          string `xml:"Key"`
					Size         int    `xml:"Size"`
					LastModified string `xml:"LastModified"`
				}
				var doc struct {
					XMLName     xml.Name  `xml:"ListBucketResult"`
					IsTruncated bool      `xml:"IsTruncated"`
					Contents    []content `xml:"Contents"`
				}
				f.mu.Lock()
				for k, o := range f.objects {
					doc.Contents = append(doc.Contents, content{Key: k, Size: len(o.data), LastModified: o.mod.UTC().Format(time.RFC3339)})
				}
				f.mu.Unlock()
				w.Header().Set("Content-Type", "application/xml")
				_ = xml.NewEncoder(w).Encode(doc)
				return
			}
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", obj.ct)
			http.ServeContent(w, r, "", obj.mod, bytes.NewReader(obj.data))
		case http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			f.mu.Lock()
			f.objects[key] = fakeS3Object{data: b, ct: r.Header.Get("Content-Type"), mod: time.Now()}
			f.mu.Unlock()
			w.WriteHeader(http.StatusOK)
		case http.MethodDelete:
			f.mu.Lock()
			delete(f.objects, key)
			f.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(srv.Close)
	return f, srv
}

func newFakeS3Store(t *testing.T) (*S3Store, *fakeS3) {
	t.Helper()
	fake, srv := newFakeS3(t)
	st, err := NewS3Store(S3Config{Endpoint: srv.URL, Bucket: "toklib", Region: "us-east-1", Prefix: "toklib/", AccessKey: "test-access-key", SecretKey: "test-secret-key"}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return st, fake
}

func TestS3StorePutHeadRangeListDelete(t *testing.T) {
	st, fake := newFakeS3Store(t)
	key := "v:7800000000000000001"
	payload := bytes.Repeat([]byte("telegram-tier-media"), 4096)
	if err := st.PutObject(context.Background(), key, bytes.NewReader(payload), int64(len(payload)), "video/mp4"); err != nil {
		t.Fatalf("put: %v", err)
	}
	meta, ok, err := st.Stat(context.Background(), key)
	if err != nil || !ok || meta.Size != int64(len(payload)) || meta.ContentType != "video/mp4" {
		t.Fatalf("stat = %+v ok=%v err=%v", meta, ok, err)
	}
	for _, tc := range []struct {
		start, length int64
		want          []byte
	}{
		{0, 100, payload[:100]},
		{1000, 50, payload[1000:1050]},
		{int64(len(payload)) - 10, 0, payload[len(payload)-10:]},
		{0, 0, payload},
	} {
		rc, rm, ok, err := st.OpenRange(context.Background(), key, tc.start, tc.length)
		if err != nil || !ok {
			t.Fatalf("range %d/%d ok=%v err=%v", tc.start, tc.length, ok, err)
		}
		got, _ := io.ReadAll(rc)
		rc.Close()
		if !bytes.Equal(got, tc.want) {
			t.Fatalf("range %d/%d bytes mismatch: got %d want %d", tc.start, tc.length, len(got), len(tc.want))
		}
		if rm.Size != int64(len(payload)) {
			t.Fatalf("range meta size = %d", rm.Size)
		}
	}
	list, err := st.List()
	if err != nil || len(list) != 1 || list[0].Key != key || list[0].Size != int64(len(payload)) {
		t.Fatalf("list = %+v err=%v", list, err)
	}
	if err := st.Remove(key); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, ok, _ := st.Stat(context.Background(), key); ok {
		t.Fatal("object still exists after delete")
	}
	// The signed requests carry the access key id (not the secret) and real Range headers.
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.auths) == 0 || !strings.Contains(fake.auths[0], "Credential=test-access-key/") {
		t.Fatalf("authorization header not signed with the access key: %q", fake.auths[0])
	}
	for _, a := range fake.auths {
		if strings.Contains(a, "test-secret-key") {
			t.Fatal("secret key leaked into a request")
		}
	}
	if len(fake.ranges) < 3 {
		t.Fatalf("range headers forwarded = %v", fake.ranges)
	}
}

func TestS3StoreCreateCommitAndOpen(t *testing.T) {
	st, _ := newFakeS3Store(t)
	key := "v:7800000000000000002"
	payload := []byte("tg-s3 blob-writer payload")
	w, err := st.Create(key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := w.Commit("video/mp4"); err != nil {
		t.Fatalf("commit: %v", err)
	}
	f, meta, ok, err := st.Open(key)
	if err != nil || !ok {
		t.Fatalf("open ok=%v err=%v", ok, err)
	}
	defer f.Close()
	got, _ := io.ReadAll(f)
	if !bytes.Equal(got, payload) || meta.Size != int64(len(payload)) {
		t.Fatalf("open got=%q meta=%+v", got, meta)
	}
	// Abort never uploads.
	w2, _ := st.Create("v:7800000000000000003")
	_, _ = w2.Write([]byte("nope"))
	w2.Abort()
	if _, ok, _ := st.Stat(context.Background(), "v:7800000000000000003"); ok {
		t.Fatal("aborted upload exists")
	}
}

func TestS3WrongEndpointOrMissingConfig(t *testing.T) {
	if _, err := NewS3Store(S3Config{}, t.TempDir()); err == nil {
		t.Fatal("empty config accepted")
	}
	if _, err := NewS3Store(S3Config{Endpoint: "ftp://x", Bucket: "b", AccessKey: "a", SecretKey: "s"}, t.TempDir()); err == nil {
		t.Fatal("non-http endpoint accepted")
	}
	if cfg := LoadS3Config("https://x", "b", "", "p", "/does/not/exist", "/does/not/exist"); cfg.Enabled() {
		t.Fatal("missing key files should leave the tier disabled")
	}
}

// TestS3LiveIntegration is gated: it only runs when the tg-s3 endpoint and credential files are
// supplied in the environment. It never prints key material.
func TestS3LiveIntegration(t *testing.T) {
	endpoint := os.Getenv("TOKLIB_TG_S3_TEST_ENDPOINT")
	if endpoint == "" {
		t.Skip("set TOKLIB_TG_S3_TEST_ENDPOINT (and key file paths) to run the live tg-s3 test")
	}
	bucket := os.Getenv("TOKLIB_TG_S3_TEST_BUCKET")
	cfg := LoadS3Config(endpoint, bucket, os.Getenv("TOKLIB_TG_S3_TEST_REGION"), "toklib-integration", os.Getenv("TOKLIB_TG_S3_TEST_ACCESS_KEY_FILE"), os.Getenv("TOKLIB_TG_S3_TEST_SECRET_KEY_FILE"))
	if !cfg.Enabled() {
		t.Skip("tg-s3 test credential files are not configured")
	}
	st, err := NewS3Store(cfg, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	key := fmt.Sprintf("v:integration-%d", time.Now().UnixNano())
	payload := bytes.Repeat([]byte("toklib-tg-s3-integration"), 1024)
	defer func() { _ = st.Remove(key) }()
	if err := st.PutObject(context.Background(), key, bytes.NewReader(payload), int64(len(payload)), "video/mp4"); err != nil {
		t.Fatalf("live put: %v", err)
	}
	meta, ok, err := st.Stat(context.Background(), key)
	if err != nil || !ok || meta.Size != int64(len(payload)) {
		t.Fatalf("live head = %+v ok=%v err=%v", meta, ok, err)
	}
	rc, _, ok, err := st.OpenRange(context.Background(), key, 100, 200)
	if err != nil || !ok {
		t.Fatalf("live range ok=%v err=%v", ok, err)
	}
	got, _ := io.ReadAll(rc)
	rc.Close()
	if !bytes.Equal(got, payload[100:300]) {
		t.Fatal("live range bytes differ")
	}
}

// TestS3LiveRangeLatencyAndAccounting proves the Telegram tier is a real playback path:
// mid-file Range 206 reads with correct bytes, measured p50/p95 latency, concurrent reads,
// and D1-style object accounting before/after cleanup. Gated by the same env as the live test.
func TestS3LiveRangeLatencyAndAccounting(t *testing.T) {
	endpoint := os.Getenv("TOKLIB_TG_S3_TEST_ENDPOINT")
	if endpoint == "" {
		t.Skip("set TOKLIB_TG_S3_TEST_ENDPOINT (and key file paths) to run the live tg-s3 test")
	}
	bucket := os.Getenv("TOKLIB_TG_S3_TEST_BUCKET")
	cfg := LoadS3Config(endpoint, bucket, os.Getenv("TOKLIB_TG_S3_TEST_REGION"), "toklib-latency", os.Getenv("TOKLIB_TG_S3_TEST_ACCESS_KEY_FILE"), os.Getenv("TOKLIB_TG_S3_TEST_SECRET_KEY_FILE"))
	if !cfg.Enabled() {
		t.Skip("tg-s3 test credential files are not configured")
	}
	st, err := NewS3Store(cfg, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	before, err := st.List()
	if err != nil {
		t.Fatalf("list before: %v", err)
	}
	key := fmt.Sprintf("v:latency-%d", time.Now().UnixNano())
	const size = 2 << 20 // 2 MiB so mid-file ranges are genuinely mid-file
	payload := make([]byte, size)
	for i := range payload {
		payload[i] = byte(i * 31)
	}
	if err := st.PutObject(context.Background(), key, bytes.NewReader(payload), int64(size), "video/mp4"); err != nil {
		t.Fatalf("live put: %v", err)
	}
	defer func() { _ = st.Remove(key) }()

	readRange := func(start, length int64) (time.Duration, []byte, error) {
		t0 := time.Now()
		rc, meta, ok, err := st.OpenRange(context.Background(), key, start, length)
		if err != nil || !ok {
			return time.Since(t0), nil, fmt.Errorf("ok=%v err=%v", ok, err)
		}
		b, rerr := io.ReadAll(rc)
		rc.Close()
		if meta.Size != int64(size) {
			rerr = fmt.Errorf("meta size %d want %d", meta.Size, size)
		}
		return time.Since(t0), b, rerr
	}

	// Sequential mid-file reads: 8 x 64 KiB at staggered offsets.
	const samples = 8
	lat := make([]time.Duration, 0, samples)
	for i := 0; i < samples; i++ {
		start := int64(200000 + i*180000)
		d, b, err := readRange(start, 65536)
		if err != nil {
			t.Fatalf("seq range %d: %v", i, err)
		}
		if !bytes.Equal(b, payload[start:start+65536]) {
			t.Fatalf("seq range %d bytes differ", i)
		}
		lat = append(lat, d)
	}
	sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
	pct := func(p float64) time.Duration {
		idx := int(p * float64(len(lat)-1))
		return lat[idx]
	}
	p50, p95 := pct(0.50), pct(0.95)

	// Concurrent reads: 4 parallel mid-file ranges, all must return correct bytes.
	const conc = 4
	var wg sync.WaitGroup
	concLat := make([]time.Duration, conc)
	errs := make([]error, conc)
	for i := 0; i < conc; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			start := int64(500000 + i*250000)
			d, b, err := readRange(start, 32768)
			concLat[i] = d
			errs[i] = err
			if err == nil && !bytes.Equal(b, payload[start:start+32768]) {
				errs[i] = fmt.Errorf("conc range %d bytes differ", i)
			}
		}(i)
	}
	wg.Wait()
	for i := range errs {
		if errs[i] != nil {
			t.Fatalf("conc range %d: %v", i, errs[i])
		}
	}

	if err := st.Remove(key); err != nil {
		t.Fatalf("cleanup remove: %v", err)
	}
	after, err := st.List()
	if err != nil {
		t.Fatalf("list after: %v", err)
	}
	t.Logf("tg-s3 live: D1 objects before=%d after=%d (delta=%d)", len(before), len(after), len(after)-len(before))
	t.Logf("tg-s3 live: sequential Range 206 p50=%v p95=%v over %d samples of 64 KiB", p50, p95, samples)
	t.Logf("tg-s3 live: concurrent Range 206 latencies=%v", concLat)
	if len(after) != len(before) {
		t.Fatalf("D1 accounting did not return: before=%d after=%d", len(before), len(after))
	}
}
