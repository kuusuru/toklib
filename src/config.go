package main

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Addr                   string
	DataDir                string
	UpstreamProxy          string
	YtDlpPath              string
	MetadataTTL            time.Duration
	UpstreamMinInterval    time.Duration
	MaxUpstreamConcurrency int
	MaxBodyBytes           int64
	RequestTimeout         time.Duration
	CollectorPath          string
	CollectorNode          string
	ChromePath             string
	ProfileDir             string
	NoSandbox              bool
	CollectTimeout         time.Duration
	FeedTTL                time.Duration
	FeedBufferItems        int
	FeedWarm               bool
	MaxFeedItems           int
	CollectorWorkers       int
	MediaDirect            bool
	PageDirect             bool
	ProfilePages           int
	PrefetchEntries        int
	PrefetchBytes          int64
	CollectorWorker        bool
	CatalogFullAsync       bool
	MediaCache             bool
	MediaCacheDir          string
	MediaCacheBytes        int64
	MediaCacheFills        int
	MediaCacheFillTimeout  time.Duration
	MediaCacheMinFree      int64
	ColdReads              int
	ColdHeadTimeout        time.Duration
	ColdReadIdleTimeout    time.Duration
	ColdGetTimeout         time.Duration
	ColdPrefetchWorkers    int
	ColdPrefetchQueue      int
	ColdArchive            bool
	ColdArchivePause       time.Duration
	HQGate                 bool
	HQScanInterval         time.Duration
	HQProbeEpisodes        int
	HQMinHeight            int
	HQMinBitrate           int64
	HQScrub                bool
	S3Endpoint             string
	S3Bucket               string
	S3Region               string
	S3Prefix               string
	S3AccessKeyFile        string
	S3SecretKeyFile        string
	TranslateKeys          []string
	TranslateModel         string
	TranslateInterval      time.Duration
	TranslateBatch         int
	TranslateTimeout       time.Duration
}

// TranslateKeyCount reports how many Gemini keys are configured (count only, never values).
func (c *Config) TranslateKeyCount() int {
	if c == nil {
		return 0
	}
	return len(c.TranslateKeys)
}

// LoginReady reports whether a persistent browser profile and warm worker are configured.
func (c *Config) LoginReady() bool {
	return c.ProfileDir != "" && c.CollectorReady() && c.CollectorWorker
}

func (c *Config) LoginStatePath() string { return filepath.Join(c.DataDir, "login-state.json") }

// CollectorReady reports whether the bundled browser collector is present on disk.
func (c *Config) CollectorReady() bool {
	if c.CollectorPath == "" {
		return false
	}
	st, err := os.Stat(c.CollectorPath)
	return err == nil && !st.IsDir()
}

func env(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func envNum(k string, def int) int {
	if n, err := strconv.Atoi(env(k, "")); err == nil {
		return n
	}
	return def
}

func envDur(k string, def time.Duration) time.Duration {
	if d, err := time.ParseDuration(env(k, "")); err == nil {
		return d
	}
	return def
}

// envBytes accepts a plain byte count or a K/M/G/T suffix (binary units), for cache caps.
func envBytes(k string, def int64) int64 {
	raw := strings.TrimSpace(os.Getenv(k))
	if raw == "" {
		return def
	}
	mult := int64(1)
	switch raw[len(raw)-1] {
	case 'k', 'K':
		mult, raw = 1<<10, raw[:len(raw)-1]
	case 'm', 'M':
		mult, raw = 1<<20, raw[:len(raw)-1]
	case 'g', 'G':
		mult, raw = 1<<30, raw[:len(raw)-1]
	case 't', 'T':
		mult, raw = 1<<40, raw[:len(raw)-1]
	}
	n, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || n < 0 {
		return def
	}
	return n * mult
}

func LoadConfig() (*Config, error) {
	c := &Config{
		Addr:                   env("TOKLIB_ADDR", "127.0.0.1:8787"),
		DataDir:                env("TOKLIB_DATA_DIR", "./data"),
		UpstreamProxy:          env("UPSTREAM_PROXY", ""),
		YtDlpPath:              env("YTDLP_PATH", "yt-dlp"),
		MetadataTTL:            envDur("TOKLIB_METADATA_TTL", 10*time.Minute),
		UpstreamMinInterval:    envDur("TOKLIB_UPSTREAM_MIN_INTERVAL", 180*time.Millisecond),
		MaxUpstreamConcurrency: envNum("TOKLIB_UPSTREAM_CONCURRENCY", 2),
		MaxBodyBytes:           int64(envNum("TOKLIB_MAX_BODY_BYTES", 8<<20)),
		RequestTimeout:         envDur("TOKLIB_REQUEST_TIMEOUT", 25*time.Second),
		CollectorPath:          env("TOKLIB_COLLECTOR", "collector/collect.js"),
		CollectorNode:          env("TOKLIB_NODE", "node"),
		ChromePath:             env("TOKLIB_CHROME", ""),
		NoSandbox:              env("TOKLIB_NO_SANDBOX", "") == "1",
		CollectTimeout:         envDur("TOKLIB_COLLECT_TIMEOUT", 75*time.Second),
		FeedTTL:                envDur("TOKLIB_FEED_TTL", 3*time.Minute),
		FeedBufferItems:        envNum("TOKLIB_FEED_BUFFER_ITEMS", 50),
		FeedWarm:               env("TOKLIB_FEED_WARM", "") == "1",
		MaxFeedItems:           envNum("TOKLIB_FEED_MAX_ITEMS", 30),
		CollectorWorkers:       envNum("TOKLIB_COLLECTOR_WORKERS", 3),
		MediaDirect:            env("TOKLIB_MEDIA_DIRECT", "1") != "0",
		PageDirect:             env("TOKLIB_PAGE_DIRECT", "1") != "0",
		ProfilePages:           envNum("TOKLIB_PROFILE_PAGES", 3),
		PrefetchEntries:        envNum("TOKLIB_PREBUF_ENTRIES", 4),
		PrefetchBytes:          int64(envNum("TOKLIB_PREBUF_BYTES", 1048576)),
		CollectorWorker:        env("TOKLIB_COLLECTOR_WORKER", "1") != "0",
		CatalogFullAsync:       env("TOKLIB_CATALOG_FULL_ASYNC", "1") != "0",
		MediaCache:             env("TOKLIB_MEDIA_CACHE", "1") != "0",
		MediaCacheDir:          env("TOKLIB_MEDIA_CACHE_DIR", "/var/lib/toklib/media-cache"),
		MediaCacheBytes:        envBytes("TOKLIB_MEDIA_CACHE_BYTES", 20<<30),
		MediaCacheFills:        envNum("TOKLIB_MEDIA_CACHE_FILLS", 4),
		MediaCacheFillTimeout:  envDur("TOKLIB_MEDIA_CACHE_FILL_TIMEOUT", 10*time.Minute),
		MediaCacheMinFree:      envBytes("TOKLIB_MEDIA_CACHE_MIN_FREE_BYTES", 10<<30),
		ColdReads:              envNum("TOKLIB_COLD_READS", 3),
		ColdHeadTimeout:        envDur("TOKLIB_COLD_HEAD_TIMEOUT", 2*time.Second),
		ColdReadIdleTimeout:    envDur("TOKLIB_COLD_READ_IDLE_TIMEOUT", 30*time.Second),
		ColdGetTimeout:         envDur("TOKLIB_COLD_GET_TIMEOUT", 180*time.Second),
		ColdPrefetchWorkers:    envNum("TOKLIB_COLD_PREFETCH_WORKERS", 2),
		ColdPrefetchQueue:      envNum("TOKLIB_COLD_PREFETCH_QUEUE", 256),
		ColdArchive:            env("TOKLIB_COLD_ARCHIVE", "0") == "1",
		ColdArchivePause:       envDur("TOKLIB_COLD_ARCHIVE_PAUSE", 30*time.Second),
		HQGate:                 env("TOKLIB_HQ_GATE", "1") != "0",
		HQScanInterval:         envDur("TOKLIB_HQ_SCAN_INTERVAL", time.Minute),
		HQProbeEpisodes:        envNum("TOKLIB_HQ_PROBE_EPISODES", hqSampleEpisodes),
		HQMinHeight:            envNum("TOKLIB_HQ_MIN_HEIGHT", hqMinHeight),
		HQMinBitrate:           int64(envNum("TOKLIB_HQ_MIN_BITRATE", int(hqMinBitrate))),
		HQScrub:                env("TOKLIB_HQ_SCRUB", "1") != "0",
		S3Endpoint:             env("TOKLIB_TG_S3_ENDPOINT", ""),
		S3Bucket:               env("TOKLIB_TG_S3_BUCKET", ""),
		S3Region:               env("TOKLIB_TG_S3_REGION", "us-east-1"),
		S3Prefix:               env("TOKLIB_TG_S3_PREFIX", "toklib/"),
		S3AccessKeyFile:        env("TOKLIB_TG_S3_ACCESS_KEY_FILE", ""),
		S3SecretKeyFile:        env("TOKLIB_TG_S3_SECRET_KEY_FILE", ""),
		TranslateModel:         env("TOKLIB_TRANSLATE_MODEL", "gemini-3.5-flash-lite"),
		TranslateInterval:      envDur("TOKLIB_TRANSLATE_INTERVAL", 30*time.Second),
		TranslateBatch:         envNum("TOKLIB_TRANSLATE_BATCH", 5),
		TranslateTimeout:       envDur("TOKLIB_TRANSLATE_TIMEOUT", 45*time.Second),
	}
	for _, part := range strings.Split(os.Getenv("TOKLIB_TRANSLATE_GEMINI_KEYS"), ",") {
		if key := strings.TrimSpace(part); key != "" {
			c.TranslateKeys = append(c.TranslateKeys, key)
		}
	}
	if c.TranslateInterval < 5*time.Second {
		c.TranslateInterval = 5 * time.Second
	}
	if c.TranslateInterval > 10*time.Minute {
		c.TranslateInterval = 10 * time.Minute
	}
	if c.TranslateBatch < 1 {
		c.TranslateBatch = 1
	}
	if c.TranslateBatch > 20 {
		c.TranslateBatch = 20
	}
	if c.TranslateTimeout <= 0 {
		c.TranslateTimeout = 45 * time.Second
	}
	if c.TranslateTimeout > 5*time.Minute {
		c.TranslateTimeout = 5 * time.Minute
	}
	c.ProfileDir = env("TOKLIB_PROFILE_DIR", "")
	if abs, err := filepath.Abs(c.CollectorPath); err == nil {
		c.CollectorPath = abs
	}
	c.MaxFeedItems = min(max(c.MaxFeedItems, 6), 50)
	c.FeedBufferItems = min(max(c.FeedBufferItems, 10), 80)
	c.CollectorWorkers = min(max(c.CollectorWorkers, 1), 4)
	c.ProfilePages = min(max(c.ProfilePages, 1), 8)
	c.PrefetchEntries = min(max(c.PrefetchEntries, 1), 8)
	c.PrefetchBytes = min(max(c.PrefetchBytes, 131072), 2<<20)
	c.MaxUpstreamConcurrency = min(max(c.MaxUpstreamConcurrency, 1), 2)
	if c.UpstreamProxy != "" {
		if u, err := url.Parse(c.UpstreamProxy); err != nil || u.Host == "" {
			return nil, fmt.Errorf("UPSTREAM_PROXY is not a valid proxy URL")
		} else if s := strings.ToLower(u.Scheme); s != "http" && s != "https" && s != "socks5" && s != "socks5h" {
			return nil, fmt.Errorf("UPSTREAM_PROXY scheme must be http, https, socks5 or socks5h")
		}
	}
	if err := os.MkdirAll(c.DataDir, 0o700); err != nil {
		return nil, err
	}
	if c.ProfileDir != "" {
		_ = os.MkdirAll(c.ProfileDir, 0o700)
		_ = os.Chmod(c.ProfileDir, 0o700)
	}
	return c, nil
}

func (c *Config) DBPath() string { return filepath.Join(c.DataDir, "toklib.db") }
