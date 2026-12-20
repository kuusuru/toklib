package main

import (
	"encoding/json"
	"net/url"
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
