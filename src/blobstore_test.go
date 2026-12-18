package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func writeTestBlob(t *testing.T, s BlobStore, key string, data []byte) {
	t.Helper()
	w, err := s.Create(key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Commit("video/mp4"); err != nil {
		t.Fatal(err)
	}
}

func readTestBlob(t *testing.T, s BlobStore, key string) ([]byte, BlobMeta, bool) {
	t.Helper()
	f, meta, ok, err := s.Open(key)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		return nil, meta, false
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	return b, meta, true
}

func TestLocalDiskStorePersistsAcrossRestartAndCleansPartials(t *testing.T) {
	dir := t.TempDir()
	s1, err := NewLocalDiskStore(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte("persisted media bytes for restart")
	writeTestBlob(t, s1, "v:7800000000000000001", payload)
	if err := s1.Close(); err != nil {
		t.Fatal(err)
	}

	// A crash during a fill can leave temp files and orphan metadata; load must clean them.
	if err := os.WriteFile(filepath.Join(dir, ".tmp-blob-crashed"), []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "deadbeef.meta"), []byte(`{"key":"v:dead"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	s2, err := NewLocalDiskStore(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if _, err := os.Stat(filepath.Join(dir, ".tmp-blob-crashed")); !os.IsNotExist(err) {
		t.Fatalf("stale temp file was not removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "deadbeef.meta")); !os.IsNotExist(err) {
		t.Fatalf("orphan metadata was not removed: %v", err)
	}
	got, meta, ok := readTestBlob(t, s2, "v:7800000000000000001")
	if !ok || !bytes.Equal(got, payload) || meta.Size != int64(len(payload)) || meta.ContentType != "video/mp4" {
		t.Fatalf("restart read = ok:%v meta:%+v body:%q", ok, meta, got)
	}
	stats := s2.Stats()
	if stats.Entries != 1 || stats.TotalBytes != int64(len(payload)) || stats.CapacityBytes != 1<<20 {
		t.Fatalf("restart stats = %+v", stats)
	}
}

func TestLocalDiskStoreLRUEvictionAtCapacity(t *testing.T) {
	dir := t.TempDir()
	s, err := NewLocalDiskStore(dir, 500)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	payload := bytes.Repeat([]byte("x"), 200)
	writeTestBlob(t, s, "v:1", payload)
	writeTestBlob(t, s, "v:2", payload)
	writeTestBlob(t, s, "v:3", payload)
	if _, _, ok := readTestBlob(t, s, "v:1"); ok {
		t.Fatal("oldest blob was not evicted at capacity")
	}
	if _, _, ok := readTestBlob(t, s, "v:2"); !ok {
		t.Fatal("middle blob missing after first eviction")
	}
	if _, _, ok := readTestBlob(t, s, "v:3"); !ok {
		t.Fatal("newest blob missing after first eviction")
	}
	// Touching v:2 makes it more recent than v:3, so v:4 evicts v:3.
	if _, _, ok := readTestBlob(t, s, "v:2"); !ok {
		t.Fatal("v:2 missing before touch test")
	}
	writeTestBlob(t, s, "v:4", payload)
	if _, _, ok := readTestBlob(t, s, "v:2"); !ok {
		t.Fatal("recently touched blob was evicted instead of the LRU one")
	}
	if _, _, ok := readTestBlob(t, s, "v:3"); ok {
		t.Fatal("LRU blob v:3 was not evicted")
	}
	if _, _, ok := readTestBlob(t, s, "v:4"); !ok {
		t.Fatal("newly written blob missing")
	}
	stats := s.Stats()
	if stats.Entries != 2 || stats.TotalBytes != 400 || stats.Evictions != 2 {
		t.Fatalf("LRU stats = %+v", stats)
	}
	list, err := s.List()
	if err != nil || len(list) != 2 || list[0].Key != "v:2" || list[1].Key != "v:4" {
		t.Fatalf("LRU order = %+v err=%v", list, err)
	}

	// A blob larger than the whole capacity is refused, not silently unbounded.
	w, err := s.Create("v:9")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write(bytes.Repeat([]byte("y"), 600))
	if err := w.Commit("video/mp4"); err == nil {
		t.Fatal("oversized blob was committed")
	}
	if _, _, ok := readTestBlob(t, s, "v:9"); ok {
		t.Fatal("oversized blob is visible")
	}
}

func TestLocalDiskStoreRemoveAndPurgeList(t *testing.T) {
	s, err := NewLocalDiskStore(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	writeTestBlob(t, s, "v:10", []byte("aaaa"))
	writeTestBlob(t, s, "v:11", []byte("bbbb"))
	if err := s.Remove("v:10"); err != nil {
		t.Fatal(err)
	}
	list, err := s.List()
	if err != nil || len(list) != 1 || list[0].Key != "v:11" || s.TotalBytes() != 4 {
		t.Fatalf("after remove list=%+v total=%d err=%v", list, s.TotalBytes(), err)
	}
}

func TestEnvBytesParsesCacheCap(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want int64
	}{
		{"", 99},
		{"1536", 1536},
		{"2K", 2048},
		{"3M", 3 << 20},
		{"2G", 2 << 30},
		{"1T", 1 << 40},
		{"bogus", 99},
		{"-5", 99},
	} {
		t.Setenv("TOKLIB_TEST_BYTES", tc.raw)
		if got := envBytes("TOKLIB_TEST_BYTES", 99); got != tc.want {
			t.Fatalf("envBytes(%q) = %d, want %d", tc.raw, got, tc.want)
		}
	}
}
