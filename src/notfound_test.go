package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNotFoundPagesAndAPIs(t *testing.T) {
	env := newSignedInStage2TestEnv(t, "active")
	// Seed one catalog row so populated-catalog not-found logic engages too.
	if _, err := env.st.CatalogPut(Drama{ID: "7715233405928641556", Title: "Seeded Drama", NumVideos: 10}, "popular", 1); err != nil {
		t.Fatal(err)
	}

	// Unmatched HTML route returns styled 404 with viewport meta and no-store.
	req := httptest.NewRequest(http.MethodGet, "/totally-not-a-page-xyz", nil)
	rec := httptest.NewRecorder()
	env.srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown route status = %d, want 404", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{`<meta name="viewport"`, "Page not found", `href="/discover"`, `href="/"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("unknown route 404 missing %q", want)
		}
	}
	if strings.Contains(strings.ToLower(body), "tiktok") {
		t.Fatal("unknown route 404 leaked TikTok mention")
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Fatalf("unknown route Cache-Control = %q, want no-store", cc)
	}

	// Unmatched API route returns JSON 404.
	req = httptest.NewRequest(http.MethodGet, "/api/totally-not-an-endpoint", nil)
	rec = httptest.NewRecorder()
	env.srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown API status = %d, want 404", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Fatalf("unknown API Content-Type = %q, want application/json", ct)
	}

	// Unknown drama ID returns 404 with Drama not found copy and no-store.
	req = httptest.NewRequest(http.MethodGet, "/drama/0000000000000000000", nil)
	rec = httptest.NewRecorder()
	env.srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown drama status = %d, want 404", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Drama not found") || !strings.Contains(rec.Body.String(), `href="/discover"`) {
		t.Fatalf("unknown drama 404 missing expected copy/CTA")
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Fatalf("unknown drama Cache-Control = %q, want no-store", cc)
	}

	// Unknown watch ID (signed in) returns 404 with Video not found copy and no-store.
	req = httptest.NewRequest(http.MethodGet, "/watch/0000000000000000000", nil)
	req.AddCookie(env.cookie)
	rec = httptest.NewRecorder()
	env.srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown watch status = %d, want 404", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Video not found") || !strings.Contains(rec.Body.String(), `href="/discover"`) {
		t.Fatalf("unknown watch 404 missing expected copy/CTA")
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Fatalf("unknown watch Cache-Control = %q, want no-store", cc)
	}

	// Exact root still serves 200 and wrong HTTP method on /discover still returns 405.
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	rec = httptest.NewRecorder()
	env.srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", rec.Code)
	}
	req = httptest.NewRequest(http.MethodPost, "/discover", nil)
	rec = httptest.NewRecorder()
	env.srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /discover status = %d, want 405", rec.Code)
	}
}
