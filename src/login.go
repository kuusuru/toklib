package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var (
	ErrNotLoggedIn      = errors.New("not logged in to TikTok")
	ErrSessionExpired   = errors.New("login session expired")
	ErrLoginUnavailable = errors.New("login is not enabled on this server")
)

const (
	loginAnonymous = "anonymous"
	loginAwaiting  = "awaiting"
	loginActive    = "active"
	loginExpired   = "expired"
)

type loginStateFile struct {
	State string `json:"state"`
}

func validLoginState(s string) bool {
	return s == loginAnonymous || s == loginAwaiting || s == loginActive || s == loginExpired
}

// LoadLoginState restores the persisted login state; a missing or corrupt file means anonymous.
func (u *Upstream) LoadLoginState() {
	st := loginAnonymous
	if b, err := os.ReadFile(u.cfg.LoginStatePath()); err == nil {
		var f loginStateFile
		if json.Unmarshal(b, &f) == nil && validLoginState(f.State) {
			st = f.State
		}
	}
	u.loginMu.Lock()
	u.loginState = st
	u.loginMu.Unlock()
}

func (u *Upstream) LoginState() string {
	u.loginMu.Lock()
	defer u.loginMu.Unlock()
	if u.loginState == "" {
		return loginAnonymous
	}
	return u.loginState
}

func (u *Upstream) setLoginState(st string) {
	u.loginMu.Lock()
	u.loginState = st
	u.loginMu.Unlock()
	path := u.cfg.LoginStatePath()
	if path == "" || u.cfg.DataDir == "" {
		return
	}
	b, _ := json.Marshal(loginStateFile{State: st})
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err == nil {
		_ = os.Chmod(tmp, 0o600)
		_ = os.Rename(tmp, path)
	}
}

func (u *Upstream) LoginEnabled() bool {
	return u.cfg != nil && u.cfg.LoginReady()
}

func (u *Upstream) workerCmdReq(ctx context.Context, req map[string]any) (map[string]any, error) {
	if u.cfg == nil || !u.cfg.CollectorWorker || u.worker == nil || !u.cfg.CollectorReady() {
		return nil, ErrLoginUnavailable
	}
	limit := max(u.cfg.CollectTimeout, 60*time.Second)
	cctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	return u.worker.call(cctx, req)
}

func (u *Upstream) workerCmd(ctx context.Context, cmd string) (map[string]any, error) {
	return u.workerCmdReq(ctx, map[string]any{"cmd": cmd})
}

// PasswordLoginSaved reports whether the burner account credentials are present in the service
// environment, so the login page can offer a one-click sign-in without a password field.
func (u *Upstream) PasswordLoginSaved() bool {
	return u.LoginEnabled() && strings.TrimSpace(os.Getenv("TOKLIB_TIKTOK_USER")) != "" && os.Getenv("TOKLIB_TIKTOK_PASS") != ""
}

type PasswordLoginResult struct {
	OK       bool   `json:"ok"`
	LoggedIn bool   `json:"logged_in"`
	Step     string `json:"step,omitempty"`
	Message  string `json:"message,omitempty"`
}

// PasswordLogin signs in to TikTok's web login inside the persistent collector profile using
// either the service-environment burner credentials or values posted once from the login form.
// Secrets are passed only to the worker in memory; they are never logged or persisted here.
func (u *Upstream) PasswordLogin(ctx context.Context, username, password, code string) (PasswordLoginResult, error) {
	if !u.LoginEnabled() {
		return PasswordLoginResult{}, ErrLoginUnavailable
	}
	if u.LoginState() == loginActive {
		return PasswordLoginResult{OK: true, LoggedIn: true}, nil
	}
	req := map[string]any{"cmd": "login_password"}
	if !u.PasswordLoginSaved() {
		req["username"] = username
		req["password"] = password
	}
	if code != "" {
		req["code"] = code
	}
	m, err := u.workerCmdReq(ctx, req)
	if err != nil {
		return PasswordLoginResult{}, err
	}
	if asBool(m["logged_in"]) {
		u.setLoginState(loginActive)
		return PasswordLoginResult{OK: true, LoggedIn: true}, nil
	}
	step := CleanText(asString(m["step"]), 20)
	if step == "" {
		step = "error"
	}
	msg := CleanText(asString(m["message"]), 180)
	if msg == "" {
		msg = "TikTok did not complete the password sign-in."
	}
	return PasswordLoginResult{OK: false, LoggedIn: false, Step: step, Message: msg}, nil
}

// ResetLogin runs TikTok's forgot-password email-code flow inside the persistent collector
// profile: the first call requests the code by email, the second call with the code sets a new
// password and lands the session. The new password is derived worker-side from the saved env
// password, so no second secret is stored or echoed.
func (u *Upstream) ResetLogin(ctx context.Context, code, newpass string) (PasswordLoginResult, error) {
	if !u.LoginEnabled() {
		return PasswordLoginResult{}, ErrLoginUnavailable
	}
	if u.LoginState() == loginActive {
		return PasswordLoginResult{OK: true, LoggedIn: true}, nil
	}
	req := map[string]any{"cmd": "login_reset"}
	if code != "" {
		req["code"] = code
	}
	if newpass != "" {
		req["newpass"] = newpass
	}
	m, err := u.workerCmdReq(ctx, req)
	if err != nil {
		return PasswordLoginResult{}, err
	}
	if asBool(m["logged_in"]) {
		u.setLoginState(loginActive)
		return PasswordLoginResult{OK: true, LoggedIn: true}, nil
	}
	step := CleanText(asString(m["step"]), 20)
	if step == "" {
		step = "error"
	}
	msg := CleanText(asString(m["message"]), 180)
	if msg == "" {
		msg = "TikTok did not complete the reset sign-in."
	}
	return PasswordLoginResult{OK: false, LoggedIn: false, Step: step, Message: msg}, nil
}

// importCookie matches the Playwright cookie shape used by a signed-in server browser export.
type importCookie struct {
	Name     string  `json:"name"`
	Value    string  `json:"value"`
	Domain   string  `json:"domain"`
	Path     string  `json:"path"`
	Expires  float64 `json:"expires"`
	HTTPOnly bool    `json:"httpOnly"`
	Secure   bool    `json:"secure"`
	SameSite string  `json:"sameSite"`
}

func validTikTokCookieDomain(d string) bool {
	d = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(d)), ".")
	return d == "tiktok.com" || strings.HasSuffix(d, ".tiktok.com")
}

// ImportSession hands cookies copied from an already signed-in browser to the persistent collector
// profile (worker 0), so the worker runs on that session without another sign-in. Cookie values are
// passed only to the worker in memory and are never logged.
func (u *Upstream) ImportSession(ctx context.Context, cookies []importCookie) error {
	if !u.LoginEnabled() {
		return ErrLoginUnavailable
	}
	clean := make([]importCookie, 0, len(cookies))
	for _, c := range cookies {
		c.Name = strings.TrimSpace(c.Name)
		c.Domain = strings.ToLower(strings.TrimSpace(c.Domain))
		if c.Name == "" || c.Value == "" || len(c.Name) > 128 || len(c.Value) > 4096 || !validTikTokCookieDomain(c.Domain) {
			continue
		}
		if c.Path == "" {
			c.Path = "/"
		}
		if c.Expires == 0 {
			c.Expires = -1
		}
		if c.SameSite != "Strict" && c.SameSite != "Lax" && c.SameSite != "None" {
			c.SameSite = "Lax"
		}
		clean = append(clean, c)
	}
	if len(clean) > 200 {
		clean = clean[:200]
	}
	if len(clean) == 0 {
		return errors.New("no TikTok session cookies to import")
	}
	m, err := u.workerCmdReq(ctx, map[string]any{"cmd": "session_import", "cookies": clean})
	if err != nil {
		return err
	}
	if !asBool(m["logged_in"]) {
		return errors.New("the imported cookies did not contain a TikTok login session")
	}
	u.setLoginState(loginActive)
	return nil
}

// SessionImportPath is where a browser session export can be dropped before a restart.
func (cfg *Config) SessionImportPath() string {
	if cfg == nil || cfg.ProfileDir == "" {
		return ""
	}
	return filepath.Join(cfg.ProfileDir, "session-import.json")
}

// ImportSessionFile imports cookies from the drop file (0600, owned by the service user), marks
// the login active on success, and removes the file so the copied secrets do not linger.
func (u *Upstream) ImportSessionFile(ctx context.Context) (bool, error) {
	path := u.cfg.SessionImportPath()
	if path == "" {
		return false, nil
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var cookies []importCookie
	if err := json.Unmarshal(b, &cookies); err != nil {
		return false, errors.New("session import file is not a JSON cookie list")
	}
	if len(cookies) == 0 || len(cookies) > 200 {
		return false, errors.New("session import file has an invalid cookie count")
	}
	if err := u.ImportSession(ctx, cookies); err != nil {
		return false, err
	}
	if err := os.Remove(path); err != nil {
		log.Printf("session import: could not remove import file: %v", err)
	}
	return true, nil
}

// LoginNotice returns the latest QR-state hint (scanned / stale / empty) for the PWA poll response.
func (u *Upstream) LoginNotice() string {
	u.loginDiagMu.Lock()
	defer u.loginDiagMu.Unlock()
	return u.loginNotice
}

// BeginLoginQR starts a QR login in the persistent browser context and returns a fresh QR PNG.
func (u *Upstream) BeginLoginQR(ctx context.Context) ([]byte, error) {
	if !u.LoginEnabled() {
		return nil, ErrLoginUnavailable
	}
	if u.LoginState() == loginActive {
		return nil, nil
	}
	m, err := u.workerCmd(ctx, "login_qr")
	if err != nil {
		return nil, err
	}
	if !asBool(m["ok"]) {
		return nil, fmt.Errorf("login QR: %s", CleanText(asString(m["error"]), 160))
	}
	if asBool(m["logged_in"]) {
		u.setLoginState(loginActive)
		return nil, nil
	}
	png, derr := base64.StdEncoding.DecodeString(asString(m["qr_png"]))
	if derr != nil || len(png) < 100 {
		return nil, errors.New("login QR image was not produced")
	}
	u.setLoginState(loginAwaiting)
	return png, nil
}

// CheckLoginStatus asks the persistent context whether TikTok set an auth session cookie.
func (u *Upstream) CheckLoginStatus(ctx context.Context) (string, error) {
	if !u.LoginEnabled() {
		return loginAnonymous, ErrLoginUnavailable
	}
	st := u.LoginState()
	if st == loginActive {
		return st, nil
	}
	m, err := u.workerCmd(ctx, "login_status")
	if err != nil {
		return st, err
	}
	if asBool(m["logged_in"]) {
		u.setLoginState(loginActive)
		return loginActive, nil
	}
	diag := fmt.Sprintf("page_open=%v url=%q title=%q text=%q cookies=%v page_error=%q",
		asBool(m["page_open"]), CleanText(asString(m["page_url"]), 100), CleanText(asString(m["page_title"]), 80),
		CleanText(asString(m["page_text"]), 140), asString(m["cookie_names"]), CleanText(asString(m["page_error"]), 80))
	notice := ""
	if asBool(m["scanned"]) {
		notice = "scanned"
		if asBool(m["stale"]) {
			notice = "stale"
		}
	}
	u.loginDiagMu.Lock()
	u.loginNotice = notice
	if diag != u.loginDiag {
		u.loginDiag = diag
		log.Printf("login status (%s): %s", st, diag)
	}
	u.loginDiagMu.Unlock()
	return st, nil
}

func (u *Upstream) collectSessionFeed(ctx context.Context) (*Extracted, error) {
	if u.cfg == nil || !u.cfg.CollectorWorker || u.worker == nil {
		return nil, ErrLoginUnavailable
	}
	cctx, cancel := context.WithTimeout(ctx, max(u.cfg.CollectTimeout, 75*time.Second))
	defer cancel()
	m, err := u.worker.call(cctx, map[string]any{"mode": "feed", "arg": "", "useSession": true, "maxItems": u.cfg.MaxFeedItems})
	if err != nil {
		return nil, err
	}
	if !asBool(m["ok"]) {
		if asString(m["code"]) == "session_expired" {
			return nil, ErrSessionExpired
		}
		return nil, fmt.Errorf("personal feed: %s", CleanText(asString(m["error"]), 180))
	}
	ex, err := u.mapCollectorResult(m, "feed")
	if err != nil {
		return nil, err
	}
	if len(ex.Videos) == 0 {
		return nil, errors.New("personal feed: TikTok returned no videos")
	}
	return ex, nil
}

// CollectFeedSession returns the logged-in personalised feed. Only the collector's explicit
// code "session_expired" may trigger the clean session reset (keeps auth cookies, wipes guest
// cookies + tiktok.com storage) and, if the session is still unusable, mark the login expired.
// Transport, browser-closed and context-canceled failures leave the login state untouched so a
// restarting worker is never mistaken for a signed-out account and callers fall back to the
// anonymous feed for that request only.
func (u *Upstream) CollectFeedSession(ctx context.Context) (*Extracted, error) {
	if u.LoginState() != loginActive {
		return nil, ErrNotLoggedIn
	}
	ex, err := u.collectSessionFeed(ctx)
	if err == nil {
		return ex, nil
	}
	if !errors.Is(err, ErrSessionExpired) {
		log.Printf("personal feed unavailable (%v); keeping login state active", err)
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	log.Printf("personal feed session expired; trying clean session reset")
	if m, rerr := u.workerCmd(ctx, "session_reset"); rerr == nil && asBool(m["logged_in"]) {
		if ex2, e2 := u.collectSessionFeed(ctx); e2 == nil {
			return ex2, nil
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	u.setLoginState(loginExpired)
	return nil, ErrSessionExpired
}
