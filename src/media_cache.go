package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ColdBlobStore is the optional remote tier behind the local hot cache (tg-s3 today).
// Stat takes the caller's context so a HEAD on a request path can be bounded by that
// request (a couple of seconds), never by a background timeout.
type ColdBlobStore interface {
	Stat(ctx context.Context, key string) (BlobMeta, bool, error)
	OpenRange(ctx context.Context, key string, start, length int64) (io.ReadCloser, BlobMeta, bool, error)
	PutObject(ctx context.Context, key string, body io.ReadSeeker, size int64, contentType string) error
	Remove(key string) error
}

// mediaFill is one in-progress disk fill. Its writer is streamed from upstream once; every
// concurrent request for the same video id waits on notify and reads already-written bytes.
type mediaFill struct {
	key    string
	writer BlobWriter
	read   io.ReaderAt

	mu           sync.Mutex
	notify       chan struct{}
	written      int64
	total        int64
	ct           string
	done         bool
	err          error
	committed    bool
	readCloser   io.ReadSeekCloser
	readers      int
	waiters      int
	readerClosed bool
}

func newMediaFill(key string, w BlobWriter) *mediaFill {
	f := &mediaFill{key: key, writer: w, notify: make(chan struct{}), ct: "video/mp4"}
	if rr, ok := w.(ReadableBlobWriter); ok {
		if rd, err := rr.OpenReader(); err == nil {
			f.readCloser = rd
			if ra, ok := rd.(io.ReaderAt); ok {
				f.read = ra
			}
		}
	}
	return f
}

// acquireReader leases the fill's independent read handle for one HTTP response.
func (f *mediaFill) acquireReader() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.readerClosed || f.read == nil {
		return false
	}
	f.readers++
	return true
}

func (f *mediaFill) releaseReader() {
	f.mu.Lock()
	if f.readers > 0 {
		f.readers--
	}
	var closeNow io.ReadSeekCloser
	if f.readers == 0 && f.done && !f.readerClosed {
		f.readerClosed = true
		closeNow = f.readCloser
	}
	f.mu.Unlock()
	if closeNow != nil {
		_ = closeNow.Close()
	}
}

// addWaiter and removeWaiter count requests that are attached to this fill but not yet
// streaming from it, so a fill with only waiters is not idle.
func (f *mediaFill) addWaiter() {
	f.mu.Lock()
	f.waiters++
	f.mu.Unlock()
}

func (f *mediaFill) removeWaiter() {
	f.mu.Lock()
	if f.waiters > 0 {
		f.waiters--
	}
	f.mu.Unlock()
}

// idleFillCancel is how long a fill survives with no reader and no waiter. A fill exists to
// answer requests; once nobody is waiting, it is wasting upstream bandwidth. A variable so
// a test can shorten it.
var idleFillCancel = 10 * time.Second

// cancelWhenIdle aborts the fill after idleFillCancel with readers and waiters both zero.
// It only cancels the fetch context: the copy loop then fails and its own error path
// aborts the temp file, so the writer is never touched from two goroutines.
func (f *mediaFill) cancelWhenIdle(ctx context.Context, cancel context.CancelFunc) {
	tick := idleFillCancel / 10
	if tick < 50*time.Millisecond {
		tick = 50 * time.Millisecond
	}
	t := time.NewTicker(tick)
	defer t.Stop()
	var idleSince time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			f.mu.Lock()
			active, done := f.readers+f.waiters, f.done
			f.mu.Unlock()
			if done {
				return
			}
			if active > 0 {
				idleSince = time.Time{}
				continue
			}
			if idleSince.IsZero() {
				idleSince = time.Now()
				continue
			}
			if time.Since(idleSince) >= idleFillCancel {
				log.Printf("media cache fill %s: no reader for %s, cancelling", f.key, idleFillCancel)
				cancel()
				return
			}
		}
	}
}

func (f *mediaFill) signalLocked() {
	close(f.notify)
	f.notify = make(chan struct{})
}

func (f *mediaFill) setTotal(n int64) {
	if n <= 0 {
		return
	}
	f.mu.Lock()
	if f.total <= 0 {
		f.total = n
	}
	f.signalLocked()
	f.mu.Unlock()
}

func (f *mediaFill) setContentType(ct string) {
	f.mu.Lock()
	if ct != "" {
		f.ct = ct
	}
	f.mu.Unlock()
}

func (f *mediaFill) addWritten(n int) {
	if n <= 0 {
		return
	}
	f.mu.Lock()
	f.written += int64(n)
	f.signalLocked()
	f.mu.Unlock()
}

func (f *mediaFill) finish(err error, committed bool) {
	f.mu.Lock()
	f.done = true
	f.err = err
	f.committed = committed
	f.signalLocked()
	var closeNow io.ReadSeekCloser
	if f.readers == 0 && !f.readerClosed {
		f.readerClosed = true
		closeNow = f.readCloser
	}
	f.mu.Unlock()
	if closeNow != nil {
		_ = closeNow.Close()
	}
}

func (f *mediaFill) snapshot() (written, total int64, done bool, err error, committed bool, ch <-chan struct{}) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.done && f.total <= 0 {
		f.total = f.written
	}
	return f.written, f.total, f.done, f.err, f.committed, f.notify
}

func (f *mediaFill) content() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ct
}

func (f *mediaFill) readable() bool { return f.read != nil }

func (f *mediaFill) readAt(p []byte, off int64) (int, error) {
	if f.read == nil {
		return 0, errFillNotRead
	}
	return f.read.ReadAt(p, off)
}

// MediaFetcher opens the upstream media response used for one cache fill.
type MediaFetcher func(ctx context.Context) (*http.Response, error)

// MediaCache is the hot media cache in front of the upstream proxy. It is single-flight per
// video id, serves ranges from a growing fill, and never stores a failed or partial fetch.
type MediaCache struct {
	store   BlobStore
	timeout time.Duration
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup

	mu    sync.Mutex
	fills map[string]*mediaFill
	sem   chan struct{}

	hits       atomic.Int64
	misses     atomic.Int64
	fillsOK    atomic.Int64
	fillFails  atomic.Int64
	bytesCache atomic.Int64
	firstN     atomic.Int64
	firstNs    atomic.Int64
	repeatN    atomic.Int64
	repeatNs   atomic.Int64

	cold         ColdBlobStore
	headTimeout  time.Duration
	coldSem      chan struct{}
	coldStatMu   sync.Mutex
	coldStats    map[string]coldStatEntry
	uploadCh     chan string
	promoteCh    chan string
	coldHits     atomic.Int64
	coldMisses   atomic.Int64
	coldBytes    atomic.Int64
	coldShort    atomic.Int64
	uploadsOK    atomic.Int64
	uploadsFail  atomic.Int64
	promotesOK   atomic.Int64
	promotesFail atomic.Int64
}

func NewMediaCache(store BlobStore, fillTimeout time.Duration, maxFills int) *MediaCache {
	if fillTimeout <= 0 {
		fillTimeout = 10 * time.Minute
	}
	if maxFills <= 0 {
		maxFills = 4
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &MediaCache{store: store, timeout: fillTimeout, ctx: ctx, cancel: cancel, fills: map[string]*mediaFill{}, sem: make(chan struct{}, maxFills)}
}

func (c *MediaCache) Store() BlobStore { return c.store }

// Cold returns the cold-tier store, or nil when the cold tier is disabled.
func (c *MediaCache) Cold() ColdBlobStore {
	if c == nil {
		return nil
	}
	return c.cold
}

// EnableCold attaches the remote tier and starts one bounded upload worker and one promote
// worker. Both queues are best-effort: a full queue drops the job instead of blocking playback.
func (c *MediaCache) EnableCold(cold ColdBlobStore) {
	if c == nil || cold == nil || c.cold != nil {
		return
	}
	c.cold = cold
	c.uploadCh = make(chan string, 64)
	c.promoteCh = make(chan string, 16)
	c.wg.Add(2)
	go c.uploadWorker()
	go c.promoteWorker()
}

func (c *MediaCache) enqueueUpload(key string) {
	if c.cold == nil || c.uploadCh == nil {
		return
	}
	select {
	case c.uploadCh <- key:
	default:
	}
}

func (c *MediaCache) enqueuePromote(key string) {
	if c.cold == nil || c.promoteCh == nil {
		return
	}
	select {
	case c.promoteCh <- key:
	default:
	}
}

func (c *MediaCache) uploadWorker() {
	defer c.wg.Done()
	for {
		select {
		case <-c.ctx.Done():
			return
		case key := <-c.uploadCh:
			f, meta, ok, err := c.store.Open(key)
			if err != nil || !ok {
				continue
			}
			var lastErr error
			for attempt := 0; attempt < 3; attempt++ {
				if attempt > 0 {
					select {
					case <-time.After(time.Duration(attempt) * 2 * time.Second):
					case <-c.ctx.Done():
						f.Close()
						return
					}
					if _, err := f.Seek(0, io.SeekStart); err != nil {
						break
					}
				}
				lastErr = c.cold.PutObject(c.ctx, key, f, meta.Size, meta.ContentType)
				if lastErr == nil {
					break
				}
			}
			f.Close()
			if lastErr == nil {
				c.uploadsOK.Add(1)
			} else {
				c.uploadsFail.Add(1)
				log.Printf("media cache tg-s3 upload %s failed: %v", key, lastErr)
			}
		}
	}
}

func (c *MediaCache) promoteWorker() {
	defer c.wg.Done()
	for {
		select {
		case <-c.ctx.Done():
			return
		case key := <-c.promoteCh:
			if _, ok, _ := c.store.Stat(key); ok {
				continue
			}
			rc, meta, ok, err := c.cold.OpenRange(c.ctx, key, 0, 0)
			if err != nil || !ok {
				c.promotesFail.Add(1)
				continue
			}
			w, werr := c.store.Create(key)
			if werr != nil {
				rc.Close()
				c.promotesFail.Add(1)
				continue
			}
			_, cerr := io.Copy(w, rc)
			rc.Close()
			if cerr != nil {
				w.Abort()
				c.promotesFail.Add(1)
				continue
			}
			if err := w.Commit(meta.ContentType); err != nil {
				c.promotesFail.Add(1)
			} else {
				c.promotesOK.Add(1)
			}
		}
	}
}

func (c *MediaCache) Close() error {
	if c == nil || c.store == nil {
		return nil
	}
	if c.cancel != nil {
		c.cancel()
	}
	c.wg.Wait()
	return c.store.Close()
}

func mediaContentType(ct string) string {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(ct)), "video/") {
		return ct
	}
	return "video/mp4"
}

// Serve tries the disk cache for one video id. It returns false only when nothing was written,
// so the caller can fall back to the existing upstream passthrough.
func (c *MediaCache) Serve(w http.ResponseWriter, r *http.Request, id string, fetch MediaFetcher) bool {
	if c == nil || c.store == nil {
		return false
	}
	key := "v:" + id
	if f, meta, ok, err := c.store.Open(key); err == nil && ok {
		start := time.Now()
		c.hits.Add(1)
		serveStoredBlob(w, r, f, meta)
		c.repeatN.Add(1)
		c.repeatNs.Add(time.Since(start).Nanoseconds())
		return true
	}
	c.misses.Add(1)
	if c.cold != nil {
		if meta, ok, err := c.coldStat(r.Context(), key); err == nil && ok {
			if c.serveColdLimited(w, r, key, meta) {
				c.coldHits.Add(1)
				c.enqueuePromote(key)
				return true
			}
		}
		c.coldMisses.Add(1)
	}
	fill, ok := c.beginFill(id, key, fetch)
	if !ok {
		return false
	}
	start := time.Now()
	served := c.serveFill(w, r, fill)
	if served {
		c.firstN.Add(1)
		c.firstNs.Add(time.Since(start).Nanoseconds())
	}
	return served
}

// coldStat is the HEAD on a request path: it gets the configured short deadline (2s by
// default) from the request context, so a slow gateway never holds a player response.
type coldStatEntry struct {
	meta BlobMeta
	ok   bool
	exp  time.Time
}

func (c *MediaCache) coldStat(ctx context.Context, key string) (BlobMeta, bool, error) {
	now := time.Now()
	c.coldStatMu.Lock()
	if c.coldStats != nil {
		if e, hit := c.coldStats[key]; hit && now.Before(e.exp) {
			c.coldStatMu.Unlock()
			return e.meta, e.ok, nil
		}
	}
	c.coldStatMu.Unlock()

	timeout := c.headTimeout
	if timeout <= 0 {
		timeout = defaultColdHeadTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	meta, ok, err := c.cold.Stat(ctx, key)
	if err == nil {
		ttl := 15 * time.Second
		if ok {
			ttl = 5 * time.Minute
		}
		c.coldStatMu.Lock()
		if c.coldStats == nil {
			c.coldStats = map[string]coldStatEntry{}
		}
		if len(c.coldStats) > 2048 {
			c.coldStats = map[string]coldStatEntry{}
		}
		c.coldStats[key] = coldStatEntry{meta: meta, ok: ok, exp: time.Now().Add(ttl)}
		c.coldStatMu.Unlock()
	}
	return meta, ok, err
}

// WarmAsync triggers a non-blocking promotion from tg-s3 into the local hot disk cache
// (or a background fill when not yet in cold storage) so Episode 1 and next-episode
// playback start near-instantly from local SSD.
func (c *MediaCache) WarmAsync(id string) {
	if c == nil || c.store == nil || id == "" {
		return
	}
	key := "v:" + id
	if f, _, ok, err := c.store.Open(key); err == nil && ok {
		_ = f.Close()
		return
	}
	if c.cold != nil {
		c.enqueuePromote(key)
	}
}

// TryCold attempts the remote tier once for one id without starting a fill. It is the
// post-failure guard in handleMedia: an object may have landed (or the first HEAD may have
// failed transiently) after the pre-fetch cold check.
func (c *MediaCache) TryCold(w http.ResponseWriter, r *http.Request, id string) bool {
	if c == nil || c.cold == nil {
		return false
	}
	key := "v:" + id
	meta, ok, err := c.coldStat(r.Context(), key)
	if err != nil || !ok {
		return false
	}
	if !c.serveColdLimited(w, r, key, meta) {
		return false
	}
	c.coldHits.Add(1)
	c.enqueuePromote(key)
	return true
}

// acquireColdRead reserves one of the cold read slots (TOKLIB_COLD_READS, default 3) for the
// duration of one Telegram read. It returns nil when the request ends first.
func (c *MediaCache) acquireColdRead(ctx context.Context) func() {
	if c.coldSem == nil {
		return func() {}
	}
	select {
	case c.coldSem <- struct{}{}:
		return func() { <-c.coldSem }
	case <-ctx.Done():
		return nil
	}
}

// ConfigureCold sets the request-path HEAD deadline and the maximum concurrent Telegram
// reads. Called once at startup from the loaded config.
func (c *MediaCache) ConfigureCold(headTimeout time.Duration, reads int) {
	if c == nil {
		return
	}
	if headTimeout > 0 {
		c.headTimeout = headTimeout
	}
	if reads > 0 {
		c.coldSem = make(chan struct{}, reads)
	}
}

func (c *MediaCache) beginFill(id, key string, fetch MediaFetcher) (*mediaFill, bool) {
	c.mu.Lock()
	if f := c.fills[id]; f != nil {
		c.mu.Unlock()
		return f, true
	}
	select {
	case c.sem <- struct{}{}:
	default:
		c.mu.Unlock()
		return nil, false
	}
	c.mu.Unlock()

	w, err := c.store.Create(key)
	if err != nil {
		<-c.sem
		return nil, false
	}
	f := newMediaFill(key, w)
	c.mu.Lock()
	if existing := c.fills[id]; existing != nil {
		c.mu.Unlock()
		w.Abort()
		<-c.sem
		return existing, true
	}
	c.fills[id] = f
	c.wg.Add(1)
	c.mu.Unlock()
	go c.runFill(id, f, fetch)
	return f, true
}

func (c *MediaCache) runFill(id string, f *mediaFill, fetch MediaFetcher) {
	defer func() {
		c.mu.Lock()
		if c.fills[id] == f {
			delete(c.fills, id)
		}
		c.mu.Unlock()
		<-c.sem
		c.wg.Done()
	}()
	ctx, cancel := context.WithTimeout(c.ctx, c.timeout)
	defer cancel()
	go f.cancelWhenIdle(ctx, cancel)
	resp, err := fetch(ctx)
	if err != nil {
		f.finish(err, false)
		f.writer.Abort()
		c.fillFails.Add(1)
		return
	}
	defer resp.Body.Close()
	// A fill asks for the whole representation (no Range), so a 206 or any non-200 means the
	// response is not a complete file and must never be committed as one.
	if resp.StatusCode != http.StatusOK {
		f.finish(fmt.Errorf("upstream media status %d", resp.StatusCode), false)
		f.writer.Abort()
		c.fillFails.Add(1)
		return
	}
	ct := mediaContentType(resp.Header.Get("Content-Type"))
	f.setContentType(ct)
	total := resp.ContentLength
	if total <= 0 {
		total = parseTotalFromRange(resp.Header.Get("Content-Range"))
	}
	f.setTotal(total)
	buf := make([]byte, 64<<10)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.writer.Write(buf[:n]); werr != nil {
				f.finish(werr, false)
				f.writer.Abort()
				c.fillFails.Add(1)
				return
			}
			f.addWritten(n)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.finish(rerr, false)
			f.writer.Abort()
			c.fillFails.Add(1)
			return
		}
	}
	written, knownTotal, _, _, _, _ := f.snapshot()
	if knownTotal > 0 && written != knownTotal {
		f.finish(io.ErrUnexpectedEOF, false)
		f.writer.Abort()
		c.fillFails.Add(1)
		return
	}
	if err := f.writer.Commit(ct); err != nil {
		f.finish(err, false)
		c.fillFails.Add(1)
		return
	}
	f.finish(nil, true)
	c.fillsOK.Add(1)
	c.bytesCache.Add(written)
	c.enqueueUpload(f.key)
	log.Printf("media cache filled %s (%d bytes)", f.key, written)
}

// serveFill answers one HTTP request from a running fill. It returns false without writing
// anything if the fill failed before any requested byte could be served.
func (c *MediaCache) serveFill(w http.ResponseWriter, r *http.Request, f *mediaFill) bool {
	f.addWaiter()
	defer f.removeWaiter()
	ctx := r.Context()
	rangeHdr := r.Header.Get("Range")
	dec := DecideRange(rangeHdr)
	isHead := r.Method == http.MethodHead

	if dec.Forward == "" {
		var fr *fillReader
		if !isHead {
			// Lease the read handle before waiting: a fill that fails while we wait must not
			// close the descriptor under this response.
			fr = newFillReader(ctx, c.store, f, 0, -1)
			defer fr.Close()
		}
		written, total, done, _, _, _ := f.snapshot()
		if written == 0 && !done {
			_ = f.waitFor(ctx, 1)
			written, total, done, _, _, _ = f.snapshot()
		}
		if written == 0 && done {
			return false
		}
		h := w.Header()
		h.Set("Content-Type", mediaContentType(f.content()))
		h.Set("Accept-Ranges", "bytes")
		h.Set("Cache-Control", videoCacheControl(http.StatusOK))
		if total > 0 {
			h.Set("Content-Length", strconv.FormatInt(total, 10))
		}
		w.WriteHeader(http.StatusOK)
		if isHead {
			return true
		}
		_, _ = io.Copy(w, fr)
		return true
	}

	ranges, ok := ParseRangeHeader(dec.Forward)
	if !ok || len(ranges) != 1 {
		return false
	}
	br := ranges[0]
	total, ok := f.waitTotal(ctx)
	if !ok {
		return false
	}
	start, end, sat := ResolveRange(br, total)
	if !sat {
		h := w.Header()
		h.Set("Content-Type", mediaContentType(f.content()))
		h.Set("Accept-Ranges", "bytes")
		h.Set("Content-Range", "bytes */"+strconv.FormatInt(total, 10))
		h.Set("Cache-Control", videoCacheControl(http.StatusRequestedRangeNotSatisfiable))
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return true
	}
	// Open-ended ranges reach EOF by definition: stream them from the growing fill.
	// Bounded and suffix ranges stay on the waitFor(end+1) path below.
	if br.Open {
		return c.serveOpenRange(w, r, f, start, total)
	}
	var fr *fillReader
	if !isHead {
		fr = newFillReader(ctx, c.store, f, start, end)
		defer fr.Close()
		if err := f.waitFor(ctx, end+1); err != nil {
			return false
		}
	}
	h := w.Header()
	h.Set("Content-Type", mediaContentType(f.content()))
	h.Set("Accept-Ranges", "bytes")
	h.Set("Content-Range", "bytes "+strconv.FormatInt(start, 10)+"-"+strconv.FormatInt(end, 10)+"/"+strconv.FormatInt(total, 10))
	h.Set("Content-Length", strconv.FormatInt(end-start+1, 10))
	h.Set("Cache-Control", videoCacheControl(http.StatusPartialContent))
	w.WriteHeader(http.StatusPartialContent)
	if isHead {
		return true
	}
	_, _ = io.Copy(w, fr)
	return true
}

// serveOpenRange streams an open-ended range (bytes=0- or bytes=X-) from the growing fill
// instead of waiting for the last byte. Browsers ask for a whole episode this way, so the
// old waitFor(end+1) path sent no headers until the entire file had downloaded.
//
// Every satisfiable Range gets 206, including bytes=0-: iOS Safari decides whether it may
// scrub by the status, and a 200 to a range request makes it treat the response as a
// non-seekable stream. Only the first requested byte is waited for; the rest streams as
// the fill writes it.
func (c *MediaCache) serveOpenRange(w http.ResponseWriter, r *http.Request, f *mediaFill, start, total int64) bool {
	ctx := r.Context()
	isHead := r.Method == http.MethodHead
	var fr *fillReader
	if !isHead {
		fr = newFillReader(ctx, c.store, f, start, -1)
		defer fr.Close()
		if err := f.waitFor(ctx, start+1); err != nil {
			return false
		}
	}
	h := w.Header()
	h.Set("Content-Type", mediaContentType(f.content()))
	h.Set("Accept-Ranges", "bytes")
	h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, total-1, total))
	h.Set("Content-Length", strconv.FormatInt(total-start, 10))
	h.Set("Cache-Control", videoCacheControl(http.StatusPartialContent))
	w.WriteHeader(http.StatusPartialContent)
	if isHead {
		return true
	}
	_, _ = io.Copy(w, fr)
	return true
}

// serveColdLimited takes one of the bounded cold read slots, then serves the object.
func (c *MediaCache) serveColdLimited(w http.ResponseWriter, r *http.Request, key string, meta BlobMeta) bool {
	release := c.acquireColdRead(r.Context())
	if release == nil {
		return false
	}
	defer release()
	return c.serveCold(w, r, key, meta)
}

// serveCold streams a remote-tier object through the player with Range passthrough. It returns
// false only when nothing was written, so the caller can fall through to a local fill.
//
// tg-s3 is never trusted for a byte count: a Range read is copied with io.CopyN for exactly
// the window it promised, a short or empty body is detected, and an empty one is answered
// with 502 instead of a truncated 206. A 200 to a mid-file Range is handled one layer down
// in S3Store.OpenRange (skip to start, cap the length) because only it sees the status.
func (c *MediaCache) serveCold(w http.ResponseWriter, r *http.Request, key string, meta BlobMeta) bool {
	if c.cold == nil {
		return false
	}
	ctx := r.Context()
	total := meta.Size
	ct := mediaContentType(meta.ContentType)
	dec := DecideRange(r.Header.Get("Range"))
	isHead := r.Method == http.MethodHead
	setBase := func(status int, length int64) {
		h := w.Header()
		h.Set("Content-Type", ct)
		h.Set("Accept-Ranges", "bytes")
		h.Set("Cache-Control", videoCacheControl(status))
		if length > 0 {
			h.Set("Content-Length", strconv.FormatInt(length, 10))
		}
	}

	if dec.Forward == "" {
		if isHead {
			setBase(http.StatusOK, total)
			w.WriteHeader(http.StatusOK)
			return true
		}
		rc, rm, ok, err := c.cold.OpenRange(ctx, key, 0, 0)
		if err != nil || !ok {
			return false
		}
		defer rc.Close()
		if total <= 0 {
			total = rm.Size
		}
		if total <= 0 {
			return false
		}
		setBase(http.StatusOK, total)
		w.WriteHeader(http.StatusOK)
		n, _ := io.Copy(w, io.LimitReader(rc, total))
		c.coldBytes.Add(n)
		if n != total {
			c.coldShort.Add(1)
			log.Printf("cold read %s: tg-s3 delivered %d of %d bytes", key, n, total)
		}
		return true
	}

	ranges, ok := ParseRangeHeader(dec.Forward)
	if !ok || len(ranges) != 1 || total <= 0 {
		return false
	}
	start, end, sat := ResolveRange(ranges[0], total)
	if !sat {
		setBase(http.StatusRequestedRangeNotSatisfiable, 0)
		w.Header().Set("Content-Range", "bytes */"+strconv.FormatInt(total, 10))
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return true
	}
	want := end - start + 1
	if isHead {
		setBase(http.StatusPartialContent, want)
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, total))
		w.WriteHeader(http.StatusPartialContent)
		return true
	}
	rc, _, ok, err := c.cold.OpenRange(ctx, key, start, want)
	if err != nil || !ok {
		return false
	}
	defer rc.Close()
	// Peek the first byte before committing the status: an empty body from tg-s3 can still
	// be answered with 502 instead of a 206 that never delivers anything.
	first := make([]byte, 1)
	n0, err0 := io.ReadFull(rc, first)
	if n0 == 0 {
		http.Error(w, "archive read failed", http.StatusBadGateway)
		return true
	}
	setBase(http.StatusPartialContent, want)
	w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, total))
	w.WriteHeader(http.StatusPartialContent)
	nw, _ := w.Write(first[:n0])
	rest, _ := io.CopyN(w, rc, want-int64(nw))
	got := int64(nw) + rest
	c.coldBytes.Add(got)
	if got != want {
		c.coldShort.Add(1)
		log.Printf("cold read %s: tg-s3 delivered %d of %d bytes (%v)", key, got, want, err0)
	}
	return true
}

func (f *mediaFill) waitFor(ctx context.Context, need int64) error {
	for {
		written, _, done, err, _, ch := f.snapshot()
		if written >= need {
			return nil
		}
		if done {
			if err != nil {
				return err
			}
			return io.ErrUnexpectedEOF
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (f *mediaFill) waitTotal(ctx context.Context) (int64, bool) {
	for {
		_, total, done, err, committed, ch := f.snapshot()
		if total > 0 {
			return total, true
		}
		if done {
			if err == nil || committed {
				if total > 0 {
					return total, true
				}
			}
			return 0, false
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return 0, false
		}
	}
}

// fillReader reads a byte window from a running fill, blocking until each byte is written. After
// the fill commits, it switches to the committed blob so a closed temp descriptor is never read.
type fillReader struct {
	ctx   context.Context
	store BlobStore
	f     *mediaFill
	off   int64
	end   int64 // inclusive; -1 means through EOF
	final io.ReadSeekCloser
	lease bool
}

func newFillReader(ctx context.Context, store BlobStore, f *mediaFill, off, end int64) *fillReader {
	return &fillReader{ctx: ctx, store: store, f: f, off: off, end: end, lease: f.acquireReader()}
}

func fileClosedErr(err error) bool {
	return errors.Is(err, os.ErrClosed) || (err != nil && strings.Contains(strings.ToLower(err.Error()), "file already closed"))
}

func (r *fillReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	for {
		if r.final != nil {
			return r.final.Read(p)
		}
		written, total, done, ferr, committed, ch := r.f.snapshot()
		limit := r.end
		if limit < 0 && total > 0 {
			limit = total - 1
		}
		if limit >= 0 && r.off > limit {
			return 0, io.EOF
		}
		if done && committed {
			fr, _, ok, err := r.store.Open(r.f.key)
			if err == nil && ok {
				r.final = fr
				continue
			}
		}
		avail := written - r.off
		if avail > 0 && r.lease {
			want := int64(len(p))
			if limit >= 0 && r.off+want-1 > limit {
				want = limit - r.off + 1
			}
			if want > avail {
				want = avail
			}
			n, rerr := r.f.readAt(p[:want], r.off)
			if n > 0 {
				r.off += int64(n)
				return n, nil
			}
			if rerr != nil && !fileClosedErr(rerr) {
				return 0, rerr
			}
		}
		if done {
			if ferr != nil {
				return 0, ferr
			}
			return 0, io.EOF
		}
		select {
		case <-ch:
		case <-r.ctx.Done():
			return 0, r.ctx.Err()
		}
	}
}

func (r *fillReader) Close() error {
	if r.lease {
		r.lease = false
		r.f.releaseReader()
	}
	if r.final != nil {
		return r.final.Close()
	}
	return nil
}

// cacheStatusWriter applies the media cache policy to the status ServeContent actually writes:
// a complete 200 may be cached by the CDN, a 206 partial object stays private, and 416 is not
// cacheable. Implicit 200 writes (Write without WriteHeader) get the same treatment.
type cacheStatusWriter struct {
	http.ResponseWriter
	wrote bool
}

func (w *cacheStatusWriter) WriteHeader(code int) {
	if w.wrote {
		return
	}
	w.wrote = true
	w.Header().Set("Cache-Control", videoCacheControl(code))
	w.ResponseWriter.WriteHeader(code)
}

func (w *cacheStatusWriter) Write(p []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(p)
}

// serveStoredBlob serves a committed file with full HTTP range support (206, Content-Range,
// suffix/open ranges, HEAD, 416 on invalid ranges) via the standard library.
func serveStoredBlob(w http.ResponseWriter, r *http.Request, f io.ReadSeekCloser, meta BlobMeta) {
	defer f.Close()
	w.Header().Set("Content-Type", mediaContentType(meta.ContentType))
	http.ServeContent(&cacheStatusWriter{ResponseWriter: w}, r, "", time.Time{}, f)
}

func (c *MediaCache) Stats() map[string]any {
	if c == nil || c.store == nil {
		return map[string]any{"enabled": false}
	}
	bs := c.store.Stats()
	hits, misses := c.hits.Load(), c.misses.Load()
	hitRate := 0.0
	if hits+misses > 0 {
		hitRate = float64(hits) / float64(hits+misses)
	}
	avgMs := func(n, ns int64) float64 {
		if n <= 0 {
			return 0
		}
		return float64(ns) / float64(n) / 1e6
	}
	c.mu.Lock()
	inflight := len(c.fills)
	c.mu.Unlock()
	return map[string]any{
		"enabled":             true,
		"entries":             bs.Entries,
		"used_bytes":          bs.TotalBytes,
		"capacity_bytes":      bs.CapacityBytes,
		"evictions":           bs.Evictions,
		"hits":                hits,
		"misses":              misses,
		"hit_rate":            hitRate,
		"fills":               c.fillsOK.Load(),
		"fill_failures":       c.fillFails.Load(),
		"inflight_fills":      inflight,
		"bytes_cached":        c.bytesCache.Load(),
		"first_watch_avg_ms":  avgMs(c.firstN.Load(), c.firstNs.Load()),
		"first_watch_count":   c.firstN.Load(),
		"repeat_watch_avg_ms": avgMs(c.repeatN.Load(), c.repeatNs.Load()),
		"repeat_watch_count":  c.repeatN.Load(),
		"cold_enabled":        c.cold != nil,
		"cold_hits":           c.coldHits.Load(),
		"cold_misses":         c.coldMisses.Load(),
		"cold_bytes":          c.coldBytes.Load(),
		"uploads_ok":          c.uploadsOK.Load(),
		"uploads_failed":      c.uploadsFail.Load(),
		"promotes_ok":         c.promotesOK.Load(),
		"promotes_failed":     c.promotesFail.Load(),
		"upload_queue":        len(c.uploadCh),
		"promote_queue":       len(c.promoteCh),
	}
}

// Purge removes every committed blob. A fill already in progress may commit one new blob after
// the purge; the endpoint is manual and reports how many blobs it removed.
func (c *MediaCache) Purge() (int, error) {
	if c == nil || c.store == nil {
		return 0, errors.New("media cache is not enabled")
	}
	list, err := c.store.List()
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, m := range list {
		if rerr := c.store.Remove(m.Key); rerr == nil {
			removed++
		}
	}
	return removed, nil
}

func (s *Server) handleCacheStats(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"ok": true}
	if s.svc.mediaCache == nil {
		out["cache"] = map[string]any{"enabled": false}
	} else {
		stats := s.svc.mediaCache.Stats()
		if s.svc.cfg != nil {
			stats["dir"] = s.svc.cfg.MediaCacheDir
		}
		out["cache"] = stats
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleCachePurge(w http.ResponseWriter, r *http.Request) {
	if s.svc.mediaCache == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "media cache is not enabled"})
		return
	}
	var body struct {
		Confirm bool `json:"confirm"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&body); err != nil || !body.Confirm {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "send {\"confirm\":true} to purge the media cache"})
		return
	}
	removed, err := s.svc.mediaCache.Purge()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "could not purge the media cache"})
		return
	}
	s.auditAdmin(r, "cache.purge", "media-cache", "", strconv.Itoa(removed))
	log.Printf("media cache purged: %d blobs", removed)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "removed": removed, "cache": s.svc.mediaCache.Stats()})
}
