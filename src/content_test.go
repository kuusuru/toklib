package main

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// Phase 4 content tests: the help center, the contact form and the editable
// pages, at the store level and through the real HTTP handlers.

func openContentStore(t *testing.T) *Store {
	t.Helper()
	st, err := OpenStore(t.TempDir() + "/content.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestContentDefaultsSeededOnce(t *testing.T) {
	path := t.TempDir() + "/defaults.db"
	st, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	cats, err := st.HelpCategories(true)
	if err != nil || len(cats) < 4 {
		t.Fatalf("seeded categories = %d %v, want at least 4", len(cats), err)
	}
	if _, ok, _ := st.SitePageBySlug("terms"); !ok {
		t.Fatal("terms page was not seeded")
	}
	// An admin deleting every topic must not get the defaults back on reopen.
	all, _ := st.HelpCategories(false)
	for _, c := range all {
		if _, err := st.DeleteHelpCategory(c.ID); err != nil {
			t.Fatal(err)
		}
	}
	_ = st.Close()
	st2, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	if cats, _ := st2.HelpCategories(false); len(cats) != 0 {
		t.Fatalf("deleted topics came back: %d", len(cats))
	}
}

func TestContentStoreHelpCRUD(t *testing.T) {
	st := openContentStore(t)

	c, err := st.SaveHelpCategory(HelpCategory{Name: "Trouble shooting", Subtitle: "Fix it", Visible: true})
	if err != nil {
		t.Fatal(err)
	}
	if c.Slug != "trouble-shooting" {
		t.Fatalf("slug = %q, want derived trouble-shooting", c.Slug)
	}
	// Duplicate slug is refused by the unique key, surfaced as an error.
	if _, err := st.SaveHelpCategory(HelpCategory{Name: "Duplicate", Slug: c.Slug, Visible: true}); err == nil {
		t.Fatal("duplicate slug accepted")
	}
	// Slugs are normalised, then the strict shape is enforced.
	if got, err := st.SaveHelpCategory(HelpCategory{Name: "Normalised", Slug: "UPPER case_name"}); err != nil || got.Slug != "upper-case-name" {
		t.Fatalf("normalised slug = %q %v", got.Slug, err)
	}
	for _, bad := range []string{"a@b", "café", "a/b", "日本語"} {
		if _, err := st.SaveHelpCategory(HelpCategory{Name: "Bad", Slug: bad}); err == nil {
			t.Fatalf("slug %q accepted", bad)
		}
	}

	f, err := st.SaveHelpFAQ(HelpFAQ{CategoryID: c.ID, Question: "Why does it zzbufferzz?", Answer: "Because the network is slow.", Visible: true})
	if err != nil {
		t.Fatal(err)
	}
	if f.ID == 0 {
		t.Fatal("FAQ id not returned")
	}
	// FAQ order moves inside its own category.
	second, err := st.SaveHelpFAQ(HelpFAQ{CategoryID: c.ID, Question: "Second question", Answer: "x", Visible: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.MoveHelpFAQ(second.ID, true); err != nil {
		t.Fatal(err)
	}
	if faqs, _ := st.HelpFAQs(c.ID, false); len(faqs) != 2 || faqs[0].ID != second.ID {
		t.Fatalf("FAQ order after move = %+v", faqs)
	}
	// A hidden category and a hidden FAQ both stay out of the public list/search.
	if _, err := st.SetHelpCategoryVisible(c.ID, false); err != nil {
		t.Fatal(err)
	}
	if list, _ := st.HelpCategories(true); containsHelpCategory(list, c.ID) {
		t.Fatal("hidden category in the visible list")
	}
	if res, _ := st.HelpFAQSearch("zzbufferzz", 0); len(res) != 0 {
		t.Fatalf("search returned %d rows from a hidden category", len(res))
	}
	_, _ = st.SetHelpCategoryVisible(c.ID, true)
	if res, _ := st.HelpFAQSearch("zzbufferzz", 0); len(res) != 1 {
		t.Fatalf("search = %d rows, want 1", len(res))
	}
	if _, err := st.SetHelpFAQVisible(f.ID, false); err != nil {
		t.Fatal(err)
	}
	if res, _ := st.HelpFAQSearch("zzbufferzz", 0); len(res) != 0 {
		t.Fatal("hidden FAQ is searchable")
	}

	// Move swaps with the neighbour.
	a, _ := st.SaveHelpCategory(HelpCategory{Name: "First", Visible: true})
	b, _ := st.SaveHelpCategory(HelpCategory{Name: "Second", Visible: true})
	if err := st.MoveHelpCategory(b.ID, true); err != nil {
		t.Fatal(err)
	}
	list, _ := st.HelpCategories(false)
	if indexOfCategory(list, b.ID) > indexOfCategory(list, a.ID) {
		t.Fatalf("move up did not reorder: %v", list)
	}

	// Delete cascades to the FAQ.
	if ok, err := st.DeleteHelpCategory(c.ID); err != nil || !ok {
		t.Fatalf("delete = %v %v", ok, err)
	}
	if rows, _ := st.HelpFAQs(c.ID, false); len(rows) != 0 {
		t.Fatalf("FAQ survived its category: %d", len(rows))
	}
}

func containsHelpCategory(list []HelpCategory, id int64) bool {
	for _, c := range list {
		if c.ID == id {
			return true
		}
	}
	return false
}

func indexOfCategory(list []HelpCategory, id int64) int {
	for i, c := range list {
		if c.ID == id {
			return i
		}
	}
	return -1
}

func TestContentStorePages(t *testing.T) {
	st := openContentStore(t)
	if _, err := st.SaveSitePage(SitePage{Title: "", Status: pageStatusPublished}); err == nil {
		t.Fatal("page without a title accepted")
	}
	if _, err := st.SaveSitePage(SitePage{Title: "X", Status: "weird"}); err == nil {
		t.Fatal("bad status accepted")
	}
	p, err := st.SaveSitePage(SitePage{Title: "Refund policy", Status: pageStatusDraft, Body: "Text", Visible: true})
	if err != nil {
		t.Fatal(err)
	}
	if p.Slug != "refund-policy" || p.Public() {
		t.Fatalf("draft page = %+v, want slug refund-policy and not public", p)
	}
	p.Status = pageStatusPublished
	p.Visible = false
	if _, err := st.SaveSitePage(p); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := st.SitePageBySlug("refund-policy"); got.Public() {
		t.Fatal("hidden page is public")
	}
	p.Visible = true
	got, err := st.SaveSitePage(p)
	if err != nil || !got.Public() {
		t.Fatalf("published visible page = %+v %v", got, err)
	}
	// Body is capped, never unbounded.
	long, err := st.SaveSitePage(SitePage{Title: "Long", Status: pageStatusDraft, Body: strings.Repeat("x", maxPageBody+50)})
	if err != nil {
		t.Fatal(err)
	}
	if len([]rune(long.Body)) != maxPageBody {
		t.Fatalf("body = %d runes, want the %d cap", len([]rune(long.Body)), maxPageBody)
	}
}

func TestHelpPageRendersStoredContentAndEscapes(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	status, body := env.get(t, "/help")
	if status != 200 {
		t.Fatalf("/help = %d", status)
	}
	for _, want := range []string{"Help &amp; support", "Help topics", "Payments"} {
		if !strings.Contains(body, want) {
			t.Fatalf("/help missing %q", want)
		}
	}
	if _, catPage := env.get(t, "/help?category=payments"); !strings.Contains(catPage, "What payment methods are accepted in South Africa?") {
		t.Fatal("category page missing the seeded FAQ")
	}
	cat, ok, _ := env.st.HelpCategoryBySlug("payments")
	if !ok {
		t.Fatal("payments category missing")
	}
	hidden, _ := env.st.SaveHelpFAQ(HelpFAQ{CategoryID: cat.ID, Question: "Hidden question never shown", Answer: "x", Visible: false})
	if _, err := env.st.SaveHelpFAQ(HelpFAQ{CategoryID: cat.ID, Question: "<script>alert(1)</script>", Answer: "<b>bold</b>", Visible: true}); err != nil {
		t.Fatal(err)
	}
	_, page := env.get(t, "/help?category=payments")
	if strings.Contains(page, "Hidden question never shown") {
		t.Fatal("hidden FAQ rendered")
	}
	if strings.Contains(page, "<script>alert(1)</script>") || !strings.Contains(page, "&lt;script&gt;") {
		t.Fatal("stored question was not escaped")
	}
	if _, err := env.st.SetHelpFAQVisible(hidden.ID, true); err != nil {
		t.Fatal(err)
	}
	_, search := env.get(t, "/help?q=payment+methods")
	if !strings.Contains(search, "Results for") || !strings.Contains(search, "What payment methods") {
		t.Fatal("search did not find the stored FAQ")
	}
}

func TestHelpContactCreatesTicket(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	post := func(form url.Values) int {
		t.Helper()
		resp, err := client.PostForm(env.app.URL+"/help/contact", form)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = resp.Body.Read(make([]byte, 1024))
		resp.Body.Close()
		return resp.StatusCode
	}
	// Too short and a bad email are refused without a row.
	if got := post(url.Values{"message": {"hi"}}); got != http.StatusBadRequest {
		t.Fatalf("short message = %d, want 400", got)
	}
	if got := post(url.Values{"message": {"Something is broken here"}, "email": {"not-an-email"}}); got != http.StatusBadRequest {
		t.Fatalf("bad email = %d, want 400", got)
	}
	if _, total, _ := env.st.SupportTickets("", "", 20, 0); total != 0 {
		t.Fatalf("invalid posts stored %d tickets", total)
	}
	// A real message lands as an open ticket with its first thread entry.
	got := post(url.Values{
		"name": {"Claire Mercer"}, "email": {"claire@example.com"},
		"order_number": {"TL-123456"}, "message": {"I was charged twice for my renewal today. Please check and refund the duplicate."},
	})
	if got != http.StatusSeeOther {
		t.Fatalf("valid contact = %d, want 303", got)
	}
	tickets, total, err := env.st.SupportTickets("open", "", 20, 0)
	if err != nil || total != 1 || len(tickets) != 1 {
		t.Fatalf("tickets = %d/%d %v", len(tickets), total, err)
	}
	tk := tickets[0]
	if tk.Email != "claire@example.com" || tk.OrderNumber != "TL-123456" || tk.Status != "open" {
		t.Fatalf("ticket = %+v", tk)
	}
	if tk.Subject == "" || !strings.Contains(tk.Subject, "charged twice") {
		t.Fatalf("derived subject = %q", tk.Subject)
	}
	msgs, _ := env.st.SupportMessages(tk.ID, true)
	if len(msgs) != 1 || msgs[0].AuthorKind != "user" || msgs[0].Internal {
		t.Fatalf("thread = %+v", msgs)
	}
}

func TestHelpContactRateLimited(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	fixed := time.Unix(1_800_000_000, 0)
	env.srv.setRateLimitClock(func() time.Time { return fixed })
	// Fixed clock: the window never advances, so the 6th request is refused.
	posted := 0
	for i := 0; i < 6; i++ {
		req, _ := http.NewRequest(http.MethodPost, env.app.URL+"/help/contact",
			strings.NewReader(url.Values{"message": {fmt.Sprintf("Message number %d is long enough", i)}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("CF-Connecting-IP", "203.0.113.77")
		client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusSeeOther {
			posted++
		} else if resp.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("post %d = %d", i, resp.StatusCode)
		}
	}
	if posted != 5 {
		t.Fatalf("accepted %d contact posts, want 5 before the limit", posted)
	}
}

func TestSitePagePublicRoute(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	status, body := env.get(t, "/pages/terms")
	if status != 200 || !strings.Contains(body, "Terms of Service") {
		t.Fatalf("/pages/terms = %d, contains terms=%v", status, strings.Contains(body, "Terms of Service"))
	}
	// A draft page is a 404 even when someone guesses the slug.
	if _, err := env.st.SaveSitePage(SitePage{Title: "Secret draft", Slug: "secret-draft", Status: pageStatusDraft, Visible: true, Body: "SECRET-DRAFT-BODY"}); err != nil {
		t.Fatal(err)
	}
	if status, body := env.get(t, "/pages/secret-draft"); status != http.StatusNotFound || strings.Contains(body, "SECRET-DRAFT-BODY") {
		t.Fatalf("draft page = %d, leaked body=%v", status, strings.Contains(body, "SECRET-DRAFT-BODY"))
	}
	if status, _ := env.get(t, "/pages/does-not-exist"); status != http.StatusNotFound {
		t.Fatalf("missing page = %d, want 404", status)
	}
}
