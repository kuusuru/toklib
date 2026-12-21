package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

const (
	catalogMainID    = "7715233405928641556"
	catalogPaidID    = "7718000000000000002"
	catalogAmishID   = "7716846719166125108"
	catalogPageTwoID = "7718000000000000001"
)

const catalogWorkerScript = `'use strict';
const fs = require('fs');
const path = require('path');
const readline = require('readline');
const dir = __dirname;
const calls = path.join(dir, 'calls.log');
const mediaBase = process.env.FAKE_MEDIA_BASE || 'https://cdn.example';
const known = {};
const drama = (id, name, o) => {
  const d = Object.assign({
    id, name, desc: 'Real description for ' + name, cover: mediaBase + '/cover/' + id + '.jpg',
    authorUID: '7647497664913884177', authorHandle: 'skybridgetv_ca_01', authorNickname: 'Skybridge TV',
    authorAvatar: mediaBase + '/avatar.jpg', numVideos: 20, numWatched: '1000000', totalDuration: '1800',
    isLimitedFree: false, labelHot: false, labelNew: false, firstEpisodeID: '',
    themes: [{ id: 't1', key: 'contract', name: 'Contract Lovers' }],
  }, o || {});
  known[id] = d;
  return d;
};
const mainDrama = drama('7715233405928641556', 'My GOD Only Says Yes', { numVideos: 116, numWatched: '1644263', labelHot: true, isLimitedFree: true });
const heiress = drama('7713881830550082612', 'The Heiress He Divorced', { numVideos: 63, numWatched: '18921240' });
const amish = drama('7716846719166125108', 'Amish Girl, Wild Heart', { numVideos: 50, numWatched: '168628', labelNew: true });
const billionaire = drama('7716799289175790593', 'The Billionaire My Daughter Hired', { numVideos: 79, numWatched: '49690851', labelHot: true });
const pageTwo = drama('7718000000000000001', 'Catalog Page Two Drama', { numVideos: 12, numWatched: '900000' });
const paid = drama('7718000000000000002', 'Catalog Paid Drama', { numVideos: 5, numWatched: '500000', isPaidContent: true });
const moonA = drama('7719000000000000001', 'Moonlit Contract A', { numVideos: 8, numWatched: '700000' });
const moonB = drama('7719000000000000002', 'Moonlit Contract B', { numVideos: 9, numWatched: '600000' });
const rl = readline.createInterface({ input: process.stdin });
rl.on('line', (line) => {
  let r = {}; try { r = JSON.parse(line); } catch (e) { return; }
  const reply = (o) => { o.id = r.id; process.stdout.write(JSON.stringify(o) + '\n'); };
  fs.appendFileSync(calls, JSON.stringify({ mode: r.mode || r.cmd || '', op: r.op || '', arg: r.arg || '', keyword: r.keyword || '', themeType: r.themeType || 0, tagID: r.tagID || '', cursor: r.cursor || '', offset: r.offset || '', useSession: !!r.useSession }) + '\n');
  if (r.mode === 'dramas' && r.useSession) {
    if (r.op === 'categories') return reply({ ok: true, kind: 'categories', categories: [{ id: '7628991192537158672', name: 'Fantasy', type: 2 }, { id: '7628991192536978448', name: 'Urban life', type: 2 }], cookies: [], user_agent: 'FakeUA/1.0' });
    if (r.op === 'themes') return reply({ ok: true, kind: 'themes', themes: [{ id: 't1', key: 'contract', name: 'Contract Lovers', type: 2 }, { id: 't2', key: 'wealth', name: 'Sudden Wealth', type: 2 }], cookies: [], user_agent: 'FakeUA/1.0' });
    if (r.op === 'theme') {
      const type = String(r.themeType || '10');
      const cursor = Number(r.cursor) || 0;
      const first = type === '9' ? [amish] : type === '7' ? [billionaire] : [mainDrama, heiress];
      const items = cursor === 0 ? first : [pageTwo, paid];
      return reply({ ok: true, kind: 'dramas', items, cursor: String(cursor + 1), hasMore: cursor < 1, updatedAt: type === '7' ? 1797476400 : 0, cookies: [], user_agent: 'FakeUA/1.0' });
    }
    if (r.op === 'detail') {
      const id = String(r.arg);
      const d = known[id] || drama(id, 'Catalog Drama ' + id, { numVideos: 3 });
      return reply({ ok: true, kind: 'drama_detail', drama: d, cookies: [], user_agent: 'FakeUA/1.0' });
    }
    if (r.op === 'recommend') return reply({ ok: true, kind: 'dramas', items: [heiress], hasMore: false, cookies: [], user_agent: 'FakeUA/1.0' });
    if (r.op === 'search') {
      const kw = String(r.keyword || '').toLowerCase();
      const off = Number(r.offset) || 0;
      if (kw.includes('empty')) return reply({ ok: true, kind: 'dramas', items: [], hasMore: false, cookies: [], user_agent: 'FakeUA/1.0' });
      if (kw.includes('moonlit')) {
        const all = [moonA, moonB];
        const page = all.slice(off, off + 1);
        return reply({ ok: true, kind: 'dramas', items: page, cursor: '', hasMore: off + 1 < all.length, cookies: [], user_agent: 'FakeUA/1.0' });
      }
      // Search main drama with intentionally thinner metadata (no episode total) to prove merge.
      const thin = Object.assign({}, mainDrama, { numVideos: 0, desc: '', cover: '' });
      return reply({ ok: true, kind: 'dramas', items: [thin], hasMore: false, cookies: [], user_agent: 'FakeUA/1.0' });
    }
    return reply({ ok: false, error: 'bad drama op' });
  }
  if (r.mode === 'episodes' && r.useSession) {
    const id = String(r.arg);
    const total = id === '7715233405928641556' ? 40 : 3;
    const items = [];
    for (let n = 1; n <= total; n++) {
      const vid = (BigInt(id) + BigInt(n)).toString();
      items.push({ id: vid, desc: 'Episode ' + n, createTime: 1797400000 + n, isAd: false, author: { id: '9', uniqueId: 'skybridgetv_ca_01', nickname: 'Skybridge TV' }, stats: { playCount: 1 }, video: { duration: 30, cover: mediaBase + '/cover/' + vid + '.jpg', playAddr: mediaBase + '/video/' + vid + '.mp4', downloadAddr: mediaBase + '/video/' + vid + '-dl.mp4', bitrateInfo: [] }, dramaInfo: { dramaID: id, dramaName: 'Catalog Drama', numVideos: total, DramaVideoData: { EpisodeNumber: n } } });
    }
    return reply({ ok: true, kind: 'episodes', items, drama_id: id, total, pages: 1, incomplete: false, warning: '', cookies: [], user_agent: 'FakeUA/1.0' });
  }
  if (r.mode === 'video' && r.useSession) {
    const id = String(r.arg);
    const mainId = '7715233405928641556';
    let n = 0;
    try { const d = BigInt(id) - BigInt(mainId); if (d > 0n && d <= 40n) n = Number(d); } catch (e) {}
    const total = n ? 40 : 3;
    const parent = n ? mainId : id;
    return reply({ ok: true, kind: 'video', items: [{ id, desc: 'Episode ' + (n || 1), createTime: 1797400001, isAd: false, author: { id: '9', uniqueId: 'skybridgetv_ca_01', nickname: 'Skybridge TV' }, stats: { playCount: 1 }, video: { duration: 30, cover: mediaBase + '/cover/' + id + '.jpg', playAddr: mediaBase + '/video/' + id + '.mp4', downloadAddr: mediaBase + '/video/' + id + '-dl.mp4', bitrateInfo: [] }, dramaInfo: { dramaID: parent, dramaName: 'My GOD Only Says Yes', numVideos: total, DramaVideoData: { EpisodeNumber: n || 1 } } }], creator: { id: '9', uniqueId: 'skybridgetv_ca_01', nickname: 'Skybridge TV' }, playlist: '', cookies: [], user_agent: 'FakeUA/1.0', has_more: false });
  }
  if (r.mode === 'feed') {
    const id = '7715280724953156885';
    return reply({ ok: true, kind: 'feed', items: [{ id, desc: 'For You clip', createTime: 1797400000, isAd: false, author: { id: '9', uniqueId: 'skybridgetv_ca_01', nickname: 'Skybridge TV' }, stats: { playCount: 1 }, video: { duration: 30, cover: mediaBase + '/cover/' + id + '.jpg', playAddr: mediaBase + '/video/' + id + '.mp4', downloadAddr: mediaBase + '/video/' + id + '-dl.mp4', bitrateInfo: [] } }], creator: { id: '9', uniqueId: 'skybridgetv_ca_01', nickname: 'Skybridge TV' }, playlist: '', cookies: [], user_agent: 'FakeUA/1.0', has_more: false });
  }
  return reply({ ok: false, error: 'unexpected command' });
});
`

func findHomeDrama(list []HomeDrama, id string) (HomeDrama, bool) {
	for _, it := range list {
		if it.ID == id {
			return it, true
		}
	}
	return HomeDrama{}, false
}

func decodeHome(t *testing.T, body []byte) HomeDataResp {
	t.Helper()
	var out HomeDataResp
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestCatalogHubHomeBuildsRealCatalogAndFiltersPaid(t *testing.T) {
	env := newStage2TestEnvWorker(t, "active", catalogWorkerScript)
	// The HQ gate keeps freshly ingested rows off the hub. Publish them, as the scanner
	// or an admin would, wherever this test expects the catalog to be visible.
	publishAll := func() {
		if _, err := env.st.db.Exec(`UPDATE drama_catalog SET hq_status='published'`); err != nil {
			t.Fatal(err)
		}
	}

	// Main "/" is the drama hub shell: Go-rendered page + React island with content-versioned
	// hub assets, no SnapReels template drama titles or placeholder stats.
	status, html := env.get(t, "/")
	if status != 200 {
		t.Fatalf("/ status=%d", status)
	}
	for _, want := range []string{`id="toklib-root"`, `/static/hub/hub.js?v=`, `/static/hub/hub.css?v=`, `/static/app.js?v=`} {
		if !strings.Contains(html, want) {
			t.Fatalf("drama hub missing %q", want)
		}
	}
	for _, unwanted := range []string{"My Alpha, My Mate", "Go VIP", "Cinderella Contract", "9.6", "2025", "18 EP"} {
		if strings.Contains(html, unwanted) {
			t.Fatalf("drama hub contains template placeholder %q", unwanted)
		}
	}

	// /api/home triggers the bounded quick seed, then reports real catalog coverage.
	resp, body := getBody(t, env.app.URL+"/api/home", nil)
	if resp.StatusCode != 200 || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("/api/home status=%d cache=%q", resp.StatusCode, resp.Header.Get("Cache-Control"))
	}
	// The seeded rows entered the HQ gate as ingested. Publish them, as the scanner or
	// an admin would, and rebuild the payload: the hub lists published rows only.
	publishAll()
	env.svc.invalidateHomeCache()
	if resp, body = getBody(t, env.app.URL+"/api/home", nil); resp.StatusCode != 200 {
		t.Fatalf("/api/home after publish status=%d", resp.StatusCode)
	}
	home := decodeHome(t, body)
	if !home.OK {
		t.Fatalf("home = %+v", home)
	}
	if home.Catalog.Total != 5 {
		t.Fatalf("catalog total = %d, want 5 real free dramas (paid filtered)", home.Catalog.Total)
	}
	if home.Catalog.PaidFiltered != 3 {
		t.Fatalf("paid filtered = %d, want 3 explicit paid listing entries", home.Catalog.PaidFiltered)
	}
	if home.Catalog.Ranked != 2 || home.Catalog.Hot != 2 || home.Catalog.New != 1 || home.Catalog.LimitedFree != 1 {
		t.Fatalf("catalog flags = %+v", home.Catalog)
	}
	if home.Catalog.Pages.Theme != 6 || len(home.Categories) != 2 || home.Catalog.CategoriesCount != 2 {
		t.Fatalf("catalog pages/categories = %+v cats=%d", home.Catalog.Pages, len(home.Categories))
	}
	if home.HotSource != "ranking" || len(home.Hot) != 2 || home.Hot[0].ID != "7716799289175790593" || home.Hot[0].Rank != 1 {
		t.Fatalf("what's hot = source:%q items:%+v", home.HotSource, home.Hot)
	}
	if _, ok := findHomeDrama(home.Hot, catalogPaidID); ok {
		t.Fatal("explicit paid drama leaked into What's Hot")
	}
	if len(home.Hero) == 0 || len(home.Hero) > 5 {
		t.Fatalf("hero count = %d", len(home.Hero))
	}
	for _, h := range home.Hero {
		if h.Cover == "" || !strings.HasPrefix(h.Cover, "/s/d/") || h.Href != "/drama/"+h.ID {
			t.Fatalf("hero item not built from real local cover/detail route: %+v", h)
		}
	}
	if mainHero, ok := findHomeDrama(home.Hero, catalogMainID); !ok || mainHero.EPLabel != "116 EP" || mainHero.ViewsLabel != "1.6M views" || !mainHero.LabelHot || !mainHero.IsLimitedFree {
		t.Fatalf("main drama hero = %+v ok=%v", mainHero, ok)
	}
	if _, ok := findHomeDrama(home.New, catalogAmishID); !ok {
		t.Fatal("new drama shelf missing real TikTok NEW item")
	}
	if len(home.Century) != 1 || home.Century[0].ID != catalogMainID || home.Century[0].EPLabel != "116 EP" {
		t.Fatalf("century club = %+v", home.Century)
	}
	if len(home.Themes) == 0 || home.Themes[0].Name != "Contract Lovers" || len(home.Themes[0].Items) == 0 {
		t.Fatalf("theme shelves = %+v", home.Themes)
	}
	if len(home.Catalog.ExposedFields) == 0 || !strings.Contains(home.Catalog.Note, "Explicit paid/locked drama flags are filtered") {
		t.Fatalf("catalog note/exposed fields missing: %+v", home.Catalog)
	}

	// Explicit paid drama was never inserted; isLimitedFree main drama was kept.
	if _, ok, err := env.st.CatalogGet(catalogPaidID); err != nil || ok {
		t.Fatalf("paid drama catalog row ok=%v err=%v", ok, err)
	}
	if row, ok, err := env.st.CatalogGet(catalogMainID); err != nil || !ok || !row.IsLimitedFree || row.NumVideos != 116 {
		t.Fatalf("main drama row = %+v ok=%v err=%v", row, ok, err)
	}

	// Search records into the same catalog and merges thin metadata without losing richer fields.
	status, _ = env.get(t, "/discover?q=my+god")
	if status != 200 {
		t.Fatalf("/discover search status=%d", status)
	}
	row, ok, err := env.st.CatalogGet(catalogMainID)
	if err != nil || !ok {
		t.Fatalf("main drama after search ok=%v err=%v", ok, err)
	}
	if !containsString(row.Sources, "theme:10") || !containsString(row.Sources, "search:my god") {
		t.Fatalf("dedupe sources = %v", row.Sources)
	}
	if row.NumVideos != 116 || row.Title != "My GOD Only Says Yes" || row.Cover == "" || row.Description == "" {
		t.Fatalf("merge lost rich metadata: %+v", row)
	}

	// Catalog browsing API: paginated rows plus coverage summary.
	resp, body = getBody(t, env.app.URL+"/api/catalog?limit=2&offset=0", nil)
	var cat struct {
		OK      bool           `json:"ok"`
		Items   []HomeDrama    `json:"items"`
		Catalog CatalogSummary `json:"catalog"`
	}
	if err := json.Unmarshal(body, &cat); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 || !cat.OK || len(cat.Items) != 2 || cat.Catalog.Total != 5 {
		t.Fatalf("/api/catalog = %d %+v", resp.StatusCode, cat)
	}
	_, body = getBody(t, env.app.URL+"/api/catalog?limit=2&offset=2", nil)
	if err := json.Unmarshal(body, &cat); err != nil || len(cat.Items) != 2 {
		t.Fatalf("/api/catalog offset 2 = %d %v", len(cat.Items), err)
	}

	// SQLite search: empty query, real hit, pagination and the total count.
	_, body = getBody(t, env.app.URL+"/api/catalog/search?q=", nil)
	var search struct {
		Items   []HomeDrama `json:"items"`
		Total   int         `json:"total"`
		HasMore bool        `json:"has_more"`
		NextOff int         `json:"next_offset"`
	}
	if err := json.Unmarshal(body, &search); err != nil || len(search.Items) != 0 || search.Total != 0 {
		t.Fatalf("empty catalog search = %+v %v", search, err)
	}
	env.get(t, "/discover?q=moonlit")
	if _, err := env.svc.SearchDramasPage(context.Background(), "moonlit", "1", false); err != nil {
		t.Fatalf("live search offset page: %v", err)
	}
	publishAll()
	_, body = getBody(t, env.app.URL+"/api/catalog/search?q=moonlit&limit=1&offset=0", nil)
	if err := json.Unmarshal(body, &search); err != nil {
		t.Fatal(err)
	}
	if search.Total != 2 || len(search.Items) != 1 || !search.HasMore || search.NextOff != 1 || search.Items[0].Title != "Moonlit Contract A" {
		t.Fatalf("catalog search first page = %+v", search)
	}
	_, body = getBody(t, env.app.URL+"/api/catalog/search?q=moonlit&limit=1&offset=1", nil)
	if err := json.Unmarshal(body, &search); err != nil {
		t.Fatal(err)
	}
	if search.Total != 2 || len(search.Items) != 1 || search.HasMore || search.Items[0].Title != "Moonlit Contract B" {
		t.Fatalf("catalog search second page = %+v", search)
	}
	// LIKE metacharacters are searched literally, not as wildcards.
	_, body = getBody(t, env.app.URL+"/api/catalog/search?q=%25", nil)
	if err := json.Unmarshal(body, &search); err != nil || search.Total != 0 {
		t.Fatalf("percent search = %+v %v", search, err)
	}

	// Catalog drama opens the existing drama detail/player flow.
	status, detail := env.get(t, "/drama/"+catalogPageTwoID)
	if status != 200 || !strings.Contains(detail, "Catalog Page Two Drama") || !strings.Contains(detail, `class="epgrid"`) || !strings.Contains(detail, `data-episode="3"`) {
		t.Fatalf("/drama catalog status=%d title=%v episodes=%v", status, strings.Contains(detail, "Catalog Page Two Drama"), strings.Contains(detail, `data-episode="3"`))
	}

	// Pure drama app: the For You feed is no longer a user page.
	if status, _ := env.get(t, "/for-you"); status != 404 {
		t.Fatalf("/for-you status=%d, want 404", status)
	}
}

func TestCatalogLoggedOutNeverTouchesWorker(t *testing.T) {
	env := newStage2TestEnvWorker(t, "awaiting", catalogWorkerScript)
	resp, body := getBody(t, env.app.URL+"/api/home", nil)
	home := decodeHome(t, body)
	if resp.StatusCode != 200 || home.Catalog.Total != 0 || len(home.Hot) != 0 || len(home.Hero) != 0 {
		t.Fatalf("logged-out home = %d %+v", resp.StatusCode, home)
	}
	status, html := env.get(t, "/")
	if status != 200 || !strings.Contains(html, `id="toklib-root"`) {
		t.Fatalf("logged-out hub status=%d", status)
	}
	if calls := stage2Calls(t, env.dir); calls != "" {
		t.Fatalf("logged-out hub called the session worker: %s", calls)
	}
	// Logged-out search also never calls the worker.
	env.get(t, "/api/catalog/search?q=anything")
	if calls := stage2Calls(t, env.dir); calls != "" {
		t.Fatalf("logged-out catalog search called the session worker: %s", calls)
	}
}

func TestCatalogFullSyncThemesAndCategoryPagination(t *testing.T) {
	env := newStage2TestEnvWorker(t, "active", catalogWorkerScript)
	ctx := context.Background()
	if err := env.svc.SyncCatalog(ctx, true); err != nil {
		t.Fatalf("full sync: %v", err)
	}
	cov := env.svc.loadCatalogCoverage()
	if cov.FullSyncedAt == 0 || cov.ThemeListCount != 2 || cov.CategoriesDone != 2 || cov.CategoriesTotal != 2 {
		t.Fatalf("full coverage = %+v", cov)
	}
	// 3 core themes x 2 pages + 2 categories x 2 pages = 10 theme pages total.
	if cov.ThemePages != 6 || cov.CategoryPages != 4 {
		t.Fatalf("full pages theme=%d category=%d", cov.ThemePages, cov.CategoryPages)
	}
	if cov.SourceCounts["cat:7628991192537158672"] == 0 || cov.SourceCounts["cat:7628991192536978448"] == 0 {
		t.Fatalf("category source counts = %+v", cov.SourceCounts)
	}
	// Full sync reruns the same real listings: catalog stays deduped, not duplicated.
	counts, err := env.st.CatalogCounts()
	if err != nil || counts.Total != 5 {
		t.Fatalf("catalog after full = %+v err=%v", counts, err)
	}
	calls := stage2Calls(t, env.dir)
	if !strings.Contains(calls, `"op":"themes"`) || !strings.Contains(calls, `"tagID":"7628991192537158672"`) {
		t.Fatalf("full sync did not fetch themes + category pages: %s", calls)
	}
}

func TestCatalogStoreRejectsPaidDedupesAndMerges(t *testing.T) {
	st, err := OpenStore(t.TempDir() + "/catalog.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	paid := Drama{ID: "7718000000000000002", Title: "Paid Drama", Paid: true}
	if inserted, err := st.catalogPutPublished(paid, "theme:10", 1); err != nil || inserted {
		t.Fatalf("paid put inserted=%v err=%v", inserted, err)
	}
	if _, ok, _ := st.CatalogGet(catalogPaidID); ok {
		t.Fatal("paid drama stored")
	}
	rich := Drama{ID: "7715233405928641556", Title: "My GOD Only Says Yes", NumVideos: 116, Views: 1644263, IsLimitedFree: true, Themes: []DramaTag{{ID: "t1", Name: "Contract Lovers"}}, Author: DramaAuthor{Handle: "skybridgetv"}, Cover: "/s/d/7715233405928641556"}
	if inserted, err := st.catalogPutPublished(rich, "theme:10", 0); err != nil || !inserted {
		t.Fatalf("rich put inserted=%v err=%v", inserted, err)
	}
	thin := Drama{ID: rich.ID, Title: rich.Title, LabelHot: true}
	if inserted, err := st.catalogPutPublished(thin, "search:god", 0); err != nil || inserted {
		t.Fatalf("thin put inserted=%v err=%v", inserted, err)
	}
	row, ok, err := st.CatalogGet(rich.ID)
	if err != nil || !ok {
		t.Fatalf("get ok=%v err=%v", ok, err)
	}
	if row.NumVideos != 116 || row.Views != 1644263 || !row.IsLimitedFree || !row.LabelHot || row.Cover == "" || row.Author.Handle != "skybridgetv" || len(row.Themes) != 1 {
		t.Fatalf("merged row = %+v", row)
	}
	if !containsString(row.Sources, "theme:10") || !containsString(row.Sources, "search:god") {
		t.Fatalf("merged sources = %v", row.Sources)
	}
	// Invalid IDs/titles are ignored, never invented.
	if inserted, err := st.catalogPutPublished(Drama{ID: "abc", Title: "Bad"}, "theme:10", 0); err != nil || inserted {
		t.Fatalf("bad id inserted=%v err=%v", inserted, err)
	}
	if inserted, err := st.catalogPutPublished(Drama{ID: "7718000000000000003"}, "theme:10", 0); err != nil || inserted {
		t.Fatalf("empty title inserted=%v err=%v", inserted, err)
	}
}

func TestCatalogNewNewestFirst(t *testing.T) {
	st, err := OpenStore(t.TempDir() + "/new.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rows := []Drama{
		{ID: "7719000000000000201", Title: "Oldest", Cover: "/s/d/1", LabelNew: true},
		{ID: "7719000000000000202", Title: "Middle", Cover: "/s/d/2", LabelNew: true},
		{ID: "7719000000000000203", Title: "Newest", Cover: "/s/d/3", LabelNew: true},
	}
	for _, d := range rows {
		if _, err := st.catalogPutPublished(d, "theme:9", 0); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().Unix()
	for i, id := range []string{rows[0].ID, rows[1].ID, rows[2].ID} {
		if _, err := st.db.Exec(`UPDATE drama_catalog SET first_seen=? WHERE id=?`, now-int64(3-i)*86400, id); err != nil {
			t.Fatal(err)
		}
	}
	// A publish time beats first-seen ordering: the oldest-seen drama is really the newest.
	if err := st.CatalogSetReleaseAt(rows[0].ID, now); err != nil {
		t.Fatal(err)
	}
	got, err := st.CatalogNew(3)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Title != "Oldest" || got[1].Title != "Newest" || got[2].Title != "Middle" {
		t.Fatalf("CatalogNew order = %+v", got)
	}
}

func TestCatalogCenturyLongestFirst(t *testing.T) {
	path := t.TempDir() + "/century.db"
	st, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	rows := []Drama{
		{ID: "7719000000000000301", Title: "Just Short", NumVideos: 99},
		{ID: "7719000000000000302", Title: "Exactly Century", NumVideos: 100},
		{ID: "7719000000000000303", Title: "Epic", NumVideos: 250},
		{ID: "7719000000000000304", Title: "Long", NumVideos: 116},
	}
	for _, d := range rows {
		if _, err := st.catalogPutPublished(d, "theme:10", 0); err != nil {
			t.Fatal(err)
		}
	}
	// 99 stays out, 100 is in, and the biggest saga leads.
	got, err := st.CatalogCentury(10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Title != "Epic" || got[1].Title != "Long" || got[2].Title != "Exactly Century" {
		t.Fatalf("century order = %+v", got)
	}
	if limited, err := st.CatalogCentury(2); err != nil || len(limited) != 2 || limited[0].Title != "Epic" || limited[1].Title != "Long" {
		t.Fatalf("century limit = %+v err=%v", limited, err)
	}
	// A later thin listing merges into the row without losing the stored count.
	if _, err := st.catalogPutPublished(Drama{ID: rows[3].ID, Title: "Long"}, "search:long", 0); err != nil {
		t.Fatal(err)
	}
	if row, ok, err := st.CatalogGet(rows[3].ID); err != nil || !ok || row.NumVideos != 116 {
		t.Fatalf("merged row = %+v ok=%v err=%v", row, ok, err)
	}
	// A store from before the episodes column is backfilled from the drama JSON on open.
	if _, err := st.db.Exec(`UPDATE drama_catalog SET episodes=0 WHERE id=?`, rows[2].ID); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	got, err = st.CatalogCentury(1)
	if err != nil || len(got) != 1 || got[0].Title != "Epic" {
		t.Fatalf("century after backfill = %+v err=%v", got, err)
	}
}

func TestDedupeHomeDramasCanonicalSeries(t *testing.T) {
	// Ranked shelf: the same series arrives twice under different ids; rank 1 wins and the
	// surviving ranks close the gap left by the dropped card.
	ranked := dedupeHomeDramas([]HomeDrama{
		{ID: "7719000000000000401", Title: "The Billionaire My Daughter Hired", Rank: 1},
		{ID: "7719000000000000402", Title: "the billionaire my daughter hired!", Rank: 2},
		{ID: "7719000000000000403", Title: "Other Drama", Rank: 3},
	})
	if len(ranked) != 2 || ranked[0].ID != "7719000000000000401" || ranked[1].ID != "7719000000000000403" || ranked[1].Rank != 2 {
		t.Fatalf("ranked dedupe = %+v", ranked)
	}
	// The best rank wins even when the better-ranked copy is listed later.
	later := dedupeHomeDramas([]HomeDrama{
		{ID: "7719000000000000404", Title: "Twin Flame", Rank: 5},
		{ID: "7719000000000000405", Title: "TWIN FLAME", Rank: 2},
	})
	if len(later) != 1 || later[0].ID != "7719000000000000405" {
		t.Fatalf("rank preference = %+v", later)
	}
	// Unranked shelf keeps the first listed copy; punctuation and apostrophe variants match.
	unranked := dedupeHomeDramas([]HomeDrama{
		{ID: "7719000000000000406", Title: "Poseidon’s Fifth Child: The Mermaid Heir"},
		{ID: "7719000000000000407", Title: "Poseidon's Fifth Child - The Mermaid Heir"},
		{ID: "7719000000000000408", Title: "Different Story"},
	})
	if len(unranked) != 2 || unranked[0].ID != "7719000000000000406" || unranked[1].ID != "7719000000000000408" {
		t.Fatalf("unranked dedupe = %+v", unranked)
	}
	// Untitled cards are never merged with each other.
	untitled := dedupeHomeDramas([]HomeDrama{{ID: "7719000000000000409"}, {ID: "7719000000000000410"}})
	if len(untitled) != 2 {
		t.Fatalf("untitled dedupe = %+v", untitled)
	}
}

func TestHomeDramaDateLabel(t *testing.T) {
	seen := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC).Unix()
	released := time.Date(2026, 11, 30, 18, 0, 0, 0, time.UTC).Unix()
	// Publish time wins over first-seen.
	hd := homeDramaFromRow(CatalogRow{Drama: Drama{ID: "7719000000000000301", Title: "Dated"}, FirstSeen: seen, ReleaseAt: released}, 0)
	if hd.DateLabel != "Released 30 Nov 2026" {
		t.Fatalf("release label = %q", hd.DateLabel)
	}
	// First seen is the labelled fallback when the publish time is unknown.
	if fallback := homeDramaFromRow(CatalogRow{Drama: Drama{ID: "7719000000000000302", Title: "Seen"}, FirstSeen: seen}, 0); fallback.DateLabel != "First seen 12 Dec 2026" {
		t.Fatalf("fallback label = %q", fallback.DateLabel)
	}
	if bare := homeDramaFromRow(CatalogRow{Drama: Drama{ID: "7719000000000000303", Title: "Undated"}}, 0); bare.DateLabel != "" {
		t.Fatalf("unknown date should stay unlabelled, got %q", bare.DateLabel)
	}
}

func TestDramaPageShowsFirstSeen(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	id := catalogMainID
	if _, err := env.st.catalogPutPublished(Drama{ID: id, Title: "My GOD Only Says Yes", NumVideos: 116, Cover: "/s/d/" + id}, "theme:9", 0); err != nil {
		t.Fatal(err)
	}
	seen := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC).Unix()
	if _, err := env.st.db.Exec(`UPDATE drama_catalog SET first_seen=? WHERE id=?`, seen, id); err != nil {
		t.Fatal(err)
	}
	status, html := env.get(t, "/drama/"+id)
	if status != 200 || !strings.Contains(html, "First seen 12 Dec 2026") {
		t.Fatalf("drama page status=%d has label=%v", status, strings.Contains(html, "First seen 12 Dec 2026"))
	}
}

func TestLearnSeriesRelease(t *testing.T) {
	st, err := OpenStore(t.TempDir() + "/release.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	id := "7719000000000000401"
	if _, err := st.catalogPutPublished(Drama{ID: id, Title: "Release Drama", NumVideos: 3}, "theme:9", 0); err != nil {
		t.Fatal(err)
	}
	svc := &Service{st: st}
	svc.learnSeriesRelease(&DramaSeries{ID: id, Parts: []Part{
		{Number: 1, Video: Video{CreatedAt: 1765000000}},
		{Number: 2, Video: Video{CreatedAt: 1764000000}},
		{Number: 3, Video: Video{CreatedAt: 1766000000}},
	}})
	row, ok, err := st.CatalogGet(id)
	if err != nil || !ok {
		t.Fatalf("get ok=%v err=%v", ok, err)
	}
	if row.ReleaseAt != 1764000000 {
		t.Fatalf("release_at=%d, want the earliest episode time", row.ReleaseAt)
	}
	hd := homeDramaFromRow(row, 0)
	if hd.DateLabel != "Released "+time.Unix(1764000000, 0).UTC().Format("2 Jan 2006") {
		t.Fatalf("date label = %q", hd.DateLabel)
	}
}

func TestPosterGatedDropsCoverlessItems(t *testing.T) {
	svc := &Service{cfg: &Config{}} // LoginReady false: no background goroutine
	in := []HomeDrama{
		{ID: "7715233405928641556", Title: "has poster", Cover: "/s/d/7715233405928641556"},
		{ID: "7718000000000000001", Title: "no poster", Cover: ""},
		{ID: "7718000000000000002", Title: "has poster", Cover: "/s/d/7718000000000000002"},
	}
	got := svc.posterGated(in)
	if len(got) != 2 || got[0].ID != "7715233405928641556" || got[1].ID != "7718000000000000002" {
		t.Fatalf("posterGated = %+v, want only the two covered items", got)
	}
}

// The React hub owns "/": it must not pay for the legacy server-page stylesheet, and its
// 98 KB module must be discovered in the head (modulepreload) instead of at the end of body.
// Server-rendered pages keep app.css.
func TestHubHeadDropsLegacyCSSAndPreloadsHubJS(t *testing.T) {
	env := newStage2TestEnvWorker(t, "active", catalogWorkerScript)
	status, html := env.get(t, "/")
	if status != 200 {
		t.Fatalf("/ status=%d", status)
	}
	if strings.Contains(html, "/static/app.css") {
		t.Fatal("hub page still loads the legacy app.css")
	}
	pre := strings.Index(html, `rel="modulepreload"`)
	hub := strings.Index(html, `<script type="module"`)
	inst := strings.Index(html, "/static/install.js")
	if pre < 0 || hub < 0 || pre > hub {
		t.Fatalf("hub.js modulepreload missing or after the module script: preload=%d script=%d", pre, hub)
	}
	if inst < 0 || inst > pre {
		t.Fatalf("install.js must stay before the hub script: install=%d preload=%d", inst, pre)
	}
	if status, page := env.get(t, "/discover"); status != 200 || !strings.Contains(page, "/static/app.css") {
		t.Fatalf("server page lost app.css: status=%d", status)
	}
}
