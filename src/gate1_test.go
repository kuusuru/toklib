package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestGate1ProfileCookie(t *testing.T) {
	env := newSignedInStage2TestEnv(t, "active")
	srv, err := NewServer(env.cfg, env.svc, env.st)
	if err != nil {
		t.Fatal(err)
	}
	u, _, _ := env.st.UserByClerkID("user_test")
	other, _ := env.st.CreateProfile(u.ID, "Kids")
	otherUser, _ := env.st.UpsertUser("user_other")
	otherUserProfile, _ := env.st.CreateProfile(otherUser.ID, "Other")

	makeReq := func(header, cookie string) *http.Request {
		req := env.req(http.MethodGet, env.app.URL+"/api/session", nil)
		if header != "" {
			req.Header.Set("X-Profile-Id", header)
		}
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: "toklib_profile", Value: cookie})
		}
		return req
	}
	// Cookie picks the profile (checked via a profile-scoped read: my review header path
	// is covered by the store-level check below; here the cookie is accepted by the server).
	resp, _ := http.DefaultClient.Do(makeReq("", strconv.FormatInt(other.ID, 10)))
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("cookie request = %d", resp.StatusCode)
	}
	// Store-level: viewerForUser is exercised through the server's viewer(); assert the
	// profile resolution by checking cookie handling directly on a fresh request.
	// Use a dedicated profile lookup: cookie for another user's profile falls back.
	if v := srv.viewer(makeReq("", strconv.FormatInt(otherUserProfile.ID, 10))); v.ProfileID == otherUserProfile.ID {
		t.Fatalf("cookie for another user accepted: %d", v.ProfileID)
	}
	// Header still wins over cookie.
	if v := srv.viewer(makeReq(strconv.FormatInt(other.ID, 10), strconv.FormatInt(otherUserProfile.ID, 10))); v.ProfileID != other.ID {
		t.Fatalf("header did not win: %d, want %d", v.ProfileID, other.ID)
	}
	// Invalid cookie falls back to first profile.
	if v := srv.viewer(makeReq("", "not-a-number")); v.ProfileID <= 0 {
		t.Fatalf("invalid cookie fallback profile = %d", v.ProfileID)
	}
	// Cookie picks own profile.
	if v := srv.viewer(makeReq("", strconv.FormatInt(other.ID, 10))); v.ProfileID != other.ID {
		t.Fatalf("cookie pick = %d, want %d", v.ProfileID, other.ID)
	}
}

func TestGate1CSPClerkBranch(t *testing.T) {
	s := &Server{clerk: &jwksCache{}}
	t.Setenv("TOKLIB_CLERK_FRONTEND_API", "clerk.example.com")
	got := s.csp()
	if !strings.Contains(got, "script-src 'self' https://clerk.example.com https://cdn.protect.clerk.com https://challenges.cloudflare.com") {
		t.Fatalf("script-src missing challenges: %q", got)
	}
	if !strings.Contains(got, "frame-src https://clerk.example.com https://challenges.cloudflare.com") {
		t.Fatalf("frame-src missing challenges: %q", got)
	}
	// Base CSP stays tight when Clerk is not configured.
	t.Setenv("TOKLIB_CLERK_FRONTEND_API", "")
	if s.csp() != cspBase {
		t.Fatalf("base CSP = %q", s.csp())
	}
}

func TestGate1AdminUsersPagination(t *testing.T) {
	st, err := OpenStore(t.TempDir() + "/users.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for i := 0; i < 60; i++ {
		u, _ := st.UpsertUser(fmt.Sprintf("user_%02d", i))
		_, _ = st.CreateProfile(u.ID, "Main")
	}
	page1, total, err := st.AdminUsersPage(25, 0)
	if err != nil || total != 60 || len(page1) != 25 {
		t.Fatalf("page1 = %d total=%d err=%v", len(page1), total, err)
	}
	page3, _, err := st.AdminUsersPage(25, 50)
	if err != nil || len(page3) != 10 {
		t.Fatalf("page3 = %d err=%v, want 10", len(page3), err)
	}
	byUser, err := st.ProfilesForUsers([]int64{page1[0].ID, page1[1].ID})
	if err != nil || len(byUser[page1[0].ID]) != 1 || len(byUser[page1[1].ID]) != 1 {
		t.Fatalf("batch profiles = %v err=%v", byUser, err)
	}
	if _, total, _ := st.AdminUsersPage(999, 0); total != 60 {
		t.Fatalf("limit cap total = %d", total)
	}
}

func TestGate1PublicSurfaceLock(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	t.Setenv("TOKLIB_ADMIN_TOKEN", "correct-horse")
	// Anonymous (no cookie, loopback but token required -> hidden).
	for _, path := range []string{"/resolve", "/series/s_0123456789", "/s/a/skybridgetv_ca_01"} {
		req, _ := http.NewRequest(http.MethodGet, env.app.URL+path, nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("%s anonymous = %d, want 404", path, resp.StatusCode)
		}
	}
	// Loopback with token passes the gate on /resolve (200) and /s/a (200 or media 404,
	// not the gate's 404 with no cache headers distinction is weak, so use /resolve).
	req, _ := http.NewRequest(http.MethodGet, env.app.URL+"/resolve?url=%40drama_queen", nil)
	req.Header.Set("Cookie", adminCookie+"=correct-horse")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("/resolve with admin cookie = %d", resp.StatusCode)
	}
	_ = url.Values{}
}

func TestAdminAvatarMediaBlocksNonGETBypass(t *testing.T) {
	var jpgBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.RGBA{R: 254, G: 44, B: 85, A: 255})
	if err := jpeg.Encode(&jpgBuf, img, nil); err != nil {
		t.Fatal(err)
	}
	jpgBytes := jpgBuf.Bytes()
	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(jpgBytes)
	}))
	defer imgSrv.Close()

	env := newStage2TestEnv(t, "active")
	t.Setenv("TOKLIB_ADMIN_TOKEN", "correct-horse")
	if err := env.st.MediaPut(ProxyStream{
		Key:         "a:skybridgetv_ca_01",
		URL:         imgSrv.URL + "/avatar.jpg",
		Kind:        "image",
		ContentType: "image/jpeg",
	}); err != nil {
		t.Fatal(err)
	}

	target := env.app.URL + "/s/a/skybridgetv_ca_01"
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		req, err := http.NewRequest(method, target, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("anonymous %s /s/a/skybridgetv_ca_01 = %d, want 404", method, resp.StatusCode)
		}
		if strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "image/") || bytes.HasPrefix(body, []byte{0xff, 0xd8}) {
			t.Fatalf("anonymous %s /s/a/skybridgetv_ca_01 leaked image content (ct=%q)", method, resp.Header.Get("Content-Type"))
		}
	}

	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions} {
		req, err := http.NewRequest(method, target, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			t.Fatalf("anonymous %s /s/a/skybridgetv_ca_01 bypassed admin gate and returned 200", method)
		}
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("anonymous %s /s/a/skybridgetv_ca_01 = %d, want 405", method, resp.StatusCode)
		}
		if strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "image/") || bytes.HasPrefix(body, []byte{0xff, 0xd8}) {
			t.Fatalf("anonymous %s /s/a/skybridgetv_ca_01 leaked image content (ct=%q)", method, resp.Header.Get("Content-Type"))
		}
	}

	// Verify the seeded avatar is genuinely servable to an authenticated admin.
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Cookie", adminCookie+"=correct-horse")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin GET /s/a/skybridgetv_ca_01 = %d, want 200", resp.StatusCode)
	}
	if !strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "image/") || len(body) == 0 {
		t.Fatalf("admin GET /s/a/skybridgetv_ca_01 ct=%q len=%d, want non-empty image", resp.Header.Get("Content-Type"), len(body))
	}
}

func TestGate1AdminParamOnly(t *testing.T) {
	// Anonymous force ignored: adminParam is false without an admin verdict.
	env := newStage2TestEnv(t, "active")
	srv, err := NewServer(env.cfg, env.svc, env.st)
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodGet, env.app.URL+"/api/video/7715233405928641556?force=1", nil)
	req.RemoteAddr = "198.51.100.7:1234"
	if srv.adminParam(req, "force") {
		t.Fatal("anonymous force honoured")
	}
	// Loopback with no token configured passes the admin check.
	t.Setenv("TOKLIB_ADMIN_TOKEN", "")
	req.RemoteAddr = "127.0.0.1:1234"
	if !srv.adminParam(req, "force") {
		t.Fatal("loopback force not honoured")
	}
}

func TestGate1RateLimits(t *testing.T) {
	now := time.Now()
	clock := func() time.Time { return now }
	rl := newRateLimiter(3, time.Minute, clock)
	for i := 0; i < 3; i++ {
		if ok, _ := rl.allow("203.0.113.9"); !ok {
			t.Fatalf("hit %d rejected", i)
		}
	}
	ok, retry := rl.allow("203.0.113.9")
	if ok || retry < 1 {
		t.Fatalf("4th hit ok=%v retry=%d", ok, retry)
	}
	// Different IP is independent.
	if ok, _ := rl.allow("203.0.113.10"); !ok {
		t.Fatal("other IP blocked")
	}
	// Window expiry resets.
	now = now.Add(2 * time.Minute)
	if ok, _ := rl.allow("203.0.113.9"); !ok {
		t.Fatal("expired window still blocked")
	}
}

func TestGate1RateLimitHandler(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	// Small general bucket via clock injection: set limits directly.
	srv, err := NewServer(env.cfg, env.svc, env.st)
	if err != nil {
		t.Fatal(err)
	}
	srv.setRateLimitClock(time.Now)
	// Use a non-loopback peer via RemoteAddr is hard through httptest; instead check
	// loopback exemption: many requests pass.
	for i := 0; i < 400; i++ {
		resp, _ := http.DefaultClient.Get(env.app.URL + "/api/config")
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("loopback request %d = %d", i, resp.StatusCode)
		}
	}
	// Key: spoofed CF-Connecting-IP from a loopback peer is trusted; from a non-loopback
	// peer it is ignored (RemoteAddr host used).
	req, _ := http.NewRequest(http.MethodGet, env.app.URL+"/", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("CF-Connecting-IP", "203.0.113.9")
	if got := rateLimitKey(req); got != "203.0.113.9" {
		t.Fatalf("loopback key = %q", got)
	}
	req2, _ := http.NewRequest(http.MethodGet, env.app.URL+"/", nil)
	req2.RemoteAddr = "198.51.100.7:1234"
	req2.Header.Set("CF-Connecting-IP", "203.0.113.9")
	// Simulate non-loopback by checking peer logic: RemoteAddr is not loopback, so the
	// header must be ignored when the peer is not loopback. rateLimitKey uses
	// loopbackRequest(r) which reads RemoteAddr; 198.51.100.7 is not loopback.
	if got := rateLimitKey(req2); got != "198.51.100.7" {
		t.Fatalf("non-loopback key = %q, want RemoteAddr host", got)
	}
	_ = httptest.NewServer
}

func TestGate1LoopbackTunnelTrafficLimited(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	srv, err := NewServer(env.cfg, env.svc, env.st)
	if err != nil {
		t.Fatal(err)
	}
	srv.setRateLimitClock(time.Now)
	newReq := func(ip string) *http.Request {
		req := httptest.NewRequest(http.MethodGet, "/api/config", nil)
		req.RemoteAddr = "127.0.0.1:5555"
		if ip != "" {
			req.Header.Set("CF-Connecting-IP", ip)
		}
		return req
	}
	limited, retry := false, ""
	for i := 0; i < 301; i++ {
		rec := httptest.NewRecorder()
		if !srv.rateLimit(rec, newReq("203.0.113.77")) {
			limited, retry = rec.Code == http.StatusTooManyRequests, rec.Header().Get("Retry-After")
			break
		}
	}
	if !limited || retry == "" {
		t.Fatalf("tunnel traffic from loopback never limited (retry %q)", retry)
	}
	if !srv.rateLimit(httptest.NewRecorder(), newReq("203.0.113.78")) {
		t.Fatal("second visitor blocked by the first visitor's bucket")
	}
	for i := 0; i < 400; i++ {
		if !srv.rateLimit(httptest.NewRecorder(), newReq("")) {
			t.Fatalf("unforwarded loopback request %d blocked", i)
		}
	}
}

func TestGate1MediaBucketDoesNotStarveGeneral(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	srv, err := NewServer(env.cfg, env.svc, env.st)
	if err != nil {
		t.Fatal(err)
	}
	srv.setRateLimitClock(time.Now)
	newReq := func(path, ip string) *http.Request {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RemoteAddr = "127.0.0.1:5555"
		if ip != "" {
			req.Header.Set("CF-Connecting-IP", ip)
		}
		return req
	}
	const ip = "203.0.113.99"
	// 301+ poster hits from one visitor must not eat the general budget.
	for i := range 350 {
		if !srv.rateLimit(httptest.NewRecorder(), newReq("/s/d/7715233405928641556", ip)) {
			t.Fatalf("poster hit %d blocked", i)
		}
	}
	for _, path := range []string{"/api/config", "/discover"} {
		if !srv.rateLimit(httptest.NewRecorder(), newReq(path, ip)) {
			t.Fatalf("%s blocked after 350 poster hits", path)
		}
	}
	// Media bucket still caps at 1200/min: the 1201st poster hit is 429.
	limited := false
	for range 851 { // 350 already used + 851 = 1201st hit
		rec := httptest.NewRecorder()
		if !srv.rateLimit(rec, newReq("/s/d/7715233405928641556", ip)) {
			if rec.Code != http.StatusTooManyRequests {
				t.Fatalf("poster limit code = %d", rec.Code)
			}
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("poster bucket never limited at 1200/min")
	}
	// General 300/min still applies to a fresh visitor on page/API paths.
	limited = false
	for range 301 {
		rec := httptest.NewRecorder()
		if !srv.rateLimit(rec, newReq("/discover", "203.0.113.100")) {
			if rec.Code != http.StatusTooManyRequests {
				t.Fatalf("general limit code = %d", rec.Code)
			}
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("general bucket never limited at 300/min")
	}
}

func TestGate1RefreshParamsAdminOnly(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	env.signInProfile(t)
	t.Setenv("TOKLIB_ADMIN_TOKEN", "correct-horse")
	mainID := "7715233405928641556"
	if err := env.st.CachePut("drama:"+mainID, Drama{ID: mainID, Title: "Cached Drama Title"}, 7*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	query := "cached-query"
	if err := env.st.CachePut("search:v2:"+query+":0", &DramaList{Items: []Drama{{ID: mainID, Title: "Cached Search Drama", NumVideos: 116}}}, 5*time.Minute); err != nil {
		t.Fatal(err)
	}
	get := func(path string, admin bool) string {
		req := env.req(http.MethodGet, env.app.URL+path, nil)
		if admin {
			req.AddCookie(&http.Cookie{Name: adminCookie, Value: "correct-horse"})
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return string(b)
	}
	// Anonymous refresh is ignored: the fresh cache row is served.
	if body := get("/drama/"+mainID+"?refresh=1", false); !strings.Contains(body, "Cached Drama Title") {
		t.Fatal("anonymous drama refresh bypassed the cache")
	}
	if body := get("/discover?q="+query+"&refresh=1", false); !strings.Contains(body, "Cached Search Drama") {
		t.Fatal("anonymous discover refresh bypassed the cache")
	}
	// Admin refresh is honoured: upstream is hit, so the cache row is not served.
	if body := get("/drama/"+mainID+"?refresh=1", true); strings.Contains(body, "Cached Drama Title") {
		t.Fatal("admin drama refresh served the cache")
	}
	if body := get("/discover?q="+query+"&refresh=1", true); strings.Contains(body, "Cached Search Drama") {
		t.Fatal("admin discover refresh served the cache")
	}
}

// cspDirective returns one directive of a CSP string, e.g. "script-src 'self' ...".
func cspDirective(csp, name string) string {
	for _, part := range strings.Split(csp, ";") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(part, name+" ") {
			return part
		}
	}
	return ""
}

// TestGate1CSPAllowsCloudflareInsights: the edge-injected Web Analytics beacon needs
// exactly two hosts, its script and its RUM endpoint, and nothing wider.
func TestGate1CSPAllowsCloudflareInsights(t *testing.T) {
	s := &Server{}
	got := s.csp()
	if want := "script-src 'self' https://static.cloudflareinsights.com"; cspDirective(got, "script-src") != want {
		t.Fatalf("script-src = %q, want %q", cspDirective(got, "script-src"), want)
	}
	if want := "connect-src 'self' https://cloudflareinsights.com"; cspDirective(got, "connect-src") != want {
		t.Fatalf("connect-src = %q, want %q", cspDirective(got, "connect-src"), want)
	}
	if sc := cspDirective(got, "script-src"); strings.Contains(sc, "unsafe-inline") || strings.Contains(sc, "*") {
		t.Fatalf("script-src widened beyond the beacon host: %q", sc)
	}

	// The Clerk branch keeps the same two hosts and adds no Insights wildcard.
	t.Setenv("TOKLIB_CLERK_FRONTEND_API", "clerk.example.com")
	s = &Server{clerk: &jwksCache{}}
	got = s.csp()
	if !strings.Contains(cspDirective(got, "script-src"), "https://static.cloudflareinsights.com") {
		t.Fatalf("clerk script-src lost the beacon: %q", got)
	}
	if !strings.Contains(cspDirective(got, "connect-src"), "https://cloudflareinsights.com") {
		t.Fatalf("clerk connect-src lost the RUM endpoint: %q", got)
	}
}
