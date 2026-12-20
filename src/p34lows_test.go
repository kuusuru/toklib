package main

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestP34LowsCrossSiteUnsafeMethods(t *testing.T) {
	env := newSignedInStage2TestEnv(t, "active")
	path := "/api/dramas/7715233405928641556/review"
	do := func(method, origin string) int {
		req := env.req(method, env.app.URL+path, nil)
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp.StatusCode
	}
	// Cross-site DELETE refused by the guard; same-origin DELETE passes it
	// (handler answers 200 for the signed-in profile, not 403).
	if got := do(http.MethodDelete, "https://evil.example"); got != http.StatusForbidden {
		t.Fatalf("cross-site DELETE = %d, want 403", got)
	}
	if got := do(http.MethodDelete, env.app.URL); got != http.StatusOK {
		t.Fatalf("same-origin DELETE = %d, want handler 200", got)
	}
	// GET is untouched by the guard.
	if got := do(http.MethodGet, "https://evil.example"); got != http.StatusOK {
		t.Fatalf("cross-site GET = %d, want handler 200", got)
	}
	// PUT/PATCH are unsafe too. The handler has no PUT/PATCH route, so a guard
	// pass means 405 (method not allowed), a refusal means 403.
	if got := do(http.MethodPut, "https://evil.example"); got != http.StatusForbidden {
		t.Fatalf("cross-site PUT = %d, want 403", got)
	}
	if got := do(http.MethodPut, env.app.URL); got != http.StatusMethodNotAllowed {
		t.Fatalf("same-origin PUT = %d, want guard pass (405)", got)
	}
	if got := do(http.MethodPatch, "https://evil.example"); got != http.StatusForbidden {
		t.Fatalf("cross-site PATCH = %d, want 403", got)
	}
	if got := do(http.MethodPatch, env.app.URL); got != http.StatusMethodNotAllowed {
		t.Fatalf("same-origin PATCH = %d, want guard pass (405)", got)
	}
}

func TestP34LowsReviewBodyScrubbed(t *testing.T) {
	st := openReviewStore(t)
	u, _ := st.UpsertUser("user_p34lows")
	p, _ := st.CreateProfile(u.ID, "Main")
	rev, err := st.ReviewUpsert(p.ID, "7715233405928641556", 5, "Loved @skybridge on tiktok https://example.com/x and the cast")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(rev.Body, "@") || strings.Contains(strings.ToLower(rev.Body), "tiktok") || strings.Contains(rev.Body, "http") {
		t.Fatalf("body not scrubbed: %q", rev.Body)
	}
	if !strings.Contains(rev.Body, "Loved") || !strings.Contains(rev.Body, "cast") {
		t.Fatalf("body lost content: %q", rev.Body)
	}
}

func TestP34LowsAdminReviewErrorAllowList(t *testing.T) {
	t.Setenv("TOKLIB_ADMIN_USER_IDS", "user_test")
	env := newSignedInStage2TestEnv(t, "active")
	// Arbitrary error text is ignored; only "update" maps to the fixed message.
	_, body := env.get(t, "/admin/reviews?error=%3Cscript%3Eboom%3C/script%3E")
	if strings.Contains(body, "<script>boom</script>") || strings.Contains(body, "Could not update") {
		t.Fatalf("raw error reflected: %s", body)
	}
	_, body = env.get(t, "/admin/reviews?error=update")
	if !strings.Contains(body, "Could not update that review.") {
		t.Fatalf("update code missing fixed message: %s", body)
	}
}

func TestP34LowsOwnerReviewHeadersAndOffsetCap(t *testing.T) {
	env := newSignedInStage2TestEnv(t, "active")
	drama := "7715233405928641556"
	// Owner review GET carries CDN no-store.
	req := env.req(http.MethodGet, env.app.URL+"/api/dramas/"+drama+"/review", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.Header.Get("Cloudflare-CDN-Cache-Control") != "no-store" {
		t.Fatalf("CDN header = %q", resp.Header.Get("Cloudflare-CDN-Cache-Control"))
	}
	if resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q", resp.Header.Get("Cache-Control"))
	}
	// A huge offset is capped rather than passed through unbounded.
	list := env.getJSON(t, "/api/dramas/"+drama+"/reviews?offset=999999")
	if list["offset"] != float64(1000) {
		t.Fatalf("offset = %v, want capped 1000", list["offset"])
	}
}
