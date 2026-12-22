package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	catalogStateKey         = "catalog:state:v1"
	catalogPageCount        = 30
	catalogQuickThemePages  = 3
	catalogFullThemePages   = 8
	catalogCategoryPages    = 2
	catalogMaxSourceItems   = 600
	catalogRefreshTTL       = 30 * time.Minute
	catalogFullRefreshTTL   = 6 * time.Hour
	catalogCoverageCacheTTL = 365 * 24 * time.Hour
)

var catalogExposedFields = []string{
	"dramaID", "dramaName", "description", "cover", "authorUID", "authorHandle", "authorNickname", "authorAvatar",
	"numVideos", "numWatched", "totalDuration", "isLimitedFree", "labelHot", "labelNew", "firstEpisodeItemID", "themes",
}

// CatalogCoverage is persisted in SQLite's cache table so the hub and API can report exactly how
// much of TikTok's signed-in drama listing the catalog has fetched and how much was filtered.
type CatalogCoverage struct {
	UpdatedAt        int64           `json:"updated_at,omitempty"`
	FullSyncedAt     int64           `json:"full_synced_at,omitempty"`
	LastAttemptAt    int64           `json:"last_attempt_at,omitempty"`
	LastError        string          `json:"last_error,omitempty"`
	FilteredPaid     int             `json:"filtered_paid"`
	ThemePages       int             `json:"theme_pages"`
	CategoryPages    int             `json:"category_pages"`
	SearchPages      int             `json:"search_pages,omitempty"`
	ThemeTypes       []int           `json:"theme_types,omitempty"`
	ThemeListCount   int             `json:"theme_list_count,omitempty"`
	CategoriesTotal  int             `json:"categories_total,omitempty"`
	CategoriesDone   int             `json:"categories_done,omitempty"`
	Categories       []DramaCategory `json:"categories,omitempty"`
	SourceCounts     map[string]int  `json:"source_counts,omitempty"`
	Incomplete       []string        `json:"incomplete,omitempty"`
	RankingUpdatedAt int64           `json:"ranking_updated_at,omitempty"`
	PopularUpdatedAt int64           `json:"popular_updated_at,omitempty"`
	NewUpdatedAt     int64           `json:"new_updated_at,omitempty"`
}

type CatalogPages struct {
	Theme    int `json:"theme"`
	Category int `json:"category"`
	Search   int `json:"search"`
}

type CatalogSummary struct {
	Total           int            `json:"total"`
	LimitedFree     int            `json:"limited_free"`
	Hot             int            `json:"hot"`
	New             int            `json:"new"`
	Ranked          int            `json:"ranked"`
	PaidFiltered    int            `json:"paid_filtered"`
	Pages           CatalogPages   `json:"pages"`
	SourceCounts    map[string]int `json:"source_counts,omitempty"`
	CategoriesCount int            `json:"categories_count"`
	ThemesListCount int            `json:"themes_list_count"`
	UpdatedAt       int64          `json:"updated_at,omitempty"`
	FullSyncedAt    int64          `json:"full_synced_at,omitempty"`
	Refreshing      bool           `json:"refreshing"`
	LastError       string         `json:"last_error,omitempty"`
	Incomplete      []string       `json:"incomplete,omitempty"`
	ExposedFields   []string       `json:"exposed_fields,omitempty"`
	Note            string         `json:"note,omitempty"`
}

type HomeDrama struct {
	ID            string     `json:"id"`
	Title         string     `json:"title"`
	Description   string     `json:"description,omitempty"`
	Cover         string     `json:"cover,omitempty"`
	Href          string     `json:"href"`
	EPLabel       string     `json:"ep_label,omitempty"`
	NumVideos     int        `json:"num_videos,omitempty"`
	Views         int64      `json:"views,omitempty"`
	ViewsLabel    string     `json:"views_label,omitempty"`
	Themes        []DramaTag `json:"themes,omitempty"`
	LabelHot      bool       `json:"label_hot,omitempty"`
	LabelNew      bool       `json:"label_new,omitempty"`
	IsLimitedFree bool       `json:"is_limited_free,omitempty"`
	Rank          int        `json:"rank,omitempty"`
	FirstSeen     int64      `json:"first_seen,omitempty"`
	DateLabel     string     `json:"date_label,omitempty"`
	Quality       string     `json:"quality,omitempty"`
	QualityScore  int        `json:"quality_score,omitempty"`
}

type HomeThemeSection struct {
	Name  string      `json:"name"`
	Slug  string      `json:"slug,omitempty"`
	Items []HomeDrama `json:"items"`
}

type HomeDataResp struct {
	OK          bool               `json:"ok"`
	Notice      string             `json:"notice,omitempty"`
	Hero        []HomeDrama        `json:"hero"`
	Hot         []HomeDrama        `json:"hot"`
	HotSource   string             `json:"hot_source"`
	New         []HomeDrama        `json:"new"`
	Century     []HomeDrama        `json:"century"`
	Categories  []DramaCategory    `json:"categories"`
	Themes      []HomeThemeSection `json:"themes"`
	Genres      []HomeThemeSection `json:"genres"`
	Featured    *HomeThemeSection  `json:"featured,omitempty"`
	Christmas   *HomeThemeSection  `json:"christmas,omitempty"`
	ForYou      []HomeDrama        `json:"for_you,omitempty"`
	Trending    []HomeDrama        `json:"trending"`
	TrendingSrc string             `json:"trending_source"`
	Catalog     CatalogSummary     `json:"catalog"`
	GeneratedAt int64              `json:"generated_at"`
}

func (s *Service) loadCatalogCoverage() CatalogCoverage {
	cov := CatalogCoverage{}
	if s.st != nil {
		_, _, ok, err := s.st.CacheGet(catalogStateKey, &cov)
		if err != nil || !ok {
			cov = CatalogCoverage{}
		}
	}
	if cov.SourceCounts == nil {
		cov.SourceCounts = map[string]int{}
	}
	return cov
}

func (s *Service) saveCatalogCoverage(cov CatalogCoverage) error {
	if s.st == nil {
		return nil
	}
	if cov.SourceCounts == nil {
		cov.SourceCounts = map[string]int{}
	}
	return s.st.CachePut(catalogStateKey, cov, catalogCoverageCacheTTL)
}

func (s *Service) CatalogSyncing() bool {
	s.catalogMu.Lock()
	defer s.catalogMu.Unlock()
	return s.catalogSyncing
}

// catalogRecordList stores a real drama listing returned by Discover/Search endpoint calls into
// SQLite, deduped by dramaID. Paid/locked entries are dropped and never inserted.
func (s *Service) catalogRecordList(items []Drama, source string, rankStart int) {
	if s.st == nil || len(items) == 0 {
		return
	}
	source = CleanText(source, 100)
	for i, d := range items {
		if d.Paid {
			continue
		}
		rank := 0
		if rankStart > 0 {
			rank = rankStart + i
		}
		if _, err := s.st.CatalogPut(d, source, rank); err != nil {
			log.Printf("catalog put %s: %v", d.ID, err)
		}
	}
}

// crawlListing paginates one real TikTok theme/category listing (count=30, cursor until hasMore
// is false, cursor repeats, empty page, per-source cap or maxPages). It dedupes by dramaID via
// CatalogPut and counts explicit paid/locked entries so they never enter the catalog.
func (s *Service) crawlListing(ctx context.Context, themeType int, tagID, dbSource, statsKey string, maxPages, rankStart int, ranked bool) (pages, items, filtered, rankNext int, updatedAt int64, incomplete bool, err error) {
	cursor := ""
	seenCursors := map[string]bool{"": true}
	rankNext = rankStart
	for page := 0; page < maxPages; page++ {
		if cerr := ctx.Err(); cerr != nil {
			return pages, items, filtered, rankNext, updatedAt, true, cerr
		}
		list, media, ferr := s.up.FetchThemeDramasPage(ctx, themeType, tagID, cursor, catalogPageCount)
		if ferr != nil {
			return pages, items, filtered, rankNext, updatedAt, incomplete, ferr
		}
		for _, m := range media {
			_ = s.st.MediaPut(m)
		}
		if list.UpdatedAt > 0 {
			updatedAt = list.UpdatedAt
		}
		if len(list.Items) == 0 {
			if list.HasMore {
				incomplete = true
			}
			break
		}
		pages++
		for _, d := range list.Items {
			if d.Paid {
				filtered++
				continue
			}
			if items >= catalogMaxSourceItems {
				incomplete = list.HasMore
				break
			}
			rank := 0
			if ranked {
				rank = rankNext
				rankNext++
			}
			if _, perr := s.st.CatalogPut(d, dbSource, rank); perr != nil {
				return pages, items, filtered, rankNext, updatedAt, incomplete, perr
			}
			items++
		}
		if items >= catalogMaxSourceItems && list.HasMore {
			incomplete = true
			break
		}
		if !list.HasMore {
			break
		}
		next := list.Cursor
		if next == "" || next == cursor || seenCursors[next] {
			incomplete = true
			break
		}
		seenCursors[next] = true
		cursor = next
		if page == maxPages-1 {
			incomplete = true
		}
	}
	_ = statsKey
	return pages, items, filtered, rankNext, updatedAt, incomplete, nil
}

// syncCatalog performs one catalog pass. quick=true fetches categories + core Popular/New/Ranking
// theme pages without crawling every category; full=true also fetches theme list and paginates
// every real category. Only an active signed-in session may call the worker; logged-out requests
// never touch worker 0.
func (s *Service) syncCatalog(ctx context.Context, full bool) error {
	if s.st == nil || s.up == nil || s.up.LoginState() != loginActive {
		return nil
	}
	s.catalogMu.Lock()
	if s.catalogSyncing {
		s.catalogMu.Unlock()
		return nil
	}
	s.catalogSyncing = true
	s.catalogMu.Unlock()
	defer func() {
		s.catalogMu.Lock()
		s.catalogSyncing = false
		s.catalogMu.Unlock()
	}()
	defer s.invalidateHomeCache()

	cov := s.loadCatalogCoverage()
	now := time.Now().Unix()
	cov.LastAttemptAt = now
	cov.FilteredPaid = 0
	cov.ThemePages = 0
	cov.CategoryPages = 0
	cov.ThemeTypes = []int{10, 9, 7}
	prevCounts := cov.SourceCounts
	cov.SourceCounts = map[string]int{}
	if !full {
		// A quick pass refreshes the core themes; keep the last real category coverage.
		for k, v := range prevCounts {
			if k == "categories" || strings.HasPrefix(k, "cat:") {
				cov.SourceCounts[k] = v
			}
		}
	}
	cov.Incomplete = nil
	var firstErr error
	if full {
		cov.CategoriesDone = 0
		cov.ThemeListCount = 0
	}

	cats, cerr := s.DiscoverCategories(ctx, false)
	if cerr != nil {
		log.Printf("catalog categories: %v", cerr)
		if firstErr == nil {
			firstErr = cerr
		}
	} else if len(cats) > 0 {
		cov.Categories = cats
	}
	cov.CategoriesTotal = len(cov.Categories)

	if full {
		if themes, terr := s.up.FetchDramaThemes(ctx); terr != nil {
			log.Printf("catalog themes list: %v", terr)
		} else {
			cov.ThemeListCount = len(themes)
		}
	}

	themePages := catalogQuickThemePages
	if full {
		themePages = catalogFullThemePages
	}
	core := []struct {
		themeType int
		ranked    bool
	}{
		{10, false}, // Popular
		{9, false},  // New
		{7, true},   // Ranking
	}
	for _, c := range core {
		if ctx.Err() != nil {
			if firstErr == nil {
				firstErr = ctx.Err()
			}
			break
		}
		if s.up.LoginState() != loginActive {
			break
		}
		key := "theme:" + strconv.Itoa(c.themeType)
		rankStart := 0
		if c.ranked {
			rankStart = 1
		}
		pages, items, filtered, _, updatedAt, inc, err := s.crawlListing(ctx, c.themeType, "", key, key, themePages, rankStart, c.ranked)
		cov.ThemePages += pages
		cov.SourceCounts[key] += items
		cov.FilteredPaid += filtered
		if updatedAt > 0 {
			switch c.themeType {
			case 7:
				cov.RankingUpdatedAt = updatedAt
			case 10:
				cov.PopularUpdatedAt = updatedAt
			case 9:
				cov.NewUpdatedAt = updatedAt
			}
		}
		if inc {
			cov.Incomplete = append(cov.Incomplete, key)
		}
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			log.Printf("catalog %s: %v", key, err)
			if isDramaSignInError(err) || ctx.Err() != nil {
				break
			}
		}
	}

	if full {
		for i, cat := range cov.Categories {
			if ctx.Err() != nil {
				if firstErr == nil {
					firstErr = ctx.Err()
				}
				break
			}
			if s.up.LoginState() != loginActive {
				break
			}
			source := "cat:" + cat.ID
			pages, items, filtered, _, _, inc, err := s.crawlListing(ctx, 10, cat.ID, source, "categories", catalogCategoryPages, 0, false)
			cov.CategoryPages += pages
			cov.SourceCounts["categories"] += items
			cov.SourceCounts[source] += items
			cov.FilteredPaid += filtered
			cov.CategoriesDone = i + 1
			if inc {
				cov.Incomplete = append(cov.Incomplete, source)
			}
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				log.Printf("catalog %s: %v", source, err)
				if isDramaSignInError(err) || ctx.Err() != nil {
					break
				}
			}
			if i > 0 && i%8 == 0 {
				_ = s.saveCatalogCoverage(cov)
			}
		}
	}

	if firstErr != nil {
		cov.LastError = CleanText(firstErr.Error(), 200)
	} else {
		cov.LastError = ""
	}
	cov.UpdatedAt = now
	if full && firstErr == nil {
		cov.FullSyncedAt = now
	}
	if serr := s.saveCatalogCoverage(cov); serr != nil {
		log.Printf("catalog state save: %v", serr)
	}
	if firstErr != nil {
		return firstErr
	}
	return nil
}

// SyncCatalog is the test/admin entrypoint for a quick or full real catalog refresh.
func (s *Service) SyncCatalog(ctx context.Context, full bool) error {
	return s.syncCatalog(ctx, full)
}

// EnsureCatalogSeed runs a bounded quick sync only when the catalog is empty, login is active
// and no background sync is already running. Logged-out requests never touch worker 0.
func (s *Service) EnsureCatalogSeed(ctx context.Context) {
	if s.st == nil || s.up == nil || s.up.LoginState() != loginActive || s.CatalogSyncing() {
		return
	}
	if c, err := s.st.CatalogCounts(); err == nil && c.Total > 0 {
		return
	}
	sctx := ctx
	var cancel context.CancelFunc
	if _, ok := ctx.Deadline(); !ok {
		sctx, cancel = context.WithTimeout(ctx, max(s.cfg.CollectTimeout, 60*time.Second))
		defer cancel()
	}
	_ = s.syncCatalog(sctx, false)
}

func (s *Service) cachedCategories() []DramaCategory {
	cov := s.loadCatalogCoverage()
	if len(cov.Categories) > 0 {
		return cov.Categories
	}
	if s.st != nil {
		var cats []DramaCategory
		if _, _, ok, err := s.st.CacheGet("discover:cats:v1", &cats); err == nil && ok && len(cats) > 0 {
			return cats
		}
	}
	return []DramaCategory{}
}

func (s *Service) catalogSummary() CatalogSummary {
	cov := s.loadCatalogCoverage()
	counts, _ := s.st.CatalogCounts()
	sum := CatalogSummary{
		Total:           counts.Total,
		LimitedFree:     counts.LimitedFree,
		Hot:             counts.Hot,
		New:             counts.New,
		Ranked:          counts.Ranked,
		PaidFiltered:    cov.FilteredPaid,
		Pages:           CatalogPages{Theme: cov.ThemePages, Category: cov.CategoryPages, Search: cov.SearchPages},
		SourceCounts:    cov.SourceCounts,
		CategoriesCount: len(cov.Categories),
		ThemesListCount: cov.ThemeListCount,
		UpdatedAt:       cov.UpdatedAt,
		FullSyncedAt:    cov.FullSyncedAt,
		Refreshing:      s.CatalogSyncing(),
		LastError:       cov.LastError,
		Incomplete:      cov.Incomplete,
		ExposedFields:   append([]string(nil), catalogExposedFields...),
		Note:            "Real drama listings expose titles, covers, descriptions, authors, episode totals, view counts, themes and HOT/NEW/LIMITED FREE badges. Explicit paid/locked drama flags are filtered out when returned; isLimitedFree is kept as a real badge because such dramas can expose free episodes. Episode-level paid/locked guards still block paid media.",
	}
	if sum.SourceCounts == nil {
		sum.SourceCounts = map[string]int{}
	}
	if sum.Incomplete == nil {
		sum.Incomplete = []string{}
	}
	return sum
}

func homeDramaFromRow(row CatalogRow, rank int) HomeDrama {
	d := row.Drama
	hd := HomeDrama{
		ID: d.ID, Title: row.DisplayTitle(), Description: row.DisplayDescription(), Cover: d.Cover,
		Href: "/drama/" + d.ID, NumVideos: d.NumVideos, Views: d.Views,
		Themes: d.Themes, LabelHot: d.LabelHot, LabelNew: d.LabelNew,
		IsLimitedFree: d.IsLimitedFree, Rank: rank,
	}
	if d.NumVideos > 0 {
		hd.EPLabel = strconv.Itoa(d.NumVideos) + " EP"
	}
	if d.Views > 0 {
		hd.ViewsLabel = formatViews(d.Views) + " views"
	}
	// Only TikTok's own publish time is shown as a date; "first seen" is an
	// ingestion artifact, not a release date, so cards carry no date for it.
	hd.FirstSeen = row.FirstSeen
	if row.ReleaseAt > 0 {
		hd.DateLabel = "Released " + time.Unix(row.ReleaseAt, 0).UTC().Format("2 Jan 2006")
	}
	return hd
}

// withQuality copies a scored tier onto a hub card.
func withQuality(hd HomeDrama, q QualityResult) HomeDrama {
	hd.Quality = string(q.Tier)
	hd.QualityScore = q.Score
	return hd
}

// canonicalTitleKey normalises a drama title for duplicate detection: case, punctuation,
// spacing and apostrophe variants collapse, so re-listings of one series group together.
func canonicalTitleKey(title string) string {
	var b strings.Builder
	space := true
	for _, r := range strings.ToLower(title) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			space = false
			continue
		}
		if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	return strings.TrimSpace(b.String())
}

// homeDramaKey is the canonical identity of a hub card. TikTok re-lists one series under
// several drama ids and accounts, and the title is what survives those re-listings, so the
// normalised title is the key; an untitled card falls back to its id.
func homeDramaKey(hd HomeDrama) string {
	if k := canonicalTitleKey(hd.Title); k != "" {
		return "t:" + k
	}
	return "id:" + hd.ID
}

// dedupeHomeDramas keeps one card per canonical series, preferring the highest-ranked
// occurrence (rank 1 over 2), then the first listed, and renumbers the surviving ranks
// 1..n so a ranked shelf never shows a gap.
func dedupeHomeDramas(list []HomeDrama) []HomeDrama {
	if len(list) < 2 {
		return list
	}
	seen := make(map[string]int, len(list))
	out := make([]HomeDrama, 0, len(list))
	for _, hd := range list {
		key := homeDramaKey(hd)
		if at, ok := seen[key]; ok {
			if cur := out[at]; hd.Rank > 0 && (cur.Rank == 0 || hd.Rank < cur.Rank) {
				out[at] = hd
			}
			continue
		}
		seen[key] = len(out)
		out = append(out, hd)
	}
	ranked := false
	for _, hd := range out {
		if hd.Rank > 0 {
			ranked = true
			break
		}
	}
	if ranked {
		next := 0
		for i := range out {
			if out[i].Rank > 0 {
				next++
				out[i].Rank = next
			}
		}
	}
	return out
}

func pickHeroRows(rows []CatalogRow, limit int) []CatalogRow {
	out := make([]CatalogRow, 0, limit)
	seen := map[string]bool{}
	for _, needDesc := range []bool{true, false} {
		for _, row := range rows {
			if len(out) >= limit {
				return out
			}
			if row.Cover == "" || seen[row.ID] {
				continue
			}
			if needDesc && row.Description == "" {
				continue
			}
			seen[row.ID] = true
			out = append(out, row)
		}
	}
	return out
}

func buildThemeSections(rows []CatalogRow, maxSections, maxItems int) []HomeThemeSection {
	type acc struct {
		name  string
		items []HomeDrama
		seen  map[string]bool
	}
	byKey := map[string]*acc{}
	for _, row := range rows {
		for _, tag := range row.Drama.Themes {
			name := CleanText(tag.Name, 60)
			if name == "" {
				continue
			}
			key := strings.ToLower(name)
			a := byKey[key]
			if a == nil {
				a = &acc{name: name, seen: map[string]bool{}}
				byKey[key] = a
			}
			if a.seen[row.ID] || len(a.items) >= maxItems {
				continue
			}
			a.seen[row.ID] = true
			a.items = append(a.items, homeDramaFromRow(row, row.Rank))
		}
	}
	var sections []HomeThemeSection
	for _, a := range byKey {
		if len(a.items) == 0 {
			continue
		}
		sections = append(sections, HomeThemeSection{Name: a.name, Items: a.items})
	}
	sort.SliceStable(sections, func(i, j int) bool {
		if len(sections[i].Items) != len(sections[j].Items) {
			return len(sections[i].Items) > len(sections[j].Items)
		}
		return sections[i].Name < sections[j].Name
	})
	if len(sections) > maxSections {
		sections = sections[:maxSections]
	}
	if sections == nil {
		sections = []HomeThemeSection{}
	}
	return sections
}

// HomeData builds the drama hub payload from the SQLite catalog. On a cold, signed-in start it
// performs the bounded quick seed synchronously; full category coverage refreshes in background.
func (s *Service) HomeData(ctx context.Context) HomeDataResp {
	s.EnsureCatalogSeed(ctx)
	resp := HomeDataResp{
		OK: true, HotSource: "none",
		Hero: []HomeDrama{}, Hot: []HomeDrama{}, New: []HomeDrama{}, Century: []HomeDrama{},
		Categories: []DramaCategory{}, Themes: []HomeThemeSection{}, Genres: []HomeThemeSection{},
		Trending:    []HomeDrama{},
		GeneratedAt: time.Now().Unix(),
	}
	summary := s.catalogSummary()
	resp.Catalog = summary
	cats := s.cachedCategories()
	if len(cats) > 60 {
		cats = cats[:60]
	}
	if cats == nil {
		cats = []DramaCategory{}
	}
	resp.Categories = cats

	rows, _ := s.st.CatalogSample(400)
	for _, r := range pickHeroRows(rows, 5) {
		resp.Hero = append(resp.Hero, withQuality(homeDramaFromRow(r, r.Rank), s.qualityForCatalogRow(r)))
	}
	ranked, _ := s.st.CatalogRanked(12)
	if len(ranked) > 0 {
		for _, r := range ranked {
			resp.Hot = append(resp.Hot, withQuality(homeDramaFromRow(r, r.Rank), s.qualityForCatalogRow(r)))
		}
		resp.HotSource = "ranking"
	} else if len(rows) > 0 {
		top := append([]CatalogRow(nil), rows...)
		sort.SliceStable(top, func(i, j int) bool {
			if top[i].Views != top[j].Views {
				return top[i].Views > top[j].Views
			}
			return top[i].ID < top[j].ID
		})
		if len(top) > 12 {
			top = top[:12]
		}
		for i, r := range top {
			resp.Hot = append(resp.Hot, withQuality(homeDramaFromRow(r, i+1), s.qualityForCatalogRow(r)))
		}
		resp.HotSource = "views"
	}
	newRows, _ := s.st.CatalogNew(12)
	for _, r := range newRows {
		resp.New = append(resp.New, withQuality(homeDramaFromRow(r, r.Rank), s.qualityForCatalogRow(r)))
	}
	// Century Club: the 100+ episode dramas, longest first; the card's EP label carries the count.
	if centuryRows, _ := s.st.CatalogCentury(12); len(centuryRows) > 0 {
		for _, r := range centuryRows {
			resp.Century = append(resp.Century, withQuality(homeDramaFromRow(r, 0), s.qualityForCatalogRow(r)))
		}
	}
	// TikTok re-lists one series under several drama ids and accounts, so every shelf is
	// deduped by canonical series before it reaches the hub.
	resp.Hero = dedupeHomeDramas(resp.Hero)
	resp.Hot = dedupeHomeDramas(resp.Hot)
	resp.New = dedupeHomeDramas(resp.New)
	resp.Century = dedupeHomeDramas(resp.Century)
	resp.Themes = buildThemeSections(rows, 6, 10)
	for i := range resp.Themes {
		resp.Themes[i].Items = dedupeHomeDramas(resp.Themes[i].Items)
	}
	// Trending rail: real plays from the last seven days first, then TikTok views as the
	// fallback. The source field says which one actually decided the order.
	plays7d, _ := s.st.PlayCountsSince(time.Now().Add(-playWindow))
	resp.TrendingSrc = "views"
	if len(plays7d) > 0 {
		resp.TrendingSrc = "plays_7d"
	}
	for i, r := range rankTrending(rows, plays7d, 12) {
		resp.Trending = append(resp.Trending, withQuality(homeDramaFromRow(r, i+1), s.qualityForCatalogRow(r)))
	}
	resp.Trending = dedupeHomeDramas(resp.Trending)
	// Genre rails: canonical browse tags derived from the same real themes, so admins can
	// merge synonyms into one rail and each rail links to its /genre page.
	if sections, err := s.st.GenreSections(6, 10); err == nil {
		for _, sec := range sections {
			sec.Items = dedupeHomeDramas(sec.Items)
			if len(sec.Items) > 0 {
				resp.Genres = append(resp.Genres, sec)
			}
		}
	}

	// Poster shelves only: a drama with no cover never renders a card until a
	// background repair lands one; text-only lists are built elsewhere and
	// untouched. Failing covers are hidden client-side on img error.
	resp.Hero = s.posterGated(resp.Hero)
	resp.Hot = s.posterGated(resp.Hot)
	resp.New = s.posterGated(resp.New)
	resp.Century = s.posterGated(resp.Century)
	resp.Trending = s.posterGated(resp.Trending)
	for i := range resp.Themes {
		resp.Themes[i].Items = s.posterGated(resp.Themes[i].Items)
	}
	for i := range resp.Genres {
		resp.Genres[i].Items = s.posterGated(resp.Genres[i].Items)
	}
	// Admin-configured seasonal shelf. It reuses the genre rail shape and is built
	// from the same canonical data, so enabling it never changes For You or the
	// ordinary rails. A missing/unknown genre simply yields no shelf.
	resp.Featured = s.featuredShelf()
	resp.Christmas = s.christmasShelf()
	if summary.Total == 0 {
		if summary.Refreshing {
			resp.Notice = "Building the live drama catalog…"
		} else {
			resp.Notice = "The drama catalog is still loading. Try again shortly."
		}
	}
	return resp
}

// featuredShelf builds the admin-configured seasonal shelf: only when it is
// enabled, the genre slug resolves to a real canonical genre, and that genre
// still has poster-ready dramas. The label falls back to the genre name.
func (s *Service) featuredShelf() *HomeThemeSection {
	if s == nil || s.st == nil {
		return nil
	}
	settings, err := s.st.AdminSettings()
	if err != nil || settings[featuredShelfEnabledKey] != "1" {
		return nil
	}
	slug := strings.TrimSpace(settings[featuredShelfGenreKey])
	if slug == "" {
		return nil
	}
	g, ok, err := s.st.GenreBySlug(slug)
	if err != nil || !ok {
		return nil
	}
	rows, _, err := s.st.GenreCatalog(g.Slug, 0, featuredShelfItemsMax)
	if err != nil || len(rows) == 0 {
		return nil
	}
	label := strings.TrimSpace(settings[featuredShelfLabelKey])
	if label == "" {
		label = g.Name
	}
	sec := &HomeThemeSection{Name: label, Slug: g.Slug}
	for _, row := range rows {
		sec.Items = append(sec.Items, homeDramaFromRow(row, row.Rank))
	}
	sec.Items = s.posterGated(dedupeHomeDramas(sec.Items))
	if len(sec.Items) == 0 {
		return nil
	}
	return sec
}

// christmasShelf builds the featured Christmas dramas collection from the canonical
// "christmas" genre when present, falling back to a catalog search for holiday titles.
// Kept separate from resp.Featured so admin seasonal-shelf toggles and tests stay intact.
func (s *Service) christmasShelf() *HomeThemeSection {
	if s == nil || s.st == nil {
		return nil
	}
	var rows []CatalogRow
	slug := ""
	if g, ok, err := s.st.GenreBySlug("christmas"); err == nil && ok {
		if list, _, gerr := s.st.GenreCatalog(g.Slug, 0, featuredShelfItemsMax); gerr == nil && len(list) > 0 {
			rows = list
			slug = g.Slug
		}
	}
	if len(rows) == 0 {
		for _, q := range []string{"christmas", "holiday", "santa", "winter"} {
			if found, _, err := s.st.CatalogSearch(q, 0, featuredShelfItemsMax); err == nil && len(found) > 0 {
				rows = append(rows, found...)
				if len(rows) >= featuredShelfItemsMax {
					break
				}
			}
		}
	}
	if len(rows) == 0 {
		return nil
	}
	sec := &HomeThemeSection{Name: "Christmas Dramas", Slug: slug}
	for _, row := range rows {
		sec.Items = append(sec.Items, homeDramaFromRow(row, row.Rank))
	}
	sec.Items = s.posterGated(dedupeHomeDramas(sec.Items))
	if len(sec.Items) > featuredShelfItemsMax {
		sec.Items = sec.Items[:featuredShelfItemsMax]
	}
	if len(sec.Items) == 0 {
		return nil
	}
	return sec
}

// posterGated drops items with no cover from a poster shelf, kicking a
// background media repair for each so the drama reappears on a later load
// once a poster lands.
func (s *Service) posterGated(items []HomeDrama) []HomeDrama {
	out := make([]HomeDrama, 0, len(items))
	for _, it := range items {
		if it.Cover == "" {
			if s.cfg != nil && s.cfg.LoginReady() {
				s.RefreshMediaKeyAsync("d:" + it.ID)
			}
			continue
		}
		out = append(out, it)
	}
	return out
}

// homeCacheTTL bounds how stale the cached anonymous /api/home payload may be.
// Catalog syncs invalidate it immediately (see syncCatalog); 30s covers the
// background-refresh gap without rebuilding the 400-row sample per request.
const homeCacheTTL = 30 * time.Second

// homeJSON returns the marshalled anonymous HomeData payload, building it once
// per TTL window. Concurrent misses coalesce on homeFlight, so a cold cache
// costs one build, not one per waiting request.
func (s *Service) homeJSON(ctx context.Context) ([]byte, error) {
	s.homeMu.Lock()
	if s.homeBody != nil && time.Since(s.homeAt) < homeCacheTTL {
		body := s.homeBody
		s.homeMu.Unlock()
		return body, nil
	}
	s.homeMu.Unlock()
	return s.homeFlight.Do("home", func() ([]byte, error) {
		// A leader may have filled the cache while this call waited.
		s.homeMu.Lock()
		if s.homeBody != nil && time.Since(s.homeAt) < homeCacheTTL {
			body := s.homeBody
			s.homeMu.Unlock()
			return body, nil
		}
		s.homeMu.Unlock()
		body, err := json.Marshal(s.HomeData(ctx))
		if err != nil {
			return nil, err
		}
		s.homeMu.Lock()
		s.homeBody, s.homeAt = body, time.Now()
		s.homeBuilds++
		s.homeMu.Unlock()
		return body, nil
	})
}

// invalidateHomeCache drops the cached /api/home payload; the next request
// rebuilds it. Called at the end of every syncCatalog pass.
func (s *Service) invalidateHomeCache() {
	s.homeMu.Lock()
	s.homeBody = nil
	s.homeAt = time.Time{}
	s.homeMu.Unlock()
}

func hasCatalogData(r HomeDataResp) bool {
	return len(r.Hero) > 0 || len(r.Hot) > 0 || len(r.New) > 0 || r.Catalog.Total > 0
}

// catalogStart launches the background catalog warm/refresh loop. It only runs when the session
// is active and never calls worker 0 after logout/expiry.
func (s *Service) catalogStart(ctx context.Context) {
	if s.st == nil || s.up == nil || !s.cfg.CollectorReady() {
		return
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		timer := time.NewTimer(1200 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		if s.up.LoginState() == loginActive && s.up.LoginEnabled() {
			qctx, qcancel := context.WithTimeout(ctx, 4*time.Minute)
			if err := s.syncCatalog(qctx, false); err != nil && !errors.Is(err, context.Canceled) {
				log.Printf("drama catalog quick warm: %v", err)
			}
			qcancel()
			if counts, err := s.st.CatalogCounts(); err == nil {
				log.Printf("drama catalog quick warm: total=%d", counts.Total)
			}
			fctx, fcancel := context.WithTimeout(ctx, 20*time.Minute)
			if err := s.syncCatalog(fctx, true); err != nil && !errors.Is(err, context.Canceled) {
				log.Printf("drama catalog full refresh: %v", err)
			}
			fcancel()
			if counts, err := s.st.CatalogCounts(); err == nil {
				cov := s.loadCatalogCoverage()
				log.Printf("drama catalog full refresh: total=%d theme_pages=%d category_pages=%d categories=%d/%d paid_filtered=%d",
					counts.Total, cov.ThemePages, cov.CategoryPages, cov.CategoriesDone, cov.CategoriesTotal, cov.FilteredPaid)
			}
		}
		t := time.NewTicker(catalogRefreshTTL)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if s.up.LoginState() != loginActive || !s.up.LoginEnabled() {
					continue
				}
				cov := s.loadCatalogCoverage()
				full := cov.FullSyncedAt == 0 || time.Now().Unix()-cov.FullSyncedAt > int64(catalogFullRefreshTTL/time.Second)
				rctx, rcancel := context.WithTimeout(ctx, 15*time.Minute)
				if err := s.syncCatalog(rctx, full); err != nil && !errors.Is(err, context.Canceled) {
					log.Printf("drama catalog refresh: %v", err)
				}
				rcancel()
			}
		}
	}()
}
