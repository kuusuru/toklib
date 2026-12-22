package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const fixtureVideoID = "7106594312292453675"

type mockUp struct {
	base      string
	challenge atomic.Bool
	hits      atomic.Int64
	item      map[string]any
	profile   []byte
	videoData []byte
	coverData []byte
}

func newMockUp(t *testing.T) (*mockUp, *httptest.Server) {
	t.Helper()
	m := &mockUp{}
	doc, err := decodeJSON(mustRead(t, "item.json"))
	if err != nil {
		t.Fatal(err)
	}
	m.item = asMap(doc)
	m.videoData = make([]byte, 4096)
	for i := range m.videoData {
		m.videoData[i] = byte('A' + (i % 26))
	}
	m.coverData = []byte("\xff\xd8\xff\xe0fake-jpeg-cover-bytes\xff\xd9")
	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.hits.Add(1)
		p := r.URL.Path
		switch {
		case strings.HasPrefix(p, "/v/") && strings.HasSuffix(p, ".html"):
			id := strings.TrimSuffix(strings.TrimPrefix(p, "/v/"), ".html")
			if m.challenge.Load() {
				w.Header().Set("Content-Type", "text/html")
				w.WriteHeader(200)
				_, _ = w.Write(mustRead(t, "waf_challenge.html"))
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(m.videoPage(id))
		case p == "/@drama_queen":
			if m.challenge.Load() {
				w.Header().Set("Content-Type", "text/html")
				_, _ = w.Write(mustRead(t, "waf_challenge.html"))
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(m.profile)
		case p == "/m/video.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			http.ServeContent(w, r, "video.mp4", time.Time{}, bytes.NewReader(m.videoData))
		case p == "/m/cover.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			http.ServeContent(w, r, "cover.jpg", time.Time{}, bytes.NewReader(m.coverData))
		default:
			http.NotFound(w, r)
		}
	}))
	m.base = ts.URL
	prof := strings.ReplaceAll(string(mustRead(t, "profile_drama.html")), "https://p16-common-sign.tiktokcdn.com/avatar/drama_queen.jpeg", ts.URL+"/m/cover.jpg")
	re := regexp.MustCompile(`https://[^"]*tiktokcdn\.com[^"]*`)
	m.profile = []byte(re.ReplaceAllString(prof, ts.URL+"/m/video.mp4"))
	t.Cleanup(ts.Close)
	return m, ts
}

func cloneJSONMap(v map[string]any) map[string]any {
	b, _ := json.Marshal(v)
	d, _ := decodeJSON(b)
	return asMap(d)
}

func (m *mockUp) videoPage(id string) []byte {
	it := cloneJSONMap(m.item)
	it["id"] = id
	vm := asMap(it["video"])
	vm["id"] = id
	vm["playAddr"] = m.base + "/m/video.mp4"
	vm["cover"] = m.base + "/m/cover.jpg"
	vm["originCover"] = m.base + "/m/cover.jpg"
	au := asMap(it["author"])
	au["avatarLarger"] = m.base + "/m/cover.jpg"
	doc := map[string]any{"__DEFAULT_SCOPE__": map[string]any{
		"webapp.reflow.video.detail": map[string]any{"itemInfo": map[string]any{"itemStruct": it}},
	}}
	b, _ := json.Marshal(doc)
	return []byte(`<!doctype html><html><body><script id="__UNIVERSAL_DATA_FOR_REHYDRATION__" type="application/json">` + string(b) + `</script></body></html>`)
}

type testEnv struct {
	cfg          *Config
	st           *Store
	up           *Upstream
	svc          *Service
	srv          *Server
	app          *httptest.Server
	mediaCookie  *http.Cookie
	mediaProfile int64
}

func newTestEnv(t *testing.T, base string) *testEnv {
	t.Helper()
	cfg := &Config{
		Addr:                   "127.0.0.1:0",
		DataDir:                t.TempDir(),
		MetadataTTL:            time.Minute,
		UpstreamMinInterval:    0,
		MaxUpstreamConcurrency: 2,
		MaxBodyBytes:           8 << 20,
		RequestTimeout:         5 * time.Second,
	}
	st, err := OpenStore(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	up, err := NewUpstream(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if base != "" {
		up.mobileBase = base
		up.webBase = base
	}
	svc := NewService(cfg, up, st)
	srv, err := NewServer(cfg, svc, st)
	if err != nil {
		t.Fatal(err)
	}
	app := httptest.NewServer(srv.Handler())
	t.Cleanup(app.Close)
	return &testEnv{cfg: cfg, st: st, up: up, svc: svc, srv: srv, app: app}
}

func getBody(t *testing.T, url string, hdr map[string]string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := (&http.Client{Timeout: 60 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, b
}

func assertCSP(t *testing.T, resp *http.Response) {
	t.Helper()
	if got := resp.Header.Get("Content-Security-Policy"); got != cspBase {
		t.Fatalf("CSP mismatch: %q", got)
	}
	if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("nosniff missing")
	}
}

func assertNoExternal(t *testing.T, label string, body []byte) {
	t.Helper()
	low := strings.ToLower(string(body))
	for _, bad := range []string{"http://", "https://", "tiktokcdn", "bytedance", "www."} {
		if strings.Contains(low, bad) {
			i := strings.Index(low, bad)
			start := i - 60
			if start < 0 {
				start = 0
			}
			end := i + 80
			if end > len(low) {
				end = len(low)
			}
			t.Fatalf("%s leaked %q: ...%s...", label, bad, string(body[start:end]))
		}
	}
	// protocol-relative URLs ("//host.tld") must not survive
	if m := reProtoRelURL.FindString(string(body)); m != "" {
		t.Fatalf("%s leaked protocol-relative URL: %q", label, m)
	}
}

var reProtoRelURL = regexp.MustCompile(`(?i)//[a-z0-9-]+\.[a-z]{2,}`)

func TestLiveLikeFlowWithMockUpstream(t *testing.T) {
	cookie := testClerkSetup(t, "user_test")
	m, _ := newMockUp(t)
	env := newTestEnv(t, m.base)

	// 1. pasted single-video link redirects into the dark watch player
	resp, _ := httpGetNoFollow(t, env.app.URL+"/resolve?url="+fixtureVideoID, nil)
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/watch/"+fixtureVideoID {
		t.Fatalf("resolve redirect = %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	resp, body := getBody(t, env.app.URL+"/watch/"+fixtureVideoID, env.mediaHeaders(t, nil))
	if resp.StatusCode != 200 {
		t.Fatalf("watch page status %d", resp.StatusCode)
	}
	assertCSP(t, resp)
	assertNoExternal(t, "video page", body)
	if !strings.Contains(string(body), `id="watchRoot"`) ||
		!strings.Contains(string(body), `data-id="`+fixtureVideoID+`"`) ||
		!strings.Contains(string(body), `id="watchVideo"`) ||
		!strings.Contains(string(body), `src="/s/v/`+fixtureVideoID+`?`) {
		t.Fatalf("watch page missing player/local route")
	}
	for _, marker := range []string{"viewport-fit=cover", "apple-mobile-web-app-capable", "black-translucent", "/manifest.webmanifest", "/icons/apple-touch-icon.png", `src="` + assetURL("app.js") + `"`} {
		if !strings.Contains(string(body), marker) {
			t.Fatalf("feed page missing %q", marker)
		}
	}

	// 2. JSON API uses only local routes
	resp, body = getBody(t, env.app.URL+"/api/video/"+fixtureVideoID, env.mediaHeaders(t, nil))
	if resp.StatusCode != 200 {
		t.Fatalf("api video status %d: %s", resp.StatusCode, body)
	}
	assertCSP(t, resp)
	assertNoExternal(t, "api video", body)
	var vj struct{ Video Video }
	if err := json.Unmarshal(body, &vj); err != nil {
		t.Fatal(err)
	}
	if vj.Video.ID != fixtureVideoID || !strings.HasPrefix(vj.Video.Play, "/s/v/"+fixtureVideoID+"?") || vj.Video.Cover != "/s/c/"+fixtureVideoID {
		t.Fatalf("unexpected video json: %+v", vj.Video)
	}

	// 3. media proxy: byte range compliance
	mediaURL := env.app.URL + env.mediaPath(t, fixtureVideoID)
	size := len(m.videoData)
	checkRange := func(hdr string, wantStatus int, wantLen int, wantCR string) []byte {
		resp, b := getBody(t, mediaURL, env.mediaHeaders(t, map[string]string{"Range": hdr}))
		if resp.StatusCode != wantStatus {
			t.Fatalf("range %q status %d want %d", hdr, resp.StatusCode, wantStatus)
		}
		assertCSP(t, resp)
		if resp.Header.Get("Accept-Ranges") != "bytes" && wantStatus != 416 {
			t.Fatalf("range %q missing Accept-Ranges", hdr)
		}
		if wantLen >= 0 && len(b) != wantLen {
			t.Fatalf("range %q body len %d want %d", hdr, len(b), wantLen)
		}
		if resp.Header.Get("Content-Length") != strconv.Itoa(len(b)) {
			t.Fatalf("range %q Content-Length %q != body %d", hdr, resp.Header.Get("Content-Length"), len(b))
		}
		if wantCR != "" && resp.Header.Get("Content-Range") != wantCR {
			t.Fatalf("range %q Content-Range %q want %q", hdr, resp.Header.Get("Content-Range"), wantCR)
		}
		if wantStatus == 206 && resp.Header.Get("Content-Type") != "video/mp4" {
			t.Fatalf("range %q Content-Type %q", hdr, resp.Header.Get("Content-Type"))
		}
		return b
	}
	b := checkRange("bytes=0-1", 206, 2, fmt.Sprintf("bytes 0-1/%d", size))
	if string(b) != string(m.videoData[:2]) {
		t.Fatalf("bytes=0-1 body mismatch: %q", b)
	}
	checkRange("bytes=0-99", 206, 100, fmt.Sprintf("bytes 0-99/%d", size))
	checkRange("bytes=4000-", 206, size-4000, fmt.Sprintf("bytes 4000-%d/%d", size-1, size))
	checkRange("bytes=-50", 206, 50, fmt.Sprintf("bytes %d-%d/%d", size-50, size-1, size))
	checkRange("bytes=999999-", 416, -1, fmt.Sprintf("bytes */%d", size))
	// multi-range and malformed ranges are answered with full 200
	for _, hdr := range []string{"bytes=0-1,5-9", "nonsense", "bytes=5-2"} {
		resp, all := getBody(t, mediaURL, env.mediaHeaders(t, map[string]string{"Range": hdr}))
		if resp.StatusCode != 200 || len(all) != size {
			t.Fatalf("range %q: status %d len %d, want full 200 of %d", hdr, resp.StatusCode, len(all), size)
		}
	}
	// no range
	resp, all := getBody(t, mediaURL, env.mediaHeaders(t, nil))
	if resp.StatusCode != 200 || len(all) != size || resp.Header.Get("Accept-Ranges") != "bytes" {
		t.Fatalf("plain media GET wrong: %d %d", resp.StatusCode, len(all))
	}
	// image route
	resp, img := getBody(t, env.app.URL+"/s/c/"+fixtureVideoID, nil)
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "image/") || len(img) != len(m.coverData) {
		t.Fatalf("cover route wrong: %d %q %d", resp.StatusCode, resp.Header.Get("Content-Type"), len(img))
	}

	// 4. creator feed, ad/live stripping, drama detection and ordering
	resp, body = getBody(t, env.app.URL+"/resolve?url=@drama_queen", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("creator page status %d", resp.StatusCode)
	}
	// /resolve is admin-gated: adminOnly appends frame-ancestors to the base CSP.
	if got := resp.Header.Get("Content-Security-Policy"); got != cspBase+"; frame-ancestors 'none'" {
		t.Fatalf("admin CSP mismatch: %q", got)
	}
	assertNoExternal(t, "creator page", body)
	if n := strings.Count(string(body), `class="slide"`); n != 6 {
		t.Fatalf("want 6 clean slides (ad + live dropped), got %d", n)
	}
	for _, bad := range []string{"Sponsored thing", "Live now"} {
		if strings.Contains(string(body), bad) {
			t.Fatalf("ad/live item leaked into page: %q", bad)
		}
	}
	sm := regexp.MustCompile(`/series/(s_[a-f0-9]{10})`).FindStringSubmatch(string(body))
	if len(sm) != 2 {
		t.Fatalf("drama queue link missing from creator page")
	}
	seriesID := sm[1]
	resp, body = getBody(t, env.app.URL+"/series/"+seriesID, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("series page status %d", resp.StatusCode)
	}
	assertNoExternal(t, "series page", body)
	labels := regexp.MustCompile(`data-label="([^"]*)"`).FindAllStringSubmatch(string(body), -1)
	var gotLabels []string
	for _, lm := range labels {
		gotLabels = append(gotLabels, lm[1])
	}
	wantLabels := []string{"Part 1", "Part 2", "Part 3", "Part 4", "Final"}
	if strings.Join(gotLabels, ",") != strings.Join(wantLabels, ",") {
		t.Fatalf("series order %v want %v", gotLabels, wantLabels)
	}
	// 5. progress + bookmark library
	post := func(path, payload string) []byte {
		req, err := http.NewRequest(http.MethodPost, env.app.URL+path, strings.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(cookie)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return b
	}
	post("/api/progress", `{"video_id":"`+fixtureVideoID+`","handle":"drama_queen","caption":"frogs http://evil.example/x","cover":"/s/c/`+fixtureVideoID+`","series_id":"`+seriesID+`","part":1,"position_ms":4200,"duration_ms":24000}`)
	// Creator bookmarks stay in the admin backend; a drama bookmark is the user-visible one.
	post("/api/bookmark", `{"kind":"creator","key":"drama_queen","label":"@drama_queen"}`)
	post("/api/bookmark", `{"kind":"drama","key":"7715233405928641556","label":"Fake Drama"}`)
	resp, body = getBody(t, env.app.URL+"/api/library", map[string]string{"Cookie": cookie.String()})
	assertCSP(t, resp)
	assertNoExternal(t, "library", body)
	var lib struct {
		Continue  []Progress `json:"continue"`
		Bookmarks []Bookmark `json:"bookmarks"`
	}
	if err := json.Unmarshal(body, &lib); err != nil {
		t.Fatal(err)
	}
	if len(lib.Continue) != 1 || lib.Continue[0].PositionMs != 4200 || lib.Continue[0].Part != 1 {
		t.Fatalf("library continue wrong: %+v", lib.Continue)
	}
	if strings.Contains(lib.Continue[0].Caption, "http") {
		t.Fatalf("progress caption not sanitised: %q", lib.Continue[0].Caption)
	}
	if len(lib.Bookmarks) != 1 || lib.Bookmarks[0].Key != "7715233405928641556" {
		t.Fatalf("library bookmarks wrong (creator must be filtered): %+v", lib.Bookmarks)
	}

	// 6. PWA assets + shell size
	resp, home := getBody(t, env.app.URL+"/", nil)
	assertCSP(t, resp)
	assertNoExternal(t, "home", home)
	shell := map[string][]byte{"index.html": home}
	resp, shell["app.css"] = getBody(t, env.app.URL+"/static/app.css", nil)
	assertCSP(t, resp)
	resp, shell["app.js"] = getBody(t, env.app.URL+"/static/app.js", nil)
	assertCSP(t, resp)
	resp, shell["manifest"] = getBody(t, env.app.URL+"/manifest.webmanifest", nil)
	assertCSP(t, resp)
	resp, shell["sw.js"] = getBody(t, env.app.URL+"/sw.js", nil)
	assertCSP(t, resp)
	var gzTotal int
	for name, data := range shell {
		var buf bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
		_, _ = zw.Write(data)
		_ = zw.Close()
		gz := buf.Len()
		gzTotal += gz
		t.Logf("shell %-10s raw=%6d gzip=%5d", name, len(data), gz)
		if name != "index.html" {
			assertNoExternal(t, name, data)
		}
	}
	if gzTotal >= 47*1024 {
		t.Fatalf("app shell gzip %d >= 47 KB", gzTotal)
	}
	var man struct {
		Display     string `json:"display"`
		Orientation string `json:"orientation"`
		StartURL    string `json:"start_url"`
		Icons       []struct {
			Src   string `json:"src"`
			Sizes string `json:"sizes"`
			Type  string `json:"type"`
		} `json:"icons"`
	}
	if err := json.Unmarshal(shell["manifest"], &man); err != nil {
		t.Fatal(err)
	}
	if man.Display != "standalone" || man.Orientation != "portrait" || man.StartURL != "/" || len(man.Icons) < 2 {
		t.Fatalf("manifest wrong: %+v", man)
	}
	for _, ic := range man.Icons {
		resp, b := getBody(t, env.app.URL+ic.Src, nil)
		if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/png" || len(b) < 100 {
			t.Fatalf("icon %s not served as png", ic.Src)
		}
	}
	sw := string(shell["sw.js"])
	if !strings.Contains(sw, "/s/") || !strings.Contains(sw, "/api/") {
		t.Fatalf("service worker does not bypass media/api")
	}
	css := string(shell["app.css"])
	for _, marker := range []string{"100dvh", "scroll-snap-type: y mandatory", "scroll-snap-stop: always", "env(safe-area-inset"} {
		if !strings.Contains(css, marker) {
			t.Fatalf("css missing %q", marker)
		}
	}
	// The feed video controller is page-scoped now (admin-feed.js), so its inline
	// playback, prefetch and intersection markers are asserted in the served admin
	// asset while app.js keeps the shell service-worker wiring.
	js := string(shell["app.js"])
	if !strings.Contains(js, "serviceWorker") {
		t.Fatal("app.js missing service worker registration")
	}
	resp, feedJS := getBody(t, env.app.URL+"/static/admin-feed.js", nil)
	assertCSP(t, resp)
	for _, marker := range []string{"playsinline", "webkit-playsinline", "/api/prefetch/", "IntersectionObserver"} {
		if !strings.Contains(string(feedJS), marker) {
			t.Fatalf("admin-feed.js missing %q", marker)
		}
	}
}

func TestSoftBlockNeverCachedOrOverwrites(t *testing.T) {
	m, _ := newMockUp(t)
	env := newTestEnv(t, m.base)

	// challenge page on an uncached id: error, generic message, nothing cached
	m.challenge.Store(true)
	before := m.hits.Load()
	resp, body := getBody(t, env.app.URL+"/api/video/7200000000000000001", env.mediaHeaders(t, nil))
	if resp.StatusCode != 502 {
		t.Fatalf("soft-blocked resolve status %d want 502: %s", resp.StatusCode, body)
	}
	assertNoExternal(t, "soft-block error", body)
	if m.hits.Load() <= before {
		t.Fatalf("expected upstream attempts on soft-block")
	}
	var tmp Video
	if _, _, ok, _ := env.st.CacheGet("video:7200000000000000001", &tmp); ok {
		t.Fatalf("soft-blocked response was cached")
	}

	// get a good cache entry
	m.challenge.Store(false)
	resp, body = getBody(t, env.app.URL+"/api/video/"+fixtureVideoID, env.mediaHeaders(t, nil))
	if resp.StatusCode != 200 {
		t.Fatalf("good resolve failed: %d %s", resp.StatusCode, body)
	}
	var good Video
	_, _, ok, _ := env.st.CacheGet("video:"+fixtureVideoID, &good)
	if !ok || good.ID != fixtureVideoID {
		t.Fatalf("good video not cached")
	}

	// now upstream turns hostile: forced refresh must return the stale good copy and not overwrite cache
	m.challenge.Store(true)
	hitsBefore := m.hits.Load()
	resp, body = getBody(t, env.app.URL+"/api/video/"+fixtureVideoID+"?force=1", env.mediaHeaders(t, nil))
	if resp.StatusCode != 200 {
		t.Fatalf("stale good cache not served on soft-block: %d %s", resp.StatusCode, body)
	}
	if m.hits.Load() <= hitsBefore {
		t.Fatalf("force refresh did not contact upstream")
	}
	var still Video
	_, _, ok, _ = env.st.CacheGet("video:"+fixtureVideoID, &still)
	if !ok || still != good {
		t.Fatalf("cache overwritten after soft-block: %+v vs %+v", still, good)
	}

	// recovery: once upstream serves good again, a fresh uncached id resolves
	m.challenge.Store(false)
	resp, body = getBody(t, env.app.URL+"/api/video/7200000000000000001", env.mediaHeaders(t, nil))
	if resp.StatusCode != 200 {
		t.Fatalf("recovery after soft-block failed: %d %s", resp.StatusCode, body)
	}
}

func TestParseYtDlpFixture(t *testing.T) {
	sample := `{"id":"7106594312292453675","title":"Lost Heir Part 1","description":"Lost Heir Part 1 https://evil.example/x","uploader":"Drama Queen","uploader_id":"drama_queen","timestamp":1700000000,"duration":42,"view_count":10,"like_count":3,"comment_count":1,"thumbnail":"https://p16.tiktokcdn.com/t.jpg","formats":[{"format_id":"a","url":"https://v16.tiktokcdn.com/low.mp4","vcodec":"h264","height":576,"width":576},{"format_id":"b","url":"https://v16.tiktokcdn.com/high.mp4","vcodec":"h264","height":1024,"width":576}]}`
	ex, err := ParseYtDlpJSON([]byte(sample))
	if err != nil || len(ex.Videos) != 1 {
		t.Fatalf("ytdlp parse: %v", err)
	}
	v := ex.Videos[0]
	if v.ID != fixtureVideoID || v.Creator.Handle != "drama_queen" || v.Height != 1024 || v.Play != "/s/v/"+fixtureVideoID {
		t.Fatalf("unexpected ytdlp video: %+v", v)
	}
	if strings.Contains(v.Caption, "http") {
		t.Fatalf("ytdlp caption kept url: %q", v.Caption)
	}
	foundHigh := false
	for _, md := range ex.Media {
		if md.Key == "v:"+fixtureVideoID && strings.HasSuffix(md.URL, "high.mp4") {
			foundHigh = true
		}
	}
	if !foundHigh {
		t.Fatalf("best format not selected: %+v", ex.Media)
	}
}

func TestPlaylistFixtureSeries(t *testing.T) {
	ex, err := ParseHTMLPayload(mustRead(t, "playlist.html"))
	if err != nil {
		t.Fatalf("playlist parse: %v", err)
	}
	vids := DedupeVideos(ex.Videos)
	if len(vids) != 3 {
		t.Fatalf("want 3 playlist videos, got %d", len(vids))
	}
	ds := BuildPlaylistSeries("Secret Garden", "drama_queen", vids)
	if ds == nil || len(ds.Parts) != 3 || ds.Source != "playlist" {
		t.Fatalf("bad playlist series: %+v", ds)
	}
	for i, p := range ds.Parts {
		if p.Number != i+1 {
			t.Fatalf("playlist order wrong at %d: %+v", i, p.Number)
		}
	}
}

func startConnectProxy(t *testing.T, expectAuth string) (string, *atomic.Int64) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var connects atomic.Int64
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				br := bufio.NewReader(c)
				req, err := http.ReadRequest(br)
				if err != nil {
					return
				}
				if req.Method != http.MethodConnect || (expectAuth != "" && req.Header.Get("Proxy-Authorization") != expectAuth) {
					_, _ = c.Write([]byte("HTTP/1.1 407 Proxy Authentication Required\r\nContent-Length: 0\r\n\r\n"))
					return
				}
				up, err := net.Dial("tcp", req.Host)
				if err != nil {
					_, _ = c.Write([]byte("HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\n\r\n"))
					return
				}
				defer up.Close()
				connects.Add(1)
				_, _ = c.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
				done := make(chan struct{})
				go func() { _, _ = io.Copy(up, br); close(done) }()
				_, _ = io.Copy(c, up)
				<-done
			}(c)
		}
	}()
	t.Cleanup(func() { ln.Close() })
	return ln.Addr().String(), &connects
}

func TestUpstreamProxyRoutingTLS(t *testing.T) {
	m, _ := newMockUp(t)
	// TLS mock upstream on the same handlers
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	tlsSrv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		switch {
		case strings.HasPrefix(p, "/v/") && strings.HasSuffix(p, ".html"):
			id := strings.TrimSuffix(strings.TrimPrefix(p, "/v/"), ".html")
			_, _ = w.Write(m.videoPage(id))
		case p == "/m/video.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			http.ServeContent(w, r, "video.mp4", time.Time{}, bytes.NewReader(m.videoData))
		default:
			http.NotFound(w, r)
		}
	}))
	tlsSrv.Listener = ln
	tlsSrv.StartTLS()
	defer tlsSrv.Close()
	m.base = tlsSrv.URL

	proxyAddr, connects := startConnectProxy(t, "Basic "+base64.StdEncoding.EncodeToString([]byte("user:pass")))
	env := newTestEnv(t, "")
	env.cfg.UpstreamProxy = "http://user:pass@" + proxyAddr
	up, err := NewUpstream(env.cfg)
	if err != nil {
		t.Fatal(err)
	}
	up.insecureTLS = true
	up.mobileBase = tlsSrv.URL
	up.webBase = tlsSrv.URL
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	ex, err := up.FetchVideo(ctx, fixtureVideoID)
	if err != nil {
		t.Fatalf("proxied TLS fetch failed: %v", err)
	}
	if len(ex.Videos) != 1 || ex.Videos[0].ID != fixtureVideoID {
		t.Fatalf("proxied fetch returned wrong data: %+v", ex.Videos)
	}
	if connects.Load() == 0 {
		t.Fatalf("CONNECT proxy was not used")
	}
	// media range through the proxy too
	row := ex.Media[0]
	for _, md := range ex.Media {
		if md.Kind == "video" {
			row = md
		}
	}
	resp, err := up.OpenMedia(ctx, row.URL, http.MethodGet, "bytes=0-1")
	if err != nil {
		t.Fatalf("proxied media failed: %v", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 206 || len(b) != 2 || !strings.HasPrefix(resp.Header.Get("Content-Range"), "bytes 0-1/") {
		t.Fatalf("proxied media range wrong: %d %q %d", resp.StatusCode, resp.Header.Get("Content-Range"), len(b))
	}

	// wrong credentials must not silently fall back to direct
	badCfg := *env.cfg
	badCfg.UpstreamProxy = "http://user:wrong@" + proxyAddr
	badUp, _ := NewUpstream(&badCfg)
	badUp.insecureTLS = true
	badUp.mobileBase = tlsSrv.URL
	badUp.webBase = tlsSrv.URL
	if _, err := badUp.FetchVideo(ctx, fixtureVideoID); err == nil {
		t.Fatalf("proxy auth failure should fail the fetch")
	}
	if os.Getenv("TOKLIB_DEBUG") != "" {
		t.Logf("connects=%d", connects.Load())
	}
}
