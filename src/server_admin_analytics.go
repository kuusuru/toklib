package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Phase 7 analytics and the admin console overview.
//
// Every route here sits behind s.adminOnly, the same gate as the other /admin
// routes: a signed-in non-admin gets 403, an anonymous browser gets a redirect
// to /admin/login, and API paths get the gate's plain 404/403.
//
// The queries live in phase7_analytics_store.go and are read-only aggregates
// (bounded by a date window and/or paginated). Nothing in this file calls the
// payment provider, creates an order or touches a money path.

const (
	analyticsDaysDefault = 30
	analyticsDaysMax     = 90
	analyticsOrdersLimit = 20
)

// AdminAnalyticsView backs /admin/analytics.
type AdminAnalyticsView struct {
	Title            string
	SignedIn         bool
	Days             int
	DaysMin          int
	DaysMax          int
	Offset           int
	NextOffset       int
	PrevOffset       int
	HasNext          bool
	WindowFrom       string
	WindowTo         string
	Revenue          RevenueReport
	Users            UserReport
	Activity         ActivityReport
	Orders           []OrderRow
	OrdersTot        int64
	PlaceholderLabel string
	ShowReal         bool
	Error            string
	Notice           string
	// DaysOptions are the window presets in the picker.
	DaysOptions []int
	// Line and Area are the optional chart variants from ?line= / ?area=.
	Line string
	Area string
	// SignupLabel is the most recent day bucket, used by the summary line.
	SignupLabel string
	// OrderFrom / OrderTo bound the order rows shown on this page.
	OrderFrom int
	OrderTo   int
	// Nav is the admin console nav so analytics sits inside the console, like
	// the overview page.
	Nav []AdminNavLink
}

// LineSeries is the one series the optional line chart draws (the shared axis).
func (v *AdminAnalyticsView) LineSeries() []analyticsDay {
	switch v.Line {
	case "signups":
		return v.Users.SignupsByDay
	case "plays":
		return v.Activity.PlaysByDay
	case "saves":
		return v.Activity.ProgressByDay
	}
	return nil
}

func (v *AdminAnalyticsView) LineMax() int64 {
	switch v.Line {
	case "signups":
		return v.Users.SignupsMax()
	case "plays":
		return v.Activity.PlaysMax()
	case "saves":
		return v.Activity.ProgressMax()
	}
	return 0
}

func (v *AdminAnalyticsView) LineLabel() string {
	switch v.Line {
	case "signups":
		return "Sign-ups"
	case "plays":
		return "Plays"
	case "saves":
		return "Progress saves"
	}
	return ""
}

// AreaIsActivity reports whether the optional area variant plots activity.
func (v *AdminAnalyticsView) AreaIsActivity() bool { return v.Area == "activity" }

func clampAnalyticsDays(raw string) int {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return analyticsDaysDefault
	}
	if n < 1 {
		return 1
	}
	if n > analyticsDaysMax {
		return analyticsDaysMax
	}
	return n
}

func (s *Server) analyticsData(r *http.Request) (AdminAnalyticsView, error) {
	v := AdminAnalyticsView{
		Title: "Admin · Analytics", SignedIn: s.viewer(r).SignedIn(),
		Days: clampAnalyticsDays(r.URL.Query().Get("days")), DaysMin: 1, DaysMax: analyticsDaysMax,
		Offset:           parsePageParam(r, "offset", 0, 1000000),
		PlaceholderLabel: "Placeholder orders (test only, NOT real money)",
		DaysOptions:      []int{7, 30, 60, 90},
		Line:             optionalName(r.URL.Query().Get("line"), "signups", "plays", "saves"),
		Area:             optionalName(r.URL.Query().Get("area"), "activity"),
	}
	now := time.Now().UTC()
	rg := analyticsRangeFor(v.Days, now)
	v.WindowFrom, v.WindowTo = rg.From.Format("2006-01-02"), rg.To.Format("2006-01-02")
	var err error
	if v.Revenue, err = s.st.RevenueReport(rg); err != nil {
		return v, err
	}
	// ShowReal prints the real-revenue text only when there is a real provider
	// and at least one real paid order; otherwise the page prints a plain 0.
	v.ShowReal = v.Revenue.HasRealProvider && v.Revenue.RealPaidOrders > 0
	if v.Users, err = s.st.UserReport(rg, now); err != nil {
		return v, err
	}
	if v.Activity, err = s.st.ActivityReport(rg); err != nil {
		return v, err
	}
	if v.Orders, v.OrdersTot, err = s.st.AnalyticsOrders(analyticsOrdersLimit, v.Offset); err != nil {
		return v, err
	}
	if v.Offset+analyticsOrdersLimit < int(v.OrdersTot) {
		v.HasNext = true
		v.NextOffset = v.Offset + analyticsOrdersLimit
	}
	if v.Offset > 0 {
		v.PrevOffset = v.Offset - analyticsOrdersLimit
		if v.PrevOffset < 0 {
			v.PrevOffset = 0
		}
	}
	if len(v.Orders) > 0 {
		v.OrderFrom, v.OrderTo = int(v.Orders[0].ID), int(v.Orders[0].ID)
		for _, o := range v.Orders {
			if int(o.ID) < v.OrderFrom {
				v.OrderFrom = int(o.ID)
			}
			if int(o.ID) > v.OrderTo {
				v.OrderTo = int(o.ID)
			}
		}
	}
	if n := len(v.Users.SignupsByDay); n > 0 {
		v.SignupLabel = v.Users.SignupsByDay[n-1].Day
	}
	return v, nil
}

func (s *Server) handleAdminAnalyticsPage(w http.ResponseWriter, r *http.Request) {
	v, err := s.analyticsData(r)
	if err != nil {
		log.Printf("admin analytics: %v", err)
		v.Error = "Could not read analytics."
	}
	if c, cerr := s.st.OverviewCounts(); cerr == nil {
		v.Nav = s.adminNavLinks(c, s.adminCenterData(r))
		for i := range v.Nav {
			if v.Nav[i].Href == "/admin/analytics" {
				v.Nav[i].Current = true
			}
		}
	}
	s.render(w, "admin_analytics", v, http.StatusOK)
}

// handleAdminAnalyticsAPI is the JSON twin of /admin/analytics. It is behind the
// same admin gate and answers the same aggregates.
func (s *Server) handleAdminAnalyticsAPI(w http.ResponseWriter, r *http.Request) {
	v, err := s.analyticsData(r)
	if err != nil {
		log.Printf("admin analytics api: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "Could not read analytics."})
		return
	}
	out := map[string]any{
		"days":        v.Days,
		"window":      map[string]string{"from": v.WindowFrom, "to": v.WindowTo},
		"revenue":     v.Revenue,
		"users":       v.Users,
		"activity":    v.Activity,
		"placeholder": map[string]any{"label": v.PlaceholderLabel, "amount_minor": v.Revenue.PlaceholderSum, "orders": v.Revenue.PlaceholderCnt},
		"orders": map[string]any{
			"total": v.OrdersTot, "limit": analyticsOrdersLimit, "offset": v.Offset,
			"items": analyticsOrdersJSON(v.Orders),
		},
	}
	writeJSON(w, http.StatusOK, out)
}

// analyticsOrdersJSON renders the recent-orders list with only the fields the
// admin table shows. There is no card field because none exists.
func analyticsOrdersJSON(rows []OrderRow) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for _, o := range rows {
		out = append(out, map[string]any{
			"id": o.ID, "user_id": o.UserID, "user": o.UserMasked, "profile_id": o.ProfileID,
			"plan": o.ItemName, "amount_minor": o.AmountMinor, "currency": o.Currency,
			"amount": moneyLabel(o.AmountMinor, o.Currency), "status": o.Status, "provider": o.Provider,
			"placeholder": o.Placeholder, "created_at": o.CreatedAt, "paid_at": o.PaidAt,
		})
	}
	return out
}

// AdminOverviewView backs the single /admin overview console: one nav linking
// every subsystem, headline counts and the analytics snapshot.
type AdminOverviewView struct {
	Title        string
	SignedIn     bool
	Counts       OverviewCounts
	Center       AdminCenterData
	UsersTotal   int
	OrdersTotal  int64
	Orders       []OrderRow
	OrdersView   AdminAnalyticsView
	Revenue      RevenueReport
	ShowReal     bool
	Users        UserReport
	Activity     ActivityReport
	Days         int
	DaysMin      int
	DaysMax      int
	WindowFrom   string
	WindowTo     string
	OrderPage    int
	OrderLimit   int
	HasOrderNext bool
	OrderNextOff int
	OrderPrevOff int
	HasOrderPrev bool
	Nav          []AdminNavLink
	Flash        string
	Error        string

	// DaysOptions are the window presets in the picker.
	DaysOptions []int
	// Line is the optional line-chart series variant requested by ?line=<name>.
	Line string
	// OrderFrom / OrderTo bound the order rows shown on this page.
	OrderFrom int
	OrderTo   int
}

// AdminNavLink is one admin console nav entry: a real route and the headline
// count that belongs to it (0 means none is shown).
type AdminNavLink struct {
	Group   string
	Label   string
	Href    string
	Count   int64
	Note    string
	Current bool
	// Badge is an optional urgency hint ("Open", "3 pending"). Empty when none.
	Badge string
}

// adminNavLinks is the single admin nav. Every subsystem route sits in this
// list, so the overview page, the nav template and the /admin/api/overview JSON
// all read from one place.
func (s *Server) adminNavLinks(c OverviewCounts, center AdminCenterData) []AdminNavLink {
	links := []AdminNavLink{
		{Group: "Overview", Label: "Overview", Href: "/admin/overview", Note: "Headline counts and links to every subsystem"},
		{Group: "Analytics", Label: "Analytics", Href: "/admin/analytics", Note: "Revenue, users, orders and activity"},
		{Group: "Catalog", Label: "Genres", Href: "/admin/genres", Count: int64(center.GenreCount), Note: "Genre editor and reorder"},
		{Group: "Catalog", Label: "Dramas & feed", Href: "/admin/feed", Note: "TikTok feed and drama catalog"},
		{Group: "Catalog", Label: "Quality gate (HQ)", Href: "/admin/hq", Note: "Episode quality checks"},
		{Group: "Commerce", Label: "Plans & passes", Href: "/admin/plans", Count: c.Plans, Note: "Subscriptions, 30-day pass, prices"},
		{Group: "Commerce", Label: "Coin packs", Href: "/admin/coins", Count: c.CoinPacks, Note: "Coin packs (coins off)"},
		{Group: "Commerce", Label: "Orders & receipts", Href: "/admin/orders", Count: c.Orders, Note: "Every order, receipt and entitlement"},
		{Group: "People", Label: "Users & profiles", Href: "/admin", Count: c.Users, Note: fmt.Sprintf("%d profiles, %d kids", c.Profiles, c.KidsProfiles)},
		{Group: "People", Label: "Reviews", Href: "/admin/reviews", Count: int64(center.ReviewPending), Note: "Reviews waiting to be checked"},
		{Group: "Support", Label: "Support inbox", Href: "/admin/support", Count: c.SupportOpen, Note: "Open tickets waiting for a reply"},
		{Group: "Support", Label: "Help & FAQ", Href: "/admin/help", Count: c.HelpFAQs, Note: "Help topics and answers"},
		{Group: "Support", Label: "Legal & pages", Href: "/admin/pages", Count: c.Pages, Note: "Terms, privacy, refunds, contact, about"},
		{Group: "System", Label: "Settings", Href: "/admin/settings", Note: "Where each setting is changed"},
		{Group: "System", Label: "Audit log", Href: "/admin#audit", Count: c.AuditRows, Note: "Who changed what"},
		{Group: "System", Label: "Worker sign-in", Href: "/admin", Note: "TikTok sign-in and worker state"},
		{Group: "System", Label: "Open app", Href: "/", Note: "Leave the admin area"},
	}
	// Quiet urgency hints, set from the headline counts: an open support inbox
	// and a pending review queue are the two things that wait on someone.
	for i := range links {
		switch links[i].Href {
		case "/admin/support":
			if c.SupportOpen > 0 {
				links[i].Badge = fmt.Sprintf("%d open", c.SupportOpen)
			}
		case "/admin/reviews":
			if center.ReviewPending > 0 {
				links[i].Badge = fmt.Sprintf("%d pending", center.ReviewPending)
			}
		}
	}
	return links
}

func (s *Server) overviewData(r *http.Request, withConsole bool) AdminOverviewView {
	v := AdminOverviewView{
		Title: "Admin · Overview", SignedIn: s.viewer(r).SignedIn(),
		Days: clampAnalyticsDays(r.URL.Query().Get("days")), DaysMin: 1, DaysMax: analyticsDaysMax,
		OrderPage: parsePageParam(r, "orders_offset", 0, 1000000), OrderLimit: analyticsOrdersLimit,
		DaysOptions: []int{7, 30, 60, 90},
		Line:        optionalName(r.URL.Query().Get("line"), "signups", "plays", "saves"),
	}
	now := time.Now().UTC()
	rg := analyticsRangeFor(v.Days, now)
	v.WindowFrom, v.WindowTo = rg.From.Format("2006-01-02"), rg.To.Format("2006-01-02")
	center := s.adminCenterData(r)
	v.Center = center
	var err error
	if v.Counts, err = s.st.OverviewCounts(); err != nil {
		return v
	}
	if v.Revenue, err = s.st.RevenueReport(rg); err != nil {
		v.Error = "Could not read revenue."
	}
	v.ShowReal = v.Revenue.HasRealProvider && v.Revenue.RealPaidOrders > 0
	if v.Users, err = s.st.UserReport(rg, now); err != nil {
		v.Error = "Could not read users."
	}
	if v.Activity, err = s.st.ActivityReport(rg); err != nil {
		v.Error = "Could not read activity."
	}
	if v.Orders, v.OrdersTotal, err = s.st.AnalyticsOrders(analyticsOrdersLimit, v.OrderPage); err != nil {
		v.Error = "Could not read orders."
	}
	v.OrdersView = AdminAnalyticsView{Orders: v.Orders, OrdersTot: v.OrdersTotal}
	if v.OrderPage+analyticsOrdersLimit < int(v.OrdersTotal) {
		v.HasOrderNext = true
		v.OrderNextOff = v.OrderPage + analyticsOrdersLimit
	}
	if v.OrderPage > 0 {
		v.HasOrderPrev = true
		v.OrderPrevOff = v.OrderPage - analyticsOrdersLimit
		if v.OrderPrevOff < 0 {
			v.OrderPrevOff = 0
		}
	}
	if len(v.Orders) > 0 {
		v.OrderFrom, v.OrderTo = int(v.Orders[0].ID), int(v.Orders[0].ID)
		for _, o := range v.Orders {
			if int(o.ID) < v.OrderFrom {
				v.OrderFrom = int(o.ID)
			}
			if int(o.ID) > v.OrderTo {
				v.OrderTo = int(o.ID)
			}
		}
	}
	v.Nav = s.adminNavLinks(v.Counts, center)
	for i := range v.Nav {
		if v.Nav[i].Href == "/admin/overview" {
			v.Nav[i].Current = true
		}
	}
	if withConsole {
		switch r.URL.Query().Get("error") {
		case "settings":
			v.Error = "That settings page has moved: use the Settings link in the nav."
		}
	}
	return v
}

// handleAdminOverviewPage is the single /admin overview console: every admin
// subsystem in one nav and the headline counts up top.
func (s *Server) handleAdminOverviewPage(w http.ResponseWriter, r *http.Request) {
	v := s.overviewData(r, true)
	s.render(w, "admin_overview", v, http.StatusOK)
}

// handleAdminOverviewAPI is the JSON twin for the overview console.
func (s *Server) handleAdminOverviewAPI(w http.ResponseWriter, r *http.Request) {
	v := s.overviewData(r, false)
	links := make([]map[string]any, 0, len(v.Nav))
	for _, l := range v.Nav {
		links = append(links, map[string]any{"group": l.Group, "label": l.Label, "href": l.Href, "count": l.Count, "note": l.Note})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"window": map[string]any{"from": v.WindowFrom, "to": v.WindowTo, "days": v.Days},
		"counts": map[string]any{
			"users": v.Counts.Users, "profiles": v.Counts.Profiles, "kids_profiles": v.Counts.KidsProfiles,
			"sessions": v.Counts.Sessions, "orders": v.Counts.Orders, "paid_orders": v.Counts.PaidOrders,
			"placeholder_orders": v.Counts.Placeholder, "paid_amount_minor": v.Counts.PaidAmount,
			"plans": v.Counts.Plans, "coin_packs": v.Counts.CoinPacks, "support_open": v.Counts.SupportOpen,
			"help_topics": v.Counts.HelpTopics, "help_faqs": v.Counts.HelpFAQs, "pages": v.Counts.Pages,
			"audit_rows": v.Counts.AuditRows,
		},
		"revenue":  v.Revenue,
		"users":    v.Users,
		"activity": v.Activity,
		"orders":   map[string]any{"total": v.OrdersTotal, "limit": v.OrderLimit, "offset": v.OrderPage, "items": analyticsOrdersJSON(v.Orders)},
		"nav":      links,
	})
}

// AdminSettingsView backs /admin/settings. The settings panels (translation,
// player UX, paywall, shelf, access) moved onto the single /admin overview
// console, so this page is one panel of links and the overview carries the
// forms. It never writes anything by itself.
type AdminSettingsView struct {
	Title    string
	SignedIn bool
	Nav      []AdminNavLink
	Notice   string
	Error    string
	Groups   []adminSettingsGroup
	// GroupsAudit is the read-only hint that audit entries are on the dashboard.
	SettingsOpen map[string]bool
}

// adminSettingsGroup is one settings group on /admin/settings: the link to
// where it is edited and the panels that live there.
type adminSettingsGroup struct {
	Name  string
	Note  string
	Href  string
	Link  string
	Items []string
}

func (s *Server) handleAdminSettingsPage(w http.ResponseWriter, r *http.Request) {
	v := AdminSettingsView{Title: "Admin · Settings", SignedIn: s.viewer(r).SignedIn()}
	v.Notice, v.Error = adminFlash(r.URL.Query().Get("saved"), r.URL.Query().Get("error"))
	c, _ := s.st.OverviewCounts()
	v.Nav = s.adminNavLinks(c, s.adminCenterData(r))
	for i := range v.Nav {
		if v.Nav[i].Href == "/admin/settings" {
			v.Nav[i].Current = true
		}
	}
	// Entries that only land on the admin dashboard heading, which is the same
	// page as Users & worker, are marked open so the list does not show a
	// button that only repeats a link already in the subsystem directory.
	v.SettingsOpen = map[string]bool{"/admin#settings": true}
	v.Groups = []adminSettingsGroup{
		{Name: "Translation & AI queue", Note: "Languages, subtitle lines and the translation queue.", Href: "/admin#settings", Link: "Open on the admin dashboard", Items: []string{"Languages", "Translation queue"}},
		{Name: "Player UX", Note: "Playback controls and how episodes advance.", Href: "/admin#settings", Link: "Open on the admin dashboard", Items: []string{"Player controls"}},
		{Name: "Paywall & shelf", Note: "Free episode limits and which shelf appears on the home screen.", Href: "/admin#settings", Link: "Open on the admin dashboard", Items: []string{"Paywall", "Home shelf"}},
		{Name: "Plans & prices", Note: "Subscription plans, the 30-day pass and coin pack prices.", Href: "/admin/plans", Link: "Open plans", Items: []string{"Plans and prices", "Coin packs"}},
		{Name: "Orders", Note: "Every checkout attempt and its receipt. Read-only here.", Href: "/admin/orders", Link: "Open orders", Items: []string{"Orders", "Receipts"}},
	}
	s.render(w, "admin_settings", v, http.StatusOK)
}

// analyticsDayCount is the series value a bar chart plots for one day: the
// count, or the stored amount when the series is money.
func analyticsDayCount(d analyticsDay, amount bool) int64 {
	if amount {
		return d.Amount
	}
	return d.Count
}

// analyticsBarWidth is the bar width, as a whole percent of the series peak,
// floored to the nearest whole percent. Zero stays zero.
func analyticsBarWidth(v, max int64) int {
	return analyticsPercent(v, max)
}

// linePoints turns a day series into SVG polyline points on a 600x120 box
// (baseline y=116, peak y=6). Values are clamped to the peak so a series that
// shares another series' peak can never leave the box.
func linePoints(days []analyticsDay, max int64) string {
	var b strings.Builder
	n := len(days)
	for i, d := range days {
		x := 0.0
		if n > 1 {
			x = float64(i) * 600.0 / float64(n-1)
		}
		v := float64(d.Count)
		if v > float64(max) {
			v = float64(max)
		}
		y := 116.0
		if max > 0 {
			y = 116.0 - v/float64(max)*110.0
		}
		if i > 0 {
			b.WriteByte(' ')
		}
		fmt.Fprintf(&b, "%.1f,%.1f", x, y)
	}
	return b.String()
}

// areaPoints is linePoints with the baseline closed, for the filled chart.
func areaPoints(days []analyticsDay, max int64) string {
	pts := linePoints(days, max)
	if pts == "" {
		return "0,119 600,119"
	}
	return pts + " 600,119 0,119"
}

// maxInt is the template helper behind chart bar floor widths (max 3 pct).
func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// analyticsBar has a floor of 3% so a non-zero day is still visible next to a
// peak much bigger than it.
func analyticsBarVisible(v, max int64) bool { return v > 0 && max > 0 }

// RealDaysMax is the peak real-revenue day in the primary currency, for the
// bar chart scale.
func (r RevenueReport) RealDaysMax() int64 {
	var max int64
	for _, d := range r.RealDays {
		if d.Amount > max {
			max = d.Amount
		}
	}
	return max
}

// hasCount reports whether any row in the day series is non-zero.
func daysHaveCount(days []analyticsDay, amount bool) bool {
	for _, d := range days {
		if analyticsDayCount(d, amount) > 0 {
			return true
		}
	}
	return false
}

// overviewDaysMax is the largest window the overview picker offers (the same
// cap as the analytics page).
const overviewDaysMax = analyticsDaysMax

// optionalName returns raw when it is one of the allowed variant names, else
// empty. Unknown values are ignored, never echoed.
func optionalName(raw string, names ...string) string {
	for _, n := range names {
		if raw == n {
			return n
		}
	}
	return ""
}

// templateCurrent is the href of the page's own nav entry, if the view carries
// a Nav list (overview, analytics, settings). Other admin pages render the
// same rail without a current item, which was the behaviour before the pass.
func templateCurrent(data any) string {
	switch v := data.(type) {
	case AdminOverviewView:
		for _, l := range v.Nav {
			if l.Current {
				return l.Href
			}
		}
	case AdminAnalyticsView:
		for _, l := range v.Nav {
			if l.Current {
				return l.Href
			}
		}
	case AdminSettingsView:
		for _, l := range v.Nav {
			if l.Current {
				return l.Href
			}
		}
	}
	return ""
}

// visibleNav hides the entry for the page you are already on.
func visibleNav(nav []AdminNavLink) []AdminNavLink {
	out := make([]AdminNavLink, 0, len(nav))
	for _, n := range nav {
		if !n.Current {
			out = append(out, n)
		}
	}
	return out
}

// adminAnalyticsJSONMarshal is used by tests and the API to prove the payload
// has no card field anywhere.
func adminAnalyticsJSONMarshal(v any) ([]byte, error) { return json.Marshal(v) }

// analyticsPercent returns a whole percent 0..100 for chart bars. A zero total
// is 0, never NaN.
func analyticsPercent(v, max int64) int {
	if max <= 0 || v <= 0 {
		return 0
	}
	p := int(v * 100 / max)
	if p > 100 {
		p = 100
	}
	return p
}

// Label is the stored paid total in one currency (real plus placeholder).
func (c analyticsCurrency) Label() string { return moneyLabel(c.Amount, c.Currency) }

// RealLabel is the real (non-placeholder) paid total in one currency.
func (c analyticsCurrency) RealLabel() string { return moneyLabel(c.RealAmount, c.Currency) }

// PlaceholderLabel is the placeholder (test-order) paid total in one currency.
func (c analyticsCurrency) PlaceholderLabel() string {
	return moneyLabel(c.PlaceholderAmount, c.Currency)
}

// Label is one plan row's stored paid total across real and placeholder orders.
func (p PlanRevenue) Label() string { return moneyLabel(p.AmountMinor, p.Currency) }

// RealLabel is one plan row's real (non-placeholder) paid total.
func (p PlanRevenue) RealLabel() string { return moneyLabel(p.RealAmount, p.Currency) }

// PlaceholderLabel is one plan row's placeholder (test-order) paid total.
func (p PlanRevenue) PlaceholderLabel() string {
	return moneyLabel(p.PlaceholderAmount, p.Currency)
}

// AmountLabel formats one order row's stored amount.
func (o OrderRow) AmountLabel() string { return moneyLabel(o.AmountMinor, o.Currency) }

// IsPlaceholder marks test orders visibly in the order list.
func (o OrderRow) IsPlaceholder() bool { return o.Placeholder }

// StatusClass maps an order status to the statuspill style.
func (o OrderRow) StatusClass() string {
	switch o.Status {
	case "paid":
		return "status-resolved"
	case "pending":
		return "status-pending"
	case "failed", "declined", "cancelled":
		return "status-closed"
	}
	return "status-open"
}

// DayLabel returns just the month-day part for compact chart labels.
func (d analyticsDay) Label() string {
	if len(d.Day) == 10 {
		return d.Day[5:]
	}
	return d.Day
}

// WhenText is the order time in UTC, the timezone the analytics window uses,
// so a row and the window header never disagree by two hours.
func (o OrderRow) WhenText() string {
	return time.Unix(o.CreatedAt, 0).UTC().Format("2006-01-02 15:04") + " UTC"
}

// AmountText is a day bucket's amount in the given currency. The revenue chart
// uses one currency at a time (the first in the window); other currencies stay
// in the table.
func (d analyticsDay) AmountText(cur string) string { return moneyLabel(d.Amount, cur) }

// SignupsMax returns the tallest sign-up day, for bar widths.
func (u UserReport) SignupsMax() int64 { return maxSeries(u.SignupsByDay, false) }

// PlaysMax returns the tallest play day.
func (a ActivityReport) PlaysMax() int64 { return maxSeries(a.PlaysByDay, false) }

// ProgressMax returns the tallest progress day.
func (a ActivityReport) ProgressMax() int64 { return maxSeries(a.ProgressByDay, false) }

func maxSeries(days []analyticsDay, amount bool) int64 {
	var m int64
	for _, d := range days {
		v := d.Count
		if amount {
			v = d.Amount
		}
		if v > m {
			m = v
		}
	}
	return m
}

// PrimaryCurrency is the first currency in the window (empty when no paid order).
func (r RevenueReport) PrimaryCurrency() string {
	if len(r.ByCurrency) > 0 {
		return r.ByCurrency[0].Currency
	}
	return ""
}

// ShowAmounts is true when the revenue chart should plot money at all. With
// only placeholder orders the chart stays at zero: test orders are never drawn
// as revenue.
func (r RevenueReport) ShowAmounts() bool { return r.HasRealProvider }

// RealRevenueText is the real-revenue line: the real (non-placeholder) paid
// totals per currency. On the placeholder-only provider, and whenever every
// order in the window is a test order, it is a plain "R0".
func (r RevenueReport) RealRevenueText() string {
	if len(r.ByCurrency) == 0 || r.RealPaidOrders == 0 {
		if cur := r.PrimaryCurrency(); cur != "" {
			return moneyLabel(0, cur)
		}
		return "R0"
	}
	parts := make([]string, 0, len(r.ByCurrency))
	for _, c := range r.ByCurrency {
		if c.RealOrders > 0 {
			parts = append(parts, moneyLabel(c.RealAmount, c.Currency))
		}
	}
	if len(parts) == 0 {
		return "R0"
	}
	return strings.Join(parts, " + ")
}

// PlaceholderText is the separate test-order line.
func (r RevenueReport) PlaceholderText() string {
	if r.PlaceholderCnt == 0 {
		return "0 placeholder orders"
	}
	return fmt.Sprintf("%d placeholder order(s), %s held for testing", r.PlaceholderCnt, r.PlaceholderMoneyText())
}

// PlaceholderMoneyText lists the placeholder amount per currency in the window.
func (r RevenueReport) PlaceholderMoneyText() string {
	if r.PlaceholderCnt == 0 {
		return "0"
	}
	parts := []string{}
	for _, c := range r.ByCurrency {
		if c.PlaceholderOrders > 0 {
			parts = append(parts, moneyLabel(c.PlaceholderAmount, c.Currency))
		}
	}
	if len(parts) == 0 {
		return "0"
	}
	return strings.Join(parts, " + ")
}
