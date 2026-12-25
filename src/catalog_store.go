package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"
)

// CatalogRow is one deduped TikTok drama in SQLite. Drama is the allowlisted metadata returned
// by the signed-in collector; Sources lists every listing/search source that exposed it.
type CatalogRow struct {
	Drama
	Sources           []string `json:"-"`
	Rank              int      `json:"-"`
	FirstSeen         int64    `json:"-"`
	ReleaseAt         int64    `json:"-"`
	LastSeen          int64    `json:"-"`
	UpdatedAt         int64    `json:"-"`
	TitleEn           string   `json:"-"`
	DescriptionEn     string   `json:"-"`
	SourceLang        string   `json:"-"`
	TranslatedHash    string   `json:"-"`
	TranslatedAt      int64    `json:"-"`
	TranslateAttempts int      `json:"-"`
	TranslateNextAt   int64    `json:"-"`
}

// DisplayTitle returns the English title when translated, else the scrubbed original,
// with stray spacing before punctuation fixed and ALL-CAPS titles sentence-cased.
func (r CatalogRow) DisplayTitle() string {
	if strings.TrimSpace(r.TitleEn) != "" {
		return cleanDisplayTitle(CleanText(r.TitleEn, 200))
	}
	return cleanDisplayTitle(CleanText(r.Drama.Title, 200))
}

// cleanDisplayTitle fixes "Title , Subtitle" spacing and turns shouting ALL-CAPS
// titles into normal case. Mixed-case titles pass through untouched.
func cleanDisplayTitle(s string) string {
	s = strings.Join(strings.Fields(strings.ReplaceAll(s, " ,", ",")), " ")
	hasLetter, allUpper := false, true
	for _, r := range s {
		if r >= 'a' && r <= 'z' {
			allUpper = false
		}
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			hasLetter = true
		}
	}
	if !hasLetter || !allUpper {
		return s
	}
	words := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return r == ' ' })
	out := make([]string, len(words))
	for i, w := range words {
		if w == "" {
			continue
		}
		out[i] = strings.ToUpper(w[:1]) + w[1:]
	}
	return strings.Join(out, " ")
}

// DisplayDescription returns the English description when translated, else the scrubbed original.
func (r CatalogRow) DisplayDescription() string {
	if strings.TrimSpace(r.DescriptionEn) != "" {
		return CleanText(r.DescriptionEn, 2000)
	}
	return CleanText(r.Drama.Description, 2000)
}

func splitSourceList(s string) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		if p == "" || len(p) > 120 || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func mergeSourceLists(a, b []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, list := range [][]string{a, b} {
		for _, p := range list {
			p = strings.TrimSpace(p)
			if p == "" || len(p) > 120 || seen[p] {
				continue
			}
			seen[p] = true
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// mergeDramaMetadata keeps the richest real metadata when the same dramaID is seen again from
// another listing/search. It never invents a field; missing values only come from an earlier
// real response for that same drama.
func mergeDramaMetadata(old, next Drama) Drama {
	out := next
	if out.Title == "" {
		out.Title = old.Title
	}
	if out.Description == "" {
		out.Description = old.Description
	}
	if out.Cover == "" {
		out.Cover = old.Cover
	}
	if out.AuthorUID == "" {
		out.AuthorUID = old.AuthorUID
	}
	if out.Author.UID == "" {
		out.Author.UID = old.Author.UID
	}
	if out.Author.Handle == "" {
		out.Author.Handle = old.Author.Handle
	}
	if out.Author.Nickname == "" {
		out.Author.Nickname = old.Author.Nickname
	}
	if out.Author.Avatar == "" {
		out.Author.Avatar = old.Author.Avatar
	}
	if out.NumVideos == 0 {
		out.NumVideos = old.NumVideos
	}
	if out.Views == 0 {
		out.Views = old.Views
	}
	if out.TotalDuration == 0 {
		out.TotalDuration = old.TotalDuration
	}
	if out.FirstEpisodeID == "" {
		out.FirstEpisodeID = old.FirstEpisodeID
	}
	if out.ReleaseAt == 0 {
		out.ReleaseAt = old.ReleaseAt
	}
	out.IsLimitedFree = out.IsLimitedFree || old.IsLimitedFree
	out.LabelHot = out.LabelHot || old.LabelHot
	out.LabelNew = out.LabelNew || old.LabelNew
	out.Paid = out.Paid || old.Paid
	if len(out.Themes) == 0 {
		out.Themes = append([]DramaTag(nil), old.Themes...)
	} else if len(old.Themes) > 0 {
		seen := map[string]bool{}
		merged := make([]DramaTag, 0, len(out.Themes)+len(old.Themes))
		for _, list := range [][]DramaTag{out.Themes, old.Themes} {
			for _, t := range list {
				key := strings.ToLower(strings.TrimSpace(t.Name)) + "|" + t.ID
				if t.Name == "" || seen[key] {
					continue
				}
				seen[key] = true
				merged = append(merged, t)
			}
		}
		out.Themes = merged
	}
	return out
}

// CatalogPut upserts one real drama keyed by dramaID, merging metadata, sources and ranking.
// Returns inserted=true only when the dramaID was not already in the catalog.
func (s *Store) CatalogPut(d Drama, source string, rank int) (bool, error) {
	id, ok := CanonicalVideoID(d.ID)
	if !ok || d.Title == "" || d.Paid {
		return false, nil
	}
	d.ID = id
	now := time.Now().Unix()
	var oldData, oldSources string
	var oldRank int
	var oldRow CatalogRow
	oldHas := false
	if err := s.db.QueryRow(`SELECT data,sources,rank,first_seen,release_at,last_seen,updated_at,title_en,description_en,source_lang,translated_hash,translated_at,translate_attempts,translate_next_at FROM drama_catalog WHERE id=?`, id).Scan(&oldData, &oldSources, &oldRank, &oldRow.FirstSeen, &oldRow.ReleaseAt, &oldRow.LastSeen, &oldRow.UpdatedAt, &oldRow.TitleEn, &oldRow.DescriptionEn, &oldRow.SourceLang, &oldRow.TranslatedHash, &oldRow.TranslatedAt, &oldRow.TranslateAttempts, &oldRow.TranslateNextAt); err == nil {
		oldHas = true
	} else if !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	inserted := !oldHas
	if oldHas {
		var old Drama
		if jerr := json.Unmarshal([]byte(oldData), &old); jerr == nil {
			// Invalidate only when the merged source text actually changed; merging
			// keeps the old text when the new listing omits it, so that is no change.
			changed := old.Title != d.Title || old.Description != d.Description
			d = mergeDramaMetadata(old, d)
			if changed && (old.Title != d.Title || old.Description != d.Description) {
				oldRow.TitleEn, oldRow.DescriptionEn, oldRow.SourceLang, oldRow.TranslatedHash, oldRow.TranslatedAt, oldRow.TranslateAttempts, oldRow.TranslateNextAt = "", "", "", "", 0, 0, 0
			}
		}
		if rank <= 0 {
			rank = oldRank
		}
	}
	sources := splitSourceList(oldSources)
	if strings.TrimSpace(source) != "" {
		sources = mergeSourceLists(sources, splitSourceList(source))
	}
	blob, err := json.Marshal(d)
	if err != nil {
		return false, err
	}
	hot, newFlag, free := 0, 0, 0
	if d.LabelHot {
		hot = 1
	}
	if d.LabelNew {
		newFlag = 1
	}
	if d.IsLimitedFree {
		free = 1
	}
	if inserted {
		// A new row enters the HQ gate as ingested: it stays off the hub until the
		// prober (or an admin override) publishes it. With the gate switched off
		// (TOKLIB_HQ_GATE=0) ingest publishes immediately, as before the gate existed.
		hqStatus := HQPublished
		if hqGateEnabled {
			hqStatus = HQIngested
		}
		_, err = s.db.Exec(`INSERT INTO drama_catalog(id,title,data,sources,rank,views,limited_free,label_hot,label_new,episodes,first_seen,release_at,last_seen,updated_at,hq_status) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			id, d.Title, string(blob), strings.Join(sources, ","), rank, d.Views, free, hot, newFlag, d.NumVideos, now, d.ReleaseAt, now, now, string(hqStatus))
		if err == nil {
			err = s.SyncDramaGenres(d)
		}
		if err == nil {
			err = s.SyncDramaSearch(d)
		}
		return true, err
	}
	_, err = s.db.Exec(`UPDATE drama_catalog SET title=?, data=?, sources=?, rank=?, views=?, limited_free=?, label_hot=?, label_new=?, episodes=?, title_en=?, description_en=?, source_lang=?, translated_hash=?, translated_at=?, translate_attempts=?, translate_next_at=?, release_at=CASE WHEN ?>0 THEN ? ELSE release_at END, last_seen=?, updated_at=? WHERE id=?`,
		d.Title, string(blob), strings.Join(sources, ","), rank, d.Views, free, hot, newFlag, d.NumVideos, oldRow.TitleEn, oldRow.DescriptionEn, oldRow.SourceLang, oldRow.TranslatedHash, oldRow.TranslatedAt, oldRow.TranslateAttempts, oldRow.TranslateNextAt, d.ReleaseAt, d.ReleaseAt, now, now, id)
	if err == nil {
		err = s.SyncDramaGenres(d)
	}
	if err == nil {
		err = s.syncDramaSearchEn(d, oldRow.TitleEn, oldRow.DescriptionEn)
	}
	return false, err
}

func scanCatalogRow(scanner interface{ Scan(dest ...any) error }) (CatalogRow, error) {
	var row CatalogRow
	var data, sources string
	err := scanner.Scan(&data, &sources, &row.Rank, &row.FirstSeen, &row.ReleaseAt, &row.LastSeen, &row.UpdatedAt, &row.TitleEn, &row.DescriptionEn, &row.SourceLang, &row.TranslatedHash, &row.TranslatedAt, &row.TranslateAttempts, &row.TranslateNextAt)
	if err != nil {
		return row, err
	}
	if err := json.Unmarshal([]byte(data), &row.Drama); err != nil {
		return row, err
	}
	row.Sources = splitSourceList(sources)
	return row, nil
}

func (s *Store) CatalogGet(id string) (CatalogRow, bool, error) {
	canonical, ok := CanonicalVideoID(id)
	if !ok {
		return CatalogRow{}, false, nil
	}
	row, err := scanCatalogRow(s.reader().QueryRow(`SELECT data,sources,rank,first_seen,release_at,last_seen,updated_at,title_en,description_en,source_lang,translated_hash,translated_at,translate_attempts,translate_next_at FROM drama_catalog WHERE id=?`, canonical))
	if errors.Is(err, sql.ErrNoRows) {
		return CatalogRow{}, false, nil
	}
	return row, err == nil, err
}

func (s *Store) catalogRowsQuery(query string, args ...any) ([]CatalogRow, error) {
	rows, err := s.reader().Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CatalogRow
	for rows.Next() {
		row, err := scanCatalogRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// The shelf queries are constants so the index test can EXPLAIN the exact SQL the
// server runs. Their ORDER BY clauses are matched by the idx_drama_catalog_*_order
// indexes created in OpenStore (see store.go).
const (
	catalogSampleSQL = `SELECT data,sources,rank,first_seen,release_at,last_seen,updated_at,title_en,description_en,source_lang,translated_hash,translated_at,translate_attempts,translate_next_at FROM drama_catalog
		WHERE hq_status='published'
		ORDER BY CASE WHEN rank>0 THEN 0 ELSE 1 END, rank ASC, views DESC, id ASC LIMIT ?`
	catalogNewSQL = `SELECT data,sources,rank,first_seen,release_at,last_seen,updated_at,title_en,description_en,source_lang,translated_hash,translated_at,translate_attempts,translate_next_at FROM drama_catalog
		WHERE hq_status='published' AND (label_new=1 OR sources LIKE '%theme:9%') ORDER BY CASE WHEN release_at>0 THEN release_at ELSE first_seen END DESC, id ASC LIMIT ?`
	catalogCenturySQL = `SELECT data,sources,rank,first_seen,release_at,last_seen,updated_at,title_en,description_en,source_lang,translated_hash,translated_at,translate_attempts,translate_next_at FROM drama_catalog
		WHERE hq_status='published' AND episodes>=? ORDER BY episodes DESC, views DESC, id ASC LIMIT ?`
)

// CatalogSample returns a high-signal subset for the home hub shelves: real ranked dramas first,
// then the most-viewed real dramas. Every row is real TikTok metadata stored by CatalogPut.
func (s *Store) CatalogSample(limit int) ([]CatalogRow, error) {
	if limit <= 0 || limit > 1000 {
		limit = 400
	}
	return s.catalogRowsQuery(catalogSampleSQL, limit)
}

func (s *Store) CatalogRanked(limit int) ([]CatalogRow, error) {
	if limit <= 0 || limit > 200 {
		limit = 12
	}
	return s.catalogRowsQuery(`SELECT data,sources,rank,first_seen,release_at,last_seen,updated_at,title_en,description_en,source_lang,translated_hash,translated_at,translate_attempts,translate_next_at FROM drama_catalog
		WHERE hq_status='published' AND rank>0 ORDER BY rank ASC, id ASC LIMIT ?`, limit)
}

func (s *Store) CatalogNew(limit int) ([]CatalogRow, error) {
	if limit <= 0 || limit > 100 {
		limit = 12
	}
	return s.catalogRowsQuery(catalogNewSQL, limit)
}

// centuryEpisodes is the episode count that admits a drama to the Century Club shelf. The
// section is named for a century, so 100 itself is in, not just counts above it.
const centuryEpisodes = 100

// CatalogCentury returns the longest-running dramas for the Century Club shelf, biggest
// episode count first, with views and id as stable tie-breakers.
func (s *Store) CatalogCentury(limit int) ([]CatalogRow, error) {
	if limit <= 0 || limit > 50 {
		limit = 12
	}
	return s.catalogRowsQuery(catalogCenturySQL, centuryEpisodes, limit)
}

// CatalogSetReleaseAt records the drama's TikTok publish time, learned from its episodes'
// (the first episode's create_time), and returns whether a catalog row changed.
func (s *Store) CatalogSetReleaseAt(id string, ts int64) error {
	canonical, ok := CanonicalVideoID(id)
	if !ok || ts <= 0 {
		return nil
	}
	_, err := s.db.Exec(`UPDATE drama_catalog SET release_at=? WHERE id=? AND (release_at=0 OR release_at>?)`, ts, canonical, ts)
	return err
}

func (s *Store) CatalogPage(offset, limit int) ([]CatalogRow, error) {
	return s.CatalogPageSorted(offset, limit, "")
}

// catalogSortOrder is the allow-list of public sort names and their fixed SQL.
// A request can only pick a key here: user input never becomes SQL.
var catalogSortOrder = map[string]string{
	"views":    `views DESC, id ASC`,
	"newest":   `(CASE WHEN release_at>0 THEN release_at ELSE first_seen END) DESC, id DESC`,
	"episodes": `episodes DESC, views DESC, id ASC`,
	"rank":     `(CASE WHEN rank>0 THEN 0 ELSE 1 END), rank ASC, views DESC, id ASC`,
	"title":    `title COLLATE NOCASE ASC, id ASC`,
}

// NormalizeCatalogSort returns the effective sort name: the requested one when
// allowed, else the default "views".
func NormalizeCatalogSort(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	if _, ok := catalogSortOrder[v]; ok {
		return v
	}
	return "views"
}

// CatalogPageSorted pages the published catalog in one allow-listed order.
func (s *Store) CatalogPageSorted(offset, limit int, sort string) ([]CatalogRow, error) {
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 {
		limit = 24
	}
	if limit > 100 {
		limit = 100
	}
	order := catalogSortOrder[NormalizeCatalogSort(sort)]
	return s.catalogRowsQuery(`SELECT data,sources,rank,first_seen,release_at,last_seen,updated_at,title_en,description_en,source_lang,translated_hash,translated_at,translate_attempts,translate_next_at FROM drama_catalog
		WHERE hq_status='published' ORDER BY `+order+` LIMIT ? OFFSET ?`, limit, offset)
}

// CatalogFilter controls read-only filtering and sorting over published catalog rows.
type CatalogFilter struct {
	GenreSlug string
	Sort      string
	Episodes  string // "", "short", "medium", "long", "century"
	Offset    int
	Limit     int
}

var catalogSortOrderAliasedMap = map[string]string{
	"views":    `c.views DESC, c.id ASC`,
	"newest":   `(CASE WHEN c.release_at>0 THEN c.release_at ELSE c.first_seen END) DESC, c.id DESC`,
	"episodes": `c.episodes DESC, c.views DESC, c.id ASC`,
	"rank":     `(CASE WHEN c.rank>0 THEN 0 ELSE 1 END), c.rank ASC, c.views DESC, c.id ASC`,
	"title":    `c.title COLLATE NOCASE ASC, c.id ASC`,
}

func catalogSortOrderAliased(sort string) string {
	return catalogSortOrderAliasedMap[NormalizeCatalogSort(sort)]
}

// NormalizeEpisodesFilter returns an allow-listed episode-count bucket or "".
func NormalizeEpisodesFilter(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "short", "medium", "long", "century":
		return strings.ToLower(strings.TrimSpace(v))
	default:
		return ""
	}
}

func episodesClause(bucket string) string {
	switch NormalizeEpisodesFilter(bucket) {
	case "short":
		return `c.episodes > 0 AND c.episodes <= 30`
	case "medium":
		return `c.episodes >= 31 AND c.episodes <= 60`
	case "long":
		return `c.episodes >= 61 AND c.episodes < 100`
	case "century":
		return `c.episodes >= 100`
	default:
		return ""
	}
}

// CatalogPublishedCount returns the number of published catalog rows.
func (s *Store) CatalogPublishedCount() (int, error) {
	var total int
	err := s.reader().QueryRow(`SELECT COUNT(*) FROM drama_catalog WHERE hq_status='published'`).Scan(&total)
	return total, err
}

// CatalogQuery returns filtered, sorted, paginated published dramas and the real total count.
func (s *Store) CatalogQuery(f CatalogFilter) ([]CatalogRow, int, error) {
	if f.Offset < 0 {
		f.Offset = 0
	}
	if f.Limit <= 0 {
		f.Limit = 24
	}
	if f.Limit > 100 {
		f.Limit = 100
	}
	from := `FROM drama_catalog c`
	wheres := []string{`c.hq_status='published'`}
	args := []any{}
	if slug := strings.TrimSpace(f.GenreSlug); slug != "" {
		g, ok, err := s.GenreBySlug(slug)
		if err != nil {
			return nil, 0, err
		}
		if !ok {
			return []CatalogRow{}, 0, nil
		}
		from += ` JOIN drama_genres dg ON dg.drama_id=c.id`
		wheres = append(wheres, `dg.genre_id=?`)
		args = append(args, g.ID)
	}
	if epSQL := episodesClause(f.Episodes); epSQL != "" {
		wheres = append(wheres, epSQL)
	}
	whereSQL := `WHERE ` + strings.Join(wheres, ` AND `)
	var total int
	if err := s.reader().QueryRow(`SELECT COUNT(*) `+from+` `+whereSQL, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	queryArgs := append(append([]any{}, args...), f.Limit, f.Offset)
	rows, err := s.catalogRowsQuery(
		`SELECT c.data,c.sources,c.rank,c.first_seen,c.release_at,c.last_seen,c.updated_at,c.title_en,c.description_en,c.source_lang,c.translated_hash,c.translated_at,c.translate_attempts,c.translate_next_at `+
			from+` `+whereSQL+` ORDER BY `+catalogSortOrderAliased(f.Sort)+` LIMIT ? OFFSET ?`,
		queryArgs...,
	)
	return rows, total, err
}

// PrimaryGenresByDramaIDs returns one canonical genre name per drama ID (alphabetical first).
func (s *Store) PrimaryGenresByDramaIDs(ids []string) (map[string]string, error) {
	out := map[string]string{}
	if len(ids) == 0 {
		return out, nil
	}
	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		placeholders[i] = "?"
		args[i] = id
	}
	rows, err := s.reader().Query(
		`SELECT dg.drama_id, g.name FROM drama_genres dg
		 JOIN genres g ON g.id=dg.genre_id
		 WHERE g.merged_into=0 AND dg.drama_id IN (`+strings.Join(placeholders, ",")+`)
		 ORDER BY dg.drama_id ASC, g.name ASC`,
		args...,
	)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var did, name string
		if err := rows.Scan(&did, &name); err != nil {
			continue
		}
		if _, exists := out[did]; !exists && name != "" {
			out[did] = name
		}
	}
	return out, rows.Err()
}

// CatalogByIDs loads published catalog rows for a set of ids, keyed by id. It
// never goes upstream: a missing drama is simply absent from the map.
func (s *Store) CatalogByIDs(ids []string) (map[string]CatalogRow, error) {
	out := map[string]CatalogRow{}
	if len(ids) == 0 {
		return out, nil
	}
	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		placeholders[i] = "?"
		args[i] = id
	}
	rows, err := s.catalogRowsQuery(`SELECT data,sources,rank,first_seen,release_at,last_seen,updated_at,title_en,description_en,source_lang,translated_hash,translated_at,translate_attempts,translate_next_at FROM drama_catalog
		WHERE id IN (`+strings.Join(placeholders, ",")+`)`, args...)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.ID] = row
	}
	return out, nil
}

func (s *Store) CatalogSearch(q string, offset, limit int) ([]CatalogRow, int, error) {
	q = strings.TrimSpace(strings.ToLower(CleanText(q, 80)))
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 {
		limit = 12
	}
	if limit > 60 {
		limit = 60
	}
	if q == "" {
		return []CatalogRow{}, 0, nil
	}
	match := ftsQuery(q)
	if match == "" {
		return []CatalogRow{}, 0, nil
	}
	// FTS5 over title, synopsis and theme names only: a creator handle, nickname or
	// caption is not in the index and can never match here.
	var total int
	if err := s.reader().QueryRow(`SELECT COUNT(*) FROM drama_fts JOIN drama_catalog c ON c.id=drama_fts.id WHERE drama_fts MATCH ? AND c.hq_status='published'`, match).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.catalogRowsQuery(`SELECT c.data,c.sources,c.rank,c.first_seen,c.release_at,c.last_seen,c.updated_at,c.title_en,c.description_en,c.source_lang,c.translated_hash,c.translated_at,c.translate_attempts,c.translate_next_at
		FROM drama_catalog c JOIN drama_fts ON drama_fts.id=c.id WHERE drama_fts MATCH ? AND c.hq_status='published'
		ORDER BY c.views DESC, c.id ASC LIMIT ? OFFSET ?`, match, limit, offset)
	return rows, total, err
}

// NormalizeSearchSort returns an allow-listed search sort key ("relevance" by default).
func NormalizeSearchSort(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	if v == "" || v == "relevance" || v == "default" {
		return "relevance"
	}
	if _, ok := catalogSortOrderAliasedMap[v]; ok {
		return v
	}
	return "relevance"
}

// CatalogSearchFiltered searches published dramas via FTS5 with optional genre,
// episodes-bucket, and sort controls. "relevance" uses weighted FTS5 BM25 ranking
// (title > tags > synopsis, lower BM25 score is a stronger match).
func (s *Store) CatalogSearchFiltered(q, genreSlug, episodesBucket, sort string, offset, limit int) ([]CatalogRow, int, error) {
	q = strings.TrimSpace(strings.ToLower(CleanText(q, 80)))
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 {
		limit = 24
	}
	if limit > 60 {
		limit = 60
	}
	if q == "" {
		return []CatalogRow{}, 0, nil
	}
	match := ftsQuery(q)
	if match == "" {
		return []CatalogRow{}, 0, nil
	}
	from := `FROM drama_catalog c JOIN drama_fts ON drama_fts.id=c.id`
	wheres := []string{`drama_fts MATCH ?`, `c.hq_status='published'`}
	args := []any{match}
	if slug := strings.TrimSpace(genreSlug); slug != "" {
		g, ok, err := s.GenreBySlug(slug)
		if err != nil {
			return nil, 0, err
		}
		if !ok {
			return []CatalogRow{}, 0, nil
		}
		from += ` JOIN drama_genres dg ON dg.drama_id=c.id`
		wheres = append(wheres, `dg.genre_id=?`)
		args = append(args, g.ID)
	}
	if epSQL := episodesClause(episodesBucket); epSQL != "" {
		wheres = append(wheres, epSQL)
	}
	whereSQL := `WHERE ` + strings.Join(wheres, ` AND `)
	var total int
	if err := s.reader().QueryRow(`SELECT COUNT(*) `+from+` `+whereSQL, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	effSort := NormalizeSearchSort(sort)
	order := `bm25(drama_fts, 0.0, 10.0, 2.0, 4.0) ASC, c.views DESC, c.id ASC`
	if effSort != "relevance" {
		order = catalogSortOrderAliased(effSort)
	}
	queryArgs := append(append([]any{}, args...), limit, offset)
	rows, err := s.catalogRowsQuery(
		`SELECT c.data,c.sources,c.rank,c.first_seen,c.release_at,c.last_seen,c.updated_at,c.title_en,c.description_en,c.source_lang,c.translated_hash,c.translated_at,c.translate_attempts,c.translate_next_at `+
			from+` `+whereSQL+` ORDER BY `+order+` LIMIT ? OFFSET ?`,
		queryArgs...,
	)
	return rows, total, err
}

type CatalogCounts struct {
	Total       int   `json:"total"`
	LimitedFree int   `json:"limited_free"`
	Hot         int   `json:"hot"`
	New         int   `json:"new"`
	Ranked      int   `json:"ranked"`
	ViewsTotal  int64 `json:"views_total"`
}

func (s *Store) CatalogCounts() (CatalogCounts, error) {
	var c CatalogCounts
	err := s.reader().QueryRow(`SELECT COUNT(*), COALESCE(SUM(limited_free),0), COALESCE(SUM(label_hot),0), COALESCE(SUM(label_new),0),
		COALESCE(SUM(CASE WHEN rank>0 THEN 1 ELSE 0 END),0), COALESCE(SUM(views),0) FROM drama_catalog`).Scan(&c.Total, &c.LimitedFree, &c.Hot, &c.New, &c.Ranked, &c.ViewsTotal)
	return c, err
}

func (s *Store) CatalogLastSeen(id string) (int64, bool, error) {
	canonical, ok := CanonicalVideoID(id)
	if !ok {
		return 0, false, nil
	}
	var ts int64
	err := s.reader().QueryRow(`SELECT last_seen FROM drama_catalog WHERE id=?`, canonical).Scan(&ts)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return ts, err == nil, err
}
