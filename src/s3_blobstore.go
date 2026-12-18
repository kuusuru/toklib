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
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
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
	return &S3Store{client: &s3Client{endpoint: u, bucket: cfg.Bucket, region: cfg.Region, accessKey: cfg.AccessKey, secretKey: cfg.SecretKey, hc: &http.Client{Timeout: 5 * time.Minute}}, prefix: cfg.Prefix, tmpDir: tmpDir}, nil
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

// Stat is a HEAD Object: it proves existence and returns size/content type.
func (s *S3Store) Stat(key string) (BlobMeta, bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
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

// OpenRange is a Range GET passthrough: length<=0 means "from start to end".
func (s *S3Store) OpenRange(ctx context.Context, key string, start, length int64) (io.ReadCloser, BlobMeta, bool, error) {
	s.stats.Gets.Add(1)
	hdr := map[string]string{}
	if start > 0 || length > 0 {
		if length > 0 {
			hdr["Range"] = fmt.Sprintf("bytes=%d-%d", start, start+length-1)
		} else {
			hdr["Range"] = fmt.Sprintf("bytes=%d-", start)
		}
	}
	resp, err := s.client.do(ctx, http.MethodGet, s.objectKey(key), nil, hdr, nil, 0)
	if err != nil {
		s.stats.Errors.Add(1)
		return nil, BlobMeta{}, false, err
	}
	if resp.StatusCode == http.StatusNotFound {
		resp.Body.Close()
		return nil, BlobMeta{}, false, nil
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		resp.Body.Close()
		s.stats.Errors.Add(1)
		return nil, BlobMeta{}, false, fmt.Errorf("tg-s3 GET status %d", resp.StatusCode)
	}
	total := int64(0)
	if cr := resp.Header.Get("Content-Range"); cr != "" {
		total = parseTotalFromRange(cr)
	}
	if total <= 0 {
		if n, err := strconv.ParseInt(resp.Header.Get("Content-Length"), 10, 64); err == nil {
			total = n
		}
	}
	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		ct = "video/mp4"
	}
	return resp.Body, BlobMeta{Key: key, Size: total, ContentType: ct, LastUsed: time.Now()}, true, nil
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
		return fmt.Errorf("tg-s3 PUT status %d: %s", resp.StatusCode, CleanText(string(msg), 200))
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
