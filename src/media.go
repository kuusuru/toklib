package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"golang.org/x/image/draw"
)

// mediaIsPaid reports whether cached video metadata marks this id paid/locked. It is checked
// before the media cache and before any upstream fetch.
func (s *Server) mediaIsPaid(id string) bool {
	var v Video
	if _, _, ok, err := s.st.CacheGet("video:"+id, &v); err == nil && ok && v.Paid {
		return true
	}
	return false
}

// mediaNotFound is used for missing and paid/locked media: never cacheable anywhere.
func mediaNotFound(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, "media not found", http.StatusNotFound)
}

// mediaRefreshTimeout bounds one repair of a denied media row; mediaRefreshWait bounds how
// long a playback request waits for it. The repair keeps running in the background after
// that, so the player's Retry finds the fresh row.
var (
	mediaRefreshTimeout = 20 * time.Second
	mediaRefreshWait    = 8 * time.Second
)

// mediaDenied reports the upstream answers that mean the URL/cookie pair is no longer
// accepted, as opposed to a transport error or a server fault.
func mediaDenied(status int) bool {
	return status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusGone
}

// mediaUnavailable is the final answer when neither the hot cache, the cold tier nor a
// repaired upstream URL could serve the episode. The header lets the player show an
// unavailable state instead of a dead video element.
func mediaUnavailable(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Toklib-Media", "unavailable")
	http.Error(w, "this episode is unavailable right now", http.StatusNotFound)
}

// videoCacheControl keeps every playback answer out of shared caches: the URL is
// short-lived and session-bound, so a cached 200 would outlive its expiry (V4).
func videoCacheControl(_ int) string {
	return "private, no-store"
}

// imageCacheControl covers avatars (kind a): a profile picture can change, so the
// browser keeps it one day and revalidates with the strong ETag.
const imageCacheControl = "public, max-age=86400, s-maxage=604800, stale-while-revalidate=86400"

// posterCacheControl covers drama and episode covers (kinds d, c). A poster for one
// id and ?w= width is deterministic bytes from the stored master, so the browser may
// keep it a week without revalidating (the edge already does via s-maxage). Errors
// stay no-store (mediaNotFound/mediaUnavailable), and ?w= variants never upscale.
const posterCacheControl = "public, max-age=604800, s-maxage=604800, immutable"

func imageCacheControlFor(kind string) string {
	if kind == "d" || kind == "c" {
		return posterCacheControl
	}
	return imageCacheControl
}

// cloudflareImageCacheControl only controls the Cloudflare edge; set on validated
// 200 poster responses for /s/d/* and /s/c/*, never on avatars or video.
const cloudflareImageCacheControl = "public, max-age=604800, stale-while-revalidate=86400"

func setPosterCDNHeaders(w http.ResponseWriter, kind string) {
	if kind == "d" || kind == "c" {
		w.Header().Set("Cloudflare-CDN-Cache-Control", cloudflareImageCacheControl)
	}
}

// serveImageBytes writes cached or freshly fetched image bytes with a strong
// ETag (sha256) and honours If-None-Match.
func serveImageBytes(w http.ResponseWriter, r *http.Request, kind, ct string, b []byte) {
	h := w.Header()
	if ct == "" {
		ct = "image/jpeg"
	}
	h.Set("Content-Type", ct)
	h.Set("Cache-Control", imageCacheControlFor(kind))
	sum := sha256.Sum256(b)
	etag := `"` + hex.EncodeToString(sum[:]) + `"`
	h.Set("ETag", etag)
	h.Set("Content-Length", strconv.Itoa(len(b)))
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	setPosterCDNHeaders(w, kind)
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(b)
	}
}

func etagMatches(inm, etag string) bool {
	for _, raw := range strings.Split(inm, ",") {
		tag := strings.TrimPrefix(strings.TrimSpace(raw), "W/")
		if tag == etag || tag == "*" {
			return true
		}
	}
	return false
}

// serveImageCached buffers one small image so it can carry a strong content ETag and a public
// CDN policy. Images are not session-dependent: the same id always proxies the same cover/avatar.
func serveImageCached(w http.ResponseWriter, r *http.Request, kind string, resp *http.Response, ct string, maxBytes int64) bool {
	if resp.StatusCode != http.StatusOK {
		return false
	}
	if maxBytes <= 0 {
		maxBytes = 8 << 20
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		http.Error(w, "upstream media unavailable", http.StatusBadGateway)
		return true
	}
	h := w.Header()
	h.Set("Content-Type", ct)
	h.Set("Cache-Control", imageCacheControlFor(kind))
	if int64(len(b)) <= maxBytes {
		sum := sha256.Sum256(b)
		etag := `"` + hex.EncodeToString(sum[:]) + `"`
		h.Set("ETag", etag)
		h.Set("Content-Length", strconv.Itoa(len(b)))
		if etagMatches(r.Header.Get("If-None-Match"), etag) {
			w.WriteHeader(http.StatusNotModified)
			return true
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(b)
		return true
	}
	// Too large for an ETag buffer: stream what was read plus the rest, without a content length.
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b)
	_, _ = io.Copy(w, resp.Body)
	return true
}

func (s *Server) handleMedia(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	kind, id, ok := r.PathValue("kind"), r.PathValue("id"), false
	if kind == "a" {
		// Admin avatars are served exclusively via GET /s/a/{id} (adminOnly, where PathValue("kind") == "").
		mediaNotFound(w)
		return
	}
	if kind == "" {
		kind = "a" // registered as GET /s/a/{id}
	}
	switch kind {
	case "v", "c", "d":
		id, ok = CanonicalVideoID(id)
	case "a":
		id, ok = ValidHandle(id)
	}
	if !ok {
		mediaNotFound(w)
		return
	}
	// The signed link is the per-user gate on video: verify it before any cache
	// lookup, prebuffer, cold tier or upstream resolve (V2, V5, V6).
	if kind == "v" {
		w.Header().Set("Cloudflare-CDN-Cache-Control", "no-store")
		if !s.verifyMediaSignature(r, id) {
			mediaNotFound(w)
			return
		}
	}
	// Paid/locked videos are rejected before any cache lookup or upstream fetch. A media row
	// should never exist for them, but the cached video metadata is authoritative if one does.
	if kind == "v" && s.mediaIsPaid(id) {
		mediaNotFound(w)
		return
	}
	key := kind + ":" + id
	row, found, err := s.st.MediaGet(key)
	if err == nil && !found {
		ctx, cancel := context.WithTimeout(r.Context(), 50*time.Second)
		if kind == "a" {
			_, _ = s.svc.ResolveCreator(ctx, id, false)
		} else if kind == "d" {
			_, _ = s.svc.DramaByID(ctx, id, true)
		} else {
			_, _ = s.svc.ResolveVideo(ctx, id, false)
		}
		cancel()
		row, found, err = s.st.MediaGet(key)
	}
	if err != nil || !found {
		mediaNotFound(w)
		return
	}
	if kind == "v" && s.mediaIsPaid(id) {
		mediaNotFound(w)
		return
	}
	if kind != "v" && s.serveDiskImage(w, r, kind, id, key, row) {
		return
	}
	// Playback of any episode starts its drama: schedule the whole drama for cold-tier
	// upload once (the prefetcher dedupes per drama and runs in the background).
	if kind == "v" {
		var v Video
		if _, _, ok, err := s.st.CacheGet("video:"+id, &v); err == nil && ok && v.DramaID != "" {
			s.svc.StartDramaColdPrefetch(v.DramaID)
		}
	}
	rangeHdr := r.Header.Get("Range")
	if kind == "v" && s.svc.pre != nil {
		if e, hit := s.svc.pre.Get(id); hit {
			if status, hdr, body, ok := prebufRange(e, rangeHdr); ok {
				for k, vv := range hdr {
					for _, x := range vv {
						w.Header().Add(k, x)
					}
				}
				w.WriteHeader(status)
				if r.Method != http.MethodHead && len(body) > 0 {
					_, _ = w.Write(body)
				}
				return
			}
		}
	}
	// Disk hot cache: a committed file serves every range locally; a miss streams upstream
	// once into the cache while serving this request from the growing file.
	if kind == "v" && s.svc.mediaCache != nil {
		fetch := func(ctx context.Context) (*http.Response, error) {
			return s.up.OpenMediaCookie(ctx, row.URL, http.MethodGet, "", row.Cookie)
		}
		if s.svc.mediaCache.Serve(w, r, id, fetch) {
			return
		}
	}
	dec := DecideRange(r.Header.Get("Range"))
	mediaURL := row.URL
	resp, err := s.up.OpenMediaCookie(r.Context(), mediaURL, r.Method, dec.Forward, row.Cookie)
	if err != nil {
		http.Error(w, "upstream media unavailable", http.StatusBadGateway)
		return
	}
	if mediaDenied(resp.StatusCode) {
		resp.Body.Close()
		log.Printf("media %s denied upstream (%d); repairing", key, resp.StatusCode)
		// Durable guard 1: the Telegram tier may hold the episode, or may have received
		// it since the first check, so try it once more before repairing the URL.
		if kind == "v" && s.svc.mediaCache != nil && s.svc.mediaCache.TryCold(w, r, id) {
			return
		}
		// Durable guard 2: repair the media row once and retry the upstream, so this
		// request can still play. The repair is singleflighted with the async path and
		// keeps running after mediaRefreshWait, so Retry picks up the fresh row.
		done := make(chan struct{}, 1)
		go func() {
			_, _ = s.svc.prefetchFlight.Do("refresh:"+key, func() (*prebufEntry, error) {
				rctx, cancel := context.WithTimeout(context.Background(), mediaRefreshTimeout)
				defer cancel()
				_, _, rerr := s.svc.RefreshMediaKey(rctx, key)
				return nil, rerr
			})
			done <- struct{}{}
		}()
		select {
		case <-done:
		case <-time.After(mediaRefreshWait):
		}
		if fresh, ok, ferr := s.st.MediaGet(key); ferr == nil && ok && fresh.URL != "" && fresh.URL != mediaURL {
			mediaURL, row = fresh.URL, fresh
			resp, err = s.up.OpenMediaCookie(r.Context(), mediaURL, r.Method, dec.Forward, row.Cookie)
		}
		if err != nil || mediaDenied(resp.StatusCode) {
			if resp != nil {
				resp.Body.Close()
			}
			s.svc.RefreshMediaKeyAsync(key)
			mediaUnavailable(w)
			return
		}
	}
	defer resp.Body.Close()

	cr := resp.Header.Get("Content-Range")
	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable && cr == "" {
		// RFC 9110 416 must carry "Content-Range: bytes */<total>"; probe one byte to learn the total.
		if probe, perr := s.up.OpenMediaCookie(r.Context(), mediaURL, http.MethodGet, "bytes=0-0", row.Cookie); perr == nil {
			pcr := probe.Header.Get("Content-Range")
			probe.Body.Close()
			if i := strings.LastIndexByte(pcr, '/'); i > 0 {
				cr = "bytes */" + pcr[i+1:]
			}
		}
	}

	h := w.Header()
	ct := resp.Header.Get("Content-Type")
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		okCT, defaultCT := strings.HasPrefix(strings.ToLower(ct), "image/"), "image/jpeg"
		if kind == "v" {
			okCT, defaultCT = strings.HasPrefix(strings.ToLower(ct), "video/"), "video/mp4"
		}
		if !okCT {
			ct = defaultCT
		}
	}
	if kind != "v" && serveImageCached(w, r, kind, resp, ct, s.svc.cfg.MaxBodyBytes) {
		return
	}
	cacheControl := videoCacheControl(resp.StatusCode)
	for k, v := range map[string]string{"Content-Type": ct, "Content-Length": resp.Header.Get("Content-Length"), "Content-Range": cr, "Accept-Ranges": resp.Header.Get("Accept-Ranges"), "Cache-Control": cacheControl} {
		if v != "" {
			h.Set(k, v)
		}
	}
	if h.Get("Accept-Ranges") == "" && (resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusPartialContent) {
		h.Set("Accept-Ranges", "bytes")
	}
	w.WriteHeader(resp.StatusCode)
	if r.Method != http.MethodHead {
		_, _ = io.Copy(w, resp.Body)
	}
}

// serveDiskImage serves a poster/avatar from the disk image cache, or fetches
// it once on the image pool and caches it. It returns false only when there is
// no disk cache configured, letting the generic path take over.
// posterWidth returns an allowlisted ?w= variant, or 0 for missing/unknown w,
// which keeps the current byte-for-byte behaviour.
func posterWidth(r *http.Request) int {
	w, err := strconv.Atoi(r.URL.Query().Get("w"))
	if err != nil {
		return 0
	}
	switch w {
	case 96, 240, 320, 480, 720, 1080:
		return w
	}
	return 0
}

// posterVariantQuality maps a variant width to its starting JPEG quality and
// byte budget. Oversized encodes drop quality by 7 per retry, floor 45.
func posterVariantQuality(w int) (quality, budget int) {
	switch w {
	case 96:
		return 72, 8 << 10
	case 240:
		return 72, 32 << 10
	case 320:
		return 72, 40 << 10
	case 480:
		return 72, 60 << 10
	case 720:
		return 72, 150 << 10
	case 1080:
		return 78, 250 << 10
	}
	return 0, 0
}

// resizeJPEG downscales a JPEG to at most w wide (never upscales), re-encoding
// until it fits the budget or quality hits the floor. Non-JPEG or undecodable
// input falls back to the original bytes.
func resizeJPEG(b []byte, w int) []byte {
	src, err := jpeg.Decode(bytes.NewReader(b))
	if err != nil {
		return b
	}
	sb := src.Bounds()
	if sb.Dx() <= w {
		return b
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, sb.Dy()*w/sb.Dx()))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, sb, draw.Over, nil)
	quality, budget := posterVariantQuality(w)
	var out []byte
	for {
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: quality}); err != nil {
			return b
		}
		out = buf.Bytes()
		if len(out) <= budget || quality <= 45 {
			return out
		}
		quality -= 7
	}
}

// posterFetchCap is the read limit for poster fetches: upstream covers can be
// 8.6-9.7MB, above the generic MaxBodyBytes (8MiB), so posters are fetched
// with headroom and then compressed instead of 404ing on the cap.
const posterFetchCap int64 = 16 << 20

// compressPosterMaster re-encodes a poster as a permanent master: at most
// 1080 wide (never upscale), JPEG q78, quality dropping by 7 until <=250KB
// or the floor of 45. Already-small posters are returned unchanged.
func compressPosterMaster(b []byte) []byte {
	src, err := jpeg.Decode(bytes.NewReader(b))
	isJPEG := err == nil
	if !isJPEG {
		// Upstream covers are often PNG (2048x2730): decode those too, so
		// they compress to a JPEG master instead of passing through whole.
		src, err = png.Decode(bytes.NewReader(b))
	}
	if err != nil {
		return b
	}
	sb := src.Bounds()
	if isJPEG && sb.Dx() <= 1080 && int64(len(b)) <= 250<<10 {
		return b
	}
	var dst image.Image = src
	if sb.Dx() > 1080 {
		scaled := image.NewRGBA(image.Rect(0, 0, 1080, sb.Dy()*1080/sb.Dx()))
		draw.CatmullRom.Scale(scaled, scaled.Bounds(), src, sb, draw.Over, nil)
		dst = scaled
	}
	quality := 78
	for {
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: quality}); err != nil {
			return b
		}
		if buf.Len() <= 250<<10 || quality <= 45 {
			return buf.Bytes()
		}
		quality -= 7
	}
}

// servePosterMaster serves a stored compressed master, resizing via the
// existing ?w= path when a variant was requested. Returns false on a miss.
func (s *Server) servePosterMaster(w http.ResponseWriter, r *http.Request, kind, key, cacheKey string, variantW int) bool {
	if s.svc.posterStore == nil {
		return false
	}
	master := s.svc.posterStore.get(key)
	if master == nil {
		return false
	}
	out := master
	if variantW > 0 {
		out = resizeJPEG(master, variantW)
		if s.svc.imageCache != nil {
			_ = s.svc.imageCache.put(cacheKey, out)
		}
	}
	serveImageBytes(w, r, kind, "image/jpeg", out)
	return true
}

// serveEpisodeCoverFallback resolves a drama's first episode and serves its
// cover under the drama's disk-cache key. Returns false (caller passes the
// original answer through) when the drama/episode/cover cannot be resolved.
func (s *Server) serveEpisodeCoverFallback(w http.ResponseWriter, r *http.Request, id, key, cacheKey string, variantW int) bool {
	ctx, cancel := context.WithTimeout(r.Context(), mediaRefreshTimeout)
	defer cancel()
	d, err := s.svc.DramaByID(ctx, id, false)
	if err != nil || d == nil || d.FirstEpisodeID == "" {
		if d2, err2 := s.svc.DramaByID(ctx, id, true); err2 == nil && d2 != nil {
			d = d2
		}
	}
	epID := ""
	if d != nil {
		epID = d.FirstEpisodeID
	}
	if epID == "" {
		// Cached drama rows often carry no first_episode_id (the detail
		// payload does not carry it). Derive it from the episode list,
		// first page, first video, in episode order.
		if ex, eerr := s.up.CollectDramaEpisodes(ctx, id); eerr == nil && ex != nil && len(ex.Videos) > 0 {
			epID = ex.Videos[0].ID
		}
	}
	if epID == "" {
		return false
	}
	if _, found, merr := s.st.MediaGet("c:" + epID); merr != nil || !found {
		if _, verr := s.svc.ResolveVideo(ctx, epID, true); verr != nil {
			return false
		}
	}
	epRow, found, err := s.st.MediaGet("c:" + epID)
	if err != nil || !found || epRow.URL == "" {
		return false
	}
	resp, err := s.up.OpenMediaImageCookie(ctx, epRow.URL, http.MethodGet, "", epRow.Cookie)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "image/") {
		return false
	}
	b, rerr := readAllImage(resp.Body, max(max(s.svc.cfg.MaxBodyBytes, posterFetchCap), int64(8<<20)))
	if rerr != nil || len(b) == 0 {
		return false
	}
	master := compressPosterMaster(b)
	if s.svc.posterStore != nil {
		_ = s.svc.posterStore.put(key, master)
	}
	if variantW > 0 {
		b = resizeJPEG(master, variantW)
	} else {
		b = master
	}
	_ = s.svc.imageCache.put(cacheKey, b)
	serveImageBytes(w, r, "d", "image/jpeg", b)
	return true
}

func (s *Server) serveDiskImage(w http.ResponseWriter, r *http.Request, kind, id, key string, row ProxyStream) bool {
	ic := s.svc.imageCache
	if ic == nil {
		return false
	}
	// A ?w= variant is a separate disk-cache entry for the same source id;
	// the base (no-w) entry stays byte-for-byte as before.
	cacheKey, variantW := key, 0
	if w := posterWidth(r); w > 0 {
		cacheKey, variantW = key+"?w="+strconv.Itoa(w), w
	}
	ct := row.ContentType
	if variantW > 0 {
		ct = "image/jpeg"
	}
	if b := ic.get(cacheKey); b != nil {
		serveImageBytes(w, r, kind, ct, b)
		return true
	}
	// A stored compressed master outlives the upstream URL: serve it before
	// fetching, so an expired cover never disappears once fetched.
	if (kind == "d" || kind == "c") && s.servePosterMaster(w, r, kind, key, cacheKey, variantW) {
		return true
	}
	ch, lead := ic.begin(cacheKey)
	if !lead {
		select {
		case <-ch:
		case <-r.Context().Done():
			mediaNotFound(w)
			return true
		}
		if b := ic.get(cacheKey); b != nil {
			serveImageBytes(w, r, kind, ct, b)
			return true
		}
		mediaNotFound(w)
		return true
	}
	defer ic.end(cacheKey, ch)
	resp, err := s.up.OpenMediaImageCookie(r.Context(), row.URL, http.MethodGet, "", row.Cookie)
	if err != nil {
		mediaNotFound(w)
		return true
	}
	defer resp.Body.Close()
	// A 404 means the stored URL is dead, like a 401/403/410: re-resolve the row
	// and retry once on the fresh URL, bounded like the video path in handleMedia,
	// instead of leaving the poster blank until a second hit.
	if resp.StatusCode == http.StatusNotFound || mediaDenied(resp.StatusCode) {
		resp.Body.Close()
		done := make(chan struct{}, 1)
		go func() {
			_, _ = s.svc.prefetchFlight.Do("refresh:"+key, func() (*prebufEntry, error) {
				rctx, cancel := context.WithTimeout(context.Background(), mediaRefreshTimeout)
				defer cancel()
				_, _, rerr := s.svc.RefreshMediaKey(rctx, key)
				return nil, rerr
			})
			done <- struct{}{}
		}()
		select {
		case <-done:
		case <-time.After(mediaRefreshWait):
		}
		// Retry once on the refreshed row even when only the cookie changed
		// (a refresh that returns the same URL with a live session cookie is
		// the common case), and once with the row as refreshed even if it is
		// unchanged: one bounded retry, never a loop.
		if fresh, ok, ferr := s.st.MediaGet(key); ferr == nil && ok && fresh.URL != "" {
			if resp2, err2 := s.up.OpenMediaImageCookie(r.Context(), fresh.URL, http.MethodGet, "", fresh.Cookie); err2 == nil {
				resp, row = resp2, fresh
				defer resp.Body.Close()
			}
		}
	}
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "image/") {
		if (kind == "d" || kind == "c") && s.servePosterMaster(w, r, kind, key, cacheKey, variantW) {
			return true
		}
		// The drama cover row itself may be dead even after a refresh; the first
		// episode's cover (kind c) usually still loads. Serve it under the d: key
		// (and its ?w= variant) so the poster is disk-cached on first hit.
		if kind == "d" && (resp.StatusCode == http.StatusNotFound || mediaDenied(resp.StatusCode)) {
			if s.serveEpisodeCoverFallback(w, r, id, key, cacheKey, variantW) {
				return true
			}
		}
		if resp.StatusCode == http.StatusNotFound || mediaDenied(resp.StatusCode) {
			s.svc.RefreshMediaKeyAsync(key)
		}
		w.Header().Set("Cache-Control", "no-store")
		h := w.Header()
		h.Set("Content-Type", resp.Header.Get("Content-Type"))
		if cl := resp.Header.Get("Content-Length"); cl != "" {
			h.Set("Content-Length", cl)
		}
		w.WriteHeader(resp.StatusCode)
		if r.Method != http.MethodHead {
			_, _ = io.Copy(w, resp.Body)
		}
		return true
	}
	maxBytes := s.svc.cfg.MaxBodyBytes
	if maxBytes <= 0 {
		maxBytes = 8 << 20
	}
	// Posters are fetched with headroom and compressed to a permanent master
	// instead of 404ing over the generic cap.
	fetchCap := maxBytes
	if kind == "d" || kind == "c" {
		fetchCap = max(maxBytes, posterFetchCap)
	}
	b, rerr := readAllImage(resp.Body, fetchCap)
	if rerr != nil || len(b) == 0 || int64(len(b)) > fetchCap {
		if (kind == "d" || kind == "c") && s.servePosterMaster(w, r, kind, key, cacheKey, variantW) {
			return true
		}
		if kind == "d" && s.serveEpisodeCoverFallback(w, r, id, key, cacheKey, variantW) {
			return true
		}
		mediaNotFound(w)
		return true
	}
	if kind == "d" || kind == "c" {
		master := compressPosterMaster(b)
		if s.svc.posterStore != nil {
			_ = s.svc.posterStore.put(key, master)
		}
		ct = "image/jpeg"
		if variantW > 0 {
			b = resizeJPEG(master, variantW)
		} else {
			b = master
		}
	} else {
		ct = resp.Header.Get("Content-Type")
		if variantW > 0 {
			ct = "image/jpeg"
			b = resizeJPEG(b, variantW)
		}
		if ct == "" {
			ct = "image/jpeg"
		}
	}
	if perr := ic.put(cacheKey, b); perr != nil {
		// Cache write failure still serves this request.
	}
	serveImageBytes(w, r, kind, ct, b)
	return true
}
