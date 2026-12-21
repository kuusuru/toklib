package main

import (
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Schema changes are versioned files in migrations/, embedded in the binary and applied
// in order exactly once per store. A database from before this mechanism simply runs
// every migration: they are all idempotent (IF NOT EXISTS), so nothing is rewritten.
//
//go:embed migrations/*.sql
var migrationsFS embed.FS

// storeMigration is one ordered, idempotent schema change.
type storeMigration struct {
	version int
	name    string
	body    string
}

const schemaVersionTable = `CREATE TABLE IF NOT EXISTS schema_version (
  version INTEGER PRIMARY KEY,
  name TEXT NOT NULL DEFAULT '',
  applied_at INTEGER NOT NULL
);`

// loadMigrations reads and orders the embedded migration files, rejecting duplicates.
func loadMigrations() ([]storeMigration, error) {
	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		return nil, err
	}
	var out []storeMigration
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		base := strings.TrimSuffix(e.Name(), ".sql")
		verStr, name, ok := strings.Cut(base, "_")
		if !ok {
			return nil, fmt.Errorf("migration %s: want <version>_<name>.sql", e.Name())
		}
		version, err := strconv.Atoi(verStr)
		if err != nil || version <= 0 {
			return nil, fmt.Errorf("migration %s: bad version %q", e.Name(), verStr)
		}
		body, err := fs.ReadFile(migrationsFS, "migrations/"+e.Name())
		if err != nil {
			return nil, err
		}
		out = append(out, storeMigration{version: version, name: name, body: string(body)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].version < out[j].version })
	for i := 1; i < len(out); i++ {
		if out[i].version == out[i-1].version {
			return nil, fmt.Errorf("duplicate migration version %d", out[i].version)
		}
	}
	return out, nil
}

// migrateStore applies every embedded migration newer than the recorded version, each in
// its own transaction with its version row, and returns the resulting schema version.
func migrateStore(db *sql.DB) (int, error) {
	if _, err := db.Exec(schemaVersionTable); err != nil {
		return 0, err
	}
	migrations, err := loadMigrations()
	if err != nil {
		return 0, err
	}
	var current int
	if err := db.QueryRow(`SELECT COALESCE(MAX(version),0) FROM schema_version`).Scan(&current); err != nil {
		return 0, err
	}
	for _, m := range migrations {
		if m.version <= current {
			continue
		}
		tx, err := db.Begin()
		if err != nil {
			return current, err
		}
		if _, err := tx.Exec(m.body); err != nil {
			tx.Rollback()
			return current, fmt.Errorf("migration %04d_%s: %w", m.version, m.name, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_version(version,name,applied_at) VALUES(?,?,?)`, m.version, m.name, time.Now().Unix()); err != nil {
			tx.Rollback()
			return current, err
		}
		if err := tx.Commit(); err != nil {
			return current, err
		}
		current = m.version
	}
	return current, nil
}

// SchemaVersion is the highest applied migration, for health checks and the admin view.
func (s *Store) SchemaVersion() (int, error) {
	var v int
	err := s.reader().QueryRow(`SELECT COALESCE(MAX(version),0) FROM schema_version`).Scan(&v)
	return v, err
}
