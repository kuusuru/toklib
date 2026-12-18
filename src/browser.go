package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

var ErrNoCollector = errors.New("browser collector not configured")

const browserUA = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

type browserCookie struct {
	Name    string  `json:"name"`
	Value   string  `json:"value"`
	Domain  string  `json:"domain"`
	Path    string  `json:"path"`
	Expires float64 `json:"expires"`
}

type browserSession struct {
	cookieHeader string
	ua           string
	at           time.Time
}

type limitedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := len(p)
	if room := l.max - l.buf.Len(); room > 0 {
		if len(p) > room {
			p = p[:room]
		}
		l.buf.Write(p)
	}
	return n, nil
}

func (l *limitedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.TrimSpace(l.buf.String())
}

func (l *limitedBuffer) Reset() {
	l.mu.Lock()
	l.buf.Reset()
	l.mu.Unlock()
}

func defaultCollectorNode(cfg *Config) string {
	if cfg.CollectorNode != "" {
		return cfg.CollectorNode
	}
	return "node"
}

func cookieHeader(cookies []browserCookie, now time.Time) string {
	parts := make([]string, 0, len(cookies))
	seen := map[string]bool{}
	for _, c := range cookies {
		if c.Name == "" || seen[c.Name] {
			continue
		}
		if d := strings.ToLower(c.Domain); d != "" && !strings.Contains(d, "tiktok.com") {
			continue
		}
		if c.Expires > 0 && float64(now.Unix()) > c.Expires {
			continue
		}
		seen[c.Name] = true
		parts = append(parts, c.Name+"="+c.Value)
	}
	return strings.Join(parts, "; ")
}

func (u *Upstream) sessionHeaders() (ua, cookie string) {
	u.sessMu.RLock()
	defer u.sessMu.RUnlock()
	if u.sess.cookieHeader != "" && time.Since(u.sess.at) < 45*time.Minute {
		return u.sess.ua, u.sess.cookieHeader
	}
	return "", ""
}

func collectorEnv(cfg *Config, maxItems, maxPages int) []string {
	if maxItems <= 0 {
		maxItems = cfg.MaxFeedItems
	}
	if maxItems <= 0 {
		maxItems = 30
	}
	env := append(os.Environ(),
		"TOKLIB_PROXY="+cfg.UpstreamProxy,
		"TOKLIB_CHROME="+cfg.ChromePath,
		"TOKLIB_MAX_ITEMS="+strconv.Itoa(maxItems),
	)
	if maxPages > 0 {
		env = append(env, "TOKLIB_PROFILE_PAGES="+strconv.Itoa(maxPages))
	}
	if cfg.NoSandbox {
		env = append(env, "TOKLIB_NO_SANDBOX=1")
	}
	return env
}

func (cfg *Config) collectorCommand(args ...string) *exec.Cmd {
	cmd := exec.Command(defaultCollectorNode(cfg), append([]string{cfg.CollectorPath}, args...)...)
	cmd.Dir = filepath.Dir(cfg.CollectorPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd
}

func killGroup(cmd *exec.Cmd) {
	if cmd != nil && cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}

// collectorWorker keeps one Node process and one warm Chromium alive across requests.
type collectorWorker struct {
	sem     chan struct{} // one command at a time; waiting respects the caller's context
	cfg     *Config
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	scanner *bufio.Scanner
	stderr  *limitedBuffer
	nextID  int64
}

func newCollectorWorker(cfg *Config) *collectorWorker {
	return &collectorWorker{cfg: cfg, stderr: &limitedBuffer{max: 4096}, sem: make(chan struct{}, 1)}
}

func (w *collectorWorker) stopLocked() {
	if w.cmd != nil {
		killGroup(w.cmd)
		_ = w.cmd.Wait()
	}
	w.cmd, w.stdin, w.scanner = nil, nil, nil
}

func (w *collectorWorker) startLocked() error {
	w.stderr.Reset()
	cmd := w.cfg.collectorCommand("serve")
	cmd.Env = collectorEnv(w.cfg, 0, 0)
	cmd.Stderr = w.stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64*1024), 8<<20)
	w.cmd, w.stdin, w.scanner = cmd, stdin, sc
	return nil
}

func (w *collectorWorker) call(ctx context.Context, req map[string]any) (map[string]any, error) {
	// Wait for the worker without blocking past the caller's deadline. A poll or page request
	// queued behind a long collect must never kill the browser/session when its own ctx expires.
	select {
	case w.sem <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-w.sem }()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if w.cmd == nil || w.cmd.Process == nil {
		if err := w.startLocked(); err != nil {
			return nil, fmt.Errorf("collector worker start: %w", err)
		}
	}
	w.nextID++
	id := w.nextID
	req["id"] = id
	b, _ := json.Marshal(req)
	b = append(b, '\n')
	if _, err := w.stdin.Write(b); err != nil {
		w.stopLocked()
		return nil, err
	}
	// Once the command is with the worker, only a genuinely hung worker (our own watchdog
	// deadline) may kill it; the caller's shorter context no longer applies here.
	dur := w.cfg.CollectTimeout
	if dur <= 0 {
		dur = 75 * time.Second
	}
	cmd := w.cmd
	timer := time.AfterFunc(dur, func() { killGroup(cmd) })
	defer timer.Stop()
	for w.scanner.Scan() {
		line := w.scanner.Bytes()
		doc, err := decodeJSON(line)
		if err != nil {
			continue
		}
		m := asMap(doc)
		if m == nil || asInt64(m["id"]) != id {
			continue
		}
		return m, nil
	}
	err := w.scanner.Err()
	stderr := w.stderr.String()
	w.stopLocked()
	if err == nil {
		err = io.EOF
	}
	if stderr != "" {
		return nil, fmt.Errorf("%w (%s)", err, stderr)
	}
	return nil, err
}

func (w *collectorWorker) close() {
	select {
	case w.sem <- struct{}{}:
		defer func() { <-w.sem }()
	default:
	}
	w.stopLocked()
}

func (u *Upstream) collectOnce(ctx context.Context, req map[string]any, maxItems, maxPages int) (map[string]any, error) {
	cctx, cancel := context.WithTimeout(ctx, u.cfg.CollectTimeout)
	defer cancel()
	mode := asString(req["mode"])
	cmd := exec.CommandContext(cctx, defaultCollectorNode(u.cfg), u.cfg.CollectorPath, mode, asString(req["arg"]))
	cmd.Dir = filepath.Dir(u.cfg.CollectorPath)
	cmd.Env = collectorEnv(u.cfg, maxItems, maxPages)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 3 * time.Second
	cmd.Cancel = func() error {
		if cmd.Process != nil {
			return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		return nil
	}
	var stdout, stderr limitedBuffer
	stdout.max, stderr.max = 8<<20, 4096
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	runErr := cmd.Run()
	doc, perr := decodeJSON(stdout.buf.Bytes())
	m := asMap(doc)
	if perr == nil && m != nil {
		return m, nil
	}
	detail := stderr.String()
	if detail == "" {
		detail = strings.TrimSpace(stdout.buf.String())
		if len(detail) > 200 {
			detail = detail[:200]
		}
	}
	if runErr != nil {
		return nil, fmt.Errorf("collector %s failed: %s", mode, detail)
	}
	return nil, fmt.Errorf("collector %s returned invalid output (stdout=%dB): %s", mode, stdout.buf.Len(), detail)
}

// Collect runs the bundled headless-Chromium collector (warm worker first, one-shot fallback)
// through the configured upstream proxy and maps its allowlisted result into the domain structs.
func (u *Upstream) Collect(ctx context.Context, mode, arg string) (*Extracted, error) {
	return u.collectPages(ctx, mode, arg, 0)
}

func (u *Upstream) collectPages(ctx context.Context, mode, arg string, pages int) (*Extracted, error) {
	if !u.cfg.CollectorReady() {
		return nil, ErrNoCollector
	}
	select {
	case u.browserSem <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-u.browserSem }()
	req := map[string]any{"mode": mode, "arg": arg, "maxItems": u.cfg.MaxFeedItems}
	if pages > 0 {
		req["maxPages"] = pages
	}
	var m map[string]any
	var err error
	if w := u.pickAnonWorker(); w != nil {
		m, err = w.call(ctx, req)
		if err != nil {
			log.Printf("collector worker %s failed (%v); one-shot fallback", mode, err)
		}
	}
	if m == nil {
		m, err = u.collectOnce(ctx, req, u.cfg.MaxFeedItems, pages)
		if err != nil {
			return nil, err
		}
	}
	return u.mapCollectorResult(m, mode)
}

func (u *Upstream) mapCollectorResult(m map[string]any, mode string) (*Extracted, error) {
	if !asBool(m["ok"]) {
		msg := CleanText(asString(m["error"]), 200)
		if msg == "" {
			msg = "collector returned an error"
		}
		return nil, fmt.Errorf("collector %s: %s", mode, msg)
	}
	rawItems := make([]map[string]any, 0, 32)
	for _, e := range asSlice(m["items"]) {
		if em := asMap(e); em != nil {
			rawItems = append(rawItems, em)
		}
	}
	ua := asString(m["user_agent"])
	if ua == "" {
		ua = browserUA
	}
	var cookies []browserCookie
	for _, e := range asSlice(m["cookies"]) {
		c := asMap(e)
		if c == nil {
			continue
		}
		exp, _ := strconv.ParseFloat(asString(c["expires"]), 64)
		cookies = append(cookies, browserCookie{Name: asString(c["name"]), Value: asString(c["value"]), Domain: asString(c["domain"]), Path: asString(c["path"]), Expires: exp})
	}
	ck := cookieHeader(cookies, time.Now())
	u.sessMu.Lock()
	u.sess = browserSession{cookieHeader: ck, ua: ua, at: time.Now()}
	u.sessMu.Unlock()

	var ex *Extracted
	if len(rawItems) > 0 {
		var err error
		ex, err = mapItemsMode(rawItems, mode == "video" || mode == "episodes")
		if err != nil {
			return nil, err
		}
	} else {
		ex = &Extracted{Source: "browser"}
	}
	ex.Source = "browser"
	ex.HasMore = asBool(m["has_more"])
	if ex.Dropped == 0 {
		ex.Dropped = asInt(m["dropped"])
	}
	if cm := asMap(m["creator"]); cm != nil {
		c := mapCreator(cm, 0)
		if c.Handle != "" {
			ex.Creator = &c
			mediaRow(&ex.Media, "a:"+c.Handle, "image", "image/jpeg", firstOr(cm["avatarLarger"], cm["avatarMedium"], cm["avatarThumb"]), "")
		}
	}
	ex.Playlist = CleanText(asString(m["playlist"]), 120)
	handle := ""
	if ex.Creator != nil {
		handle = ex.Creator.Handle
	}
	for i := range ex.Media {
		ex.Media[i].Cookie = ck
	}
	for _, pe := range asSlice(m["playlists"]) {
		pm := asMap(pe)
		if pm == nil {
			continue
		}
		raw := make([]map[string]any, 0, 64)
		for _, e := range asSlice(pm["items"]) {
			if im := asMap(e); im != nil {
				raw = append(raw, im)
			}
		}
		if len(raw) == 0 {
			continue
		}
		pex, err := mapItems(raw)
		if err != nil {
			continue
		}
		for i := range pex.Media {
			pex.Media[i].Cookie = ck
		}
		ex.Media = append(ex.Media, pex.Media...)
		title := CleanText(asString(pm["title"]), 80)
		if ds := BuildPlaylistSeries(title, handle, pex.Videos); ds != nil {
			ds.Source = "playlist"
			ex.Playlists = append(ex.Playlists, *ds)
		}
	}
	return ex, nil
}

func (u *Upstream) CollectFeed(ctx context.Context) (*Extracted, error) {
	return u.Collect(ctx, "feed", "")
}

func (u *Upstream) CollectProfile(ctx context.Context, handle string) (*Extracted, error) {
	// First-page profile resolution only needs the first batch of posts: asking the collector for
	// every deep page here made a plain @handle paste take 30-45 s. DeepenSeries still asks for more.
	return u.collectPages(ctx, "profile", handle, 1)
}

func (u *Upstream) CollectProfileDeep(ctx context.Context, handle string) (*Extracted, error) {
	return u.collectPages(ctx, "profile", handle, min(max(u.cfg.ProfilePages+1, 2), 4))
}

func (u *Upstream) CollectURL(ctx context.Context, rawurl string) (*Extracted, error) {
	return u.Collect(ctx, "url", rawurl)
}

// CollectVideoSession loads one video page in the persistent signed-in worker context so
// login-gated drama episodes resolve with their playable media.
func (u *Upstream) CollectVideoSession(ctx context.Context, id string) (*Extracted, error) {
	if u.cfg == nil || !u.cfg.LoginReady() || u.worker == nil {
		return nil, ErrLoginUnavailable
	}
	cctx, cancel := context.WithTimeout(ctx, max(u.cfg.CollectTimeout, 60*time.Second))
	defer cancel()
	m, err := u.worker.call(cctx, map[string]any{"mode": "video", "arg": id, "useSession": true, "maxItems": 4})
	if err != nil {
		return nil, err
	}
	if !asBool(m["ok"]) {
		if asString(m["code"]) == "session_expired" {
			u.setLoginState(loginExpired)
			return nil, ErrSessionExpired
		}
		return nil, fmt.Errorf("signed-in video collector: %s", CleanText(asString(m["error"]), 200))
	}
	return u.mapCollectorResult(m, "video")
}

// CollectDramaEpisodes loads the signed-in drama episode list through the persistent browser
// context. Only an active session may call this path; logged-out requests never touch worker 0.
func (u *Upstream) CollectDramaEpisodes(ctx context.Context, dramaID string) (*Extracted, error) {
	id, ok := CanonicalVideoID(dramaID)
	if !ok {
		return nil, ErrBadInput
	}
	if u.cfg == nil || !u.cfg.LoginReady() || u.worker == nil {
		return nil, ErrLoginUnavailable
	}
	if st := u.LoginState(); st != loginActive {
		if st == loginExpired {
			return nil, ErrSessionExpired
		}
		return nil, ErrNotLoggedIn
	}
	cctx, cancel := context.WithTimeout(ctx, max(u.cfg.CollectTimeout, 90*time.Second))
	defer cancel()
	req := map[string]any{"mode": "episodes", "arg": id, "useSession": true, "maxItems": 600}
	var m map[string]any
	for attempt := 0; ; attempt++ {
		var err error
		m, err = u.worker.call(cctx, req)
		if err != nil {
			return nil, err
		}
		if asBool(m["ok"]) {
			break
		}
		if asString(m["code"]) == "session_expired" {
			u.setLoginState(loginExpired)
			return nil, ErrSessionExpired
		}
		msg := asString(m["error"])
		if attempt == 0 && episodesNavigationRace(msg) {
			log.Printf("drama episodes evaluate context lost during navigation (%s); retrying once", CleanText(msg, 160))
			select {
			case <-time.After(300 * time.Millisecond):
			case <-cctx.Done():
				return nil, cctx.Err()
			}
			continue
		}
		return nil, fmt.Errorf("signed-in drama episodes collector: %s", CleanText(msg, 200))
	}
	ex, err := u.mapCollectorResult(m, "episodes")
	if err != nil {
		return nil, err
	}
	ex.Incomplete = asBool(m["incomplete"])
	ex.Warning = CleanText(asString(m["warning"]), 200)
	ex.Total = asInt(m["total"])
	return ex, nil
}

// episodesNavigationRace reports whether a drama episode collector error is the transient
// Playwright "execution context destroyed by navigation" race that can happen just after the
// signed-in worker opens the TikTok home page. Real worker or browser shutdown errors are excluded
// so they are surfaced immediately and never trigger a retry or login-state change.
func episodesNavigationRace(msg string) bool {
	m := strings.ToLower(strings.TrimSpace(msg))
	if m == "" {
		return false
	}
	for _, shutdown := range []string{"browser has been closed", "target closed", "target page, context or browser has been closed", "context closed"} {
		if strings.Contains(m, shutdown) {
			return false
		}
	}
	for _, race := range []string{
		"execution context was destroyed",
		"cannot find context",
		"because of a navigation",
		"frame was detached",
		"execution context is not available",
	} {
		if strings.Contains(m, race) {
			return true
		}
	}
	return false
}

// pickAnonWorker spreads anonymous collection across the non-session workers. Worker 0 is kept
// for login/session commands so status polls never sit behind a feed batch.
func (u *Upstream) pickAnonWorker() *collectorWorker {
	n := len(u.workers)
	if n == 0 {
		return nil
	}
	if n == 1 {
		return u.workers[0]
	}
	u.workerMu.Lock()
	defer u.workerMu.Unlock()
	start := 1 + u.workerNext%(n-1)
	u.workerNext++
	for i := 0; i < n-1; i++ {
		w := u.workers[1+(start-1+i)%(n-1)]
		if len(w.sem) == 0 {
			return w
		}
	}
	return u.workers[start]
}

// FeedCollectorCount is how many anonymous collection batches can run at once.
func (u *Upstream) FeedCollectorCount() int {
	if len(u.workers) > 1 {
		return len(u.workers) - 1
	}
	return 1
}

// Close stops every warm collector worker and the Chromium each owns.
func (u *Upstream) Close() {
	for _, w := range u.workers {
		if w != nil {
			w.close()
		}
	}
}
