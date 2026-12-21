package main

import (
	"bytes"
	"net/http"
	"regexp"
	"strings"
	"testing"
)

func TestEdgeCacheMediaPolicies(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	env.get(t, "/drama/7715233405928641556")
	env.get(t, "/watch/"+fakeEpisodeID(1))

	// Posters/covers/avatars: public CDN policy with a strong content ETag and 304 revalidation.
	// Posters are immutable for a week; an avatar can change, so it keeps a one-day browser TTL.
	for path, wantCache := range map[string]string{
		"/s/d/7715233405928641556": posterCacheControl,
		"/s/c/" + fakeEpisodeID(1): posterCacheControl,
		"/s/a/skybridgetv_ca_01":   imageCacheControl,
	} {
		resp, body := getBody(t, env.app.URL+path, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s status=%d", path, resp.StatusCode)
		}
		if got := resp.Header.Get("Cache-Control"); got != wantCache {
			t.Fatalf("%s Cache-Control=%q, want %q", path, got, wantCache)
		}
		etag := resp.Header.Get("ETag")
		if !regexp.MustCompile(`^"[0-9a-f]{64}"$`).MatchString(etag) {
			t.Fatalf("%s ETag=%q", path, etag)
		}
		if resp.Header.Get("Content-Type") != "image/jpeg" || len(body) == 0 {
			t.Fatalf("%s ct=%q len=%d", path, resp.Header.Get("Content-Type"), len(body))
		}
		resp304, body304 := getBody(t, env.app.URL+path, map[string]string{"If-None-Match": etag})
		if resp304.StatusCode != http.StatusNotModified || len(body304) != 0 || resp304.Header.Get("ETag") != etag || resp304.Header.Get("Cache-Control") != wantCache {
			t.Fatalf("%s conditional status=%d len=%d etag=%q cache=%q", path, resp304.StatusCode, len(body304), resp304.Header.Get("ETag"), resp304.Header.Get("Cache-Control"))
		}
	}

	// Video: only a complete 200 may be cached at the edge; a 206 partial stays private.
	resp, _ := getBody(t, env.app.URL+"/s/v/"+fakeEpisodeID(1), map[string]string{"Range": "bytes=0-99"})
	if resp.StatusCode != http.StatusPartialContent || resp.Header.Get("Cache-Control") != videoCacheControl(http.StatusPartialContent) {
		t.Fatalf("video 206 status=%d cache=%q", resp.StatusCode, resp.Header.Get("Cache-Control"))
	}
	if !strings.Contains(resp.Header.Get("Cache-Control"), "private") {
		t.Fatalf("video 206 must stay private: %q", resp.Header.Get("Cache-Control"))
	}
	resp, _ = getBody(t, env.app.URL+"/s/v/"+fakeEpisodeID(1), nil)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Cache-Control") != videoCacheControl(http.StatusOK) {
		t.Fatalf("video 200 status=%d cache=%q", resp.StatusCode, resp.Header.Get("Cache-Control"))
	}
	if !strings.Contains(resp.Header.Get("Cache-Control"), "s-maxage=604800") {
		t.Fatalf("video 200 missing s-maxage: %q", resp.Header.Get("Cache-Control"))
	}

	// Paid media: 404 with no-store, never a public or private cacheable representation.
	paid, paidBody := getBody(t, env.app.URL+"/s/v/"+fakeEpisodeID(2), map[string]string{"Range": "bytes=0-1023"})
	if paid.StatusCode != http.StatusNotFound || paid.Header.Get("Cache-Control") != "no-store" || bytes.Contains(paidBody, []byte("mp4")) {
		t.Fatalf("paid media status=%d cache=%q body=%q", paid.StatusCode, paid.Header.Get("Cache-Control"), paidBody)
	}
}

func TestEdgeCachePageAndAPIBoundaries(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	env.get(t, "/watch/"+fakeEpisodeID(1))
	env.get(t, "/api/home")

	// The hub shell is never cached: the bundle it points at is versioned per deploy, so a
	// held shell would keep loading the previous one.
	homeResp, home := getBody(t, env.app.URL+"/", nil)
	if homeResp.Header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("home shell cache = %q", homeResp.Header.Get("Cache-Control"))
	}
	if homeResp.Header.Get("Cloudflare-CDN-Cache-Control") != "no-store" {
		t.Fatalf("home shell edge cache = %q", homeResp.Header.Get("Cloudflare-CDN-Cache-Control"))
	}
	for _, personal := range []string{"Signed in", "Session expired", "Saved Drama", "Resume at"} {
		if strings.Contains(string(home), personal) {
			t.Fatalf("hub shell leaked personal text %q", personal)
		}
	}

	// Every page that embeds session state, personal lists or progress stays no-store.
	for _, path := range []string{"/discover", "/drama/7715233405928641556", "/watch/" + fakeEpisodeID(1), "/mylist"} {
		resp, _ := getBody(t, env.app.URL+path, nil)
		if got := resp.Header.Get("Cache-Control"); got != "no-store" {
			t.Fatalf("%s Cache-Control=%q, want no-store", path, got)
		}
	}

	// /api/home stays private, and it no longer carries any TikTok account state.
	apiHomeResp, apiHome := getBody(t, env.app.URL+"/api/home", nil)
	if apiHomeResp.Header.Get("Cache-Control") != "no-store" || strings.Contains(string(apiHome), `"login_state"`) {
		t.Fatalf("/api/home cache=%q has_login=%v", apiHomeResp.Header.Get("Cache-Control"), strings.Contains(string(apiHome), `"login_state"`))
	}
	// The For You page is gone from the user app.
	if resp, _ := getBody(t, env.app.URL+"/for-you", nil); resp.StatusCode != 404 {
		t.Fatalf("/for-you status=%d, want 404", resp.StatusCode)
	}
	for _, path := range []string{"/api/catalog?limit=2", "/api/catalog/search?q=love&limit=2"} {
		resp, body := getBody(t, env.app.URL+path, nil)
		if resp.Header.Get("Cache-Control") != "public, s-maxage=30, stale-while-revalidate=60" {
			t.Fatalf("%s cache = %q", path, resp.Header.Get("Cache-Control"))
		}
		if resp.Header.Get("Cache-Tag") != "toklib-catalog" {
			t.Fatalf("%s cache tag = %q", path, resp.Header.Get("Cache-Tag"))
		}
		for _, personal := range []string{"login_state", "Signed in", "bookmark"} {
			if strings.Contains(string(body), personal) {
				t.Fatalf("%s leaked %q", path, personal)
			}
		}
	}

	// Versioned hub assets are immutable; unversioned ones stay revalidated.
	v := hubAssetVersions["hub.css"]
	if v == "" {
		t.Fatal("hub.css version missing")
	}
	vresp, _ := getBody(t, env.app.URL+"/static/hub/hub.css?v="+v, nil)
	if vresp.Header.Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Fatalf("versioned hub css cache = %q", vresp.Header.Get("Cache-Control"))
	}
	uresp, _ := getBody(t, env.app.URL+"/static/hub/hub.css", nil)
	if uresp.Header.Get("Cache-Control") != "no-cache" || uresp.Header.Get("ETag") == "" {
		t.Fatalf("unversioned hub css cache=%q etag=%q", uresp.Header.Get("Cache-Control"), uresp.Header.Get("ETag"))
	}
	// Every file the hub build produced is served, including split chunks. A chunk name
	// carries its own content hash, so it is immutable even without ?v=.
	for name, hash := range hubAssetVersions {
		if !strings.HasSuffix(name, ".js") && !strings.HasSuffix(name, ".css") {
			continue
		}
		resp, body := getBody(t, env.app.URL+"/static/hub/"+name+"?v="+hash, nil)
		if resp.StatusCode != http.StatusOK || len(body) == 0 {
			t.Fatalf("hub asset %s status=%d len=%d", name, resp.StatusCode, len(body))
		}
		want := "no-cache"
		if name == "hub.js" || name == "hub.css" || strings.HasPrefix(name, "chunk-") {
			want = "public, max-age=31536000, immutable"
		}
		if got := resp.Header.Get("Cache-Control"); got != want {
			t.Fatalf("hub asset %s cache=%q want %q", name, got, want)
		}
	}
	if resp, _ := getBody(t, env.app.URL+"/static/hub/not-built.js", nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown hub asset status=%d, want 404", resp.StatusCode)
	}
}
