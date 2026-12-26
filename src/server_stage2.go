package main

import (
	"context"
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
	Rank         int
	EPLabel      string
	EpisodesText string
	ViewsLabel   string
	PrimaryGenre string
	Description  string
	PlayHref     string
	Saved        bool
	Href         string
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
	Finished   bool
}

type DiscoverView struct {
	Title                string
	Tab                  string
	Query                string
	CategoryID           string
	GenreSlug            string
	GenreName            string
	Sort                 string
	EpisodesFilter       string
	SearchMode           bool
	Total                int
	CatalogTotal         int
	Items                []DramaItemView
	TopMatch             *DramaItemView
	RestItems            []DramaItemView
	Genres               []onboardingGenre
	GenresTop            []onboardingGenre
	ShowAllGenres        bool
	Categories           []DramaCategory
	CategoriesTop        []DramaCategory
	SelectedCategoryName string
	Error                string
	Notice               string
	Cursor               string
	HasMore              bool
	UpdatedLabel         string
	Heading              string
	IsRank               bool
	UsingLocal           bool
}

type DramaPageView struct {
	Title           string
	Error           string
	NotFound        bool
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
	RangeSize       int
	ShowMore        bool
	Genres          []Genre
	Recommendations []DramaItemView
	RecNote         string
	Note            string
	RefreshURL      string
	ResumeNumber    int
	// SeriesFailed marks a page whose episode list could not be fetched, so the
	// action offers a retry instead of claiming there is nothing to play.
	SeriesFailed bool
	// P3.4 reviews: approved-only summary, the first page of approved reviews
	// and the signed-in profile's own review for the form.
	ReviewAverage float64
	ReviewCount   int64
	Reviews       []Review
	MyReview      *Review
	SignedIn      bool
	// Paywall is the unlock banner data: plans, entitlement state and kids rule.
	Paywall PaywallView
}

type WatchView struct {
	Title             string
	Error             string
	NotFound          bool
	Paid              bool
	EntitlementLocked bool
	LockedMsg         string
	Video             Video
	DramaID           string
	DramaTitle        string
	SeriesID          string
	EpisodeLabel      string
	TopTitle          string
	BackHref          string
	BackLabel         string
	Episode           int
	EpisodeTotal      int
	DurationLabel     string
	StartMs           int64
	Saved             bool
	BookmarkKind      string
	BookmarkKey       string
	BookmarkLabel     string
	BookmarkSubtitle  string
	NextHref          string
	NextPlay          string
	NextLocked        int
	RangeSize         int
	PrevHref          string
	EpisodeSeries     *DramaSeries
	Episodes          []EpisodeView
	UpNextMs          int
	AutoplayDefault   string
	Suggestions       []DramaItemView
	// Paywall backs the locked-episode sheet.
	Paywall PaywallView
}

// ContinueItem is one Continue watching card: the saved position plus the drama title.
type ContinueItem struct {
	Progress
	Title        string `json:"title"`
	EpisodeTotal int    `json:"episode_total,omitempty"`
}

type ProgressView struct {
	VideoID       string
	Title         string
	Caption       string
	Cover         string
	Href          string
	PositionLabel string
	Part          int
	EpisodeTotal  int
	Pct           int
}

type BookmarkView struct {
	Label    string
	Subtitle string
	Href     string
	Kind     string
}

type MyListView struct {
	Title    string
	Saved    []DramaItemView
	Continue []ProgressView
	Other    []BookmarkView
	Empty    bool
	SignedIn bool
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
	v := DramaItemView{
		Drama:       d,
		Rank:        rank,
		Href:        "/drama/" + d.ID,
		PlayHref:    "/drama/" + d.ID + "?play=1",
		Description: CleanText(d.Description, 400),
	}
	if d.NumVideos > 0 {
		v.EPLabel = strconv.Itoa(d.NumVideos) + " EP"
		if d.NumVideos == 1 {
			v.EpisodesText = "1 episode"
		} else {
			v.EpisodesText = strconv.Itoa(d.NumVideos) + " episodes"
		}
	}
	if d.Views > 0 {
		v.ViewsLabel = formatViews(d.Views) + " views"
	}
	if len(d.Themes) > 0 {
		v.PrimaryGenre = CleanText(d.Themes[0].Name, 40)
	}
	return v
}

func (s *Server) catalogRowsToItemViews(rows []CatalogRow, rankStart int) []DramaItemView {
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		if r.ID != "" {
			ids = append(ids, r.ID)
		}
	}
	primaryGenres, _ := s.st.PrimaryGenresByDramaIDs(ids)
	out := make([]DramaItemView, 0, len(rows))
	for _, row := range rows {
		d := row.Drama
		if d.Paid {
			continue
		}
		d.Title = row.DisplayTitle()
		d.Description = row.DisplayDescription()
		if row.ReleaseAt > 0 && d.ReleaseAt == 0 {
			d.ReleaseAt = row.ReleaseAt
		}
		rank := 0
		if rankStart > 0 {
			rank = rankStart + len(out)
		}
		v := dramaItemView(d, rank)
		if g := primaryGenres[d.ID]; g != "" {
			v.PrimaryGenre = g
		}
		out = append(out, v)
	}
	return out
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
func (s *Server) applyEpisodeProgress(eps []EpisodeView, seriesID string, profile int64) {
	if len(eps) == 0 || profile <= 0 {
		return
	}
	byID := make(map[string]int, len(eps))
	for i := range eps {
		byID[eps[i].ID] = i
	}
	list, err := s.st.ProgressListForSeries(seriesID, profile)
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
		eps[i].Finished = progressFinished(p)
	}
}

// applyAPIProgress adds watched_pct / finished / position_ms to each /api/episodes
// part map, from the same saved positions as applyEpisodeProgress. Best effort.
func (s *Server) applyAPIProgress(parts []map[string]any, seriesID string, profile int64) {
	if len(parts) == 0 || profile <= 0 {
		return
	}
	list, err := s.st.ProgressListForSeries(seriesID, profile)
	if err != nil {
		return
	}
	byID := make(map[string]Progress, len(list))
	for _, p := range list {
		byID[p.VideoID] = p
	}
	for _, pm := range parts {
		vid, _ := pm["video"].(map[string]any)["id"].(string)
		if vid == "" {
			continue
		}
		p, ok := byID[vid]
		if !ok || (p.SeriesID != "" && seriesID != "" && p.SeriesID != seriesID) {
			continue
		}
		pm["position_ms"] = p.PositionMs
		pm["finished"] = progressFinished(p)
		if p.DurationMs > 0 {
			pct := int(p.PositionMs * 100 / p.DurationMs)
			if pct < 0 {
				pct = 0
			}
			if pct > 100 {
				pct = 100
			}
			pm["watched_pct"] = pct
		}
	}
}

func friendlyDramaError(err error) string {
	switch {
	case errors.Is(err, ErrLoginUnavailable), errors.Is(err, ErrNotLoggedIn), errors.Is(err, ErrSessionExpired):
		return "Dramas are not available right now. Try again shortly."
	case errors.Is(err, ErrBadInput), errors.Is(err, ErrNotFound):
		return "That drama was not found."
	case errors.Is(err, ErrNoItems):
		return "The drama source did not return that drama right now. Try again."
	default:
		return "Could not reach dramas right now. Try again in a moment."
	}
}

func isCatalogNotFound(err error, st *Store) bool {
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrNoItems) || errors.Is(err, ErrBadInput) {
		return true
	}
	if errors.Is(err, ErrLoginUnavailable) || errors.Is(err, ErrNotLoggedIn) || errors.Is(err, ErrSessionExpired) {
		if st != nil {
			if counts, cerr := st.CatalogCounts(); cerr == nil && counts.Total > 0 {
				return true
			}
		}
	}
	return false
}

func (s *Server) dramaSaved(id string, profile int64) bool {
	if profile <= 0 {
		return false
	}
	marks, err := s.st.BookmarkList(profile)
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

func (s *Server) handleDiscoverPage(w http.ResponseWriter, r *http.Request) {
	if !s.viewer(r).SignedIn() {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Cloudflare-CDN-Cache-Control", "no-store")
		http.Redirect(w, r, "/signin", http.StatusFound)
		return
	}
	ctx := r.Context()
	q := CleanText(r.URL.Query().Get("q"), 80)
	tab := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("tab")))
	switch tab {
	case "popular", "new", "ranking", "categories":
	default:
		tab = "popular"
	}
	rawSort := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("sort")))
	genreParam := strings.TrimSpace(r.URL.Query().Get("genre"))
	epFilter := NormalizeEpisodesFilter(r.URL.Query().Get("episodes"))
	cat := r.URL.Query().Get("cat")
	if cid, ok := CanonicalVideoID(cat); ok {
		cat = cid
	} else {
		cat = ""
	}
	force := s.adminParam(r, "refresh")

	// Load canonical genres with onboarding card artwork.
	allGenres, _ := s.st.OnboardingGenres(assetURL("onboarding-fallback.jpg"))
	activeGenres := make([]onboardingGenre, 0, len(allGenres))
	for _, g := range allGenres {
		if g.Count > 0 {
			activeGenres = append(activeGenres, g)
		}
	}
	genresTop := activeGenres
	if len(genresTop) > 8 {
		genresTop = genresTop[:8]
	}

	publishedTotal, _ := s.st.CatalogPublishedCount()
	v := DiscoverView{
		Title:          "Discover",
		Tab:            tab,
		Query:          q,
		CategoryID:     cat,
		EpisodesFilter: epFilter,
		CatalogTotal:   publishedTotal,
		Genres:         activeGenres,
		GenresTop:      genresTop,
		ShowAllGenres:  r.URL.Query().Get("all") == "1",
		Heading:        "Discover dramas",
	}

	if genreParam != "" {
		if g, ok, err := s.st.GenreBySlug(genreParam); err == nil && ok {
			v.GenreSlug = g.Slug
			v.GenreName = g.Name
			v.Heading = g.Name
			v.Title = g.Name + " · Discover"
		} else {
			v.GenreSlug = genreSlug(genreParam)
			v.GenreName = CleanText(genreParam, 60)
			v.Heading = v.GenreName
		}
	}

	// Map tab to allow-listed catalog sort unless an explicit ?sort= parameter is set.
	effSort := "views"
	switch tab {
	case "new":
		effSort = "newest"
	case "ranking":
		effSort = "rank"
	}
	if rawSort != "" && rawSort != "default" {
		effSort = NormalizeCatalogSort(rawSort)
		if v.GenreSlug == "" && tab != "categories" {
			switch effSort {
			case "newest":
				v.Tab = "new"
			case "rank":
				v.Tab = "ranking"
			case "views":
				v.Tab = "popular"
			}
		}
	}
	v.Sort = effSort
	v.IsRank = v.Tab == "ranking" || effSort == "rank"

	if q != "" {
		v.SearchMode = true
		v.Title = "Search · " + q
		searchSort := NormalizeSearchSort(rawSort)
		v.Sort = searchSort
		v.IsRank = false
		if publishedTotal > 0 && !force {
			v.UsingLocal = true
			if r.URL.Query().Get("format") != "html" && v.GenreSlug == "" && epFilter == "" && s.up != nil && s.up.LoginState() == loginActive {
				_, _ = s.svc.SearchDramas(ctx, q, false)
			}
			rows, total, err := s.st.CatalogSearchFiltered(q, v.GenreSlug, epFilter, searchSort, 0, 48)
			if err != nil {
				log.Printf("discover local search %q: %v", CleanText(q, 40), err)
				v.Error = "Could not search dramas right now. Try again in a moment."
			} else {
				v.Items = s.catalogRowsToItemViews(rows, 0)
				v.Total = total
				v.HasMore = total > len(v.Items)
			}
		} else {
			list, err := s.svc.SearchDramas(ctx, q, force)
			if err != nil {
				log.Printf("discover search %q: %v", CleanText(q, 40), err)
				v.Error = friendlyDramaError(err)
			} else if list != nil {
				v.Items = dramaItemViews(list.Items, 0)
				v.Total = len(v.Items)
				v.HasMore = list.HasMore
			}
		}
		if len(v.Items) > 0 {
			v.Items[0].Saved = s.dramaSaved(v.Items[0].ID, s.viewer(r).ProfileID)
			top := v.Items[0]
			v.TopMatch = &top
			if len(v.Items) > 1 {
				v.RestItems = v.Items[1:]
			}
		}
	} else if publishedTotal > 0 && !force && cat == "" {
		v.UsingLocal = true
		rows, total, err := s.st.CatalogQuery(CatalogFilter{
			GenreSlug: v.GenreSlug,
			Sort:      effSort,
			Episodes:  epFilter,
			Offset:    0,
			Limit:     48,
		})
		if err != nil {
			log.Printf("discover local catalog: %v", err)
			v.Error = "Could not load dramas right now. Try again in a moment."
		} else {
			rankStart := 0
			if v.IsRank {
				rankStart = 1
			}
			v.Items = s.catalogRowsToItemViews(rows, rankStart)
			v.Total = total
			v.HasMore = total > len(v.Items)
			if v.GenreName != "" {
				v.SelectedCategoryName = v.GenreName
			} else if v.Tab == "categories" {
				v.SelectedCategoryName = "All categories"
			}
		}
	} else if tab == "categories" {
		cats, cerr := s.svc.DiscoverCategories(ctx, force)
		if cerr != nil {
			log.Printf("discover categories: %v", cerr)
			v.Error = friendlyDramaError(cerr)
		} else {
			v.Categories = cats
			if len(cats) > 12 {
				v.CategoriesTop = cats[:12]
			} else {
				v.CategoriesTop = cats
			}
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
				v.Total = len(v.Items)
			}
		} else {
			// All categories: popular feed, no category filter.
			v.SelectedCategoryName = "All categories"
			if v.Error == "" {
				list, err := s.svc.DiscoverDramas(ctx, "popular", "", "", force)
				if err != nil {
					log.Printf("discover all categories: %v", err)
					v.Error = friendlyDramaError(err)
				} else if list != nil {
					v.Items = dramaItemViews(list.Items, 0)
					v.Total = len(v.Items)
				}
			}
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
			v.Total = len(v.Items)
			v.HasMore = list.HasMore
			v.Cursor = list.Cursor
			if list.UpdatedAt > 0 {
				v.UpdatedLabel = "Updated " + formatUpdated(list.UpdatedAt)
			}
		}
	}
	if r.URL.Query().Get("format") == "html" {
		s.render(w, "discoverItems", v, http.StatusOK)
		return
	}
	s.render(w, "discover", v, http.StatusOK)
}

// dramaSeriesDeadline caps how long a drama page waits on the upstream series call.
// It is a var so tests can shorten it.
var dramaSeriesDeadline = 8 * time.Second
var watchSeriesDeadline = 2 * time.Second

func (s *Server) handleDramaPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	// A slow upstream series call must never hold the page open. Bound every upstream
	// call for this request, and keep warming the cache in the background afterwards
	// so the next visit is instant.
	seriesCtx, cancelSeries := context.WithTimeout(ctx, dramaSeriesDeadline)
	defer cancelSeries()
	id, ok := CanonicalVideoID(r.PathValue("id"))
	if !ok {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Cloudflare-CDN-Cache-Control", "no-store")
		s.render(w, "drama", DramaPageView{Title: "Drama not found", NotFound: true, Error: "Drama not found."}, http.StatusNotFound)
		return
	}
	force := s.adminParam(r, "refresh")
	playNow := r.URL.Query().Get("play") == "1"
	v := DramaPageView{Title: "Drama"}
	v.RangeSize = s.episodeRangeSize()
	if s.isAdminRequest(r) {
		v.RefreshURL = "/drama/" + id + "?refresh=1"
	} else {
		v.RefreshURL = "/drama/" + id
	}

	// The catalog row is local and already holds the poster, title, description and
	// episode count, so the hero can be painted before any slow upstream call.
	row, hasRow, _ := s.st.CatalogGet(id)
	if hasRow {
		v.Drama = row.Drama
		v.Drama.ID = id
		if row.TitleEn != "" {
			v.Drama.Title = row.TitleEn
		}
		if row.DescriptionEn != "" {
			v.Drama.Description = row.DescriptionEn
		}
		v.Title = v.Drama.Title
		if v.Drama.Views > 0 {
			v.ViewsLabel = formatViews(v.Drama.Views) + " views"
		}
		if v.Drama.NumVideos > 0 {
			v.EPLabel = strconv.Itoa(v.Drama.NumVideos) + " EP"
		}
		// TikTok's publish time when known, else first-seen, always labelled for what it is.
		switch {
		case row.ReleaseAt > 0:
			v.FirstSeenLabel = "Released " + time.Unix(row.ReleaseAt, 0).UTC().Format("2 Jan 2006")
		case row.FirstSeen > 0:
			v.FirstSeenLabel = "Added " + time.Unix(row.FirstSeen, 0).UTC().Format("2 Jan 2006")
		}
	}

	v.Saved = s.dramaSaved(id, s.viewer(r).ProfileID)
	v.Genres, _ = s.st.GenresForDrama(id)
	// P3.4: approved-only rating summary and first page for the drama page.
	if sum, serr := s.st.ReviewSummary(id); serr == nil {
		v.ReviewAverage, v.ReviewCount = sum.Average, sum.Count
	}
	if revs, _, rerr := s.st.ReviewsApproved(id, 20, 0); rerr == nil {
		v.Reviews = revs
	}
	if profile, ok := s.viewer(r).DataProfile(); ok {
		v.SignedIn = true
		if mine, found, merr := s.st.ReviewGet(profile, id); merr == nil && found {
			v.MyReview = &mine
		}
	}

	applyDrama := func(d *Drama) {
		v.Drama = *d
		if hasRow {
			if row.TitleEn != "" {
				v.Drama.Title = row.TitleEn
			}
			if row.DescriptionEn != "" {
				v.Drama.Description = row.DescriptionEn
			}
		}
		v.Title = v.Drama.Title
		if v.Drama.Views > 0 {
			v.ViewsLabel = formatViews(v.Drama.Views) + " views"
		}
		if v.Drama.NumVideos > 0 {
			v.EPLabel = strconv.Itoa(v.Drama.NumVideos) + " EP"
		}
		v.ShowMore = len([]rune(v.Drama.Description)) > 180
	}
	if hasRow {
		v.ShowMore = len([]rune(v.Drama.Description)) > 180
	}

	// Fresh cache entries answer instantly. A stale entry is left to the service call
	// below, which serves it at once and refreshes it in the background.
	var d *Drama
	if !force {
		if _, fresh, found, err := s.st.CacheGet("drama:"+id, &d); err != nil || !found || !fresh {
			d = nil
		}
	}
	if d != nil {
		applyDrama(d)
	}
	sid := dramaSeriesID(id)
	var ds *DramaSeries
	if !force {
		var cachedDS DramaSeries
		if _, fresh, found, err := s.st.CacheGet("series:"+sid, &cachedDS); err == nil && found && fresh && len(cachedDS.Parts) > 0 {
			ds = &cachedDS
		}
	}

	if d == nil && !hasRow {
		// No local metadata to paint from: keep the old blocking behaviour and its
		// error page, since the hero would otherwise be empty.
		got, derr := s.svc.DramaByID(seriesCtx, id, force)
		if derr != nil {
			log.Printf("drama detail %s: %v", id, derr)
			if isCatalogNotFound(derr, s.st) {
				w.Header().Set("Cache-Control", "no-store")
				w.Header().Set("Cloudflare-CDN-Cache-Control", "no-store")
				v.Title = "Drama not found"
				v.NotFound = true
				v.Error = "Drama not found."
				s.render(w, "drama", v, http.StatusNotFound)
				return
			}
			v.Error = friendlyDramaError(derr)
			s.render(w, "drama", v, http.StatusOK)
			return
		}
		d = got
		applyDrama(d)
	}

	// Episodes, resume point, the main play action and per-episode progress, all in
	// one place so a cached series and a freshly fetched one render identically.
	applySeries := func() {
		if ds == nil {
			return
		}
		v.EpisodeSeries = ds
		v.EpisodeCount = len(ds.Parts)
		v.Episodes = episodeViews(ds, 0)
		v.Note = ds.Note
		var resume *Progress
		epNumbers := map[string]int{}
		for _, p := range ds.Parts {
			epNumbers[p.Video.ID] = p.Number
		}
		if profile, ok := s.viewer(r).DataProfile(); ok {
			list, perr := s.st.ProgressList(60, profile)
			if perr != nil {
				list = nil
			}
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
		if resume != nil && resume.Part > 0 {
			v.ResumeNumber = resume.Part
			v.PlayHref = "/watch/" + resume.VideoID + "?t=" + strconv.FormatInt(resume.PositionMs, 10)
			v.PlayLabel = "Resume episode " + strconv.Itoa(resume.Part)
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
					v.PlayLabel = "Play episode " + strconv.Itoa(p.Number)
					v.CanPlay = true
					break
				}
			}
		}
		// Same saved positions the player uses: watched, in-progress and current marks on
		// each episode card. Best effort and profile-scoped, so anonymous pages stay plain.
		s.applyEpisodeProgress(v.Episodes, sid, s.viewer(r).ProfileID)
		if !v.CanPlay && v.Note == "" {
			v.Note = "No free episodes are available to play right now."
		}
	}
	if ds != nil {
		applySeries()
	}
	// loadSeries waits at most dramaSeriesDeadline for the upstream series call. A call
	// that outlives the deadline keeps running in the background (the collector call is
	// not cancelled once submitted) and writes the cache itself, so the page never
	// hangs on it and the next visit is fast.
	loadSeries := func() {
		type seriesResult struct {
			ds  *DramaSeries
			err error
		}
		res := make(chan seriesResult, 1)
		go func() {
			got, serr := s.svc.DramaSeriesByID(seriesCtx, id, d, force)
			res <- seriesResult{got, serr}
		}()
		select {
		case r := <-res:
			if r.err != nil {
				log.Printf("drama episodes %s: %v", id, r.err)
				v.SeriesFailed = true
				v.Note = episodeFriendlyError(r.err) + " The episode list can be retried."
				return
			}
			ds = r.ds
		case <-time.After(dramaSeriesDeadline):
			log.Printf("drama episodes %s: page deadline %v, still collecting in the background", id, dramaSeriesDeadline)
			v.SeriesFailed = true
			v.Note = "The episode list is taking longer than usual. Try loading it again in a moment."
		}
	}
	// A confirmed ?play=1 must redirect, so it resolves the series before any byte is
	// written; otherwise the head is painted first and the rest streams in after.
	if playNow {
		if ds == nil {
			loadSeries()
			applySeries()
		}
		if v.PlayHref != "" {
			http.Redirect(w, r, v.PlayHref, http.StatusFound)
			return
		}
	}
	pending := ds == nil
	s.renderHead(w, "dramaHead", v, http.StatusOK)
	if pending {
		flushResponse(w)
	}
	if ds == nil {
		loadSeries()
		applySeries()
	}

	if d != nil && d.AuthorUID != "" {
		recs, rerr := s.svc.DramaRecommendations(seriesCtx, id, d.AuthorUID, false)
		if rerr != nil {
			log.Printf("drama recommendations %s: %v", id, rerr)
			v.RecNote = "More dramas could not load right now."
		} else {
			v.Recommendations = dramaItemViews(recs, 0)
			if len(v.Recommendations) > 6 {
				v.Recommendations = v.Recommendations[:6]
			}
		}
	} else if hasRow && row.AuthorUID != "" {
		recs, rerr := s.svc.DramaRecommendations(seriesCtx, id, row.AuthorUID, false)
		if rerr != nil {
			log.Printf("drama recommendations %s: %v", id, rerr)
			v.RecNote = "More dramas could not load right now."
		} else {
			v.Recommendations = dramaItemViews(recs, 0)
			if len(v.Recommendations) > 6 {
				v.Recommendations = v.Recommendations[:6]
			}
		}
	} else {
		v.RecNote = "More like this is not available right now."
	}
	// Confirmed next-drama play from the player's end card: only after the viewer taps
	// Play, never silently. It was resolved before the head above.
	total := v.EpisodeCount
	if total == 0 {
		total = v.Drama.NumVideos
	}
	v.Paywall = s.paywallFor(r, id, 0, total, v.Drama.Title)
	s.renderPart(w, "dramaTail", v)
}

func (s *Server) handleWatchPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, ok := CanonicalVideoID(r.PathValue("id"))
	if !ok {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Cloudflare-CDN-Cache-Control", "no-store")
		s.render(w, "watch", WatchView{Title: "Video not found", NotFound: true, Error: "Video not found."}, http.StatusNotFound)
		return
	}
	// Playback is per-viewer now: the media link is signed for one profile, so a
	// signed-out visitor is sent to sign in instead of getting a dead player.
	if !s.viewer(r).SignedIn() {
		http.Redirect(w, r, "/signin", http.StatusFound)
		return
	}
	if _, ok := s.viewer(r).DataProfile(); !ok {
		http.Redirect(w, r, "/profiles", http.StatusFound)
		return
	}
	v := WatchView{Title: "Watch", BackHref: "/", BackLabel: "Home"}
	v.RangeSize = s.episodeRangeSize()
	fillWatchPlayerSettings(s.st, &v)
	video, err := s.svc.ResolveVideo(ctx, id, false)
	if err != nil {
		log.Printf("watch resolve %s: %v", id, err)
		if isCatalogNotFound(err, s.st) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Cloudflare-CDN-Cache-Control", "no-store")
			v.Title = "Video not found"
			v.NotFound = true
			v.Error = "Video not found."
			s.render(w, "watch", v, http.StatusNotFound)
			return
		}
		v.Error = friendlyError(err)
		s.render(w, "watch", v, http.StatusOK)
		return
	}
	v.Video = *video
	v.Video.Play = s.signedPlayURL(r, *video)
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
		v.EntitlementLocked = false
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
	if v.Video.Play == "" {
		// Signed in, but no entitlement for this episode: reuse the locked page with paywall/plans CTA.
		v.Paid = true
		v.EntitlementLocked = true
		v.LockedMsg = "This episode is not included in your plan yet."
		v.Paywall = s.paywallFor(r, video.DramaID, video.EpisodeNumber, video.EpisodeTotal, video.DramaTitle)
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
		if profile, signedIn := s.viewer(r).DataProfile(); signedIn {
			if p, ok, perr := s.st.ProgressGet(id, profile); perr == nil && ok {
				v.StartMs = resumePositionMs(p, video.Duration)
			}
		}
	}
	// A real watch-page open is one play for the trending rail; prefetch is not.
	s.recordPlay(r, *video)
	if video.DramaID != "" {
		v.DramaID = video.DramaID
		v.DramaTitle = video.DramaTitle
		v.Episode = video.EpisodeNumber
		v.EpisodeTotal = video.EpisodeTotal
		v.BackHref = "/drama/" + video.DramaID
		v.BackLabel = "Drama"
		watchCtx, cancelWatch := context.WithTimeout(ctx, watchSeriesDeadline)
		defer cancelWatch()
		var meta *Drama
		if d, derr := s.svc.DramaByID(watchCtx, video.DramaID, false); derr == nil && d != nil {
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
		ds, serr := s.svc.DramaSeriesByID(watchCtx, video.DramaID, meta, false)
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
			s.applyEpisodeProgress(v.Episodes, v.SeriesID, s.viewer(r).ProfileID)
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
					v.NextPlay = s.signedPlayURL(r, p.Video)
					if s.svc != nil && s.svc.mediaCache != nil {
						s.svc.mediaCache.WarmAsync(p.Video.ID)
					}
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
		v.Saved = s.dramaSaved(video.DramaID, s.viewer(r).ProfileID)
	} else {
		if video.Caption != "" {
			v.Title = CleanText(video.Caption, 80)
		}
		v.TopTitle = "Watch"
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
	ctx := r.Context()
	var marks []Bookmark
	var err error
	if profile, ok := s.viewer(r).DataProfile(); ok {
		v.SignedIn = true
		marks, err = s.st.BookmarkList(profile)
	}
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
			if derr != nil || d == nil || strings.TrimSpace(d.Title) == "" {
				d = &Drama{ID: b.Key, Title: b.Label}
			}
			// Same drama saved under two keys (e.g. series id and video id): keep first.
			if d.Title != "" {
				dup := false
				for _, sv := range v.Saved {
					if strings.EqualFold(strings.TrimSpace(sv.Title), strings.TrimSpace(d.Title)) {
						dup = true
						break
					}
				}
				if dup {
					continue
				}
			}
			v.Saved = append(v.Saved, dramaItemView(*d, 0))
		case "series":
			if reSeriesID.MatchString(b.Key) {
				v.Other = append(v.Other, BookmarkView{Label: b.Label, Subtitle: b.Subtitle, Href: "/series/" + b.Key, Kind: "Drama queue"})
			}
		}
	}
	if profile, ok := s.viewer(r).DataProfile(); ok {
		progs, perr := s.st.ProgressList(12, profile)
		if perr != nil {
			progs = nil
		}
		seenVideo := map[string]bool{}
		for _, p := range progs {
			if _, ok := CanonicalVideoID(p.VideoID); !ok {
				continue
			}
			if seenVideo[p.VideoID] || (p.SeriesID != "" && seenDrama[p.SeriesID]) {
				continue
			}
			seenVideo[p.VideoID] = true
			pv := ProgressView{VideoID: p.VideoID, Title: s.continueCardTitle(p), Caption: CleanText(p.Caption, 120), Cover: LocalCoverRoute(p.VideoID), PositionLabel: formatTimeMs(p.PositionMs), Part: p.Part, EpisodeTotal: s.dramaEpisodeTotal(p.SeriesID)}
			if p.DurationMs > 0 && p.PositionMs > 0 {
				pv.Pct = int(p.PositionMs * 100 / p.DurationMs)
				if pv.Pct > 100 {
					pv.Pct = 100
				}
			}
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

// fillWatchPlayerSettings fills the P3.6 player contract from admin_settings,
// falling back to the allow-list defaults when the store is unavailable.
func fillWatchPlayerSettings(st *Store, v *WatchView) {
	v.UpNextMs, v.AutoplayDefault = 5000, "1"
	if st == nil {
		return
	}
	if st.AdminSetting("player_up_next_enabled") == "0" {
		v.UpNextMs = 0
	} else if secs, err := strconv.Atoi(st.AdminSetting("player_up_next_seconds")); err == nil && secs >= 3 && secs <= 10 {
		v.UpNextMs = secs * 1000
	}
	if st.AdminSetting("player_autoplay_default") == "0" || st.AdminSetting("player_autoplay_default") == "1" {
		v.AutoplayDefault = st.AdminSetting("player_autoplay_default")
	}
}
