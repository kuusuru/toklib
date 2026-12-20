package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os/exec"
	"strings"
	"sync"
	"time"

	utls "github.com/refraction-networking/utls"
	xproxy "golang.org/x/net/proxy"
)

const mobileUA = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Mobile/15E148 Safari/604.1"

type Upstream struct {
	cfg         *Config
	client      *http.Client
	sem         chan struct{}
	imageSem    chan struct{}
	paceMu      sync.Mutex
	last        time.Time
	mobileBase  string
	webBase     string
	insecureTLS bool
	browserSem  chan struct{}
	sessMu      sync.RWMutex
	sess        browserSession
	mediaDirect *http.Client
	pageDirect  *http.Client
	worker      *collectorWorker // worker 0: login/session/personal feed
	workers     []*collectorWorker
	workerMu    sync.Mutex
	workerNext  int
	loginMu     sync.Mutex
	loginState  string
	loginDiagMu sync.Mutex
	loginDiag   string
	loginNotice string
}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (b *bufferedConn) Read(p []byte) (int, error) { return b.r.Read(p) }

func dialViaHTTPProxy(ctx context.Context, pu *url.URL, target string) (net.Conn, error) {
	proxyAddr := pu.Host
	if pu.Port() == "" {
		proxyAddr += map[bool]string{true: ":443", false: ":80"}[pu.Scheme == "https"]
	}
	conn, err := (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext(ctx, "tcp", proxyAddr)
	if err != nil {
		return nil, err
	}
	if pu.Scheme == "https" {
		tc := tls.Client(conn, &tls.Config{ServerName: pu.Hostname(), MinVersion: tls.VersionTLS12})
		if err := tc.HandshakeContext(ctx); err != nil {
			conn.Close()
			return nil, err
		}
		conn = tc
	}
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
	defer conn.SetDeadline(time.Time{})
	req := "CONNECT " + target + " HTTP/1.1\r\nHost: " + target + "\r\n"
	if pu.User != nil {
		pw, _ := pu.User.Password()
		req += "Proxy-Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(pu.User.Username()+":"+pw)) + "\r\n"
	}
	if _, err := io.WriteString(conn, req+"\r\n"); err != nil {
		conn.Close()
		return nil, err
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: "CONNECT"})
	if err != nil {
		conn.Close()
		return nil, err
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 512))
	if resp.StatusCode != http.StatusOK {
		conn.Close()
		return nil, fmt.Errorf("proxy CONNECT returned %d", resp.StatusCode)
	}
	if br.Buffered() > 0 {
		return &bufferedConn{Conn: conn, r: br}, nil
	}
	return conn, nil
}

func dialViaSOCKS5(ctx context.Context, pu *url.URL, target string) (net.Conn, error) {
	var auth *xproxy.Auth
	if pu.User != nil {
		pw, _ := pu.User.Password()
		auth = &xproxy.Auth{User: pu.User.Username(), Password: pw}
	}
	d, err := xproxy.SOCKS5("tcp", pu.Host, auth, xproxy.Direct)
	if err != nil {
		return nil, err
	}
	type res struct {
		c   net.Conn
		err error
	}
	ch := make(chan res, 1)
	go func() { c, err := d.Dial("tcp", target); ch <- res{c, err} }()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-ch:
		return r.c, r.err
	}
}

func (u *Upstream) dialRaw(ctx context.Context, network, addr string) (net.Conn, error) {
	if u.cfg.UpstreamProxy == "" {
		return (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext(ctx, network, addr)
	}
	pu, err := url.Parse(u.cfg.UpstreamProxy)
	if err != nil {
		return nil, err
	}
	if s := strings.ToLower(pu.Scheme); s == "http" || s == "https" {
		return dialViaHTTPProxy(ctx, pu, addr)
	} else if s == "socks5" || s == "socks5h" {
		return dialViaSOCKS5(ctx, pu, addr)
	}
	return nil, errors.New("unsupported proxy scheme")
}

// dialTLS opens a uTLS (iOS fingerprint) connection over the configured proxy (or direct when none).
func (u *Upstream) dialTLS(ctx context.Context, network, addr string) (net.Conn, error) {
	return u.dialTLSMode(ctx, network, addr, true)
}

// dialDirectTLS opens the same uTLS connection straight from the server, bypassing the phone proxy
// for SSR page fetches that do not need a residential feed signature.
func (u *Upstream) dialDirectTLS(ctx context.Context, network, addr string) (net.Conn, error) {
	return u.dialTLSMode(ctx, network, addr, false)
}

func (u *Upstream) dialTLSMode(ctx context.Context, network, addr string, viaProxy bool) (net.Conn, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	var raw net.Conn
	if viaProxy {
		raw, err = u.dialRaw(ctx, network, addr)
	} else {
		raw, err = (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext(ctx, network, addr)
	}
	if err != nil {
		return nil, err
	}
	uc := utls.UClient(raw, &utls.Config{ServerName: host, MinVersion: tls.VersionTLS12, InsecureSkipVerify: u.insecureTLS}, utls.HelloIOS_Auto)
	if err := uc.BuildHandshakeState(); err == nil {
		for _, ext := range uc.Extensions {
			if alpn, ok := ext.(*utls.ALPNExtension); ok {
				alpn.AlpnProtocols = []string{"http/1.1"}
			}
		}
	}
	hctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := uc.HandshakeContext(hctx); err != nil {
		raw.Close()
		return nil, err
	}
	return uc, nil
}

func NewUpstream(cfg *Config) (*Upstream, error) {
	jar, _ := cookiejar.New(nil)
	u := &Upstream{cfg: cfg, sem: make(chan struct{}, cfg.MaxUpstreamConcurrency), imageSem: make(chan struct{}, 14), browserSem: make(chan struct{}, 1), mobileBase: "https://m.tiktok.com", webBase: "https://www.tiktok.com"}
	u.client = &http.Client{Jar: jar, Transport: &http.Transport{
		MaxIdleConns: 16, MaxIdleConnsPerHost: 4, IdleConnTimeout: 60 * time.Second,
		ResponseHeaderTimeout: 20 * time.Second, TLSHandshakeTimeout: 15 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if cfg.UpstreamProxy != "" {
				return nil, errors.New("plain http upstream through proxy is not supported; all upstream URLs are https")
			}
			return (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext(ctx, network, addr)
		},
		DialTLSContext: u.dialTLS,
	}}
	if cfg.UpstreamProxy != "" && cfg.PageDirect {
		u.pageDirect = &http.Client{Jar: jar, Transport: &http.Transport{
			MaxIdleConns: 16, MaxIdleConnsPerHost: 4, IdleConnTimeout: 60 * time.Second,
			ResponseHeaderTimeout: 20 * time.Second, TLSHandshakeTimeout: 15 * time.Second,
			DialContext:    (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			DialTLSContext: u.dialDirectTLS,
		}}
	}
	if cfg.CollectorWorker && cfg.CollectorReady() {
		n := cfg.CollectorWorkers
		if n < 1 {
			n = 1
		}
		for i := 0; i < n; i++ {
			u.workers = append(u.workers, newCollectorWorker(cfg))
		}
		u.worker = u.workers[0]
		u.browserSem = make(chan struct{}, n)
	}
	u.LoadLoginState()
	u.mediaDirect = &http.Client{Transport: &http.Transport{
		MaxIdleConns: 16, MaxIdleConnsPerHost: 4, IdleConnTimeout: 90 * time.Second,
		ResponseHeaderTimeout: 12 * time.Second, TLSHandshakeTimeout: 8 * time.Second,
	}}
	return u, nil
}

func jitterDur(max time.Duration) time.Duration {
	if max > 0 {
		n, _ := rand.Int(rand.Reader, big.NewInt(int64(max)))
		return time.Duration(n.Int64())
	}
	return 0
}

func (u *Upstream) pace(ctx context.Context) error {
	u.paceMu.Lock()
	defer u.paceMu.Unlock()
	wait := time.Until(u.last.Add(u.cfg.UpstreamMinInterval))
	if wait < 0 {
		wait = 0
	}
	wait += time.Duration(wait*6/10) + jitterDur(80*time.Millisecond)
	t := time.NewTimer(wait)
	select {
	case <-ctx.Done():
		t.Stop()
		return ctx.Err()
	case <-t.C:
	}
	u.last = time.Now()
	return nil
}

func (u *Upstream) enter(ctx context.Context) error {
	select {
	case u.sem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (u *Upstream) leave() { <-u.sem }

func (u *Upstream) enterImage(ctx context.Context) error {
	if u.imageSem == nil {
		return u.enter(ctx)
	}
	select {
	case u.imageSem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (u *Upstream) leaveImage() {
	if u.imageSem == nil {
		u.leave()
		return
	}
	<-u.imageSem
}

// GetPage fetches an HTML/JSON upstream page with pacing, retries and soft-block classification.
func (u *Upstream) GetPage(ctx context.Context, rawurl string) (string, []byte, error) {
	return u.getPageWith(ctx, u.client, rawurl)
}

func (u *Upstream) getPageWith(ctx context.Context, client *http.Client, rawurl string) (string, []byte, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			t := time.NewTimer(time.Duration(300<<attempt)*time.Millisecond + jitterDur(250*time.Millisecond))
			select {
			case <-ctx.Done():
				t.Stop()
				return "", nil, ctx.Err()
			case <-t.C:
			}
		}
		if err := u.enter(ctx); err != nil {
			return "", nil, err
		}
		final, body, retry, err := u.getOnce(ctx, client, rawurl)
		u.leave()
		if err == nil {
			return final, body, nil
		}
		if lastErr = err; !retry {
			break
		}
	}
	return "", nil, lastErr
}

func (u *Upstream) getOnce(ctx context.Context, client *http.Client, rawurl string) (string, []byte, bool, error) {
	if err := u.pace(ctx); err != nil {
		return "", nil, false, err
	}
	rctx, cancel := context.WithTimeout(ctx, u.cfg.RequestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(rctx, http.MethodGet, rawurl, nil)
	if err != nil {
		return "", nil, false, err
	}
	req.Header.Set("User-Agent", mobileUA)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	req.Header.Set("Referer", "https://www.tiktok.com/")
	resp, err := client.Do(req)
	if err != nil {
		return "", nil, true, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, u.cfg.MaxBodyBytes+1))
	if err != nil {
		return "", nil, true, err
	}
	if int64(len(body)) > u.cfg.MaxBodyBytes {
		return "", nil, false, errors.New("upstream body exceeds cap")
	}
	if blocked, reason := IsSoftBlock(resp.StatusCode, body); blocked {
		return "", nil, strings.Contains(reason, "429") || strings.Contains(reason, "http error"), fmt.Errorf("%w: %s", ErrSoftBlocked, reason)
	}
	if resp.Request != nil && resp.Request.URL != nil {
		return resp.Request.URL.String(), body, false, nil
	}
	return rawurl, body, false, nil
}

type releaseBody struct {
	io.ReadCloser
	once  sync.Once
	leave func()
}

func (r *releaseBody) Close() error {
	err := r.ReadCloser.Close()
	r.once.Do(r.leave)
	return err
}

func (u *Upstream) mediaRequest(ctx context.Context, client *http.Client, rawurl, method, rangeHdr, cookieOverride string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, rawurl, nil)
	if err != nil {
		return nil, err
	}
	ua, cookie := u.sessionHeaders()
	if cookieOverride != "" {
		cookie = cookieOverride
	}
	if ua == "" {
		ua = mobileUA
	}
	for k, v := range map[string]string{"User-Agent": ua, "Accept": "*/*", "Accept-Encoding": "identity", "Referer": "https://www.tiktok.com/", "Origin": "https://www.tiktok.com", "Range": rangeHdr, "Cookie": cookie} {
		if v != "" {
			req.Header.Set(k, v)
		}
	}
	return client.Do(req)
}

// OpenMedia opens a streaming upstream media request; Range is forwarded verbatim.
// When TOKLIB_MEDIA_DIRECT is on, CDN URLs are fetched straight from the server first (the phone
// proxy adds seconds per new destination); any 401/403/410 or transport error falls back to the proxy.
func (u *Upstream) OpenMedia(ctx context.Context, rawurl, method, rangeHdr string) (*http.Response, error) {
	return u.OpenMediaCookie(ctx, rawurl, method, rangeHdr, "")
}

// OpenMediaCookie uses the cookie snapshot captured with the media row (so a newer collector batch
// cannot invalidate an older batch's signed CDN URL); empty falls back to the current session.
// A 401/403/410 with a stale snapshot is retried once with the live session cookie, since the CDN
// checks the cookie set, not just the URL signature.
func (u *Upstream) OpenMediaCookie(ctx context.Context, rawurl, method, rangeHdr, cookieOverride string) (*http.Response, error) {
	return u.openMediaCookie(ctx, rawurl, method, rangeHdr, cookieOverride, false)
}

// OpenMediaImageCookie fetches an image on the dedicated 14-slot image pool,
// separate from the collector/Playwright sem.
func (u *Upstream) OpenMediaImageCookie(ctx context.Context, rawurl, method, rangeHdr, cookieOverride string) (*http.Response, error) {
	return u.openMediaCookie(ctx, rawurl, method, rangeHdr, cookieOverride, true)
}

func (u *Upstream) openMediaCookie(ctx context.Context, rawurl, method, rangeHdr, cookieOverride string, image bool) (*http.Response, error) {
	var enterErr error
	if image {
		enterErr = u.enterImage(ctx)
	} else {
		enterErr = u.enter(ctx)
	}
	if enterErr != nil {
		return nil, enterErr
	}
	release := func() {
		if image {
			u.leaveImage()
		} else {
			u.leave()
		}
	}
	denied := func(r *http.Response) bool {
		return r != nil && (r.StatusCode == http.StatusUnauthorized || r.StatusCode == http.StatusForbidden || r.StatusCode == http.StatusGone)
	}
	discard := func(r *http.Response) {
		if r != nil {
			io.Copy(io.Discard, io.LimitReader(r.Body, 4096))
			r.Body.Close()
		}
	}
	fetch := func(cookie string) (*http.Response, error) {
		var last error
		if u.cfg.MediaDirect && u.cfg.UpstreamProxy != "" {
			resp, err := u.mediaRequest(ctx, u.mediaDirect, rawurl, method, rangeHdr, cookie)
			if err == nil && !denied(resp) {
				return resp, nil
			}
			if err == nil {
				discard(resp)
				return resp, nil
			}
			last = err
		}
		resp, err := u.mediaRequest(ctx, u.client, rawurl, method, rangeHdr, cookie)
		if err != nil {
			if last != nil {
				return nil, last
			}
			return nil, err
		}
		return resp, nil
	}
	resp, err := fetch(cookieOverride)
	if err == nil && denied(resp) && cookieOverride != "" {
		if _, live := u.sessionHeaders(); live != "" {
			discard(resp)
			resp, err = fetch("")
		}
	}
	if err != nil {
		release()
		return nil, err
	}
	resp.Body = &releaseBody{ReadCloser: resp.Body, leave: release}
	return resp, nil
}

func (u *Upstream) tier1With(ctx context.Context, client *http.Client, rawurl string) (*Extracted, error) {
	_, body, err := u.getPageWith(ctx, client, rawurl)
	if err != nil {
		return nil, err
	}
	return ParseHTMLPayload(body)
}

func (u *Upstream) jarCookieHeader() string {
	if u.client == nil || u.client.Jar == nil {
		return ""
	}
	base, _ := url.Parse("https://www.tiktok.com/")
	var parts []string
	for _, c := range u.client.Jar.Cookies(base) {
		if c.Name != "" {
			parts = append(parts, c.Name+"="+c.Value)
		}
	}
	return strings.Join(parts, "; ")
}

// stampMediaCookie stores the same browser jar cookies with the media URLs just parsed, so a CDN
// URL signed against those cookies plays on the first request instead of returning 403.
func (u *Upstream) stampMediaCookie(ex *Extracted) {
	if ex == nil {
		return
	}
	ck := u.jarCookieHeader()
	if ck == "" {
		return
	}
	for i := range ex.Media {
		ex.Media[i].Cookie = ck
	}
}

func (u *Upstream) tier1(ctx context.Context, rawurl string) (*Extracted, error) {
	if u.pageDirect != nil {
		ex, derr := u.tier1With(ctx, u.pageDirect, rawurl)
		if derr == nil && (len(ex.Videos) > 0 || ex.Creator != nil || ex.Playlist != "") {
			ex.Source = "tier1-direct"
			u.stampMediaCookie(ex)
			return ex, nil
		}
		if derr == nil || errors.Is(derr, ErrNoItems) || errors.Is(derr, ErrBadPayload) {
			if derr == nil {
				ex.Source = "tier1-direct"
				u.stampMediaCookie(ex)
				return ex, nil
			}
			return nil, derr
		}
		log.Printf("direct page fetch failed (%v); trying proxy", derr)
	}
	ex, err := u.tier1With(ctx, u.client, rawurl)
	if err == nil {
		ex.Source = "tier1-mobile"
	}
	return ex, err
}

func (u *Upstream) ytDlp(ctx context.Context, target string, playlist bool) (*Extracted, error) {
	if u.cfg.YtDlpPath == "" {
		return nil, errors.New("yt-dlp not configured")
	}
	cctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	args := []string{"-J", "--no-warnings", "--socket-timeout", "12"}
	if playlist {
		args = append(args, "--flat-playlist", "--playlist-end", "60")
	} else {
		args = append(args, "--no-playlist")
	}
	if u.cfg.UpstreamProxy != "" {
		args = append(args, "--proxy", u.cfg.UpstreamProxy)
	}
	out, err := exec.CommandContext(cctx, u.cfg.YtDlpPath, append(args, "--", target)...).Output()
	if err != nil {
		return nil, errors.New("yt-dlp failed")
	}
	return ParseYtDlpJSON(out)
}

func playableTarget(ex *Extracted, id string) bool {
	if ex == nil {
		return false
	}
	for _, v := range ex.Videos {
		if v.ID == id && (v.HasPlay || v.Paid) {
			return true
		}
	}
	return false
}

// FetchVideo runs Tier 1 -> signed-in browser collector (when logged in) -> Tier 2 yt-dlp for a
// single numeric video ID. Login-gated drama episodes expose no media to signed-out requests, so
// the copied session must be tried before giving up.
func (u *Upstream) FetchVideo(ctx context.Context, id string) (*Extracted, error) {
	ex, err1 := u.tier1(ctx, u.mobileBase+"/v/"+id+".html")
	if err1 == nil && playableTarget(ex, id) {
		return ex, nil
	}
	if u.LoginState() == loginActive && u.cfg != nil && u.cfg.LoginReady() {
		ex2, err2 := u.CollectVideoSession(ctx, id)
		if err2 == nil && playableTarget(ex2, id) {
			return ex2, nil
		}
		if err2 != nil {
			log.Printf("signed-in video collector for %s failed: %v", id, err2)
		} else {
			log.Printf("signed-in video collector for %s returned no playable media", id)
		}
	} else if err1 != nil {
		log.Printf("video %s tier1 failed: %v", id, err1)
	}
	pageURL := u.webBase + "/@tiktok/video/" + id
	if ex, err := u.ytDlp(ctx, pageURL, false); err == nil && len(ex.Videos) > 0 {
		return ex, nil
	}
	if err1 != nil {
		return nil, err1
	}
	return nil, ErrNoItems
}

// FetchCreatorDeep asks the collector for deeper pagination before falling back.
func (u *Upstream) FetchCreatorDeep(ctx context.Context, handle string) (*Extracted, error) {
	if u.cfg.CollectorReady() {
		ex, err := u.CollectProfileDeep(ctx, handle)
		if err == nil && len(ex.Videos) > 0 {
			return ex, nil
		}
		log.Printf("browser deep profile collector failed for @%s: %v", handle, err)
	}
	return u.FetchCreator(ctx, handle)
}

// FetchCreator runs the browser collector first when configured (TikTok signs its own feed
// requests there), then falls back to Tier 1 SSR and yt-dlp.
func (u *Upstream) FetchCreator(ctx context.Context, handle string) (*Extracted, error) {
	profileURL := u.webBase + "/@" + handle
	if u.cfg.CollectorReady() {
		ex, err := u.CollectProfile(ctx, handle)
		if err == nil && len(ex.Videos) > 0 {
			return ex, nil
		}
		log.Printf("browser profile collector failed for @%s: %v", handle, err)
	}
	ex1, err1 := u.tier1(ctx, profileURL)
	if err1 == nil && len(ex1.Videos) > 0 {
		return ex1, nil
	}
	merge := func(ex *Extracted) *Extracted {
		if ex1 != nil {
			ex.Creator, ex.Media = ex1.Creator, append(ex.Media, ex1.Media...)
		}
		return ex
	}
	if ex, err := u.ytDlp(ctx, profileURL, true); err == nil && len(ex.Videos) > 0 {
		return merge(ex), nil
	}
	if ex1 != nil {
		return ex1, nil
	}
	if err1 != nil {
		return nil, err1
	}
	return nil, fmt.Errorf("creator feed unavailable")
}

// FetchURL tries a pasted TikTok page URL (playlist, profile, video) through Tier 1.
func (u *Upstream) FetchURL(ctx context.Context, rawurl string) (*Extracted, error) {
	ex, err := u.tier1(ctx, rawurl)
	if err != nil {
		return nil, err
	}
	if ex.Playlist == "" && (len(ex.Videos) > 0 || ex.Creator != nil) && strings.Contains(rawurl, "/playlist/") {
		ex.Playlist = "Playlist"
	}
	if len(ex.Videos) == 0 && ex.Creator == nil {
		return nil, ErrNoItems
	}
	return ex, nil
}
