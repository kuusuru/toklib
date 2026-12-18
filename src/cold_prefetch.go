package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
	"sync"
	"sync/atomic"
	"time"
)

// Defaults for the whole-drama cold upload. The queue is deliberately larger than a long
// drama (hundreds of episodes) so one started drama never drops, while a pathological list
// still has a hard bound and every drop is counted and logged.
const (
	defaultColdPrefetchWorkers = 2
	defaultColdPrefetchQueue   = 256
)

// ColdPrefetchStats is a snapshot of the whole-drama upload work.
type ColdPrefetchStats struct {
	Enqueued int64
	Uploaded int64
	Skipped  int64
	Dropped  int64
	Failed   int64
	Locked   int64
	Bytes    int64
}

// dramaColdPrefetch copies every episode of a started drama into the cold tier (tg-s3)
// in the background, so the next viewer reads it warm instead of paying the cold miss.
//
// It is separate from the per-fill upload in MediaCache on purpose: those episodes were
// never requested by anyone, so they are streamed upstream -> temp file -> cold PUT and
// never enter (or evict) the local hot cache. One trigger per drama per process, the
// bucket is checked (Stat) before every PUT, and the bounded queue reports every drop.
type dramaColdPrefetch struct {
	svc  *Service
	cold ColdBlobStore

	jobs    chan string
	workers int

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu      sync.Mutex
	started map[string]bool
	closed  bool

	enqueued atomic.Int64
	uploaded atomic.Int64
	skipped  atomic.Int64
	dropped  atomic.Int64
	failed   atomic.Int64
	locked   atomic.Int64
	bytes    atomic.Int64
}

func newDramaColdPrefetch(svc *Service, cold ColdBlobStore, workers, queue int) *dramaColdPrefetch {
	if workers <= 0 {
		workers = defaultColdPrefetchWorkers
	}
	if queue <= 0 {
		queue = defaultColdPrefetchQueue
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &dramaColdPrefetch{
		svc:     svc,
		cold:    cold,
		jobs:    make(chan string, queue),
		workers: workers,
		ctx:     ctx,
		cancel:  cancel,
		started: map[string]bool{},
	}
	p.wg.Add(workers)
	for i := 0; i < workers; i++ {
		go p.worker()
	}
	return p
}

func (p *dramaColdPrefetch) Stats() ColdPrefetchStats {
	if p == nil {
		return ColdPrefetchStats{}
	}
	return ColdPrefetchStats{
		Enqueued: p.enqueued.Load(),
		Uploaded: p.uploaded.Load(),
		Skipped:  p.skipped.Load(),
		Dropped:  p.dropped.Load(),
		Failed:   p.failed.Load(),
		Locked:   p.locked.Load(),
		Bytes:    p.bytes.Load(),
	}
}

// start schedules one drama exactly once per process. Later episodes of the same drama
// find it in started and do nothing.
func (p *dramaColdPrefetch) start(dramaID string) {
	if p == nil || dramaID == "" {
		return
	}
	p.mu.Lock()
	if p.started[dramaID] || p.closed {
		p.mu.Unlock()
		return
	}
	p.started[dramaID] = true
	p.wg.Add(1)
	p.mu.Unlock()
	go p.resolveAndEnqueue(dramaID)
}

// resolveAndEnqueue lists the drama's episodes (the same list the watch page uses) and
// pushes each video id into the bounded queue.
func (p *dramaColdPrefetch) resolveAndEnqueue(dramaID string) {
	defer p.wg.Done()
	ctx, cancel := context.WithTimeout(p.ctx, 2*time.Minute)
	defer cancel()
	ids := p.episodeIDs(ctx, dramaID)
	for _, id := range ids {
		select {
		case <-p.ctx.Done():
			return
		case p.jobs <- id:
			p.enqueued.Add(1)
		default:
			p.dropped.Add(1)
			log.Printf("cold prefetch drama %s: queue full, dropped episode %s", dramaID, id)
		}
	}
}

func (p *dramaColdPrefetch) episodeIDs(ctx context.Context, dramaID string) []string {
	meta := &Drama{ID: dramaID}
	ds, err := p.svc.DramaSeriesByID(ctx, dramaID, meta, false)
	if err != nil || ds == nil {
		log.Printf("cold prefetch drama %s: episode list unavailable: %v", dramaID, err)
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, part := range ds.Parts {
		id := part.Video.ID
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func (p *dramaColdPrefetch) worker() {
	defer p.wg.Done()
	for {
		select {
		case <-p.ctx.Done():
			return
		case id := <-p.jobs:
			p.process(id)
		}
	}
}

var urlPattern = regexp.MustCompile(`https?://\S+`)

// redactURLs strips any URL from a logged error: transport errors can embed the signed
// CDN media URL, which is a credential and must never reach the log.
func redactURLs(err error) string {
	if err == nil {
		return ""
	}
	return urlPattern.ReplaceAllString(err.Error(), "<url>")
}

// process uploads one episode unless the bucket already has it.
func (p *dramaColdPrefetch) process(id string) {
	key := "v:" + id
	_, exists, statErr := p.cold.Stat(key)
	if statErr == nil && exists {
		p.skipped.Add(1)
		return
	}
	if statErr != nil {
		// A transient HEAD error must not silently double-PUT: retry once, then upload
		// anyway, because the bytes are identical so an overwrite is harmless while a
		// skipped upload would stay cold for the rest of the session.
		select {
		case <-p.ctx.Done():
			return
		case <-time.After(200 * time.Millisecond):
		}
		if _, ok, err2 := p.cold.Stat(key); err2 == nil && ok {
			p.skipped.Add(1)
			return
		}
		log.Printf("cold prefetch %s: bucket HEAD failed (%s), uploading anyway", key, redactURLs(statErr))
	}
	// Explicit paid/locked guard: the serve path already refuses them first, and they have
	// no fetchable media, so never upload one even if a media row somehow exists.
	var v Video
	if _, _, ok, err := p.svc.st.CacheGet("video:"+id, &v); err == nil && ok && v.Paid {
		p.locked.Add(1)
		log.Printf("cold prefetch %s: paid episode, not uploaded", key)
		return
	}
	if err := p.upload(id, key); err != nil {
		p.failed.Add(1)
		log.Printf("cold prefetch upload %s failed: %s", key, redactURLs(err))
		return
	}
	p.uploaded.Add(1)
}

// upload streams one episode from upstream into a temp file, then PUTs it to the cold
// tier. It never touches the local hot cache.
func (p *dramaColdPrefetch) upload(id, key string) error {
	ctx := p.ctx
	row, found, err := p.svc.st.MediaGet(key)
	if err != nil {
		return err
	}
	if !found {
		if _, rerr := p.svc.ResolveVideo(ctx, id, false); rerr != nil {
			return rerr
		}
		row, found, err = p.svc.st.MediaGet(key)
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("no media row")
		}
	}
	resp, err := p.svc.up.OpenMediaCookie(ctx, row.URL, http.MethodGet, "", row.Cookie)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("upstream status %d", resp.StatusCode)
	}
	ct := mediaContentType(resp.Header.Get("Content-Type"))
	tmp, err := os.CreateTemp(p.svc.cfg.DataDir, "coldpre-*")
	if err != nil {
		return err
	}
	defer func() {
		tmp.Close()
		os.Remove(tmp.Name())
	}()
	size, err := io.Copy(tmp, resp.Body)
	if err != nil {
		return err
	}
	if size <= 0 {
		return fmt.Errorf("empty media")
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err := p.cold.PutObject(ctx, key, tmp, size, ct); err != nil {
		return err
	}
	p.bytes.Add(size)
	return nil
}

// close stops the workers. It is safe to call more than once.
func (p *dramaColdPrefetch) close() {
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	p.mu.Unlock()
	p.cancel()
	p.wg.Wait()
}
