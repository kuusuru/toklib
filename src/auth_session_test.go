package main

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

// authEnv builds a full server with a local Clerk verifier and returns it with a
// freshly signed token for user_ios.
func authEnv(t *testing.T) (*stage2TestEnv, string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	srv := jwksServer(t, "k1", &key.PublicKey, nil)
	t.Setenv("TOKLIB_CLERK_JWKS_URL", srv.URL)
	t.Setenv("TOKLIB_CLERK_ISSUER", "https://clerk.test")
	t.Setenv("TOKLIB_PUBLIC_ORIGIN", "")
	t.Setenv("CLERK_PUBLISHABLE_KEY", "pk_test_Y2xlcmsudGVzdCQ=")
	env := newStage2TestEnv(t, "active")
	tok := signTestJWT(t, key, "k1", map[string]any{"sub": "user_ios", "iss": "https://clerk.test", "exp": time.Now().Add(time.Hour).Unix()})
	return env, tok
}

func doReq(t *testing.T, method, target string, body io.Reader, hdr map[string]string, cookies ...*http.Cookie) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, target, body)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	for _, c := range cookies {
		if c != nil {
			req.AddCookie(c)
		}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, b
}

func sessionCookie(t *testing.T, resp *http.Response) *http.Cookie {
	t.Helper()
	for _, c := range resp.Cookies() {
		if c.Name == sessionCookieName {
			return c
		}
	}
	t.Fatalf("no %s cookie in %v", sessionCookieName, resp.Header.Values("Set-Cookie"))
	return nil
}

// TestServerSessionOutlivesClerkJWT: the issued cookie keeps the visitor signed in with
// no Clerk JWT at all, survives past the Clerk token's 60s life by construction (it is a
// database row with its own TTL), and signout revokes it.
func TestServerSessionOutlivesClerkJWT(t *testing.T) {
	env, tok := authEnv(t)
	resp, body := doReq(t, http.MethodPost, env.app.URL+"/api/auth/session", nil,
		map[string]string{"Authorization": "Bearer " + tok, "X-Forwarded-Proto": "https"}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("auth session = %d %s", resp.StatusCode, body)
	}
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil || out["signed_in"] != true {
		t.Fatalf("auth session body = %s (%v)", body, err)
	}
	ck := sessionCookie(t, resp)
	if !ck.HttpOnly || ck.SameSite != http.SameSiteLaxMode || ck.Path != "/" || !ck.Secure {
		t.Fatalf("session cookie flags = %+v", ck)
	}
	if ck.Value == "" || len(ck.Value) < 40 {
		t.Fatalf("session token looks weak (%d chars)", len(ck.Value))
	}
	// The cookie alone signs the visitor in: no __session, no Bearer, no Clerk JS.
	resp, body = doReq(t, http.MethodGet, env.app.URL+"/api/session", nil, nil, ck)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"signed_in":true`) {
		t.Fatalf("api session with cookie = %d %s", resp.StatusCode, body)
	}
	resp, _ = doReq(t, http.MethodGet, env.app.URL+"/profiles", nil, nil, ck)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/profiles with cookie = %d, want 200", resp.StatusCode)
	}
	// Signout revokes the row and clears the cookie.
	u, _ := url.Parse(env.app.URL)
	resp, body = doReq(t, http.MethodPost, env.app.URL+"/api/auth/signout", nil,
		map[string]string{"Origin": "http://" + u.Host}, ck)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("signout = %d %s", resp.StatusCode, body)
	}
	if c := sessionCookie(t, resp); c.MaxAge >= 0 {
		t.Fatalf("signout cookie MaxAge = %d, want negative", c.MaxAge)
	}
	resp, body = doReq(t, http.MethodGet, env.app.URL+"/api/session", nil, nil, ck)
	if !strings.Contains(string(body), `"signed_in":false`) {
		t.Fatalf("api session after signout = %d %s", resp.StatusCode, body)
	}
}

// TestAuthSessionRejectsAZP: a token minted for another origin is refused when the
// deployment names its public origin.
func TestAuthSessionRejectsAZP(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	srv := jwksServer(t, "k1", &key.PublicKey, nil)
	t.Setenv("TOKLIB_CLERK_JWKS_URL", srv.URL)
	t.Setenv("TOKLIB_CLERK_ISSUER", "https://clerk.test")
	t.Setenv("TOKLIB_PUBLIC_ORIGIN", "https://toklib.test")
	env := newStage2TestEnv(t, "active")
	mint := func(azp string) string {
		return signTestJWT(t, key, "k1", map[string]any{"sub": "user_ios", "iss": "https://clerk.test", "azp": azp, "exp": time.Now().Add(time.Hour).Unix()})
	}
	resp, _ := doReq(t, http.MethodPost, env.app.URL+"/api/auth/session", nil, map[string]string{"Authorization": "Bearer " + mint("https://evil.test")}, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("foreign azp = %d, want 401", resp.StatusCode)
	}
	resp, _ = doReq(t, http.MethodPost, env.app.URL+"/api/auth/session", nil, map[string]string{"Authorization": "Bearer " + mint("https://toklib.test")}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("own azp = %d, want 200", resp.StatusCode)
	}
}

// TestAuthSessionNeverLogsToken: a rejected token is reported by reason only.
func TestAuthSessionNeverLogsToken(t *testing.T) {
	env, _ := authEnv(t)
	var buf bytes.Buffer
	old := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(old)
	const fake = "eyJhbGciOiJSUzI1NiJ9.eyJzdWIiOiJ4In0.c2ln"
	resp, _ := doReq(t, http.MethodPost, env.app.URL+"/api/auth/session", nil, map[string]string{"Authorization": "Bearer " + fake}, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad token = %d, want 401", resp.StatusCode)
	}
	logs := buf.String()
	if !strings.Contains(logs, "auth session rejected") {
		t.Fatalf("no rejection reason logged: %q", logs)
	}
	if strings.Contains(logs, fake) || strings.Contains(logs, "c2ln") {
		t.Fatalf("token leaked into logs: %q", logs)
	}
}

// TestAuthSessionCSRFAndMethods: cross-site posts are refused and only POST is served.
func TestAuthSessionCSRFAndMethods(t *testing.T) {
	env, tok := authEnv(t)
	resp, _ := doReq(t, http.MethodPost, env.app.URL+"/api/auth/session", nil,
		map[string]string{"Authorization": "Bearer " + tok, "Origin": "https://evil.test"}, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-site session post = %d, want 403", resp.StatusCode)
	}
	resp, _ = doReq(t, http.MethodGet, env.app.URL+"/api/auth/session", nil, nil)
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET auth session = %d, want 405", resp.StatusCode)
	}
}

// TestSessionExpiry: an expired row is not a sign-in.
func TestSessionExpiry(t *testing.T) {
	env, _ := authEnv(t)
	u, err := env.st.UpsertUser("user_ios")
	if err != nil {
		t.Fatal(err)
	}
	raw := "expired-token-value"
	if err := env.st.CreateSession(u.ID, 0, hashSessionToken(raw), time.Now().Add(-time.Minute).Unix(), "", ""); err != nil {
		t.Fatal(err)
	}
	resp, body := doReq(t, http.MethodGet, env.app.URL+"/api/session", nil, nil, &http.Cookie{Name: sessionCookieName, Value: raw})
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"signed_in":false`) {
		t.Fatalf("expired session = %d %s", resp.StatusCode, body)
	}
}

// TestLiveSession70s is the slow live proof, run only with TOKLIB_LIVE_PROOF=1: a Clerk
// token that expires in seconds stops signing the visitor in after 70 real seconds, while
// the server session cookie issued from it keeps working.
func TestLiveSession70s(t *testing.T) {
	if os.Getenv("TOKLIB_LIVE_PROOF") == "" {
		t.Skip("set TOKLIB_LIVE_PROOF=1 to run the 70s live proof")
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	srv := jwksServer(t, "k1", &key.PublicKey, nil)
	t.Setenv("TOKLIB_CLERK_JWKS_URL", srv.URL)
	t.Setenv("TOKLIB_CLERK_ISSUER", "https://clerk.test")
	t.Setenv("TOKLIB_PUBLIC_ORIGIN", "")
	env := newStage2TestEnv(t, "active")
	short := signTestJWT(t, key, "k1", map[string]any{"sub": "user_live", "iss": "https://clerk.test", "exp": time.Now().Add(5 * time.Second).Unix()})
	resp, body := doReq(t, http.MethodPost, env.app.URL+"/api/auth/session", nil, map[string]string{"Authorization": "Bearer " + short}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("auth session = %d %s", resp.StatusCode, body)
	}
	ck := sessionCookie(t, resp)
	t.Logf("session issued at %s; waiting 70s with a Clerk token that expires in 5s", time.Now().Format(time.RFC3339))
	time.Sleep(70 * time.Second)
	resp, body = doReq(t, http.MethodGet, env.app.URL+"/api/session", nil, nil, &http.Cookie{Name: "__session", Value: short})
	if !strings.Contains(string(body), `"signed_in":false`) {
		t.Fatalf("expired Clerk JWT still signed in after 70s: %d %s", resp.StatusCode, body)
	}
	resp, body = doReq(t, http.MethodGet, env.app.URL+"/api/session", nil, nil, ck)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"signed_in":true`) {
		t.Fatalf("server session lost after 70s: %d %s", resp.StatusCode, body)
	}
	t.Logf("after 70s: expired Clerk JWT rejected, server session still signed_in:true")
}

func TestSignInCallbackRoutes(t *testing.T) {
	env, _ := authEnv(t)
	_, body := doReq(t, http.MethodGet, env.app.URL+"/signin/sso-callback", nil, nil)
	if !strings.Contains(string(body), `id="clerkSignIn"`) {
		t.Fatalf("/signin/sso-callback missing the sign-in mount")
	}
	_, body = doReq(t, http.MethodGet, env.app.URL+"/signup/sso-callback", nil, nil)
	if !strings.Contains(string(body), `id="clerkSignUp"`) {
		t.Fatalf("/signup/sso-callback missing the sign-up mount")
	}
	resp, body := doReq(t, http.MethodGet, env.app.URL+"/admin/login/sso-callback", nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `data-clerk-redirect="/admin"`) {
		t.Fatalf("/admin/login/sso-callback = %d, missing admin redirect", resp.StatusCode)
	}
}

// TestSignInShellUsesServerSession: the shipped app exchanges the Clerk token before
// redirecting, shows the iOS Home Screen note, and the SW never caches /signin as '/'.
func TestSignInShellUsesServerSession(t *testing.T) {
	env, _ := authEnv(t)
	_, body := doReq(t, http.MethodGet, env.app.URL+"/static/app.js", nil, nil)
	for _, want := range []string{"/api/auth/session", "navigator.standalone", "pwa-signin-note", "/api/auth/signout"} {
		if !strings.Contains(string(body), want) {
			t.Fatalf("app.js missing %q", want)
		}
	}
	_, sw := doReq(t, http.MethodGet, env.app.URL+"/sw.js", nil, nil)
	if !strings.Contains(string(sw), "const shell = url.pathname === '/';") {
		t.Fatal("sw.js does not restrict navigate caching to '/'")
	}
	if !strings.Contains(string(sw), "function offlineNav") {
		t.Fatal("sw.js calls offlineNav without defining it")
	}
	if strings.Contains(string(sw), "toklib-shell-v4-") {
		t.Fatal("sw.js cache version not bumped")
	}
}
