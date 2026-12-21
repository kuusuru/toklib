package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type prebufEntry struct {
	data  []byte
	total int64
	ct    string
}

// Prebuffer keeps the first bytes of upcoming videos in bounded RAM so swipes hit local memory.
type Prebuffer struct {
	mu         sync.Mutex
	m          map[string]*prebufEntry
	order      []string
	maxEntries int
	maxBytes   int64
}

func NewPrebuffer(entries int, bytes int64) *Prebuffer {
	if entries <= 0 {
		entries = 4
	}
	if bytes <= 0 {
		bytes = 1 << 20
	}
	return &Prebuffer{m: map[string]*prebufEntry{}, maxEntries: entries, maxBytes: bytes * int64(entries)}
}

func (p *Prebuffer) Get(id string) (*prebufEntry, bool) {
	if p == nil {
		return nil, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	e, ok := p.m[id]
	return e, ok
}

func (p *Prebuffer) Put(id string, e *prebufEntry) {
	if p == nil || e == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, exists := p.m[id]; !exists {
		p.order = append(p.order, id)
	}
	p.m[id] = e
	var total int64
	for _, k := range p.order {
		if x := p.m[k]; x != nil {
			total += int64(len(x.data))
		}
	}
	for (len(p.order) > p.maxEntries || total > p.maxBytes) && len(p.order) > 0 {
		old := p.order[0]
		p.order = p.order[1:]
		if x := p.m[old]; x != nil {
			total -= int64(len(x.data))
		}
		delete(p.m, old)
	}
}

func (p *Prebuffer) Count() int {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.m)
}

// prebufRange serves a request from a prebuffer entry when the requested bytes are already in RAM.
// ok=false means fall through to the upstream proxy path.
func prebufRange(e *prebufEntry, rangeHdr string) (status int, hdr http.Header, body []byte, ok bool) {
	if e == nil || len(e.data) == 0 || e.total <= 0 {
		return 0, nil, nil, false
	}
	ct := e.ct
	if !strings.HasPrefix(strings.ToLower(ct), "video/") {
		ct = "video/mp4"
	}
	h := http.Header{}
	h.Set("Content-Type", ct)
	h.Set("Accept-Ranges", "bytes")
	h.Set("Cache-Control", "private, max-age=300")
	full := func() (int, http.Header, []byte, bool) {
		if int64(len(e.data)) < e.total {
			return 0, nil, nil, false
		}
		h.Set("Content-Length", strconv.FormatInt(e.total, 10))
		return http.StatusOK, h, e.data, true
	}
	dec := DecideRange(rangeHdr)
	if dec.Forward == "" {
		return full()
	}
	ranges, valid := ParseRangeHeader(dec.Forward)
	if !valid || len(ranges) != 1 {
		return 0, nil, nil, false
	}
	start, end, sat := ResolveRange(ranges[0], e.total)
	if !sat {
		h.Set("Content-Range", "bytes */"+strconv.FormatInt(e.total, 10))
		return http.StatusRequestedRangeNotSatisfiable, h, nil, true
	}
	if start < 0 || end >= int64(len(e.data)) || end < start {
		return 0, nil, nil, false
	}
	h.Set("Content-Range", "bytes "+strconv.FormatInt(start, 10)+"-"+strconv.FormatInt(end, 10)+"/"+strconv.FormatInt(e.total, 10))
	h.Set("Content-Length", strconv.FormatInt(end-start+1, 10))
	return http.StatusPartialContent, h, e.data[start : end+1], true
}

func parseTotalFromRange(cr string) int64 {
	if i := strings.LastIndexByte(cr, '/'); i > 0 {
		if n, err := strconv.ParseInt(strings.TrimSpace(cr[i+1:]), 10, 64); err == nil {
			return n
		}
	}
	return 0
}

var errPrefetchSmall = errors.New("prefetch response smaller than requested")

// fillFromUpstream fetches the first p.maxBytes (per entry) of a video into memory via OpenMedia.
func (s *Service) fillPrefetch(ctx context.Context, id string, row ProxyStream) (*prebufEntry, error) {
	limit := s.cfg.PrefetchBytes
	if limit <= 0 {
		limit = 1 << 20
	}
	rangeHdr := "bytes=0-" + strconv.FormatInt(limit-1, 10)
	try := func(row ProxyStream) (*prebufEntry, int, error) {
		reqCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		resp, err := s.up.OpenMediaCookie(reqCtx, row.URL, http.MethodGet, rangeHdr, row.Cookie)
		if err != nil {
			return nil, 0, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusPartialContent && resp.StatusCode != http.StatusOK {
			return nil, resp.StatusCode, nil
		}
		data, rerr := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		if rerr != nil && len(data) == 0 {
			return nil, resp.StatusCode, rerr
		}
		if int64(len(data)) > limit {
			data = data[:limit]
		}
		total := parseTotalFromRange(resp.Header.Get("Content-Range"))
		if total == 0 {
			if cl := resp.Header.Get("Content-Length"); cl != "" {
				if n, _ := strconv.ParseInt(cl, 10, 64); n > 0 {
					total = n
				}
			}
		}
		if total == 0 && resp.StatusCode == http.StatusOK {
			total = int64(len(data))
		}
		if total <= 0 {
			return nil, resp.StatusCode, errPrefetchSmall
		}
		return &prebufEntry{data: data, total: total, ct: resp.Header.Get("Content-Type")}, resp.StatusCode, nil
	}
	entry, status, err := try(row)
	if err != nil || status == http.StatusForbidden || status == http.StatusUnauthorized || status == http.StatusGone {
		// Expired signed URL: refresh once via SSR resolve and retry.
		if fresh, ok, rerr := s.RefreshMediaKey(ctx, "v:"+id); rerr == nil && ok {
			entry, _, err = try(fresh)
		}
	}
	if err != nil {
		return nil, err
	}
	if entry == nil {
		return nil, errPrefetchSmall
	}
	s.pre.Put(id, entry)
	return entry, nil
}

// PrefetchVideo warms one video ID for the next episode, cheapest tier first: nothing if
// it is already hot on disk, a promote from the Telegram tier if it is there, and only
// then the RAM prebuffer fill from upstream. Singleflighted; safe to call often.
func (s *Service) PrefetchVideo(ctx context.Context, id string) error {
	id, ok := CanonicalVideoID(id)
	if !ok {
		return ErrBadInput
	}
	if s.pre == nil {
		return nil
	}
	if _, ok := s.pre.Get(id); ok {
		return nil
	}
	if s.mediaCache != nil {
		if _, hot, _ := s.mediaCache.store.Stat("v:" + id); hot {
			return nil
		}
		if s.mediaCache.cold != nil {
			meta, found, err := s.mediaCache.coldStat(ctx, "v:"+id)
			if err == nil && found && meta.Size > 0 {
				// Already archived: pull it into the hot cache instead of the network.
				s.mediaCache.enqueuePromote("v:" + id)
				return nil
			}
		}
	}
	_, err := s.prefetchFlight.Do("warm:"+id, func() (*prebufEntry, error) {
		if e, ok := s.pre.Get(id); ok {
			return e, nil
		}
		row, found, err := s.st.MediaGet("v:" + id)
		if err != nil || !found {
			return nil, ErrNotFound
		}
		return s.fillPrefetch(context.Background(), id, row)
	})
	return err
}
