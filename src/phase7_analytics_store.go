package main

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Phase 7 analytics store. Every query here is a read-only aggregate over the
// tables that already exist: orders (server-stored amounts only), users,
// profiles, sessions, progress, play_events and drama_catalog. Nothing in this
// file writes to payments, plans, coin packs, receipts or entitlements, and no
// method here touches the money path.
//
// Where the numbers come from:
//   - Revenue: orders where status='paid', grouped by UTC day of paid_at and by
//     plan_id. The amount is the order's stored amount_minor/currency. Orders whose
//     provider is 'placeholder' are counted separately (placeholder_orders) and
//     never mixed into real revenue. A declined/failed/pending order is not paid
//     and counts for nothing.
//   - Users: users.created_at by UTC day; profiles split by is_kids; active users
//     are distinct profiles with a progress row updated in the last 30 days, plus
//     distinct profiles holding a live session (unrevoked, unexpired).
//   - Orders list: orders joined to the user and the plan/coin-pack name, newest
//     first, paginated. The orders table has no card column and never did.
//   - Activity: play_events(drama_id, played_at) is the play log written by
//     RecordPlay; progress rows are the saved playback positions. Top dramas by
//     views read drama_catalog.views, the lifetime view count the catalog stores.

// analyticsDay is one local-day bucket in a series. Day is the UTC date "2006-01-02".
type analyticsDay struct {
	Day    string `json:"day"`
	Amount int64  `json:"amount_minor"`
	Count  int64  `json:"count"`
}

// analyticsCurrency is one currency's paid orders. Minor units are never added
// across currencies.
type analyticsCurrency struct {
	Currency          string `json:"currency"`
	Amount            int64  `json:"amount_minor"`
	Orders            int64  `json:"orders"`
	RealAmount        int64  `json:"real_amount_minor"`
	RealOrders        int64  `json:"real_orders"`
	PlaceholderAmount int64  `json:"placeholder_amount_minor"`
	PlaceholderOrders int64  `json:"placeholder_orders"`
}

// PlanRevenue is one plan's paid orders in one currency, plus how many of the
// paid orders came from the placeholder provider so they can be shown apart.
type PlanRevenue struct {
	PlanID            int64  `json:"plan_id"`
	PlanName          string `json:"plan_name"`
	Currency          string `json:"currency"`
	AmountMinor       int64  `json:"amount_minor"`
	PaidOrders        int64  `json:"paid_orders"`
	RealAmount        int64  `json:"real_amount_minor"`
	RealOrders        int64  `json:"real_orders"`
	PlaceholderAmount int64  `json:"placeholder_amount_minor"`
	PlaceholderCnt    int64  `json:"placeholder_paid_orders"`
}

// RevenueReport is the /admin/analytics revenue panel data.
type RevenueReport struct {
	Days            []analyticsDay      `json:"days"`
	RealDays        []analyticsDay      `json:"real_days"`
	ByCurrency      []analyticsCurrency `json:"by_currency"`
	ByPlan          []PlanRevenue       `json:"by_plan"`
	PlaceholderSum  int64               `json:"placeholder_amount_minor"`
	PlaceholderCnt  int64               `json:"placeholder_orders"`
	RealPaidOrders  int64               `json:"real_paid_orders"`
	HasRealProvider bool                `json:"has_real_provider"`
}

// UserReport is the users panel: sign-ups by day, profile split, active count.
type UserReport struct {
	SignupsByDay   []analyticsDay `json:"signups_by_day"`
	SignupsTotal   int64          `json:"signups_total"`
	Profiles       int64          `json:"profiles"`
	KidsProfiles   int64          `json:"kids_profiles"`
	NormalProfiles int64          `json:"normal_profiles"`
	Active30d      int64          `json:"active_30d"`
	ActiveSessions int64          `json:"active_sessions"`
}

// OrderRow is one line in the recent orders list. No card field exists on
// purpose: the schema has nowhere to store one.
type OrderRow struct {
	ID          int64
	UserID      int64
	UserMasked  string
	ProfileID   int64
	ItemName    string
	AmountMinor int64
	Currency    string
	Status      string
	Provider    string
	Placeholder bool
	CreatedAt   int64
	PaidAt      int64
}

// ActivityReport is the plays/progress panel.
type ActivityReport struct {
	PlaysByDay    []analyticsDay `json:"plays_by_day"`
	ProgressByDay []analyticsDay `json:"progress_by_day"`
	PlaysTotal    int64          `json:"plays_total"`
	ProgressTotal int64          `json:"progress_total"`
	TopDramas     []TopDramaRow  `json:"top_dramas"`
}

// TopDramaRow is one line of the top-dramas list. Plays counts play_events in
// the window; Views is the catalog's lifetime view count.
type TopDramaRow struct {
	DramaID string
	Title   string
	TitleEn string
	Plays   int64
	Views   int64
	Likes   int64
}

// DisplayTitle prefers the English title a translation stored, so a top-drama
// line matches the public title. On the base schema title_en always exists
// (OpenStore adds the column), so the column is safe to read here.
func (r TopDramaRow) DisplayTitle() string {
	if r.TitleEn != "" {
		return r.TitleEn
	}
	if r.Title != "" {
		return r.Title
	}
	return r.DramaID
}

// analyticsRange is a date window in whole UTC days, both ends inclusive.
type analyticsRange struct {
	From time.Time
	To   time.Time
	Days int
}

func (rg analyticsRange) fromUnix() int64 { return rg.From.Unix() }
func (rg analyticsRange) toUnix() int64   { return rg.To.Unix() }

// analyticsRangeFor builds the window ending today (UTC) and going back days-1.
func analyticsRangeFor(days int, now time.Time) analyticsRange {
	if days < 1 {
		days = 1
	}
	if days > 90 {
		days = 90
	}
	now = now.UTC()
	to := time.Date(now.Year(), now.Month(), now.Day(), 23, 59, 59, 0, time.UTC)
	from := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -(days - 1))
	return analyticsRange{From: from, To: to, Days: days}
}

func (rg analyticsRange) dayKeys() []string {
	out := make([]string, 0, rg.Days)
	for i := 0; i < rg.Days; i++ {
		out = append(out, rg.From.AddDate(0, 0, i).Format("2006-01-02"))
	}
	return out
}

// fillDays returns one bucket per day in the window, zero-filled.
func fillDays(keys []string, got map[string][2]int64) []analyticsDay {
	out := make([]analyticsDay, 0, len(keys))
	for _, k := range keys {
		v := got[k]
		out = append(out, analyticsDay{Day: k, Amount: v[0], Count: v[1]})
	}
	return out
}

// placeholderProvider is the only provider the base offers. Paid orders from
// it are test orders, never real income.
const placeholderProvider = "placeholder"

// RevenueReport aggregates paid orders by UTC day and by plan. It reads the
// stored amount_minor only. Every dimension splits paid orders twice: the real
// (non-placeholder) part and the placeholder part in separate columns, so a
// test order can never add to the real-money figure, even after a real provider
// exists. A pending, failed, cancelled or refunded order is not paid and
// counts for nothing.
func (s *Store) RevenueReport(rg analyticsRange) (RevenueReport, error) {
	var rep RevenueReport
	keys := rg.dayKeys()
	days := make(map[string][2]int64)

	// One grouped read per dimension: per currency, per day, per plan.
	crows, err := s.reader().Query(`SELECT currency,
		SUM(CASE WHEN provider=? THEN amount_minor ELSE 0 END),
		SUM(CASE WHEN provider=? THEN 1 ELSE 0 END),
		SUM(CASE WHEN provider<>? THEN amount_minor ELSE 0 END),
		SUM(CASE WHEN provider<>? THEN 1 ELSE 0 END)
		FROM orders WHERE status='paid' AND paid_at>=? AND paid_at<=?
		GROUP BY currency ORDER BY currency`, placeholderProvider, placeholderProvider, placeholderProvider, placeholderProvider, rg.fromUnix(), rg.toUnix())
	if err != nil {
		return rep, err
	}
	defer crows.Close()
	for crows.Next() {
		var c analyticsCurrency
		if err := crows.Scan(&c.Currency, &c.PlaceholderAmount, &c.PlaceholderOrders, &c.RealAmount, &c.RealOrders); err != nil {
			return rep, err
		}
		c.Amount = c.RealAmount + c.PlaceholderAmount
		c.Orders = c.RealOrders + c.PlaceholderOrders
		rep.PlaceholderSum += c.PlaceholderAmount
		rep.PlaceholderCnt += c.PlaceholderOrders
		rep.RealPaidOrders += c.RealOrders
		rep.ByCurrency = append(rep.ByCurrency, c)
	}
	if err := crows.Err(); err != nil {
		return rep, err
	}

	drows, err := s.reader().Query(`SELECT strftime('%Y-%m-%d', paid_at, 'unixepoch') AS d,
		SUM(CASE WHEN provider<>? THEN amount_minor ELSE 0 END),
		SUM(CASE WHEN provider<>? THEN 1 ELSE 0 END),
		SUM(CASE WHEN provider=? THEN amount_minor ELSE 0 END),
		SUM(CASE WHEN provider=? THEN 1 ELSE 0 END)
		FROM orders WHERE status='paid' AND paid_at>=? AND paid_at<=?
		GROUP BY d ORDER BY d`, placeholderProvider, placeholderProvider, placeholderProvider, placeholderProvider, rg.fromUnix(), rg.toUnix())
	if err != nil {
		return rep, err
	}
	defer drows.Close()
	realDays := map[string][2]int64{}
	for drows.Next() {
		var d string
		var sum, cnt, phSum, phCnt int64
		if err := drows.Scan(&d, &sum, &cnt, &phSum, &phCnt); err != nil {
			return rep, err
		}
		// The day buckets carry the stored total, placeholder included. The chart
		// reads RealDays, so placeholder-only days stay at zero there.
		days[d] = [2]int64{sum + phSum, cnt + phCnt}
		realDays[d] = [2]int64{sum, cnt}
	}
	if err := drows.Err(); err != nil {
		return rep, err
	}
	rep.Days = fillDays(keys, days)
	rep.RealDays = fillDays(keys, realDays)

	prow, err := s.reader().Query(`SELECT o.plan_id, COALESCE(p.name,''), o.currency,
		SUM(CASE WHEN o.provider<>? THEN o.amount_minor ELSE 0 END),
		SUM(CASE WHEN o.provider<>? THEN 1 ELSE 0 END),
		SUM(CASE WHEN o.provider=? THEN o.amount_minor ELSE 0 END),
		SUM(CASE WHEN o.provider=? THEN 1 ELSE 0 END)
		FROM orders o LEFT JOIN plans p ON p.id=o.plan_id
		WHERE o.status='paid' AND o.paid_at>=? AND o.paid_at<=?
		GROUP BY o.plan_id, o.currency ORDER BY SUM(o.amount_minor) DESC, o.plan_id`,
		placeholderProvider, placeholderProvider, placeholderProvider, placeholderProvider, rg.fromUnix(), rg.toUnix())
	if err != nil {
		return rep, err
	}
	defer prow.Close()
	for prow.Next() {
		var pr PlanRevenue
		if err := prow.Scan(&pr.PlanID, &pr.PlanName, &pr.Currency, &pr.RealAmount, &pr.RealOrders, &pr.PlaceholderAmount, &pr.PlaceholderCnt); err != nil {
			return rep, err
		}
		if pr.PlanName == "" {
			pr.PlanName = fmt.Sprintf("plan #%d", pr.PlanID)
		}
		pr.AmountMinor = pr.RealAmount + pr.PlaceholderAmount
		pr.PaidOrders = pr.RealOrders + pr.PlaceholderCnt
		rep.ByPlan = append(rep.ByPlan, pr)
	}
	if err := prow.Err(); err != nil {
		return rep, err
	}
	rep.HasRealProvider = rep.RealPaidOrders > 0
	return rep, nil
}

// UserReport counts sign-ups by day, the kids/normal profile split and active
// users (distinct profiles with saved progress in 30 days plus live sessions).
func (s *Store) UserReport(rg analyticsRange, now time.Time) (UserReport, error) {
	var rep UserReport
	keys := rg.dayKeys()
	days := map[string][2]int64{}
	rows, err := s.reader().Query(`SELECT strftime('%Y-%m-%d', created_at, 'unixepoch') AS d, COUNT(*)
		FROM users WHERE created_at>=? AND created_at<=? GROUP BY d`, rg.fromUnix(), rg.toUnix())
	if err != nil {
		return rep, err
	}
	defer rows.Close()
	for rows.Next() {
		var d string
		var n int64
		if err := rows.Scan(&d, &n); err != nil {
			return rep, err
		}
		days[d] = [2]int64{0, n}
		rep.SignupsTotal += n
	}
	if err := rows.Err(); err != nil {
		return rep, err
	}
	rep.SignupsByDay = fillDays(keys, days)

	if err := s.reader().QueryRow(`SELECT COUNT(*), COALESCE(SUM(CASE WHEN is_kids=1 THEN 1 ELSE 0 END),0) FROM profiles`).
		Scan(&rep.Profiles, &rep.KidsProfiles); err != nil {
		return rep, err
	}
	rep.NormalProfiles = rep.Profiles - rep.KidsProfiles

	since := now.UTC().AddDate(0, 0, -30).Unix()
	if err := s.reader().QueryRow(`SELECT COUNT(DISTINCT profile_id) FROM progress WHERE updated_at>=?`, since).Scan(&rep.Active30d); err != nil {
		return rep, err
	}
	if err := s.reader().QueryRow(`SELECT COUNT(DISTINCT profile_id) FROM sessions WHERE revoked_at=0 AND expires_at>? AND profile_id>0`, now.Unix()).Scan(&rep.ActiveSessions); err != nil {
		return rep, err
	}
	return rep, nil
}

// ActivityReport counts plays and progress events per UTC day in the window and
// lists the top dramas by play count in the window, with the catalog's lifetime
// view count beside it.
func (s *Store) ActivityReport(rg analyticsRange) (ActivityReport, error) {
	var rep ActivityReport
	keys := rg.dayKeys()
	plays := map[string][2]int64{}
	rows, err := s.reader().Query(`SELECT strftime('%Y-%m-%d', played_at, 'unixepoch') AS d, COUNT(*)
		FROM play_events WHERE played_at>=? AND played_at<=? GROUP BY d`, rg.fromUnix(), rg.toUnix())
	if err != nil {
		return rep, err
	}
	defer rows.Close()
	for rows.Next() {
		var d string
		var n int64
		if err := rows.Scan(&d, &n); err != nil {
			return rep, err
		}
		plays[d] = [2]int64{0, n}
		rep.PlaysTotal += n
	}
	if err := rows.Err(); err != nil {
		return rep, err
	}
	rep.PlaysByDay = fillDays(keys, plays)

	prog := map[string][2]int64{}
	prows, err := s.reader().Query(`SELECT strftime('%Y-%m-%d', updated_at, 'unixepoch') AS d, COUNT(*)
		FROM progress WHERE updated_at>=? AND updated_at<=? GROUP BY d`, rg.fromUnix(), rg.toUnix())
	if err != nil {
		return rep, err
	}
	defer prows.Close()
	for prows.Next() {
		var d string
		var n int64
		if err := prows.Scan(&d, &n); err != nil {
			return rep, err
		}
		prog[d] = [2]int64{0, n}
		rep.ProgressTotal += n
	}
	if err := prows.Err(); err != nil {
		return rep, err
	}
	rep.ProgressByDay = fillDays(keys, prog)

	top, err := s.reader().Query(`SELECT e.drama_id, COALESCE(c.title,''), COALESCE(c.title_en,''), COUNT(*) AS plays, COALESCE(c.views,0),
		COALESCE((SELECT COUNT(*) FROM drama_likes l WHERE l.drama_id=e.drama_id),0) AS likes
		FROM play_events e LEFT JOIN drama_catalog c ON c.id=e.drama_id
		WHERE e.played_at>=? AND e.played_at<=?
		GROUP BY e.drama_id ORDER BY plays DESC, e.drama_id LIMIT 10`, rg.fromUnix(), rg.toUnix())
	if err != nil {
		return rep, err
	}
	defer top.Close()
	for top.Next() {
		var r TopDramaRow
		if err := top.Scan(&r.DramaID, &r.Title, &r.TitleEn, &r.Plays, &r.Views, &r.Likes); err != nil {
			return rep, err
		}
		rep.TopDramas = append(rep.TopDramas, r)
	}
	if err := top.Err(); err != nil {
		return rep, err
	}
	return rep, nil
}

// AnalyticsOrders pages recent orders newest first, with the payer masked and
// the plan or coin-pack name joined. The count and the page run as two
// bounded queries; the list never joins per row in Go.
func (s *Store) AnalyticsOrders(limit, offset int) ([]OrderRow, int64, error) {
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	if offset < 0 {
		offset = 0
	}
	var total int64
	if err := s.reader().QueryRow(`SELECT COUNT(*) FROM orders`).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.reader().Query(`SELECT o.id, o.user_id, COALESCE(u.clerk_id,''), o.profile_id,
		COALESCE(p.name,c.name,''), o.amount_minor, o.currency, o.status, o.provider, o.created_at, o.paid_at
		FROM orders o
		LEFT JOIN users u ON u.id=o.user_id
		LEFT JOIN plans p ON p.id=o.plan_id
		LEFT JOIN coin_packs c ON c.id=o.coin_pack_id
		ORDER BY o.id DESC LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, total, err
	}
	defer rows.Close()
	out := []OrderRow{}
	for rows.Next() {
		var r OrderRow
		var clerk string
		if err := rows.Scan(&r.ID, &r.UserID, &clerk, &r.ProfileID, &r.ItemName, &r.AmountMinor, &r.Currency, &r.Status, &r.Provider, &r.CreatedAt, &r.PaidAt); err != nil {
			return out, total, err
		}
		r.UserMasked = maskClerkID(clerk)
		r.Placeholder = r.Provider == "placeholder"
		if r.ItemName == "" {
			r.ItemName = "item"
		}
		out = append(out, r)
	}
	return out, total, rows.Err()
}

// maskClerkID keeps a Clerk id recognisable without printing it in full.
func maskClerkID(s string) string {
	if len(s) <= 12 {
		return s
	}
	return s[:8] + "…" + s[len(s)-4:]
}

// analyticsCounts returns the few headline numbers the /admin overview cards
// show. It is one call with six scalar queries, all on indexed columns.
type OverviewCounts struct {
	Orders       int64
	PaidOrders   int64
	Placeholder  int64
	PaidAmount   int64
	Plans        int64
	CoinPacks    int64
	SupportOpen  int64
	HelpTopics   int64
	HelpFAQs     int64
	Pages        int64
	AuditRows    int64
	Profiles     int64
	KidsProfiles int64
	Users        int64
	Sessions     int64
}

func (s *Store) OverviewCounts() (OverviewCounts, error) {
	var c OverviewCounts
	err := s.reader().QueryRow(`SELECT
		(SELECT COUNT(*) FROM orders),
		(SELECT COUNT(*) FROM orders WHERE status='paid'),
		(SELECT COUNT(*) FROM orders WHERE status='paid' AND provider='placeholder'),
		(SELECT COALESCE(SUM(amount_minor),0) FROM orders WHERE status='paid'),
		(SELECT COUNT(*) FROM plans),
		(SELECT COUNT(*) FROM coin_packs),
		(SELECT COUNT(*) FROM support_tickets WHERE status<>'closed'),
		(SELECT COUNT(*) FROM help_categories),
		(SELECT COUNT(*) FROM help_faqs),
		(SELECT COUNT(*) FROM site_pages),
		(SELECT COUNT(*) FROM admin_audit),
		(SELECT COUNT(*) FROM profiles),
		(SELECT COUNT(*) FROM profiles WHERE is_kids=1),
		(SELECT COUNT(*) FROM users),
		(SELECT COUNT(*) FROM sessions WHERE revoked_at=0 AND expires_at>strftime('%s','now'))`).
		Scan(&c.Orders, &c.PaidOrders, &c.Placeholder, &c.PaidAmount, &c.Plans, &c.CoinPacks,
			&c.SupportOpen, &c.HelpTopics, &c.HelpFAQs, &c.Pages, &c.AuditRows,
			&c.Profiles, &c.KidsProfiles, &c.Users, &c.Sessions)
	return c, err
}

// AnalyticsCache stores a rendered analytics payload JSON string under a key.
// It is a convenience for the overview page; analytics always recomputes when
// the key is missing or expired. The table is part of migration 0011.
func (s *Store) AnalyticsCacheGet(key string, now int64) (string, bool, error) {
	var payload string
	var expires int64
	err := s.reader().QueryRow(`SELECT payload, expires_at FROM admin_analytics_cache WHERE cache_key=?`, key).Scan(&payload, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if expires < now {
		return "", false, nil
	}
	return payload, true, nil
}

// AnalyticsCachePut writes or replaces one cached payload.
func (s *Store) AnalyticsCachePut(key, payload string, computedAt, expiresAt int64) error {
	if strings.TrimSpace(key) == "" || len(key) > 120 {
		return fmt.Errorf("analytics cache key out of range")
	}
	_, err := s.db.Exec(`INSERT INTO admin_analytics_cache(cache_key,payload,computed_at,expires_at) VALUES(?,?,?,?)
		ON CONFLICT(cache_key) DO UPDATE SET payload=excluded.payload, computed_at=excluded.computed_at, expires_at=excluded.expires_at`,
		key, payload, computedAt, expiresAt)
	return err
}
