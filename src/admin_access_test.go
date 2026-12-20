package main

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// adminGateEnv builds a server whose Clerk verifier is local, and a mint function for
// session cookies signed by the same key.
func adminGateEnv(t *testing.T) (*stage2TestEnv, func(sub string) *http.Cookie) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	srv := jwksServer(t, "k1", &key.PublicKey, nil)
	t.Setenv("TOKLIB_CLERK_JWKS_URL", srv.URL)
	t.Setenv("TOKLIB_CLERK_ISSUER", "https://clerk.test")
	t.Setenv("CLERK_PUBLISHABLE_KEY", "pk_test_abc123")
	t.Setenv("TOKLIB_CLERK_FRONTEND_API", "clerk.test")
	env := newStage2TestEnv(t, "active")
	return env, func(sub string) *http.Cookie {
		tok := signTestJWT(t, key, "k1", map[string]any{
			"sub": sub, "iss": "https://clerk.test",
			"exp": time.Now().Add(time.Hour).Unix(),
			"azp": "https://toklib.kuu.co.za",
		})
		return &http.Cookie{Name: "__session", Value: tok}
	}
}

// tunnelDo sends a request the way the Cloudflare tunnel delivers it.
func tunnelDo(t *testing.T, env *stage2TestEnv, method, path string, cookie *http.Cookie) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, env.app.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("CF-Connecting-IP", "203.0.113.9")
	req.Header.Set("X-Forwarded-Proto", "https")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	// No redirect following: the gate's answer (302 to the login page) is what is
	// asserted, not the login page behind it.
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

// TestAdminTunnelClerkGate: over the tunnel, /admin* needs a signed-in Clerk admin.
// Signed-out HTML views go to /admin/login; API paths and mutations get no data and no
// HTML redirect; a signed-in non-admin is refused; an admin gets in. ?token= never works
// over the tunnel.
func TestAdminTunnelClerkGate(t *testing.T) {
	env, mint := adminGateEnv(t)
	t.Setenv("TOKLIB_ADMIN_USER_IDS", "user_admin")

	if resp := tunnelDo(t, env, "GET", "/admin", nil); resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/admin/login" {
		t.Fatalf("signed-out /admin = %d %q, want 302 /admin/login", resp.StatusCode, resp.Header.Get("Location"))
	}
	for _, path := range []string{"/admin/genres", "/admin/feed"} {
		if resp := tunnelDo(t, env, "GET", path, nil); resp.StatusCode != http.StatusFound {
			t.Fatalf("signed-out GET %s = %d, want 302", path, resp.StatusCode)
		}
	}
	if resp := tunnelDo(t, env, "GET", "/admin/api/feed", nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("signed-out API = %d, want 404", resp.StatusCode)
	}
	if resp := tunnelDo(t, env, "GET", "/api/cache/stats", nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("signed-out cache stats = %d, want 404", resp.StatusCode)
	}
	for _, path := range []string{"/api/cache/purge", "/api/catalog/sync"} {
		if resp := tunnelDo(t, env, "POST", path, nil); resp.StatusCode != http.StatusNotFound {
			t.Fatalf("signed-out POST %s = %d, want 404", path, resp.StatusCode)
		}
	}

	plain := mint("user_plain")
	if resp := tunnelDo(t, env, "GET", "/admin", plain); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("non-admin /admin = %d, want 403", resp.StatusCode)
	}
	if resp := tunnelDo(t, env, "GET", "/admin/api/feed", plain); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("non-admin API = %d, want 404", resp.StatusCode)
	}

	admin := mint("user_admin")
	if resp := tunnelDo(t, env, "GET", "/admin", admin); resp.StatusCode != http.StatusOK {
		t.Fatalf("admin /admin = %d, want 200", resp.StatusCode)
	}

	// An empty admin list refuses even a valid signed-in account.
	t.Setenv("TOKLIB_ADMIN_USER_IDS", "")
	if resp := tunnelDo(t, env, "GET", "/admin", admin); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("admin with empty allowlist = %d, want 403", resp.StatusCode)
	}
	t.Setenv("TOKLIB_ADMIN_USER_IDS", "user_admin")

	// Query-string and cookie tokens are loopback-only: over the tunnel they change nothing.
	t.Setenv("TOKLIB_ADMIN_TOKEN", "correct-horse")
	if resp := tunnelDo(t, env, "GET", "/admin?token=correct-horse", nil); resp.StatusCode != http.StatusFound {
		t.Fatalf("?token= over tunnel = %d, want 302 (never accepted)", resp.StatusCode)
	}
	req, _ := http.NewRequest("GET", env.app.URL+"/admin", nil)
	req.Header.Set("CF-Connecting-IP", "203.0.113.9")
	req.Header.Set("X-Forwarded-Proto", "https")
	req.AddCookie(&http.Cookie{Name: adminCookie, Value: "correct-horse"})
	noFollow := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noFollow.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("admin cookie over tunnel = %d, want 302 (never accepted)", resp.StatusCode)
	}
}

// TestAdminResponsePolicy: every admin route, including the login page and refused
// requests, is uncached, unindexed and unframeable.
func TestAdminResponsePolicy(t *testing.T) {
	env, _ := adminGateEnv(t)
	for _, tc := range []struct {
		path   string
		cookie *http.Cookie
	}{
		{"/admin", nil},
		{"/admin/login", nil},
		{"/admin/api/feed", nil},
	} {
		resp := tunnelDo(t, env, "GET", tc.path, tc.cookie)
		if got := resp.Header.Get("Cache-Control"); got != "no-store" {
			t.Fatalf("%s Cache-Control = %q, want no-store", tc.path, got)
		}
		if got := resp.Header.Get("X-Robots-Tag"); !strings.Contains(got, "noindex") || !strings.Contains(got, "nofollow") {
			t.Fatalf("%s X-Robots-Tag = %q", tc.path, got)
		}
		if got := resp.Header.Get("Content-Security-Policy"); !strings.Contains(got, "frame-ancestors 'none'") {
			t.Fatalf("%s CSP = %q, want frame-ancestors 'none'", tc.path, got)
		}
	}
}

// TestAdminLoginPage: the dedicated login page renders the Clerk sign-in handoff with the
// /admin redirect, and no public page links to /admin.
func TestAdminLoginPage(t *testing.T) {
	env, _ := adminGateEnv(t)
	resp := tunnelDo(t, env, "GET", "/admin/login", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/admin/login = %d", resp.StatusCode)
	}
	_, page := env.get(t, "/admin/login")
	for _, want := range []string{`id="clerkSignIn"`, `data-clerk-redirect="/admin"`, `data-clerk-script=`} {
		if !strings.Contains(page, want) {
			t.Fatalf("/admin/login is missing %q", want)
		}
	}
	for _, path := range []string{"/", "/discover", "/mylist", "/signin"} {
		_, body := env.get(t, path)
		if strings.Contains(body, "/admin") {
			t.Fatalf("public page %s links to the admin area", path)
		}
	}
}

// TestClerkAZPPinned: when the deployment names its public origin, a token started for
// another origin is refused.
func TestClerkAZPPinned(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	srv := jwksServer(t, "k1", &key.PublicKey, nil)
	c := newJWKSCache(srv.URL, "https://clerk.test")
	mint := func(azp string) string {
		return signTestJWT(t, key, "k1", map[string]any{
			"sub": "user_azp", "iss": "https://clerk.test",
			"exp": time.Now().Add(time.Hour).Unix(), "azp": azp,
		})
	}
	if _, err := c.verify(mint("https://toklib.kuu.co.za")); err != nil {
		t.Fatalf("matching azp refused: %v", err)
	}
	t.Setenv("TOKLIB_PUBLIC_ORIGIN", "https://toklib.kuu.co.za")
	if _, err := c.verify(mint("https://evil.example")); err == nil {
		t.Fatal("foreign azp accepted while pinned")
	}
	if _, err := c.verify(mint("https://toklib.kuu.co.za")); err != nil {
		t.Fatalf("pinned azp refused: %v", err)
	}
}

// TestCrossSiteTLSWins: a spoofed X-Forwarded-Proto: http cannot downgrade a real TLS
// request, so an http Origin is still cross-site there.
func TestCrossSiteTLSWins(t *testing.T) {
	req := httptest.NewRequest("POST", "http://example.test/x", nil)
	req.Host = "example.test"
	req.TLS = &tls.ConnectionState{}
	req.Header.Set("X-Forwarded-Proto", "http")
	req.Header.Set("Origin", "http://example.test")
	if !crossSite(req) {
		t.Fatal("spoofed http proto downgraded a TLS request")
	}
	req.Header.Set("Origin", "https://example.test")
	if crossSite(req) {
		t.Fatal("https same-origin request refused")
	}
}

// TestAdminAuditLogHasNoSecrets: every admin decision is logged with actor, method, path
// and outcome, and a token in the URL never reaches the log.
func TestAdminAuditLogHasNoSecrets(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	t.Setenv("TOKLIB_ADMIN_TOKEN", "super-secret-token")
	var buf bytes.Buffer
	old := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(old)
	req, err := http.NewRequest("GET", env.app.URL+"/admin/api/feed?token=super-secret-token", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("CF-Connecting-IP", "203.0.113.9")
	req.Header.Set("X-Forwarded-Proto", "https")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	out := buf.String()
	if !strings.Contains(out, "admin audit") || !strings.Contains(out, "outcome=not_found") || !strings.Contains(out, "actor=\"anonymous\"") {
		t.Fatalf("audit line = %q", out)
	}
	if strings.Contains(out, "super-secret-token") {
		t.Fatal("token leaked into the audit log")
	}
}
