package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const fakeSessionWorker = `'use strict';
const fs = require('fs');
const path = require('path');
const readline = require('readline');
const stateFile = path.join(__dirname, 'worker-state.json');
let state = { logged: false };
try { state = JSON.parse(fs.readFileSync(stateFile, 'utf8')); } catch (e) {}
const calls = path.join(__dirname, 'calls.log');
const item = (id) => ({ id, desc: 'Triple Heal, Infinite Stats', createTime: 1700000000, author: { id: '9', uniqueId: 'fantasticdrama111', nickname: 'FantasticDrama' }, stats: { diggCount: 1 }, video: { duration: 113, width: 1004, height: 576, playAddr: 'https://v16-webapp-prime.tiktok.com/video/' + id + '.mp4', cover: 'https://p16.tiktokcdn.com/' + id + '.jpg', bitrateInfo: [] }, dramaInfo: { dramaName: 'Triple Heal, Infinite Stats', isLimitedFree: true } });
const rl = readline.createInterface({ input: process.stdin });
rl.on('line', (line) => {
  let r = {}; try { r = JSON.parse(line); } catch (e) { return; }
  const reply = (o) => { o.id = r.id; process.stdout.write(JSON.stringify(o) + '\n'); };
  const log = { cmd: r.cmd || r.mode || '', useSession: !!r.useSession };
  if (Array.isArray(r.cookies)) log.names = r.cookies.map((c) => String(c.name) + '@' + String(c.domain));
  fs.appendFileSync(calls, JSON.stringify(log) + '\n');
  if (r.cmd === 'session_import') {
    const list = Array.isArray(r.cookies) ? r.cookies : [];
    const auth = list.some((c) => c.name === 'sessionid' && String(c.value || '').length > 10 && String(c.domain || '').replace(/^\./, '').endsWith('tiktok.com'));
    state.logged = auth;
    if (auth) { fs.writeFileSync(stateFile, JSON.stringify(state)); return reply({ ok: true, logged_in: true, imported: list.length }); }
    return reply({ ok: false, logged_in: false, step: 'error', message: 'No TikTok session cookies to import.' });
  }
  if (r.cmd === 'login_status') return reply({ ok: true, logged_in: !!state.logged });
  if (r.mode === 'video' && r.useSession) {
    if (!state.logged) return reply({ ok: false, code: 'session_expired', error: 'login session expired' });
    return reply({ ok: true, kind: 'video', items: [item(r.arg)], creator: { id: '9', uniqueId: 'fantasticdrama111', nickname: 'FantasticDrama' }, playlist: '', cookies: [{ name: 'sessionid', value: 'fake-session-id-value-123456', domain: '.tiktok.com' }, { name: 'ttwid', value: 'ttwid-value', domain: '.tiktok.com' }], user_agent: 'FakeUA/1.0', has_more: false });
  }
  if (r.mode === 'feed') return reply({ ok: true, kind: 'feed', items: [], cookies: [] });
  return reply({ ok: false, error: 'unexpected command' });
});
`

func newSessionTestConfig(t *testing.T) (*Config, string) {
	t.Helper()
	dir := t.TempDir()
	profile := filepath.Join(dir, "profile")
	if err := os.MkdirAll(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "collect.js"), []byte(fakeSessionWorker), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &Config{
		DataDir: dir, ProfileDir: profile,
		CollectorPath: filepath.Join(dir, "collect.js"), CollectorNode: "node", CollectorWorker: true,
		MaxFeedItems: 10, ProfilePages: 3, CollectTimeout: 10 * time.Second,
		MetadataTTL: time.Minute, FeedTTL: time.Minute,
		UpstreamMinInterval: 0, MaxUpstreamConcurrency: 2, MaxBodyBytes: 8 << 20, RequestTimeout: 5 * time.Second,
	}
	return cfg, dir
}

func TestImportSessionFileAndState(t *testing.T) {
	cookies := `[
	  {"name":"sessionid","value":"fake-session-secret-value-123456","domain":".tiktok.com","path":"/","expires":1893456000,"httpOnly":true,"secure":true,"sameSite":"Lax"},
	  {"name":"ttwid","value":"ttwid-value","domain":".tiktok.com","path":"/","expires":-1,"httpOnly":false,"secure":true,"sameSite":"Lax"},
	  {"name":"not_tiktok","value":"drop-me","domain":".example.com","path":"/","expires":-1,"secure":true,"sameSite":"Lax"}
	]`
	t.Run("imports, activates, removes file", func(t *testing.T) {
		cfg, dir := newSessionTestConfig(t)
		_ = os.WriteFile(filepath.Join(dir, "login-state.json"), []byte(`{"state":"awaiting"}`), 0o600)
		imp := cfg.SessionImportPath()
		if imp == "" || imp != filepath.Join(cfg.ProfileDir, "session-import.json") {
			t.Fatalf("import path = %q", imp)
		}
		if err := os.WriteFile(imp, []byte(cookies), 0o600); err != nil {
			t.Fatal(err)
		}
		up, err := NewUpstream(cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer up.Close()
		if up.LoginState() != loginAwaiting {
			t.Fatalf("initial state = %s", up.LoginState())
		}
		ok, err := up.ImportSessionFile(context.Background())
		if err != nil || !ok {
			t.Fatalf("ImportSessionFile ok=%v err=%v", ok, err)
		}
		if up.LoginState() != loginActive {
			t.Fatalf("state = %s, want active", up.LoginState())
		}
		if _, err := os.Stat(imp); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("import file still present: %v", err)
		}
		b, _ := os.ReadFile(filepath.Join(dir, "login-state.json"))
		if string(bytes.TrimSpace(b)) != `{"state":"active"}` {
			t.Fatalf("persisted state = %s", b)
		}
		calls, _ := os.ReadFile(filepath.Join(dir, "calls.log"))
		if !strings.Contains(string(calls), `"cmd":"session_import"`) {
			t.Fatalf("worker did not receive session_import: %s", calls)
		}
		if strings.Contains(string(calls), "example.com") {
			t.Fatalf("non-TikTok cookie was forwarded to worker: %s", calls)
		}
		if st, err := up.CheckLoginStatus(context.Background()); err != nil || st != loginActive {
			t.Fatalf("CheckLoginStatus = %s, %v", st, err)
		}
	})

	t.Run("invalid file leaves state and file", func(t *testing.T) {
		cfg, dir := newSessionTestConfig(t)
		_ = os.WriteFile(filepath.Join(dir, "login-state.json"), []byte(`{"state":"awaiting"}`), 0o600)
		imp := cfg.SessionImportPath()
		if err := os.WriteFile(imp, []byte(`{not json`), 0o600); err != nil {
			t.Fatal(err)
		}
		up, err := NewUpstream(cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer up.Close()
		ok, err := up.ImportSessionFile(context.Background())
		if err == nil || ok {
			t.Fatalf("ImportSessionFile ok=%v err=%v, want error", ok, err)
		}
		if up.LoginState() != loginAwaiting {
			t.Fatalf("state changed to %s", up.LoginState())
		}
		if _, serr := os.Stat(imp); serr != nil {
			t.Fatalf("invalid import file was removed: %v", serr)
		}
	})

	t.Run("rejects imports without a TikTok login", func(t *testing.T) {
		cfg, dir := newSessionTestConfig(t)
		_ = os.WriteFile(filepath.Join(dir, "login-state.json"), []byte(`{"state":"awaiting"}`), 0o600)
		up, err := NewUpstream(cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer up.Close()
		// No sessionid cookie: the worker never reports logged_in and the state stays awaiting.
		err = up.ImportSession(context.Background(), []importCookie{{Name: "ttwid", Value: "public-value", Domain: ".tiktok.com", Path: "/", Expires: -1, Secure: true, SameSite: "Lax"}})
		if err == nil {
			t.Fatal("ImportSession accepted cookies without a session")
		}
		if strings.Contains(err.Error(), "public-value") {
			t.Fatalf("error leaked a cookie value: %v", err)
		}
		if up.LoginState() != loginAwaiting {
			t.Fatalf("state = %s, want awaiting", up.LoginState())
		}
		// Only non-TikTok domains: rejected before reaching the worker.
		err = up.ImportSession(context.Background(), []importCookie{{Name: "sessionid", Value: "value-for-other-site", Domain: ".example.com", Path: "/", Expires: -1, Secure: true, SameSite: "Lax"}})
		if err == nil || strings.Contains(err.Error(), "value-for-other-site") {
			t.Fatalf("non-TikTok cookie error = %v", err)
		}
	})
}

func TestFetchVideoUsesSignedInSessionCollector(t *testing.T) {
	const id = "7711316667040681236"
	var hits atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><body>login-gated video</body></html>`))
	}))
	defer upstream.Close()

	t.Run("login-gated video resolves through the copied session", func(t *testing.T) {
		cfg, dir := newSessionTestConfig(t)
		_ = os.WriteFile(filepath.Join(dir, "login-state.json"), []byte(`{"state":"active"}`), 0o600)
		_ = os.WriteFile(filepath.Join(dir, "worker-state.json"), []byte(`{"logged":true}`), 0o600)
		up, err := NewUpstream(cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer up.Close()
		up.mobileBase, up.webBase = upstream.URL, upstream.URL
		ex, err := up.FetchVideo(context.Background(), id)
		if err != nil {
			t.Fatalf("FetchVideo: %v", err)
		}
		if len(ex.Videos) != 1 || ex.Videos[0].ID != id || !ex.Videos[0].HasPlay || ex.Videos[0].Paid {
			t.Fatalf("videos = %+v", ex.Videos)
		}
		foundMedia := false
		for _, m := range ex.Media {
			if m.Key == "v:"+id {
				foundMedia = true
				if !strings.Contains(m.URL, id) || !strings.Contains(m.Cookie, "sessionid=fake-session-id-value-123456") {
					t.Fatalf("video media row = %+v", m)
				}
			}
		}
		if !foundMedia {
			t.Fatalf("missing video media row in %+v", ex.Media)
		}
		calls, _ := os.ReadFile(filepath.Join(dir, "calls.log"))
		if !strings.Contains(string(calls), `"cmd":"video","useSession":true`) {
			t.Fatalf("session video mode was not called: %s", calls)
		}
	})

	t.Run("signed out never calls the session collector", func(t *testing.T) {
		cfg, dir := newSessionTestConfig(t)
		_ = os.WriteFile(filepath.Join(dir, "login-state.json"), []byte(`{"state":"anonymous"}`), 0o600)
		_ = os.WriteFile(filepath.Join(dir, "worker-state.json"), []byte(`{"logged":false}`), 0o600)
		up, err := NewUpstream(cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer up.Close()
		up.mobileBase, up.webBase = upstream.URL, upstream.URL
		if _, err := up.FetchVideo(context.Background(), id); err == nil || !errors.Is(err, ErrNoItems) {
			t.Fatalf("FetchVideo err = %v, want ErrNoItems", err)
		}
		calls, _ := os.ReadFile(filepath.Join(dir, "calls.log"))
		if strings.Contains(string(calls), `"cmd":"video"`) {
			t.Fatalf("signed-out FetchVideo used the session collector: %s", calls)
		}
	})

	t.Run("expired copied session marks login expired", func(t *testing.T) {
		cfg, dir := newSessionTestConfig(t)
		_ = os.WriteFile(filepath.Join(dir, "login-state.json"), []byte(`{"state":"active"}`), 0o600)
		_ = os.WriteFile(filepath.Join(dir, "worker-state.json"), []byte(`{"logged":false}`), 0o600)
		up, err := NewUpstream(cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer up.Close()
		up.mobileBase, up.webBase = upstream.URL, upstream.URL
		if _, err := up.FetchVideo(context.Background(), id); err == nil {
			t.Fatal("FetchVideo succeeded with an expired session")
		}
		if up.LoginState() != loginExpired {
			t.Fatalf("state = %s, want expired", up.LoginState())
		}
	})

	t.Run("resolve input stores local video route and media from session", func(t *testing.T) {
		cfg, dir := newSessionTestConfig(t)
		_ = os.WriteFile(filepath.Join(dir, "login-state.json"), []byte(`{"state":"active"}`), 0o600)
		_ = os.WriteFile(filepath.Join(dir, "worker-state.json"), []byte(`{"logged":true}`), 0o600)
		up, err := NewUpstream(cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer up.Close()
		up.mobileBase, up.webBase = upstream.URL, upstream.URL
		st, err := OpenStore(filepath.Join(dir, "toklib.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		svc := NewService(cfg, up, st)
		res, err := svc.ResolveInput(context.Background(), "https://www.tiktok.com/@fantasticdrama111/video/"+id)
		if err != nil {
			t.Fatalf("ResolveInput: %v", err)
		}
		if res.Kind != "video" || res.Video == nil || res.Video.ID != id || !res.Video.HasPlay || res.Video.Play != "/s/v/"+id {
			t.Fatalf("resolve result = %+v video=%+v", res, res.Video)
		}
		row, ok, err := st.MediaGet("v:" + id)
		if err != nil || !ok || row.URL == "" || !strings.Contains(row.Cookie, "sessionid=fake-session-id-value-123456") {
			t.Fatalf("stored media row ok=%v err=%v row=%+v", ok, err, row)
		}
	})
}
