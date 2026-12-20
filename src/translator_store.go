package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// TranslationStats is the admin-visible, key-free translation summary.
type TranslationStats struct {
	Enabled             bool   `json:"enabled"`
	KeyCount            int    `json:"key_count"`
	Model               string `json:"model"`
	Pending             int    `json:"pending"`
	Translated          int    `json:"translated"`
	EnglishSkipped      int    `json:"english_skipped"`
	LastTranslated      int64  `json:"last_translated"`
	LastTranslatedLabel string `json:"last_translated_label,omitempty"`
}

// PendingTranslations returns untranslated rows whose retry cooldown has passed, oldest first.
func (s *Store) PendingTranslations(limit int, now int64) ([]CatalogRow, error) {
	if limit < 1 {
		limit = 5
	}
	if limit > 20 {
		limit = 20
	}
	rows, err := s.catalogRowsQuery(`SELECT data,sources,rank,first_seen,release_at,last_seen,updated_at,title_en,description_en,source_lang,translated_hash,translated_at,translate_attempts,translate_next_at FROM drama_catalog
		WHERE translated_hash='' AND translate_next_at<=? AND (title<>'' OR data<>'')
		ORDER BY first_seen ASC, id ASC LIMIT ?`, now, limit)
	return rows, err
}

// SaveTranslation persists English text and re-syncs the FTS row to it.
func (s *Store) SaveTranslation(id, titleEn, descriptionEn, sourceLang, hash string) error {
	canonical, ok := CanonicalVideoID(id)
	if !ok || hash == "" {
		return nil
	}
	now := time.Now().Unix()
	res, err := s.db.Exec(`UPDATE drama_catalog SET title_en=?, description_en=?, source_lang=?, translated_hash=?, translated_at=?, translate_attempts=0, translate_next_at=0 WHERE id=?`,
		titleEn, descriptionEn, sourceLang, hash, now, canonical)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil
	}
	var data string
	if err := s.db.QueryRow(`SELECT data FROM drama_catalog WHERE id=?`, canonical).Scan(&data); err != nil {
		return err
	}
	var d Drama
	if err := json.Unmarshal([]byte(data), &d); err != nil {
		return err
	}
	d.ID = canonical
	return s.syncDramaSearchEn(d, titleEn, descriptionEn)
}

// MarkTranslateAttempt records a failed attempt and its next retry time.
func (s *Store) MarkTranslateAttempt(id string, attempts int, nextAt int64) error {
	canonical, ok := CanonicalVideoID(id)
	if !ok {
		return nil
	}
	_, err := s.db.Exec(`UPDATE drama_catalog SET translate_attempts=?, translate_next_at=? WHERE id=?`, attempts, nextAt, canonical)
	return err
}

// TranslationCounts returns pending, translated (non-English), English-skipped and last times.
func (s *Store) TranslationCounts() (pending, translated, englishSkipped int, lastTranslated int64) {
	var err error
	err = s.db.QueryRow(`SELECT
		COALESCE(SUM(CASE WHEN translated_hash='' THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN translated_hash<>'' AND source_lang<>'en' THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN source_lang='en' THEN 1 ELSE 0 END),0),
		COALESCE(MAX(translated_at),0) FROM drama_catalog`).Scan(&pending, &translated, &englishSkipped, &lastTranslated)
	if err != nil {
		return 0, 0, 0, 0
	}
	return pending, translated, englishSkipped, lastTranslated
}

var _ = errors.New
var _ = sql.ErrNoRows
