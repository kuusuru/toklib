package main

import (
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// rateLimiter is a small in-memory sliding-window counter per key. The clock is
// injectable so tests can advance time without sleeping.
type rateLimiter struct {
	mu     sync.Mutex
	limit  int
	window time.Duration
	now    func() time.Time
	// hits maps key -> timestamps of recent requests inside the window.
	hits map[string][]time.Time
}

func newRateLimiter(limit int, window time.Duration, now func() time.Time) *rateLimiter {
	if now == nil {
		now = time.Now
	}
	return &rateLimiter{limit: limit, window: window, now: now, hits: map[string][]time.Time{}}
}

// allow records one hit and reports whether it fits the limit, plus seconds until
// the oldest hit leaves the window when it does not.
func (l *rateLimiter) allow(key string) (bool, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	cutoff := now.Add(-l.window)
	kept := l.hits[key][:0]
	for _, t := range l.hits[key] {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= l.limit {
		l.hits[key] = kept
		retry := int(kept[0].Add(l.window).Sub(now).Seconds()) + 1
		if retry < 1 {
			retry = 1
		}
		if retry > int(l.window.Seconds()) {
			retry = int(l.window.Seconds())
		}
		return false, retry
	}
	l.hits[key] = append(kept, now)
	// Lazy pruning: drop keys whose newest hit is already out of the window.
	for k, ts := range l.hits {
		if len(ts) == 0 || !ts[len(ts)-1].After(cutoff) {
			delete(l.hits, k)
		}
	}
	return true, 0
}

// rateLimitKey picks the client IP: CF-Connecting-IP only when the direct peer is
// loopback (the tunnel), else the RemoteAddr host.
func rateLimitKey(r *http.Request) string {
	if loopbackRequest(r) {
		if ip := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); ip != "" {
			return ip
		}
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

func isExpensivePath(path string) bool {
	for _, prefix := range []string{"/api/video/", "/api/episodes/", "/api/prefetch/", "/api/catalog/search", "/api/v1/video/", "/api/v1/episodes/", "/api/v1/prefetch/", "/api/v1/catalog/search", "/media/"} {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

// Server rate-limit buckets. Zero value = not built yet; build lazily in Handler
// so tests can swap the clock via setRateLimitClock.
type serverRateLimits struct {
	now       func() time.Time
	general   *rateLimiter
	expensive *rateLimiter
	media     *rateLimiter
	admin     *rateLimiter
	// contact is the public support form: a handful of messages per address,
	// not one per page load.
	contact *rateLimiter
}

func (s *Server) rateLimits() *serverRateLimits {
	if s.rl == nil {
		s.rl = newServerRateLimits(time.Now)
	}
	return s.rl
}

func newServerRateLimits(now func() time.Time) *serverRateLimits {
	return &serverRateLimits{
		now:       now,
		general:   newRateLimiter(300, time.Minute, now),
		expensive: newRateLimiter(60, time.Minute, now),
		// Posters/media (/s/{kind}/{id}) fire dozens per page view; keep them off
		// the general budget so scrolling does not starve page/API requests.
		media: newRateLimiter(1200, time.Minute, now),
		// The admin area is no longer exempt (A10): a tighter bucket protects
		// login and mutations from brute force without starving normal use.
		admin: newRateLimiter(120, time.Minute, now),
		// One ticket per few minutes per address keeps the inbox readable.
		contact: newRateLimiter(5, 10*time.Minute, now),
	}
}

func (s *Server) setRateLimitClock(now func() time.Time) {
	s.rl = newServerRateLimits(now)
}

func (s *Server) rateLimit(w http.ResponseWriter, r *http.Request) bool {
	// Exempt only direct loopback clients (tests, ops). Tunnel traffic arrives from
	// loopback too (cloudflared on the same host) but carries CF-Connecting-IP, and
	// must be limited per real visitor.
	if (loopbackRequest(r) && strings.TrimSpace(r.Header.Get("CF-Connecting-IP")) == "") ||
		strings.HasPrefix(r.URL.Path, "/static/") {
		return true
	}
	rl := s.rateLimits()
	bucket := rl.general
	switch {
	case strings.HasPrefix(r.URL.Path, "/s/"):
		bucket = rl.media
	case strings.HasPrefix(r.URL.Path, "/admin"):
		bucket = rl.admin
	case isExpensivePath(r.URL.Path):
		bucket = rl.expensive
	}
	ok, retry := bucket.allow(rateLimitKey(r))
	if !ok {
		w.Header().Set("Retry-After", strconv.Itoa(retry))
		http.Error(w, "too many requests", http.StatusTooManyRequests)
		return false
	}
	return true
}
