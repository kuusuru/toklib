package main

import (
	"strings"
)

// SyncDramaSearch keeps one drama's full-text row in step with its catalog metadata. Only
// the fields a viewer may search are indexed: the title, the synopsis and the theme names.
// Creator handles, nicknames, captions and source URLs are never written to the index.
func (s *Store) SyncDramaSearch(d Drama) error {
	return s.syncDramaSearchEn(d, "", "")
}

// syncDramaSearchEn indexes the English title/synopsis when present, else the scrubbed
// original. The English text is already scrubbed and capped by the translator.
func (s *Store) syncDramaSearchEn(d Drama, titleEn, descEn string) error {
	title, synopsis := d.Title, d.Description
	if strings.TrimSpace(titleEn) != "" {
		title = titleEn
	}
	if strings.TrimSpace(descEn) != "" {
		synopsis = descEn
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM drama_fts WHERE id=?`, d.ID); err != nil {
		_ = tx.Rollback()
		return err
	}
	if _, err := tx.Exec(`INSERT INTO drama_fts(id,title,synopsis,tags) VALUES(?,?,?,?)`,
		d.ID, CleanText(title, 200), CleanText(synopsis, 2000), ftsTags(d)); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// ftsTags joins the theme names that may be searched. Author and caption fields are
// deliberately never included.
func ftsTags(d Drama) string {
	tags := make([]string, 0, len(d.Themes))
	for _, tag := range d.Themes {
		if name := CleanText(tag.Name, 60); name != "" {
			tags = append(tags, name)
		}
	}
	return strings.Join(tags, " ")
}

// ftsQuery turns free user input into a safe FTS5 match expression: every token is quoted
// (so FTS operators cannot be injected) and gets a prefix star for incremental search.
func ftsQuery(q string) string {
	var parts []string
	for _, tok := range strings.Fields(strings.ToLower(q)) {
		tok = strings.Trim(tok, `"'*()[]{}:^-,.;!?`)
		if tok == "" {
			continue
		}
		parts = append(parts, `"`+strings.ReplaceAll(tok, `"`, `""`)+`"*`)
	}
	return strings.Join(parts, " ")
}
