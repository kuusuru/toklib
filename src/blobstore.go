package main

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

// BlobMeta describes one cached media blob. ContentType is the upstream media type.
type BlobMeta struct {
	Key         string    `json:"key"`
	Size        int64     `json:"size"`
	ContentType string    `json:"content_type"`
	LastUsed    time.Time `json:"last_used"`
}

// BlobWriter streams one blob to a temporary location. Commit atomically publishes it;
// Abort discards it. Size is the bytes written so far.
type BlobWriter interface {
	io.Writer
	Size() int64
	Commit(contentType string) error
	Abort()
}

// ReadableBlobWriter is an optional capability: while a fill is still running, other requests
// can open an independent read handle on the bytes already written. The handle stays valid after
// the fill commits or aborts, so a racing reader never sees "file already closed".
type ReadableBlobWriter interface {
	BlobWriter
	OpenReader() (io.ReadSeekCloser, error)
}

// BlobStore is the pluggable storage boundary. LocalDiskStore is the only implementation used
// now; a future S3-compatible store can implement the same interface without changing callers.
type BlobStore interface {
	Open(key string) (io.ReadSeekCloser, BlobMeta, bool, error)
	Stat(key string) (BlobMeta, bool, error)
	Create(key string) (BlobWriter, error)
	Touch(key string)
	Remove(key string) error
	List() ([]BlobMeta, error)
	TotalBytes() int64
	Stats() BlobStoreStats
	Close() error
}

type BlobStoreStats struct {
	Entries       int   `json:"entries"`
	TotalBytes    int64 `json:"total_bytes"`
	CapacityBytes int64 `json:"capacity_bytes"`
	Evictions     int64 `json:"evictions"`
}

var (
	errBlobClosed   = errors.New("blob store is closed")
	errBlobTooLarge = errors.New("blob is larger than the cache capacity")
	errBlobBadKey   = errors.New("blob key is empty")
	errFillNotRead  = errors.New("this blob store cannot serve a running fill")
)

type localEntry struct {
	size        int64
	contentType string
	lastUsed    time.Time
}

// LocalDiskStore is a bounded LRU cache of media blobs in one directory. Files survive restarts;
// the index is rebuilt from the files (meta sidecar + mtime) on open. Only committed blobs are
// visible: fills write to .tmp-* files and rename atomically on success.
type LocalDiskStore struct {
	dir string
	cap int64

	mu        sync.Mutex
	entries   map[string]*localEntry
	pins      map[string]int
	total     int64
	evictions int64
	closed    bool
	// minFree is the free-space floor on the cache volume: eviction keeps at least this
	// much free, so the cache can never be the reason the disk is full.
	minFree int64
}

func NewLocalDiskStore(dir string, capacity int64) (*LocalDiskStore, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil, errors.New("media cache directory is empty")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	s := &LocalDiskStore{dir: dir, cap: capacity, entries: map[string]*localEntry{}, pins: map[string]int{}}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func blobFileName(key string) string { return hex.EncodeToString([]byte(key)) + ".bin" }

func blobKeyFromFileName(name string) (string, bool) {
	if !strings.HasSuffix(name, ".bin") {
		return "", false
	}
	raw, err := hex.DecodeString(strings.TrimSuffix(name, ".bin"))
	if err != nil || len(raw) == 0 {
		return "", false
	}
	return string(raw), true
}

func (s *LocalDiskStore) blobPath(key string) string { return filepath.Join(s.dir, blobFileName(key)) }
func (s *LocalDiskStore) metaPath(key string) string {
	return filepath.Join(s.dir, blobFileName(key)+".meta")
}

// load rebuilds the LRU index and removes stale temp files and orphan metadata. A crash during a
// fill can only leave .tmp-* files (the final blob appears by rename), so this is the complete
// partial-write cleanup.
func (s *LocalDiskStore) load() error {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() {
			continue
		}
		if strings.HasPrefix(name, ".tmp-") {
			_ = os.Remove(filepath.Join(s.dir, name))
			continue
		}
		if strings.HasSuffix(name, ".meta") {
			base := strings.TrimSuffix(name, ".meta")
			if _, err := os.Stat(filepath.Join(s.dir, base)); errors.Is(err, os.ErrNotExist) {
				_ = os.Remove(filepath.Join(s.dir, name))
			}
			continue
		}
		key, ok := blobKeyFromFileName(name)
		if !ok {
			continue
		}
		info, err := e.Info()
		if err != nil || info.Size() <= 0 {
			_ = os.Remove(filepath.Join(s.dir, name))
			continue
		}
		meta := BlobMeta{Key: key, Size: info.Size(), ContentType: "video/mp4", LastUsed: info.ModTime()}
		if b, err := os.ReadFile(s.metaPath(key)); err == nil {
			var saved BlobMeta
			if json.Unmarshal(b, &saved) == nil {
				if saved.ContentType != "" {
					meta.ContentType = saved.ContentType
				}
				if saved.LastUsed.After(meta.LastUsed) {
					meta.LastUsed = saved.LastUsed
				}
			}
		}
		s.entries[key] = &localEntry{size: info.Size(), contentType: meta.ContentType, lastUsed: meta.LastUsed}
		s.total += info.Size()
	}
	s.mu.Lock()
	s.evictLocked("")
	s.mu.Unlock()
	return nil
}

// Open returns a random-access reader for a committed blob and records the LRU touch.
func (s *LocalDiskStore) Open(key string) (io.ReadSeekCloser, BlobMeta, bool, error) {
	s.mu.Lock()
	e, ok := s.entries[key]
	if !ok || s.closed {
		s.mu.Unlock()
		return nil, BlobMeta{}, false, nil
	}
	e.lastUsed = time.Now()
	meta := BlobMeta{Key: key, Size: e.size, ContentType: e.contentType, LastUsed: e.lastUsed}
	// Pin before releasing the lock: eviction skips pinned keys, so the file cannot be
	// unlinked between this lookup and the open below, or while the response streams.
	s.pins[key]++
	s.mu.Unlock()
	unpin := func() {
		s.mu.Lock()
		if s.pins[key] <= 1 {
			delete(s.pins, key)
		} else {
			s.pins[key]--
		}
		s.mu.Unlock()
	}
	f, err := os.Open(s.blobPath(key))
	if err != nil {
		unpin()
		if errors.Is(err, os.ErrNotExist) {
			s.mu.Lock()
			if cur := s.entries[key]; cur != nil {
				delete(s.entries, key)
				s.total -= cur.size
			}
			s.mu.Unlock()
			return nil, BlobMeta{}, false, nil
		}
		return nil, BlobMeta{}, false, err
	}
	// mtime persists the LRU order across restarts; best effort only.
	_ = os.Chtimes(s.blobPath(key), meta.LastUsed, meta.LastUsed)
	return &pinnedBlob{ReadSeekCloser: f, unpin: unpin}, meta, true, nil
}

// SetMinFreeBytes sets the free-space floor kept on the cache volume. Called once at
// startup with TOKLIB_MEDIA_CACHE_MIN_FREE_BYTES.
func (s *LocalDiskStore) SetMinFreeBytes(n int64) {
	if n < 0 {
		n = 0
	}
	s.mu.Lock()
	s.minFree = n
	s.mu.Unlock()
}

// freeBytes is the free space available to this process on the cache volume.
func (s *LocalDiskStore) freeBytes() (int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(s.dir, &st); err != nil {
		return 0, err
	}
	return int64(st.Bavail) * int64(st.Bsize), nil
}

func (s *LocalDiskStore) Stat(key string) (BlobMeta, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[key]
	if !ok {
		return BlobMeta{}, false, nil
	}
	return BlobMeta{Key: key, Size: e.size, ContentType: e.contentType, LastUsed: e.lastUsed}, true, nil
}

func (s *LocalDiskStore) Touch(key string) {
	s.mu.Lock()
	if e := s.entries[key]; e != nil {
		e.lastUsed = time.Now()
	}
	s.mu.Unlock()
}

func (s *LocalDiskStore) Create(key string) (BlobWriter, error) {
	if strings.TrimSpace(key) == "" {
		return nil, errBlobBadKey
	}
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return nil, errBlobClosed
	}
	f, err := os.CreateTemp(s.dir, ".tmp-blob-*")
	if err != nil {
		return nil, err
	}
	return &localWriter{store: s, key: key, f: f, tmp: f.Name()}, nil
}

// commit publishes one finished temp file. It rejects blobs larger than the whole cache, updates
// the LRU index and evicts the oldest other entries until the capacity holds.
func (s *LocalDiskStore) commit(key, tmp string, size int64, contentType string) error {
	if size <= 0 {
		_ = os.Remove(tmp)
		return errors.New("empty blob")
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = os.Remove(tmp)
		return errBlobClosed
	}
	if s.cap > 0 && size > s.cap {
		s.mu.Unlock()
		_ = os.Remove(tmp)
		return errBlobTooLarge
	}
	s.mu.Unlock()

	if contentType == "" {
		contentType = "video/mp4"
	}
	metaBytes, _ := json.Marshal(BlobMeta{Key: key, Size: size, ContentType: contentType, LastUsed: time.Now()})
	metaTmp, err := os.CreateTemp(s.dir, ".tmp-meta-*")
	if err == nil {
		_, werr := metaTmp.Write(metaBytes)
		if werr == nil {
			werr = metaTmp.Sync()
		}
		cerr := metaTmp.Close()
		if werr != nil || cerr != nil {
			_ = os.Remove(metaTmp.Name())
			metaTmp = nil
		}
	} else {
		metaTmp = nil
	}
	if err := os.Rename(tmp, s.blobPath(key)); err != nil {
		_ = os.Remove(tmp)
		if metaTmp != nil {
			_ = os.Remove(metaTmp.Name())
		}
		return err
	}
	// The rename is only durable once the directory itself is synced: a crash right
	// after this would otherwise lose a blob the index already counted.
	if d, derr := os.Open(s.dir); derr == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	if metaTmp != nil {
		if err := os.Rename(metaTmp.Name(), s.metaPath(key)); err != nil {
			_ = os.Remove(metaTmp.Name())
		}
	}

	s.mu.Lock()
	if old := s.entries[key]; old != nil {
		s.total -= old.size
	}
	s.entries[key] = &localEntry{size: size, contentType: contentType, lastUsed: time.Now()}
	s.total += size
	s.evictLocked(key)
	s.mu.Unlock()
	return nil
}

func (s *LocalDiskStore) evictLocked(keep string) {
	for s.cap > 0 && s.total > s.cap {
		if !s.evictOldestLocked(keep) {
			return
		}
	}
	// Free-space floor: keep the volume usable even when the cache is under its cap.
	if s.minFree <= 0 {
		return
	}
	for {
		free, err := s.freeBytes()
		if err != nil || free >= s.minFree {
			return
		}
		if !s.evictOldestLocked(keep) {
			return
		}
	}
}

// evictOldestLocked removes the least recently used unpinned entry. Pinned entries are
// being served right now and must never be unlinked under an open descriptor.
func (s *LocalDiskStore) evictOldestLocked(keep string) bool {
	var oldestKey string
	var oldest time.Time
	for k, e := range s.entries {
		if k == keep || s.pins[k] > 0 {
			continue
		}
		if oldestKey == "" || e.lastUsed.Before(oldest) {
			oldestKey, oldest = k, e.lastUsed
		}
	}
	if oldestKey == "" {
		return false
	}
	e := s.entries[oldestKey]
	delete(s.entries, oldestKey)
	s.total -= e.size
	s.evictions++
	_ = os.Remove(s.blobPath(oldestKey))
	_ = os.Remove(s.metaPath(oldestKey))
	log.Printf("media cache evicted %s (%d bytes)", oldestKey, e.size)
	return true
}

// pinnedBlob is an open blob that eviction must not unlink until it is closed.
type pinnedBlob struct {
	io.ReadSeekCloser
	unpin func()
	once  sync.Once
}

func (p *pinnedBlob) Close() error {
	err := p.ReadSeekCloser.Close()
	p.once.Do(p.unpin)
	return err
}

func (s *LocalDiskStore) Remove(key string) error {
	s.mu.Lock()
	e := s.entries[key]
	if e != nil {
		delete(s.entries, key)
		s.total -= e.size
	}
	s.mu.Unlock()
	err1 := os.Remove(s.blobPath(key))
	err2 := os.Remove(s.metaPath(key))
	if err1 != nil && !errors.Is(err1, os.ErrNotExist) {
		return err1
	}
	if err2 != nil && !errors.Is(err2, os.ErrNotExist) {
		return err2
	}
	return nil
}

func (s *LocalDiskStore) List() ([]BlobMeta, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]BlobMeta, 0, len(s.entries))
	for k, e := range s.entries {
		out = append(out, BlobMeta{Key: k, Size: e.size, ContentType: e.contentType, LastUsed: e.lastUsed})
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].LastUsed.Equal(out[j].LastUsed) {
			return out[i].LastUsed.Before(out[j].LastUsed)
		}
		return out[i].Key < out[j].Key
	})
	return out, nil
}

func (s *LocalDiskStore) TotalBytes() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.total
}

func (s *LocalDiskStore) Stats() BlobStoreStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return BlobStoreStats{Entries: len(s.entries), TotalBytes: s.total, CapacityBytes: s.cap, Evictions: s.evictions}
}

func (s *LocalDiskStore) Close() error {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	return nil
}

type localWriter struct {
	store *LocalDiskStore
	key   string
	f     *os.File
	tmp   string
	size  int64
	done  bool
}

func (w *localWriter) Write(p []byte) (int, error) {
	if w.done || w.f == nil {
		return 0, errors.New("blob writer is closed")
	}
	n, err := w.f.Write(p)
	w.size += int64(n)
	return n, err
}

// OpenReader opens a second read-only descriptor on the temp file. It remains readable after the
// writer closes, commits (rename) or aborts (unlink) because Unix keeps the inode alive.
func (w *localWriter) OpenReader() (io.ReadSeekCloser, error) { return os.Open(w.tmp) }

func (w *localWriter) Size() int64 { return w.size }

func (w *localWriter) Commit(contentType string) error {
	if w.done {
		return errors.New("blob writer already finished")
	}
	w.done = true
	if err := w.f.Sync(); err != nil {
		_ = w.f.Close()
		_ = os.Remove(w.tmp)
		return err
	}
	if err := w.f.Close(); err != nil {
		_ = os.Remove(w.tmp)
		return err
	}
	return w.store.commit(w.key, w.tmp, w.size, contentType)
}

func (w *localWriter) Abort() {
	if w.done {
		return
	}
	w.done = true
	_ = w.f.Close()
	_ = os.Remove(w.tmp)
}
