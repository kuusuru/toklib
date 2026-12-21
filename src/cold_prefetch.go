package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand"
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
// coldStatTimeout bounds one background HEAD to the bucket.
const coldStatTimeout = 10 * time.Second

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

	jobs    chan coldJob
	workers int

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu         sync.Mutex
	started    map[string]bool
	tickets    map[string]*dramaTicket
	startTimes []time.Time
	closed     bool

	// resolveVideo is the re-resolve used when a stored media URL has expired. Nil means
	// the normal force-refresh path; a test can replace it to count the calls.
	resolveVideo func(ctx context.Context, id string) (*Video, error)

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
		jobs:    make(chan coldJob, queue),
		workers: workers,
		ctx:     ctx,
		cancel:  cancel,
		started: map[string]bool{},
		tickets: map[string]*dramaTicket{},
	}
	p.wg.Add(workers)
	for i := 0; i < workers; i++ {
		go p.worker()
	}
	return p
}

// coldJob is one episode upload plus the drama it belongs to, so the archive ledger can
// record both without a second lookup.
type coldJob struct {
	episodeID string
	dramaID   string
}

// dramaTicket closes when every job enqueued for one drama has been processed, so the
// archive sweep can move to the next drama without racing the bounded queue.
type dramaTicket struct {
	remaining atomic.Int64
	done      chan struct{}
	once      sync.Once
}

func (t *dramaTicket) finish() {
	if t.remaining.Add(-1) <= 0 {
		t.once.Do(func() { close(t.done) })
	}
}

// waitDrama blocks until the drama's enqueued episodes are processed or ctx ends.
func (p *dramaColdPrefetch) waitDrama(ctx context.Context, dramaID string) {
	p.mu.Lock()
	t := p.tickets[dramaID]
	p.mu.Unlock()
	if t == nil {
		return
	}
	select {
	case <-t.done:
	case <-ctx.Done():
	}
}

// forget clears the once-per-process marks for a finished drama, so a later maintenance
// pass can re-resolve it and pick up episodes that appeared since.
func (p *dramaColdPrefetch) forget(dramaID string) {
	p.mu.Lock()
	delete(p.started, dramaID)
	delete(p.tickets, dramaID)
	p.mu.Unlock()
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

// maxStartsPerMinute bounds how many dramas one process pre-warms per minute, so an
// unauthenticated bookmark save cannot fan out into unlimited background uploads.
const maxStartsPerMinute = 6

// allowStart applies the per-minute cap. Caller holds p.mu.
func (p *dramaColdPrefetch) allowStart(now time.Time) bool {
	cut := now.Add(-time.Minute)
	i := 0
	for i < len(p.startTimes) && p.startTimes[i].Before(cut) {
		i++
	}
	p.startTimes = p.startTimes[i:]
	if len(p.startTimes) >= maxStartsPerMinute {
		return false
	}
	p.startTimes = append(p.startTimes, now)
	return true
}

// start schedules one drama exactly once per process. Later episodes of the same drama
// find it in started and do nothing; a burst of distinct dramas is capped per minute.
// It reports whether the drama was actually scheduled.
func (p *dramaColdPrefetch) start(dramaID string) bool {
	return p.startDrama(dramaID, false)
}

// startServer is start without the per-minute cap: the archive sweep is server-initiated
// and paced by the upload itself, unlike the viewer-triggered prefetch.
func (p *dramaColdPrefetch) startServer(dramaID string) bool {
	return p.startDrama(dramaID, true)
}

func (p *dramaColdPrefetch) startDrama(dramaID string, server bool) bool {
	if p == nil || dramaID == "" {
		return false
	}
	p.mu.Lock()
	if p.started[dramaID] || p.closed {
		p.mu.Unlock()
		return false
	}
	if !server && !p.allowStart(time.Now()) {
		p.mu.Unlock()
		log.Printf("cold prefetch drama %s: start rate limit reached, not warming now", dramaID)
		return false
	}
	t := &dramaTicket{done: make(chan struct{})}
	p.started[dramaID] = true
	p.tickets[dramaID] = t
	p.wg.Add(1)
	p.mu.Unlock()
	go p.resolveAndEnqueue(dramaID, t)
	return true
}

func (p *dramaColdPrefetch) ticketFor(dramaID string) *dramaTicket {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.tickets[dramaID]
}

// resolveAndEnqueue lists the drama's episodes (the same list the watch page uses), keeps
// only the ones the archive ledger still needs, and pushes each video id into the bounded
// queue.
func (p *dramaColdPrefetch) resolveAndEnqueue(dramaID string, t *dramaTicket) {
	defer p.wg.Done()
	ctx, cancel := context.WithTimeout(p.ctx, 2*time.Minute)
	defer cancel()
	ids := p.episodeIDs(ctx, dramaID)
	if p.svc != nil && p.svc.st != nil {
		todo, err := p.svc.st.ArchiveBeginDrama(dramaID, ids, time.Now())
		if err != nil {
			log.Printf("cold archive %s: ledger unavailable, uploading the full list: %v", dramaID, err)
		} else {
			ids = todo
		}
	}
	t.remaining.Store(int64(len(ids)))
	if len(ids) == 0 {
		t.once.Do(func() { close(t.done) })
		return
	}
	for _, id := range ids {
		select {
		case <-p.ctx.Done():
			t.finish()
			return
		case p.jobs <- coldJob{episodeID: id, dramaID: dramaID}:
			p.enqueued.Add(1)
		default:
			p.dropped.Add(1)
			log.Printf("cold prefetch drama %s: queue full, dropped episode %s", dramaID, id)
			p.markArchive(id, dramaID, archiveFailed, 0, "queue full")
			t.finish()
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
		case job := <-p.jobs:
			p.process(job)
			if t := p.ticketFor(job.dramaID); t != nil {
				t.finish()
			}
		}
	}
}

// markArchive records one episode outcome in the permanent ledger. A ledger failure is
// logged, never allowed to break the upload path.
func (p *dramaColdPrefetch) markArchive(episodeID, dramaID, status string, size int64, errText string) {
	if p.svc == nil || p.svc.st == nil {
		return
	}
	if err := p.svc.st.ArchiveMark(episodeID, dramaID, status, size, errText, time.Now()); err != nil {
		log.Printf("cold archive %s: ledger write failed: %v", episodeID, err)
	}
}

// errPaidEpisode marks a paid/locked episode the background uploader must never fetch.
var errPaidEpisode = errors.New("paid episode")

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
func (p *dramaColdPrefetch) process(job coldJob) {
	id := job.episodeID
	key := "v:" + id
	statCtx, statCancel := context.WithTimeout(p.ctx, coldStatTimeout)
	_, exists, statErr := p.cold.Stat(statCtx, key)
	statCancel()
	if statErr == nil && exists {
		p.skipped.Add(1)
		p.markArchive(id, job.dramaID, archiveSkipped, 0, "")
		return
	}
	if statErr != nil {
		// A transient HEAD error must not silently double-PUT. Retry with backoff; only
		// if the bucket still cannot be read do we upload anyway, because the bytes are
		// identical so an overwrite is harmless while a skip would stay cold all session.
		retried := false
		for _, wait := range []time.Duration{200 * time.Millisecond, 400 * time.Millisecond} {
			select {
			case <-p.ctx.Done():
				return
			case <-time.After(wait):
			}
			retryCtx, retryCancel := context.WithTimeout(p.ctx, coldStatTimeout)
			_, ok, err2 := p.cold.Stat(retryCtx, key)
			retryCancel()
			if err2 == nil {
				retried = true
				if ok {
					p.skipped.Add(1)
					p.markArchive(id, job.dramaID, archiveSkipped, 0, "")
					return
				}
				break
			}
		}
		log.Printf("cold prefetch %s: bucket HEAD failed (%s), uploading anyway (retried=%v)", key, redactURLs(statErr), retried)
	}
	size, err := p.upload(id, key, job.dramaID)
	if err != nil {
		if errors.Is(err, errPaidEpisode) {
			p.locked.Add(1)
			p.markArchive(id, job.dramaID, archiveLocked, 0, "")
			log.Printf("cold prefetch %s: paid episode, not uploaded", key)
			return
		}
		p.failed.Add(1)
		p.markArchive(id, job.dramaID, archiveFailed, 0, redactURLs(err))
		log.Printf("cold prefetch upload %s failed: %s", key, redactURLs(err))
		return
	}
	p.uploaded.Add(1)
	p.markArchive(id, job.dramaID, archiveDone, size, "")
}

// upstreamStatusError is an upstream media answer with a status we can act on.
type upstreamStatusError struct{ status int }

func (e *upstreamStatusError) Error() string { return fmt.Sprintf("upstream status %d", e.status) }

// expiredMediaStatus reports whether an upstream status means the stored URL signature
// died (the episode is still there) rather than the episode being gone.
func expiredMediaStatus(code int) bool {
	return code == http.StatusForbidden || code == http.StatusUnauthorized || code == http.StatusGone
}

// Retry knobs for a Telegram rate limit. Variables so a test can shorten them.
var (
	coldFloodBaseDelay = 2 * time.Second
	coldFloodMaxDelay  = 2 * time.Minute
	coldFloodAttempts  = 5
)

// coldBackoff is the delay before the next upload attempt: Retry-After when the server
// sent one, else exponential from the base, always with jitter, always capped.
func coldBackoff(attempt int, retryAfter time.Duration) time.Duration {
	if retryAfter > 0 {
		d := retryAfter + time.Duration(rand.Int63n(int64(retryAfter/4)+1))
		if d > coldFloodMaxDelay {
			d = coldFloodMaxDelay
		}
		return d
	}
	d := coldFloodBaseDelay << attempt
	if d > coldFloodMaxDelay {
		d = coldFloodMaxDelay
	}
	half := d / 2
	return half + time.Duration(rand.Int63n(int64(half)+1))
}

// resolveRefresh re-resolves one episode through the normal resolve path.
func (p *dramaColdPrefetch) resolveRefresh(ctx context.Context, id string) (*Video, error) {
	if p.resolveVideo != nil {
		return p.resolveVideo(ctx, id)
	}
	return p.svc.ResolveVideo(ctx, id, true)
}

// upload streams one episode from upstream into a temp file, then PUTs it to the cold
// tier. It never touches the local hot cache.
//
// Two failures are retried instead of recorded as final:
//   - an expired media URL (403/401/410): the episode is re-resolved once, then the
//     upload is retried with the fresh URL;
//   - a Telegram rate limit (429/503, or a flood-wait): exponential backoff with jitter,
//     honouring Retry-After, capped, and every attempt is written to the ledger.
func (p *dramaColdPrefetch) upload(id, key, dramaID string) (int64, error) {
	ctx := p.ctx
	// Resolve metadata first when it is not cached, so the paid check below sees the real
	// row: a paid episode has no media and must never be fetched, even if it was enqueued
	// before anything knew it was paid.
	var v Video
	_, _, videoKnown, _ := p.svc.st.CacheGet("video:"+id, &v)
	if !videoKnown {
		if _, rerr := p.svc.ResolveVideo(ctx, id, false); rerr != nil {
			return 0, rerr
		}
		_, _, videoKnown, _ = p.svc.st.CacheGet("video:"+id, &v)
	}
	if videoKnown && v.Paid {
		return 0, errPaidEpisode
	}

	reResolved := false
	floodAttempts := 0
	for {
		row, found, err := p.svc.st.MediaGet(key)
		if err != nil {
			return 0, err
		}
		if !found {
			return 0, fmt.Errorf("no media row")
		}
		size, err := p.uploadOnce(ctx, key, row)
		if err == nil {
			return size, nil
		}

		var us *upstreamStatusError
		if errors.As(err, &us) && expiredMediaStatus(us.status) && !reResolved {
			reResolved = true
			log.Printf("cold archive %s: upstream %d on the stored URL, re-resolving the episode once", key, us.status)
			p.markArchive(id, dramaID, archivePending, 0, fmt.Sprintf("upstream %d on the stored URL, re-resolved", us.status))
			if _, rerr := p.resolveRefresh(ctx, id); rerr != nil {
				return 0, fmt.Errorf("re-resolve after upstream %d: %w", us.status, rerr)
			}
			continue
		}
		var cr *ColdRetryError
		if errors.As(err, &cr) && floodAttempts < coldFloodAttempts {
			wait := coldBackoff(floodAttempts, cr.RetryAfter)
			floodAttempts++
			log.Printf("cold archive %s: tg-s3 %d, attempt %d/%d after %s", key, cr.Status, floodAttempts, coldFloodAttempts, wait.Round(time.Millisecond))
			p.markArchive(id, dramaID, archiveFailed, 0, fmt.Sprintf("tg-s3 %d, retry %d in %s", cr.Status, floodAttempts, wait.Round(time.Millisecond)))
			select {
			case <-ctx.Done():
				return 0, ctx.Err()
			case <-time.After(wait):
			}
			continue
		}
		return 0, err
	}
}

// uploadOnce is one fetch-and-PUT of an episode with the media row as it is now.
func (p *dramaColdPrefetch) uploadOnce(ctx context.Context, key string, row ProxyStream) (int64, error) {
	resp, err := p.svc.up.OpenMediaCookie(ctx, row.URL, http.MethodGet, "", row.Cookie)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, &upstreamStatusError{status: resp.StatusCode}
	}
	ct := mediaContentType(resp.Header.Get("Content-Type"))
	tmp, err := os.CreateTemp(p.svc.cfg.DataDir, "coldpre-*")
	if err != nil {
		return 0, err
	}
	defer func() {
		tmp.Close()
		os.Remove(tmp.Name())
	}()
	size, err := io.Copy(tmp, resp.Body)
	if err != nil {
		return 0, err
	}
	if size <= 0 {
		return 0, fmt.Errorf("empty media")
	}
	if err := tmp.Close(); err != nil {
		return 0, err
	}
	// Scrub the recorder's metadata out of an MP4 before it becomes the permanent copy.
	// The scrub is conservative and a no-op when it cannot remove a box without breaking
	// chunk offsets; a failure never blocks the archive.
	if p.svc.cfg != nil && p.svc.cfg.HQScrub && isMP4Content(ct, tmp.Name()) {
		if removed, serr := scrubMP4Metadata(tmp.Name()); serr != nil {
			log.Printf("cold archive %s: metadata scrub skipped: %v", key, serr)
		} else if removed > 0 {
			log.Printf("cold archive %s: scrubbed %d metadata bytes", key, removed)
			if st, serr := os.Stat(tmp.Name()); serr == nil {
				size = st.Size()
			}
		}
	}
	body, err := os.Open(tmp.Name())
	if err != nil {
		return 0, err
	}
	defer body.Close()
	if err := p.cold.PutObject(ctx, key, body, size, ct); err != nil {
		return 0, err
	}
	p.bytes.Add(size)
	return size, nil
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
