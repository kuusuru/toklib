package main

import (
	"encoding/json"
	"testing"
	"time"
)

// TestMetadataSnapshotOutlivesCache proves the durability rule: upstream metadata kept in
// the TTL cache is also written to the permanent snapshot, and rebuildable state is not.
func TestMetadataSnapshotOutlivesCache(t *testing.T) {
	st, err := OpenStore(t.TempDir() + "/snap.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	v := Video{ID: "7716808931527511314", Caption: "Episode 7", DramaID: "7715233405928641556"}
	if err := st.CachePut("video:"+v.ID, v, time.Millisecond); err != nil {
		t.Fatal(err)
	}
	// Time passes: the cache row is expired, the snapshot must not be.
	if _, err := st.db.Exec(`UPDATE cache SET expires_at=0`); err != nil {
		t.Fatal(err)
	}
	if err := st.CachePut("feed:v2", map[string]int{"items": 1}, time.Hour); err != nil {
		t.Fatal(err)
	}

	raw, at, ok, err := st.SnapshotGet("video:" + v.ID)
	if err != nil || !ok {
		t.Fatalf("snapshot missing: ok=%v err=%v", ok, err)
	}
	var got Video
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Caption != "Episode 7" || got.DramaID != v.DramaID {
		t.Fatalf("snapshot payload=%+v", got)
	}
	if at.IsZero() {
		t.Fatal("snapshot has no timestamp")
	}
	if _, _, ok, _ := st.SnapshotGet("feed:v2"); ok {
		t.Fatal("rebuildable feed state must not be snapshotted")
	}

	// The same payload again is stored once, so a re-resolve does not grow the DB.
	if err := st.SnapshotPut("video:"+v.ID, raw, time.Now()); err != nil {
		t.Fatal(err)
	}
	keys, versions, bytes, err := st.SnapshotStats()
	if err != nil {
		t.Fatal(err)
	}
	if keys != 1 || versions != 1 || bytes == 0 {
		t.Fatalf("keys=%d versions=%d bytes=%d, want 1/1/>0", keys, versions, bytes)
	}
}
