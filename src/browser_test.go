package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCookieHeader(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	cookies := []browserCookie{
		{Name: "ttwid", Value: "a", Domain: ".tiktok.com"},
		{Name: "msToken", Value: "b", Domain: "www.tiktok.com"},
		{Name: "msToken", Value: "dup", Domain: "m.tiktok.com"},
		{Name: "other", Value: "x", Domain: ".example.com"},
		{Name: "old", Value: "z", Domain: ".tiktok.com", Expires: float64(now.Unix() - 10)},
		{Name: "noexp", Value: "c", Domain: ""},
	}
	got := cookieHeader(cookies, now)
	want := "ttwid=a; msToken=b; noexp=c"
	if got != want {
		t.Fatalf("cookieHeader = %q, want %q", got, want)
	}
}

const stubItemA = `{"id":"7106594312292453675","desc":"Clip A","createTime":1700000000,"isAd":false,"author":{"id":"42","uniqueId":"tester","nickname":"Tester","avatarLarger":"https://p16.tiktokcdn.com/a.jpg"},"stats":{"diggCount":1,"commentCount":2,"shareCount":3,"playCount":4},"video":{"duration":10,"width":720,"height":1280,"playAddr":"https://v16-webapp-prime.tiktok.com/video/a.mp4","cover":"https://p16.tiktokcdn.com/a.jpg"}}`
const stubItemB = `{"id":"7106594312292453676","desc":"Clip B","createTime":1700000001,"author":{"id":"43","uniqueId":"other","nickname":"Other"},"stats":{},"video":{"duration":11,"playAddr":"https://v16-webapp-prime.tiktok.com/video/b.mp4","cover":"https://p16.tiktokcdn.com/b.jpg"}}`
const stubItemC = `{"id":"7106594312292453677","desc":"Clip C","createTime":1700000002,"author":{"id":"44","uniqueId":"third","nickname":"Third"},"stats":{},"video":{"duration":12,"playAddr":"https://v16-webapp-prime.tiktok.com/video/c.mp4","cover":"https://p16.tiktokcdn.com/c.jpg"}}`
const stubAd = `{"id":"7106594312292453678","desc":"Sponsored","isAd":true,"author":{"id":"45","uniqueId":"brand","nickname":"Brand"},"stats":{},"video":{"duration":5,"playAddr":"https://v16-webapp-prime.tiktok.com/video/ad.mp4"}}`

// writeStubCollector writes a fake collector that serves batch 1 on its first run and batch 2 after.
func writeStubCollector(t *testing.T, dir string) string {
	t.Helper()
	script := `'use strict';
const fs = require('fs');
const path = require('path');
const counter = path.join(__dirname, 'runs');
let n = 0;
try { n = parseInt(fs.readFileSync(counter, 'utf8'), 10) || 0; } catch (e) {}
fs.writeFileSync(counter, String(n + 1));
const A = ` + stubItemA + `, B = ` + stubItemB + `, C = ` + stubItemC + `, AD = ` + stubAd + `;
const items = n === 0 ? [A, AD, B] : [A, C];
const out = { ok: true, kind: process.argv[2], items, creator: { id: '42', uniqueId: 'tester', nickname: 'Tester', avatarLarger: 'https://p16.tiktokcdn.com/a.jpg', verified: true }, playlist: 'Stub playlist', cookies: [{ name: 'ttwid', value: 'abc', domain: '.tiktok.com' }, { name: 'msToken', value: 'xyz', domain: '.tiktok.com' }, { name: 'other', value: 'no', domain: '.example.com' }], user_agent: 'StubUA/1.0' };
process.stdout.write(JSON.stringify(out) + '\n');
`
	p := filepath.Join(dir, "collect.js")
	if err := os.WriteFile(p, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCollectorMappingAdDropAndSession(t *testing.T) {
	dir := t.TempDir()
	cfg := &Config{CollectorPath: writeStubCollector(t, dir), CollectorNode: "node", ProfileDir: filepath.Join(dir, "profile"), MaxFeedItems: 10, CollectTimeout: 10 * time.Second, MetadataTTL: time.Minute, FeedTTL: time.Minute}
	up, err := NewUpstream(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ex, err := up.Collect(context.Background(), "feed", "")
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if len(ex.Videos) != 2 || ex.Dropped != 1 {
		t.Fatalf("videos=%d dropped=%d, want 2 and 1", len(ex.Videos), ex.Dropped)
	}
	for _, v := range ex.Videos {
		if v.ID == "7106594312292453678" {
			t.Fatal("ad item was not dropped")
		}
	}
	if ex.Source != "browser" || ex.Playlist != "Stub playlist" {
		t.Fatalf("source=%q playlist=%q", ex.Source, ex.Playlist)
	}
	if ex.Creator == nil || ex.Creator.Handle != "tester" || !ex.Creator.Verified {
		t.Fatalf("creator = %+v", ex.Creator)
	}
	keys := map[string]bool{}
	for _, m := range ex.Media {
		keys[m.Key] = true
	}
	for _, k := range []string{"v:7106594312292453675", "c:7106594312292453675", "a:tester"} {
		if !keys[k] {
			t.Fatalf("missing media row %s in %v", k, keys)
		}
	}
	for _, m := range ex.Media {
		if m.Cookie == "" {
			t.Fatalf("browser media row %s missing cookie snapshot", m.Key)
		}
	}
	ua, cookie := up.sessionHeaders()
	if ua != "StubUA/1.0" || cookie != "ttwid=abc; msToken=xyz" {
		t.Fatalf("session = %q %q", ua, cookie)
	}
}

func TestCollectorErrorSurfaces(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "collect.js")
	if err := os.WriteFile(p, []byte(`process.stdout.write(JSON.stringify({ok:false,error:"no feed items returned"})+"\n"); process.exit(1);`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &Config{CollectorPath: p, CollectorNode: "node", ProfileDir: dir, CollectTimeout: 10 * time.Second}
	up, _ := NewUpstream(cfg)
	if _, err := up.Collect(context.Background(), "feed", ""); err == nil || !strings.Contains(err.Error(), "no feed items returned") {
		t.Fatalf("err = %v", err)
	}
}

func TestHomeFeedCacheAndExclude(t *testing.T) {
	dir := t.TempDir()
	st, err := OpenStore(filepath.Join(dir, "toklib.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cfg := &Config{CollectorPath: writeStubCollector(t, dir), CollectorNode: "node", ProfileDir: filepath.Join(dir, "profile"), FeedBufferItems: 1, MaxFeedItems: 10, CollectTimeout: 10 * time.Second, MetadataTTL: time.Minute, FeedTTL: time.Minute}
	up, _ := NewUpstream(cfg)
	svc := NewService(cfg, up, st)

	first, err := svc.HomeFeed(context.Background(), false, nil)
	if err != nil || len(first) != 2 {
		t.Fatalf("first HomeFeed = %d, %v", len(first), err)
	}
	for _, v := range first {
		if v.Play[:5] != "/s/v/" || !v.HasPlay {
			t.Fatalf("routes not attached: %+v", v)
		}
	}
	if _, ok, _ := st.MediaGet("v:" + first[0].ID); !ok {
		t.Fatal("media row not stored")
	}
	if _, _, ok, _ := st.CacheGet("video:"+first[0].ID, &Video{}); !ok {
		t.Fatal("video metadata not cached")
	}
	// Cached second read does not invoke the collector again.
	again, err := svc.HomeFeed(context.Background(), false, nil)
	if err != nil || len(again) != 2 {
		t.Fatalf("cached HomeFeed = %d, %v", len(again), err)
	}
	// Fresh batch with A excluded yields only C.
	more, err := svc.HomeFeed(context.Background(), true, map[string]bool{"7106594312292453675": true})
	if err != nil || len(more) != 1 || more[0].ID != "7106594312292453677" {
		t.Fatalf("more HomeFeed = %+v, %v", more, err)
	}
}

func TestHomeFeedCachePersistsAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	st, err := OpenStore(filepath.Join(dir, "toklib.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cfg := &Config{CollectorPath: writeStubCollector(t, dir), CollectorNode: "node", ProfileDir: filepath.Join(dir, "profile"), FeedBufferItems: 1, MaxFeedItems: 10, CollectTimeout: 10 * time.Second, MetadataTTL: time.Minute, FeedTTL: time.Minute}
	up, _ := NewUpstream(cfg)
	svc := NewService(cfg, up, st)
	first, err := svc.HomeFeed(context.Background(), false, nil)
	if err != nil || len(first) != 2 {
		t.Fatalf("first HomeFeed = %d, %v", len(first), err)
	}
	svc.Wait()
	up2, _ := NewUpstream(cfg)
	svc2 := NewService(cfg, up2, st)
	svc2.feedMu.Lock()
	seen, queued := len(svc2.feedSeen), len(svc2.feedBuf)
	svc2.feedMu.Unlock()
	if seen != 2 {
		t.Fatalf("persisted feedSeen = %d, want 2", seen)
	}
	if queued == 0 {
		t.Fatal("persisted queue was not restored")
	}
	again, err := svc2.HomeFeed(context.Background(), false, nil)
	if err != nil || len(again) != 2 || again[0].ID != first[0].ID {
		t.Fatalf("restored HomeFeed = %+v, %v", again, err)
	}
}

func TestFeedPrefetchBuildsItemReserve(t *testing.T) {
	dir := t.TempDir()
	script := `'use strict';
const fs = require('fs');
const path = require('path');
const counter = path.join(__dirname, 'runs');
let n = 0;
try { n = parseInt(fs.readFileSync(counter, 'utf8'), 10) || 0; } catch (e) {}
fs.writeFileSync(counter, String(n + 1));
const items = [];
for (let i = 0; i < 5; i++) {
  const id = '7600000000000000' + String(100 + n * 10 + i);
  items.push({ id, desc: 'Reserve ' + n + '-' + i, author: { id: '42', uniqueId: 'tester', nickname: 'Tester' }, stats: {}, video: { duration: 5, playAddr: 'https://v16-webapp-prime.tiktok.com/video/' + id + '.mp4', cover: 'https://p16.tiktokcdn.com/' + id + '.jpg' } });
}
process.stdout.write(JSON.stringify({ ok: true, kind: 'feed', items, cookies: [], user_agent: 'StubUA/1.0' }) + '\n');
`
	if err := os.WriteFile(filepath.Join(dir, "collect.js"), []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := OpenStore(filepath.Join(dir, "toklib.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cfg := &Config{CollectorPath: filepath.Join(dir, "collect.js"), CollectorNode: "node", ProfileDir: filepath.Join(dir, "profile"), FeedBufferItems: 12, MaxFeedItems: 10, CollectTimeout: 10 * time.Second, MetadataTTL: time.Minute, FeedTTL: time.Minute}
	up, _ := NewUpstream(cfg)
	svc := NewService(cfg, up, st)
	first, err := svc.HomeFeed(context.Background(), false, nil)
	if err != nil || len(first) != 5 {
		t.Fatalf("first HomeFeed = %d, %v", len(first), err)
	}
	svc.Wait()
	svc.feedMu.Lock()
	queued := queuedItemsLocked(svc.feedBuf)
	batches := len(svc.feedBuf)
	svc.feedMu.Unlock()
	if queued < 12 {
		t.Fatalf("reserve queued=%d batches=%d, want at least 12 items", queued, batches)
	}
	seen := map[string]bool{}
	for _, v := range first {
		seen[v.ID] = true
	}
	for i := 0; i < 2; i++ {
		more, err := svc.HomeFeed(context.Background(), true, seen)
		if err != nil || len(more) == 0 {
			t.Fatalf("swipe %d = %d items, %v", i+1, len(more), err)
		}
		if len(more) > feedServeChunk {
			t.Fatalf("swipe %d served %d items, cap is %d", i+1, len(more), feedServeChunk)
		}
		for _, v := range more {
			if seen[v.ID] {
				t.Fatalf("swipe %d repeated %s", i+1, v.ID)
			}
			seen[v.ID] = true
		}
	}
	svc.Wait()
}

func TestCollectorWorkerPoolSeparatesSessionWorker(t *testing.T) {
	dir := t.TempDir()
	cfg := &Config{CollectorPath: writeStubCollector(t, dir), CollectorNode: "node", ProfileDir: filepath.Join(dir, "profile"), CollectorWorker: true, CollectorWorkers: 3, MaxFeedItems: 10, CollectTimeout: 10 * time.Second}
	up, err := NewUpstream(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer up.Close()
	if len(up.workers) != 3 || up.worker != up.workers[0] {
		t.Fatalf("workers=%d primary=%v", len(up.workers), up.worker == up.workers[0])
	}
	if got := up.FeedCollectorCount(); got != 2 {
		t.Fatalf("FeedCollectorCount=%d, want 2", got)
	}
	for i := 0; i < 6; i++ {
		if w := up.pickAnonWorker(); w == nil || w == up.workers[0] {
			t.Fatalf("pickAnonWorker returned session worker")
		}
	}
}

func TestHomeFeedWithoutCollector(t *testing.T) {
	svc := &Service{cfg: &Config{}}
	if _, err := svc.HomeFeed(context.Background(), false, nil); err != ErrNoCollector {
		t.Fatalf("err = %v, want ErrNoCollector", err)
	}
}

// Real items captured from a live logged-out TikTok /foryou browser batch: the sponsored item must
// be dropped at ingestion and the ordinary item must map with media rows.
func TestLiveCapturedAdItemDropped(t *testing.T) {
	b, err := os.ReadFile("testdata/live_ad_item.json")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := decodeJSON(b)
	if err != nil {
		t.Fatal(err)
	}
	ad := asMap(doc)
	if adSignal(ad) == "" {
		t.Fatal("captured ad item carries no ad signal")
	}
	if _, _, ok := MapItem(ad); ok {
		t.Fatal("captured ad item was mapped instead of dropped")
	}
	b, err = os.ReadFile("testdata/live_normal_item.json")
	if err != nil {
		t.Fatal(err)
	}
	if doc, err = decodeJSON(b); err != nil {
		t.Fatal(err)
	}
	norm := asMap(doc)
	if adSignal(norm) != "" {
		t.Fatal("captured normal item flagged as ad")
	}
	v, media, ok := MapItem(norm)
	if !ok || v.ID == "" || len(media) < 2 || !v.HasPlay {
		t.Fatalf("captured normal item failed to map: ok=%v video=%+v media=%d", ok, v, len(media))
	}
}
