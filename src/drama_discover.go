package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"
)

// applyWorkerSession stores the fresh cookie snapshot + UA returned by a signed-in collector
// command so cover media fetches and later page requests use the same browser session.
func (u *Upstream) applyWorkerSession(m map[string]any) string {
	ua := asString(m["user_agent"])
	if ua == "" {
		ua = browserUA
	}
	var cookies []browserCookie
	for _, e := range asSlice(m["cookies"]) {
		c := asMap(e)
		if c == nil {
			continue
		}
		exp, _ := strconv.ParseFloat(asString(c["expires"]), 64)
		cookies = append(cookies, browserCookie{Name: asString(c["name"]), Value: asString(c["value"]), Domain: asString(c["domain"]), Path: asString(c["path"]), Expires: exp})
	}
	ck := cookieHeader(cookies, time.Now())
	u.sessMu.Lock()
	u.sess = browserSession{cookieHeader: ck, ua: ua, at: time.Now()}
	u.sessMu.Unlock()
	return ck
}

// callDramaWorker runs one signed-in discovery/detail/recommendation request through worker 0 and
// retries a single time only for the transient page-navigation evaluate race. Real session
// expiry is handled exactly like the episode collector; shutdown/closed-browser errors are never
// retried and never mutate login state.
func (u *Upstream) callDramaWorker(ctx context.Context, req map[string]any) (map[string]any, error) {
	if u.cfg == nil || !u.cfg.LoginReady() || u.worker == nil {
		return nil, ErrLoginUnavailable
	}
	if st := u.LoginState(); st != loginActive {
		if st == loginExpired {
			return nil, ErrSessionExpired
		}
		return nil, ErrNotLoggedIn
	}
	limit := max(u.cfg.CollectTimeout, 75*time.Second)
	cctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	req["mode"] = "dramas"
	req["useSession"] = true
	for attempt := 0; ; attempt++ {
		m, err := u.worker.call(cctx, req)
		if err != nil {
			return nil, err
		}
		if asBool(m["ok"]) {
			return m, nil
		}
		if asString(m["code"]) == "session_expired" {
			u.setLoginState(loginExpired)
			return nil, ErrSessionExpired
		}
		msg := asString(m["error"])
		if attempt == 0 && episodesNavigationRace(msg) {
			log.Printf("drama collector evaluate context lost during navigation (%s); retrying once", CleanText(msg, 160))
			select {
			case <-time.After(300 * time.Millisecond):
			case <-cctx.Done():
				return nil, cctx.Err()
			}
			continue
		}
		lower := strings.ToLower(msg)
		if req["op"] == "detail" && (strings.Contains(lower, "returned no drama detail") || strings.Contains(lower, "not found")) {
			return nil, fmt.Errorf("%w: signed-in drama collector: %s", ErrNoItems, CleanText(msg, 200))
		}
		return nil, fmt.Errorf("signed-in drama collector: %s", CleanText(msg, 200))
	}
}

func cleanDramaAuthorUID(s string) string {
	// TikTok authorUID is a numeric user id; keep digits (some experiments use strings).
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 40 {
		return ""
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && r != '_' && r != '-' {
			return ""
		}
	}
	return s
}

// dramaPaidFlag reports an explicit paywall/locked marker on a drama listing entry. isLimitedFree
// is deliberately not a paywall flag: TikTok uses it as a badge and such dramas can expose free
// episodes, which the episode-level paid guard still protects.
func dramaPaidFlag(raw map[string]any) bool {
	for _, k := range []string{"paid", "is_paid", "isPaid", "isPaidContent", "paidContent", "isSeriesPaid", "seriesPaid", "paywall", "isPaywall", "isLocked", "isLockedContent", "lockedContent", "requiresPurchase", "needsPurchase", "isPurchaseRequired", "hasPaywall", "vipOnly", "isVipOnly"} {
		if asBool(raw[k]) {
			return true
		}
	}
	for _, k := range []string{"paidFlags", "paid_flags"} {
		if len(asSlice(raw[k])) > 0 {
			return true
		}
	}
	for _, pk := range []string{"paidInfo", "paywallInfo"} {
		if pm := asMap(raw[pk]); pm != nil {
			for _, sk := range []string{"isPaid", "isPaidContent", "isLocked", "paywall", "locked", "requiresPurchase"} {
				if asBool(pm[sk]) {
					return true
				}
			}
		}
	}
	return false
}

func mapDrama(raw map[string]any, ck string) (Drama, []ProxyStream) {
	id, ok := CanonicalVideoID(asString(raw["id"]))
	if !ok {
		return Drama{}, nil
	}
	title := CleanText(asString(raw["name"]), 120)
	if title == "" {
		return Drama{}, nil
	}
	d := Drama{
		ID: id, Title: title,
		Description:   CleanText(asString(raw["desc"]), 2000),
		AuthorUID:     cleanDramaAuthorUID(asString(raw["authorUID"])),
		NumVideos:     asInt(raw["numVideos"]),
		Views:         asInt64(raw["numWatched"]),
		IsLimitedFree: asBool(raw["isLimitedFree"]),
		LabelHot:      asBool(raw["labelHot"]),
		LabelNew:      asBool(raw["labelNew"]),
		Paid:          dramaPaidFlag(raw),
	}
	if d.NumVideos < 0 || d.NumVideos > 9999 {
		d.NumVideos = 0
	}
	if d.Views < 0 {
		d.Views = 0
	}
	if td := asInt64(raw["totalDuration"]); td > 0 && td <= 10_000_000 {
		d.TotalDuration = td
	}
	if ep, ok := CanonicalVideoID(asString(raw["firstEpisodeID"])); ok {
		d.FirstEpisodeID = ep
	}
	for _, te := range asSlice(raw["themes"]) {
		tm := asMap(te)
		if tm == nil {
			continue
		}
		name := CleanText(asString(tm["name"]), 60)
		if name == "" {
			continue
		}
		d.Themes = append(d.Themes, DramaTag{ID: CleanText(asString(tm["id"]), 32), Key: CleanText(asString(tm["key"]), 80), Name: name})
		if len(d.Themes) >= 8 {
			break
		}
	}
	handle, hok := ValidHandle(asString(raw["authorHandle"]))
	if hok {
		d.Author.Handle = handle
		d.Author.Nickname = CleanText(asString(raw["authorNickname"]), 80)
		if d.Author.Nickname == "" {
			d.Author.Nickname = handle
		}
	}
	d.Author.UID = d.AuthorUID
	var media []ProxyStream
	if cov := asString(raw["cover"]); isHTTP(cov) {
		d.Cover = "/s/d/" + id
		media = append(media, ProxyStream{Key: "d:" + id, URL: cov, Kind: "image", ContentType: "image/jpeg", Cookie: ck})
	}
	if hok {
		if av := asString(raw["authorAvatar"]); isHTTP(av) {
			d.Author.Avatar = LocalAvatarRoute(handle)
			media = append(media, ProxyStream{Key: "a:" + handle, URL: av, Kind: "image", ContentType: "image/jpeg", Cookie: ck})
		}
	}
	return d, media
}

func mapDramaListReply(m map[string]any, ck string) (*DramaList, []ProxyStream) {
	list := &DramaList{Cursor: CleanText(asString(m["cursor"]), 60), HasMore: asBool(m["hasMore"])}
	if n := asInt64(m["updatedAt"]); n > 0 {
		if n >= 1_000_000_000_000 {
			n /= 1000
		}
		list.UpdatedAt = n
	}
	seen := map[string]bool{}
	var media []ProxyStream
	for _, e := range asSlice(m["items"]) {
		raw := asMap(e)
		if raw == nil {
			continue
		}
		d, md := mapDrama(raw, ck)
		if d.ID == "" || seen[d.ID] {
			continue
		}
		seen[d.ID] = true
		list.Items = append(list.Items, d)
		media = append(media, md...)
	}
	if list.Items == nil {
		list.Items = []Drama{}
	}
	return list, media
}

// splitFreeDramas removes dramas carrying an explicit TikTok paid/locked flag. isLimitedFree is
// kept because TikTok uses it as a badge and such dramas can still expose free episodes.
func splitFreeDramas(items []Drama) ([]Drama, int) {
	out := make([]Drama, 0, len(items))
	filtered := 0
	for _, d := range items {
		if d.Paid {
			filtered++
			continue
		}
		out = append(out, d)
	}
	return out, filtered
}

func (u *Upstream) FetchDramaCategories(ctx context.Context) ([]DramaCategory, error) {
	m, err := u.callDramaWorker(ctx, map[string]any{"op": "categories"})
	if err != nil {
		return nil, err
	}
	u.applyWorkerSession(m)
	out := make([]DramaCategory, 0, 32)
	seen := map[string]bool{}
	for _, e := range asSlice(m["categories"]) {
		cm := asMap(e)
		if cm == nil {
			continue
		}
		id, ok := CanonicalVideoID(asString(cm["id"]))
		name := CleanText(asString(cm["name"]), 60)
		if !ok || name == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, DramaCategory{ID: id, Name: name, Type: asInt(cm["type"])})
		if len(out) >= 60 {
			break
		}
	}
	return out, nil
}

func (u *Upstream) FetchDramaThemes(ctx context.Context) ([]DramaTheme, error) {
	m, err := u.callDramaWorker(ctx, map[string]any{"op": "themes"})
	if err != nil {
		return nil, err
	}
	u.applyWorkerSession(m)
	out := make([]DramaTheme, 0, 32)
	seen := map[string]bool{}
	for _, e := range asSlice(m["themes"]) {
		tm := asMap(e)
		if tm == nil {
			continue
		}
		id := CleanText(asString(tm["id"]), 32)
		name := CleanText(asString(tm["name"]), 60)
		if id == "" || name == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, DramaTheme{ID: id, Key: CleanText(asString(tm["key"]), 80), Name: name, Type: asInt(tm["type"])})
		if len(out) >= 40 {
			break
		}
	}
	return out, nil
}

func (u *Upstream) FetchThemeDramas(ctx context.Context, themeType int, tagID, cursor string) (*DramaList, []ProxyStream, error) {
	return u.FetchThemeDramasPage(ctx, themeType, tagID, cursor, 20)
}

func (u *Upstream) FetchThemeDramasPage(ctx context.Context, themeType int, tagID, cursor string, count int) (*DramaList, []ProxyStream, error) {
	if count < 1 {
		count = 20
	}
	if count > 30 {
		count = 30
	}
	req := map[string]any{"op": "theme", "themeType": themeType, "cursor": cursor, "count": count, "language": "en", "region": "ZA", "storeRegion": "ZA"}
	if tagID != "" {
		req["tagID"] = tagID
	}
	m, err := u.callDramaWorker(ctx, req)
	if err != nil {
		return nil, nil, err
	}
	ck := u.applyWorkerSession(m)
	list, media := mapDramaListReply(m, ck)
	return list, media, nil
}

func (u *Upstream) FetchDramaDetail(ctx context.Context, dramaID string) (*Drama, []ProxyStream, error) {
	id, ok := CanonicalVideoID(dramaID)
	if !ok {
		return nil, nil, ErrBadInput
	}
	m, err := u.callDramaWorker(ctx, map[string]any{"op": "detail", "arg": id})
	if err != nil {
		return nil, nil, err
	}
	ck := u.applyWorkerSession(m)
	raw := asMap(m["drama"])
	if raw == nil {
		return nil, nil, fmt.Errorf("%w: TikTok returned no drama detail", ErrNoItems)
	}
	d, media := mapDrama(raw, ck)
	if d.ID == "" || d.ID != id {
		return nil, nil, fmt.Errorf("%w: TikTok returned no drama detail", ErrNoItems)
	}
	return &d, media, nil
}

func (u *Upstream) FetchDramaRecommendations(ctx context.Context, dramaID, authorUID string) (*DramaList, []ProxyStream, error) {
	id, ok := CanonicalVideoID(dramaID)
	if !ok {
		return nil, nil, ErrBadInput
	}
	uid := cleanDramaAuthorUID(authorUID)
	if uid == "" {
		return nil, nil, ErrBadInput
	}
	m, err := u.callDramaWorker(ctx, map[string]any{"op": "recommend", "arg": id, "authorUID": uid})
	if err != nil {
		return nil, nil, err
	}
	ck := u.applyWorkerSession(m)
	list, media := mapDramaListReply(m, ck)
	return list, media, nil
}

func (u *Upstream) FetchDramaSearch(ctx context.Context, keyword, offset string) (*DramaList, []ProxyStream, error) {
	kw := CleanText(keyword, 80)
	if kw == "" {
		return &DramaList{Items: []Drama{}}, nil, nil
	}
	if offset == "" {
		offset = "0"
	}
	m, err := u.callDramaWorker(ctx, map[string]any{"op": "search", "keyword": kw, "offset": offset})
	if err != nil {
		return nil, nil, err
	}
	ck := u.applyWorkerSession(m)
	list, media := mapDramaListReply(m, ck)
	return list, media, nil
}

func (s *Service) cachedDramaList(key string, ttl time.Duration, force bool, fetch func(context.Context) (*DramaList, []ProxyStream, error)) (*DramaList, error) {
	return cached(s, key, force, func() (*DramaList, error) {
		ctx, cancel := context.WithTimeout(context.Background(), max(s.cfg.CollectTimeout, 75*time.Second))
		defer cancel()
		list, media, err := fetch(ctx)
		if err != nil {
			return nil, err
		}
		for _, m := range media {
			_ = s.st.MediaPut(m)
		}
		if list.Items == nil {
			list.Items = []Drama{}
		}
		_ = s.st.CachePut(key, list, ttl)
		return list, nil
	})
}

func discoverThemeType(tab string) (int, bool) {
	switch tab {
	case "popular":
		return 10, true
	case "new":
		return 9, true
	case "ranking":
		return 7, true
	default:
		return 0, false
	}
}

func (s *Service) DiscoverDramas(ctx context.Context, tab, categoryID, cursor string, force bool) (*DramaList, error) {
	themeType, ok := discoverThemeType(tab)
	if !ok {
		return nil, ErrBadInput
	}
	if cid, ok := CanonicalVideoID(categoryID); ok {
		categoryID = cid
	} else {
		categoryID = ""
	}
	cursor = CleanText(cursor, 40)
	key := "discover:v1:" + strconv.Itoa(themeType) + ":" + categoryID + ":" + cursor
	list, err := s.cachedDramaList(key, 10*time.Minute, force, func(c context.Context) (*DramaList, []ProxyStream, error) {
		return s.up.FetchThemeDramas(c, themeType, categoryID, cursor)
	})
	if err != nil || list == nil {
		return list, err
	}
	source := "theme:" + strconv.Itoa(themeType)
	if categoryID != "" {
		source = "cat:" + categoryID
	}
	rankStart := 0
	if themeType == 7 && categoryID == "" && cursor == "" {
		rankStart = 1
	}
	s.catalogRecordList(list.Items, source, rankStart)
	return list, nil
}

func (s *Service) DiscoverCategories(ctx context.Context, force bool) ([]DramaCategory, error) {
	const key = "discover:cats:v1"
	return cached(s, key, force, func() ([]DramaCategory, error) {
		cctx, cancel := context.WithTimeout(context.Background(), max(s.cfg.CollectTimeout, 75*time.Second))
		defer cancel()
		cats, err := s.up.FetchDramaCategories(cctx)
		if err != nil {
			return nil, err
		}
		if cats == nil {
			cats = []DramaCategory{}
		}
		_ = s.st.CachePut(key, cats, time.Hour)
		return cats, nil
	})
}

func (s *Service) SearchDramas(ctx context.Context, query string, force bool) (*DramaList, error) {
	return s.SearchDramasPage(ctx, query, "0", force)
}

// SearchDramasPage fetches one paginated live TikTok drama search page and records the real
// results in the SQLite catalog. offset is TikTok's search offset token.
func (s *Service) SearchDramasPage(ctx context.Context, query, offset string, force bool) (*DramaList, error) {
	q := CleanText(query, 80)
	if q == "" {
		return &DramaList{Items: []Drama{}}, nil
	}
	offset = CleanText(offset, 40)
	if offset == "" {
		offset = "0"
	}
	key := "search:v2:" + strings.ToLower(q) + ":" + offset
	list, err := s.cachedDramaList(key, 5*time.Minute, force, func(c context.Context) (*DramaList, []ProxyStream, error) {
		return s.up.FetchDramaSearch(c, q, offset)
	})
	if err != nil || list == nil {
		return list, err
	}
	s.catalogRecordList(list.Items, "search:"+strings.ToLower(q), 0)
	return list, nil
}

func (s *Service) DramaByID(ctx context.Context, dramaID string, force bool) (*Drama, error) {
	id, ok := CanonicalVideoID(dramaID)
	if !ok {
		return nil, ErrBadInput
	}
	key := "drama:" + id
	var d *Drama
	if !force {
		if _, fresh, found, err := s.st.CacheGet(key, &d); err == nil && found && fresh && d != nil {
			return d, nil
		}
	}
	d, err := cached(s, key, force, func() (*Drama, error) {
		cctx, cancel := context.WithTimeout(context.Background(), max(s.cfg.CollectTimeout, 75*time.Second))
		defer cancel()
		got, media, ferr := s.up.FetchDramaDetail(cctx, id)
		if ferr != nil {
			return nil, ferr
		}
		for _, m := range media {
			_ = s.st.MediaPut(m)
		}
		_ = s.st.CachePut(key, got, 30*time.Minute)
		return got, nil
	})
	if err != nil {
		return nil, err
	}
	if d == nil {
		return nil, ErrNotFound
	}
	return d, nil
}

func (s *Service) DramaRecommendations(ctx context.Context, dramaID, authorUID string, force bool) ([]Drama, error) {
	id, ok := CanonicalVideoID(dramaID)
	if !ok {
		return nil, ErrBadInput
	}
	if cleanDramaAuthorUID(authorUID) == "" {
		return []Drama{}, nil
	}
	key := "recommend:v1:" + id
	items, err := cached(s, key, force, func() ([]Drama, error) {
		cctx, cancel := context.WithTimeout(context.Background(), max(s.cfg.CollectTimeout, 75*time.Second))
		defer cancel()
		list, media, ferr := s.up.FetchDramaRecommendations(cctx, id, authorUID)
		if ferr != nil {
			return nil, ferr
		}
		for _, m := range media {
			_ = s.st.MediaPut(m)
		}
		out, _ := splitFreeDramas(list.Items)
		if out == nil {
			out = []Drama{}
		}
		_ = s.st.CachePut(key, out, 30*time.Minute)
		return out, nil
	})
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []Drama{}
	}
	return items, nil
}

// DramaSeriesByID returns the ordered episode list for a drama detail page. It shares the same
// series cache and signed-in collector path as the Stage 1 episode selector.
func (s *Service) DramaSeriesByID(ctx context.Context, dramaID string, meta *Drama, force bool) (*DramaSeries, error) {
	id, ok := CanonicalVideoID(dramaID)
	if !ok {
		return nil, ErrBadInput
	}
	sid := dramaSeriesID(id)
	if !force {
		var ds DramaSeries
		if _, fresh, found, err := s.st.CacheGet("series:"+sid, &ds); err == nil && found && len(ds.Parts) > 0 {
			if fresh {
				return &ds, nil
			}
			// Serve the stale list now and refresh it off the request: the request may
			// end (or hit its deadline) while the collector is still working, and a
			// refresh tied to it would be cancelled and never warm the cache.
			s.wg.Add(1)
			go func(meta *Drama) {
				defer s.wg.Done()
				bctx, cancel := context.WithTimeout(context.Background(), max(s.cfg.CollectTimeout, 60*time.Second))
				defer cancel()
				_, _ = s.DramaSeriesByID(bctx, id, meta, true)
			}(meta)
			return &ds, nil
		}
	}
	if meta == nil {
		m, err := s.DramaByID(ctx, id, false)
		if err != nil {
			return nil, err
		}
		meta = m
	}
	title, handle, total := meta.Title, meta.Author.Handle, meta.NumVideos
	ds, err := cached(s, "series:"+sid, force, func() (*DramaSeries, error) {
		return s.fetchDramaSeriesMeta(ctx, id, title, handle, total)
	})
	if err == nil {
		s.learnSeriesRelease(ds)
	}
	return ds, err
}

// isDramaFacingError reports whether a discovery error should prompt sign-in.
func isDramaSignInError(err error) bool {
	return errors.Is(err, ErrNotLoggedIn) || errors.Is(err, ErrSessionExpired) || errors.Is(err, ErrLoginUnavailable)
}
