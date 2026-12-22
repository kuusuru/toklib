package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	fakeDramaID   = "7715233405928641556"
	fakeVideoID   = "7715280724953156885"
	fakeNonDrama  = "7715280724953159999"
	fakeDramaName = "My GOD Only Says Yes"
)

func fakeEpisodeID(n int) string {
	if n == 1 {
		return fakeVideoID
	}
	return "771528072495315" + strconv.Itoa(6885+n)
}

const fakeDramaEpisodesWorker = `'use strict';
const fs = require('fs');
const path = require('path');
const readline = require('readline');
const calls = path.join(__dirname, 'calls.log');
const total = Number(process.env.FAKE_EPISODE_TOTAL || '116');
const mediaBase = process.env.FAKE_MEDIA_BASE || 'https://v16-webapp-prime.tiktok.com';
const marker = path.join(__dirname, 'partial-once');
const dramaID = '7715233405928641556';
const nonDramaId = '7715280724953159999';
const epId = (n) => n === 1 ? '7715280724953156885' : '771528072495315' + String(6885 + n);
const item = (n) => {
  const id = epId(n);
  const paid = n === 5 || n === 6;
  const it = {
    id, desc: 'My GOD Only Says Yes Episode ' + n, createTime: 1797400000 + n, isAd: n <= 10, privateItem: false,
    author: { id: '9', uniqueId: 'skybridgetv_ca_01', nickname: 'Skybridge TV', avatarLarger: mediaBase + '/cover/avatar.jpg' },
    authorStats: { followerCount: 10 },
    stats: { diggCount: 4434, commentCount: 201, shareCount: 1, playCount: 2 },
    video: {
      duration: 273, width: 576, height: 1024,
      cover: mediaBase + '/cover/' + id + '.jpg',
      playAddr: paid ? '' : mediaBase + '/video/' + id + '.mp4',
      downloadAddr: paid ? '' : mediaBase + '/video/' + id + '-dl.mp4',
      playable: paid ? false : true,
      bitrateInfo: [{ Bitrate: 1 }],
    },
    dramaInfo: {
      dramaID, dramaName: 'My GOD Only Says Yes', numVideos: total, isLimitedFree: true,
      DramaVideoData: { EpisodeNumber: n },
    },
  };
  if (n === 5) it.isPaidContent = true;
  if (n === 6) it.isLocked = true;
  return it;
};
const nonDramaItem = () => ({
  id: nonDramaId, desc: 'Plain clip', createTime: 1797400000, isAd: false,
  author: { id: '9', uniqueId: 'skybridgetv_ca_01', nickname: 'Skybridge TV' },
  stats: { diggCount: 1 },
  video: { duration: 10, width: 720, height: 1280, cover: mediaBase + '/cover/' + nonDramaId + '.jpg', playAddr: mediaBase + '/video/' + nonDramaId + '.mp4' },
});
const cookie = [{ name: 'sessionid', value: 'fake-session-id-value-123456', domain: '.tiktok.com' }];
const rl = readline.createInterface({ input: process.stdin });
rl.on('line', (line) => {
  let r = {}; try { r = JSON.parse(line); } catch (e) { return; }
  const reply = (o) => { o.id = r.id; process.stdout.write(JSON.stringify(o) + '\n'); };
  fs.appendFileSync(calls, JSON.stringify({ mode: r.mode || r.cmd || '', arg: r.arg || '', useSession: !!r.useSession }) + '\n');
  if (r.mode === 'video' && r.useSession) {
    const id = String(r.arg || '');
    if (id === nonDramaId) {
      return reply({ ok: true, kind: 'video', items: [nonDramaItem()], creator: { id: '9', uniqueId: 'skybridgetv_ca_01', nickname: 'Skybridge TV' }, playlist: '', cookies: cookie, user_agent: 'FakeUA/1.0', has_more: false });
    }
    let n = 1;
    for (let i = 1; i <= total; i++) if (epId(i) === id) n = i;
    return reply({ ok: true, kind: 'video', items: [item(n)], creator: { id: '9', uniqueId: 'skybridgetv_ca_01', nickname: 'Skybridge TV' }, playlist: '', cookies: cookie, user_agent: 'FakeUA/1.0', has_more: false });
  }
  if (r.mode === 'episodes' && r.useSession) {
    if (String(r.arg) !== dramaID) return reply({ ok: false, error: 'unknown drama' });
    let count = total, incomplete = false, warning = '';
    if (fs.existsSync(marker)) {
      fs.unlinkSync(marker);
      count = 3;
      incomplete = true;
      warning = 'TikTok stopped returning episodes after 3 of ' + total + '. Retry to load the rest.';
    }
    const items = [];
    for (let n = 1; n <= count; n++) items.push(item(n));
    return reply({ ok: true, kind: 'episodes', items, drama_id: r.arg, total, pages: 1, incomplete, warning, cookies: cookie, user_agent: 'FakeUA/1.0' });
  }
  return reply({ ok: false, error: 'unexpected command' });
});
`

type dramaTestEnv struct {
	cfg          *Config
	dir          string
	up           *Upstream
	svc          *Service
	st           *Store
	app          *httptest.Server
	upstream     *httptest.Server
	video        []byte
	srv          *Server
	mediaCookie  *http.Cookie
	mediaProfile int64
}

func newDramaTestEnv(t *testing.T, total int) *dramaTestEnv {
	t.Helper()
	videoBytes := []byte(strings.Repeat("0123456789abcdef", 256))
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/video/") && strings.HasSuffix(r.URL.Path, ".mp4"):
			w.Header().Set("Content-Type", "video/mp4")
			http.ServeContent(w, r, "video.mp4", time.Time{}, bytes.NewReader(videoBytes))
		case strings.HasPrefix(r.URL.Path, "/cover/") && strings.HasSuffix(r.URL.Path, ".jpg"):
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte("\xff\xd8\xff\xe0fake-jpeg\xff\xd9"))
		default:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("<!doctype html><html><body>login-gated video</body></html>"))
		}
	}))
	t.Cleanup(upstream.Close)
	t.Setenv("FAKE_EPISODE_TOTAL", strconv.Itoa(total))
	t.Setenv("FAKE_MEDIA_BASE", upstream.URL)

	cfg, dir := newSessionTestConfig(t)
	if err := os.WriteFile(filepath.Join(dir, "collect.js"), []byte(fakeDramaEpisodesWorker), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, "login-state.json"), []byte(`{"state":"active"}`), 0o600)
	up, err := NewUpstream(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(up.Close)
	up.mobileBase, up.webBase = upstream.URL, upstream.URL
	st, err := OpenStore(filepath.Join(dir, "toklib.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	svc := NewService(cfg, up, st)
	srv, err := NewServer(cfg, svc, st)
	if err != nil {
		t.Fatal(err)
	}
	app := httptest.NewServer(srv.Handler())
	t.Cleanup(app.Close)
	return &dramaTestEnv{cfg: cfg, dir: dir, up: up, svc: svc, st: st, app: app, upstream: upstream, video: videoBytes, srv: srv}
}

func httpGet(t *testing.T, url string, headers map[string]string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, body
}

func httpGetNoFollow(t *testing.T, rawurl string, headers map[string]string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, rawurl, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	client := &http.Client{
		Timeout: 40 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, body
}

func workerCallCount(t *testing.T, dir, mode string) int {
	t.Helper()
	b, _ := os.ReadFile(filepath.Join(dir, "calls.log"))
	return strings.Count(string(b), `"mode":"`+mode+`"`)
}

func TestMapDramaMetadataAndBuildSeries(t *testing.T) {
	raw := isAdDramaItem(fakeVideoID)
	raw["dramaInfo"] = map[string]any{
		"dramaID": fakeDramaID, "dramaName": fakeDramaName, "numVideos": json.Number("116"),
		"DramaVideoData": map[string]any{"EpisodeNumber": json.Number("1")},
	}
	v, media, ok := MapVideoItem(raw)
	if !ok || !v.HasPlay || v.Paid {
		t.Fatalf("drama video mapping failed: ok=%v video=%+v", ok, v)
	}
	if v.DramaID != fakeDramaID || v.DramaTitle != fakeDramaName || v.EpisodeNumber != 1 || v.EpisodeTotal != 116 || !v.DramaChecked {
		t.Fatalf("drama metadata = %+v", v)
	}
	if _, found := videoMedia(media, fakeVideoID); !found {
		t.Fatalf("missing video media row: %+v", media)
	}

	// Paid/locked isAd drama items with no playable URL still stay listed as skipped.
	for _, flag := range []string{"isPaidContent", "isLocked"} {
		paidRaw := isAdDramaItem(fakeVideoID)
		paidRaw["dramaInfo"] = map[string]any{"dramaID": fakeDramaID, "dramaName": fakeDramaName, "numVideos": json.Number("116"), "DramaVideoData": map[string]any{"EpisodeNumber": json.Number("5")}}
		delete(videoMap(paidRaw), "playAddr")
		delete(videoMap(paidRaw), "downloadAddr")
		paidRaw[flag] = true
		pv, pmedia, pok := MapVideoItem(paidRaw)
		if !pok || !pv.Paid || pv.HasPlay || pv.Play != "" {
			t.Fatalf("%s paid mapping = ok:%v video:%+v", flag, pok, pv)
		}
		if _, found := videoMedia(pmedia, fakeVideoID); found {
			t.Fatalf("%s paid item stored video media", flag)
		}
	}

	// Build the ordered 116-episode series from a shuffled, noisy list.
	var vids []Video
	for n := 116; n >= 1; n-- {
		paid := n == 5 || n == 6
		id := fakeEpisodeID(n)
		vids = append(vids, Video{
			ID: id, Paid: paid, HasPlay: !paid, Play: "", Cover: LocalCoverRoute(id),
			Creator: Creator{Handle: "skybridgetv_ca_01", Nickname: "Skybridge TV"},
			DramaID: fakeDramaID, DramaTitle: fakeDramaName, EpisodeNumber: n, EpisodeTotal: 116, DramaChecked: true,
		})
	}
	vids = append(vids, Video{ID: "7715280724953151111", DramaID: "7715233405928649999", EpisodeNumber: 1})
	vids = append(vids, Video{ID: fakeEpisodeID(2), DramaID: fakeDramaID, EpisodeNumber: 2}) // duplicate ID
	vids = append(vids, Video{ID: "7715280724953152222", DramaID: fakeDramaID, EpisodeNumber: 0})
	ds := BuildDramaSeries(fakeDramaID, fakeDramaName, "skybridgetv_ca_01", 116, vids)
	if ds == nil {
		t.Fatal("BuildDramaSeries returned nil")
	}
	if ds.ID != dramaSeriesID(fakeDramaID) || ds.Title != fakeDramaName || ds.Source != "drama" || ds.Total != 116 || len(ds.Parts) != 116 {
		t.Fatalf("series header = %+v", ds)
	}
	for i, p := range ds.Parts {
		want := i + 1
		if p.Number != want || p.Label != "Episode "+strconv.Itoa(want) || p.Video.ID != fakeEpisodeID(want) {
			t.Fatalf("part[%d] = %+v, want episode %d", i, p, want)
		}
		if p.Video.Paid != (want == 5 || want == 6) {
			t.Fatalf("part %d paid=%v", want, p.Video.Paid)
		}
		if p.Video.Paid && (p.Video.HasPlay || p.Video.Play != "") {
			t.Fatalf("paid part %d can stream: %+v", want, p.Video)
		}
		if !p.Video.Paid && (!p.Video.HasPlay || p.Video.Play != "/s/v/"+p.Video.ID) {
			t.Fatalf("free part %d not playable: %+v", want, p.Video)
		}
	}
	markSeries(ds, false)
	if ds.PaidParts != 2 || ds.HasMore || ds.NeedsEarlier {
		t.Fatalf("marked series paid=%d more=%v earlier=%v", ds.PaidParts, ds.HasMore, ds.NeedsEarlier)
	}
}

func TestCollectDramaEpisodesSignedInOnly(t *testing.T) {
	t.Setenv("FAKE_EPISODE_TOTAL", "6")
	t.Run("active session maps episodes, cookies and paid flags", func(t *testing.T) {
		cfg, dir := newSessionTestConfig(t)
		if err := os.WriteFile(filepath.Join(dir, "collect.js"), []byte(fakeDramaEpisodesWorker), 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(dir, "login-state.json"), []byte(`{"state":"active"}`), 0o600)
		up, err := NewUpstream(cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer up.Close()
		ex, err := up.CollectDramaEpisodes(context.Background(), fakeDramaID)
		if err != nil {
			t.Fatalf("CollectDramaEpisodes: %v", err)
		}
		if len(ex.Videos) != 6 || ex.Total != 6 || ex.Incomplete || ex.Warning != "" {
			t.Fatalf("episode extraction = videos:%d total:%d incomplete:%v warning:%q", len(ex.Videos), ex.Total, ex.Incomplete, ex.Warning)
		}
		if ex.Videos[0].ID != fakeVideoID || ex.Videos[0].EpisodeNumber != 1 || ex.Videos[0].DramaID != fakeDramaID || !ex.Videos[0].HasPlay {
			t.Fatalf("episode 1 = %+v", ex.Videos[0])
		}
		if !ex.Videos[4].Paid || ex.Videos[4].HasPlay || !ex.Videos[5].Paid {
			t.Fatalf("paid episodes = %+v / %+v", ex.Videos[4], ex.Videos[5])
		}
		row, found := videoMedia(ex.Media, fakeEpisodeID(2))
		if !found || !strings.Contains(row.Cookie, "sessionid=fake-session-id-value-123456") {
			t.Fatalf("episode media cookie = found:%v row:%+v", found, row)
		}
		if _, found := videoMedia(ex.Media, fakeEpisodeID(5)); found {
			t.Fatal("paid episode stored a video media row")
		}
		calls, _ := os.ReadFile(filepath.Join(dir, "calls.log"))
		if !strings.Contains(string(calls), `"mode":"episodes","arg":"`+fakeDramaID+`","useSession":true`) {
			t.Fatalf("episodes worker request missing: %s", calls)
		}
	})

	t.Run("logged out never calls the session worker", func(t *testing.T) {
		cfg, dir := newSessionTestConfig(t)
		if err := os.WriteFile(filepath.Join(dir, "collect.js"), []byte(fakeDramaEpisodesWorker), 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(dir, "login-state.json"), []byte(`{"state":"awaiting"}`), 0o600)
		up, err := NewUpstream(cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer up.Close()
		if _, err := up.CollectDramaEpisodes(context.Background(), fakeDramaID); !errors.Is(err, ErrNotLoggedIn) {
			t.Fatalf("err = %v, want ErrNotLoggedIn", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "calls.log")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("logged-out call started the session worker: %v", err)
		}
	})

	t.Run("expired session reports expired without worker", func(t *testing.T) {
		cfg, dir := newSessionTestConfig(t)
		if err := os.WriteFile(filepath.Join(dir, "collect.js"), []byte(fakeDramaEpisodesWorker), 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(dir, "login-state.json"), []byte(`{"state":"expired"}`), 0o600)
		up, err := NewUpstream(cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer up.Close()
		if _, err := up.CollectDramaEpisodes(context.Background(), fakeDramaID); !errors.Is(err, ErrSessionExpired) {
			t.Fatalf("err = %v, want ErrSessionExpired", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "calls.log")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expired call started the session worker: %v", err)
		}
	})

	t.Run("partial response carries warning and total", func(t *testing.T) {
		cfg, dir := newSessionTestConfig(t)
		if err := os.WriteFile(filepath.Join(dir, "collect.js"), []byte(fakeDramaEpisodesWorker), 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(dir, "login-state.json"), []byte(`{"state":"active"}`), 0o600)
		_ = os.WriteFile(filepath.Join(dir, "partial-once"), []byte("1"), 0o600)
		up, err := NewUpstream(cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer up.Close()
		ex, err := up.CollectDramaEpisodes(context.Background(), fakeDramaID)
		if err != nil {
			t.Fatal(err)
		}
		if len(ex.Videos) != 3 || ex.Total != 6 || !ex.Incomplete || !strings.Contains(ex.Warning, "3 of 6") {
			t.Fatalf("partial = videos:%d total:%d incomplete:%v warning:%q", len(ex.Videos), ex.Total, ex.Incomplete, ex.Warning)
		}
	})
}

func TestDramaEpisodesResolveAPIAndPlayer(t *testing.T) {
	const total = 116
	env := newDramaTestEnv(t, total)
	mediaCookie, _ := newMediaSession(t, env.st, "drama-watch")
	authHdr := map[string]string{"Cookie": mediaCookie.String()}

	resolveURL := env.app.URL + "/resolve?url=" + url.QueryEscape("https://www.tiktok.com/@skybridgetv_ca_01/video/"+fakeVideoID)
	resp, body := httpGetNoFollow(t, resolveURL, nil)
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/watch/"+fakeVideoID {
		t.Fatalf("/resolve = status:%d location:%q body=%s", resp.StatusCode, resp.Header.Get("Location"), body[:min(len(body), 300)])
	}
	resp, body = httpGet(t, env.app.URL+"/watch/"+fakeVideoID, authHdr)
	html := string(body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/watch status = %d body=%s", resp.StatusCode, html[:min(len(html), 300)])
	}
	for _, want := range []string{
		`id="watchRoot"`,
		`data-id="` + fakeVideoID + `"`,
		`id="watchVideo"`,
		`src="/s/v/` + fakeVideoID + `?`,
		`poster="/s/c/` + fakeVideoID + `"`,
		`data-drama="` + fakeDramaID + `"`,
		`data-title="` + fakeDramaName + `"`,
		`data-episode="1"`,
		`data-total="116"`,
		`data-act="episodes"`,
		`data-act="next"`,
		`href="/watch/` + fakeEpisodeID(2) + `"`,
		`aria-label="Episodes"`,
		`class="watchcenter"`,
		`<a class="centerbtn" href="/watch/` + fakeEpisodeID(2) + `" data-act="next"`,
		`id="episodeSheet"`,
		`id="episodeList"`,
		`data-episode="116"`,
		`aria-label="Episode 5, paid episode, skipped"`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("/watch HTML missing %q", want)
		}
	}
	if strings.Contains(html, "Paid episode — skipped") {
		t.Fatal("episode 1 unexpectedly rendered as paid")
	}

	resp, body = httpGet(t, env.app.URL+"/api/episodes/"+fakeVideoID, authHdr)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/api/episodes status = %d body=%s", resp.StatusCode, body)
	}
	var apiResp struct {
		OK     bool        `json:"ok"`
		Series DramaSeries `json:"series"`
		Error  string      `json:"error"`
	}
	if err := json.Unmarshal(body, &apiResp); err != nil {
		t.Fatal(err)
	}
	ds := apiResp.Series
	if !apiResp.OK || ds.ID != dramaSeriesID(fakeDramaID) || ds.Source != "drama" || ds.Total != 116 || len(ds.Parts) != 116 {
		t.Fatalf("episode API = ok:%v id:%s source:%s total:%d parts:%d err:%s", apiResp.OK, ds.ID, ds.Source, ds.Total, len(ds.Parts), apiResp.Error)
	}
	if ds.Title != fakeDramaName || ds.PaidParts != 2 || ds.HasMore || ds.Note != "" {
		t.Fatalf("series flags = title:%q paid:%d more:%v note:%q", ds.Title, ds.PaidParts, ds.HasMore, ds.Note)
	}
	for i, p := range ds.Parts {
		want := i + 1
		if p.Number != want || p.Label != "Episode "+strconv.Itoa(want) || p.Video.ID != fakeEpisodeID(want) {
			t.Fatalf("part[%d] = %+v", i, p)
		}
	}
	ep2 := ds.Parts[1]
	if ep2.Video.Paid || !ep2.Video.HasPlay || !strings.HasPrefix(ep2.Video.Play, "/s/v/"+ep2.Video.ID+"?") {
		t.Fatalf("episode 2 = %+v", ep2.Video)
	}
	for _, n := range []int{5, 6} {
		p := ds.Parts[n-1]
		if !p.Video.Paid || p.Video.HasPlay || p.Video.Play != "" {
			t.Fatalf("paid episode %d = %+v", n, p.Video)
		}
	}
	if workerCallCount(t, env.dir, "episodes") != 1 {
		t.Fatalf("episodes worker calls = %d, want 1", workerCallCount(t, env.dir, "episodes"))
	}

	// Episode media rows exist for free episodes and never for paid ones.
	if row, ok, err := env.st.MediaGet("v:" + fakeEpisodeID(2)); err != nil || !ok || !strings.HasPrefix(row.URL, env.upstream.URL+"/video/") {
		t.Fatalf("episode 2 media row ok=%v err=%v row=%+v", ok, err, row)
	}
	if row, ok, err := env.st.MediaGet("v:" + fakeEpisodeID(5)); err != nil || ok {
		t.Fatalf("paid episode media row ok=%v err=%v row=%+v", ok, err, row)
	}
	var cachedVideo Video
	if _, fresh, ok, err := env.st.CacheGet("video:"+fakeEpisodeID(2), &cachedVideo); err != nil || !ok || !fresh || cachedVideo.Play != "/s/v/"+fakeEpisodeID(2) || !cachedVideo.DramaChecked {
		t.Fatalf("cached episode 2 = ok:%v fresh:%v err:%v video:%+v", ok, fresh, err, cachedVideo)
	}
	var cachedSeries DramaSeries
	if _, fresh, ok, err := env.st.CacheGet("series:"+ds.ID, &cachedSeries); err != nil || !ok || !fresh || len(cachedSeries.Parts) != 116 {
		t.Fatalf("cached series = ok:%v fresh:%v err:%v parts:%d", ok, fresh, err, len(cachedSeries.Parts))
	}

	// Picking episode 2 loads its episode page from the cached video/media rows.
	videoCallsBefore := workerCallCount(t, env.dir, "video")
	resolveEp2 := env.app.URL + "/resolve?url=" + url.QueryEscape("https://www.tiktok.com/@skybridgetv_ca_01/video/"+fakeEpisodeID(2))
	resp, _ = httpGetNoFollow(t, resolveEp2, nil)
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/watch/"+fakeEpisodeID(2) {
		t.Fatalf("episode 2 resolve = status:%d location:%q", resp.StatusCode, resp.Header.Get("Location"))
	}
	resp, body = httpGet(t, env.app.URL+"/watch/"+fakeEpisodeID(2), authHdr)
	html2 := string(body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("episode 2 watch status = %d", resp.StatusCode)
	}
	for _, want := range []string{
		`id="watchRoot"`,
		`data-id="` + fakeEpisodeID(2) + `"`,
		`src="/s/v/` + fakeEpisodeID(2) + `?`,
		`data-episode="2"`,
		`data-total="116"`,
		`data-act="episodes"`,
		`class="epbtn current" href="/watch/` + fakeEpisodeID(2) + `" data-episode="2" aria-current="true"`,
	} {
		if !strings.Contains(html2, want) {
			t.Fatalf("episode 2 watch HTML missing %q", want)
		}
	}
	if got := workerCallCount(t, env.dir, "video"); got != videoCallsBefore {
		t.Fatalf("cached episode 2 triggered %d extra video collector calls", got-videoCallsBefore)
	}

	resp, body = httpGet(t, env.app.URL+env.mediaPath(t, fakeEpisodeID(2)), env.mediaHeaders(t, map[string]string{"Range": "bytes=0-1023"}))
	if resp.StatusCode != http.StatusPartialContent || resp.Header.Get("Content-Type") != "video/mp4" || resp.Header.Get("Content-Range") != "bytes 0-1023/4096" || len(body) != 1024 {
		t.Fatalf("episode 2 media status=%d type=%q range=%q len=%d", resp.StatusCode, resp.Header.Get("Content-Type"), resp.Header.Get("Content-Range"), len(body))
	}

	// Paid episode link redirects to the locked watch page with no video or play route.
	resolvePaid := env.app.URL + "/resolve?url=" + url.QueryEscape("https://www.tiktok.com/@skybridgetv_ca_01/video/"+fakeEpisodeID(5))
	resp, _ = httpGetNoFollow(t, resolvePaid, nil)
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/watch/"+fakeEpisodeID(5) {
		t.Fatalf("paid resolve = status:%d location:%q", resp.StatusCode, resp.Header.Get("Location"))
	}
	resp, body = httpGet(t, env.app.URL+"/watch/"+fakeEpisodeID(5), authHdr)
	paidHTML := string(body)
	if resp.StatusCode != http.StatusOK || !strings.Contains(paidHTML, "Paid episode — skipped") || !strings.Contains(paidHTML, "never streamed") || strings.Contains(paidHTML, `data-play=`) {
		t.Fatalf("paid episode page status=%d html=%s", resp.StatusCode, paidHTML[:min(len(paidHTML), 500)])
	}
	for _, forbidden := range []string{`<video`, `id="watchVideo"`, `watchScrub`, `/s/v/` + fakeEpisodeID(5)} {
		if strings.Contains(paidHTML, forbidden) {
			t.Fatalf("paid watch page leaked %q", forbidden)
		}
	}
	if resp, _ := httpGet(t, env.app.URL+env.mediaPath(t, fakeEpisodeID(5)), env.mediaHeaders(t, map[string]string{"Range": "bytes=0-1023"})); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("paid episode media status = %d, want 404", resp.StatusCode)
	}

	// The full series page lists all 116 episodes with the selector control.
	resp, body = httpGet(t, env.app.URL+"/series/"+ds.ID, nil)
	seriesHTML := string(body)
	if resp.StatusCode != http.StatusOK || strings.Count(seriesHTML, `<article class="slide`) != 116 || !strings.Contains(seriesHTML, `data-part="116"`) || !strings.Contains(seriesHTML, `data-label="Episode 116"`) || !strings.Contains(seriesHTML, `data-act="episodes"`) {
		t.Fatalf("series page status=%d slides=%d selector=%v", resp.StatusCode, strings.Count(seriesHTML, `<article class="slide`), strings.Contains(seriesHTML, `data-act="episodes"`))
	}

	// Non-drama video API stays a clear 404 instead of inventing an episode list.
	resp, body = httpGet(t, env.app.URL+"/api/episodes/"+fakeNonDrama, authHdr)
	if resp.StatusCode != http.StatusNotFound || !strings.Contains(string(body), "not part of a drama series") {
		t.Fatalf("non-drama API status=%d body=%s", resp.StatusCode, body)
	}
}

func TestDramaEpisodesPartialThenRetry(t *testing.T) {
	env := newDramaTestEnv(t, 116)
	mediaCookie, _ := newMediaSession(t, env.st, "drama-api")
	authHdr := map[string]string{"Cookie": mediaCookie.String()}
	if err := os.WriteFile(filepath.Join(env.dir, "partial-once"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	resolveURL := env.app.URL + "/resolve?url=" + url.QueryEscape("https://www.tiktok.com/@skybridgetv_ca_01/video/"+fakeVideoID)
	if resp, _ := httpGetNoFollow(t, resolveURL, nil); resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/watch/"+fakeVideoID {
		t.Fatalf("resolve status=%d location=%q", resp.StatusCode, resp.Header.Get("Location"))
	}

	fetchSeries := func(refresh bool) (int, DramaSeries, string) {
		u := env.app.URL + "/api/episodes/" + fakeVideoID
		if refresh {
			u += "?refresh=1"
		}
		resp, body := httpGet(t, u, authHdr)
		var out struct {
			OK     bool        `json:"ok"`
			Series DramaSeries `json:"series"`
			Error  string      `json:"error"`
		}
		_ = json.Unmarshal(body, &out)
		return resp.StatusCode, out.Series, out.Error
	}

	status, partial, _ := fetchSeries(false)
	if status != http.StatusOK || len(partial.Parts) != 3 || partial.Total != 116 || !partial.HasMore || !strings.Contains(partial.Note, "3 of 116") {
		t.Fatalf("partial API status=%d parts=%d total=%d more=%v note=%q", status, len(partial.Parts), partial.Total, partial.HasMore, partial.Note)
	}
	if workerCallCount(t, env.dir, "episodes") != 1 {
		t.Fatalf("episodes calls after partial = %d, want 1", workerCallCount(t, env.dir, "episodes"))
	}
	status, again, _ := fetchSeries(false)
	if status != http.StatusOK || len(again.Parts) != 3 || workerCallCount(t, env.dir, "episodes") != 1 {
		t.Fatalf("cached partial changed: status=%d parts=%d calls=%d", status, len(again.Parts), workerCallCount(t, env.dir, "episodes"))
	}
	status, full, errMsg := fetchSeries(true)
	if status != http.StatusOK || errMsg != "" || len(full.Parts) != 116 || full.Total != 116 || full.HasMore || full.Note != "" {
		t.Fatalf("retry full API status=%d parts=%d total=%d more=%v note=%q err=%q", status, len(full.Parts), full.Total, full.HasMore, full.Note, errMsg)
	}
	if workerCallCount(t, env.dir, "episodes") != 2 {
		t.Fatalf("episodes calls after retry = %d, want 2", workerCallCount(t, env.dir, "episodes"))
	}
	if _, ok, _ := env.st.MediaGet("v:" + fakeEpisodeID(116)); !ok {
		t.Fatal("retry did not cache media for episode 116")
	}
}

// TestAPIEpisodesRejectsDramaID: a drama id is not an episode id. It must answer from the
// local catalog at once instead of asking upstream, which took 15 s and ended in a 502.
func TestAPIEpisodesRejectsDramaID(t *testing.T) {
	env := newDramaTestEnv(t, 3)
	const dramaID = "7715233405928641556"
	if _, err := env.st.CatalogPut(Drama{ID: dramaID, Title: "A Drama, Not An Episode"}, "test", 0); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	mediaCookie, _ := newMediaSession(t, env.st, "drama-reject")
	resp, body := httpGet(t, env.app.URL+"/api/episodes/"+dramaID, map[string]string{"Cookie": mediaCookie.String()})
	waited := time.Since(start)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d body = %s, want 404", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), "not part of a drama series") {
		t.Fatalf("body = %s", body)
	}
	if waited > time.Second {
		t.Fatalf("took %v for a known drama id; it should not touch upstream", waited)
	}
	calls, _ := os.ReadFile(filepath.Join(env.dir, "calls.log"))
	if strings.Contains(string(calls), dramaID) {
		t.Fatalf("upstream was asked about a drama id: %s", calls)
	}
}
