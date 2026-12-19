package main

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type DramaItemView struct {
	Drama
	Rank       int
	EPLabel    string
	ViewsLabel string
	Href       string
}

type EpisodeView struct {
	Number     int
	ID         string
	Label      string
	Paid       bool
	Current    bool
	Href       string
	PositionMs int64
	WatchedPct int
}

type DiscoverView struct {
	Title                string
	Tab                  string
	Query                string
	CategoryID           string
	SearchMode           bool
	Items                []DramaItemView
	Categories           []DramaCategory
	SelectedCategoryName string
	Error                string
	Notice               string
	Cursor               string
	HasMore              bool
	UpdatedLabel         string
	LoginBadge           string
	LoginClass           string
}

type DramaPageView struct {
	Title           string
	Error           string
	Drama           Drama
	ViewsLabel      string
	EPLabel         string
	FirstSeenLabel  string
	PlayHref        string
	PlayLabel       string
	CanPlay         bool
	Saved           bool
	EpisodeSeries   *DramaSeries
	Episodes        []EpisodeView
	EpisodeCount    int
	ShowMore        bool
	Recommendations []DramaItemView
	RecNote         string
	Note            string
	RefreshURL      string
	ResumeNumber    int
	LoginBadge      string
	LoginClass      string
}

type WatchView struct {
	Title            string
	Error            string
	Paid             bool
	LockedMsg        string
	Video            Video
	DramaID          string
	DramaTitle       string
	SeriesID         string
	Handle           string
	EpisodeLabel     string
	TopTitle         string
	BackHref         string
	BackLabel        string
	Episode          int
	EpisodeTotal     int
	DurationLabel    string
	StartMs          int64
	Saved            bool
	BookmarkKind     string
	BookmarkKey      string
	BookmarkLabel    string
	BookmarkSubtitle string
	NextHref         string
	NextLocked       int
	PrevHref         string
	EpisodeSeries    *DramaSeries
	Episodes         []EpisodeView
	Suggestions      []DramaItemView
	LoginBadge       string
	LoginClass       string
}

// ContinueItem is one Continue watching card: the saved position plus the drama title.
type ContinueItem struct {
	Progress
	Title string `json:"title"`
}

type ProgressView struct {
	VideoID       string
	Handle        string
	Caption       string
	Cover         string
	Href          string
	PositionLabel string
	Part          int
}

type BookmarkView struct {
	Label    string
	Subtitle string
	Href     string
	Kind     string
}

type MyListView struct {
	Title      string
	Saved      []DramaItemView
	Continue   []ProgressView
	Other      []BookmarkView
	Empty      bool
	LoginBadge string
	LoginClass string
}

func trimDecimal(v float64) string {
	s := strconv.FormatFloat(v, 'f', 1, 64)
	return strings.TrimSuffix(s, ".0")
}

func formatViews(n int64) string {
	switch {
	case n >= 1_000_000_000:
		v := float64(n) / 1_000_000_000
		if v >= 100 {
			return strconv.FormatFloat(v, 'f', 0, 64) + "B"
		}
		return trimDecimal(v) + "B"
	case n >= 1_000_000:
		v := float64(n) / 1_000_000
		if v >= 100 {
			return strconv.FormatFloat(v, 'f', 0, 64) + "M"
		}
		return trimDecimal(v) + "M"
	case n >= 1_000:
		v := float64(n) / 1_000
		if v >= 100 {
			return strconv.FormatFloat(v, 'f', 0, 64) + "K"
		}
		return trimDecimal(v) + "K"
	default:
		return strconv.FormatInt(n, 10)
	}
}

func formatDuration(seconds int) string {
	if seconds <= 0 {
		return ""
	}
	h, m, s := seconds/3600, (seconds%3600)/60, seconds%60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}

func formatTimeMs(ms int64) string {
	seconds := int(ms / 1000)
	if seconds < 0 {
		seconds = 0
	}
	h, m, s := seconds/3600, (seconds%3600)/60, seconds%60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}

func formatUpdated(epoch int64) string {
	if epoch <= 0 {
		return ""
	}
	return time.Unix(epoch, 0).Format("2 Jan 15:04")
}

func dramaItemView(d Drama, rank int) DramaItemView {
	v := DramaItemView{Drama: d, Rank: rank, Href: "/drama/" + d.ID}
	if d.NumVideos > 0 {
		v.EPLabel = strconv.Itoa(d.NumVideos) + " EP"
	}
	if d.Views > 0 {
		v.ViewsLabel = formatViews(d.Views) + " views"
	}
	return v
}

func dramaItemViews(list []Drama, rankStart int) []DramaItemView {
	out := make([]DramaItemView, 0, len(list))
	for _, d := range list {
		if d.Paid {
			continue
		}
		rank := 0
		if rankStart > 0 {
			rank = rankStart + len(out)
		}
		out = append(out, dramaItemView(d, rank))
	}
	return out
}

func episodeViews(ds *DramaSeries, current int) []EpisodeView {
	if ds == nil {
		return nil
	}
	out := make([]EpisodeView, 0, len(ds.Parts))
	for _, p := range ds.Parts {
		if p.Video.ID == "" || p.Number <= 0 {
			continue
		}
		ev := EpisodeView{Number: p.Number, ID: p.Video.ID, Label: p.Label, Paid: p.Video.Paid, Current: current > 0 && p.Number == current}
		if !ev.Paid && p.Video.HasPlay {
			ev.Href = "/watch/" + p.Video.ID
		} else {
			ev.Paid = true
		}
		out = append(out, ev)
	}
	return out
}

// applyEpisodeProgress fills each episode's watched share from the saved positions, so the
// episode list can draw a thin progress line per episode. Best effort: no progress rows
// simply means no lines.
func (s *Server) applyEpisodeProgress(eps []EpisodeView, seriesID string) {
	if len(eps) == 0 {
		return
	}
	byID := make(map[string]int, len(eps))
	for i := range eps {
		byID[eps[i].ID] = i
	}
	list, err := s.st.ProgressList(200)
	if err != nil {
		return
	}
	for _, p := range list {
		i, ok := byID[p.VideoID]
		if !ok {
			continue
		}
		if p.SeriesID != "" && seriesID != "" && p.SeriesID != seriesID {
			continue
		}
		eps[i].PositionMs = p.PositionMs
		if p.DurationMs > 0 {
			pct := int(p.PositionMs * 100 / p.DurationMs)
			if pct < 0 {
				pct = 0
			}
			if pct > 100 {
				pct = 100
			}
			eps[i].WatchedPct = pct
		}
	}
}

func friendlyDramaError(err error) string {
	switch {
	case errors.Is(err, ErrLoginUnavailable), errors.Is(err, ErrNotLoggedIn), errors.Is(err, ErrSessionExpired):
		return "Sign in to TikTok in TokLib to load dramas from TikTok."
	case errors.Is(err, ErrBadInput), errors.Is(err, ErrNotFound):
		return "That drama was not found on TikTok."
	case errors.Is(err, ErrNoItems):
		return "TikTok did not return that drama right now. Try again."
	default:
		return "Could not reach TikTok dramas right now. Try again in a moment."
	}
}

func (s *Server) loginBadgeFor() (string, string) {
	if s.up == nil {
		return "", ""
	}
	return s.loginBadge()
}

func (s *Server) dramaSaved(id string) bool {
	marks, err := s.st.BookmarkList()
	if err != nil {
		return false
	}
	for _, b := range marks {
		if b.Kind == "drama" && b.Key == id {
			return true
		}
	}
	return false
}

func (s *Server) creatorSaved(handle string) bool {
	marks, err := s.st.BookmarkList()
	if err != nil {
		return false
	}
	for _, b := range marks {
		if b.Kind == "creator" && b.Key == handle {
			return true
		}
	}
	return false
}

func (s *Server) handleDiscoverPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := CleanText(r.URL.Query().Get("q"), 80)
	tab := r.URL.Query().Get("tab")
	switch tab {
	case "popular", "new", "ranking", "categories":
	default:
		tab = "popular"
	}
	cat := r.URL.Query().Get("cat")
	if cid, ok := CanonicalVideoID(cat); ok {
		cat = cid
	} else {
		cat = ""
	}
	force := r.URL.Query().Get("refresh") == "1"
	v := DiscoverView{Title: "Discover", Tab: tab, Query: q, CategoryID: cat}
	v.LoginBadge, v.LoginClass = s.loginBadgeFor()
	if q != "" {
		v.SearchMode = true
		v.Title = "Search · " + q
		list, err := s.svc.SearchDramas(ctx, q, force)
		if err != nil {
			log.Printf("discover search %q: %v", CleanText(q, 40), err)
			v.Error = friendlyDramaError(err)
		} else if list != nil {
			v.Items = dramaItemViews(list.Items, 0)
			v.HasMore = list.HasMore
		}
	} else if tab == "categories" {
		cats, cerr := s.svc.DiscoverCategories(ctx, force)
		if cerr != nil {
			log.Printf("discover categories: %v", cerr)
			v.Error = friendlyDramaError(cerr)
		} else {
			v.Categories = cats
		}
		for _, c := range cats {
			if c.ID == cat {
				v.SelectedCategoryName = c.Name
				break
			}
		}
		if cat != "" {
			list, err := s.svc.DiscoverDramas(ctx, "popular", cat, "", force)
			if err != nil {
				log.Printf("discover category %s: %v", cat, err)
				if v.Error == "" {
					v.Error = friendlyDramaError(err)
				}
			} else if list != nil {
				v.Items = dramaItemViews(list.Items, 0)
			}
		} else if v.Error == "" {
			v.Notice = "Pick a category to see the dramas TikTok returns for it."
		}
	} else {
		list, err := s.svc.DiscoverDramas(ctx, tab, cat, "", force)
		if err != nil {
			log.Printf("discover %s: %v", tab, err)
			v.Error = friendlyDramaError(err)
		} else if list != nil {
			rankStart := 0
			if tab == "ranking" {
				rankStart = 1
			}
			v.Items = dramaItemViews(list.Items, rankStart)
			v.HasMore = list.HasMore
			v.Cursor = list.Cursor
			if list.UpdatedAt > 0 {
				v.UpdatedLabel = "Updated " + formatUpdated(list.UpdatedAt)
			}
		}
	}
	s.render(w, "discover", v, http.StatusOK)
}

func (s *Server) handleDramaPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, ok := CanonicalVideoID(r.PathValue("id"))
	if !ok {
		s.render(w, "drama", DramaPageView{Title: "Drama", Error: "That drama was not found on TikTok."}, http.StatusNotFound)
		return
	}
	force := r.URL.Query().Get("refresh") == "1"
	v := DramaPageView{Title: "Drama", RefreshURL: "/drama/" + id + "?refresh=1"}
	v.LoginBadge, v.LoginClass = s.loginBadgeFor()
	d, err := s.svc.DramaByID(ctx, id, force)
	if err != nil {
		log.Printf("drama detail %s: %v", id, err)
		v.Error = friendlyDramaError(err)
		s.render(w, "drama", v, http.StatusOK)
		return
	}
	v.Drama = *d
	v.Title = d.Title
	if d.Views > 0 {
		v.ViewsLabel = formatViews(d.Views) + " views"
	}
	if d.NumVideos > 0 {
		v.EPLabel = strconv.Itoa(d.NumVideos) + " EP"
	}
	// TikTok's publish time when known, else first-seen, always labelled for what it is.
	if row, ok, _ := s.st.CatalogGet(id); ok {
		switch {
		case row.ReleaseAt > 0:
			v.FirstSeenLabel = "Released " + time.Unix(row.ReleaseAt, 0).UTC().Format("2 Jan 2006")
		case row.FirstSeen > 0:
			v.FirstSeenLabel = "First seen " + time.Unix(row.FirstSeen, 0).UTC().Format("2 Jan 2006")
		}
	}
	v.ShowMore = len([]rune(d.Description)) > 180
	v.Saved = s.dramaSaved(id)

	ds, serr := s.svc.DramaSeriesByID(ctx, id, d, force)
	if serr != nil {
		log.Printf("drama episodes %s: %v", id, serr)
		v.Note = episodeFriendlyError(serr) + " The episode list can be retried."
	} else if ds != nil {
		v.EpisodeSeries = ds
		v.EpisodeCount = len(ds.Parts)
		v.Episodes = episodeViews(ds, 0)
		v.Note = ds.Note
	}

	// Find the most recent saved position among this drama's episodes.
	var resume *Progress
	sid := dramaSeriesID(id)
	epNumbers := map[string]int{}
	if ds != nil {
		for _, p := range ds.Parts {
			epNumbers[p.Video.ID] = p.Number
		}
	}
	if list, perr := s.st.ProgressList(60); perr == nil {
		for i := range list {
			p := list[i]
			num, isEp := epNumbers[p.VideoID]
			if !isEp {
				continue
			}
			if p.SeriesID != "" && p.SeriesID != sid {
				continue
			}
			if resume == nil || p.UpdatedAt > resume.UpdatedAt {
				pp := p
				pp.Part = num
				resume = &pp
			}
		}
	}
	if ds != nil {
		if resume != nil && resume.Part > 0 {
			v.ResumeNumber = resume.Part
			v.PlayHref = "/watch/" + resume.VideoID + "?t=" + strconv.FormatInt(resume.PositionMs, 10)
			v.PlayLabel = "Continue · Episode " + strconv.Itoa(resume.Part)
			v.CanPlay = true
			v.Episodes = episodeViews(ds, resume.Part)
			for i := range v.Episodes {
				if v.Episodes[i].Number == resume.Part && !v.Episodes[i].Paid {
					v.Episodes[i].Current = true
				}
			}
		} else {
			for _, p := range ds.Parts {
				if !p.Video.Paid && p.Video.HasPlay && p.Video.ID != "" {
					v.PlayHref = "/watch/" + p.Video.ID
					v.PlayLabel = "Play · " + p.Label
					v.CanPlay = true
					break
				}
			}
		}
	}
	if !v.CanPlay && v.Note == "" {
		v.Note = "No free episodes are available to play right now."
	}

	if d.AuthorUID != "" {
		recs, rerr := s.svc.DramaRecommendations(ctx, id, d.AuthorUID, false)
		if rerr != nil {
			log.Printf("drama recommendations %s: %v", id, rerr)
			v.RecNote = "More dramas could not load right now."
		} else {
			v.Recommendations = dramaItemViews(recs, 0)
			if len(v.Recommendations) > 12 {
				v.Recommendations = v.Recommendations[:12]
			}
		}
	}
	// Confirmed next-drama play from the player's end card: only after the viewer taps
	// Play, never silently. The drama page already chose Continue or the first free part.
	if r.URL.Query().Get("play") == "1" && v.PlayHref != "" {
		http.Redirect(w, r, v.PlayHref, http.StatusFound)
		return
	}
	s.render(w, "drama", v, http.StatusOK)
}

func (s *Server) handleWatchPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, ok := CanonicalVideoID(r.PathValue("id"))
	if !ok {
		s.render(w, "watch", WatchView{Title: "Watch", Error: "That video was not found."}, http.StatusNotFound)
		return
	}
	v := WatchView{Title: "Watch", BackHref: "/", BackLabel: "Home"}
	v.LoginBadge, v.LoginClass = s.loginBadgeFor()
	video, err := s.svc.ResolveVideo(ctx, id, false)
	if err != nil {
		log.Printf("watch resolve %s: %v", id, err)
		v.Error = friendlyError(err)
		s.render(w, "watch", v, http.StatusOK)
		return
	}
	v.Video = *video
	v.Handle = video.Creator.Handle
	v.StartMs = parseStartMs(r)
	if v.StartMs > 0 {
		// A ?t= goes through the same rule as a saved position: a stale link at (or
		// near) the end must not seek to the last quarter second and auto-advance.
		v.StartMs = resumePositionMs(Progress{PositionMs: v.StartMs}, video.Duration)
	}
	v.DurationLabel = formatDuration(video.Duration)
	v.Title = "Watch"
	if video.Paid {
		v.Paid = true
		v.LockedMsg = "Paid episode — skipped. Paid or locked episodes are never streamed."
		if video.DramaID != "" {
			v.DramaID = video.DramaID
			v.DramaTitle = video.DramaTitle
			v.BackHref = "/drama/" + video.DramaID
			v.BackLabel = "Drama"
			v.TopTitle = video.DramaTitle
		}
		s.render(w, "watch", v, http.StatusOK)
		return
	}
	// Resume: a direct /watch/{id} open with no ?t= picks up the saved position for this
	// episode, so closing the app and coming back does not restart the episode.
	if v.StartMs == 0 {
		if p, ok, perr := s.st.ProgressGet(id); perr == nil && ok {
			v.StartMs = resumePositionMs(p, video.Duration)
		}
	}
	if video.DramaID != "" {
		v.DramaID = video.DramaID
		v.DramaTitle = video.DramaTitle
		v.Episode = video.EpisodeNumber
		v.EpisodeTotal = video.EpisodeTotal
		v.BackHref = "/drama/" + video.DramaID
		v.BackLabel = "Drama"
		var meta *Drama
		if d, derr := s.svc.DramaByID(ctx, video.DramaID, false); derr == nil && d != nil {
			meta = d
			if v.DramaTitle == "" {
				v.DramaTitle = d.Title
			}
			if v.EpisodeTotal == 0 {
				v.EpisodeTotal = d.NumVideos
			}
		}
		if meta == nil {
			meta = &Drama{ID: video.DramaID, Title: v.DramaTitle, NumVideos: max(video.EpisodeTotal, video.EpisodeNumber)}
		}
		sid := dramaSeriesID(video.DramaID)
		v.SeriesID = sid
		ds, serr := s.svc.DramaSeriesByID(ctx, video.DramaID, meta, false)
		if serr != nil {
			log.Printf("watch episodes %s: %v", video.ID, serr)
		} else if ds != nil {
			v.EpisodeSeries = ds
			if v.Episode == 0 {
				for _, p := range ds.Parts {
					if p.Video.ID == id {
						v.Episode = p.Number
						break
					}
				}
			}
			if v.EpisodeTotal == 0 {
				v.EpisodeTotal = ds.Total
			}
			if v.EpisodeTotal == 0 {
				v.EpisodeTotal = len(ds.Parts)
			}
			v.Episodes = episodeViews(ds, v.Episode)
			s.applyEpisodeProgress(v.Episodes, v.SeriesID)
			prevNum := 0
			for i := range ds.Parts {
				p := ds.Parts[i]
				if p.Number >= v.Episode {
					break
				}
				// Only the immediately preceding numbered part counts: never skip a
				// paid/locked episode and never wrap.
				if p.Number > prevNum {
					prevNum = p.Number
					v.PrevHref = ""
					if !p.Video.Paid && p.Video.HasPlay && p.Video.ID != "" {
						v.PrevHref = "/watch/" + p.Video.ID
					}
				}
			}
			for i := range ds.Parts {
				p := ds.Parts[i]
				if p.Number <= v.Episode {
					continue
				}
				if p.Video.Paid || !p.Video.HasPlay {
					v.NextLocked = p.Number
				} else {
					v.NextHref = "/watch/" + p.Video.ID
				}
				break
			}
		}
		if v.Episode > 0 {
			v.EpisodeLabel = "Episode " + strconv.Itoa(v.Episode)
		}
		if v.EpisodeTotal > 0 && v.Episode > 0 {
			v.Title = fmt.Sprintf("%s · Episode %d of %d", v.DramaTitle, v.Episode, v.EpisodeTotal)
		} else if v.Episode > 0 {
			v.Title = v.DramaTitle + " · Episode " + strconv.Itoa(v.Episode)
		} else if v.DramaTitle != "" {
			v.Title = v.DramaTitle
		}
		v.TopTitle = v.DramaTitle
		if v.TopTitle == "" {
			v.TopTitle = "Drama"
		}
		if meta != nil && meta.AuthorUID != "" {
			if recs, rerr := s.svc.DramaRecommendations(ctx, video.DramaID, meta.AuthorUID, false); rerr == nil {
				v.Suggestions = dramaItemViews(recs, 0)
				if len(v.Suggestions) > 8 {
					v.Suggestions = v.Suggestions[:8]
				}
			} else {
				log.Printf("watch recommendations %s: %v", video.ID, rerr)
			}
		}
		v.BookmarkKind = "drama"
		v.BookmarkKey = video.DramaID
		v.BookmarkLabel = v.DramaTitle
		if v.BookmarkLabel == "" {
			v.BookmarkLabel = "Drama"
		}
		v.BookmarkSubtitle = v.EpisodeLabel
		v.Saved = s.dramaSaved(video.DramaID)
	} else {
		if video.Caption != "" {
			v.Title = CleanText(video.Caption, 80)
		}
		v.TopTitle = "@" + v.Handle
		if handle, ok := ValidHandle(v.Handle); ok {
			v.BookmarkKind = "creator"
			v.BookmarkKey = handle
			v.BookmarkLabel = "@" + handle
			v.BookmarkSubtitle = CleanText(video.Caption, 100)
			v.Saved = s.creatorSaved(handle)
		}
	}
	s.render(w, "watch", v, http.StatusOK)
}

// resumePositionMs is the saved position to jump back to, or 0 when it is too early to
// matter or so close to the end that resuming would skip the episode.
func resumePositionMs(p Progress, durationSec int) int64 {
	if p.PositionMs < 3000 {
		return 0
	}
	dur := int64(durationSec) * 1000
	if dur <= 0 {
		dur = p.DurationMs
	}
	if dur > 0 {
		if p.PositionMs >= dur-2000 || p.PositionMs > dur*95/100 {
			return 0
		}
	} else if p.PositionMs > 4*3600*1000 {
		// Unknown duration: never resume from an implausible position.
		return 0
	}
	return p.PositionMs
}

func (s *Server) handleMyListPage(w http.ResponseWriter, r *http.Request) {
	v := MyListView{Title: "My List"}
	v.LoginBadge, v.LoginClass = s.loginBadgeFor()
	ctx := r.Context()
	marks, err := s.st.BookmarkList()
	if err != nil {
		log.Printf("mylist bookmarks: %v", err)
	}
	seenDrama := map[string]bool{}
	for _, b := range marks {
		switch b.Kind {
		case "drama":
			if seenDrama[b.Key] || len(v.Saved) >= 24 {
				continue
			}
			seenDrama[b.Key] = true
			d, derr := s.svc.DramaByID(ctx, b.Key, false)
			if derr != nil || d == nil {
				d = &Drama{ID: b.Key, Title: b.Label}
			}
			v.Saved = append(v.Saved, dramaItemView(*d, 0))
		case "series":
			if reSeriesID.MatchString(b.Key) {
				v.Other = append(v.Other, BookmarkView{Label: b.Label, Subtitle: b.Subtitle, Href: "/series/" + b.Key, Kind: "Drama queue"})
			}
		case "creator":
			if h, ok := ValidHandle(b.Key); ok {
				v.Other = append(v.Other, BookmarkView{Label: b.Label, Subtitle: b.Subtitle, Href: "/resolve?url=%40" + h, Kind: "@" + h})
			}
		}
	}
	if progs, perr := s.st.ProgressList(12); perr == nil {
		for _, p := range progs {
			if _, ok := CanonicalVideoID(p.VideoID); !ok {
				continue
			}
			pv := ProgressView{VideoID: p.VideoID, Handle: p.Handle, Caption: CleanText(p.Caption, 120), Cover: LocalCoverRoute(p.VideoID), PositionLabel: formatTimeMs(p.PositionMs), Part: p.Part}
			pv.Href = "/watch/" + p.VideoID
			if p.PositionMs > 0 {
				pv.Href += "?t=" + strconv.FormatInt(p.PositionMs, 10)
			}
			v.Continue = append(v.Continue, pv)
		}
	}
	v.Empty = len(v.Saved) == 0 && len(v.Continue) == 0 && len(v.Other) == 0
	s.render(w, "mylist", v, http.StatusOK)
}
