package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"pgregory.net/rapid"
)

func TestSingleflightCoalesces(t *testing.T) {
	var g flightGroup[int]
	var calls int32
	var wg sync.WaitGroup
	results := make([]int, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			v, err := g.Do("feed", func() (int, error) {
				atomic.AddInt32(&calls, 1)
				time.Sleep(25 * time.Millisecond)
				return 42, nil
			})
			if err != nil {
				t.Errorf("Do: %v", err)
			}
			results[i] = v
		}(i)
	}
	wg.Wait()
	if calls != 1 {
		t.Fatalf("fn called %d times, want 1", calls)
	}
	for i, v := range results {
		if v != 42 {
			t.Fatalf("result[%d]=%d, want 42", i, v)
		}
	}
	if v, _ := g.Do("feed", func() (int, error) { return 7, nil }); v != 7 {
		t.Fatalf("second call = %d, want 7", v)
	}
	// Independent keys run separately.
	var two int32
	var wg2 sync.WaitGroup
	for _, k := range []string{"a", "b"} {
		wg2.Add(1)
		go func(k string) {
			defer wg2.Done()
			_, _ = g.Do(k, func() (int, error) { atomic.AddInt32(&two, 1); time.Sleep(15 * time.Millisecond); return 1, nil })
		}(k)
	}
	wg2.Wait()
	if two != 2 {
		t.Fatalf("two keys ran %d times, want 2", two)
	}
	if g.Size() != 0 {
		t.Fatalf("flight map not cleaned: %d", g.Size())
	}
}

func TestPrebufRange(t *testing.T) {
	e := &prebufEntry{data: []byte("0123456789"), total: 100, ct: "video/mp4"}
	cases := []struct {
		rng    string
		status int
		body   string
		ok     bool
	}{
		{"bytes=0-3", 206, "0123", true},
		{"bytes=2-9", 206, "23456789", true},
		{"bytes=0-9", 206, "0123456789", true},
		{"bytes=0-10", 0, "", false},
		{"bytes=50-60", 0, "", false},
		{"bytes=200-300", 416, "", true},
		{"", 0, "", false},
		{"bytes=0-1,3-4", 0, "", false},
	}
	for _, c := range cases {
		st, hdr, body, ok := prebufRange(e, c.rng)
		if ok != c.ok {
			t.Fatalf("range %q ok=%v want %v (status %d)", c.rng, ok, c.ok, st)
		}
		if !ok {
			continue
		}
		if st != c.status {
			t.Fatalf("range %q status=%d want %d", c.rng, st, c.status)
		}
		if string(body) != c.body {
			t.Fatalf("range %q body=%q want %q", c.rng, body, c.body)
		}
		if st == 206 && hdr.Get("Content-Range") == "" {
			t.Fatalf("range %q missing Content-Range", c.rng)
		}
	}
	// A complete small video in RAM serves a plain GET as full 200.
	small := &prebufEntry{data: []byte("abcd"), total: 4, ct: "video/mp4"}
	st, hdr, body, ok := prebufRange(small, "")
	if !ok || st != 200 || string(body) != "abcd" || hdr.Get("Content-Length") != "4" {
		t.Fatalf("full small prebuf: ok=%v st=%d body=%q hdr=%v", ok, st, body, hdr)
	}
	p := NewPrebuffer(2, 8)
	p.Put("a", &prebufEntry{data: make([]byte, 8), total: 100})
	p.Put("b", &prebufEntry{data: make([]byte, 8), total: 100})
	p.Put("c", &prebufEntry{data: make([]byte, 8), total: 100})
	if p.Count() != 2 {
		t.Fatalf("prebuffer count=%d, want 2 (bounded)", p.Count())
	}
	if _, ok := p.Get("a"); ok {
		t.Fatal("oldest prebuffer entry was not evicted")
	}
}

func liveItem(id, desc, extra string) string {
	return `{"id":"` + id + `","desc":"` + desc + `","author":{"id":"1","uniqueId":"dramagirl","nickname":"Drama Girl"},"stats":{},"video":{"duration":60,"playAddr":"https://v16-webapp-prime.tiktok.com/video/` + id + `.mp4","cover":"https://p16.tiktokcdn.com/` + id + `.jpg"}` + extra + `}`
}

func TestPaidEpisodeGuardAndQueue(t *testing.T) {
	paidJSON := []byte(liveItem("7100000000000000001", "Drama Part 2", `,"isPaidContent":true`))
	normJSON := []byte(liveItem("7100000000000000002", "Drama Part 1", ``))
	for _, tc := range []struct {
		name string
		m    map[string]any
		paid bool
	}{
		{"isPaid", map[string]any{"isPaid": true}, true},
		{"paywall", map[string]any{"paywall": true}, true},
		{"locked", map[string]any{"isLocked": true}, true},
		{"nested", map[string]any{"seriesInfo": map[string]any{"isPaid": true}}, true},
		{"unplayable", map[string]any{"playable": false}, true},
		{"normal", map[string]any{}, false},
	} {
		if got := paidSignal(tc.m) != ""; got != tc.paid {
			t.Fatalf("%s: paid=%v want %v", tc.name, got, tc.paid)
		}
	}
	doc, _ := decodeJSON(paidJSON)
	pv, pmedia, ok := MapItem(asMap(doc))
	if !ok || !pv.Paid {
		t.Fatalf("paid item: ok=%v paid=%v", ok, pv.Paid)
	}
	for _, m := range pmedia {
		if m.Key == "v:"+pv.ID {
			t.Fatal("paid item stored a video media row")
		}
	}
	pv = AttachLocalRoutes(pv)
	if pv.Play != "" || pv.HasPlay {
		t.Fatalf("paid item kept play route: %+v", pv)
	}
	ndoc, _ := decodeJSON(normJSON)
	nv, _, ok := MapItem(asMap(ndoc))
	if !ok || nv.Paid {
		t.Fatalf("normal item: ok=%v paid=%v", ok, nv.Paid)
	}
	// Queue with a paid part and a gap (Part 4 missing): ordered, paid part stays visible as skipped.
	vids := []Video{nv, AttachLocalRoutes(pv)}
	for _, n := range []int{5, 4, 3} {
		if n == 4 {
			continue // gap: Part 4 missing from the profile
		}
		doc, _ := decodeJSON([]byte(liveItem("710000000000000000"+strconv.Itoa(n), "Drama Part "+strconv.Itoa(n), "")))
		v, _, _ := MapItem(asMap(doc))
		vids = append(vids, AttachLocalRoutes(v))
	}
	series := GroupDramas(vids)
	if len(series) != 1 {
		t.Fatalf("series=%d, want 1", len(series))
	}
	got := []int{}
	for _, p := range series[0].Parts {
		got = append(got, p.Number)
	}
	want := []int{1, 2, 3, 5}
	if len(got) != len(want) {
		t.Fatalf("parts=%v want %v", got, want)
	}
	for i, w := range want {
		if got[i] != w {
			t.Fatalf("parts=%v want %v", got, want)
		}
	}
	markSeries(&series[0], true)
	if series[0].PaidParts != 1 {
		t.Fatalf("paid parts=%d, want 1", series[0].PaidParts)
	}
	// The series template renders the paid row as a clean skipped card with no play route.
	tpl, err := loadTemplates()
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := tpl.ExecuteTemplate(&buf, "feed", viewFromResult(&ResolveResult{Kind: "series", Series: &series[0]}, 0)); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !bytes.Contains([]byte(out), []byte("Paid episode — skipped")) || !bytes.Contains([]byte(out), []byte(`data-paid="1"`)) {
		t.Fatal("series page missing paid skipped row")
	}
	if bytes.Contains([]byte(out), []byte(`data-id="7100000000000000001" data-index="1" data-play=`)) {
		t.Fatal("paid slide got a play route in template")
	}
}

func TestSeriesMergePlaylistsAndBackfill(t *testing.T) {
	mk := func(ids []int, handle string) []Video {
		var vs []Video
		for _, n := range ids {
			v := Video{ID: "71000000000000000" + strconv.Itoa(10+n), Caption: "Full Drama Part " + strconv.Itoa(n), Creator: Creator{Handle: handle, Nickname: handle}, HasPlay: true, Play: LocalPlayRoute("71000000000000000" + strconv.Itoa(10+n))}
			vs = append(vs, v)
		}
		return vs
	}
	playlist := BuildPlaylistSeries("Full Drama", "creator", mk([]int{1, 2, 3}, "creator"))
	if playlist == nil {
		t.Fatal("playlist series nil")
	}
	playlist.Source = "playlist"
	detected := GroupDramas(mk([]int{1, 2, 3, 4}, "creator"))
	merged := mergeSeries([]DramaSeries{*playlist}, detected)
	if len(merged) != 1 || merged[0].Source != "playlist" {
		t.Fatalf("merged=%d source=%s, want playlist only", len(merged), merged[0].Source)
	}
	// Gap tolerance: Parts 19,20,22..30 detected without Part 21.
	gapVids := mk([]int{19, 20, 22, 23, 24, 25, 26, 27, 28, 29, 30}, "creator2")
	gapSeries := GroupDramas(gapVids)
	if len(gapSeries) != 1 || len(gapSeries[0].Parts) != 11 {
		t.Fatalf("gap series: %d series, parts=%d", len(gapSeries), func() int {
			if len(gapSeries) > 0 {
				return len(gapSeries[0].Parts)
			}
			return 0
		}())
	}
	markSeries(&gapSeries[0], true)
	if !gapSeries[0].NeedsEarlier {
		t.Fatal("series starting at Part 19 with more pages should need earlier parts")
	}
	for i, p := range gapSeries[0].Parts {
		if p.Number == 21 {
			t.Fatalf("phantom Part 21 at %d", i)
		}
		if i > 0 && gapSeries[0].Parts[i-1].Number >= p.Number {
			t.Fatal("gap series not strictly ordered")
		}
	}
	// After a deep backfill that includes Part 1, NeedsEarlier clears.
	deep := GroupDramas(mk([]int{1, 2, 3, 19, 20, 22, 30}, "creator3"))
	if len(deep) != 1 {
		t.Fatalf("deep series count=%d", len(deep))
	}
	markSeries(&deep[0], true)
	if deep[0].NeedsEarlier {
		t.Fatal("series including Part 1 should not need earlier parts")
	}
	// Playlist source never asks for backfill.
	markSeries(playlist, true)
	if playlist.NeedsEarlier {
		t.Fatal("playlist series should not need earlier parts")
	}
}

func TestCollectorResultPlaylistsMapped(t *testing.T) {
	raw := `{"ok":true,"kind":"profile","items":[` + liveItem("7200000000000000001", "Full Drama Part 1", "") + `],"creator":{"id":"1","uniqueId":"drama","nickname":"Drama"},"cookies":[],"user_agent":"UA","has_more":true,"playlists":[{"title":"Full Drama","items":[` + liveItem("7200000000000000001", "Full Drama Part 1", "") + `,` + liveItem("7200000000000000002", "Full Drama Part 2", "") + `]}]}`
	doc, err := decodeJSON([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	up, _ := NewUpstream(&Config{})
	ex, err := up.mapCollectorResult(asMap(doc), "profile")
	if err != nil {
		t.Fatal(err)
	}
	if len(ex.Playlists) != 1 || ex.Playlists[0].Title != "Full Drama" || len(ex.Playlists[0].Parts) != 2 || ex.Playlists[0].Source != "playlist" {
		t.Fatalf("playlists=%+v", ex.Playlists)
	}
	if !ex.HasMore {
		t.Fatal("has_more not mapped")
	}
}

func TestPropertySeriesOrderAndPaid(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		n := rapid.IntRange(1, 25).Draw(rt, "n")
		parts := make([]Part, 0, n)
		paidCount := 0
		for i := 0; i < n; i++ {
			num := rapid.IntRange(1, 60).Draw(rt, "num")
			paid := rapid.Bool().Draw(rt, "paid")
			if paid {
				paidCount++
			}
			id := "73000000000000" + strconv.Itoa(10000+i)
			v := Video{ID: id, Paid: paid, HasPlay: !paid, Caption: "x Part " + strconv.Itoa(num), Creator: Creator{Handle: "h"}}
			v = AttachLocalRoutes(v)
			parts = append(parts, Part{Number: num, Label: "Part " + strconv.Itoa(num), Video: v})
		}
		// dedupe keeps the first occurrence and stable order
		ds := DramaSeries{ID: "s_0123456789", Handle: "h", Title: "T", Source: "detected", Parts: dedupeParts(SortParts(parts))}
		hasMore := rapid.Bool().Draw(rt, "more")
		markSeries(&ds, hasMore)
		seen := map[string]bool{}
		paid := 0
		minNum := 0
		prev := 0
		for _, p := range ds.Parts {
			if seen[p.Video.ID] {
				rt.Fatalf("duplicate part id %s", p.Video.ID)
			}
			seen[p.Video.ID] = true
			if p.Number < prev {
				rt.Fatalf("parts not ordered: %d after %d", p.Number, prev)
			}
			prev = p.Number
			if minNum == 0 || p.Number < minNum {
				minNum = p.Number
			}
			if p.Video.Paid {
				paid++
				if p.Video.Play != "" || p.Video.HasPlay {
					rt.Fatalf("paid part kept play route")
				}
			}
		}
		if paid != paidCount {
			rt.Fatalf("paid=%d want %d", paid, paidCount)
		}
		wantEarlier := hasMore && minNum > 1
		if ds.NeedsEarlier != wantEarlier {
			rt.Fatalf("NeedsEarlier=%v want %v (min=%d more=%v)", ds.NeedsEarlier, wantEarlier, minNum, hasMore)
		}
	})
}

// fakeWorkerScript implements the collector JSON-line protocol for session/worker unit tests.
const fakeWorkerScript = `'use strict';
const fs = require('fs');
const path = require('path');
const readline = require('readline');
const loggedFile = path.join(__dirname, 'logged');
const logged = () => { try { return fs.readFileSync(loggedFile, 'utf8').trim() === '1'; } catch (e) { return false; } };
const item = (id, desc) => ({ id, desc, author: { id: '1', uniqueId: 'fake', nickname: 'Fake' }, stats: {}, video: { duration: 5, playAddr: 'https://v16-webapp-prime.tiktok.com/video/' + id + '.mp4', cover: 'https://p16.tiktokcdn.com/' + id + '.jpg' } });
const rl = readline.createInterface({ input: process.stdin });
rl.on('line', (line) => {
  let r = {}; try { r = JSON.parse(line); } catch (e) { return; }
  const reply = (o) => { o.id = r.id; process.stdout.write(JSON.stringify(o) + '\n'); };
  if (r.cmd === 'login_qr') return reply({ ok: true, logged_in: false, qr_png: Buffer.from('89504e470d0a1a0a' + 'x'.repeat(120)).toString('base64') });
  if (r.cmd === 'login_password') {
    if (String(r.code || '') === '123456') return reply({ ok: true, logged_in: true });
    return reply({ ok: false, logged_in: false, step: 'code', message: 'TikTok sent a verification code.' });
  }
  if (r.cmd === 'login_status') return reply({ ok: true, logged_in: logged(), scanned: logged() ? false : true, stale: false });
  if (r.cmd === 'session_reset') return reply({ ok: true, logged_in: false, kept: 0 });
  if (r.useSession) return reply({ ok: false, code: 'session_expired', error: 'login session expired' });
  if (r.mode === 'feed') return reply({ ok: true, kind: 'feed', items: [item('7400000000000000001', 'Fake feed')], cookies: [{ name: 'ttwid', value: 'x', domain: '.tiktok.com' }], user_agent: 'FakeUA', has_more: true });
  return reply({ ok: true, kind: r.mode, items: [item('7400000000000000002', 'Fake profile')], cookies: [], user_agent: 'FakeUA' });
});
`

func TestStaleSessionStateMachineAndWorker(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "collect.js"), []byte(fakeWorkerScript), 0o600); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(dir, "profile")
	_ = os.MkdirAll(profile, 0o700)
	_ = os.WriteFile(filepath.Join(dir, "login-state.json"), []byte(`{"state":"active"}`), 0o600)
	cfg := &Config{DataDir: dir, ProfileDir: profile, CollectorPath: filepath.Join(dir, "collect.js"), CollectorNode: "node", CollectorWorker: true, MaxFeedItems: 10, ProfilePages: 3, CollectTimeout: 10 * time.Second, MetadataTTL: time.Minute, FeedTTL: time.Minute}
	up, err := NewUpstream(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer up.Close()
	if up.LoginState() != loginActive {
		t.Fatalf("initial state=%s", up.LoginState())
	}
	ex, err := up.CollectFeedSession(context.Background())
	if !errors.Is(err, ErrSessionExpired) || ex != nil {
		t.Fatalf("session feed: ex=%v err=%v", ex, err)
	}
	if up.LoginState() != loginExpired {
		t.Fatalf("state after failed session=%s, want expired", up.LoginState())
	}
	b, _ := os.ReadFile(filepath.Join(dir, "login-state.json"))
	if string(bytes.TrimSpace(b)) != `{"state":"expired"}` {
		t.Fatalf("persisted state=%s", b)
	}
	st, _ := os.Stat(filepath.Join(dir, "login-state.json"))
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("state file mode=%o want 600", st.Mode().Perm())
	}
	// Anonymous feed fallback works after expiry.
	page, err := up.CollectFeed(context.Background())
	if err != nil || len(page.Videos) != 1 || page.Videos[0].ID != "7400000000000000001" {
		t.Fatalf("anonymous fallback: %v %+v", err, page)
	}
	// QR flow: anonymous state -> QR PNG -> awaiting -> scan sets logged_in -> active.
	cfg2 := &Config{DataDir: dir, ProfileDir: profile, CollectorPath: filepath.Join(dir, "collect.js"), CollectorNode: "node", CollectorWorker: true, MaxFeedItems: 10, CollectTimeout: 10 * time.Second}
	_ = os.WriteFile(filepath.Join(dir, "login-state.json"), []byte(`{"state":"anonymous"}`), 0o600)
	up2, _ := NewUpstream(cfg2)
	defer up2.Close()
	png, err := up2.BeginLoginQR(context.Background())
	if err != nil || len(png) < 100 || up2.LoginState() != loginAwaiting {
		t.Fatalf("BeginLoginQR: len=%d err=%v state=%s", len(png), err, up2.LoginState())
	}
	if _, err := up2.CheckLoginStatus(context.Background()); err != nil || up2.LoginState() != loginAwaiting {
		t.Fatalf("status before scan: state=%s err=%v", up2.LoginState(), err)
	}
	_ = os.WriteFile(filepath.Join(dir, "logged"), []byte("1"), 0o600)
	if st, err := up2.CheckLoginStatus(context.Background()); err != nil || st != loginActive {
		t.Fatalf("status after scan: %s %v", st, err)
	}
}

func TestPasswordLoginChallengeThenActive(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "collect.js"), []byte(fakeWorkerScript), 0o600); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(dir, "profile")
	_ = os.MkdirAll(profile, 0o700)
	_ = os.WriteFile(filepath.Join(dir, "login-state.json"), []byte(`{"state":"anonymous"}`), 0o600)
	cfg := &Config{DataDir: dir, ProfileDir: profile, CollectorPath: filepath.Join(dir, "collect.js"), CollectorNode: "node", CollectorWorker: true, MaxFeedItems: 10, CollectTimeout: 10 * time.Second}
	up, err := NewUpstream(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer up.Close()
	res, err := up.PasswordLogin(context.Background(), "burner", "not-a-real-secret", "")
	if err != nil || res.LoggedIn || res.Step != "code" || up.LoginState() == loginActive {
		t.Fatalf("first password step: res=%+v err=%v state=%s", res, err, up.LoginState())
	}
	res, err = up.PasswordLogin(context.Background(), "burner", "not-a-real-secret", "123456")
	if err != nil || !res.LoggedIn || up.LoginState() != loginActive {
		t.Fatalf("code step: res=%+v err=%v state=%s", res, err, up.LoginState())
	}
	b, _ := os.ReadFile(filepath.Join(dir, "login-state.json"))
	if string(bytes.TrimSpace(b)) != `{"state":"active"}` {
		t.Fatalf("persisted state=%s", b)
	}
}

func TestPerRowMediaCookiePersists(t *testing.T) {
	st, err := OpenStore(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.MediaPut(ProxyStream{Key: "v:7500000000000000001", URL: "https://cdn/x.mp4", Kind: "video", ContentType: "video/mp4", Cookie: "ttwid=a; msToken=b"}); err != nil {
		t.Fatal(err)
	}
	row, ok, err := st.MediaGet("v:7500000000000000001")
	if err != nil || !ok || row.Cookie != "ttwid=a; msToken=b" {
		t.Fatalf("MediaGet cookie=%q ok=%v err=%v", row.Cookie, ok, err)
	}
	// A later row without a cookie snapshot must not wipe the stored cookie.
	if err := st.MediaPut(ProxyStream{Key: "v:7500000000000000001", URL: "https://cdn/y.mp4", Kind: "video"}); err != nil {
		t.Fatal(err)
	}
	row, _, _ = st.MediaGet("v:7500000000000000001")
	if row.URL != "https://cdn/y.mp4" || row.Cookie != "ttwid=a; msToken=b" {
		t.Fatalf("after update row=%+v", row)
	}
}

func TestMediaCookieRetryOnDenied(t *testing.T) {
	var seen []string
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ck := r.Header.Get("Cookie")
		mu.Lock()
		seen = append(seen, ck)
		mu.Unlock()
		if strings.Contains(ck, "fresh=1") {
			w.Header().Set("Content-Range", "bytes 0-1023/4096")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(make([]byte, 1024))
			return
		}
		http.Error(w, "denied", http.StatusForbidden)
	}))
	defer srv.Close()
	// MediaDirect path is taken when a proxy is configured; the dummy proxy is never used because
	// the direct fetch always returns a response.
	up, err := NewUpstream(&Config{UpstreamProxy: "http://127.0.0.1:1", MaxUpstreamConcurrency: 1, MediaDirect: true, RequestTimeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	up.sess = browserSession{cookieHeader: "fresh=1; msToken=x", ua: "UA", at: time.Now()}
	resp, err := up.OpenMediaCookie(context.Background(), srv.URL+"/v.mp4", http.MethodGet, "bytes=0-1023", "stale=1")
	if err != nil {
		t.Fatalf("OpenMediaCookie: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("status=%d want 206", resp.StatusCode)
	}
	mu.Lock()
	got := append([]string(nil), seen...)
	mu.Unlock()
	if len(got) != 2 || !strings.Contains(got[0], "stale=1") || !strings.Contains(got[1], "fresh=1") {
		t.Fatalf("cookie attempts=%v want stale then fresh", got)
	}
}

const slowWorkerScript = `'use strict';
const readline = require('readline');
const rl = readline.createInterface({ input: process.stdin });
rl.on('line', (line) => {
  let r = {}; try { r = JSON.parse(line); } catch (e) { return; }
  const reply = (o) => { o.id = r.id; process.stdout.write(JSON.stringify(o) + '\n'); };
  if (r.cmd === 'slow') { setTimeout(() => reply({ ok: true, val: 'slow' }), 400); return; }
  reply({ ok: true, val: 'quick' });
});
`

// A status poll queued behind a long worker command must time out on its own context and never
// kill or restart the worker/session (the live QR bug).
func TestWorkerSurvivesShortPollingTimeouts(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "collect.js"), []byte(slowWorkerScript), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &Config{DataDir: dir, ProfileDir: filepath.Join(dir, "profile"), CollectorPath: filepath.Join(dir, "collect.js"), CollectorNode: "node", CollectorWorker: true, MaxFeedItems: 10, CollectTimeout: 5 * time.Second}
	up, err := NewUpstream(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer up.Close()
	slowDone := make(chan error, 1)
	go func() {
		_, err := up.worker.call(context.Background(), map[string]any{"cmd": "slow"})
		slowDone <- err
	}()
	time.Sleep(60 * time.Millisecond)
	// Simulate the PWA polling every 2 s while the worker is busy with a collect/QR.
	for i := 0; i < 6; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		_, err := up.worker.call(ctx, map[string]any{"cmd": "poll"})
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("poll %d: err=%v want deadline exceeded", i, err)
		}
	}
	if err := <-slowDone; err != nil {
		t.Fatalf("slow call failed: %v", err)
	}
	pidBefore := up.worker.cmd
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	m, err := up.worker.call(ctx, map[string]any{"cmd": "quick"})
	if err != nil || asString(m["val"]) != "quick" {
		t.Fatalf("quick call after timeouts: m=%v err=%v", m, err)
	}
	if up.worker.cmd != pidBefore {
		t.Fatal("worker restarted after polling timeouts")
	}
}
