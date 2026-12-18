package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const fakeEpisodesRaceWorker = `'use strict';
const fs = require('fs');
const path = require('path');
const readline = require('readline');
const dir = __dirname;
const calls = path.join(dir, 'calls.log');
const countFile = path.join(dir, 'episodes-count');
const errFile = path.join(dir, 'episodes-error');
const total = 116;
const item = (n) => {
  const id = n === 1 ? '7715280724953156885' : '771528072495315' + String(6885 + n);
  return {
    id, desc: 'My GOD Only Says Yes Episode ' + n, createTime: 1797400000 + n, isAd: n <= 10,
    author: { id: '9', uniqueId: 'skybridgetv_ca_01', nickname: 'Skybridge TV' },
    stats: { diggCount: 1, commentCount: 0, shareCount: 0, playCount: 2 },
    video: { duration: 273, width: 576, height: 1024, cover: 'https://p16.tiktokcdn.com/cover/' + id + '.jpg', playAddr: 'https://v16-webapp-prime.tiktok.com/video/' + id + '.mp4', downloadAddr: 'https://v16-webapp-prime.tiktok.com/video/' + id + '-dl.mp4', playable: true, bitrateInfo: [] },
    dramaInfo: { dramaID: '7715233405928641556', dramaName: 'My GOD Only Says Yes', numVideos: total, isLimitedFree: true, DramaVideoData: { EpisodeNumber: n } },
  };
};
const cookie = [{ name: 'sessionid', value: 'fake-session-id-value-123456', domain: '.tiktok.com' }];
const rl = readline.createInterface({ input: process.stdin });
rl.on('line', (line) => {
  let r = {}; try { r = JSON.parse(line); } catch (e) { return; }
  const reply = (o) => { o.id = r.id; process.stdout.write(JSON.stringify(o) + '\n'); };
  fs.appendFileSync(calls, JSON.stringify({ mode: r.mode || r.cmd || '', arg: r.arg || '', useSession: !!r.useSession }) + '\n');
  if (r.mode === 'episodes' && r.useSession) {
    let n = 0; try { n = parseInt(fs.readFileSync(countFile, 'utf8'), 10) || 0; } catch (e) {}
    fs.writeFileSync(countFile, String(n + 1));
    let err = ''; try { err = fs.readFileSync(errFile, 'utf8').trim(); } catch (e) {}
    if (n === 0 && err) {
      if (err === 'session_expired') return reply({ ok: false, code: 'session_expired', error: 'login session expired' });
      return reply({ ok: false, error: err });
    }
    const items = [];
    for (let i = 1; i <= 6; i++) items.push(item(i));
    return reply({ ok: true, kind: 'episodes', items, drama_id: r.arg, total, pages: 1, incomplete: false, warning: '', cookies: cookie, user_agent: 'FakeUA/1.0' });
  }
  return reply({ ok: false, error: 'unexpected command' });
});
`

func newEpisodesRaceUpstream(t *testing.T, firstError string) (*Upstream, string) {
	t.Helper()
	dir := t.TempDir()
	profile := filepath.Join(dir, "profile")
	if err := os.MkdirAll(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(dir, "collect.js")
	if err := os.WriteFile(script, []byte(fakeEpisodesRaceWorker), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "episodes-error"), []byte(firstError), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "login-state.json"), []byte(`{"state":"active"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &Config{
		DataDir: dir, ProfileDir: profile,
		CollectorPath: script, CollectorNode: "node", CollectorWorker: true,
		MaxFeedItems: 10, ProfilePages: 3, CollectTimeout: 5 * time.Second,
		MetadataTTL: time.Minute, FeedTTL: time.Minute, RequestTimeout: 5 * time.Second,
		MaxBodyBytes: 8 << 20, MaxUpstreamConcurrency: 2, UpstreamMinInterval: 0,
	}
	up, err := NewUpstream(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(up.Close)
	if up.LoginState() != loginActive {
		t.Fatalf("initial login state = %s, want active", up.LoginState())
	}
	return up, dir
}

func episodesWorkerCalls(t *testing.T, dir string) int {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "calls.log"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(b), `"mode":"episodes"`)
}

func TestDramaEpisodesRetriesTransientNavigationRace(t *testing.T) {
	cases := []struct {
		name, firstError string
	}{
		{"execution context destroyed", "page.evaluate: Execution context was destroyed, most likely because of a navigation"},
		{"cannot find context", "page.evaluate: Cannot find context with specified id"},
		{"navigating frame detached", "page.evaluate: Navigating frame was detached"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			up, dir := newEpisodesRaceUpstream(t, tc.firstError)
			ex, err := up.CollectDramaEpisodes(context.Background(), fakeDramaID)
			if err != nil {
				t.Fatalf("CollectDramaEpisodes: %v", err)
			}
			if len(ex.Videos) != 6 || ex.Total != 116 || ex.Incomplete || ex.Warning != "" {
				t.Fatalf("episodes = videos:%d total:%d incomplete:%v warning:%q", len(ex.Videos), ex.Total, ex.Incomplete, ex.Warning)
			}
			seen := map[string]bool{}
			for i, v := range ex.Videos {
				want := i + 1
				if v.ID != fakeEpisodeID(want) || v.EpisodeNumber != want {
					t.Fatalf("video[%d] = id:%s ep:%d, want %s/%d", i, v.ID, v.EpisodeNumber, fakeEpisodeID(want), want)
				}
				if seen[v.ID] {
					t.Fatalf("duplicate episode %s after retry", v.ID)
				}
				seen[v.ID] = true
			}
			if got := episodesWorkerCalls(t, dir); got != 2 {
				t.Fatalf("episodes worker calls = %d, want 2 (one retry)", got)
			}
			if up.LoginState() != loginActive {
				t.Fatalf("login state = %s, want active", up.LoginState())
			}
			b, _ := os.ReadFile(filepath.Join(dir, "login-state.json"))
			if string(bytes.TrimSpace(b)) != `{"state":"active"}` {
				t.Fatalf("persisted login state = %s", b)
			}
		})
	}
}

func TestDramaEpisodesNavigationRaceSkipsShutdownErrors(t *testing.T) {
	cases := []struct {
		name, firstError, wantErr string
	}{
		{"browser closed reply", "browserContext.cookies: Target page, context or browser has been closed", "browser has been closed"},
		{"target closed", "page.evaluate: Target closed", "Target closed"},
		{"generic HTTP error", "TikTok returned HTTP 500 (rate limited or unavailable); try again shortly", "HTTP 500"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			up, dir := newEpisodesRaceUpstream(t, tc.firstError)
			ex, err := up.CollectDramaEpisodes(context.Background(), fakeDramaID)
			if err == nil || ex != nil {
				t.Fatalf("CollectDramaEpisodes = (%+v, %v), want error", ex, err)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %v, want it to mention %q", err, tc.wantErr)
			}
			if got := episodesWorkerCalls(t, dir); got != 1 {
				t.Fatalf("episodes worker calls = %d, want 1 (no retry)", got)
			}
			if up.LoginState() != loginActive {
				t.Fatalf("login state = %s, want active", up.LoginState())
			}
			b, _ := os.ReadFile(filepath.Join(dir, "login-state.json"))
			if string(bytes.TrimSpace(b)) != `{"state":"active"}` {
				t.Fatalf("persisted login state = %s", b)
			}
		})
	}
}

func TestDramaEpisodesSessionExpiredStillExpiresWithoutRetry(t *testing.T) {
	up, dir := newEpisodesRaceUpstream(t, "session_expired")
	ex, err := up.CollectDramaEpisodes(context.Background(), fakeDramaID)
	if !errors.Is(err, ErrSessionExpired) || ex != nil {
		t.Fatalf("CollectDramaEpisodes = (%+v, %v), want ErrSessionExpired", ex, err)
	}
	if got := episodesWorkerCalls(t, dir); got != 1 {
		t.Fatalf("episodes worker calls = %d, want 1", got)
	}
	if up.LoginState() != loginExpired {
		t.Fatalf("login state = %s, want expired", up.LoginState())
	}
	b, _ := os.ReadFile(filepath.Join(dir, "login-state.json"))
	if string(bytes.TrimSpace(b)) != `{"state":"expired"}` {
		t.Fatalf("persisted login state = %s", b)
	}
}
