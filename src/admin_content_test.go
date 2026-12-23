package main

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Phase 4 admin tests: the help/FAQ editor, the support inbox and the pages
// editor, each proving the gate, the audit row and the pagination boundaries.

// postForm sends an urlencoded form with the env's session cookie and does not
// follow the redirect, so the handler's Location can be checked.
func (e *stage2TestEnv) postForm(t *testing.T, path string, form url.Values) *http.Response {
	t.Helper()
	req := e.req(http.MethodPost, e.app.URL+path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return resp
}

func hasAuditAction(t *testing.T, st *Store, action string) bool {
	t.Helper()
	rows, err := st.AdminAuditRecent(100)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.Action == action {
			return true
		}
	}
	return false
}

func TestAdminContentRequiresGate(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	t.Setenv("TOKLIB_ADMIN_TOKEN", "correct-horse")
	for _, path := range []string{"/admin/help", "/admin/support", "/admin/pages"} {
		if st, _ := env.get(t, path); st != http.StatusNotFound {
			t.Fatalf("%s without the token = %d, want 404", path, st)
		}
	}
}

func TestAdminContentRefusesNonAdmin(t *testing.T) {
	cookie := testClerkSetup(t, "user_plain")
	env := newStage2TestEnv(t, "active")
	req, _ := http.NewRequest(http.MethodGet, env.app.URL+"/admin/help", nil)
	req.AddCookie(cookie)
	req.Header.Set("CF-Connecting-IP", "203.0.113.9")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("non-admin /admin/help = %d, want 403", resp.StatusCode)
	}
}

func TestAdminHelpEditorCRUDAndAudit(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	status, body := env.get(t, "/admin/help")
	if status != 200 || !strings.Contains(body, "Help topics &amp; FAQ editor") {
		t.Fatalf("/admin/help = %d, editor=%v", status, strings.Contains(body, "Help topics &amp; FAQ editor"))
	}
	if !strings.Contains(body, "data-confirm=") {
		t.Fatal("destructive delete has no confirmation")
	}
	resp := env.postForm(t, "/admin/help/category", url.Values{
		"name": {"Watching offline"}, "subtitle": {"Downloads"}, "icon": {"▤"}, "visible": {"1"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create topic = %d", resp.StatusCode)
	}
	cat, ok, err := env.st.HelpCategoryBySlug("watching-offline")
	if err != nil || !ok {
		t.Fatalf("created topic missing: %v", err)
	}
	if !hasAuditAction(t, env.st, "help.category.create") {
		t.Fatal("no audit row for topic create")
	}
	// Add an FAQ through the editor form.
	resp = env.postForm(t, "/admin/help/faq", url.Values{
		"category_id": {strconv.FormatInt(cat.ID, 10)},
		"question":    {"Can I download an episode?"},
		"answer":      {"Saved episodes play without a connection."},
		"visible":     {"1"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create FAQ = %d", resp.StatusCode)
	}
	faqs, _ := env.st.HelpFAQs(cat.ID, false)
	if len(faqs) != 1 || !hasAuditAction(t, env.st, "help.faq.create") {
		t.Fatalf("FAQ = %d, audit=%v", len(faqs), hasAuditAction(t, env.st, "help.faq.create"))
	}
	// Delete the FAQ and then the topic.
	if resp := env.postForm(t, "/admin/help/faq/delete", url.Values{"id": {strconv.FormatInt(faqs[0].ID, 10)}, "category_id": {strconv.FormatInt(cat.ID, 10)}}); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("delete FAQ = %d", resp.StatusCode)
	}
	if resp := env.postForm(t, "/admin/help/category/delete", url.Values{"id": {strconv.FormatInt(cat.ID, 10)}}); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("delete topic = %d", resp.StatusCode)
	}
	if _, ok, _ := env.st.HelpCategoryByID(cat.ID); ok {
		t.Fatal("topic still exists after delete")
	}
	if !hasAuditAction(t, env.st, "help.category.delete") {
		t.Fatal("no audit row for topic delete")
	}
}

func TestAdminSupportInboxPaginationReplyAndStatus(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	for i := 1; i <= 25; i++ {
		if _, err := env.st.CreateSupportTicket(SupportTicket{
			Name:  fmt.Sprintf("User %02d", i),
			Email: fmt.Sprintf("u%d@example.com", i),
		}, fmt.Sprintf("Problem number %d needs help with playback", i)); err != nil {
			t.Fatal(err)
		}
	}
	status, body := env.get(t, "/admin/support")
	if status != 200 || !strings.Contains(body, "Showing 20 of 25 tickets") {
		t.Fatalf("inbox page 1 = %d, has 20/25=%v", status, strings.Contains(body, "Showing 20 of 25 tickets"))
	}
	if !strings.Contains(body, "Next") {
		t.Fatal("inbox page 1 has no Next link")
	}
	_, page2 := env.get(t, "/admin/support?offset=20")
	if !strings.Contains(page2, "Showing 5 of 25 tickets") {
		t.Fatal("inbox page 2 did not show the last 5")
	}
	_, found := env.get(t, "/admin/support?q=Problem+number+7")
	if !strings.Contains(found, "User 07") || strings.Contains(found, "User 17") {
		t.Fatal("ticket search matched the wrong rows")
	}
	// Open the newest ticket, reply publicly and resolve it in the same form.
	tickets, _, _ := env.st.SupportTickets("", "", 20, 0)
	id := tickets[0].ID
	if status, detail := env.get(t, "/admin/support/"+strconv.FormatInt(id, 10)); status != 200 || !strings.Contains(detail, "Conversation") {
		t.Fatalf("ticket page = %d", status)
	}
	resp := env.postForm(t, "/admin/support/reply", url.Values{
		"id": {strconv.FormatInt(id, 10)}, "body": {"We refunded the duplicate charge."}, "status": {"resolved"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("reply = %d", resp.StatusCode)
	}
	tk, _, _ := env.st.SupportTicketByID(id)
	if tk.Status != "resolved" {
		t.Fatalf("status after reply = %q", tk.Status)
	}
	msgs, _ := env.st.SupportMessages(id, true)
	if len(msgs) != 2 || msgs[1].AuthorKind != "admin" {
		t.Fatalf("thread after reply = %+v", msgs)
	}
	// An internal note is stored but never part of the customer-facing thread.
	if resp := env.postForm(t, "/admin/support/reply", url.Values{"id": {strconv.FormatInt(id, 10)}, "body": {"Internal: watch this account."}, "internal": {"1"}}); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("internal note = %d", resp.StatusCode)
	}
	if public, _ := env.st.SupportMessages(id, false); len(public) != 2 {
		t.Fatalf("public thread = %d messages, internal note leaked", len(public))
	}
	// Status and assignment update.
	if resp := env.postForm(t, "/admin/support/update", url.Values{"id": {strconv.FormatInt(id, 10)}, "status": {"pending"}, "priority": {"high"}, "assignee": {"Sarah"}}); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("update = %d", resp.StatusCode)
	}
	tk, _, _ = env.st.SupportTicketByID(id)
	if tk.Status != "pending" || tk.Priority != "high" || tk.Assignee != "Sarah" {
		t.Fatalf("ticket after update = %+v", tk)
	}
	for _, action := range []string{"support.reply.public", "support.reply.internal", "support.status", "support.update"} {
		if !hasAuditAction(t, env.st, action) {
			t.Fatalf("missing audit action %s", action)
		}
	}
}

func TestAdminPagesEditorSaveHideDelete(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	status, body := env.get(t, "/admin/pages")
	if status != 200 || !strings.Contains(body, "Pages editor") || !strings.Contains(body, "Terms of Service") {
		t.Fatalf("/admin/pages = %d", status)
	}
	resp := env.postForm(t, "/admin/pages/save", url.Values{
		"title": {"Promo rules"}, "slug": {"promo-rules"}, "status": {"published"}, "visible": {"1"}, "body": {"Be nice to each other."},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("save page = %d", resp.StatusCode)
	}
	p, ok, _ := env.st.SitePageBySlug("promo-rules")
	if !ok || !p.Public() {
		t.Fatalf("saved page = %+v %v", p, ok)
	}
	if st, page := env.get(t, "/pages/promo-rules"); st != 200 || !strings.Contains(page, "Be nice to each other.") {
		t.Fatalf("public page = %d", st)
	}
	if resp := env.postForm(t, "/admin/pages/visible", url.Values{"id": {strconv.FormatInt(p.ID, 10)}, "slug": {"promo-rules"}, "visible": {"0"}}); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("hide = %d", resp.StatusCode)
	}
	if st, _ := env.get(t, "/pages/promo-rules"); st != http.StatusNotFound {
		t.Fatalf("hidden page = %d, want 404", st)
	}
	if resp := env.postForm(t, "/admin/pages/delete", url.Values{"id": {strconv.FormatInt(p.ID, 10)}, "slug": {"promo-rules"}}); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("delete = %d", resp.StatusCode)
	}
	if _, ok, _ := env.st.SitePageBySlug("promo-rules"); ok {
		t.Fatal("page still exists after delete")
	}
	for _, action := range []string{"page.create", "page.visible", "page.delete"} {
		if !hasAuditAction(t, env.st, action) {
			t.Fatalf("missing audit action %s", action)
		}
	}
}

func TestAdminReviewsPagination(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	now := time.Now().Unix()
	for i := 0; i < 55; i++ {
		if _, err := env.st.db.Exec(`INSERT INTO reviews(profile_id,drama_id,rating,body,status,moderated_by,created_at,updated_at)
			VALUES(?,?,5,'r','approved','',?,?)`, i+1, "7715233405928641556", now, now+int64(i)); err != nil {
			t.Fatal(err)
		}
	}
	_, body := env.get(t, "/admin/reviews?status=approved")
	if !strings.Contains(body, "Showing 50 of 55 approved reviews") || !strings.Contains(body, "Next") {
		t.Fatal("reviews page 1 is not 50 of 55 with a Next link")
	}
	_, page2 := env.get(t, "/admin/reviews?status=approved&offset=50")
	if !strings.Contains(page2, "Showing 5 of 55 approved reviews") {
		t.Fatal("reviews page 2 did not show the last 5")
	}
	// Moderating from page 2 keeps the offset in the redirect.
	var id int64
	if err := env.st.db.QueryRow(`SELECT id FROM reviews ORDER BY id LIMIT 1`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	resp := env.postForm(t, "/admin/reviews/moderate", url.Values{
		"id": {strconv.FormatInt(id, 10)}, "status": {"rejected"}, "filter": {"approved"}, "offset": {"50"},
	})
	if loc := resp.Header.Get("Location"); !strings.Contains(loc, "offset=50") {
		t.Fatalf("moderate redirect dropped the offset: %q", loc)
	}
}
