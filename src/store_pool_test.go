package main

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func pragmaInt(t *testing.T, db *sql.DB, q string) int64 {
	t.Helper()
	var v int64
	if err := db.QueryRow(q).Scan(&v); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return v
}

// TestStorePoolSettings pins the exact pool sizes and per-connection pragmas.
func TestStorePoolSettings(t *testing.T) {
	st, err := OpenStore(filepath.Join(t.TempDir(), "pragmas.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if st.rdb == nil {
		t.Fatal("file store has no separate read pool")
	}
	if got := st.db.Stats().MaxOpenConnections; got != storeWriterConns {
		t.Fatalf("writer pool=%d, want %d", got, storeWriterConns)
	}
	if got := st.rdb.Stats().MaxOpenConnections; got != storeReaderConns {
		t.Fatalf("reader pool=%d, want %d", got, storeReaderConns)
	}
	for name, tc := range map[string]struct {
		db        *sql.DB
		cache     int64
		queryOnly int64
	}{
		"writer": {st.db, storeWriterCacheKiB, 0},
		"reader": {st.rdb, storeReaderCacheKiB, 1},
	} {
		var mode string
		if err := tc.db.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil || mode != "wal" {
			t.Fatalf("%s journal_mode=%q err=%v, want wal", name, mode, err)
		}
		if got := pragmaInt(t, tc.db, `PRAGMA busy_timeout`); got != 5000 {
			t.Fatalf("%s busy_timeout=%d, want 5000", name, got)
		}
		if got := pragmaInt(t, tc.db, `PRAGMA foreign_keys`); got != 1 {
			t.Fatalf("%s foreign_keys=%d, want 1", name, got)
		}
		if got := pragmaInt(t, tc.db, `PRAGMA synchronous`); got != 1 {
			t.Fatalf("%s synchronous=%d, want 1 (NORMAL)", name, got)
		}
		if got := pragmaInt(t, tc.db, `PRAGMA cache_size`); got != tc.cache {
			t.Fatalf("%s cache_size=%d, want %d", name, got, tc.cache)
		}
		if got := pragmaInt(t, tc.db, `PRAGMA query_only`); got != tc.queryOnly {
			t.Fatalf("%s query_only=%d, want %d", name, got, tc.queryOnly)
		}
	}
}

// TestLongWriteDoesNotBlockReadOrFailProgressSave is the regression this work exists for:
// a long background write transaction must not stall a player/profile read, and a
// progress save issued meanwhile must queue and succeed instead of failing SQLITE_BUSY.
func TestLongWriteDoesNotBlockReadOrFailProgressSave(t *testing.T) {
	st, err := OpenStore(filepath.Join(t.TempDir(), "contention.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if st.rdb == nil {
		t.Fatal("read pool not split from the writer")
	}
	if err := st.ProgressPut(Progress{VideoID: "ep1", PositionMs: 1000, DurationMs: 2000}); err != nil {
		t.Fatal(err)
	}

	// A long write transaction on the writer pool, like an archive sweep batch.
	tx, err := st.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO cache(key,data,fetched_at,expires_at) VALUES('slow','{}',0,0)`); err != nil {
		t.Fatal(err)
	}

	// A read while it is open must come back promptly from the read pool.
	readDone := make(chan error, 1)
	go func() {
		start := time.Now()
		list, err := st.ProgressList(10)
		if err != nil {
			readDone <- err
			return
		}
		if len(list) != 1 {
			readDone <- fmt.Errorf("progress list=%d, want 1", len(list))
			return
		}
		if d := time.Since(start); d > 2*time.Second {
			readDone <- fmt.Errorf("read took %s behind an open write transaction", d)
			return
		}
		readDone <- nil
	}()
	// A progress save issued at the same time: it waits for the writer, then succeeds.
	saveDone := make(chan error, 1)
	go func() {
		saveDone <- st.ProgressPut(Progress{VideoID: "ep2", PositionMs: 5, DurationMs: 10})
	}()

	select {
	case err := <-readDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("read blocked behind the write transaction")
	}
	select {
	case err := <-saveDone:
		t.Fatalf("progress save completed while the write transaction was still open: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-saveDone:
		if err != nil {
			t.Fatalf("progress save failed during a long write: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("progress save never completed after the write committed")
	}
	if _, ok, err := st.ProgressGet("ep2"); err != nil || !ok {
		t.Fatalf("saved position missing: ok=%v err=%v", ok, err)
	}
}

// TestStoreMigrationsVersionedAndIdempotent proves schema changes are ordered, recorded
// and applied exactly once per database.
func TestStoreMigrationsVersionedAndIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "migrations.db")
	st, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	v, err := st.SchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	migrations, err := loadMigrations()
	if err != nil {
		t.Fatal(err)
	}
	if len(migrations) < 2 {
		t.Fatalf("migrations=%d, want the baseline and the cold archive", len(migrations))
	}
	if want := migrations[len(migrations)-1].version; v != want {
		t.Fatalf("schema version=%d, want %d", v, want)
	}
	var applied int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM schema_version`).Scan(&applied); err != nil {
		t.Fatal(err)
	}
	if applied != len(migrations) {
		t.Fatalf("schema_version rows=%d, want %d", applied, len(migrations))
	}
	for _, table := range []string{"cold_archive", "cold_archive_drama", "metadata_snapshot", "drama_fts", "sessions"} {
		var n int
		if err := st.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name=?`, table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Fatalf("table %s missing after migrations", table)
		}
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	// Re-opening the same store must not replay anything.
	st2, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	var applied2 int
	if err := st2.db.QueryRow(`SELECT COUNT(*) FROM schema_version`).Scan(&applied2); err != nil {
		t.Fatal(err)
	}
	if applied2 != applied {
		t.Fatalf("re-open applied %d migrations, want %d", applied2, applied)
	}
}
