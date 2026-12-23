package main

import (
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Phase 4 content: help topics with FAQs, and editable site pages (terms,
// privacy, refunds, contact). Everything here is admin-editable at runtime and
// every value that reaches a page is capped and validated.

const (
	maxHelpCategoryName = 60
	maxHelpSubtitle     = 80
	maxHelpIcon         = 16
	maxHelpQuestion     = 200
	maxHelpAnswer       = 6000
	maxPageTitle        = 120
	maxPageBody         = 60000
)

// reContentSlug is the only shape a public slug may have: lowercase words
// joined by single hyphens. It is also what keeps a slug safe in a URL.
var reContentSlug = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

func validContentSlug(s string) bool {
	return len(s) >= 1 && len(s) <= 64 && reContentSlug.MatchString(s)
}

func normalizeContentSlug(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, " ", "-")
	s = strings.ReplaceAll(s, "_", "-")
	for strings.Contains(s, "--") {
		s = strings.ReplaceAll(s, "--", "-")
	}
	return strings.Trim(s, "-")
}

// likePattern escapes a user search string for LIKE ... ESCAPE '\', so a query
// containing % or _ matches those characters literally.
func likePattern(q string) string {
	q = strings.ReplaceAll(q, `\`, `\\`)
	q = strings.ReplaceAll(q, `%`, `\%`)
	q = strings.ReplaceAll(q, `_`, `\_`)
	return "%" + q + "%"
}

// HelpCategory is one help topic card. FAQCount is filled on reads.
type HelpCategory struct {
	ID        int64
	Slug      string
	Name      string
	Subtitle  string
	Icon      string
	Sort      int
	Visible   bool
	CreatedAt int64
	UpdatedAt int64
	FAQCount  int
}

// HelpFAQ is one question and answer inside a category. CategoryName and
// CategorySlug are filled on admin / search reads.
type HelpFAQ struct {
	ID           int64
	CategoryID   int64
	Question     string
	Answer       string
	Sort         int
	Visible      bool
	CreatedAt    int64
	UpdatedAt    int64
	CategoryName string
	CategorySlug string
}

// SitePage is one editable static page (terms, privacy, refunds, contact, ...).
// Only a page that is published and visible renders publicly.
type SitePage struct {
	ID        int64
	Slug      string
	Title     string
	Body      string
	Status    string
	Visible   bool
	Sort      int
	CreatedAt int64
	UpdatedAt int64
}

// Public reports whether the page may render to a visitor.
func (p SitePage) Public() bool { return p.Status == pageStatusPublished && p.Visible }

// Excerpt is the first paragraph, capped, for list views.
func (p SitePage) Excerpt() string {
	for _, line := range strings.Split(strings.TrimSpace(p.Body), "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return CleanText(t, 120)
		}
	}
	return ""
}

// Updated is the human date shown under a public page title.
func (p SitePage) Updated() string {
	if p.UpdatedAt == 0 {
		return ""
	}
	return time.Unix(p.UpdatedAt, 0).UTC().Format("2 January 2006")
}

const (
	pageStatusPublished = "published"
	pageStatusDraft     = "draft"
)

func scanHelpCategory(row interface{ Scan(...any) error }) (HelpCategory, error) {
	var c HelpCategory
	var visible int
	err := row.Scan(&c.ID, &c.Slug, &c.Name, &c.Subtitle, &c.Icon, &c.Sort, &visible, &c.CreatedAt, &c.UpdatedAt)
	c.Visible = visible != 0
	return c, err
}

// HelpCategories lists every topic in display order, optionally only visible
// ones, each with its visible FAQ count.
func (s *Store) HelpCategories(onlyVisible bool) ([]HelpCategory, error) {
	countFilter := ""
	if onlyVisible {
		countFilter = " AND f.visible=1"
	}
	q := `SELECT c.id,c.slug,c.name,c.subtitle,c.icon,c.sort,c.visible,c.created_at,c.updated_at,
		(SELECT COUNT(*) FROM help_faqs f WHERE f.category_id=c.id` + countFilter + `) FROM help_categories c`
	if onlyVisible {
		q += ` WHERE c.visible=1`
	}
	q += ` ORDER BY c.sort, c.id`
	rows, err := s.reader().Query(q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HelpCategory{}
	for rows.Next() {
		var c HelpCategory
		var visible int
		if err := rows.Scan(&c.ID, &c.Slug, &c.Name, &c.Subtitle, &c.Icon, &c.Sort, &visible, &c.CreatedAt, &c.UpdatedAt, &c.FAQCount); err != nil {
			return nil, err
		}
		c.Visible = visible != 0
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) HelpCategoryBySlug(slug string) (HelpCategory, bool, error) {
	c, err := scanHelpCategory(s.reader().QueryRow(`SELECT id,slug,name,subtitle,icon,sort,visible,created_at,updated_at FROM help_categories WHERE slug=?`, slug))
	if errors.Is(err, sql.ErrNoRows) {
		return c, false, nil
	}
	return c, err == nil, err
}

func (s *Store) HelpCategoryByID(id int64) (HelpCategory, bool, error) {
	c, err := scanHelpCategory(s.reader().QueryRow(`SELECT id,slug,name,subtitle,icon,sort,visible,created_at,updated_at FROM help_categories WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return c, false, nil
	}
	return c, err == nil, err
}

// HelpFAQs lists one category's questions, optionally only visible ones.
func (s *Store) HelpFAQs(categoryID int64, onlyVisible bool) ([]HelpFAQ, error) {
	q := `SELECT id,category_id,question,answer,sort,visible,created_at,updated_at FROM help_faqs WHERE category_id=?`
	if onlyVisible {
		q += ` AND visible=1`
	}
	q += ` ORDER BY sort, id`
	rows, err := s.reader().Query(q, categoryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanHelpFAQs(rows)
}

func scanHelpFAQs(rows *sql.Rows) ([]HelpFAQ, error) {
	out := []HelpFAQ{}
	for rows.Next() {
		var f HelpFAQ
		var visible int
		if err := rows.Scan(&f.ID, &f.CategoryID, &f.Question, &f.Answer, &f.Sort, &visible, &f.CreatedAt, &f.UpdatedAt); err != nil {
			return nil, err
		}
		f.Visible = visible != 0
		out = append(out, f)
	}
	return out, rows.Err()
}

// HelpFAQAll lists every FAQ with its category, for the admin editor.
func (s *Store) HelpFAQAll() ([]HelpFAQ, error) {
	rows, err := s.reader().Query(`SELECT f.id,f.category_id,f.question,f.answer,f.sort,f.visible,f.created_at,f.updated_at,c.name,c.slug
		FROM help_faqs f JOIN help_categories c ON c.id=f.category_id ORDER BY c.sort, c.id, f.sort, f.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HelpFAQ{}
	for rows.Next() {
		var f HelpFAQ
		var visible int
		if err := rows.Scan(&f.ID, &f.CategoryID, &f.Question, &f.Answer, &f.Sort, &visible, &f.CreatedAt, &f.UpdatedAt, &f.CategoryName, &f.CategorySlug); err != nil {
			return nil, err
		}
		f.Visible = visible != 0
		out = append(out, f)
	}
	return out, rows.Err()
}

// HelpFAQSearch matches visible questions and answers, optionally limited to
// one category. Results carry their category name for grouping.
func (s *Store) HelpFAQSearch(q string, categoryID int64) ([]HelpFAQ, error) {
	args := []any{likePattern(q), likePattern(q)}
	where := `f.visible=1 AND c.visible=1 AND (f.question LIKE ? ESCAPE '\' OR f.answer LIKE ? ESCAPE '\')`
	if categoryID > 0 {
		where += ` AND f.category_id=?`
		args = append(args, categoryID)
	}
	rows, err := s.reader().Query(`SELECT f.id,f.category_id,f.question,f.answer,f.sort,f.visible,f.created_at,f.updated_at,c.name,c.slug
		FROM help_faqs f JOIN help_categories c ON c.id=f.category_id WHERE `+where+` ORDER BY c.sort, c.id, f.sort, f.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HelpFAQ{}
	for rows.Next() {
		var f HelpFAQ
		var visible int
		if err := rows.Scan(&f.ID, &f.CategoryID, &f.Question, &f.Answer, &f.Sort, &visible, &f.CreatedAt, &f.UpdatedAt, &f.CategoryName, &f.CategorySlug); err != nil {
			return nil, err
		}
		f.Visible = visible != 0
		out = append(out, f)
	}
	return out, rows.Err()
}

// SaveHelpCategory inserts (ID 0) or updates one topic. The slug is the public
// key and must stay unique; validation runs here, not only in the handler.
func (s *Store) SaveHelpCategory(c HelpCategory) (HelpCategory, error) {
	c.Name = CleanText(c.Name, maxHelpCategoryName)
	c.Subtitle = CleanText(c.Subtitle, maxHelpSubtitle)
	c.Icon = CleanText(c.Icon, maxHelpIcon)
	c.Slug = normalizeContentSlug(c.Slug)
	if c.Slug == "" && c.Name != "" {
		c.Slug = normalizeContentSlug(c.Name)
	}
	if !validContentSlug(c.Slug) {
		return HelpCategory{}, errors.New("help topic needs a valid slug")
	}
	if c.Name == "" {
		return HelpCategory{}, errors.New("help topic needs a name")
	}
	now := time.Now().Unix()
	if c.ID > 0 {
		res, err := s.db.Exec(`UPDATE help_categories SET slug=?,name=?,subtitle=?,icon=?,visible=?,updated_at=? WHERE id=?`,
			c.Slug, c.Name, c.Subtitle, c.Icon, boolInt(c.Visible), now, c.ID)
		if err != nil {
			return HelpCategory{}, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return HelpCategory{}, ErrNotFound
		}
		got, _, err := s.HelpCategoryByID(c.ID)
		return got, err
	}
	if c.Sort == 0 {
		_ = s.db.QueryRow(`SELECT COALESCE(MAX(sort),0)+10 FROM help_categories`).Scan(&c.Sort)
	}
	res, err := s.db.Exec(`INSERT INTO help_categories(slug,name,subtitle,icon,sort,visible,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?)`,
		c.Slug, c.Name, c.Subtitle, c.Icon, c.Sort, boolInt(c.Visible), now, now)
	if err != nil {
		return HelpCategory{}, err
	}
	id, _ := res.LastInsertId()
	got, _, err := s.HelpCategoryByID(id)
	return got, err
}

// DeleteHelpCategory removes a topic and, by FK cascade, its FAQs.
func (s *Store) DeleteHelpCategory(id int64) (bool, error) {
	res, err := s.db.Exec(`DELETE FROM help_categories WHERE id=?`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *Store) SetHelpCategoryVisible(id int64, visible bool) (bool, error) {
	res, err := s.db.Exec(`UPDATE help_categories SET visible=?, updated_at=? WHERE id=?`, boolInt(visible), time.Now().Unix(), id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// moveSort swaps one row with its nearest neighbour in the given direction.
// table is chosen from a fixed set below, never from request input.
func (s *Store) moveSort(table string, id int64, up bool, scopeCol string, scopeID int64) error {
	if table != "help_categories" && table != "help_faqs" && table != "site_pages" && table != "plans" && table != "coin_packs" {
		return errors.New("bad reorder target")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	scope := ""
	args := []any{id}
	if scopeCol != "" {
		scope = " AND " + scopeCol + "=?"
		args = append(args, scopeID)
	}
	var sort int
	if err := tx.QueryRow(`SELECT sort FROM `+table+` WHERE id=?`+scope, args...).Scan(&sort); err != nil {
		return err
	}
	cmp, order := "<", "DESC"
	if !up {
		cmp, order = ">", "ASC"
	}
	var neighbour int64
	if err := tx.QueryRow(`SELECT id FROM `+table+` WHERE sort `+cmp+` ?`+scope+` ORDER BY sort `+order+` LIMIT 1`, append([]any{sort}, args[1:]...)...).Scan(&neighbour); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil // already at the edge
		}
		return err
	}
	var nSort int
	if err := tx.QueryRow(`SELECT sort FROM `+table+` WHERE id=?`, neighbour).Scan(&nSort); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE `+table+` SET sort=? WHERE id=?`, nSort, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE `+table+` SET sort=? WHERE id=?`, sort, neighbour); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) MoveHelpCategory(id int64, up bool) error {
	return s.moveSort("help_categories", id, up, "", 0)
}

func (s *Store) MoveHelpFAQ(id int64, up bool) error {
	var categoryID int64
	if err := s.db.QueryRow(`SELECT category_id FROM help_faqs WHERE id=?`, id).Scan(&categoryID); err != nil {
		return err
	}
	return s.moveSort("help_faqs", id, up, "category_id", categoryID)
}

// SaveHelpFAQ inserts or updates one question. Answer is capped and stored as
// plain text; templates escape it, so no HTML is ever trusted from here.
func (s *Store) SaveHelpFAQ(f HelpFAQ) (HelpFAQ, error) {
	f.Question = CleanText(f.Question, maxHelpQuestion)
	f.Answer = CleanText(f.Answer, maxHelpAnswer)
	if f.CategoryID <= 0 {
		return HelpFAQ{}, errors.New("FAQ needs a category")
	}
	if f.Question == "" {
		return HelpFAQ{}, errors.New("FAQ needs a question")
	}
	if _, ok, err := s.HelpCategoryByID(f.CategoryID); err != nil || !ok {
		return HelpFAQ{}, ErrNotFound
	}
	now := time.Now().Unix()
	if f.ID > 0 {
		res, err := s.db.Exec(`UPDATE help_faqs SET category_id=?,question=?,answer=?,visible=?,updated_at=? WHERE id=?`,
			f.CategoryID, f.Question, f.Answer, boolInt(f.Visible), now, f.ID)
		if err != nil {
			return HelpFAQ{}, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return HelpFAQ{}, ErrNotFound
		}
	} else {
		if f.Sort == 0 {
			_ = s.db.QueryRow(`SELECT COALESCE(MAX(sort),0)+10 FROM help_faqs WHERE category_id=?`, f.CategoryID).Scan(&f.Sort)
		}
		res, err := s.db.Exec(`INSERT INTO help_faqs(category_id,question,answer,sort,visible,created_at,updated_at) VALUES(?,?,?,?,?,?,?)`,
			f.CategoryID, f.Question, f.Answer, f.Sort, boolInt(f.Visible), now, now)
		if err != nil {
			return HelpFAQ{}, err
		}
		f.ID, _ = res.LastInsertId()
	}
	rows, err := s.reader().Query(`SELECT id,category_id,question,answer,sort,visible,created_at,updated_at FROM help_faqs WHERE id=?`, f.ID)
	if err != nil {
		return HelpFAQ{}, err
	}
	defer rows.Close()
	out, err := scanHelpFAQs(rows)
	if err != nil || len(out) == 0 {
		if err == nil {
			err = ErrNotFound
		}
		return HelpFAQ{}, err
	}
	return out[0], nil
}

func (s *Store) DeleteHelpFAQ(id int64) (bool, error) {
	res, err := s.db.Exec(`DELETE FROM help_faqs WHERE id=?`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *Store) SetHelpFAQVisible(id int64, visible bool) (bool, error) {
	res, err := s.db.Exec(`UPDATE help_faqs SET visible=?, updated_at=? WHERE id=?`, boolInt(visible), time.Now().Unix(), id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// SitePages lists every page in display order.
func (s *Store) SitePages() ([]SitePage, error) {
	rows, err := s.reader().Query(`SELECT id,slug,title,body,status,visible,sort,created_at,updated_at FROM site_pages ORDER BY sort, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SitePage{}
	for rows.Next() {
		var p SitePage
		var visible int
		if err := rows.Scan(&p.ID, &p.Slug, &p.Title, &p.Body, &p.Status, &visible, &p.Sort, &p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, err
		}
		p.Visible = visible != 0
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) SitePageBySlug(slug string) (SitePage, bool, error) {
	var p SitePage
	var visible int
	err := s.reader().QueryRow(`SELECT id,slug,title,body,status,visible,sort,created_at,updated_at FROM site_pages WHERE slug=?`, slug).
		Scan(&p.ID, &p.Slug, &p.Title, &p.Body, &p.Status, &visible, &p.Sort, &p.CreatedAt, &p.UpdatedAt)
	p.Visible = visible != 0
	if errors.Is(err, sql.ErrNoRows) {
		return p, false, nil
	}
	return p, err == nil, err
}

// SaveSitePage inserts or updates a page. An empty slug is derived from the
// title. Status must be published or draft.
func (s *Store) SaveSitePage(p SitePage) (SitePage, error) {
	p.Title = CleanText(p.Title, maxPageTitle)
	p.Body = CleanText(p.Body, maxPageBody)
	p.Slug = normalizeContentSlug(p.Slug)
	if p.Slug == "" {
		p.Slug = normalizeContentSlug(p.Title)
	}
	if !validContentSlug(p.Slug) {
		return SitePage{}, errors.New("page needs a valid slug")
	}
	if p.Title == "" {
		return SitePage{}, errors.New("page needs a title")
	}
	if p.Status != pageStatusPublished && p.Status != pageStatusDraft {
		return SitePage{}, errors.New("page status must be published or draft")
	}
	now := time.Now().Unix()
	if p.ID > 0 {
		if err := s.db.QueryRow(`SELECT sort FROM site_pages WHERE id=?`, p.ID).Scan(&p.Sort); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return SitePage{}, ErrNotFound
			}
			return SitePage{}, err
		}
		if _, err := s.db.Exec(`UPDATE site_pages SET slug=?,title=?,body=?,status=?,visible=?,updated_at=? WHERE id=?`,
			p.Slug, p.Title, p.Body, p.Status, boolInt(p.Visible), now, p.ID); err != nil {
			return SitePage{}, err
		}
	} else {
		if p.Sort == 0 {
			_ = s.db.QueryRow(`SELECT COALESCE(MAX(sort),0)+10 FROM site_pages`).Scan(&p.Sort)
		}
		res, err := s.db.Exec(`INSERT INTO site_pages(slug,title,body,status,visible,sort,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?)`,
			p.Slug, p.Title, p.Body, p.Status, boolInt(p.Visible), p.Sort, now, now)
		if err != nil {
			return SitePage{}, err
		}
		p.ID, _ = res.LastInsertId()
	}
	got, _, err := s.SitePageBySlug(p.Slug)
	return got, err
}

func (s *Store) SetSitePageVisible(id int64, visible bool) (bool, error) {
	res, err := s.db.Exec(`UPDATE site_pages SET visible=?, updated_at=? WHERE id=?`, boolInt(visible), time.Now().Unix(), id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *Store) MoveSitePage(id int64, up bool) error {
	return s.moveSort("site_pages", id, up, "", 0)
}

// DeleteSitePage removes a page permanently; handlers confirm first.
func (s *Store) DeleteSitePage(id int64) (bool, error) {
	res, err := s.db.Exec(`DELETE FROM site_pages WHERE id=?`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Default help topics and questions. They are seeded once; an admin may edit or
// delete them afterwards and the seed never comes back.
var defaultHelpCategories = []HelpCategory{
	{Slug: "payments", Name: "Payments", Subtitle: "Billing & plans", Icon: "▭", Sort: 10, Visible: true},
	{Slug: "refunds", Name: "Refunds", Subtitle: "Request a refund", Icon: "↺", Sort: 20, Visible: true},
	{Slug: "playback", Name: "Playback", Subtitle: "Video & streaming", Icon: "▶", Sort: 30, Visible: true},
	{Slug: "account", Name: "Account", Subtitle: "Profile & settings", Icon: "◉", Sort: 40, Visible: true},
	{Slug: "coins", Name: "Coins & digital items", Subtitle: "Purchases & balances", Icon: "◎", Sort: 50, Visible: true},
	{Slug: "dramas", Name: "Dramas & episodes", Subtitle: "Watching & catalogues", Icon: "▦", Sort: 60, Visible: true},
	{Slug: "promotions", Name: "Promotions & refunds", Subtitle: "Deals & policies", Icon: "◆", Sort: 70, Visible: false},
}

var defaultHelpFAQs = []struct{ Category, Question, Answer string }{
	{"payments", "What payment methods are accepted in South Africa?",
		"We accept Visa, Mastercard, Instant EFT, Capitec Pay, PayShap, Google Pay and Apple Pay."},
	{"payments", "How do I cancel my monthly subscription?",
		"Go to Profile > Membership & billing, select 'Cancel membership' and follow the prompts. Access continues until the end of the paid period."},
	{"refunds", "Can I get a refund if I cancel halfway through?",
		"Refunds are subject to our refund policy. Contact support with your order number and we will review it."},
	{"refunds", "How long does a refund take?",
		"Approved refunds usually appear on the original payment method within 3-5 business days."},
	{"playback", "Can I watch on multiple devices at once?",
		"A Yearly or Monthly membership allows streaming on up to 2 devices simultaneously."},
	{"playback", "Why does a video keep buffering?",
		"Check your connection, lower the quality in the player settings, or try another browser. If it persists, send us a message."},
	{"account", "How do I switch profiles?",
		"Open the profile picker from the header or go to the profiles page and choose who is watching."},
	{"account", "How do I make a kids profile?",
		"When you add or edit a profile, turn on the kids option. Kids profiles cannot open the admin area or paid surfaces."},
	{"coins", "Are coins refundable?",
		"Unused coins are non-refundable once content has been unlocked. If a technical failure prevents unlocking, contact support."},
	{"dramas", "How many episodes are free?",
		"The first episodes of each drama are free. The player marks which episodes are locked."},
}

var defaultSitePages = []SitePage{
	{Slug: "terms", Title: "Terms of Service", Status: pageStatusPublished, Visible: true, Sort: 10, Body: defaultTermsBody},
	{Slug: "privacy", Title: "Privacy Policy", Status: pageStatusPublished, Visible: true, Sort: 20, Body: defaultPrivacyBody},
	{Slug: "refunds", Title: "Refund & cancellation policy", Status: pageStatusPublished, Visible: true, Sort: 30, Body: defaultRefundsBody},
	{Slug: "contact", Title: "Contact details & office", Status: pageStatusPublished, Visible: true, Sort: 40, Body: defaultContactBody},
	{Slug: "about", Title: "About TokLib", Status: pageStatusPublished, Visible: true, Sort: 50, Body: defaultAboutBody},
	{Slug: "partners", Title: "Creator partner guidelines", Status: pageStatusDraft, Visible: false, Sort: 60, Body: defaultPartnersBody},
}

const defaultTermsBody = `Terms of Service
Last updated: 23 December 2026

1. Using TokLib
TokLib is a short-drama streaming service. By creating an account or watching, you agree to these terms. You must be old enough to use the service in your country, or have a parent or guardian's permission.

2. Your account
Keep your sign-in details private. You are responsible for activity on your account and for the profiles you create. A kids profile is limited on purpose: it cannot open the admin area or paid surfaces.

3. Content and access
We grant you a personal, non-transferable licence to stream content on TokLib. Do not download, record, share or resell it. Paid episodes need an active plan or pass.

4. Payments
Prices and benefits are shown before you pay. Subscriptions renew until you cancel. You can cancel at any time from your account; access continues until the end of the paid period.

5. Acceptable use
Do not abuse the service, attempt to bypass access checks, or send unlawful content through reviews or support messages.

6. Ending use
You may stop using TokLib at any time. We may suspend an account that breaks these terms.

7. Contact
Questions go through the Help & support page.`

const defaultPrivacyBody = `Privacy Policy
Last updated: 23 December 2026

What we collect
Account details from our sign-in provider, profile names, viewing progress, saved lists, reviews, and the support messages you send us.

Why we use it
To run your account, remember where you stopped watching, personalise shelves, moderate reviews, answer support tickets and keep the service secure.

What we do not store
We never store card numbers. Payments are handled by our payment provider.

Children
Kids profiles have extra limits. A parent or guardian manages them from the profiles page.

Sharing
We share data only with the service providers needed to run TokLib (sign-in, payments, hosting) and when the law requires it.

Your choices
You can edit or delete profiles, remove saved items, and contact support with any question about your data.

Contact
Use the Help & support page for any privacy request.`

const defaultRefundsBody = `Refund & cancellation policy
Last updated: 23 December 2026

1. Overview & eligibility
TokLib provides digital video streaming access. Subscriptions, passes and digital coins are generally non-refundable except where the law requires it or where we choose to make an exception.

2. Subscriptions & passes
Yearly and Monthly memberships can be cancelled at any time from your account. Access continues until the end of the current billing period. Duplicate or accidental charges must be reported within 14 days.

3. Digital coin packs
Unused coins are non-refundable once content has been unlocked. If a technical failure prevents unlocking, contact support.

4. How to request a refund
Contact support with your order number (for example TL-123456), the date and the reason. Approved refunds return to the original payment method, usually within 3-5 business days.`

const defaultContactBody = `Contact details & office
Support: the fastest way to reach us is the Help & support page. Your message becomes a tracked ticket and we reply by email.
Refunds and billing: include your order number (for example TL-123456).
Business hours: Monday to Friday, 09:00-17:00 (SAST).`

const defaultAboutBody = `About TokLib
TokLib is a short-drama streaming service: full stories, short episodes, one after the other.
Browse dramas by genre, save what you like, and pick up where you left off on any device.`

const defaultPartnersBody = `Creator partner guidelines
This page is a draft. It will cover how creators and rights holders submit dramas, how reviews are handled, and how revenue is shared.`

// EnsureContentDefaults seeds the first content release exactly once per
// database. The content_seed marker means a later admin deletion is final.
func (s *Store) EnsureContentDefaults() error {
	var seeded int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM content_seed WHERE name='content-v1'`).Scan(&seeded); err != nil {
		return err
	}
	if seeded > 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now := time.Now().Unix()
	for _, c := range defaultHelpCategories {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO help_categories(slug,name,subtitle,icon,sort,visible,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?)`,
			c.Slug, c.Name, c.Subtitle, c.Icon, c.Sort, boolInt(c.Visible), now, now); err != nil {
			return err
		}
	}
	for i, f := range defaultHelpFAQs {
		var catID int64
		if err := tx.QueryRow(`SELECT id FROM help_categories WHERE slug=?`, f.Category).Scan(&catID); err != nil {
			return fmt.Errorf("seed FAQ %q: %w", f.Question, err)
		}
		if _, err := tx.Exec(`INSERT INTO help_faqs(category_id,question,answer,sort,visible,created_at,updated_at) VALUES(?,?,?,?,1,?,?)`,
			catID, f.Question, f.Answer, (i+1)*10, now, now); err != nil {
			return err
		}
	}
	for _, p := range defaultSitePages {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO site_pages(slug,title,body,status,visible,sort,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?)`,
			p.Slug, p.Title, p.Body, p.Status, boolInt(p.Visible), p.Sort, now, now); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`INSERT INTO content_seed(name,seeded_at) VALUES('content-v1',?)`, now); err != nil {
		return err
	}
	return tx.Commit()
}
