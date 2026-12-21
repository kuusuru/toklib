package main

import (
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode"
)

// Genre is one canonical browse tag for dramas, derived from the real TikTok themes a
// drama carries. Admin renames and merges keep the slug stable while the display name and
// grouping change. MergedInto is internal bookkeeping and never leaves the server.
type Genre struct {
	ID         int64  `json:"id,omitempty"`
	Slug       string `json:"slug"`
	Name       string `json:"name"`
	MergedInto int64  `json:"-"`
	Count      int    `json:"count,omitempty"`
}

// genreSlug turns a theme name into a stable URL slug: lowercase letters and digits are
// kept, every other run collapses to one hyphen.
func genreSlug(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			dash = false
			continue
		}
		if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

// resolveGenreTx follows merged_into to the canonical genre. A merge chain deeper than
// eight hops (which the merge guard cannot create) resolves to its last known id.
func resolveGenreTx(tx *sql.Tx, id int64) (int64, error) {
	for hops := 0; hops < 8; hops++ {
		var next int64
		if err := tx.QueryRow(`SELECT merged_into FROM genres WHERE id=?`, id).Scan(&next); err != nil {
			return 0, err
		}
		if next == 0 || next == id {
			return id, nil
		}
		id = next
	}
	return id, nil
}

// ensureGenreTx returns the canonical genre id for a theme name, creating the genre on first
// sight. A name that slugifies to nothing is skipped (returns 0).
func ensureGenreTx(tx *sql.Tx, name string) (int64, error) {
	name = CleanText(name, 60)
	slug := genreSlug(name)
	if slug == "" {
		return 0, nil
	}
	var id int64
	err := tx.QueryRow(`SELECT id FROM genres WHERE slug=?`, slug).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		now := time.Now().Unix()
		res, ierr := tx.Exec(`INSERT INTO genres(slug,name,merged_into,created_at,updated_at) VALUES(?,?,0,?,?)`, slug, name, now, now)
		if ierr != nil {
			return 0, ierr
		}
		return res.LastInsertId()
	}
	if err != nil {
		return 0, err
	}
	return resolveGenreTx(tx, id)
}

// syncDramaGenresTx keeps one drama's theme-derived genre rows in step with its current
// themes: new themes are added, vanished ones removed. Admin-assigned rows are never touched.
func syncDramaGenresTx(tx *sql.Tx, d Drama) error {
	if d.ID == "" {
		return nil
	}
	want := map[int64]bool{}
	for _, tag := range d.Themes {
		id, err := ensureGenreTx(tx, tag.Name)
		if err != nil {
			return err
		}
		if id > 0 {
			want[id] = true
		}
	}
	rows, err := tx.Query(`SELECT genre_id FROM drama_genres WHERE drama_id=? AND source='theme'`, d.ID)
	if err != nil {
		return err
	}
	var stale []int64
	for rows.Next() {
		var gid int64
		if err := rows.Scan(&gid); err != nil {
			rows.Close()
			return err
		}
		if !want[gid] {
			stale = append(stale, gid)
		}
	}
	rows.Close()
	for _, gid := range stale {
		if _, err := tx.Exec(`DELETE FROM drama_genres WHERE drama_id=? AND genre_id=? AND source='theme'`, d.ID, gid); err != nil {
			return err
		}
	}
	for gid := range want {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO drama_genres(drama_id,genre_id,source) VALUES(?,?,'theme')`, d.ID, gid); err != nil {
			return err
		}
	}
	return nil
}

// SyncDramaGenres applies the theme-derived genre rows for one catalog drama.
func (s *Store) SyncDramaGenres(d Drama) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	if err := syncDramaGenresTx(tx, d); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// GenreList returns every browse genre (merged ones excluded) with its drama count,
// biggest first.
func (s *Store) GenreList() ([]Genre, error) {
	rows, err := s.reader().Query(`SELECT g.id,g.slug,g.name,COUNT(dg.drama_id) FROM genres g
		LEFT JOIN drama_genres dg ON dg.genre_id=g.id
		WHERE g.merged_into=0 GROUP BY g.id ORDER BY COUNT(dg.drama_id) DESC, g.name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Genre{}
	for rows.Next() {
		var g Genre
		if err := rows.Scan(&g.ID, &g.Slug, &g.Name, &g.Count); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// GenreBySlug looks a genre up and resolves a merged slug to its canonical genre.
func (s *Store) GenreBySlug(slug string) (Genre, bool, error) {
	slug = strings.TrimSpace(slug)
	if slug == "" {
		return Genre{}, false, nil
	}
	var g Genre
	err := s.reader().QueryRow(`SELECT id,slug,name,merged_into FROM genres WHERE slug=?`, slug).Scan(&g.ID, &g.Slug, &g.Name, &g.MergedInto)
	if errors.Is(err, sql.ErrNoRows) {
		return Genre{}, false, nil
	}
	if err != nil {
		return Genre{}, false, err
	}
	for hops := 0; g.MergedInto > 0 && hops < 8; hops++ {
		err := s.reader().QueryRow(`SELECT id,slug,name,merged_into FROM genres WHERE id=?`, g.MergedInto).Scan(&g.ID, &g.Slug, &g.Name, &g.MergedInto)
		if errors.Is(err, sql.ErrNoRows) {
			return Genre{}, false, nil
		}
		if err != nil {
			return Genre{}, false, err
		}
	}
	return g, true, nil
}

// GenreCatalog returns the paginated dramas filed under a genre, most-viewed first.
func (s *Store) GenreCatalog(slug string, offset, limit int) ([]CatalogRow, int, error) {
	g, ok, err := s.GenreBySlug(slug)
	if err != nil || !ok {
		return nil, 0, err
	}
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 {
		limit = 24
	}
	if limit > 100 {
		limit = 100
	}
	var total int
	if err := s.reader().QueryRow(`SELECT COUNT(*) FROM drama_genres WHERE genre_id=?`, g.ID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.catalogRowsQuery(`SELECT c.data,c.sources,c.rank,c.first_seen,c.release_at,c.last_seen,c.updated_at,c.title_en,c.description_en,c.source_lang,c.translated_hash,c.translated_at,c.translate_attempts,c.translate_next_at
		FROM drama_catalog c JOIN drama_genres dg ON dg.drama_id=c.id
		WHERE dg.genre_id=? ORDER BY c.views DESC, c.id ASC LIMIT ? OFFSET ?`, g.ID, limit, offset)
	return rows, total, err
}

// GenreMerge folds one genre into another: its dramas move to the target, its slug resolves
// to the target from now on, and any genre already merged into it follows.
func (s *Store) GenreMerge(fromSlug, intoSlug string) (Genre, error) {
	from, ok, err := s.GenreBySlug(fromSlug)
	if err != nil {
		return Genre{}, err
	}
	if !ok {
		return Genre{}, errors.New("genre not found")
	}
	into, ok, err := s.GenreBySlug(intoSlug)
	if err != nil {
		return Genre{}, err
	}
	if !ok {
		return Genre{}, errors.New("merge target not found")
	}
	if from.ID == into.ID {
		return into, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Genre{}, err
	}
	now := time.Now().Unix()
	steps := []struct {
		q    string
		args []any
	}{
		{`INSERT OR IGNORE INTO drama_genres(drama_id,genre_id,source) SELECT drama_id,?,source FROM drama_genres WHERE genre_id=?`, []any{into.ID, from.ID}},
		{`UPDATE drama_genres SET source='admin' WHERE genre_id=? AND drama_id IN (SELECT drama_id FROM drama_genres WHERE genre_id=? AND source='admin')`, []any{into.ID, from.ID}},
		{`DELETE FROM drama_genres WHERE genre_id=?`, []any{from.ID}},
		{`UPDATE genres SET merged_into=?, updated_at=? WHERE id=?`, []any{into.ID, now, from.ID}},
		{`UPDATE genres SET merged_into=? WHERE merged_into=?`, []any{into.ID, from.ID}},
	}
	for _, step := range steps {
		if _, err := tx.Exec(step.q, step.args...); err != nil {
			_ = tx.Rollback()
			return Genre{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Genre{}, err
	}
	return into, nil
}

// GenreRename changes a genre's display name. The slug stays, so links and merges keep
// working after a rename.
func (s *Store) GenreRename(slug, name string) (Genre, error) {
	g, ok, err := s.GenreBySlug(slug)
	if err != nil {
		return Genre{}, err
	}
	if !ok {
		return Genre{}, errors.New("genre not found")
	}
	name = CleanText(name, 60)
	if name == "" {
		return g, errors.New("genre name is empty")
	}
	_, err = s.db.Exec(`UPDATE genres SET name=?, updated_at=? WHERE id=?`, name, time.Now().Unix(), g.ID)
	g.Name = name
	return g, err
}

// GenreAssign files one catalog drama under a genre by hand. Admin rows survive theme
// re-syncs.
func (s *Store) GenreAssign(dramaID, slug string) error {
	id, ok := CanonicalVideoID(dramaID)
	if !ok {
		return errors.New("bad drama id")
	}
	if _, exists, err := s.CatalogGet(id); err != nil || !exists {
		return errors.New("drama not in catalog")
	}
	g, ok, err := s.GenreBySlug(slug)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("genre not found")
	}
	_, err = s.db.Exec(`INSERT INTO drama_genres(drama_id,genre_id,source) VALUES(?,?,'admin')
		ON CONFLICT(drama_id,genre_id) DO UPDATE SET source='admin'`, id, g.ID)
	return err
}

// GenreUnassign removes one manual genre row from a drama.
func (s *Store) GenreUnassign(dramaID, slug string) error {
	id, ok := CanonicalVideoID(dramaID)
	if !ok {
		return errors.New("bad drama id")
	}
	g, ok, err := s.GenreBySlug(slug)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("genre not found")
	}
	_, err = s.db.Exec(`DELETE FROM drama_genres WHERE drama_id=? AND genre_id=?`, id, g.ID)
	return err
}

// GenresForDrama lists the canonical genres filed under one drama, by name.
func (s *Store) GenresForDrama(dramaID string) ([]Genre, error) {
	out := []Genre{}
	rows, err := s.reader().Query(`SELECT g.id,g.slug,g.name FROM genres g
		JOIN drama_genres dg ON dg.genre_id=g.id
		WHERE dg.drama_id=? AND g.merged_into=0 ORDER BY g.name ASC`, dramaID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var g Genre
		if err := rows.Scan(&g.ID, &g.Slug, &g.Name); err != nil {
			return out, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// GenreSections builds the hub's genre rails: the biggest genres, each with its top dramas.
func (s *Store) GenreSections(maxSections, maxItems int) ([]HomeThemeSection, error) {
	genres, err := s.GenreList()
	if err != nil {
		return nil, err
	}
	out := []HomeThemeSection{}
	for _, g := range genres {
		if len(out) >= maxSections {
			break
		}
		if g.Count == 0 {
			continue
		}
		rows, _, err := s.GenreCatalog(g.Slug, 0, maxItems)
		if err != nil {
			return nil, err
		}
		sec := HomeThemeSection{Name: g.Name, Slug: g.Slug}
		for _, row := range rows {
			sec.Items = append(sec.Items, homeDramaFromRow(row, row.Rank))
		}
		if len(sec.Items) > 0 {
			out = append(out, sec)
		}
	}
	return out, nil
}
