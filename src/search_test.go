package main

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

// TestCatalogSearchIndexesOnlyPublicFields: the full-text index covers the title, the
// synopsis and theme names, and it can never match a creator handle, nickname or caption.
func TestCatalogSearchIndexesOnlyPublicFields(t *testing.T) {
	env := newStage2TestEnv(t, "anonymous")
	putDrama(t, env.st, Drama{
		ID: "7719000000000010001", Title: "Midnight Heiress", Description: "A quiet mansion secret",
		Author: DramaAuthor{Handle: "secret_creator", Nickname: "Hidden Author"},
		Themes: []DramaTag{{Name: "Revenge"}},
	}, "theme:1", 0)
	search := func(q string) int {
		t.Helper()
		rows, total, err := env.st.CatalogSearch(q, 0, 10)
		if err != nil {
			t.Fatalf("search %q: %v", q, err)
		}
		if total != len(rows) {
			t.Fatalf("search %q total=%d rows=%d", q, total, len(rows))
		}
		return total
	}
	if n := search("midnight"); n != 1 {
		t.Fatalf("title search = %d, want 1", n)
	}
	if n := search("midn"); n != 1 {
		t.Fatalf("title prefix search = %d, want 1", n)
	}
	if n := search("mansion"); n != 1 {
		t.Fatalf("synopsis search = %d, want 1", n)
	}
	if n := search("revenge"); n != 1 {
		t.Fatalf("theme search = %d, want 1", n)
	}
	if n := search("secret_creator"); n != 0 {
		t.Fatalf("handle search = %d, want 0 (never indexed)", n)
	}
	if n := search("hidden"); n != 0 {
		t.Fatalf("nickname search = %d, want 0 (never indexed)", n)
	}

	// Same at the HTTP layer the hub dialog uses.
	_, body := env.get(t, "/api/catalog/search?q="+url.QueryEscape("secret_creator"))
	var out struct {
		Items []HomeDrama `json:"items"`
		Total int         `json:"total"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatal(err)
	}
	if out.Total != 0 || len(out.Items) != 0 {
		t.Fatalf("handle search over HTTP = %+v", out)
	}
}

// TestCatalogSearchSanitizesOperators: FTS syntax in user input is quoted away, never an
// error or an injected column filter.
func TestCatalogSearchSanitizesOperators(t *testing.T) {
	env := newStage2TestEnv(t, "anonymous")
	putDrama(t, env.st, Drama{ID: "7719000000000010002", Title: "Plain Title", Description: "body"}, "theme:1", 0)
	for _, q := range []string{`"`, `NEAR(`, `-`, `*`, `a OR b`, `title:plain`, `plain NOT body`} {
		if _, _, err := env.st.CatalogSearch(q, 0, 10); err != nil {
			t.Fatalf("search %q errored: %v", q, err)
		}
	}
	// A column filter stays a literal token, so it matches nothing instead of filtering.
	if rows, total, err := env.st.CatalogSearch("title:plain", 0, 10); err != nil || total != 0 || len(rows) != 0 {
		t.Fatalf("column-filter search = %d rows, total %d, err %v", len(rows), total, err)
	}
}

func TestCatalogSearchRelevanceAndFilters(t *testing.T) {
	env := newStage2TestEnv(t, "anonymous")
	// Synopsis-only match with huge views.
	putDrama(t, env.st, Drama{
		ID: "7719000000000060001", Title: "Quiet Harbor", Description: "A shocking dragon conspiracy unfolds.",
		Cover: "/s/d/7719000000000060001", NumVideos: 25, Views: 999999,
		Themes: []DramaTag{{Name: "Thriller"}},
	}, "theme:1", 2)
	// Exact title match with fewer views — BM25 relevance must rank this first!
	putDrama(t, env.st, Drama{
		ID: "7719000000000060002", Title: "Dragon Bride", Description: "A royal marriage pact.",
		Cover: "/s/d/7719000000000060002", NumVideos: 110, Views: 500, LabelHot: true,
		Themes: []DramaTag{{Name: "Romance"}},
	}, "theme:2", 1)

	// /api/catalog/search relevance puts Dragon Bride first and keeps public cache headers.
	resp, body := getBody(t, env.app.URL+"/api/catalog/search?q=dragon", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("/api/catalog/search status=%d", resp.StatusCode)
	}
	if cc := resp.Header.Get("Cache-Control"); !strings.Contains(cc, "public, s-maxage=30") {
		t.Fatalf("/api/catalog/search Cache-Control=%q", cc)
	}
	if tag := resp.Header.Get("Cache-Tag"); tag != "toklib-catalog" {
		t.Fatalf("/api/catalog/search Cache-Tag=%q", tag)
	}
	var out struct {
		OK    bool        `json:"ok"`
		Sort  string      `json:"sort"`
		Total int         `json:"total"`
		Items []HomeDrama `json:"items"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	if !out.OK || out.Sort != "relevance" || out.Total != 2 || len(out.Items) != 2 {
		t.Fatalf("relevance search = %+v", out)
	}
	if out.Items[0].ID != "7719000000000060002" {
		t.Fatalf("expected title match Dragon Bride first, got %s", out.Items[0].ID)
	}

	// sort=views flips order so Quiet Harbor (999999 views) leads.
	_, viewsBody := getBody(t, env.app.URL+"/api/catalog/search?q=dragon&sort=views", nil)
	var vOut struct {
		Items []HomeDrama `json:"items"`
	}
	if err := json.Unmarshal(viewsBody, &vOut); err != nil {
		t.Fatal(err)
	}
	if len(vOut.Items) != 2 || vOut.Items[0].ID != "7719000000000060001" {
		t.Fatalf("views sort = %+v", vOut.Items)
	}

	// genre + episodes filters narrow cleanly.
	_, fBody := getBody(t, env.app.URL+"/api/catalog/search?q=dragon&genre=romance&episodes=century", nil)
	var fOut struct {
		Total int         `json:"total"`
		Items []HomeDrama `json:"items"`
	}
	if err := json.Unmarshal(fBody, &fOut); err != nil {
		t.Fatal(err)
	}
	if fOut.Total != 1 || fOut.Items[0].ID != "7719000000000060002" {
		t.Fatalf("filtered search = %+v", fOut)
	}

	// SSR /discover?q=dragon renders Top match, Watch now, My list toggle, filters, and NO Type/Status controls.
	env.signInProfile(t)
	status, html := env.get(t, "/discover?q=dragon")
	if status != 200 {
		t.Fatalf("/discover?q=dragon status=%d", status)
	}
	for _, want := range []string{
		`Search results for “dragon”`, `2 results`,
		`Top match`, `Dragon Bride`, `href="/drama/7719000000000060002?play=1"`,
		`Watch now`, `js-bookmark`, `My List`,
		`More results`, `Quiet Harbor`,
		`id="filterGenre"`, `id="filterEpisodes"`, `id="filterSort"`, `Clear all`, `Most relevant`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("/discover?q=dragon missing %q", want)
		}
	}
	for _, unwanted := range []string{`id="filterType"`, `id="filterStatus"`, `>Type<`, `>Status<`} {
		if strings.Contains(html, unwanted) {
			t.Fatalf("/discover?q=dragon must not render unbacked filter %q", unwanted)
		}
	}

	// Empty state renders "No dramas found" and "Clear search".
	_, emptyHTML := env.get(t, "/discover?q=nonexistentzzz")
	for _, want := range []string{`No dramas found`, `Clear search`} {
		if !strings.Contains(emptyHTML, want) {
			t.Fatalf("empty search missing %q", want)
		}
	}
}
