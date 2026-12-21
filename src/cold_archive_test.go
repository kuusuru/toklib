package main

import (
	"context"
	"testing"
	"time"
)

// TestColdArchiveSweepsWholeCatalogAndResumes proves the archive sweep is catalog-wide,
// writes a permanent per-episode ledger, and does no work on a second pass.
func TestColdArchiveSweepsWholeCatalogAndResumes(t *testing.T) {
	env, fake := coldTestEnv(t, nil)
	if env.svc.coldPre == nil {
		t.Fatal("cold prefetcher not wired despite an enabled cold tier")
	}
	if err := env.svc.SyncCatalog(context.Background(), false); err != nil {
		t.Fatalf("catalog sync: %v", err)
	}
	var dramas int
	if err := env.svc.st.db.QueryRow(`SELECT COUNT(*) FROM drama_catalog`).Scan(&dramas); err != nil {
		t.Fatal(err)
	}
	if dramas == 0 {
		t.Fatal("test catalog is empty")
	}

	arch := newColdArchive(env.svc.st, env.svc.coldPre, time.Second)
	defer arch.close()

	// One sweep per catalog drama: the sweep visits each one once, oldest first.
	for i := 0; i < dramas; i++ {
		picked, err := arch.sweepOnce()
		if err != nil {
			t.Fatalf("sweep %d: %v", i, err)
		}
		if !picked {
			t.Fatalf("sweep %d picked nothing with %d dramas in the catalog", i, dramas)
		}
	}
	if got := arch.Stats(); got != int64(dramas) {
		t.Fatalf("swept=%d, want %d", got, dramas)
	}
	if fakeObjectCount(fake) == 0 {
		t.Fatal("sweep uploaded nothing")
	}

	// The ledger maps every archived episode back to its drama and a terminal status.
	rows, err := env.svc.st.db.Query(`SELECT drama_id,status,COUNT(*) FROM cold_archive GROUP BY drama_id,status`)
	if err != nil {
		t.Fatal(err)
	}
	ledgerDramas := map[string]bool{}
	uploaded := 0
	for rows.Next() {
		var dramaID, status string
		var n int
		if err := rows.Scan(&dramaID, &status, &n); err != nil {
			t.Fatal(err)
		}
		ledgerDramas[dramaID] = true
		if status == archiveDone {
			uploaded += n
		}
		if status == archivePending {
			t.Fatalf("drama %s still has %d pending episodes after its sweep", dramaID, n)
		}
	}
	rows.Close()
	if len(ledgerDramas) == 0 {
		t.Fatal("ledger recorded no drama")
	}
	for id := range ledgerDramas {
		var n int
		if err := env.svc.st.db.QueryRow(`SELECT COUNT(*) FROM drama_catalog WHERE id=?`, id).Scan(&n); err != nil || n != 1 {
			t.Fatalf("ledger drama %s is not in the catalog (n=%d err=%v)", id, n, err)
		}
	}
	var visited int
	if err := env.svc.st.db.QueryRow(`SELECT COUNT(*) FROM cold_archive_drama`).Scan(&visited); err != nil {
		t.Fatal(err)
	}
	if visited != dramas {
		t.Fatalf("swept %d dramas, want the whole catalog of %d", visited, dramas)
	}
	if uploaded == 0 {
		t.Fatal("ledger recorded no uploaded episode")
	}

	// Second pass on the same ledger: nothing is re-enqueued, nothing is re-uploaded.
	before := fakeObjectCount(fake)
	p2 := newDramaColdPrefetch(env.svc, env.svc.coldPre.cold, 2, 256)
	defer p2.close()
	arch2 := newColdArchive(env.svc.st, p2, time.Second)
	defer arch2.close()
	for i := 0; i < dramas; i++ {
		if _, err := arch2.sweepOnce(); err != nil {
			t.Fatalf("second pass sweep %d: %v", i, err)
		}
	}
	if st := p2.Stats(); st.Enqueued != 0 {
		t.Fatalf("second pass enqueued %d episodes, want 0 (ledger must skip finished ones)", st.Enqueued)
	}
	if after := fakeObjectCount(fake); after != before {
		t.Fatalf("second pass added %d objects", after-before)
	}
}
