package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// adminSettingSpec is the single allow-list for admin_settings: key, kind, default
// and (for integers) range. Nothing outside this list is ever stored or rendered.
type adminSettingSpec struct {
	key      string
	kind     string // "bool" (0/1) or "int"
	def      string
	min, max int
}

var adminSettingSpecs = []adminSettingSpec{
	{key: "player_up_next_enabled", kind: "bool", def: "1"},
	{key: "player_up_next_seconds", kind: "int", def: "5", min: 3, max: 10},
	{key: "player_autoplay_default", kind: "bool", def: "1"},
	{key: "translator_paused", kind: "bool", def: "0"},
}

func adminSettingSpecFor(key string) (adminSettingSpec, bool) {
	for _, spec := range adminSettingSpecs {
		if spec.key == key {
			return spec, true
		}
	}
	return adminSettingSpec{}, false
}

// ValidateAdminSetting checks a key and value against the allow-list.
func ValidateAdminSetting(key, value string) error {
	spec, ok := adminSettingSpecFor(key)
	if !ok {
		return fmt.Errorf("unknown setting %q", key)
	}
	switch spec.kind {
	case "bool":
		if value != "0" && value != "1" {
			return fmt.Errorf("%s must be 0 or 1", key)
		}
	case "int":
		n, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || n < spec.min || n > spec.max {
			return fmt.Errorf("%s must be %d..%d", key, spec.min, spec.max)
		}
	}
	return nil
}

// AdminSettings returns effective values: stored values over allow-list defaults.
func (s *Store) AdminSettings() (map[string]string, error) {
	out := make(map[string]string, len(adminSettingSpecs))
	for _, spec := range adminSettingSpecs {
		out[spec.key] = spec.def
	}
	rows, err := s.db.Query(`SELECT key,value FROM admin_settings`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return out, err
		}
		if _, ok := adminSettingSpecFor(k); ok {
			out[k] = v
		}
	}
	return out, rows.Err()
}

// SetAdminSetting validates then upserts one allow-listed setting.
func (s *Store) SetAdminSetting(key, value string) error {
	if err := ValidateAdminSetting(key, value); err != nil {
		return err
	}
	if spec, _ := adminSettingSpecFor(key); spec.kind == "int" {
		value = strconv.Itoa(mustAtoi(value))
	}
	_, err := s.db.Exec(`INSERT INTO admin_settings(key,value,updated_at) VALUES(?,?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`, key, value, time.Now().Unix())
	return err
}

func mustAtoi(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}

// AdminSetting returns one effective value (default when unset).
func (s *Store) AdminSetting(key string) string {
	if m, err := s.AdminSettings(); err == nil {
		return m[key]
	}
	if spec, ok := adminSettingSpecFor(key); ok {
		return spec.def
	}
	return ""
}

// CountSessions counts live sessions (not revoked, not expired).
func (s *Store) CountSessions() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM sessions WHERE revoked_at=0 AND expires_at>?`, time.Now().Unix()).Scan(&n)
	return n, err
}

// CountProfiles counts all profiles.
func (s *Store) CountProfiles() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM profiles`).Scan(&n)
	return n, err
}

// GenreCounts returns (genres, drama-genre links).
func (s *Store) GenreCounts() (int, int, error) {
	var g, links int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM genres`).Scan(&g); err != nil {
		return 0, 0, err
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM drama_genres`).Scan(&links); err != nil {
		return 0, 0, err
	}
	return g, links, nil
}

// ReviewCountsByStatus returns pending/approved/rejected totals.
func (s *Store) ReviewCountsByStatus() (pending, approved, rejected int, err error) {
	err = s.db.QueryRow(`SELECT
		COALESCE(SUM(CASE WHEN status='pending' THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN status='approved' THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN status='rejected' THEN 1 ELSE 0 END),0) FROM reviews`).Scan(&pending, &approved, &rejected)
	return pending, approved, rejected, err
}
