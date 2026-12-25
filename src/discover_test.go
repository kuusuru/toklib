package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestDiscoverLocalCatalogGenreSortAndCategories(t *testing.T) {
	env := newStage2TestEnv(t, "active")

	putDrama(t, env.st, Drama{
		ID: "7719000000000050001", Title: "Alpha CEO", NumVideos: 25, Views: 1000,
		Cover: "/s/d/7719000000000050001", ReleaseAt: 1700000100, LabelHot: true,
		Themes: []DramaTag{{Name: "Romance"}, {Name: "CEO"}},
	}, "theme:1", 2)
	putDrama(t, env.st, Drama{
		ID: "7719000000000050002", Title: "Zeta Revenge", NumVideos: 110, Views: 9000,
		Cover: "/s/d/7719000000000050002", ReleaseAt: 1700000500, LabelNew: true,
		Themes: []DramaTag{{Name: "Revenge"}},
	}, "theme:2", 1)
	putDrama(t, env.st, Drama{
		ID: "7719000000000050003", Title: "Middle Fantasy", NumVideos: 55, Views: 4000,
		Cover: "/s/d/7719000000000050003", ReleaseAt: 1700000300, IsLimitedFree: true,
		Themes: []DramaTag{{Name: "Fantasy"}},
	}, "theme:3", 3)

	// /api/catalog supports genre, episodes, sort and keeps public cache headers.
	resp, body := getBody(t, env.app.URL+"/api/catalog?genre=romance&sort=views", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("/api/catalog status=%d", resp.StatusCode)
	}
	if cc := resp.Header.Get("Cache-Control"); !strings.Contains(cc, "public, s-maxage=30") {
		t.Fatalf("/api/catalog Cache-Control=%q", cc)
	}
	if tag := resp.Header.Get("Cache-Tag"); tag != "toklib-catalog" {
		t.Fatalf("/api/catalog Cache-Tag=%q", tag)
	}
	var catOut struct {
		OK    bool        `json:"ok"`
		Total int         `json:"total"`
		Genre string      `json:"genre"`
		Items []HomeDrama `json:"items"`
	}
	if err := json.Unmarshal(body, &catOut); err != nil {
		t.Fatal(err)
	}
	if !catOut.OK || catOut.Total != 1 || len(catOut.Items) != 1 || catOut.Items[0].ID != "7719000000000050001" {
		t.Fatalf("/api/catalog genre=romance got %+v", catOut)
	}

	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	anonResp, err := noFollow.Get(env.app.URL + "/discover")
	if err != nil {
		t.Fatal(err)
	}
	anonResp.Body.Close()
	if anonResp.StatusCode != http.StatusFound || anonResp.Header.Get("Location") != "/signin" {
		t.Fatalf("signed-out /discover = %d loc=%q, want 302 /signin", anonResp.StatusCode, anonResp.Header.Get("Location"))
	}
	if cc := anonResp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("signed-out /discover Cache-Control=%q, want no-store", cc)
	}
	if cf := anonResp.Header.Get("Cloudflare-CDN-Cache-Control"); cf != "no-store" {
		t.Fatalf("signed-out /discover Cloudflare-CDN-Cache-Control=%q, want no-store", cf)
	}

	env.signInProfile(t)

	// Default Discover orders by views (Zeta -> Middle -> Alpha) and includes real counts, sidebar, chips, artwork.
	status, html := env.get(t, "/discover")
	if status != 200 {
		t.Fatalf("/discover status=%d", status)
	}
	for _, want := range []string{
		`Discover dramas`, `3 titles`, `All genres`,
		`Romance`, `Revenge`, `Fantasy`,
		`Alpha CEO`, `Zeta Revenge`, `Middle Fantasy`,
		`110 episodes`, `25 episodes`,
		`href="/drama/7719000000000050002"`,
		assetURL("discover.js"),
		`placeholder="Search dramas"`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("/discover missing %q", want)
		}
	}
	if !(strings.Index(html, "Zeta Revenge") < strings.Index(html, "Middle Fantasy") && strings.Index(html, "Middle Fantasy") < strings.Index(html, "Alpha CEO")) {
		t.Fatal("/discover default views sort order incorrect")
	}

	// Sort=title reorders server-side (Alpha -> Middle -> Zeta).
	_, titleHTML := env.get(t, "/discover?sort=title")
	if !(strings.Index(titleHTML, "Alpha CEO") < strings.Index(titleHTML, "Middle Fantasy") && strings.Index(titleHTML, "Middle Fantasy") < strings.Index(titleHTML, "Zeta Revenge")) {
		t.Fatal("/discover?sort=title did not sort alphabetically on server")
	}

	// Genre filter shows only matching drama and real count "1 title".
	_, gHTML := env.get(t, "/discover?genre=fantasy")
	if !strings.Contains(gHTML, "1 title") || !strings.Contains(gHTML, "Middle Fantasy") || strings.Contains(gHTML, "Zeta Revenge") {
		t.Fatal("/discover?genre=fantasy did not filter to Fantasy")
	}

	// Categories tab renders onboarding genre artwork URLs (/s/d/<id>?w=720).
	_, catHTML := env.get(t, "/discover?tab=categories")
	if !strings.Contains(catHTML, `tl-catcard`) || !strings.Contains(catHTML, `/s/d/7719000000000050002?w=720`) {
		t.Fatalf("/discover?tab=categories missing onboarding artwork cards")
	}
	// Ensure no overlay ids forbidden by TestDiscoverCardsArePlainAnchorsWithoutOverlay.
	for _, overlay := range []string{`id="drawer"`, `class="drawer"`, `class="sheetbackdrop"`, `id="episodeBackdrop"`, `id="endCard"`} {
		if strings.Contains(html, overlay) {
			t.Fatalf("/discover contains forbidden overlay %q", overlay)
		}
	}

	// Signed-in /discover returns 200 and keeps no-store cache headers.
	dResp, err := noFollow.Do(env.req(http.MethodGet, env.app.URL+"/discover", nil))
	if err != nil {
		t.Fatal(err)
	}
	dResp.Body.Close()
	if dResp.StatusCode != http.StatusOK {
		t.Fatalf("signed-in /discover status=%d, want 200", dResp.StatusCode)
	}
	if cc := dResp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("/discover Cache-Control=%q, want no-store", cc)
	}
	if cf := dResp.Header.Get("Cloudflare-CDN-Cache-Control"); cf != "no-store" {
		t.Fatalf("/discover Cloudflare-CDN-Cache-Control=%q, want no-store", cf)
	}
}
