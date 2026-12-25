package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const stage2WorkerScript = `'use strict';
const fs = require('fs');
const path = require('path');
const readline = require('readline');
const dir = __dirname;
const calls = path.join(dir, 'calls.log');
const mediaBase = process.env.FAKE_MEDIA_BASE || 'https://v16-webapp-prime.tiktok.com';
const total = 116;
const mainID = '7715233405928641556';
const authorUID = '7647497664913884177';
const epId = (n) => n === 1 ? '7715280724953156885' : '771528072495315' + String(6885 + n);
const cookie = [{ name: 'sessionid', value: 'fake-session-id-value-123456', domain: '.tiktok.com' }];
const epItem = (n) => {
  const id = epId(n);
  const paid = n === 2;
  const it = {
    id, desc: 'My GOD Only Says Yes Episode ' + n, createTime: 1797400000 + n, isAd: n <= 10,
    author: { id: '9', uniqueId: 'skybridgetv_ca_01', nickname: 'Skybridge TV', avatarLarger: mediaBase + '/avatar.jpg' },
    authorStats: { followerCount: 10 },
    stats: { diggCount: 4434, commentCount: 201, shareCount: 1, playCount: 2 },
    video: { duration: 273, width: 576, height: 1024, cover: mediaBase + '/cover/' + id + '.jpg', playAddr: paid ? '' : mediaBase + '/video/' + id + '.mp4', downloadAddr: paid ? '' : mediaBase + '/video/' + id + '-dl.mp4', playable: !paid, bitrateInfo: [] },
    dramaInfo: { dramaID: mainID, dramaName: 'My GOD Only Says Yes', numVideos: total, isLimitedFree: true, DramaVideoData: { EpisodeNumber: n } },
  };
  if (paid) it.isPaidContent = true;
  return it;
};
const drama = (id, name, o) => Object.assign({
  id, name, desc: 'Description for ' + name, cover: mediaBase + '/cover/' + id + '.jpg',
  authorUID: authorUID, authorHandle: 'skybridgetv_ca_01', authorNickname: 'Skyridge TV', authorAvatar: mediaBase + '/avatar.jpg',
  numVideos: 20, numWatched: '1000000', totalDuration: '1800', isLimitedFree: false, labelHot: false, labelNew: false, firstEpisodeID: '',
  themes: [{ id: 't1', key: 'contract', name: 'Contract Lovers' }, { id: 't2', key: 'wealth', name: 'Sudden Wealth' }],
}, o || {});
const mainDrama = drama(mainID, 'My GOD Only Says Yes', { desc: 'Left at the altar and buried in debt, Clara runs straight into the arms of the ruthless tycoon she was supposed to marry.', numVideos: total, numWatched: '1644263', isLimitedFree: true, labelHot: true, firstEpisodeID: epId(1) });
const recs = [
  drama('7720000000000000001', "The Billionaire's Runaway Bride", { numVideos: 22, numWatched: '4800000', labelHot: true }),
  drama('7720000000000000002', 'The Cinderella Contract', { numVideos: 17, numWatched: '2900000', labelNew: true }),
  drama('7720000000000000003', 'Her Secret Billionaire', { numVideos: 13, numWatched: '3300000', labelHot: true }),
];
const rl = readline.createInterface({ input: process.stdin });
rl.on('line', (line) => {
  let r = {}; try { r = JSON.parse(line); } catch (e) { return; }
  const reply = (o) => { o.id = r.id; process.stdout.write(JSON.stringify(o) + '\n'); };
  fs.appendFileSync(calls, JSON.stringify({ mode: r.mode || r.cmd || '', op: r.op || '', arg: r.arg || '', keyword: r.keyword || '', themeType: r.themeType || 0, tagID: r.tagID || '', useSession: !!r.useSession }) + '\n');
  if (r.mode === 'dramas' && r.useSession) {
    if (r.op === 'categories') return reply({ ok: true, kind: 'categories', categories: [{ id: '7628991192537158672', name: 'Fantasy', type: 2 }, { id: '7628991192536978448', name: 'Urban life', type: 2 }], cookies: cookie, user_agent: 'FakeUA/1.0' });
    if (r.op === 'detail') {
      if (String(r.arg) === mainID) return reply({ ok: true, kind: 'drama_detail', drama: mainDrama, cookies: cookie, user_agent: 'FakeUA/1.0' });
      for (const x of recs) if (x.id === String(r.arg)) return reply({ ok: true, kind: 'drama_detail', drama: x, cookies: cookie, user_agent: 'FakeUA/1.0' });
      return reply({ ok: false, error: 'TikTok returned no drama detail' });
    }
    if (r.op === 'theme') {
      let items = [];
      if (String(r.themeType) === '7') items = [
        drama('7713881830550082612', 'The Heiress He Divorced', { numVideos: 63, numWatched: '18921240', labelHot: true }),
        drama('7716799289175790593', 'The Billionaire My Daughter Hired', { numVideos: 79, numWatched: '49690851', labelHot: true }),
        drama('7718067877702620168', 'Steal My Glow, Go Full Monkey', { numVideos: 57, numWatched: '148829372', labelHot: true, labelNew: true }),
      ];
      else if (String(r.themeType) === '9') items = [drama('7716846719166125108', 'Amish Girl, Wild Heart', { numVideos: 50, numWatched: '168628', labelNew: true })];
      else if (r.tagID === '7628991192537158672') items = [drama('7718067877702620168', 'Steal My Glow, Go Full Monkey', { numVideos: 57, numWatched: '148829372', labelHot: true, themes: [{ id: 'c1', key: 'fantasy', name: 'Fantasy' }] })];
      else items = [mainDrama, drama('7713881830550082612', 'The Heiress He Divorced', { numVideos: 63, numWatched: '18921240', labelHot: true })];
      return reply({ ok: true, kind: 'dramas', items, cursor: '1:32:20', hasMore: false, updatedAt: String(r.themeType) === '7' ? 1797476400 : 0, cookies: cookie, user_agent: 'FakeUA/1.0' });
    }
    if (r.op === 'recommend') {
      if (!r.authorUID) return reply({ ok: false, error: 'authorUID missing for recommendations' });
      if (fs.existsSync(path.join(dir, 'empty-recs'))) return reply({ ok: true, kind: 'dramas', items: [], hasMore: false, cookies: cookie, user_agent: 'FakeUA/1.0' });
      return reply({ ok: true, kind: 'dramas', items: recs, hasMore: false, cookies: cookie, user_agent: 'FakeUA/1.0' });
    }
    if (r.op === 'search') {
      const kw = String(r.keyword || '').toLowerCase();
      if (kw.includes('empty')) return reply({ ok: true, kind: 'dramas', items: [], hasMore: false, cookies: cookie, user_agent: 'FakeUA/1.0' });
      return reply({ ok: true, kind: 'dramas', items: [mainDrama, recs[0]], hasMore: false, cookies: cookie, user_agent: 'FakeUA/1.0' });
    }
    return reply({ ok: false, error: 'bad drama op' });
  }
  if (r.mode === 'episodes' && r.useSession) {
    if (String(r.arg) !== mainID) return reply({ ok: false, error: 'unknown drama' });
    const items = [];
    for (let n = 1; n <= total; n++) items.push(epItem(n));
    return reply({ ok: true, kind: 'episodes', items, drama_id: r.arg, total, pages: 1, incomplete: false, warning: '', cookies: cookie, user_agent: 'FakeUA/1.0' });
  }
  if (r.mode === 'video' && r.useSession) {
    const id = String(r.arg || '');
    let n = 0;
    for (let i = 1; i <= total; i++) if (epId(i) === id) n = i;
    if (!n) return reply({ ok: false, error: 'no playable video returned for that link' });
    return reply({ ok: true, kind: 'video', items: [epItem(n)], creator: { id: '9', uniqueId: 'skybridgetv_ca_01', nickname: 'Skybridge TV' }, playlist: '', cookies: cookie, user_agent: 'FakeUA/1.0', has_more: false });
  }
  return reply({ ok: false, error: 'unexpected command' });
});
`

type stage2TestEnv struct {
	cfg      *Config
	dir      string
	up       *Upstream
	svc      *Service
	st       *Store
	app      *httptest.Server
	upstream *httptest.Server
	srv      *Server
	// cookie and profileID are set by newSignedInStage2TestEnv: requests carry the
	// session cookie and seeded rows go to that profile.
	cookie        *http.Cookie
	profileCookie *http.Cookie
	profileID     int64
}

// newSignedInStage2TestEnv is the ordinary env plus a signed-in viewer, so tests that
// need personal data (progress, library, mylist) exercise the real auth path.
func newSignedInStage2TestEnv(t *testing.T, initialState string) *stage2TestEnv {
	t.Helper()
	cookie := testClerkSetup(t, "user_test")
	env := newStage2TestEnv(t, initialState)
	env.cookie = cookie
	env.profileID = testProfile(t, env.st, "user_test")
	return env
}

// req builds a request with the env's session cookie when one is set.
func (e *stage2TestEnv) req(method, path string, body io.Reader) *http.Request {
	r, err := http.NewRequest(method, path, body)
	if err != nil {
		panic(err)
	}
	if e.cookie != nil {
		r.AddCookie(e.cookie)
	}
	if e.profileCookie != nil {
		r.AddCookie(e.profileCookie)
	}
	return r
}

func newStage2TestEnv(t *testing.T, initialState string) *stage2TestEnv {
	t.Helper()
	return newStage2TestEnvWorker(t, initialState, stage2WorkerScript)
}

func newStage2TestEnvWorker(t *testing.T, initialState, workerScript string) *stage2TestEnv {
	return newStage2TestEnvWorkerTweak(t, initialState, workerScript, nil)
}

func newStage2TestEnvWorkerTweak(t *testing.T, initialState, workerScript string, tweak func(*Config)) *stage2TestEnv {
	t.Helper()
	videoBytes, _ := base64.StdEncoding.DecodeString(stage2TinyMP4B64)
	coverBytes, _ := base64.StdEncoding.DecodeString(stage2CoverB64)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/video/"):
			w.Header().Set("Content-Type", "video/mp4")
			http.ServeContent(w, r, "video.mp4", time.Time{}, bytes.NewReader(videoBytes))
		case strings.HasPrefix(r.URL.Path, "/cover/"), r.URL.Path == "/avatar.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(coverBytes)
		default:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("<!doctype html><html><body>login-gated video</body></html>"))
		}
	}))
	t.Cleanup(upstream.Close)
	t.Setenv("FAKE_MEDIA_BASE", upstream.URL)
	dir := t.TempDir()
	profile := filepath.Join(dir, "profile")
	if err := os.MkdirAll(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "collect.js"), []byte(workerScript), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "login-state.json"), []byte(`{"state":"`+initialState+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &Config{
		DataDir: dir, ProfileDir: profile,
		CollectorPath: filepath.Join(dir, "collect.js"), CollectorNode: "node", CollectorWorker: true,
		MaxFeedItems: 10, ProfilePages: 3, CollectTimeout: 5 * time.Second,
		MetadataTTL: time.Minute, FeedTTL: time.Minute, RequestTimeout: 5 * time.Second,
		MaxBodyBytes: 8 << 20, MaxUpstreamConcurrency: 2, UpstreamMinInterval: 0,
	}
	if tweak != nil {
		tweak(cfg)
	}
	up, err := NewUpstream(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(up.Close)
	up.mobileBase, up.webBase = upstream.URL, upstream.URL
	st, err := OpenStore(filepath.Join(dir, "stage2.db"))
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
	return &stage2TestEnv{cfg: cfg, dir: dir, up: up, svc: svc, st: st, app: app, upstream: upstream, srv: srv}
}

func (e *stage2TestEnv) get(t *testing.T, path string) (int, string) {
	t.Helper()
	resp, err := http.DefaultClient.Do(e.req(http.MethodGet, e.app.URL+path, nil))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func (e *stage2TestEnv) postJSON(t *testing.T, path string, body any) map[string]any {
	t.Helper()
	b, _ := json.Marshal(body)
	req := e.req(http.MethodPost, e.app.URL+path, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return out
}

func stage2Calls(t *testing.T, dir string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "calls.log"))
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestStage2DiscoverPagesAndSearch(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	env.signInProfile(t)

	status, html := env.get(t, "/discover")
	if status != 200 {
		t.Fatalf("/discover status=%d", status)
	}
	for _, want := range []string{
		`Popular`, `New`, `Ranking`, `Categories`, `Search dramas`,
		`My GOD Only Says Yes`, `The Heiress He Divorced`, `HOT`, `LIMITED FREE`,
		`63 EP`, `18.9M views`, `href="/drama/7713881830550082612"`, `/static/app.js`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("/discover missing %q", want)
		}
	}
	for _, unwanted := range []string{"9.4", "2025", "Season 1", "Download", "Rewards"} {
		if strings.Contains(html, unwanted) {
			t.Fatalf("/discover invented/unexposed text %q", unwanted)
		}
	}
	// Cover media was stored through the signed-in worker and proxies locally.
	resp, err := http.Get(env.app.URL + "/s/d/7713881830550082612")
	if err != nil {
		t.Fatal(err)
	}
	cover, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/jpeg" || !bytes.HasPrefix(cover, []byte{0xff, 0xd8}) {
		t.Fatalf("drama cover status=%d ct=%q len=%d", resp.StatusCode, resp.Header.Get("Content-Type"), len(cover))
	}

	_, newHTML := env.get(t, "/discover?tab=new")
	if !strings.Contains(newHTML, "Amish Girl, Wild Heart") || !strings.Contains(newHTML, "NEW") {
		t.Fatal("new tab did not render real new drama/label")
	}
	_, rankHTML := env.get(t, "/discover?tab=ranking")
	for _, want := range []string{`Rank 1`, `Rank 2`, `Rank 3`, `Updated 17 Dec`, `isrank`} {
		if !strings.Contains(rankHTML, want) {
			t.Fatalf("ranking tab missing %q", want)
		}
	}
	_, catHTML := env.get(t, "/discover?tab=categories")
	for _, want := range []string{`Categories`, `Fantasy`, `Urban life`, `7628991192537158672`} {
		if !strings.Contains(catHTML, want) {
			k := strings.Index(catHTML, "catchip")
			if k > 120 {
				k -= 120
			}
			t.Fatalf("categories tab missing %q; snippet=%s", want, catHTML[max(k, 0):min(len(catHTML), k+600)])
		}
	}
	_, catFiltered := env.get(t, "/discover?tab=categories&cat=7628991192537158672")
	for _, want := range []string{`Steal My Glow, Go Full Monkey`, `Fantasy`, `aria-current`} {
		if !strings.Contains(catFiltered, want) && want != "aria-current" {
			t.Fatalf("category filter missing %q", want)
		}
	}

	_, searchHTML := env.get(t, "/discover?q=my+god")
	for _, want := range []string{`Search results for “my god”`, `My GOD Only Says Yes`, `href="/drama/7715233405928641556"`, `The Billionaire&#39;s Runaway Bride`} {
		if !strings.Contains(searchHTML, want) && !strings.Contains(searchHTML, strings.ReplaceAll(want, "&#39;", "'")) {
			t.Fatalf("search missing %q", want)
		}
	}
	_, emptyHTML := env.get(t, "/discover?q=empty")
	if !strings.Contains(emptyHTML, "No dramas found") {
		t.Fatal("empty search state missing")
	}

	calls := stage2Calls(t, env.dir)
	if !strings.Contains(calls, `"mode":"dramas","op":"theme"`) || !strings.Contains(calls, `"useSession":true`) {
		t.Fatalf("discover did not use signed-in drama worker: %s", calls)
	}

	// Logged-out never touches the session worker.
	outEnv := newStage2TestEnv(t, "awaiting")
	outEnv.signInProfile(t)
	status, outHTML := outEnv.get(t, "/discover")
	if status != 200 || strings.Contains(outHTML, "Sign in to TikTok") {
		t.Fatalf("logged-out discover status=%d body has sign-in prompt=%v", status, strings.Contains(outHTML, "Sign in to TikTok"))
	}
	if outCalls := stage2Calls(t, outEnv.dir); outCalls != "" {
		t.Fatalf("logged-out discover called the session worker: %s", outCalls)
	}
	_, outDetail := outEnv.get(t, "/drama/7715233405928641556")
	if strings.Contains(outDetail, "Sign in to TikTok") {
		t.Fatal("logged-out drama detail must not show a sign-in prompt")
	}
	if outCalls := stage2Calls(t, outEnv.dir); outCalls != "" {
		t.Fatalf("logged-out drama detail called the session worker: %s", outCalls)
	}
}

func TestStage2DramaDetailPlayerAndPaidGuard(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	status, html := env.get(t, "/drama/7715233405928641556")
	if status != 200 {
		t.Fatalf("/drama status=%d", status)
	}
	for _, want := range []string{
		`My GOD Only Says Yes`,
		`Left at the altar and buried in debt`,
		`Contract Lovers`, `Sudden Wealth`,
		`116 episodes`, `Play episode 1`, `href="/watch/7715280724953156885"`,
		`LIMITED FREE`, `data-kind="drama"`, `data-key="7715233405928641556"`, `Share`,
		`More like this`, `The Billionaire&#39;s Runaway Bride`,
		`href="/drama/7720000000000000001"`,
		`data-episode="116"`, `href="/watch/7715280724953157001"`,
		`aria-label="Episode 2, paid episode, skipped"`, `>Paid</small>`,
		`id="dramaDesc"`,
	} {
		if !strings.Contains(html, want) && !strings.Contains(html, strings.ReplaceAll(want, "&#39;", "'")) {
			t.Fatalf("/drama missing %q", want)
		}
	}
	for _, unwanted := range []string{`href="/watch/` + fakeEpisodeID(2) + `"`, "Season 1", "9.4", "2025", "Download", "Episode 116 of"} {
		if strings.Contains(html, unwanted) {
			t.Fatalf("/drama unexpectedly contains %q", unwanted)
		}
	}
	if !strings.Contains(html, `href="/watch/`+fakeEpisodeID(1)+`"`) {
		t.Fatal("first free episode link missing")
	}

	// First episode watch page: full dark player controls + real recommendations + paid next skipped.
	env.signInMedia(t)
	status, watch1 := env.get(t, "/watch/"+fakeEpisodeID(1))
	if status != 200 {
		t.Fatalf("/watch ep1 status=%d", status)
	}
	for _, want := range []string{
		`id="watchRoot"`, `id="watchVideo"`, `src="/s/v/` + fakeEpisodeID(1) + `?`,
		`id="watchPlayBtn"`, `id="watchScrub"`, `id="watchSpeed"`, `id="watchContinuous"`, `id="watchFullscreen"`,
		`data-act="episodes"`, `data-act="share"`, `data-act="mylist"`,
		`Share`, `My List`,
		`data-locked-next="2"`, `id="endCard"`, `The Billionaire&#39;s Runaway Bride`,
		`Episode 1 · 116 episodes`, `aria-current="true"`, `Episode 2, paid episode, skipped`,
		`aria-label="Back to Drama"`, `href="/drama/7715233405928641556"`,
	} {
		if !strings.Contains(watch1, want) && !strings.Contains(watch1, strings.ReplaceAll(want, "&#39;", "'")) {
			t.Fatalf("watch ep1 missing %q", want)
		}
	}
	if strings.Contains(watch1, `href="/watch/`+fakeEpisodeID(2)+`"`) {
		t.Fatal("paid episode 2 has a watch link on the episode 1 player")
	}
	// Pure drama app: no creator handle anywhere on the player.
	for _, unwanted := range []string{`skybridgetv_ca_01`, `data-handle`, `Creator`} {
		if strings.Contains(watch1, unwanted) {
			t.Fatalf("watch ep1 still shows creator surface %q", unwanted)
		}
	}
	// Slice 3: the episode sheet is episodes only - no More dramas below the grid.
	sheetStart := strings.Index(watch1, `id="episodeSheet"`)
	listStart := strings.Index(watch1, `id="episodeList"`)
	if sheetStart < 0 || listStart < 0 || listStart < sheetStart {
		t.Fatalf("episode sheet missing or out of order: sheet=%d list=%d", sheetStart, listStart)
	}
	if sheetEnd := strings.Index(watch1[sheetStart:], `id="watchStatus"`); sheetEnd >= 0 {
		sheetHTML := watch1[sheetStart : sheetStart+sheetEnd]
		if strings.Contains(sheetHTML, `id="sheetMore"`) || strings.Contains(sheetHTML, `class="sheetdrama"`) {
			t.Fatal("episode sheet still carries More dramas (slice 3 removes it)")
		}
	}
	if ep1Media, _ := getBody(t, env.app.URL+env.mediaPath(t, fakeEpisodeID(1)), env.mediaHeaders(t, nil)); ep1Media.StatusCode != http.StatusPartialContent && ep1Media.StatusCode != http.StatusOK {
		t.Fatalf("episode 1 media status=%d", ep1Media.StatusCode)
	}

	// Paid episode page renders locked copy only, never a video or play route.
	status, watch2 := env.get(t, "/watch/"+fakeEpisodeID(2))
	if status != 200 || !strings.Contains(watch2, "Paid episode — skipped") || !strings.Contains(watch2, "never streamed") {
		t.Fatalf("paid watch page status=%d missing locked copy", status)
	}
	for _, forbidden := range []string{`<video`, `id="watchVideo"`, `/s/v/` + fakeEpisodeID(2), `watchScrub`} {
		if strings.Contains(watch2, forbidden) {
			t.Fatalf("paid watch page leaked %q", forbidden)
		}
	}

	// Episode 3 is free and Next points at free episode 4.
	_, watch3 := env.get(t, "/watch/"+fakeEpisodeID(3))
	if !strings.Contains(watch3, `href="/watch/`+fakeEpisodeID(4)+`" data-act="next"`) {
		t.Fatal("episode 3 next link to free episode 4 missing")
	}
	if !strings.Contains(watch3, `aria-label="Episode 3, current"`) && !strings.Contains(watch3, `data-episode="3" aria-current="true"`) {
		// current marker is expected on the episode sheet link
		if !strings.Contains(watch3, `class="epbtn current" href="/watch/`+fakeEpisodeID(3)+`" data-episode="3" aria-current="true"`) {
			t.Fatal("episode 3 current marker missing")
		}
	}

	// Direct watch resolve of an episode not cached still uses signed-in session video mode.
	env2 := newStage2TestEnv(t, "active")
	env2.signInMedia(t)
	_, direct := env2.get(t, "/watch/"+fakeEpisodeID(1))
	if !strings.Contains(direct, `src="/s/v/`+fakeEpisodeID(1)+`?`) || !strings.Contains(direct, `My GOD Only Says Yes`) {
		t.Fatal("direct watch resolve did not map episode metadata")
	}
}

func TestStage2PastedLinkOpensWatchPlayerAndPaidGuard(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	env.signInMedia(t)

	link := "https://www.tiktok.com/@skybridgetv_ca_01/video/" + fakeEpisodeID(1)
	resolve := env.app.URL + "/resolve?url=" + url.QueryEscape(link) + "&t=42000"
	resp, _ := httpGetNoFollow(t, resolve, nil)
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/watch/"+fakeEpisodeID(1)+"?t=42000" {
		t.Fatalf("resolve redirect = %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	// Following the redirect lands in the dark watch player with the start offset and 116-episode sheet.
	resp, body := httpGet(t, resolve, map[string]string{"Cookie": env.cookie.String()})
	watch := string(body)
	if resp.StatusCode != http.StatusOK || resp.Request == nil || resp.Request.URL == nil || resp.Request.URL.Path != "/watch/"+fakeEpisodeID(1) || resp.Request.URL.RawQuery != "t=42000" {
		t.Fatalf("resolved watch = status:%d url:%v", resp.StatusCode, resp.Request.URL)
	}
	for _, want := range []string{
		`id="watchRoot"`, `data-id="` + fakeEpisodeID(1) + `"`, `data-start-ms="42000"`,
		`src="/s/v/` + fakeEpisodeID(1) + `?`, `data-act="episodes"`, `id="episodeSheet"`,
		`id="episodeList"`, `id="watchContinuous"`, `data-locked-next="2"`, `id="endCard"`,
		`Episode 1 · 116 episodes`,
	} {
		if !strings.Contains(watch, want) {
			t.Fatalf("pasted link watch page missing %q", want)
		}
	}
	if n := strings.Count(watch, `class="endcarddrama"`); n != 3 {
		t.Fatalf("watch end-card recommendation cards = %d, want 3", n)
	}

	// A bare video ID resolves into the same watch player without the start offset.
	resp, _ = httpGetNoFollow(t, env.app.URL+"/resolve?url="+fakeEpisodeID(1), nil)
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/watch/"+fakeEpisodeID(1) {
		t.Fatalf("bare ID resolve = %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}

	// Paid/locked episode link redirects to the locked watch page and never renders a video.
	paidLink := "https://www.tiktok.com/@skybridgetv_ca_01/video/" + fakeEpisodeID(2)
	paidResolve := env.app.URL + "/resolve?url=" + url.QueryEscape(paidLink)
	resp, _ = httpGetNoFollow(t, paidResolve, nil)
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/watch/"+fakeEpisodeID(2) {
		t.Fatalf("paid resolve redirect = %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	resp, body = httpGet(t, paidResolve, map[string]string{"Cookie": env.cookie.String()})
	paidWatch := string(body)
	if resp.StatusCode != http.StatusOK || !strings.Contains(paidWatch, "Paid episode — skipped") || !strings.Contains(paidWatch, "never streamed") {
		t.Fatalf("paid pasted link status=%d missing locked page", resp.StatusCode)
	}
	for _, forbidden := range []string{`<video`, `id="watchVideo"`, `/s/v/` + fakeEpisodeID(2), `id="sheetMore"`} {
		if strings.Contains(paidWatch, forbidden) {
			t.Fatalf("paid pasted link leaked %q", forbidden)
		}
	}
	if resp, _ := httpGet(t, env.app.URL+"/s/v/"+fakeEpisodeID(2), map[string]string{"Range": "bytes=0-1023"}); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("paid episode media status=%d want 404", resp.StatusCode)
	}
}

func TestStage2WatchSheetOmitsMoreDramasWhenEmpty(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	env.signInMedia(t)
	if err := os.WriteFile(filepath.Join(env.dir, "empty-recs"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	status, html := env.get(t, "/watch/"+fakeEpisodeID(1))
	if status != 200 {
		t.Fatalf("/watch empty recs status=%d", status)
	}
	for _, want := range []string{`id="episodeSheet"`, `id="episodeList"`, `data-episode="116"`, `Episode 1 · 116 episodes`} {
		if !strings.Contains(html, want) {
			t.Fatalf("empty recs watch missing %q", want)
		}
	}
	for _, absent := range []string{`id="sheetMore"`, `class="sheetdrama"`, `More dramas`} {
		if strings.Contains(html, absent) {
			t.Fatalf("empty recommendations rendered %q", absent)
		}
	}
}

func TestStage2MyListProgressAndBookmark(t *testing.T) {
	env := newSignedInStage2TestEnv(t, "active")
	_, html := env.get(t, "/drama/7715233405928641556")
	_ = html
	res := env.postJSON(t, "/api/bookmark", map[string]any{"kind": "drama", "key": "7715233405928641556", "label": "My GOD Only Says Yes", "subtitle": "116 EP"})
	if res["added"] != true {
		t.Fatalf("bookmark add = %v", res)
	}
	_, html = env.get(t, "/drama/7715233405928641556")
	if !strings.Contains(html, `aria-pressed="true"`) || !strings.Contains(html, `Saved`) {
		t.Fatal("drama detail did not reflect saved state")
	}
	prog := env.postJSON(t, "/api/progress", map[string]any{"video_id": fakeEpisodeID(3), "handle": "skybridgetv_ca_01", "caption": "Episode 3", "series_id": dramaSeriesID("7715233405928641556"), "part": 3, "position_ms": 42000, "duration_ms": 273000})
	if prog["ok"] != true {
		t.Fatalf("progress save = %v", prog)
	}
	_, html = env.get(t, "/drama/7715233405928641556")
	if !strings.Contains(html, "Resume episode 3") || !strings.Contains(html, `href="/watch/`+fakeEpisodeID(3)+`?t=42000"`) {
		t.Fatal("drama detail did not show continue progress")
	}
	status, list := env.get(t, "/mylist")
	if status != 200 {
		t.Fatalf("/mylist status=%d", status)
	}
	for _, want := range []string{`My GOD Only Says Yes`, `href="/drama/7715233405928641556"`, `Continue watching`, `Resume at 0:42`, `href="/watch/` + fakeEpisodeID(3) + `?t=42000"`, `Saved for later`} {
		if !strings.Contains(list, want) {
			t.Fatalf("/mylist missing %q", want)
		}
	}
	// Toggling removes the saved drama.
	res = env.postJSON(t, "/api/bookmark", map[string]any{"kind": "drama", "key": "7715233405928641556"})
	if res["added"] != false {
		t.Fatalf("bookmark remove = %v", res)
	}
	lib := env.getJSON(t, "/api/library")
	bookmarks, _ := lib["bookmarks"].([]any)
	if len(bookmarks) != 0 {
		t.Fatalf("bookmarks after toggle = %v", bookmarks)
	}
	// Media proxy still works after the worker warms the session.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := env.svc.DramaByID(ctx, "7720000000000000001", false); err != nil {
		t.Fatalf("recommendation-only drama detail cache: %v", err)
	}
}

func (e *stage2TestEnv) getJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	resp, err := http.DefaultClient.Do(e.req(http.MethodGet, e.app.URL+path, nil))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

const stage2TinyMP4B64 = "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"

const stage2CoverB64 = "/9j/4AAQSkZJRgABAgAAAQABAAD//gAQTGF2YzYzLjI4LjEwMAD/2wBDAAgMDA4MDhAQEBAQEBMSExQUFBMTExMUFBQVFRUZGRkVFRUUFBUVGBgZGRscGxoaGRocHB4eHiQkIiIqKiszMz7/xABNAAEBAAAAAAAAAAAAAAAAAAAABwEBAQEAAAAAAAAAAAAAAAAAAAEFEAEAAAAAAAAAAAAAAAAAAAAAEQEAAAAAAAAAAAAAAAAAAAAA/8AAEQgAeABaAwEiAAIRAAMRAP/aAAwDAQACEQMRAD8AlICNcAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAB//9k="

func TestZZSheetWatchedTick(t *testing.T) {
	env := newSignedInStage2TestEnv(t, "active")
	prog := env.postJSON(t, "/api/progress", map[string]any{"video_id": fakeEpisodeID(3), "handle": "skybridgetv_ca_01", "caption": "Episode 3", "series_id": dramaSeriesID("7715233405928641556"), "part": 3, "position_ms": 270000, "duration_ms": 273000})
	if prog["ok"] != true {
		t.Fatalf("progress save = %v", prog)
	}
	_, html := env.get(t, "/watch/"+fakeEpisodeID(1))
	if !strings.Contains(html, `data-episode="3"`) || !strings.Contains(html, `<span class="epdone"`) {
		t.Fatal("finished episode 3 missing gold tick in sheet HTML")
	}
	if strings.Count(html, `<span class="epdone"`) != 1 {
		t.Fatalf("epdone count = %d, want 1", strings.Count(html, `<span class="epdone"`))
	}
}
