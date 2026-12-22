package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

var (
	ErrNotFound  = errors.New("not found")
	ErrBadInput  = errors.New("unsupported input")
	ErrNotDrama  = errors.New("not a drama series")
	reURLVideoID = regexp.MustCompile(`/video/([0-9]{5,25})`)
	reURLHandle  = regexp.MustCompile(`tiktok\.com/@([A-Za-z0-9_.]{1,64})`)
)

type Service struct {
	cfg *Config
	up  *Upstream
	st  *Store
	wg  sync.WaitGroup
	pre *Prebuffer

	feedMu          sync.Mutex
	feedAt          time.Time
	feedSeen        []Video
	feedBuf         [][]Video
	feedServed      []string
	feedPrefetching bool
	feedBackoff     time.Duration
	feedPopped      uint64
	feedFlight      flightGroup[[]Video]
	profileFlight   flightGroup[*FeedPage]
	prefetchFlight  flightGroup[*prebufEntry]

	catalogMu      sync.Mutex
	catalogSyncing bool

	// homeBody is the marshalled anonymous /api/home payload, cached for
	// homeCacheTTL (see Service.homeJSON). For You is injected per request
	// on top of it, never cached.
	homeMu     sync.Mutex
	homeBody   []byte
	homeAt     time.Time
	homeBuilds int
	homeFlight flightGroup[[]byte]

	mediaCache *MediaCache
	imageCache *imageCache
	// posterStore holds compressed poster masters (<=1080 wide, <=250KB),
	// never evicted, so a poster survives upstream expiry once fetched.
	posterStore *imageCache
	coldPre     *dramaColdPrefetch
	coldArchive *coldArchive

	translator     *geminiClient
	translateNudge chan struct{}
}

func NewService(cfg *Config, up *Upstream, st *Store) *Service {
	s := &Service{cfg: cfg, up: up, st: st, pre: NewPrebuffer(cfg.PrefetchEntries, cfg.PrefetchBytes)}
	if cfg != nil && strings.TrimSpace(cfg.MediaCacheDir) != "" {
		s.imageCache = newImageCache(filepath.Join(cfg.MediaCacheDir, "images"), 0)
		s.posterStore = newImageCache(filepath.Join(cfg.MediaCacheDir, "masters"), -1)
	}
	if cfg != nil && cfg.MediaCache && cfg.MediaCacheBytes > 0 && strings.TrimSpace(cfg.MediaCacheDir) != "" {
		if bs, err := NewLocalDiskStore(cfg.MediaCacheDir, cfg.MediaCacheBytes); err != nil {
			log.Printf("media cache disabled: %v", err)
		} else {
			bs.SetMinFreeBytes(cfg.MediaCacheMinFree)
			s.mediaCache = NewMediaCache(bs, cfg.MediaCacheFillTimeout, cfg.MediaCacheFills)
			s.mediaCache.ConfigureCold(cfg.ColdHeadTimeout, cfg.ColdReads)
			if cfg.S3Endpoint != "" && cfg.S3Bucket != "" {
				s3cfg := LoadS3Config(cfg.S3Endpoint, cfg.S3Bucket, cfg.S3Region, cfg.S3Prefix, cfg.S3AccessKeyFile, cfg.S3SecretKeyFile)
				s3cfg.HeadTimeout = cfg.ColdHeadTimeout
				s3cfg.ReadIdleTimeout = cfg.ColdReadIdleTimeout
				s3cfg.GetTimeout = cfg.ColdGetTimeout
				if s3cfg.Enabled() {
					if cold, cerr := NewS3Store(s3cfg, filepath.Join(cfg.DataDir, "s3tmp")); cerr != nil {
						log.Printf("tg-s3 tier disabled: %v", cerr)
					} else {
						s.mediaCache.EnableCold(cold)
						s.coldPre = newDramaColdPrefetch(s, cold, cfg.ColdPrefetchWorkers, cfg.ColdPrefetchQueue)
						if cfg.ColdArchive {
							s.coldArchive = newColdArchive(st, s.coldPre, cfg.ColdArchivePause)
							s.coldArchive.start()
						}
						log.Printf("tg-s3 cold media tier enabled")
					}
				} else {
					log.Printf("tg-s3 configured without readable credential files; staying local-only")
				}
			}
		}
	}
	s.loadFeedCache()
	return s
}

// StartDramaColdPrefetch schedules every episode of one drama for cold-tier upload. It is
// a no-op without the cold tier and fires at most once per drama per process.
// ColdStore returns the Telegram S3 cold tier, or nil when it is not configured.
func (s *Service) ColdStore() *S3Store {
	if s == nil || s.mediaCache == nil {
		return nil
	}
	cold, _ := s.mediaCache.Cold().(*S3Store)
	return cold
}

func (s *Service) StartDramaColdPrefetch(dramaID string) {
	if s == nil || s.coldPre == nil {
		return
	}
	s.coldPre.start(dramaID)
}

// Close stops the cold prefetch workers, then releases the media cache store. Cached
// files stay on disk for the next start.
func (s *Service) Close() error {
	if s == nil {
		return nil
	}
	if s.coldArchive != nil {
		s.coldArchive.close()
	}
	if s.coldPre != nil {
		s.coldPre.close()
	}
	if s.mediaCache == nil {
		return nil
	}
	return s.mediaCache.Close()
}

type feedCacheState struct {
	Seen   []Video   `json:"seen"`
	At     time.Time `json:"at"`
	Queue  [][]Video `json:"queue,omitempty"`
	Served []string  `json:"served,omitempty"`
}

func (s *Service) bufferTarget() int {
	d := s.cfg.FeedBufferItems
	if d < 1 {
		d = 50
	}
	if d > 120 {
		d = 120
	}
	return d
}

const feedServeChunk = 4

func queuedItemsLocked(buf [][]Video) int {
	n := 0
	for _, b := range buf {
		n += len(b)
	}
	return n
}

// loadFeedCache restores the first-page feed and pre-collected next batches after a restart so a
// deploy never makes the first visitor wait for a cold collector run.
func (s *Service) loadFeedCache() {
	if s.st == nil {
		return
	}
	var sc feedCacheState
	if _, _, ok, err := s.st.CacheGet("feed:v2", &sc); err != nil || !ok || len(sc.Seen) == 0 {
		return
	}
	s.feedSeen = append([]Video(nil), sc.Seen...)
	s.feedAt = sc.At
	s.feedServed = append([]string(nil), sc.Served...)
	if len(s.feedServed) > 500 {
		s.feedServed = s.feedServed[len(s.feedServed)-500:]
	}
	known := make(map[string]bool, len(sc.Seen)+len(s.feedServed))
	for _, v := range sc.Seen {
		known[v.ID] = true
	}
	for _, id := range s.feedServed {
		known[id] = true
	}
	if time.Since(sc.At) < 15*time.Minute {
		for _, b := range sc.Queue {
			if queuedItemsLocked(s.feedBuf) >= s.bufferTarget() {
				break
			}
			fresh := make([]Video, 0, len(b))
			for _, v := range b {
				if !known[v.ID] {
					known[v.ID] = true
					fresh = append(fresh, v)
				}
			}
			if len(fresh) > 0 {
				s.feedBuf = append(s.feedBuf, fresh)
			}
		}
	}
}

func (s *Service) dropQueuedSeenLocked() {
	seen := make(map[string]bool, len(s.feedSeen))
	for _, v := range s.feedSeen {
		seen[v.ID] = true
	}
	out := s.feedBuf[:0]
	for _, b := range s.feedBuf {
		fresh := make([]Video, 0, len(b))
		for _, v := range b {
			if !seen[v.ID] {
				seen[v.ID] = true
				fresh = append(fresh, v)
			}
		}
		if len(fresh) > 0 {
			out = append(out, fresh)
		}
	}
	s.feedBuf = out
}

func (s *Service) feedNeedsLocked() (queue, refresh bool) {
	queue = queuedItemsLocked(s.feedBuf) < s.bufferTarget()
	refresh = len(s.feedSeen) == 0 || time.Since(s.feedAt) >= s.cfg.FeedTTL/2
	return
}

// filterFreshLocked drops videos already on the first page, already queued, or already served, so
// TikTok repeating items across feed batches never wastes a queue slot.
func (s *Service) filterFreshLocked(videos []Video) []Video {
	known := make(map[string]bool, len(s.feedSeen)+len(s.feedServed)+64)
	for _, v := range s.feedSeen {
		known[v.ID] = true
	}
	for _, b := range s.feedBuf {
		for _, v := range b {
			known[v.ID] = true
		}
	}
	for _, id := range s.feedServed {
		known[id] = true
	}
	out := make([]Video, 0, len(videos))
	for _, v := range videos {
		if !known[v.ID] {
			known[v.ID] = true
			out = append(out, v)
		}
	}
	return out
}

func (s *Service) persistFeedState() {
	if s.st == nil {
		return
	}
	s.feedMu.Lock()
	sc := feedCacheState{Seen: append([]Video(nil), s.feedSeen...), At: s.feedAt, Served: append([]string(nil), s.feedServed...)}
	for _, b := range s.feedBuf {
		sc.Queue = append(sc.Queue, append([]Video(nil), b...))
	}
	s.feedMu.Unlock()
	if len(sc.Seen) > 0 {
		_ = s.st.CachePut("feed:v2", sc, 24*time.Hour)
	}
}

func (s *Service) Wait() { s.wg.Wait() }

// cached serves fresh cache, revalidates stale entries in the background, and never lets a failed
// (e.g. soft-blocked) refresh replace a good cached copy.
func cached[T any](s *Service, key string, force bool, fetch func() (T, error)) (T, error) {
	var c T
	if !force {
		if _, fresh, ok, err := s.st.CacheGet(key, &c); err == nil && ok {
			if !fresh {
				s.wg.Add(1)
				go func() { defer s.wg.Done(); _, _ = fetch() }()
			}
			return c, nil
		}
	}
	v, err := fetch()
	if err != nil {
		if _, _, ok, _ := s.st.CacheGet(key, &c); ok {
			return c, nil
		}
		return v, err
	}
	return v, nil
}

func allowedTikTokHost(h string) bool {
	h = strings.ToLower(h)
	return h == "tiktok.com" || strings.HasSuffix(h, ".tiktok.com")
}

// ResolveInput takes a pasted link, @handle, or canonical video ID and resolves it.
func (s *Service) ResolveInput(ctx context.Context, input string) (*ResolveResult, error) {
	in := strings.TrimSpace(input)
	if in == "" {
		return nil, ErrBadInput
	}
	low := strings.ToLower(in)
	if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") || strings.Contains(low, "tiktok.com/") {
		if !strings.HasPrefix(low, "http") {
			in = "https://" + in
		}
		u, err := url.Parse(in)
		if err != nil || !allowedTikTokHost(u.Hostname()) {
			return nil, fmt.Errorf("%w: only tiktok.com links are accepted", ErrBadInput)
		}
		if host := strings.ToLower(u.Hostname()); host == "vm.tiktok.com" || host == "vt.tiktok.com" {
			final, _, err := s.up.GetPage(ctx, in)
			if err != nil {
				return nil, err
			}
			return s.ResolveInput(ctx, final)
		}
		if m := reURLVideoID.FindStringSubmatch(u.Path); len(m) == 2 {
			v, err := s.ResolveVideo(ctx, m[1], false)
			if err != nil {
				return nil, err
			}
			return &ResolveResult{Kind: "video", Video: v}, nil
		}
		if !strings.Contains(u.Path, "/playlist/") && !strings.Contains(u.Path, "/collection/") {
			if m := reURLHandle.FindStringSubmatch(in); len(m) == 2 {
				return s.creatorResult(ctx, m[1], false)
			}
		}
		return s.resolvePlaylist(ctx, in)
	}
	trimmed := strings.TrimPrefix(in, "@")
	if id, ok := CanonicalVideoID(trimmed); ok {
		v, err := s.ResolveVideo(ctx, id, false)
		if err != nil {
			return nil, err
		}
		return &ResolveResult{Kind: "video", Video: v}, nil
	}
	if h, ok := ValidHandle(trimmed); ok {
		return s.creatorResult(ctx, h, false)
	}
	return nil, ErrBadInput
}

func (s *Service) creatorResult(ctx context.Context, handle string, force bool) (*ResolveResult, error) {
	page, err := s.ResolveCreator(ctx, handle, force)
	if err != nil {
		return nil, err
	}
	return &ResolveResult{Kind: "creator", Creator: &page.Creator, Videos: page.Videos, SeriesList: page.Series, Note: page.Note}, nil
}

func (s *Service) resolvePlaylist(ctx context.Context, rawurl string) (*ResolveResult, error) {
	ex, err := s.up.FetchURL(ctx, rawurl)
	if (err != nil || len(ex.Videos) == 0) && s.cfg.CollectorReady() {
		if bex, berr := s.up.CollectURL(ctx, rawurl); berr == nil && len(bex.Videos) > 0 {
			ex, err = bex, nil
		}
	}
	if err != nil {
		return nil, err
	}
	for _, m := range ex.Media {
		_ = s.st.MediaPut(m)
	}
	videos := DedupeVideos(ex.Videos)
	for _, v := range videos {
		_ = s.st.CachePut("video:"+v.ID, AttachLocalRoutes(v), s.cfg.MetadataTTL)
	}
	handle := ""
	if ex.Creator != nil {
		handle = ex.Creator.Handle
	}
	if handle == "" && len(videos) > 0 {
		handle = videos[0].Creator.Handle
	}
	ds := BuildPlaylistSeries(ex.Playlist, handle, videos)
	if ds == nil {
		return nil, ErrNotFound
	}
	_ = s.st.CachePut("series:"+ds.ID, ds, 7*24*time.Hour)
	s.learnSeriesRelease(ds)
	return &ResolveResult{Kind: "series", Series: ds, Creator: ex.Creator}, nil
}

// learnSeriesRelease records a drama's TikTok publish time, taken from its earliest
// episode's create_time, on the catalog row. First-seen stays as the fallback.
func (s *Service) learnSeriesRelease(ds *DramaSeries) {
	if ds == nil || s.st == nil {
		return
	}
	var first int64
	for _, p := range ds.Parts {
		if ts := p.Video.CreatedAt; ts > 0 && (first == 0 || ts < first) {
			first = ts
		}
	}
	if first > 0 {
		if err := s.st.CatalogSetReleaseAt(ds.ID, first); err != nil {
			log.Printf("catalog release %s: %v", ds.ID, err)
		}
	}
}

func (s *Service) fetchVideo(id string) (*Video, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	ex, err := s.up.FetchVideo(ctx, id)
	if err != nil {
		return nil, err
	}
	for _, m := range ex.Media {
		if err := s.st.MediaPut(m); err != nil {
			return nil, err
		}
	}
	var found *Video
	for _, v := range ex.Videos {
		v = AttachLocalRoutes(v)
		if err := s.st.CachePut("video:"+v.ID, v, s.cfg.MetadataTTL); err != nil {
			return nil, err
		}
		if v.ID == id {
			vv := v
			found = &vv
		}
	}
	if found == nil {
		return nil, ErrNoItems
	}
	return found, nil
}

// ResolveVideo is cache-first with short TTL and stale-while-revalidate; soft-blocks never overwrite good cache.
func (s *Service) ResolveVideo(ctx context.Context, id string, force bool) (*Video, error) {
	id, ok := CanonicalVideoID(id)
	if !ok {
		return nil, ErrBadInput
	}
	if !force {
		var v Video
		if _, fresh, ok, err := s.st.CacheGet("video:"+id, &v); err == nil && ok {
			if fresh && v.DramaChecked {
				return &v, nil
			}
			if !v.DramaChecked {
				// Cached before drama metadata was captured: refresh once so the episode selector appears.
				force = true
			}
		}
	}
	return cached(s, "video:"+id, force, func() (*Video, error) { return s.fetchVideo(id) })
}

// DramaSeriesForVideo returns the ordered episode list for a video carrying dramaInfo. The list
// is fetched once through the signed-in collector, cached with its media rows, and reused by every
// episode page so tapping an episode loads immediately from cache.
func (s *Service) DramaSeriesForVideo(ctx context.Context, videoID string, force bool) (*DramaSeries, error) {
	id, ok := CanonicalVideoID(videoID)
	if !ok {
		return nil, ErrBadInput
	}
	v, err := s.ResolveVideo(ctx, id, false)
	if err != nil {
		return nil, err
	}
	if v.DramaID == "" || v.EpisodeTotal < 2 {
		return nil, ErrNotDrama
	}
	sid := dramaSeriesID(v.DramaID)
	if !force {
		var ds DramaSeries
		if _, fresh, ok, err := s.st.CacheGet("series:"+sid, &ds); err == nil && ok && fresh {
			return &ds, nil
		}
	}
	return cached(s, "series:"+sid, force, func() (*DramaSeries, error) { return s.fetchDramaSeries(ctx, v) })
}

func (s *Service) fetchDramaSeries(ctx context.Context, v *Video) (*DramaSeries, error) {
	return s.fetchDramaSeriesMeta(ctx, v.DramaID, v.DramaTitle, v.Creator.Handle, v.EpisodeTotal)
}

// fetchDramaSeriesMeta collects the episode list for a drama. The caller's context is
// kept: a bounded request (a page deadline) or a cancelled client stops the collector
// instead of leaving it running.
func (s *Service) fetchDramaSeriesMeta(ctx context.Context, dramaID, title, handle string, totalHint int) (*DramaSeries, error) {
	if s.up.LoginState() != loginActive {
		if s.up.LoginState() == loginExpired {
			return nil, ErrSessionExpired
		}
		return nil, ErrNotLoggedIn
	}
	limit := max(s.cfg.CollectTimeout+15*time.Second, 100*time.Second)
	cctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	ex, err := s.up.CollectDramaEpisodes(cctx, dramaID)
	if err != nil {
		return nil, err
	}
	for _, m := range ex.Media {
		_ = s.st.MediaPut(m)
	}
	if handle == "" && len(ex.Videos) > 0 {
		handle = ex.Videos[0].Creator.Handle
	}
	if title == "" {
		title = "Drama"
	}
	total := max(totalHint, ex.Total)
	ds := BuildDramaSeries(dramaID, title, handle, total, ex.Videos)
	if ds == nil {
		return nil, fmt.Errorf("%w: TikTok returned no numbered episodes for drama %s", ErrNoItems, dramaID)
	}
	incomplete := ex.Incomplete || (ds.Total > 0 && len(ds.Parts) < ds.Total)
	markSeries(ds, incomplete)
	if incomplete {
		if ex.Warning != "" {
			ds.Note = CleanText(ex.Warning, 200)
		} else if ds.Total > 0 {
			ds.Note = fmt.Sprintf("The source returned %d of %d episodes. Retry to load the rest.", len(ds.Parts), ds.Total)
		} else {
			ds.Note = "The source returned only part of the episode list. Retry to load the rest."
		}
	}
	for i := range ds.Parts {
		ev := AttachLocalRoutes(ds.Parts[i].Video)
		ds.Parts[i].Video = ev
		_ = s.st.CachePut("video:"+ev.ID, ev, s.cfg.MetadataTTL)
	}
	ttl := 7 * 24 * time.Hour
	if incomplete {
		ttl = time.Minute
	}
	_ = s.st.CachePut("series:"+ds.ID, ds, ttl)
	return ds, nil
}

func markSeries(ds *DramaSeries, hasMore bool) {
	paid, minPart, numbered := 0, 0, 0
	for _, p := range ds.Parts {
		if p.Video.Paid {
			paid++
		}
		if p.Number > 0 {
			numbered++
			if minPart == 0 || p.Number < minPart {
				minPart = p.Number
			}
		}
	}
	ds.PaidParts = paid
	ds.HasMore = hasMore
	ds.NeedsEarlier = ds.Source == "detected" && hasMore && numbered > 0 && minPart > 1
}

// mergeSeries puts explicit playlists first and drops detected clusters that share videos with them.
func mergeSeries(playlists, detected []DramaSeries) []DramaSeries {
	out := make([]DramaSeries, 0, len(playlists)+len(detected))
	used := map[string]bool{}
	for _, pl := range playlists {
		out = append(out, pl)
		for _, p := range pl.Parts {
			used[p.Video.ID] = true
		}
	}
	for _, ds := range detected {
		overlap := false
		for _, p := range ds.Parts {
			if used[p.Video.ID] {
				overlap = true
				break
			}
		}
		if !overlap {
			out = append(out, ds)
		}
	}
	return out
}

func (s *Service) fetchCreator(handle string, deep bool) (*FeedPage, error) {
	limit := 45 * time.Second
	if s.cfg.CollectorReady() {
		limit = max(limit, s.cfg.CollectTimeout+15*time.Second)
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	var ex *Extracted
	var err error
	if deep {
		ex, err = s.up.FetchCreatorDeep(ctx, handle)
	} else {
		ex, err = s.up.FetchCreator(ctx, handle)
	}
	if err != nil {
		return nil, err
	}
	for _, m := range ex.Media {
		_ = s.st.MediaPut(m)
	}
	creator := Creator{Handle: handle, Nickname: handle, Avatar: LocalAvatarRoute(handle)}
	if ex.Creator != nil {
		creator = *ex.Creator
		if creator.Handle == "" {
			creator.Handle = handle
		}
		if creator.Avatar == "" {
			creator.Avatar = LocalAvatarRoute(creator.Handle)
		}
		if creator.Nickname == "" {
			creator.Nickname = creator.Handle
		}
	}
	videos := DedupeVideos(ex.Videos)
	for i := range videos {
		if videos[i].Creator.Handle == "" {
			videos[i].Creator = creator
		}
		videos[i] = AttachLocalRoutes(videos[i])
		_ = s.st.CachePut("video:"+videos[i].ID, videos[i], s.cfg.MetadataTTL)
	}
	page := &FeedPage{Creator: creator, Videos: videos, HasMore: ex.HasMore}
	if len(videos) > 0 {
		playlists := ex.Playlists
		for i := range playlists {
			playlists[i].Handle = creator.Handle
		}
		series := mergeSeries(playlists, GroupDramas(videos))
		for i := range series {
			markSeries(&series[i], ex.HasMore)
			_ = s.st.CachePut("series:"+series[i].ID, series[i], 7*24*time.Hour)
		}
		page.Series = series
		_ = s.st.CachePut("creator:"+handle, page, s.cfg.MetadataTTL)
	} else {
		page.Note = "This creator's videos are not available right now. Try again in a minute."
	}
	return page, nil
}

// ResolveCreator returns the cached good feed; stale-while-revalidate refreshes in the background.
func (s *Service) ResolveCreator(ctx context.Context, handle string, force bool) (*FeedPage, error) {
	handle, ok := ValidHandle(handle)
	if !ok {
		return nil, ErrBadInput
	}
	return cached(s, "creator:"+handle, force, func() (*FeedPage, error) {
		return s.profileFlight.Do("profile:"+handle, func() (*FeedPage, error) { return s.fetchCreator(handle, false) })
	})
}

// DeepenSeries re-collects the creator profile with deeper pagination (bounded by profile pages*2)
// and returns the refreshed series, so a queue that starts after Part 1 can backfill earlier parts.
func (s *Service) DeepenSeries(ctx context.Context, id string) (*DramaSeries, error) {
	var ds DramaSeries
	if _, _, ok, err := s.st.CacheGet("series:"+id, &ds); err != nil || !ok {
		return nil, ErrNotFound
	}
	handle, ok := ValidHandle(ds.Handle)
	if !ok || !s.cfg.CollectorReady() {
		return &ds, nil
	}
	page, err := s.profileFlight.Do("profile-deep:"+handle, func() (*FeedPage, error) {
		return s.fetchCreator(handle, true)
	})
	if err != nil {
		return nil, err
	}
	for _, x := range page.Series {
		if x.ID == id {
			res := x
			return &res, nil
		}
	}
	return &ds, nil
}

func (s *Service) ResolveSeries(ctx context.Context, id string) (*DramaSeries, error) {
	var ds DramaSeries
	if _, _, ok, err := s.st.CacheGet("series:"+id, &ds); err != nil || !ok {
		return nil, ErrNotFound
	}
	return &ds, nil
}

func filterExclude(videos []Video, exclude map[string]bool) []Video {
	out := make([]Video, 0, len(videos))
	for _, v := range videos {
		if exclude != nil && exclude[v.ID] {
			continue
		}
		out = append(out, v)
	}
	return out
}

// collectFeedOnce runs one browser feed batch. Ads and paid items never enter the home feed list.
func (s *Service) collectFeedOnce(ctx context.Context) ([]Video, error) {
	if !s.cfg.CollectorReady() {
		return nil, ErrNoCollector
	}
	cctx, cancel := context.WithTimeout(ctx, s.cfg.CollectTimeout+15*time.Second)
	defer cancel()
	var ex *Extracted
	var err error
	if s.up.LoginState() == loginActive {
		ex, err = s.up.CollectFeedSession(cctx)
		if err != nil {
			log.Printf("personal feed unavailable (%v); serving anonymous feed", err)
		}
	}
	if ex == nil {
		ex, err = s.up.CollectFeed(cctx)
		if err != nil {
			return nil, err
		}
	}
	log.Printf("feed batch: items=%d dropped=%d personal=%v", len(ex.Videos)+ex.Dropped, ex.Dropped, s.up.LoginState() == loginActive)
	videos := DedupeVideos(ex.Videos)
	for _, m := range ex.Media {
		_ = s.st.MediaPut(m)
	}
	out := make([]Video, 0, len(videos))
	for _, v := range videos {
		if v.Paid {
			continue
		}
		v = AttachLocalRoutes(v)
		_ = s.st.CachePut("video:"+v.ID, v, s.cfg.MetadataTTL)
		out = append(out, v)
	}
	return out, nil
}

// collectFeedCold singleflights the first-page cold load so concurrent page requests share one
// collector run. Background prefetch calls collectFeedOnce directly across the worker pool.
func (s *Service) collectFeedCold(ctx context.Context) ([]Video, error) {
	return s.feedFlight.Do("feed", func() ([]Video, error) {
		return s.collectFeedOnce(ctx)
	})
}

// prefetchFeedLoop keeps collecting batches until the queue reaches its item target, the first
// page is refreshed, or work runs dry. It exits so the coordinator can back off and retry.
func (s *Service) prefetchFeedLoop() {
	attempts := 0
	for {
		s.feedMu.Lock()
		needQueue, needRefresh := s.feedNeedsLocked()
		s.feedMu.Unlock()
		if !needQueue && !needRefresh {
			return
		}
		videos, err := s.collectFeedOnce(context.Background())
		if err != nil || len(videos) == 0 {
			if err != nil {
				log.Printf("feed prefetch: %v", err)
			}
			attempts++
			if attempts >= 2 {
				return
			}
			time.Sleep(1500 * time.Millisecond)
			continue
		}
		s.feedMu.Lock()
		updatedSeen := false
		if len(s.feedSeen) == 0 || time.Since(s.feedAt) >= s.cfg.FeedTTL/2 {
			s.feedSeen, s.feedAt = append([]Video(nil), videos...), time.Now()
			s.dropQueuedSeenLocked()
			updatedSeen = true
		}
		added := 0
		if queuedItemsLocked(s.feedBuf) < s.bufferTarget() {
			if fresh := s.filterFreshLocked(videos); len(fresh) > 0 {
				s.feedBuf = append(s.feedBuf, fresh)
				added = len(fresh)
			}
		}
		if added > 0 || updatedSeen {
			attempts = 0
		} else {
			attempts++
		}
		needQueue, needRefresh = s.feedNeedsLocked()
		queued, batches := queuedItemsLocked(s.feedBuf), len(s.feedBuf)
		s.feedMu.Unlock()
		if added > 0 || updatedSeen {
			log.Printf("feed reserve: batches=%d items=%d", batches, queued)
		}
		s.persistFeedState()
		if !needQueue && !needRefresh {
			return
		}
		if attempts >= 3 {
			return
		}
	}
}

// ensureFeedBuf keeps a deep item reserve pre-collected in the background so /api/feed never waits
// for a cold collector run. Feed collectors run in parallel while the reserve is filling.
func (s *Service) ensureFeedBuf() {
	if !s.cfg.CollectorReady() {
		return
	}
	s.feedMu.Lock()
	if s.feedPrefetching {
		s.feedMu.Unlock()
		return
	}
	needQueue, needRefresh := s.feedNeedsLocked()
	if !needQueue && !needRefresh {
		s.feedMu.Unlock()
		return
	}
	s.feedPrefetching = true
	startQueued, startPopped := queuedItemsLocked(s.feedBuf), s.feedPopped
	s.feedMu.Unlock()
	workers := s.up.FeedCollectorCount()
	if workers < 1 {
		workers = 1
	}
	if !needQueue {
		workers = 1
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		var loops sync.WaitGroup
		for i := 0; i < workers; i++ {
			loops.Add(1)
			go func() {
				defer loops.Done()
				s.prefetchFeedLoop()
			}()
		}
		loops.Wait()
		s.feedMu.Lock()
		s.feedPrefetching = false
		needQueue, needRefresh := s.feedNeedsLocked()
		var retryDelay time.Duration
		if needQueue || needRefresh {
			progressed := queuedItemsLocked(s.feedBuf) > startQueued || s.feedPopped != startPopped
			if progressed {
				s.feedBackoff = 2 * time.Second
			} else if !s.cfg.FeedWarm {
				// Nobody is watching the anonymous feed: stop after a stalled pass instead of
				// retrying in the background forever (TikTok repeating items never fills the reserve).
				s.feedBackoff = 0
			} else if s.feedBackoff == 0 {
				s.feedBackoff = 6 * time.Second
			} else {
				s.feedBackoff = min(s.feedBackoff*2, 60*time.Second)
			}
			retryDelay = s.feedBackoff
		} else {
			s.feedBackoff = 0
		}
		s.feedMu.Unlock()
		s.persistFeedState()
		if retryDelay > 0 {
			time.AfterFunc(retryDelay, s.ensureFeedBuf)
		}
	}()
}

func (s *Service) popFeedBuf(exclude map[string]bool) []Video {
	s.feedMu.Lock()
	out := make([]Video, 0, feedServeChunk)
	for len(out) < feedServeChunk && len(s.feedBuf) > 0 {
		batch := s.feedBuf[0]
		restIdx := len(batch)
		for i, v := range batch {
			if exclude != nil && exclude[v.ID] {
				continue
			}
			out = append(out, v)
			if len(out) >= feedServeChunk {
				restIdx = i + 1
				break
			}
		}
		if restIdx < len(batch) {
			s.feedBuf[0] = batch[restIdx:]
		} else {
			s.feedBuf = s.feedBuf[1:]
		}
	}
	if len(out) > 0 {
		s.feedPopped++
		for _, v := range out {
			s.feedServed = append(s.feedServed, v.ID)
		}
		if len(s.feedServed) > 500 {
			s.feedServed = s.feedServed[len(s.feedServed)-500:]
		}
	}
	s.feedMu.Unlock()
	s.persistFeedState()
	return out
}

// Start warms the home feed and next batch on boot and keeps them fresh before the TTL expires.
//
// The anonymous For You feed is an admin-only collector input since the pure-drama pivot, so the
// background warm loop is opt-in (TOKLIB_FEED_WARM=1). With it off the feed is collected on demand
// when an admin opens it, and nothing runs in the background with no viewer.
func (s *Service) Start(ctx context.Context) {
	s.StartTranslation(ctx)
	if !s.cfg.CollectorReady() {
		return
	}
	if !s.cfg.FeedWarm {
		log.Printf("home feed warm loop off (set TOKLIB_FEED_WARM=1 to enable)")
		return
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		if vs, err := s.HomeFeed(ctx, false, nil); err == nil {
			log.Printf("home feed warm: %d slides", len(vs))
			s.ensureFeedBuf()
		} else {
			log.Printf("home feed warm failed: %v", err)
			time.AfterFunc(5*time.Second, s.ensureFeedBuf)
		}
		interval := s.cfg.FeedTTL / 2
		if interval > 30*time.Second {
			interval = 30 * time.Second
		}
		if interval < 15*time.Second {
			interval = 15 * time.Second
		}
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				s.ensureFeedBuf()
			}
		}
	}()
}

// HomeFeed returns one ad-filtered For You batch. First page is memory-cached for TOKLIB_FEED_TTL
// (served in microseconds while a background refresh runs past half-life). refresh=true (infinite
// scroll) pops the prefetched next batch when present and filters the client's seen IDs.
func (s *Service) HomeFeed(ctx context.Context, refresh bool, exclude map[string]bool) ([]Video, error) {
	if !s.cfg.CollectorReady() {
		return nil, ErrNoCollector
	}
	now := time.Now()
	if !refresh {
		s.feedMu.Lock()
		if len(s.feedSeen) > 0 {
			out := filterExclude(append([]Video(nil), s.feedSeen...), exclude)
			old := now.Sub(s.feedAt) >= s.cfg.FeedTTL/2
			low := queuedItemsLocked(s.feedBuf) < s.bufferTarget()
			s.feedMu.Unlock()
			if old || low {
				s.ensureFeedBuf()
			}
			return out, nil
		}
		s.feedMu.Unlock()
		videos, err := s.collectFeedCold(ctx)
		if err != nil {
			return nil, err
		}
		out := filterExclude(videos, exclude)
		s.feedMu.Lock()
		s.feedSeen, s.feedAt = append([]Video(nil), out...), time.Now()
		s.feedMu.Unlock()
		s.persistFeedState()
		s.ensureFeedBuf()
		return out, nil
	}
	if buffered := s.popFeedBuf(exclude); len(buffered) > 0 {
		s.ensureFeedBuf()
		return buffered, nil
	}
	s.ensureFeedBuf()
	videos, err := s.collectFeedCold(ctx)
	if err != nil {
		return nil, err
	}
	return filterExclude(videos, exclude), nil
}

// RefreshMediaKey re-resolves the owning video/creator once and returns the refreshed media row.
// For videos it prefers a creator profile re-collection (URL and cookie signed together, from the
// same batch) and falls back to the mobile SSR resolve.
func (s *Service) RefreshMediaKey(ctx context.Context, key string) (ProxyStream, bool, error) {
	kind, id, ok := strings.Cut(key, ":")
	if !ok {
		return ProxyStream{}, false, ErrNotFound
	}
	switch kind {
	case "v":
		var v Video
		before, hadBefore, _ := s.st.MediaGet(key)
		if _, _, ok, _ := s.st.CacheGet("video:"+id, &v); ok && v.Creator.Handle != "" {
			if _, err := s.profileFlight.Do("profile:"+v.Creator.Handle, func() (*FeedPage, error) {
				return s.fetchCreator(v.Creator.Handle, false)
			}); err == nil {
				// Only trust the profile batch when it really rewrote THIS row: the episode
				// may not be on the creator's recent page, and returning the old row would
				// report a repair that never happened.
				if row, found, err := s.st.MediaGet(key); err == nil && found && row.URL != "" {
					if !hadBefore || row.URL != before.URL || row.Cookie != before.Cookie {
						return row, true, nil
					}
				}
			}
		}
		if _, err := s.ResolveVideo(ctx, id, true); err != nil {
			return ProxyStream{}, false, err
		}
	case "c":
		if _, err := s.ResolveVideo(ctx, id, true); err != nil {
			return ProxyStream{}, false, err
		}
	case "a":
		if _, err := s.ResolveCreator(ctx, id, true); err != nil {
			return ProxyStream{}, false, err
		}
	case "d":
		if _, err := s.DramaByID(ctx, id, true); err != nil {
			return ProxyStream{}, false, err
		}
	default:
		return ProxyStream{}, false, ErrNotFound
	}
	row, ok, err := s.st.MediaGet(key)
	if err == nil && ok {
		// Keep URL and cookie from the same moment: a fresh URL signed against an older
		// cookie snapshot is denied by the CDN.
		if _, live := s.up.sessionHeaders(); live != "" && row.Cookie != live {
			row.Cookie = live
			_ = s.st.MediaPut(row)
		}
	}
	return row, ok, err
}

// RefreshMediaKeyAsync repairs one media row in the background (singleflighted, survives the
// request that triggered it) so a denied video plays on the next visit instead of stalling now.
func (s *Service) RefreshMediaKeyAsync(key string) {
	go func() {
		_, _ = s.prefetchFlight.Do("refresh:"+key, func() (*prebufEntry, error) {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			_, _, err := s.RefreshMediaKey(ctx, key)
			return nil, err
		})
	}()
}

// qualityForCatalogRow scores one drama for the hub. Metadata is always available; a
// cached series adds the real source resolution and the episode's likes-per-play ratio.
// No media is fetched or sampled here.
func (s *Service) qualityForCatalogRow(row CatalogRow) QualityResult {
	sig := QualitySignals{Episodes: row.NumVideos, Views: row.Views, VisualScore: -1}
	var ds DramaSeries
	if s.st != nil && row.ID != "" {
		if _, _, ok, err := s.st.CacheGet("series:"+dramaSeriesID(row.ID), &ds); err == nil && ok {
			for _, p := range ds.Parts {
				if p.Video.Height > sig.MaxHeight {
					sig.MaxHeight = p.Video.Height
				}
				if p.Video.Stats.Plays > 0 && p.Video.Stats.Likes > 0 {
					sig.Views, sig.Likes = p.Video.Stats.Plays, p.Video.Stats.Likes
				}
			}
		}
	}
	return ScoreQuality(sig)
}
