package main

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// signTestJWT builds an RS256 token the same shape Clerk issues.
func signTestJWT(t *testing.T, key *rsa.PrivateKey, kid string, claims map[string]any) string {
	t.Helper()
	head := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","kid":"` + kid + `","typ":"JWT"}`))
	cb, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	body := head + "." + base64.RawURLEncoding.EncodeToString(cb)
	sum := sha256.Sum256([]byte(body))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return body + "." + base64.RawURLEncoding.EncodeToString(sig)
}

// jwksServer serves one RSA public key as a JWKS document and counts fetches.
func jwksServer(t *testing.T, kid string, key *rsa.PublicKey, hits *int) *httptest.Server {
	t.Helper()
	doc := map[string]any{"keys": []map[string]any{{
		"kid": kid, "kty": "RSA", "alg": "RS256", "use": "sig",
		"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
		"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
	}}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits != nil {
			*hits++
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(doc)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestClerkJWTVerify(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	hits := 0
	srv := jwksServer(t, "k1", &key.PublicKey, &hits)
	c := newJWKSCache(srv.URL, "https://clerk.test")
	claims := func(exp int64) map[string]any {
		return map[string]any{"sub": "user_abc", "iss": "https://clerk.test", "exp": exp}
	}

	tok := signTestJWT(t, key, "k1", claims(time.Now().Add(time.Hour).Unix()))
	got, err := c.verify(tok)
	if err != nil || got.Sub != "user_abc" {
		t.Fatalf("valid token: %v %v", got, err)
	}
	// Second check is served from cache.
	before := hits
	if _, err := c.verify(tok); err != nil || hits != before {
		t.Fatalf("cached verify err=%v fetches=%d->%d", err, before, hits)
	}

	expired := signTestJWT(t, key, "k1", claims(time.Now().Add(-time.Minute).Unix()))
	if _, err := c.verify(expired); err == nil {
		t.Fatal("expired token accepted")
	}
	wrongIss := signTestJWT(t, key, "k1", map[string]any{"sub": "user_abc", "iss": "https://evil.test", "exp": time.Now().Add(time.Hour).Unix()})
	if _, err := c.verify(wrongIss); err == nil {
		t.Fatal("token from another issuer accepted")
	}
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	forged := signTestJWT(t, other, "k1", claims(time.Now().Add(time.Hour).Unix()))
	if _, err := c.verify(forged); err == nil {
		t.Fatal("token signed by another key accepted")
	}
	if _, err := c.verify("not.a.jwt"); err == nil {
		t.Fatal("garbage accepted")
	}
	noExp := signTestJWT(t, key, "k1", map[string]any{"sub": "user_abc", "iss": "https://clerk.test"})
	if _, err := c.verify(noExp); err == nil {
		t.Fatal("token without exp accepted")
	}
	noIss := signTestJWT(t, key, "k1", map[string]any{"sub": "user_abc", "exp": time.Now().Add(time.Hour).Unix()})
	if _, err := c.verify(noIss); err == nil {
		t.Fatal("token without iss accepted while the issuer is pinned")
	}
}

// TestProfileScopedProgress: a signed-in user's saves are per profile; X-Profile-Id only
// counts when the profile belongs to that user.
func TestProfileScopedProgress(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	srv := jwksServer(t, "k1", &key.PublicKey, nil)
	t.Setenv("TOKLIB_CLERK_JWKS_URL", srv.URL)
	t.Setenv("TOKLIB_CLERK_ISSUER", "https://clerk.test")
	env := newStage2TestEnv(t, "active")
	tok := signTestJWT(t, key, "k1", map[string]any{"sub": "user_abc", "iss": "https://clerk.test", "exp": time.Now().Add(time.Hour).Unix()})

	do := func(method, path, body string, hdr map[string]string) (int, string) {
		req, err := http.NewRequest(method, env.app.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if body != "" {
			req.Body = http.NoBody
			req, _ = http.NewRequest(method, env.app.URL+path, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
		}
		req.AddCookie(&http.Cookie{Name: "__session", Value: tok})
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b := make([]byte, 1<<20)
		n, _ := resp.Body.Read(b)
		return resp.StatusCode, string(b[:n])
	}
	save := func(videoID string, hdr map[string]string) {
		t.Helper()
		st, out := do(http.MethodPost, "/api/progress", `{"video_id":"`+videoID+`","series_id":"s_0000000001","part":1,"position_ms":4200,"duration_ms":24000}`, hdr)
		if st != 200 {
			t.Fatalf("progress %s status=%d %s", videoID, st, out)
		}
	}

	// First signed-in request creates the user and its default profile "Me".
	save(fakeEpisodeID(3), nil)
	u, ok, err := env.st.UserByClerkID("user_abc")
	if err != nil || !ok {
		t.Fatalf("user not created: %v %v", ok, err)
	}
	me, err := env.st.ProfilesForUser(u.ID)
	if err != nil || len(me) != 1 || me[0].Name != "Me" {
		t.Fatalf("default profile = %+v %v", me, err)
	}
	kids, err := env.st.CreateProfile(u.ID, "Kids")
	if err != nil {
		t.Fatal(err)
	}

	// The kids profile saves another episode; both profiles stay separate.
	save(fakeEpisodeID(4), map[string]string{"X-Profile-Id": strconv.FormatInt(kids.ID, 10)})
	list := func(hdr map[string]string) map[string]bool {
		t.Helper()
		st, out := do(http.MethodGet, "/api/library", "", hdr)
		if st != 200 {
			t.Fatalf("library status=%d %s", st, out)
		}
		var lib struct {
			Continue []Progress `json:"continue"`
		}
		if err := json.Unmarshal([]byte(out), &lib); err != nil {
			t.Fatal(err)
		}
		ids := map[string]bool{}
		for _, p := range lib.Continue {
			ids[p.VideoID] = true
		}
		return ids
	}
	mainIDs := list(nil)
	if !mainIDs[fakeEpisodeID(3)] || mainIDs[fakeEpisodeID(4)] {
		t.Fatalf("main profile library = %v", mainIDs)
	}
	kidIDs := list(map[string]string{"X-Profile-Id": strconv.FormatInt(kids.ID, 10)})
	if !kidIDs[fakeEpisodeID(4)] || kidIDs[fakeEpisodeID(3)] {
		t.Fatalf("kids profile library = %v", kidIDs)
	}
	// A profile the user does not own is ignored (falls back to the first profile).
	bogus := list(map[string]string{"X-Profile-Id": "999999"})
	if !bogus[fakeEpisodeID(3)] || bogus[fakeEpisodeID(4)] {
		t.Fatalf("unowned profile library = %v", bogus)
	}
}

// TestAdminClerkRole: a Clerk user in TOKLIB_ADMIN_USER_IDS reaches the admin surface
// even through the tunnel; everyone else still gets the Phase 1 gate.
func TestAdminClerkRole(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	srv := jwksServer(t, "k1", &key.PublicKey, nil)
	t.Setenv("TOKLIB_CLERK_JWKS_URL", srv.URL)
	t.Setenv("TOKLIB_CLERK_ISSUER", "https://clerk.test")
	t.Setenv("TOKLIB_ADMIN_USER_IDS", "user_admin")
	env := newStage2TestEnv(t, "active")
	get := func(sub string) int {
		tok := signTestJWT(t, key, "k1", map[string]any{"sub": sub, "iss": "https://clerk.test", "exp": time.Now().Add(time.Hour).Unix()})
		req, _ := http.NewRequest(http.MethodGet, env.app.URL+"/admin", nil)
		req.AddCookie(&http.Cookie{Name: "__session", Value: tok})
		req.Header.Set("CF-Connecting-IP", "203.0.113.9")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if st := get("user_admin"); st != 200 {
		t.Fatalf("admin user /admin = %d, want 200", st)
	}
	// A signed-in non-admin gets a plain 403 on the HTML view (API paths answer 404).
	if st := get("user_other"); st != http.StatusForbidden {
		t.Fatalf("ordinary user /admin = %d, want 403", st)
	}
}

// TestPublicAPIsCarryNoCreator: the playback DTOs never carry creator identity.
func TestPublicAPIsCarryNoCreator(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	env.signInMedia(t)
	for _, path := range []string{"/api/video/" + fakeVideoID, "/api/episodes/" + fakeEpisodeID(1)} {
		st, body := env.get(t, path)
		if st != 200 {
			t.Fatalf("%s status=%d", path, st)
		}
		for _, leak := range []string{"skybridgetv_ca_01", `"creator"`, `"handle"`} {
			if strings.Contains(body, leak) {
				t.Fatalf("%s leaks %q", path, leak)
			}
		}
	}
}

// TestStoreWAL: the SQLite writer settings from the NEON plan are on.
func TestStoreWAL(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	var mode string
	if err := env.st.db.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal_mode = %q %v, want wal", mode, err)
	}
	var busy int
	if err := env.st.db.QueryRow(`PRAGMA busy_timeout`).Scan(&busy); err != nil || busy != 5000 {
		t.Fatalf("busy_timeout = %d %v, want 5000", busy, err)
	}
}
