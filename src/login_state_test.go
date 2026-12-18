package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// loginStateWorkerScript mimics the collector worker protocol for tests of personal-feed login
// state handling. Its behaviour is chosen by the worker-mode file in the test directory.
const loginStateWorkerScript = `'use strict';
const fs = require('fs');
const path = require('path');
const readline = require('readline');
const dir = __dirname;
const callsFile = path.join(dir, 'calls.log');
const modeFile = path.join(dir, 'worker-mode');
const mode = () => { try { return fs.readFileSync(modeFile, 'utf8').trim(); } catch (e) { return 'closed'; } };
const item = (id, desc) => ({ id, desc, author: { id: '1', uniqueId: 'fake', nickname: 'Fake' }, stats: {}, video: { duration: 5, playAddr: 'https://v16-webapp-prime.tiktok.com/video/' + id + '.mp4', cover: 'https://p16.tiktokcdn.com/' + id + '.jpg' } });
let sessionFeedCalls = 0;
const rl = readline.createInterface({ input: process.stdin });
rl.on('line', (line) => {
  let r = {}; try { r = JSON.parse(line); } catch (e) { return; }
  const reply = (o) => { o.id = r.id; process.stdout.write(JSON.stringify(o) + '\n'); };
  fs.appendFileSync(callsFile, JSON.stringify({ cmd: r.cmd || '', mode: r.mode || '', useSession: !!r.useSession }) + '\n');
  if (r.cmd === 'slow') { setTimeout(() => reply({ ok: true }), 300); return; }
  const m = mode();
  if (r.cmd === 'session_reset') return reply({ ok: true, logged_in: m === 'expired_then_ok', kept: m === 'expired_then_ok' ? 1 : 0 });
  if (r.mode === 'feed' && r.useSession) {
    sessionFeedCalls++;
    if (m === 'closed') return reply({ ok: false, error: 'browserContext.cookies: Target page, context or browser has been closed' });
    if (m === 'die') process.exit(0);
    if (m === 'expired') return reply({ ok: false, code: 'session_expired', error: 'login session expired' });
    if (m === 'expired_then_ok') {
      if (sessionFeedCalls === 1) return reply({ ok: false, code: 'session_expired', error: 'login session expired' });
      return reply({ ok: true, kind: 'feed', items: [item('7400000000000000777', 'Personal feed')], cookies: [], user_agent: 'FakeUA', has_more: false });
    }
    if (m === 'empty') return reply({ ok: true, kind: 'feed', items: [], cookies: [] });
  }
  if (r.mode === 'feed') return reply({ ok: true, kind: 'feed', items: [item('7400000000000000001', 'Anonymous fallback')], cookies: [], user_agent: 'FakeUA', has_more: false });
  return reply({ ok: false, error: 'unexpected command' });
});
`

func newLoginStateUpstream(t *testing.T, mode string) (*Upstream, string, *Config) {
	t.Helper()
	dir := t.TempDir()
	profile := filepath.Join(dir, "profile")
	if err := os.MkdirAll(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(dir, "collect.js")
	if err := os.WriteFile(script, []byte(loginStateWorkerScript), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "worker-mode"), []byte(mode), 0o600); err != nil {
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
	return up, dir, cfg
}

func assertLoginStatePersisted(t *testing.T, up *Upstream, dir, wantState, wantFile string) {
	t.Helper()
	if got := up.LoginState(); got != wantState {
		t.Fatalf("login state = %s, want %s", got, wantState)
	}
	b, err := os.ReadFile(filepath.Join(dir, "login-state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(b)); got != wantFile {
		t.Fatalf("persisted login-state.json = %s, want %s", got, wantFile)
	}
}

func readWorkerCalls(t *testing.T, dir string) string {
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

func TestPersonalFeedTransientErrorsKeepLoginActive(t *testing.T) {
	cases := []struct {
		name, mode, wantErr string
	}{
		{"browser closed reply", "closed", "browser has been closed"},
		{"worker exits mid-request", "die", "EOF"},
		{"empty personal feed", "empty", "no videos"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			up, dir, _ := newLoginStateUpstream(t, tc.mode)
			ex, err := up.CollectFeedSession(context.Background())
			if err == nil || ex != nil {
				t.Fatalf("CollectFeedSession = (%+v, %v), want error", ex, err)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %v, want it to mention %q", err, tc.wantErr)
			}
			assertLoginStatePersisted(t, up, dir, loginActive, `{"state":"active"}`)
			if calls := readWorkerCalls(t, dir); strings.Contains(calls, `"cmd":"session_reset"`) {
				t.Fatalf("transient error triggered session_reset: %s", calls)
			}
		})
	}
}

func TestPersonalFeedCanceledContextKeepsLoginActive(t *testing.T) {
	t.Run("pre-canceled context never calls the worker", func(t *testing.T) {
		up, dir, _ := newLoginStateUpstream(t, "closed")
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		ex, err := up.CollectFeedSession(ctx)
		if !errors.Is(err, context.Canceled) || ex != nil {
			t.Fatalf("CollectFeedSession = (%+v, %v), want context.Canceled", ex, err)
		}
		assertLoginStatePersisted(t, up, dir, loginActive, `{"state":"active"}`)
		if calls := readWorkerCalls(t, dir); calls != "" {
			t.Fatalf("canceled request reached the worker: %s", calls)
		}
	})

	t.Run("context timeout while waiting behind a busy worker", func(t *testing.T) {
		up, dir, _ := newLoginStateUpstream(t, "closed")
		slowDone := make(chan error, 1)
		go func() {
			_, err := up.worker.call(context.Background(), map[string]any{"cmd": "slow"})
			slowDone <- err
		}()
		time.Sleep(40 * time.Millisecond)
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		ex, err := up.CollectFeedSession(ctx)
		if !errors.Is(err, context.DeadlineExceeded) || ex != nil {
			t.Fatalf("CollectFeedSession = (%+v, %v), want context.DeadlineExceeded", ex, err)
		}
		if err := <-slowDone; err != nil {
			t.Fatalf("slow worker call: %v", err)
		}
		assertLoginStatePersisted(t, up, dir, loginActive, `{"state":"active"}`)
		calls := readWorkerCalls(t, dir)
		if !strings.Contains(calls, `"cmd":"slow"`) || strings.Contains(calls, `"useSession":true`) {
			t.Fatalf("worker calls = %s, want slow only (no session feed, no reset)", calls)
		}
		if strings.Contains(calls, `"cmd":"session_reset"`) {
			t.Fatalf("timeout triggered session_reset: %s", calls)
		}
	})
}

func TestPersonalFeedRealSessionExpiredMarksLoginExpired(t *testing.T) {
	t.Run("explicit session_expired resets then expires", func(t *testing.T) {
		up, dir, _ := newLoginStateUpstream(t, "expired")
		ex, err := up.CollectFeedSession(context.Background())
		if !errors.Is(err, ErrSessionExpired) || ex != nil {
			t.Fatalf("CollectFeedSession = (%+v, %v), want ErrSessionExpired", ex, err)
		}
		assertLoginStatePersisted(t, up, dir, loginExpired, `{"state":"expired"}`)
		calls := readWorkerCalls(t, dir)
		if !strings.Contains(calls, `"mode":"feed","useSession":true`) || !strings.Contains(calls, `"cmd":"session_reset"`) {
			t.Fatalf("worker calls = %s, want session feed then session_reset", calls)
		}
	})

	t.Run("reset stops on logged_in false", func(t *testing.T) {
		up, dir, _ := newLoginStateUpstream(t, "expired")
		_, err := up.CollectFeedSession(context.Background())
		if !errors.Is(err, ErrSessionExpired) {
			t.Fatalf("err = %v, want ErrSessionExpired", err)
		}
		calls := readWorkerCalls(t, dir)
		if got := strings.Count(calls, `"mode":"feed","useSession":true`); got != 1 {
			t.Fatalf("session feed attempts = %d, want 1 (no retry when reset did not keep login): %s", got, calls)
		}
	})

	t.Run("reset that keeps login and retry succeeds", func(t *testing.T) {
		up, dir, _ := newLoginStateUpstream(t, "expired_then_ok")
		ex, err := up.CollectFeedSession(context.Background())
		if err != nil || ex == nil || len(ex.Videos) != 1 || ex.Videos[0].ID != "7400000000000000777" {
			t.Fatalf("CollectFeedSession = (%+v, %v), want retried personal feed", ex, err)
		}
		assertLoginStatePersisted(t, up, dir, loginActive, `{"state":"active"}`)
		calls := readWorkerCalls(t, dir)
		if !strings.Contains(calls, `"cmd":"session_reset"`) || strings.Count(calls, `"mode":"feed","useSession":true`) != 2 {
			t.Fatalf("worker calls = %s, want session_reset and two session feed attempts", calls)
		}
	})
}

func TestPersonalFeedTransientErrorFallsBackToAnonymous(t *testing.T) {
	up, dir, cfg := newLoginStateUpstream(t, "closed")
	st, err := OpenStore(filepath.Join(dir, "toklib.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	svc := NewService(cfg, up, st)
	videos, err := svc.collectFeedOnce(context.Background())
	if err != nil {
		t.Fatalf("collectFeedOnce: %v", err)
	}
	if len(videos) != 1 || videos[0].ID != "7400000000000000001" {
		t.Fatalf("videos = %+v, want anonymous fallback item", videos)
	}
	assertLoginStatePersisted(t, up, dir, loginActive, `{"state":"active"}`)
	calls := readWorkerCalls(t, dir)
	if !strings.Contains(calls, `"mode":"feed","useSession":true`) || !strings.Contains(calls, `"mode":"feed","useSession":false`) {
		t.Fatalf("worker calls = %s, want a session feed attempt followed by anonymous fallback", calls)
	}
	if strings.Contains(calls, `"cmd":"session_reset"`) {
		t.Fatalf("anonymous fallback triggered session_reset: %s", calls)
	}
}
