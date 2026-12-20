package main

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

// imageCache is a sharded disk cache for poster/avatar bytes under
// <mediaCacheDir>/images. Files are addressed by sha256 of the media key, so a
// cache hit never needs the (expiring) upstream URL. Writes are atomic and
// concurrent misses for one key collapse into a single upstream fetch.
type imageCache struct {
	dir string
	max int64

	mu       sync.Mutex
	inFlight map[string]chan struct{}
}

const imageCacheDefaultMax int64 = 512 << 20

func newImageCache(dir string, max int64) *imageCache {
	if max == 0 {
		max = imageCacheDefaultMax
	}
	return &imageCache{dir: dir, max: max, inFlight: map[string]chan struct{}{}}
}

func (c *imageCache) path(key string) string {
	sum := sha256.Sum256([]byte(key))
	hexSum := hex.EncodeToString(sum[:])
	return filepath.Join(c.dir, hexSum[:2], hexSum+".img")
}

// get returns cached bytes, or nil on a miss.
func (c *imageCache) get(key string) []byte {
	b, err := os.ReadFile(c.path(key))
	if err != nil || len(b) == 0 {
		return nil
	}
	return b
}

func (c *imageCache) put(key string, b []byte) error {
	if len(b) == 0 {
		return nil
	}
	p := c.path(key)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, p); err != nil {
		os.Remove(tmpName)
		return err
	}
	c.evict()
	return nil
}

// begin joins the singleflight for key: the first caller leads and reports done,
// later callers wait on the returned channel.
func (c *imageCache) begin(key string) (chan struct{}, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ch, ok := c.inFlight[key]; ok {
		return ch, false
	}
	ch := make(chan struct{})
	c.inFlight[key] = ch
	return ch, true
}

func (c *imageCache) end(key string, ch chan struct{}) {
	c.mu.Lock()
	delete(c.inFlight, key)
	c.mu.Unlock()
	close(ch)
}

// evict removes oldest (by mtime) files until the total fits the cap.
func (c *imageCache) evict() {
	if c.max < 0 {
		return // permanent store: never evict
	}
	var total int64
	type ent struct {
		path string
		mod  int64
		size int64
	}
	var entries []ent
	_ = filepath.WalkDir(c.dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, ierr := d.Info(); ierr == nil {
			entries = append(entries, ent{path, info.ModTime().UnixNano(), info.Size()})
			total += info.Size()
		}
		return nil
	})
	if total <= c.max {
		return
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].mod < entries[j].mod })
	for _, e := range entries {
		if total <= c.max {
			break
		}
		if err := os.Remove(e.path); err == nil {
			total -= e.size
		}
	}
}

// readAllImage reads at most max+1 bytes so oversized bodies can be rejected.
func readAllImage(respBody io.Reader, max int64) ([]byte, error) {
	return io.ReadAll(io.LimitReader(respBody, max+1))
}
