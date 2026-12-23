package main

import (
	"log"
	"net/http"
	"strconv"
	"strings"
)

// Phase 4 public surfaces: the help center with its FAQ search and contact
// form, and the editable static pages (terms, privacy, refunds, contact...).

// HelpView backs /help and /help?category=<slug>&q=<search>.
type HelpView struct {
	Title      string
	Categories []HelpCategory
	Selected   *HelpCategory
	FAQs       []HelpFAQ
	Results    []HelpFAQ
	Query      string
	Notice     string
	Error      string
	SignedIn   bool
	FormName   string
	FormEmail  string
	FormOrder  string
	FormBody   string
	Pages      []SitePage
}

// SitePageView backs /pages/{slug}.
type SitePageView struct {
	Title   string
	Page    SitePage
	Missing bool
	Pages   []SitePage
}

// publicPages lists the published pages for the legal footer.
func (s *Server) publicPages() []SitePage {
	all, err := s.st.SitePages()
	if err != nil {
		log.Printf("site pages: %v", err)
		return nil
	}
	out := make([]SitePage, 0, len(all))
	for _, p := range all {
		if p.Public() {
			out = append(out, p)
		}
	}
	return out
}

func (s *Server) handleHelpPage(w http.ResponseWriter, r *http.Request) {
	v := HelpView{Title: "Help & support", Query: strings.TrimSpace(r.URL.Query().Get("q")), Pages: s.publicPages()}
	v.SignedIn = s.viewer(r).SignedIn()
	if pv := s.viewer(r); pv.SignedIn() && pv.ProfileID > 0 {
		if p, ok, err := s.st.ProfileForUser(pv.UserID, pv.ProfileID); err == nil && ok {
			v.FormName = p.Name
		}
	}
	cats, err := s.st.HelpCategories(true)
	if err != nil {
		log.Printf("help categories: %v", err)
		v.Error = "Help topics are unavailable right now."
	}
	v.Categories = cats
	if slug := strings.TrimSpace(r.URL.Query().Get("category")); slug != "" {
		if c, ok, err := s.st.HelpCategoryBySlug(slug); err == nil && ok && c.Visible {
			v.Selected = &c
			faqs, ferr := s.st.HelpFAQs(c.ID, true)
			if ferr != nil {
				log.Printf("help faqs %s: %v", slug, ferr)
				v.Error = "Those answers are unavailable right now."
			}
			v.FAQs = faqs
		}
	}
	if v.Query != "" {
		res, serr := s.st.HelpFAQSearch(v.Query, 0)
		if serr != nil {
			log.Printf("help search: %v", serr)
			v.Error = "Search is unavailable right now."
		}
		v.Results = res
	}
	switch r.URL.Query().Get("sent") {
	case "1":
		v.Notice = "Thanks, your message is in. We reply by email."
	}
	s.render(w, "help", v, http.StatusOK)
}

// contactAllowed applies a tighter bucket than the global limit: a contact form
// is cheap to spam and each ticket is a row an admin has to read.
func (s *Server) contactAllowed(r *http.Request) bool {
	if loopbackRequest(r) && strings.TrimSpace(r.Header.Get("CF-Connecting-IP")) == "" {
		return true
	}
	ok, _ := s.rateLimits().contact.allow(rateLimitKey(r))
	return ok
}

func (s *Server) handleHelpContact(w http.ResponseWriter, r *http.Request) {
	pv := s.viewer(r)
	t := SupportTicket{
		ProfileID:   pv.ProfileID,
		UserID:      pv.UserID,
		Name:        r.FormValue("name"),
		Email:       r.FormValue("email"),
		OrderNumber: r.FormValue("order_number"),
		Subject:     r.FormValue("subject"),
	}
	body := r.FormValue("message")
	view := HelpView{Title: "Help & support", SignedIn: pv.SignedIn(), Pages: s.publicPages(),
		FormName: t.Name, FormEmail: t.Email, FormOrder: t.OrderNumber, FormBody: body}
	if !s.contactAllowed(r) {
		view.Error = "Too many messages from this address. Please wait a few minutes and try again."
		s.render(w, "help", view, http.StatusTooManyRequests)
		return
	}
	if len([]rune(strings.TrimSpace(body))) < 5 {
		view.Error = "Please describe your issue in a few words."
		s.render(w, "help", view, http.StatusBadRequest)
		return
	}
	created, err := s.st.CreateSupportTicket(t, body)
	if err != nil {
		log.Printf("support ticket create: %v", err)
		view.Error = "We could not send that message. Check the fields and try again."
		s.render(w, "help", view, http.StatusBadRequest)
		return
	}
	log.Printf("support ticket %s created (status=%s)", created.Code(), created.Status)
	http.Redirect(w, r, "/help?sent=1#contact", http.StatusSeeOther)
}

func (s *Server) handleSitePage(w http.ResponseWriter, r *http.Request) {
	slug := strings.TrimSpace(r.PathValue("slug"))
	v := SitePageView{Pages: s.publicPages()}
	p, ok, err := s.st.SitePageBySlug(slug)
	if err != nil {
		log.Printf("site page %s: %v", slug, err)
	}
	if err != nil || !ok || !p.Public() {
		v.Title = "Page not found"
		v.Missing = true
		w.Header().Set("X-Robots-Tag", "noindex")
		s.render(w, "sitepage", v, http.StatusNotFound)
		return
	}
	v.Title = p.Title
	v.Page = p
	s.render(w, "sitepage", v, http.StatusOK)
}

// supportTicketCode parses "TL-1234" or a bare number from a path value.
func supportTicketCode(raw string) (int64, bool) {
	raw = strings.TrimSpace(strings.TrimPrefix(strings.ToUpper(raw), "TL-"))
	id, err := strconv.ParseInt(raw, 10, 64)
	return id, err == nil && id > 0
}
