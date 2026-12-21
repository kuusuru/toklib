package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func putDrama(t *testing.T, st *Store, d Drama, source string, rank int) {
	t.Helper()
	if _, err := st.catalogPutPublished(d, source, rank); err != nil {
		t.Fatalf("catalog put %s: %v", d.ID, err)
	}
}

func genreByName(t *testing.T, st *Store, name string) (Genre, bool) {
	t.Helper()
	list, err := st.GenreList()
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range list {
		if g.Name == name {
			return g, true
		}
	}
	return Genre{}, false
}

func TestGenreSlug(t *testing.T) {
	cases := map[string]string{
		"Romance":            "romance",
		"  Billionaire  ":    "billionaire",
		"Love & Revenge":     "love-revenge",
		"Enemies to Lovers!": "enemies-to-lovers",
		"---":                "",
		"":                   "",
	}
	for in, want := range cases {
		if got := genreSlug(in); got != want {
			t.Fatalf("genreSlug(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestGenreDerivedFromThemes: browse genres come from the real themes a drama carries, keep
// counts in step when a drama is seen again, and never invent a genre for an empty theme.
func TestGenreDerivedFromThemes(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	putDrama(t, env.st, Drama{ID: "7719000000000000301", Title: "Billionaire Bride", Themes: []DramaTag{{Name: "Billionaire"}, {Name: "Romance"}, {Name: ""}}}, "theme:1", 1)
	if g, ok := genreByName(t, env.st, "Billionaire"); !ok || g.Count != 1 || g.Slug != "billionaire" {
		t.Fatalf("billionaire genre = %+v ok=%v", g, ok)
	}
	// The same drama re-listed still counts once, and the theme union keeps both genres.
	putDrama(t, env.st, Drama{ID: "7719000000000000301", Title: "Billionaire Bride", Themes: []DramaTag{{Name: "Romance"}}}, "theme:1", 1)
	list, err := env.st.GenreList()
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range list {
		if g.Count != 1 {
			t.Fatalf("genre %q count = %d after re-listing, want 1 (list %+v)", g.Name, g.Count, list)
		}
	}
	if len(list) != 2 {
		t.Fatalf("genres = %+v, want exactly the two real themes", list)
	}
}

// TestGenreMerge: merging a synonym moves its dramas, keeps the old slug resolving, and new
// dramas carrying the merged theme land in the target.
func TestGenreMerge(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	putDrama(t, env.st, Drama{ID: "7719000000000000311", Title: "Love Story", Themes: []DramaTag{{Name: "Love Story"}}}, "theme:1", 0)
	putDrama(t, env.st, Drama{ID: "7719000000000000312", Title: "The Romance", Themes: []DramaTag{{Name: "Romance"}}}, "theme:2", 0)
	into, err := env.st.GenreMerge("love-story", "romance")
	if err != nil {
		t.Fatal(err)
	}
	if into.Slug != "romance" {
		t.Fatalf("merge target = %+v", into)
	}
	if _, ok := genreByName(t, env.st, "Love Story"); ok {
		t.Fatal("merged genre is still listed on its own")
	}
	if g, ok := genreByName(t, env.st, "Romance"); !ok || g.Count != 2 {
		t.Fatalf("romance after merge = %+v ok=%v, want 2 dramas", g, ok)
	}
	// The old slug resolves to the target for pages and links.
	if g, ok, err := env.st.GenreBySlug("love-story"); err != nil || !ok || g.Slug != "romance" {
		t.Fatalf("GenreBySlug(love-story) = %+v ok=%v err=%v", g, ok, err)
	}
	if rows, total, err := env.st.GenreCatalog("love-story", 0, 10); err != nil || total != 2 || len(rows) != 2 {
		t.Fatalf("catalog by merged slug total=%d rows=%d err=%v", total, len(rows), err)
	}
	// A new drama with the merged theme goes straight to the canonical genre.
	putDrama(t, env.st, Drama{ID: "7719000000000000313", Title: "Another Love Story", Themes: []DramaTag{{Name: "Love Story"}}}, "theme:1", 0)
	if g, _ := genreByName(t, env.st, "Romance"); g.Count != 3 {
		t.Fatalf("romance after new merged-theme drama = %d, want 3", g.Count)
	}
}

// TestGenreRenameAndAdminAssign: a rename keeps the slug and its links, and a manual genre
// assignment survives a later theme sync while an unassign removes it.
func TestGenreRenameAndAdminAssign(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	const id = "7719000000000000321"
	putDrama(t, env.st, Drama{ID: id, Title: "Renamed Drama", Themes: []DramaTag{{Name: "Romance"}}}, "theme:1", 0)
	if g, err := env.st.GenreRename("romance", "Romantic"); err != nil || g.Slug != "romance" || g.Name != "Romantic" {
		t.Fatalf("rename = %+v err=%v", g, err)
	}
	if err := env.st.GenreAssign(id, "romance"); err != nil {
		t.Fatal(err)
	}
	// A later theme sync must not drop the admin row.
	putDrama(t, env.st, Drama{ID: id, Title: "Renamed Drama", Themes: []DramaTag{{Name: "Revenge"}}}, "theme:1", 0)
	gs, err := env.st.GenresForDrama(id)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, g := range gs {
		names[g.Name] = true
	}
	if !names["Romantic"] || !names["Revenge"] {
		t.Fatalf("drama genres = %+v, want Romantic (admin) and Revenge (theme)", gs)
	}
	if err := env.st.GenreUnassign(id, "romance"); err != nil {
		t.Fatal(err)
	}
	if gs, _ := env.st.GenresForDrama(id); len(gs) != 1 || gs[0].Name != "Revenge" {
		t.Fatalf("after unassign = %+v", gs)
	}
}

// TestGenrePage: the public genre page lists real catalog dramas, paginates, and answers a
// friendly 404 for a slug that does not exist.
func TestGenrePage(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	for i := 0; i < 30; i++ {
		id := "77190000000000004" + twoDigits(i)
		putDrama(t, env.st, Drama{ID: id, Title: "Drama number " + twoDigits(i), Themes: []DramaTag{{Name: "Suspense"}}}, "theme:1", 0)
	}
	status, page := env.get(t, "/genre/suspense")
	if status != 200 || !strings.Contains(page, "Suspense") || !strings.Contains(page, "Drama number 00") || !strings.Contains(page, "30 dramas") {
		t.Fatalf("/genre/suspense status=%d hasTitle=%v hasFirst=%v", status, strings.Contains(page, "Suspense"), strings.Contains(page, "Drama number 00"))
	}
	if !strings.Contains(page, "offset=24") {
		t.Fatal("first genre page has no load-more link")
	}
	status, page = env.get(t, "/genre/suspense?offset=24")
	if status != 200 || strings.Contains(page, "offset=48") {
		t.Fatalf("second genre page status=%d hasMore=%v", status, strings.Contains(page, "offset=48"))
	}
	status, page = env.get(t, "/genre/no-such-genre")
	if status != 404 || !strings.Contains(page, "Genre not found") {
		t.Fatalf("unknown genre status=%d", status)
	}
}

func twoDigits(n int) string {
	if n < 10 {
		return "0" + string(rune('0'+n))
	}
	return string(rune('0'+n/10)) + string(rune('0'+n%10))
}

// TestHomeCarriesGenreRails: /api/home sends canonical genre rails with slugs the hub can
// link to, and each rail holds only real catalog cards.
func TestHomeCarriesGenreRails(t *testing.T) {
	env := newStage2TestEnv(t, "anonymous")
	for i := 0; i < 3; i++ {
		id := "77190000000000005" + twoDigits(i)
		putDrama(t, env.st, Drama{ID: id, Title: "Rail drama " + twoDigits(i), Cover: "/s/d/" + id, Themes: []DramaTag{{Name: "Test Romance"}}}, "theme:1", 0)
	}
	status, body := env.get(t, "/api/home")
	if status != 200 {
		t.Fatalf("/api/home status=%d", status)
	}
	var home HomeDataResp
	if err := json.Unmarshal([]byte(body), &home); err != nil {
		t.Fatal(err)
	}
	for _, sec := range home.Genres {
		if sec.Name == "Test Romance" {
			if sec.Slug != "test-romance" || len(sec.Items) != 3 || sec.Items[0].Href == "" {
				t.Fatalf("test romance rail = %+v", sec)
			}
			return
		}
	}
	t.Fatalf("no Test Romance rail in %+v", home.Genres)
}

// TestGenreAdminGate: the genre editor and its actions sit behind the same admin gate as the
// feed, and a merge posted through it takes effect.
func TestGenreAdminGate(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	putDrama(t, env.st, Drama{ID: "7719000000000000611", Title: "Gate A", Themes: []DramaTag{{Name: "Wealth"}}}, "theme:1", 0)
	putDrama(t, env.st, Drama{ID: "7719000000000000612", Title: "Gate B", Themes: []DramaTag{{Name: "Rich"}}}, "theme:1", 0)

	status, page := env.get(t, "/admin/genres")
	if status != 200 || !strings.Contains(page, "Wealth") {
		t.Fatalf("loopback /admin/genres status=%d", status)
	}
	// Through the tunnel the admin surface needs a signed-in admin.
	req, _ := http.NewRequest(http.MethodGet, env.app.URL+"/admin/genres", nil)
	req.Header.Set("CF-Connecting-IP", "203.0.113.9")
	noFollowTunnel := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noFollowTunnel.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	// Over the tunnel the admin HTML view sends signed-out visitors to the login page.
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/admin/login" {
		t.Fatalf("tunnel /admin/genres status=%d location=%q, want 302 /admin/login", resp.StatusCode, resp.Header.Get("Location"))
	}
	// With a token configured, no token means no entry, and the token opens it.
	t.Setenv("TOKLIB_ADMIN_TOKEN", "correct-horse")
	form := url.Values{"from": {"wealth"}, "into": {"rich"}}
	resp, err = http.PostForm(env.app.URL+"/admin/genres/merge", form)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Fatalf("merge without token status=%d, want 404", resp.StatusCode)
	}
	noFollow := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err = noFollow.PostForm(env.app.URL+"/admin/genres/merge?token=correct-horse", form)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 303 {
		t.Fatalf("merge with token status=%d, want 303", resp.StatusCode)
	}
	if g, ok := genreByName(t, env.st, "Rich"); !ok || g.Count != 2 {
		t.Fatalf("rich after admin merge = %+v ok=%v, want 2", g, ok)
	}
}

// TestCatalogAdminEndpointsGated: the cache purge and catalog sync actions are admin-only
// before Cloudflare Access is lifted.
func TestCatalogAdminEndpointsGated(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	for _, path := range []string{"/api/cache/purge", "/api/catalog/sync"} {
		req, _ := http.NewRequest(http.MethodPost, env.app.URL+path, nil)
		req.Header.Set("CF-Connecting-IP", "203.0.113.9")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 404 {
			t.Fatalf("%s through the tunnel status=%d, want 404", path, resp.StatusCode)
		}
	}
	// The cache stats endpoint names cache paths and counts, so it is admin-only too.
	req, _ := http.NewRequest(http.MethodGet, env.app.URL+"/api/cache/stats", nil)
	req.Header.Set("CF-Connecting-IP", "203.0.113.9")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Fatalf("/api/cache/stats through the tunnel status=%d, want 404", resp.StatusCode)
	}
	if st, _ := env.get(t, "/api/cache/stats"); st != 200 {
		t.Fatalf("loopback /api/cache/stats status=%d, want 200", st)
	}
	t.Setenv("TOKLIB_ADMIN_TOKEN", "correct-horse")
	for _, path := range []string{"/api/cache/purge", "/api/catalog/sync"} {
		resp, err := http.Post(env.app.URL+path, "application/json", nil)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 404 {
			t.Fatalf("%s without token status=%d, want 404", path, resp.StatusCode)
		}
	}
	resp, err = http.Get(env.app.URL + "/api/cache/stats")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Fatalf("/api/cache/stats without token status=%d, want 404", resp.StatusCode)
	}
}

// TestGenreBackfillOnOpen: a catalog written before the genre tables existed gets its genres
// derived once when the store opens.
func TestGenreBackfillOnOpen(t *testing.T) {
	path := t.TempDir() + "/backfill.db"
	st, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.catalogPutPublished(Drama{ID: "7719000000000000711", Title: "Old Drama", Themes: []DramaTag{{Name: "Mystery"}, {Name: "Crime"}}}, "theme:1", 0); err != nil {
		t.Fatal(err)
	}
	// Simulate a store from before the feature: no genre rows at all, catalog intact.
	if _, err := st.db.Exec(`DELETE FROM drama_genres`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`DELETE FROM genres`); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, name := range []string{"Mystery", "Crime"} {
		if g, ok := genreByName(t, st, name); !ok || g.Count != 1 {
			t.Fatalf("backfilled genre %q = %+v ok=%v", name, g, ok)
		}
	}
}
