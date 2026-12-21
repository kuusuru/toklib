package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// S3Config is an S3-compatible endpoint (the Telegram tg-s3 gateway) with credentials read from
// root-only files at runtime. Secrets are never logged or serialized.
type S3Config struct {
	Endpoint  string
	Bucket    string
	Region    string
	Prefix    string
	AccessKey string
	SecretKey string
	// Timeouts for the cold tier. Zero means the default below.
	HeadTimeout     time.Duration // one HEAD on a request path (default 2s)
	ReadIdleTimeout time.Duration // no byte for this long aborts one GET body (default 30s)
	GetTimeout      time.Duration // whole GET body, headers to last byte (default 180s)
}

// Defaults for the cold tier timeouts. A HEAD is on the request path and must answer fast;
// a GET may stream a whole episode, so it is bounded by total time and by idle time.
const (
	defaultColdHeadTimeout     = 2 * time.Second
	defaultColdReadIdleTimeout = 30 * time.Second
	defaultColdGetTimeout      = 180 * time.Second
)

func (c S3Config) headTimeout() time.Duration {
	if c.HeadTimeout > 0 {
		return c.HeadTimeout
	}
	return defaultColdHeadTimeout
}

func (c S3Config) readIdleTimeout() time.Duration {
	if c.ReadIdleTimeout > 0 {
		return c.ReadIdleTimeout
	}
	return defaultColdReadIdleTimeout
}

func (c S3Config) getTimeout() time.Duration {
	if c.GetTimeout > 0 {
		return c.GetTimeout
	}
	return defaultColdGetTimeout
}

func (c S3Config) Enabled() bool {
	return c.Endpoint != "" && c.Bucket != "" && c.AccessKey != "" && c.SecretKey != ""
}

// LoadS3Config reads the access/secret key files at runtime and returns an empty config when any
// required piece is missing, so the app runs local-only without the Telegram tier.
func LoadS3Config(endpoint, bucket, region, prefix, accessFile, secretFile string) S3Config {
	c := S3Config{Endpoint: strings.TrimRight(strings.TrimSpace(endpoint), "/"), Bucket: strings.TrimSpace(bucket), Region: strings.TrimSpace(region), Prefix: strings.Trim(strings.TrimSpace(prefix), "/")}
	if c.Region == "" {
		c.Region = "us-east-1"
	}
	if c.Prefix != "" {
		c.Prefix += "/"
	}
	if c.Bucket == "" || c.Endpoint == "" || accessFile == "" || secretFile == "" {
		return c
	}
	if b, err := os.ReadFile(accessFile); err == nil {
		c.AccessKey = strings.TrimSpace(string(b))
	}
	if b, err := os.ReadFile(secretFile); err == nil {
		c.SecretKey = strings.TrimSpace(string(b))
	}
	return c
}

type S3Stats struct {
	Gets    atomic.Int64
	Heads   atomic.Int64
	Puts    atomic.Int64
	Deletes atomic.Int64
	Lists   atomic.Int64
	BytesIn atomic.Int64
	Errors  atomic.Int64
}

// S3Store is the cold media tier. Object keys are the hex of the BlobStore key under the
// configured prefix, so no S3 key contains URL or path metacharacters.
type S3Store struct {
	client *s3Client
	prefix string
	tmpDir string
	stats  S3Stats
	total  atomic.Int64
	// timeouts for a cold GET: idle per read, total per body.
	idleTimeout time.Duration
	getTimeout  time.Duration
}

// newS3HTTPClient is a pooled client with no whole-request timeout: the request context
// bounds each call instead, and a long episode download is bounded by its own idle and
// total limits, not by a single five-minute wall clock.
func newS3HTTPClient() *http.Client {
	return &http.Client{Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 20 * time.Second,
		ExpectContinueTimeout: time.Second,
	}}
}

func NewS3Store(cfg S3Config, tmpDir string) (*S3Store, error) {
	if !cfg.Enabled() {
		return nil, errors.New("tg-s3 is not configured")
	}
	u, err := url.Parse(cfg.Endpoint)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, errors.New("tg-s3 endpoint must be an http(s) URL")
	}
	if tmpDir == "" {
		tmpDir = os.TempDir()
	}
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		return nil, err
	}
	return &S3Store{
		client: &s3Client{endpoint: u, bucket: cfg.Bucket, region: cfg.Region, accessKey: cfg.AccessKey, secretKey: cfg.SecretKey, hc: newS3HTTPClient()},
		prefix: cfg.Prefix, tmpDir: tmpDir,
		idleTimeout: cfg.readIdleTimeout(), getTimeout: cfg.getTimeout(),
	}, nil
}

func (s *S3Store) objectKey(key string) string { return s.prefix + hex.EncodeToString([]byte(key)) }

func (s *S3Store) keyFromObject(obj string) (string, bool) {
	if !strings.HasPrefix(obj, s.prefix) {
		return "", false
	}
	raw, err := hex.DecodeString(strings.TrimPrefix(obj, s.prefix))
	if err != nil || len(raw) == 0 {
		return "", false
	}
	return string(raw), true
}

func (s *S3Store) Stats() *S3Stats { return &s.stats }

// Health checks that the Telegram gateway answers a bucket-root HEAD. It is used by
// /healthz and returns only an error: no endpoint, credential or response text can leak
// into the health body.
//
// The gateway is not a general-purpose S3 service, so a bucket-root HEAD may answer 403
// or 404 even while it is healthy. Any answer below 500 counts as reachable; a 5xx or a
// transport error does not.
func (s *S3Store) Health(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	resp, err := s.client.do(ctx, http.MethodHead, "", nil, nil, nil, 0)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 500 {
		return fmt.Errorf("tg-s3 health: HTTP %d", resp.StatusCode)
	}
	return nil
}

// Stat is a HEAD Object: it proves existence and returns size/content type. The caller
// owns the deadline: a HEAD on a request path gets a couple of seconds, a background one
// more.
func (s *S3Store) Stat(ctx context.Context, key string) (BlobMeta, bool, error) {
	return s.stat(ctx, key)
}

func (s *S3Store) stat(ctx context.Context, key string) (BlobMeta, bool, error) {
	s.stats.Heads.Add(1)
	resp, err := s.client.do(ctx, http.MethodHead, s.objectKey(key), nil, nil, nil, 0)
	if err != nil {
		s.stats.Errors.Add(1)
		return BlobMeta{}, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return BlobMeta{}, false, nil
	}
	if resp.StatusCode != http.StatusOK {
		s.stats.Errors.Add(1)
		return BlobMeta{}, false, fmt.Errorf("tg-s3 HEAD status %d", resp.StatusCode)
	}
	size, _ := strconv.ParseInt(resp.Header.Get("Content-Length"), 10, 64)
	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		ct = "video/mp4"
	}
	lm, _ := http.ParseTime(resp.Header.Get("Last-Modified"))
	return BlobMeta{Key: key, Size: size, ContentType: ct, LastUsed: lm}, true, nil
}

// ColdRetryError is a tg-s3 answer that should be retried after a delay: a rate limit
// (429), a temporary failure (503) or a Telegram flood-wait. RetryAfter is the delay the
// server asked for, when it asked for one.
type ColdRetryError struct {
	Status     int
	RetryAfter time.Duration
	Detail     string
}

func (e *ColdRetryError) Error() string {
	delay := ""
	if e.RetryAfter > 0 {
		delay = fmt.Sprintf(" retry-after=%s", e.RetryAfter.Round(time.Millisecond))
	}
	return fmt.Sprintf("tg-s3 status %d%s: %s", e.Status, delay, e.Detail)
}

// floodWaitPattern matches the Telegram flood-wait wording, in any of its spellings.
var floodWaitPattern = regexp.MustCompile(`(?i)flood[_-]?wait[_: ]+(\d+)`)

func floodWaitSeconds(body string) int {
	m := floodWaitPattern.FindStringSubmatch(body)
	if len(m) != 2 {
		return 0
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return 0
	}
	return n
}

// coldRetryError reads Retry-After (seconds or HTTP date) and a flood-wait in the body.
func coldRetryError(status int, hdr http.Header, detail string) *ColdRetryError {
	e := &ColdRetryError{Status: status, Detail: detail}
	if ra := strings.TrimSpace(hdr.Get("Retry-After")); ra != "" {
		if n, err := strconv.Atoi(ra); err == nil && n >= 0 {
			e.RetryAfter = time.Duration(n) * time.Second
		} else if when, err := http.ParseTime(ra); err == nil {
			if d := time.Until(when); d > 0 {
				e.RetryAfter = d
			}
		}
	}
	if e.RetryAfter <= 0 {
		if n := floodWaitSeconds(detail); n > 0 {
			e.RetryAfter = time.Duration(n) * time.Second
		}
	}
	return e
}

// parseContentRange reads "bytes start-end/total" from a 206 answer.
func parseContentRange(cr string) (start, end, total int64, ok bool) {
	cr = strings.TrimSpace(cr)
	if len(cr) < 6 || !strings.EqualFold(cr[:6], "bytes ") {
		return 0, 0, 0, false
	}
	rangePart, totalPart, cut := strings.Cut(strings.TrimSpace(cr[6:]), "/")
	if !cut {
		return 0, 0, 0, false
	}
	startStr, endStr, cut := strings.Cut(rangePart, "-")
	if !cut {
		return 0, 0, 0, false
	}
	var err1, err2, err3 error
	start, err1 = strconv.ParseInt(strings.TrimSpace(startStr), 10, 64)
	end, err2 = strconv.ParseInt(strings.TrimSpace(endStr), 10, 64)
	total, err3 = strconv.ParseInt(strings.TrimSpace(totalPart), 10, 64)
	if err1 != nil || err2 != nil || err3 != nil || start < 0 || end < start || total <= end {
		return 0, 0, 0, false
	}
	return start, end, total, true
}

// limitedReadCloser caps a body but still closes the connection underneath.
type limitedReadCloser struct {
	io.Reader
	io.Closer
}

// coldBody owns one cold GET: it enforces the read-idle timeout, cancels the request
// context on Close, and never outlives its response.
type coldBody struct {
	rc     io.ReadCloser
	cancel context.CancelFunc
	idle   time.Duration
	stop   chan struct{}
	once   sync.Once
	mu     sync.Mutex
	last   time.Time
}

func newColdBody(rc io.ReadCloser, cancel context.CancelFunc, idle time.Duration) *coldBody {
	b := &coldBody{rc: rc, cancel: cancel, idle: idle, stop: make(chan struct{}), last: time.Now()}
	if idle > 0 {
		go b.watch()
	}
	return b
}

// watch aborts a body that stops making progress: a stalled Telegram read would otherwise
// hold a player response and a connection until the total timeout.
func (b *coldBody) watch() {
	tick := b.idle / 3
	if tick < time.Second {
		tick = time.Second
	}
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		select {
		case <-b.stop:
			return
		case <-t.C:
			b.mu.Lock()
			stale := time.Since(b.last) > b.idle
			b.mu.Unlock()
			if stale {
				if b.cancel != nil {
					b.cancel()
				}
				_ = b.rc.Close()
				return
			}
		}
	}
}

func (b *coldBody) Read(p []byte) (int, error) {
	n, err := b.rc.Read(p)
	if n > 0 {
		b.mu.Lock()
		b.last = time.Now()
		b.mu.Unlock()
	}
	return n, err
}

func (b *coldBody) Close() error {
	b.once.Do(func() { close(b.stop) })
	if b.cancel != nil {
		b.cancel()
	}
	return b.rc.Close()
}

// OpenRange is a Range GET passthrough: length<=0 means "from start to end".
//
// The gateway's answer is verified, never trusted: a 206 must name the requested start,
// and a 200 to a ranged request is treated as the whole object (skip to start, cap the
// length). The returned body is bounded by the configured idle and total timeouts.
func (s *S3Store) OpenRange(ctx context.Context, key string, start, length int64) (io.ReadCloser, BlobMeta, bool, error) {
	s.stats.Gets.Add(1)
	reqCtx, cancel := ctx, context.CancelFunc(func() {})
	if s.getTimeout > 0 {
		reqCtx, cancel = context.WithTimeout(ctx, s.getTimeout)
	}
	wantRange := start > 0 || length > 0
	hdr := map[string]string{}
	if wantRange {
		if length > 0 {
			hdr["Range"] = fmt.Sprintf("bytes=%d-%d", start, start+length-1)
		} else {
			hdr["Range"] = fmt.Sprintf("bytes=%d-", start)
		}
	}
	resp, err := s.client.do(reqCtx, http.MethodGet, s.objectKey(key), nil, hdr, nil, 0)
	if err != nil {
		cancel()
		s.stats.Errors.Add(1)
		return nil, BlobMeta{}, false, err
	}
	fail := func(err error) (io.ReadCloser, BlobMeta, bool, error) {
		resp.Body.Close()
		cancel()
		if err != nil {
			s.stats.Errors.Add(1)
		}
		return nil, BlobMeta{}, false, err
	}
	if resp.StatusCode == http.StatusNotFound {
		return fail(nil)
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return fail(fmt.Errorf("tg-s3 GET status %d", resp.StatusCode))
	}
	total := int64(0)
	body := io.ReadCloser(resp.Body)
	if wantRange {
		switch resp.StatusCode {
		case http.StatusPartialContent:
			crStart, _, crTotal, ok := parseContentRange(resp.Header.Get("Content-Range"))
			if !ok || crStart != start {
				return fail(fmt.Errorf("tg-s3 range mismatch: asked for %d, got %q", start, resp.Header.Get("Content-Range")))
			}
			total = crTotal
		case http.StatusOK:
			// The gateway ignored the Range. Skip to the requested start and cap the
			// length, so the caller still gets exactly its window.
			if start > 0 {
				if _, err := io.CopyN(io.Discard, resp.Body, start); err != nil {
					return fail(fmt.Errorf("tg-s3 ignored the range and the skip failed: %w", err))
				}
			}
			if length > 0 {
				body = limitedReadCloser{io.LimitReader(resp.Body, length), resp.Body}
			}
			total, _ = strconv.ParseInt(resp.Header.Get("Content-Length"), 10, 64)
		}
	} else {
		if cr := resp.Header.Get("Content-Range"); cr != "" {
			total = parseTotalFromRange(cr)
		}
		if total <= 0 {
			total, _ = strconv.ParseInt(resp.Header.Get("Content-Length"), 10, 64)
		}
	}
	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		ct = "video/mp4"
	}
	return newColdBody(body, cancel, s.idleTimeout), BlobMeta{Key: key, Size: total, ContentType: ct, LastUsed: time.Now()}, true, nil
}

// PutObject computes the payload hash from a seekable body and uploads it with SigV4.
func (s *S3Store) PutObject(ctx context.Context, key string, body io.ReadSeeker, size int64, contentType string) error {
	if body == nil || size < 0 {
		return errors.New("tg-s3 upload needs a body and size")
	}
	h := sha256.New()
	if _, err := io.Copy(h, body); err != nil {
		return err
	}
	if _, err := body.Seek(0, io.SeekStart); err != nil {
		return err
	}
	payloadHash := hex.EncodeToString(h.Sum(nil))
	hdr := map[string]string{"x-amz-payload-hash": payloadHash}
	if contentType != "" {
		hdr["Content-Type"] = contentType
	}
	s.stats.Puts.Add(1)
	resp, err := s.client.do(ctx, http.MethodPut, s.objectKey(key), nil, hdr, body, size)
	if err != nil {
		s.stats.Errors.Add(1)
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		s.stats.Errors.Add(1)
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		detail := CleanText(string(msg), 200)
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
			return coldRetryError(resp.StatusCode, resp.Header, detail)
		}
		return fmt.Errorf("tg-s3 PUT status %d: %s", resp.StatusCode, detail)
	}
	s.total.Add(size)
	s.stats.BytesIn.Add(size)
	return nil
}

func (s *S3Store) Remove(key string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s.stats.Deletes.Add(1)
	resp, err := s.client.do(ctx, http.MethodDelete, s.objectKey(key), nil, nil, nil, 0)
	if err != nil {
		s.stats.Errors.Add(1)
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNotFound {
		s.stats.Errors.Add(1)
		return fmt.Errorf("tg-s3 DELETE status %d", resp.StatusCode)
	}
	return nil
}

type s3ListResult struct {
	Contents []struct {
		Key          string `xml:"Key"`
		Size         int64  `xml:"Size"`
		LastModified string `xml:"LastModified"`
	} `xml:"Contents"`
	IsTruncated bool   `xml:"IsTruncated"`
	NextToken   string `xml:"NextContinuationToken"`
}

// List returns every object under the configured prefix with its decoded BlobStore key.
func (s *S3Store) List() ([]BlobMeta, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var out []BlobMeta
	token := ""
	var listed int64
	for {
		q := url.Values{"list-type": {"2"}, "max-keys": {"1000"}}
		if s.prefix != "" {
			q.Set("prefix", s.prefix)
		}
		if token != "" {
			q.Set("continuation-token", token)
		}
		s.stats.Lists.Add(1)
		resp, err := s.client.do(ctx, http.MethodGet, "", q, nil, nil, 0)
		if err != nil {
			s.stats.Errors.Add(1)
			return out, err
		}
		var doc s3ListResult
		derr := xml.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&doc)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || derr != nil {
			s.stats.Errors.Add(1)
			return out, fmt.Errorf("tg-s3 LIST status %d", resp.StatusCode)
		}
		for _, obj := range doc.Contents {
			k, ok := s.keyFromObject(obj.Key)
			if !ok {
				continue
			}
			lm, _ := time.Parse(time.RFC3339, obj.LastModified)
			out = append(out, BlobMeta{Key: k, Size: obj.Size, ContentType: "video/mp4", LastUsed: lm})
			listed += obj.Size
		}
		if !doc.IsTruncated || doc.NextToken == "" {
			break
		}
		token = doc.NextToken
	}
	s.total.Store(listed)
	return out, nil
}

func (s *S3Store) TotalBytes() int64 { return s.total.Load() }

func (s *S3Store) Close() error { return nil }

// Open downloads a full object to a temp file so callers get random access.
func (s *S3Store) Open(key string) (io.ReadSeekCloser, BlobMeta, bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	body, meta, ok, err := s.OpenRange(ctx, key, 0, 0)
	if err != nil || !ok {
		return nil, meta, ok, err
	}
	defer body.Close()
	f, err := os.CreateTemp(s.tmpDir, "toklib-s3-open-*")
	if err != nil {
		return nil, meta, false, err
	}
	if _, err := io.Copy(f, body); err != nil {
		f.Close()
		os.Remove(f.Name())
		return nil, meta, false, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		f.Close()
		os.Remove(f.Name())
		return nil, meta, false, err
	}
	return &tempReadSeekCloser{File: f}, meta, true, nil
}

type tempReadSeekCloser struct{ *os.File }

func (t *tempReadSeekCloser) Close() error {
	name := t.File.Name()
	err := t.File.Close()
	_ = os.Remove(name)
	return err
}

// Create buffers an upload in a temp file; Commit sends it to tg-s3.
func (s *S3Store) Create(key string) (BlobWriter, error) {
	f, err := os.CreateTemp(s.tmpDir, "toklib-s3-put-*")
	if err != nil {
		return nil, err
	}
	return &s3Writer{store: s, key: key, f: f}, nil
}

type s3Writer struct {
	store *S3Store
	key   string
	f     *os.File
	size  int64
	done  bool
}

func (w *s3Writer) Write(p []byte) (int, error) {
	if w.done {
		return 0, errors.New("s3 writer is closed")
	}
	n, err := w.f.Write(p)
	w.size += int64(n)
	return n, err
}
func (w *s3Writer) Size() int64 { return w.size }
func (w *s3Writer) Commit(ct string) error {
	if w.done {
		return errors.New("s3 writer already finished")
	}
	w.done = true
	if err := w.f.Sync(); err != nil {
		w.f.Close()
		os.Remove(w.f.Name())
		return err
	}
	if _, err := w.f.Seek(0, io.SeekStart); err != nil {
		w.f.Close()
		os.Remove(w.f.Name())
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	err := w.store.PutObject(ctx, w.key, w.f, w.size, ct)
	w.f.Close()
	os.Remove(w.f.Name())
	return err
}
func (w *s3Writer) Abort() {
	if w.done {
		return
	}
	w.done = true
	w.f.Close()
	os.Remove(w.f.Name())
}

// Touch is a no-op for the object tier; there is no local LRU index.
func (s *S3Store) Touch(string) {}

// ---- SigV4 client ----

type s3Client struct {
	endpoint  *url.URL
	bucket    string
	region    string
	accessKey string
	secretKey string
	hc        *http.Client
}

func awsURIEncode(v string, encodeSlash bool) string {
	var b strings.Builder
	for i := 0; i < len(v); i++ {
		c := v[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == '~' || (c == '/' && !encodeSlash) {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func awsCanonicalQuery(q url.Values) string {
	if len(q) == 0 {
		return ""
	}
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		vs := append([]string(nil), q[k]...)
		sort.Strings(vs)
		for _, v := range vs {
			parts = append(parts, awsURIEncode(k, true)+"="+awsURIEncode(v, true))
		}
	}
	return strings.Join(parts, "&")
}

func hmacSHA256(key []byte, data string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(data))
	return h.Sum(nil)
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (c *s3Client) sign(req *http.Request, payloadHash, canonicalQuery string, now time.Time) {
	amzDate := now.UTC().Format("20060102T150405Z")
	date := now.UTC().Format("20060102")
	req.Header.Set("x-amz-date", amzDate)
	req.Header.Set("x-amz-content-sha256", payloadHash)
	host := req.URL.Host
	canonicalHeaders := "host:" + host + "\n" + "x-amz-content-sha256:" + payloadHash + "\n" + "x-amz-date:" + amzDate + "\n"
	signedHeaders := "host;x-amz-content-sha256;x-amz-date"
	canonicalRequest := strings.Join([]string{
		req.Method, req.URL.EscapedPath(), canonicalQuery, canonicalHeaders, signedHeaders, payloadHash,
	}, "\n")
	scope := date + "/" + c.region + "/s3/aws4_request"
	stringToSign := strings.Join([]string{"AWS4-HMAC-SHA256", amzDate, scope, sha256Hex([]byte(canonicalRequest))}, "\n")
	kDate := hmacSHA256([]byte("AWS4"+c.secretKey), date)
	kRegion := hmacSHA256(kDate, c.region)
	kService := hmacSHA256(kRegion, "s3")
	kSigning := hmacSHA256(kService, "aws4_request")
	sig := hex.EncodeToString(hmacSHA256(kSigning, stringToSign))
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+c.accessKey+"/"+scope+", SignedHeaders="+signedHeaders+", Signature="+sig)
}

func (c *s3Client) do(ctx context.Context, method, key string, query url.Values, hdr map[string]string, body io.Reader, size int64) (*http.Response, error) {
	u := *c.endpoint
	u.Path = strings.TrimRight(u.Path, "/") + "/" + c.bucket
	if key != "" {
		u.Path += "/" + strings.TrimLeft(key, "/")
	}
	u.RawQuery = awsCanonicalQuery(query)
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, err
	}
	if size > 0 {
		req.ContentLength = size
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	payloadHash := sha256Hex(nil)
	if method == http.MethodPut {
		// The caller hashed the seekable body already; recompute is avoided by passing it in hdr.
		if h := req.Header.Get("x-amz-payload-hash"); h != "" {
			payloadHash = h
			req.Header.Del("x-amz-payload-hash")
		} else {
			payloadHash = "UNSIGNED-PAYLOAD"
		}
	}
	c.sign(req, payloadHash, u.RawQuery, time.Now())
	return c.hc.Do(req)
}
