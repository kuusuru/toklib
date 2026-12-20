package main

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
)

// TestAPIConfigHidesSecret: the PWA handoff carries the public key and origin only.
func TestAPIConfigHidesSecret(t *testing.T) {
	t.Setenv("TOKLIB_CLERK_JWKS_URL", "https://clerk.example/.well-known/jwks.json")
	t.Setenv("TOKLIB_CLERK_FRONTEND_API", "clerk.example")
	t.Setenv("CLERK_PUBLISHABLE_KEY", "pk_test_fake_public")
	t.Setenv("CLERK_SECRET_KEY", "sk_test_never_leaves_the_server")
	env := newStage2TestEnv(t, "active")
	_, body := env.get(t, "/api/config")
	for _, want := range []string{`"clerk_enabled":true`, "pk_test_fake_public", "clerk.example"} {
		if !strings.Contains(body, want) {
			t.Fatalf("/api/config missing %q: %s", want, body)
		}
	}
	if strings.Contains(body, "sk_test_never_leaves_the_server") || strings.Contains(body, "CLERK_SECRET_KEY") {
		t.Fatalf("/api/config leaked the secret key: %s", body)
	}

	resp, err := http.Get(env.app.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "https://clerk.example") {
		t.Fatalf("CSP without the Clerk origin: %q", csp)
	}
}

// TestSignInPageClerkHandoff: without keys the page says so; with keys it hands the
// public key and frontend origin to the sign-in widget.
func TestSignInPageClerkHandoff(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	if _, body := env.get(t, "/signin"); !strings.Contains(body, "Sign-in is not configured") || strings.Contains(body, "data-clerk-pk") {
		t.Fatalf("unconfigured sign-in page: %s", body)
	}
}

func TestSignInPageWithClerk(t *testing.T) {
	t.Setenv("TOKLIB_CLERK_JWKS_URL", "https://clerk.example/.well-known/jwks.json")
	t.Setenv("TOKLIB_CLERK_FRONTEND_API", "clerk.example")
	t.Setenv("CLERK_PUBLISHABLE_KEY", "pk_test_fake_public")
	env := newStage2TestEnv(t, "active")
	_, body := env.get(t, "/signin")
	for _, want := range []string{`data-clerk-pk="pk_test_fake_public"`, `data-clerk-frontend="clerk.example"`, "clerkSignIn"} {
		if !strings.Contains(body, want) {
			t.Fatalf("/signin missing %q", want)
		}
	}
}

// TestAPIProfiles: anonymous is refused, a signed-in user lists and adds profiles, and
// the cap holds.
func TestAPIProfiles(t *testing.T) {
	env := newSignedInStage2TestEnv(t, "active")
	out := env.getJSON(t, "/api/profiles")
	profs, _ := out["profiles"].([]any)
	if len(profs) != 1 {
		t.Fatalf("profiles = %v", out)
	}
	if first, _ := profs[0].(map[string]any); first["name"] != "Me" {
		t.Fatalf("default profile = %v", profs[0])
	}
	for i := 0; i < maxProfilesPerUser-1; i++ {
		res := env.postJSON(t, "/api/profiles", map[string]any{"name": "P" + string(rune('A'+i))})
		if _, ok := res["profile"].(map[string]any); !ok {
			t.Fatalf("create %d = %v", i, res)
		}
	}
	// At the cap: another one is refused.
	req := env.req(http.MethodPost, env.app.URL+"/api/profiles", strings.NewReader(`{"name":"overflow"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("over-cap create = %d, want 409", resp.StatusCode)
	}
	if got := env.getJSON(t, "/api/profiles"); len(got["profiles"].([]any)) != maxProfilesPerUser {
		t.Fatalf("profile count = %v", got["profiles"])
	}
}

func TestAPIProfilesAnonymous(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	for _, c := range []struct{ method, path string }{{http.MethodGet, "/api/profiles"}, {http.MethodPost, "/api/profiles"}} {
		resp, err := http.DefaultClient.Do(env.req(c.method, env.app.URL+c.path, strings.NewReader(`{"name":"x"}`)))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("anonymous %s %s = %d, want 401", c.method, c.path, resp.StatusCode)
		}
	}
}

// TestCrossSitePostRefused: a browser POST from another origin is refused before routing.
func TestCrossSitePostRefused(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	post := func(origin string) int {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, env.app.URL+"/api/progress", strings.NewReader(`{"video_id":"x"}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", origin)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if st := post("https://evil.example"); st != http.StatusForbidden {
		t.Fatalf("cross-site POST = %d, want 403", st)
	}
	if st := post(env.app.URL); st == http.StatusForbidden {
		t.Fatal("same-origin POST was refused")
	}
	// The scheme must match too: behind the tunnel (X-Forwarded-Proto https) an http
	// Origin on the same host is a downgrade and is refused; the https Origin passes.
	postProto := func(origin, proto string) int {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, env.app.URL+"/api/progress", strings.NewReader(`{"video_id":"x"}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", origin)
		if proto != "" {
			req.Header.Set("X-Forwarded-Proto", proto)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	host := strings.TrimPrefix(env.app.URL, "http://")
	if st := postProto("http://"+host, "https"); st != http.StatusForbidden {
		t.Fatalf("http Origin on an https request = %d, want 403", st)
	}
	if st := postProto("https://"+host, "https"); st == http.StatusForbidden {
		t.Fatal("https Origin on an https request was refused")
	}
}

// TestAPIProfilesSelect: pick sets the toklib_profile cookie; remember=true
// persists (Max-Age 30d), remember=false is a session cookie; another user's
// profile is a 404.
func TestAPIProfilesSelect(t *testing.T) {
	env := newSignedInStage2TestEnv(t, "active")
	out := env.getJSON(t, "/api/profiles")
	profs, _ := out["profiles"].([]any)
	first, _ := profs[0].(map[string]any)
	id, _ := first["id"].(float64)
	if id <= 0 {
		t.Fatalf("no profile id in %v", out)
	}
	selectReq := func(pid int64, remember bool) []string {
		body := `{"id":` + strconv.FormatInt(pid, 10) + `,"remember":` + strconv.FormatBool(remember) + `}`
		req := env.req(http.MethodPost, env.app.URL+"/api/profiles/select", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("select remember=%v = %d", remember, resp.StatusCode)
		}
		return resp.Header.Values("Set-Cookie")
	}
	if cookies := selectReq(int64(id), false); !hasCookie(cookies, "toklib_profile=", "") || hasCookie(cookies, "toklib_profile=", "Max-Age=") {
		t.Fatalf("remember=false cookies = %v, want toklib_profile without Max-Age", cookies)
	}
	if cookies := selectReq(int64(id), true); !hasCookie(cookies, "toklib_profile=", "Max-Age=2592000") {
		t.Fatalf("remember=true cookies = %v, want toklib_profile with Max-Age=2592000", cookies)
	}

	// A profile of another user does not belong here.
	u2, err := env.st.UpsertUser("user_other_select")
	if err != nil {
		t.Fatal(err)
	}
	p2, err := env.st.CreateProfile(u2.ID, "Other")
	if err != nil {
		t.Fatal(err)
	}
	req := env.req(http.MethodPost, env.app.URL+"/api/profiles/select", strings.NewReader(`{"id":`+strconv.FormatInt(p2.ID, 10)+`,"remember":true}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("other user's profile = %d, want 404", resp.StatusCode)
	}
}

func hasCookie(cookies []string, prefix, substr string) bool {
	for _, c := range cookies {
		if strings.HasPrefix(c, prefix) && strings.Contains(c, substr) {
			return true
		}
	}
	return false
}

// TestProfileGate: signed in without a remembered profile cookie, / and
// /discover redirect to /profiles; with a valid profile cookie they go through.
func TestProfileGate(t *testing.T) {
	env := newSignedInStage2TestEnv(t, "active")
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(path string, profileCookie *http.Cookie) int {
		req := env.req(http.MethodGet, env.app.URL+path, nil)
		if profileCookie != nil {
			req.AddCookie(profileCookie)
		}
		resp, err := noFollow.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		return resp.StatusCode
	}
	if got := get("/", nil); got != http.StatusFound {
		t.Fatalf("GET / without profile cookie = %d, want 302", got)
	}
	if got := get("/discover", nil); got != http.StatusFound {
		t.Fatalf("GET /discover without profile cookie = %d, want 302", got)
	}
	if got := get("/", &http.Cookie{Name: profileCookieName, Value: strconv.FormatInt(env.profileID, 10)}); got != http.StatusOK {
		t.Fatalf("GET / with profile cookie = %d, want 200", got)
	}
}
