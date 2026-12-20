package main

import (
	"bufio"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Stub playwright: a fake Chromium with a fake persistent context, so the real collect.js idle
// watchdog can be exercised without a browser. Every close is appended to $WD_LOG.
const watchdogStubPlaywright = `
const fs = require('fs');
const log = (s) => fs.appendFileSync(process.env.WD_LOG, Date.now() + ' ' + s + '\n');
class P {
  constructor(tag, url) { this.tag = tag; this._url = url; this._closed = false; }
  url() { return this._url; }
  isClosed() { return this._closed; }
  async close() { this._closed = true; log('close ' + this.tag); }
  async route() {}
  async goto(u) { this._url = u; return { status: () => 200 }; }
  async waitForTimeout() {}
  async evaluate() { return { title: 'Log in | TikTok', text: '', hasQr: true }; }
  locator() {
    const l = { first: () => l, click: async () => {}, waitFor: async () => {}, isVisible: async () => false, screenshot: async () => Buffer.alloc(600, 1) };
    return l;
  }
}
const pages = [new P('blank', 'about:blank'), new P('stray-session-page', 'https://www.tiktok.com/stray')];
let n = 0;
const ctx = {
  cookies: async () => [],
  pages: () => pages.filter((p) => !p._closed),
  newPage: async () => { const p = new P('login' + (++n), 'about:blank'); pages.push(p); return p; },
  route: async () => {},
  close: async () => {},
};
const strayCtx = { _closed: false, close: async function () { this._closed = true; log('close stray-ctx'); } };
const browser = { isConnected: () => true, contexts: () => (strayCtx._closed ? [] : [strayCtx]), close: async () => {} };
module.exports = { chromium: {
  launch: async (o) => { log('launch ' + JSON.stringify(o.args)); return browser; },
  launchPersistentContext: async (d, o) => { log('persistent ' + JSON.stringify(o.args)); return ctx; },
} };
`

func TestCollectorIdleWatchdogClosesLeakedPages(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not available")
	}
	dir := t.TempDir()
	stubDir := filepath.Join(dir, "stubpw")
	if err := os.MkdirAll(stubDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stubDir, "index.js"), []byte(watchdogStubPlaywright), 0o644); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(dir, "wd.log")
	cmd := exec.Command("node", "collector/collect.js", "serve")
	cmd.Env = append(os.Environ(),
		"TOKLIB_PLAYWRIGHT="+stubDir,
		"TOKLIB_PROFILE_DIR="+filepath.Join(dir, "profile"),
		"TOKLIB_WATCHDOG_MS=100",
		"TOKLIB_LOGIN_PAGE_MAX_MS=800",
		"WD_LOG="+logPath,
	)
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stdin.Close(); _ = cmd.Wait() }()

	if _, err := stdin.Write([]byte(`{"id":1,"cmd":"login_qr"}` + "\n")); err != nil {
		t.Fatal(err)
	}
	var reply struct {
		OK    bool   `json:"ok"`
		QRPNG string `json:"qr_png"`
	}
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	if !sc.Scan() {
		t.Fatal("no reply from collector")
	}
	if err := json.Unmarshal(sc.Bytes(), &reply); err != nil || !reply.OK || reply.QRPNG == "" {
		t.Fatalf("login_qr reply unexpected: %s (%v)", sc.Text(), err)
	}
	repliedAt := time.Now()

	// The login page is fresh right after the command, so only the strays may be closed first.
	deadline := time.Now().Add(6 * time.Second)
	var logTxt string
	for time.Now().Before(deadline) {
		b, _ := os.ReadFile(logPath)
		logTxt = string(b)
		if strings.Contains(logTxt, "close login1") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !strings.Contains(logTxt, "close login1") {
		t.Fatalf("aged login page was never closed by the watchdog:\n%s", logTxt)
	}
	if since := time.Since(repliedAt); since < 600*time.Millisecond {
		// closed well before the 800 ms idle window would be a premature close
		for _, l := range strings.Split(logTxt, "\n") {
			if strings.Contains(l, "close login1") {
				t.Fatalf("login page closed only %v after its last command (limit 800ms):\n%s", since, logTxt)
			}
		}
	}
	if !strings.Contains(logTxt, "close stray-session-page") {
		t.Fatalf("stray session page not closed:\n%s", logTxt)
	}
	if !strings.Contains(logTxt, "close stray-ctx") {
		t.Fatalf("stray anonymous context not closed:\n%s", logTxt)
	}
	for _, l := range strings.Split(logTxt, "\n") {
		if strings.Contains(l, " launch [") && !strings.Contains(l, "--disable-gpu") && !strings.Contains(l, "--disable-software-rasterizer") {
			t.Fatalf("anonymous browser must launch with software GL off: %s", l)
		}
		if strings.Contains(l, " persistent [") && strings.Contains(l, "--disable-gpu") {
			t.Fatalf("signed-in session browser must keep default GPU flags unless TOKLIB_GPU_OFF=all: %s", l)
		}
	}
	if !strings.Contains(logTxt, " launch [") || !strings.Contains(logTxt, " persistent [") {
		t.Fatalf("expected both launch kinds in log:\n%s", logTxt)
	}
	if strings.Contains(logTxt, "close blank") {
		t.Fatalf("about:blank page must be left alone:\n%s", logTxt)
	}
}

func TestFeedWarmIsOptIn(t *testing.T) {
	t.Setenv("TOKLIB_FEED_WARM", "")
	t.Setenv("TOKLIB_DATA_DIR", t.TempDir())
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.FeedWarm {
		t.Fatal("feed warm loop must be off by default")
	}
	t.Setenv("TOKLIB_FEED_WARM", "1")
	cfg, err = LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.FeedWarm {
		t.Fatal("TOKLIB_FEED_WARM=1 must enable the warm loop")
	}
}
