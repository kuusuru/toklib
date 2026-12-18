package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
)

var (
	ErrNoItems    = errors.New("no extractable item in upstream payload")
	ErrBadPayload = errors.New("upstream payload is not valid JSON/HTML")
	reSSRScript   = regexp.MustCompile(`(?is)<script[^>]+id=["']__UNIVERSAL_DATA_FOR_REHYDRATION__["'][^>]*>(.*?)</script>`)
)

type Extracted struct {
	Creator    *Creator
	Videos     []Video
	Media      []ProxyStream
	Dropped    int
	Source     string
	Playlist   string
	Playlists  []DramaSeries
	HasMore    bool
	Incomplete bool
	Warning    string
	Total      int
}

func decodeJSON(b []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	err := dec.Decode(&v)
	return v, err
}

func asMap(v any) map[string]any { m, _ := v.(map[string]any); return m }
func asSlice(v any) []any        { s, _ := v.([]any); return s }

func asString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case json.Number:
		return t.String()
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(t)
	}
	return ""
}

func asInt64(v any) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(asString(v)), 10, 64)
	return n
}

func asInt(v any) int { return int(asInt64(v)) }
func asBool(v any) bool {
	b, ok := v.(bool)
	if ok {
		return b
	}
	s := asString(v)
	return s == "true" || s == "1"
}

func truthy(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		return strings.TrimSpace(t) != ""
	case []any:
		return len(t) > 0
	case map[string]any:
		return len(t) > 0
	}
	return false
}

func isHTTP(u string) bool { return strings.HasPrefix(strings.ToLower(u), "http") }

func mediaRow(media *[]ProxyStream, key, kind, ct, url, vid string) bool {
	if !isHTTP(url) {
		return false
	}
	*media = append(*media, ProxyStream{Key: key, URL: url, Kind: kind, ContentType: ct, VideoID: vid})
	return true
}

func firstURL(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case map[string]any:
		if u := asString(t["url"]); u != "" {
			return u
		}
		if list := asSlice(t["url_list"]); len(list) > 0 {
			return asString(list[0])
		}
	case []any:
		if len(t) > 0 {
			return firstURL(t[0])
		}
	}
	return ""
}

func firstOr(vs ...any) string {
	for _, v := range vs {
		if u := firstURL(v); u != "" {
			return u
		}
	}
	return ""
}

func isItemStructLike(m map[string]any) bool {
	_, hasID := m["id"]
	_, hasDesc := m["desc"]
	_, hasStats := m["stats"]
	return hasID && asMap(m["video"]) != nil && asMap(m["author"]) != nil && (hasDesc || hasStats)
}

type ssrFound struct {
	items    []map[string]any
	userInfo map[string]any
	user     map[string]any
	playlist *playlistFound
}

type playlistFound struct {
	title string
	items []map[string]any
}

func itemListFrom(v any) (items []map[string]any) {
	for _, e := range asSlice(v) {
		em := asMap(e)
		if isItemStructLike(em) {
			items = append(items, em)
		} else if inner := asMap(em["itemStruct"]); isItemStructLike(inner) {
			items = append(items, inner)
		}
	}
	return items
}

// scan walks the SSR document once, collecting itemStructs, userInfo and an explicit playlist.
func scan(v any, depth int, f *ssrFound) {
	if depth > 24 || len(f.items) >= 500 {
		return
	}
	if t := asMap(v); t != nil {
		if isItemStructLike(t) {
			f.items = append(f.items, t)
		}
		if ui := asMap(t["userInfo"]); ui != nil && f.userInfo == nil {
			f.userInfo, f.user = ui, asMap(ui["user"])
		}
		if f.playlist == nil && asString(t["title"]) != "" {
			if items := itemListFrom(t["itemList"]); len(items) > 0 {
				f.playlist = &playlistFound{CleanText(asString(t["title"]), 120), items}
			}
		}
		for _, c := range t {
			scan(c, depth+1, f)
		}
	} else if a := asSlice(v); a != nil {
		for _, c := range a {
			scan(c, depth+1, f)
		}
	}
}

var adSignalKeys = []string{"isAd", "isSponsored", "sponsored", "isCommerceAd", "isLive", "isLiveRoom", "isAdItem", "adInfo", "adsInfo", "sponsorInfo", "liveRoom", "cellRoom"}

// adSignal returns a reason when the item must be dropped at ingestion (sponsored / ad / LIVE).
func adSignal(m map[string]any) string { return adSignalExcept(m, "") }

func adSignalExcept(m map[string]any, skip string) string {
	for _, k := range adSignalKeys {
		if k == skip {
			continue
		}
		if truthy(m[k]) {
			return k
		}
	}
	for _, k := range []string{"itemType", "awemeType"} {
		if s := strings.ToLower(asString(m[k])); s == "101" || strings.Contains(s, "live") || strings.Contains(s, "ad") {
			return k
		}
	}
	return ""
}

// paidSignal reports a paywall/locked marker so those episodes are shown as skipped, never streamed.
func paidSignal(m map[string]any) string {
	for _, k := range []string{"isPaidContent", "isPaid", "paidContent", "isSeriesPaid", "seriesPaid", "paywall", "isPaywall", "isLocked", "isLockedContent", "lockedContent", "requiresPurchase", "needsPurchase", "isPurchaseRequired", "hasPaywall", "unplayable"} {
		if truthy(m[k]) {
			return k
		}
	}
	for _, k := range []string{"paidInfo", "paywallInfo", "seriesInfo", "purchaseInfo"} {
		if sub := asMap(m[k]); sub != nil {
			for _, sk := range []string{"isPaid", "isPaidContent", "isLocked", "paywall", "locked", "requiresPurchase"} {
				if truthy(sub[sk]) {
					return k + "." + sk
				}
			}
		}
	}
	if v, ok := m["playable"].(bool); ok && !v {
		return "playable=false"
	}
	return ""
}

func mapCreator(m map[string]any, followers int64) Creator {
	handle, ok := ValidHandle(CleanText(asString(m["uniqueId"]), 64))
	if !ok {
		handle = ""
	}
	c := Creator{ID: CleanText(asString(m["id"]), 32), Handle: handle, Nickname: CleanText(asString(m["nickname"]), 80), Verified: asBool(m["verified"]), Followers: asInt64(m["followerCount"])}
	if c.Followers == 0 {
		c.Followers = followers
	}
	if handle != "" {
		c.Avatar = LocalAvatarRoute(handle)
	}
	return c
}

// singleVideoDramaIsAd reports the one case where isAd:true is not an ad slot: a real itemStruct
// for a drama episode on its single-video page that carries dramaInfo and playable media, with no
// other ad or live signal. Feed and profile ingestion keeps the strict ad drop.
func singleVideoDramaIsAd(m, vm map[string]any) bool {
	if !truthy(m["isAd"]) || !truthy(m["dramaInfo"]) || adSignalExcept(m, "isAd") != "" {
		return false
	}
	if isHTTP(firstURL(vm["playAddr"])) || isHTTP(firstURL(vm["downloadAddr"])) {
		return true
	}
	// A paid/locked episode may legitimately have no playable URL; keep it visible as skipped.
	return paidSignal(m) != ""
}

// MapItem converts one upstream itemStruct-shaped map into the strict allowlist Video + media rows.
func MapItem(m map[string]any) (Video, []ProxyStream, bool) {
	return mapItem(m, false)
}

// MapVideoItem is MapItem for a single-video page. TikTok marks some organic drama episodes
// isAd:true there even though they carry dramaInfo and playable media; only that lone isAd signal
// is exempted. Paid/locked items still map as Paid and never get a play route or video media row.
func MapVideoItem(m map[string]any) (Video, []ProxyStream, bool) {
	return mapItem(m, true)
}

func mapItem(m map[string]any, singleVideo bool) (Video, []ProxyStream, bool) {
	id, ok := CanonicalVideoID(asString(m["id"]))
	vm := asMap(m["video"])
	if !ok || vm == nil {
		return Video{}, nil, false
	}
	if sig := adSignal(m); sig != "" && !(singleVideo && sig == "isAd" && singleVideoDramaIsAd(m, vm)) {
		return Video{}, nil, false
	}
	paid := paidSignal(m) != ""
	author, st := asMap(m["author"]), asMap(m["stats"])
	v := Video{
		ID: id, Caption: CleanText(asString(m["desc"]), 600), CreatedAt: asInt64(m["createTime"]),
		Creator: mapCreator(author, asInt64(asMap(m["authorStats"])["followerCount"])), Cover: LocalCoverRoute(id),
		Duration: asInt(vm["duration"]), Width: asInt(vm["width"]), Height: asInt(vm["height"]), Paid: paid,
		Stats:        Stats{Likes: asInt64(st["diggCount"]), Comments: asInt64(st["commentCount"]), Shares: asInt64(st["shareCount"]), Plays: asInt64(st["playCount"])},
		DramaChecked: true,
	}
	if di := asMap(m["dramaInfo"]); di != nil {
		if did, ok := CanonicalVideoID(asString(di["dramaID"])); ok {
			v.DramaID = did
			v.DramaTitle = CleanText(asString(di["dramaName"]), 80)
			if n := asInt(di["numVideos"]); n > 1 && n <= 9999 {
				v.EpisodeTotal = n
			}
			ep := 0
			if vd := asMap(di["DramaVideoData"]); vd != nil {
				ep = asInt(vd["EpisodeNumber"])
			}
			if ep == 0 {
				ep = asInt(di["EpisodeNumber"])
			}
			if ep > 0 && ep <= 9999 {
				v.EpisodeNumber = ep
			}
		}
	}
	if !paid {
		v.Play = LocalPlayRoute(id)
	}
	var media []ProxyStream
	if !paid {
		v.HasPlay = mediaRow(&media, "v:"+id, "video", "video/mp4", firstOr(vm["playAddr"], vm["downloadAddr"]), id)
	}
	mediaRow(&media, "c:"+id, "image", "image/jpeg", firstOr(vm["cover"], vm["originCover"], vm["reflowCover"]), id)
	if v.Creator.Handle != "" {
		mediaRow(&media, "a:"+v.Creator.Handle, "image", "image/jpeg", firstOr(author["avatarLarger"], author["avatarMedium"]), "")
	}
	return v, media, true
}

func mapItems(raw []map[string]any) (*Extracted, error) { return mapItemsMode(raw, false) }

func mapItemsMode(raw []map[string]any, singleVideo bool) (*Extracted, error) {
	ex, seenMedia, seenVideos := &Extracted{Source: "tier1"}, map[string]bool{}, map[string]bool{}
	for _, m := range raw {
		var v Video
		var media []ProxyStream
		var ok bool
		if singleVideo {
			v, media, ok = MapVideoItem(m)
		} else {
			v, media, ok = MapItem(m)
		}
		if !ok {
			ex.Dropped++
			continue
		}
		if seenVideos[v.ID] {
			continue
		}
		seenVideos[v.ID] = true
		ex.Videos = append(ex.Videos, v)
		for _, md := range media {
			if !seenMedia[md.Key] {
				seenMedia[md.Key] = true
				ex.Media = append(ex.Media, md)
			}
		}
	}
	if len(raw) == 0 {
		return nil, ErrNoItems
	}
	return ex, nil
}

// ParseHTMLPayload parses TikTok SSR HTML (mobile or desktop reflow shape) into allowlisted data.
func ParseHTMLPayload(html []byte) (*Extracted, error) {
	m := reSSRScript.FindSubmatch(html)
	if len(m) < 2 {
		return nil, ErrNoItems
	}
	doc, err := decodeJSON(m[1])
	if err != nil {
		return nil, ErrBadPayload
	}
	f := &ssrFound{}
	scan(doc, 0, f)
	var ex *Extracted
	if f.playlist != nil {
		if ex, _ = mapItems(f.playlist.items); ex != nil {
			ex.Playlist = f.playlist.title
		}
	}
	if ex == nil {
		if ex, err = mapItems(f.items); err != nil && f.user == nil {
			return nil, err
		}
	}
	if ex == nil {
		ex = &Extracted{Source: "tier1"}
	}
	if f.user != nil {
		c := mapCreator(f.user, 0)
		ex.Creator = &c
		if st := asMap(f.userInfo["stats"]); st != nil {
			c.Followers = asInt64(st["followerCount"])
		}
		hasAvatar := false
		for _, md := range ex.Media {
			hasAvatar = hasAvatar || md.Key == "a:"+c.Handle
		}
		if c.Handle != "" && !hasAvatar {
			mediaRow(&ex.Media, "a:"+c.Handle, "image", "image/jpeg", firstOr(f.user["avatarLarger"], f.user["avatarMedium"]), "")
		}
	}
	return ex, nil
}

// ParseYtDlpJSON maps yt-dlp -J output (single video, playlist, or flat entries) into the domain.
func ParseYtDlpJSON(data []byte) (*Extracted, error) {
	doc, err := decodeJSON(data)
	if err != nil {
		return nil, ErrBadPayload
	}
	ex, seen := &Extracted{Source: "yt-dlp"}, map[string]bool{}
	put := func(key, kind, ct, url, vid string) {
		if isHTTP(url) && !seen[key] {
			seen[key] = true
			ex.Media = append(ex.Media, ProxyStream{Key: key, URL: url, Kind: kind, ContentType: ct, VideoID: vid})
		}
	}
	addEntry := func(m map[string]any) {
		id, ok := CanonicalVideoID(asString(m["id"]))
		rawURL := asString(m["url"])
		if !ok || (isHTTP(rawURL) && !strings.Contains(rawURL, ".mp4") && !strings.Contains(rawURL, ".m3u8") && !strings.Contains(rawURL, "googlevideo")) {
			ex.Dropped++
			return
		}
		title := CleanText(asString(m["description"]), 600)
		if title == "" {
			title = CleanText(asString(m["title"]), 600)
		}
		handle, okH := ValidHandle(strings.TrimSuffix(asString(m["uploader_id"]), "?"))
		cr := Creator{ID: CleanText(asString(m["uploader_id"]), 32), Nickname: CleanText(asString(m["uploader"]), 80)}
		if okH {
			cr.Handle, cr.Avatar = handle, LocalAvatarRoute(handle)
		}
		v := Video{ID: id, Creator: cr, Caption: title, CreatedAt: asInt64(m["timestamp"]), Duration: asInt(m["duration"]),
			Cover: LocalCoverRoute(id), Play: LocalPlayRoute(id),
			Stats: Stats{Likes: asInt64(m["like_count"]), Comments: asInt64(m["comment_count"]), Plays: asInt64(m["view_count"])}}
		put("c:"+id, "image", "image/jpeg", firstURL(m["thumbnail"]), id)
		best, bestScore := "", -1
		for _, f := range asSlice(m["formats"]) {
			fm := asMap(f)
			u := asString(fm["url"])
			if !isHTTP(u) || (asString(fm["vcodec"]) == "none" && asInt(fm["height"]) == 0) {
				continue
			}
			if score := asInt(fm["height"])*10 + asInt(fm["width"]); score > bestScore {
				best, bestScore, v.Width, v.Height = u, score, asInt(fm["width"]), asInt(fm["height"])
			}
		}
		if best == "" && isHTTP(rawURL) {
			best = rawURL
		}
		if best != "" {
			v.HasPlay = true
			put("v:"+id, "video", "video/mp4", best, id)
		}
		ex.Videos = append(ex.Videos, v)
	}
	addAll := func(list []any) {
		for _, e := range list {
			if em := asMap(e); em != nil {
				addEntry(em)
			}
		}
	}
	if m := asMap(doc); m == nil {
		addAll(asSlice(doc))
	} else if entries := asSlice(m["entries"]); entries != nil {
		ex.Playlist = CleanText(asString(m["title"]), 120)
		addAll(entries)
	} else {
		addEntry(m)
	}
	ex.Videos = DedupeVideos(ex.Videos)
	if len(ex.Videos) == 0 {
		return nil, ErrNoItems
	}
	return ex, nil
}
