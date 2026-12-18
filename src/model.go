package main

import (
	"crypto/sha1"
	"encoding/hex"
	"regexp"
	"strings"
)

// Strict allowlist domain structs: anything upstream that is not mapped here is discarded.
type Creator struct {
	ID        string `json:"id"`
	Handle    string `json:"handle"`
	Nickname  string `json:"nickname"`
	Avatar    string `json:"avatar"`
	Verified  bool   `json:"verified"`
	Followers int64  `json:"followers"`
}

type Stats struct {
	Likes    int64 `json:"likes"`
	Comments int64 `json:"comments"`
	Shares   int64 `json:"shares"`
	Plays    int64 `json:"plays"`
}

type Video struct {
	ID            string  `json:"id"`
	Creator       Creator `json:"creator"`
	Caption       string  `json:"caption"`
	CreatedAt     int64   `json:"created_at"`
	Duration      int     `json:"duration"`
	Width         int     `json:"width"`
	Height        int     `json:"height"`
	Stats         Stats   `json:"stats"`
	Cover         string  `json:"cover"`
	Play          string  `json:"play"`
	HasPlay       bool    `json:"has_play"`
	Paid          bool    `json:"paid,omitempty"`
	DramaID       string  `json:"drama_id,omitempty"`
	DramaTitle    string  `json:"drama_title,omitempty"`
	EpisodeNumber int     `json:"episode_number,omitempty"`
	EpisodeTotal  int     `json:"episode_total,omitempty"`
	DramaChecked  bool    `json:"drama_checked,omitempty"`
}

type Part struct {
	Number int    `json:"number"`
	Final  bool   `json:"final"`
	Total  int    `json:"total,omitempty"`
	Label  string `json:"label"`
	Video  Video  `json:"video"`
}

type DramaSeries struct {
	ID           string `json:"id"`
	Handle       string `json:"handle"`
	Title        string `json:"title"`
	Total        int    `json:"total,omitempty"`
	Source       string `json:"source"`
	HasMore      bool   `json:"has_more,omitempty"`
	NeedsEarlier bool   `json:"needs_earlier,omitempty"`
	PaidParts    int    `json:"paid_parts,omitempty"`
	Note         string `json:"note,omitempty"`
	Parts        []Part `json:"parts"`
}

type FeedPage struct {
	Creator Creator       `json:"creator"`
	Videos  []Video       `json:"videos"`
	Series  []DramaSeries `json:"series,omitempty"`
	HasMore bool          `json:"has_more,omitempty"`
	Note    string        `json:"note,omitempty"`
}

// Drama and DramaList are allowlisted public drama metadata mapped from TikTok's signed-in
// discovery, search, detail and recommendation endpoints. Fields TikTok does not return (ratings,
// release year, seasons, downloads) are deliberately absent.
type DramaTag struct {
	ID   string `json:"id,omitempty"`
	Key  string `json:"key,omitempty"`
	Name string `json:"name"`
}

type DramaAuthor struct {
	UID      string `json:"uid,omitempty"`
	Handle   string `json:"handle,omitempty"`
	Nickname string `json:"nickname,omitempty"`
	Avatar   string `json:"avatar,omitempty"`
}

type Drama struct {
	ID             string      `json:"id"`
	Title          string      `json:"title"`
	Description    string      `json:"description,omitempty"`
	Cover          string      `json:"cover,omitempty"`
	Author         DramaAuthor `json:"author,omitempty"`
	AuthorUID      string      `json:"author_uid,omitempty"`
	NumVideos      int         `json:"num_videos,omitempty"`
	Views          int64       `json:"views,omitempty"`
	TotalDuration  int64       `json:"total_duration,omitempty"`
	IsLimitedFree  bool        `json:"is_limited_free,omitempty"`
	LabelHot       bool        `json:"label_hot,omitempty"`
	LabelNew       bool        `json:"label_new,omitempty"`
	Paid           bool        `json:"paid,omitempty"`
	FirstEpisodeID string      `json:"first_episode_id,omitempty"`
	ReleaseAt      int64       `json:"release_at,omitempty"`
	Themes         []DramaTag  `json:"themes,omitempty"`
}

type DramaTheme struct {
	ID   string `json:"id"`
	Key  string `json:"key,omitempty"`
	Name string `json:"name"`
	Type int    `json:"type,omitempty"`
}

type DramaList struct {
	Items     []Drama `json:"items"`
	Cursor    string  `json:"cursor,omitempty"`
	HasMore   bool    `json:"has_more"`
	UpdatedAt int64   `json:"updated_at,omitempty"`
}

type DramaCategory struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type int    `json:"type,omitempty"`
}

// ProxyStream is server-only; URL is never serialised to the client.
type ProxyStream struct {
	Key         string `json:"-"`
	URL         string `json:"-"`
	Cookie      string `json:"-"`
	Kind        string `json:"kind"`
	ContentType string `json:"content_type"`
	VideoID     string `json:"-"`
}

type Progress struct {
	VideoID    string `json:"video_id"`
	Handle     string `json:"handle"`
	Caption    string `json:"caption"`
	Cover      string `json:"cover"`
	SeriesID   string `json:"series_id,omitempty"`
	Part       int    `json:"part,omitempty"`
	PositionMs int64  `json:"position_ms"`
	DurationMs int64  `json:"duration_ms"`
	UpdatedAt  int64  `json:"updated_at"`
}

type Bookmark struct {
	Kind      string `json:"kind"`
	Key       string `json:"key"`
	Label     string `json:"label"`
	Subtitle  string `json:"subtitle,omitempty"`
	CreatedAt int64  `json:"created_at"`
}

type ResolveResult struct {
	Kind       string        `json:"kind"` // video | creator | series
	Video      *Video        `json:"video,omitempty"`
	Creator    *Creator      `json:"creator,omitempty"`
	Series     *DramaSeries  `json:"series,omitempty"`
	Videos     []Video       `json:"videos,omitempty"`
	SeriesList []DramaSeries `json:"series_list,omitempty"`
	Note       string        `json:"note,omitempty"`
}

var (
	reVideoID  = regexp.MustCompile(`^[0-9]{5,25}$`)
	reHandle   = regexp.MustCompile(`^[A-Za-z0-9_.]{1,64}$`)
	reURLThing = regexp.MustCompile(`(?i)(?:https?|wss?|ftp)://\S*|(?:https?|wss?|ftp):\S*`)
	reWWW      = regexp.MustCompile(`(?i)\bwww\.`)
	reSpaces   = regexp.MustCompile(`\s+`)
)

func CanonicalVideoID(s string) (string, bool) {
	id := strings.TrimSpace(s)
	return id, reVideoID.MatchString(id)
}

func ValidHandle(s string) (string, bool) {
	h := strings.TrimPrefix(strings.TrimSpace(s), "@")
	return h, reHandle.MatchString(h)
}

// DedupeVideos keeps the first occurrence of each canonical numeric ID and drops invalid IDs.
func DedupeVideos(videos []Video) []Video {
	out, seen := make([]Video, 0, len(videos)), map[string]bool{}
	for _, v := range videos {
		id, ok := CanonicalVideoID(v.ID)
		if _, dup := seen[id]; ok && !dup {
			seen[id], v.ID = true, id
			out = append(out, v)
		}
	}
	return out
}

// StripURLs removes every external URL, scheme token and protocol-relative marker from free text.
func StripURLs(s string) string {
	s = reWWW.ReplaceAllString(reURLThing.ReplaceAllString(s, " "), " ")
	for _, x := range []string{"//", "http:", "https:"} {
		s = strings.ReplaceAll(s, x, " ")
	}
	return strings.TrimSpace(reSpaces.ReplaceAllString(s, " "))
}

func CleanText(s string, max int) string {
	s = strings.TrimSpace(StripURLs(strings.ToValidUTF8(s, "")))
	if r := []rune(s); max > 0 && len(r) > max {
		s = strings.TrimSpace(string(r[:max]))
	}
	return s
}

func LocalPlayRoute(id string) string  { return "/s/v/" + id }
func LocalCoverRoute(id string) string { return "/s/c/" + id }
func LocalAvatarRoute(h string) string { return "/s/a/" + h }

func AttachLocalRoutes(v Video) Video {
	v.Cover = LocalCoverRoute(v.ID)
	if v.Paid {
		v.Play, v.HasPlay = "", false
	} else {
		v.Play = LocalPlayRoute(v.ID)
	}
	return v
}

func seriesID(handle, title string) string {
	sum := sha1.Sum([]byte(strings.ToLower(strings.TrimSpace(handle)) + "|" + strings.ToLower(title)))
	return "s_" + hex.EncodeToString(sum[:])[:10]
}

func dramaSeriesID(dramaID string) string {
	sum := sha1.Sum([]byte("drama|" + strings.TrimSpace(dramaID)))
	return "s_" + hex.EncodeToString(sum[:])[:10]
}
