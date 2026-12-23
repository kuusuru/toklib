package main

import (
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Phase 4 admin editors: help topics and FAQs, the support inbox, and the
// editable pages. Every mutation is adminOnly (the route wraps it) and every
// one is written to the append-only admin audit log.

// AdminHelpView backs /admin/help.
type AdminHelpView struct {
	Title      string
	Categories []HelpCategory
	Selected   *HelpCategory
	FAQs       []HelpFAQ
	Notice     string
	Error      string
	SignedIn   bool
}

// AdminSupportView backs /admin/support (inbox) and /admin/support/{id}.
type AdminSupportView struct {
	Title    string
	Status   string
	Query    string
	Notice   string
	Error    string
	Tickets  []SupportTicket
	Total    int64
	Limit    int
	Offset   int
	Counts   map[string]int64
	Ticket   *SupportTicket
	Messages []SupportMessage
	SignedIn bool
}

// AdminPagesView backs /admin/pages.
type AdminPagesView struct {
	Title    string
	Pages    []SitePage
	Edit     *SitePage
	Notice   string
	Error    string
	SignedIn bool
}

// AllTickets is the sum of every status count for the "All" tab.
func (v AdminSupportView) AllTickets() int64 {
	var n int64
	for _, c := range v.Counts {
		n += c
	}
	return n
}

// adminFlash maps allow-listed query codes to fixed text. A raw query value is
// never reflected into the page.
func adminFlash(saved, failed string) (notice, errText string) {
	switch saved {
	case "category":
		notice = "Help topic saved."
	case "faq":
		notice = "FAQ saved."
	case "deleted":
		notice = "Deleted."
	case "page":
		notice = "Page saved."
	case "reply":
		notice = "Reply saved."
	case "status":
		notice = "Ticket updated."
	}
	switch failed {
	case "bad":
		errText = "Check the fields and try again."
	case "notfound":
		errText = "That item no longer exists."
	case "save":
		errText = "Could not save that change."
	}
	return notice, errText
}

func adminRedirect(w http.ResponseWriter, r *http.Request, path, saved string) {
	if saved != "" {
		path += "?saved=" + saved
	}
	http.Redirect(w, r, path, http.StatusSeeOther)
}

func adminRedirectError(w http.ResponseWriter, r *http.Request, path, code string) {
	http.Redirect(w, r, path+"?error="+code, http.StatusSeeOther)
}

func formInt64(r *http.Request, name string) int64 {
	id, _ := strconv.ParseInt(strings.TrimSpace(r.FormValue(name)), 10, 64)
	return id
}

// --- Help topics & FAQ editor ---------------------------------------------

func (s *Server) handleAdminHelpPage(w http.ResponseWriter, r *http.Request) {
	v := AdminHelpView{Title: "Admin · Help & FAQ", SignedIn: s.viewer(r).SignedIn()}
	v.Notice, v.Error = adminFlash(r.URL.Query().Get("saved"), r.URL.Query().Get("error"))
	cats, err := s.st.HelpCategories(false)
	if err != nil {
		log.Printf("admin help categories: %v", err)
		v.Error = "Could not read help topics."
	}
	v.Categories = cats
	sel := formInt64(r, "category")
	if sel == 0 {
		sel, _ = strconv.ParseInt(r.URL.Query().Get("category"), 10, 64)
	}
	if len(cats) > 0 {
		if c, ok, err := s.st.HelpCategoryByID(sel); err == nil && ok {
			v.Selected = &c
		} else {
			v.Selected = &cats[0]
		}
		if v.Selected != nil {
			faqs, ferr := s.st.HelpFAQs(v.Selected.ID, false)
			if ferr != nil {
				log.Printf("admin help faqs: %v", ferr)
				v.Error = "Could not read FAQs."
			}
			v.FAQs = faqs
		}
	}
	s.render(w, "admin_help", v, http.StatusOK)
}

func (s *Server) handleAdminHelpCategorySave(w http.ResponseWriter, r *http.Request) {
	id := formInt64(r, "id")
	old, _, _ := s.st.HelpCategoryByID(id)
	c := HelpCategory{
		ID: id, Slug: r.FormValue("slug"), Name: r.FormValue("name"),
		Subtitle: r.FormValue("subtitle"), Icon: r.FormValue("icon"),
		Visible: r.FormValue("visible") == "1",
	}
	got, err := s.st.SaveHelpCategory(c)
	if err != nil {
		log.Printf("admin help category save: %v", err)
		adminRedirectError(w, r, "/admin/help", "save")
		return
	}
	action := "help.category.create"
	if id > 0 {
		action = "help.category.update"
	}
	s.auditAdmin(r, action, got.Slug, old.Name, got.Name)
	http.Redirect(w, r, "/admin/help?category="+strconv.FormatInt(got.ID, 10)+"&saved=category", http.StatusSeeOther)
}

func (s *Server) handleAdminHelpCategoryDelete(w http.ResponseWriter, r *http.Request) {
	id := formInt64(r, "id")
	old, _, _ := s.st.HelpCategoryByID(id)
	done, err := s.st.DeleteHelpCategory(id)
	if err != nil || !done {
		adminRedirectError(w, r, "/admin/help", "notfound")
		return
	}
	s.auditAdmin(r, "help.category.delete", old.Slug, old.Name, "")
	adminRedirect(w, r, "/admin/help", "deleted")
}

func (s *Server) handleAdminHelpCategoryMove(w http.ResponseWriter, r *http.Request) {
	id := formInt64(r, "id")
	if err := s.st.MoveHelpCategory(id, r.FormValue("dir") == "up"); err != nil {
		log.Printf("admin help category move: %v", err)
		adminRedirectError(w, r, "/admin/help", "save")
		return
	}
	s.auditAdmin(r, "help.category.reorder", strconv.FormatInt(id, 10), "", r.FormValue("dir"))
	http.Redirect(w, r, "/admin/help?category="+strconv.FormatInt(id, 10), http.StatusSeeOther)
}

func (s *Server) handleAdminHelpFAQSave(w http.ResponseWriter, r *http.Request) {
	id := formInt64(r, "id")
	catID := formInt64(r, "category_id")
	f := HelpFAQ{ID: id, CategoryID: catID, Question: r.FormValue("question"), Answer: r.FormValue("answer"), Visible: r.FormValue("visible") == "1"}
	got, err := s.st.SaveHelpFAQ(f)
	if err != nil {
		log.Printf("admin help faq save: %v", err)
		adminRedirectError(w, r, "/admin/help?category="+strconv.FormatInt(catID, 10), "save")
		return
	}
	action := "help.faq.create"
	if id > 0 {
		action = "help.faq.update"
	}
	s.auditAdmin(r, action, strconv.FormatInt(got.ID, 10), "", got.Question)
	http.Redirect(w, r, "/admin/help?category="+strconv.FormatInt(catID, 10)+"&saved=faq", http.StatusSeeOther)
}

func (s *Server) handleAdminHelpFAQDelete(w http.ResponseWriter, r *http.Request) {
	id, catID := formInt64(r, "id"), formInt64(r, "category_id")
	done, err := s.st.DeleteHelpFAQ(id)
	if err != nil || !done {
		adminRedirectError(w, r, "/admin/help?category="+strconv.FormatInt(catID, 10), "notfound")
		return
	}
	s.auditAdmin(r, "help.faq.delete", strconv.FormatInt(id, 10), "", "")
	http.Redirect(w, r, "/admin/help?category="+strconv.FormatInt(catID, 10)+"&saved=deleted", http.StatusSeeOther)
}

func (s *Server) handleAdminHelpFAQMove(w http.ResponseWriter, r *http.Request) {
	id, catID := formInt64(r, "id"), formInt64(r, "category_id")
	if err := s.st.MoveHelpFAQ(id, r.FormValue("dir") == "up"); err != nil {
		log.Printf("admin help faq move: %v", err)
		adminRedirectError(w, r, "/admin/help?category="+strconv.FormatInt(catID, 10), "save")
		return
	}
	s.auditAdmin(r, "help.faq.reorder", strconv.FormatInt(id, 10), "", r.FormValue("dir"))
	http.Redirect(w, r, "/admin/help?category="+strconv.FormatInt(catID, 10), http.StatusSeeOther)
}

// --- Support inbox ---------------------------------------------------------

func (s *Server) handleAdminSupportPage(w http.ResponseWriter, r *http.Request) {
	v := AdminSupportView{Title: "Admin · Support inbox", Status: r.URL.Query().Get("status"), Query: strings.TrimSpace(r.URL.Query().Get("q")), SignedIn: s.viewer(r).SignedIn()}
	v.Notice, v.Error = adminFlash(r.URL.Query().Get("saved"), r.URL.Query().Get("error"))
	if v.Status != "" && !validTicketStatus(v.Status) {
		v.Status = ""
	}
	v.Limit = 20
	v.Offset = parsePageParam(r, "offset", 0, 100000)
	if counts, err := s.st.SupportTicketCounts(); err == nil {
		v.Counts = counts
	}
	tickets, total, err := s.st.SupportTickets(v.Status, v.Query, v.Limit, v.Offset)
	if err != nil {
		log.Printf("admin support list: %v", err)
		v.Error = "Could not read tickets."
	}
	v.Tickets, v.Total = tickets, total
	s.render(w, "admin_support", v, http.StatusOK)
}

func (s *Server) handleAdminSupportTicketPage(w http.ResponseWriter, r *http.Request) {
	id, ok := supportTicketCode(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	t, found, err := s.st.SupportTicketByID(id)
	if err != nil || !found {
		http.NotFound(w, r)
		return
	}
	v := AdminSupportView{Title: "Admin · Ticket " + t.Code(), Ticket: &t, SignedIn: s.viewer(r).SignedIn()}
	v.Notice, v.Error = adminFlash(r.URL.Query().Get("saved"), r.URL.Query().Get("error"))
	msgs, merr := s.st.SupportMessages(id, true)
	if merr != nil {
		log.Printf("admin support thread %d: %v", id, merr)
		v.Error = "Could not read the thread."
	}
	v.Messages = msgs
	s.render(w, "admin_support_ticket", v, http.StatusOK)
}

func (s *Server) handleAdminSupportReply(w http.ResponseWriter, r *http.Request) {
	id := formInt64(r, "id")
	back := "/admin/support/" + strconv.FormatInt(id, 10)
	internal := r.FormValue("internal") == "1"
	status := r.FormValue("status")
	ok, err := s.st.AddSupportReply(id, "admin", s.adminActor(r), r.FormValue("body"), internal, status, r.FormValue("assignee"))
	if err != nil || !ok {
		adminRedirectError(w, r, back, "save")
		return
	}
	kind := "public"
	if internal {
		kind = "internal"
	}
	s.auditAdmin(r, "support.reply."+kind, strconv.FormatInt(id, 10), "", CleanText(r.FormValue("body"), 120))
	if status != "" {
		s.auditAdmin(r, "support.status", strconv.FormatInt(id, 10), "", status)
	}
	http.Redirect(w, r, back+"?saved=reply", http.StatusSeeOther)
}

func (s *Server) handleAdminSupportUpdate(w http.ResponseWriter, r *http.Request) {
	id := formInt64(r, "id")
	back := "/admin/support/" + strconv.FormatInt(id, 10)
	before, _, _ := s.st.SupportTicketByID(id)
	after, ok, err := s.st.UpdateSupportTicket(id, r.FormValue("status"), r.FormValue("priority"), r.FormValue("assignee"))
	if err != nil || !ok {
		adminRedirectError(w, r, back, "save")
		return
	}
	s.auditAdmin(r, "support.update", strconv.FormatInt(id, 10),
		before.Status+"/"+before.Priority+"/"+before.Assignee, after.Status+"/"+after.Priority+"/"+after.Assignee)
	http.Redirect(w, r, back+"?saved=status", http.StatusSeeOther)
}

// --- Pages editor -----------------------------------------------------------

func (s *Server) handleAdminPagesPage(w http.ResponseWriter, r *http.Request) {
	v := AdminPagesView{Title: "Admin · Pages", SignedIn: s.viewer(r).SignedIn()}
	v.Notice, v.Error = adminFlash(r.URL.Query().Get("saved"), r.URL.Query().Get("error"))
	pages, err := s.st.SitePages()
	if err != nil {
		log.Printf("admin pages: %v", err)
		v.Error = "Could not read pages."
	}
	v.Pages = pages
	slug := strings.TrimSpace(r.URL.Query().Get("slug"))
	if slug != "" {
		if p, ok, err := s.st.SitePageBySlug(slug); err == nil && ok {
			v.Edit = &p
		}
	}
	if v.Edit == nil && r.URL.Query().Get("new") == "1" {
		v.Edit = &SitePage{Status: pageStatusDraft, Visible: false}
	}
	s.render(w, "admin_pages", v, http.StatusOK)
}

func (s *Server) handleAdminPageSave(w http.ResponseWriter, r *http.Request) {
	id := formInt64(r, "id")
	var old SitePage
	if id > 0 {
		if p, ok, _ := s.st.SitePageBySlug(r.FormValue("old_slug")); ok {
			old = p
		}
	}
	p := SitePage{
		ID: id, Slug: r.FormValue("slug"), Title: r.FormValue("title"), Body: r.FormValue("body"),
		Status: r.FormValue("status"), Visible: r.FormValue("visible") == "1",
	}
	got, err := s.st.SaveSitePage(p)
	if err != nil {
		log.Printf("admin page save: %v", err)
		slug := strings.TrimSpace(r.FormValue("slug"))
		http.Redirect(w, r, "/admin/pages?slug="+urlQueryEscape(slug)+"&error=save", http.StatusSeeOther)
		return
	}
	action := "page.create"
	if id > 0 {
		action = "page.update"
	}
	s.auditAdmin(r, action, got.Slug, old.Title, got.Title)
	http.Redirect(w, r, "/admin/pages?slug="+urlQueryEscape(got.Slug)+"&saved=page", http.StatusSeeOther)
}

func (s *Server) handleAdminPageVisible(w http.ResponseWriter, r *http.Request) {
	id := formInt64(r, "id")
	slug := r.FormValue("slug")
	visible := r.FormValue("visible") == "1"
	if done, err := s.st.SetSitePageVisible(id, visible); err != nil || !done {
		adminRedirectError(w, r, "/admin/pages", "notfound")
		return
	}
	s.auditAdmin(r, "page.visible", slug, "", strconv.FormatBool(visible))
	http.Redirect(w, r, "/admin/pages?slug="+urlQueryEscape(slug)+"&saved=page", http.StatusSeeOther)
}

func (s *Server) handleAdminPageMove(w http.ResponseWriter, r *http.Request) {
	id := formInt64(r, "id")
	if err := s.st.MoveSitePage(id, r.FormValue("dir") == "up"); err != nil {
		log.Printf("admin page move: %v", err)
		adminRedirectError(w, r, "/admin/pages", "save")
		return
	}
	s.auditAdmin(r, "page.reorder", strconv.FormatInt(id, 10), "", r.FormValue("dir"))
	adminRedirect(w, r, "/admin/pages", "page")
}

func (s *Server) handleAdminPageDelete(w http.ResponseWriter, r *http.Request) {
	id := formInt64(r, "id")
	slug := r.FormValue("slug")
	done, err := s.st.DeleteSitePage(id)
	if err != nil || !done {
		adminRedirectError(w, r, "/admin/pages", "notfound")
		return
	}
	s.auditAdmin(r, "page.delete", slug, "", "")
	adminRedirect(w, r, "/admin/pages", "deleted")
}

// urlQueryEscape escapes one value for a redirect query string.
func urlQueryEscape(s string) string { return url.QueryEscape(strings.TrimSpace(s)) }
