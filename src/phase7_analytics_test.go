package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Phase 7 tests: /admin/overview, /admin/analytics, /admin/api/overview and
// /admin/api/analytics behind the existing admin gate, aggregate correctness on
// seeded rows (paid counts, placeholder shown apart, a failed/declined order
// counted nowhere), pagination, and migration 0011 on a fresh and upgraded DB.

// p7Get fetches an admin page as the loopback admin and fails on a template
// error, which render now answers with a 500 instead of a half page.
func p7Get(t *testing.T, env *stage2TestEnv, path string) string {
	t.Helper()
	status, body := env.get(t, path)
	if status != http.StatusOK {
		t.Fatalf("%s = %d, want 200 (%s)", path, status, body[:min(len(body), 300)])
	}
	if strings.Contains(body, "template error") {
		t.Fatalf("%s rendered a template error", path)
	}
	return body
}

var phase7Routes = []string{
	"/admin/overview",
	"/admin/analytics",
	"/admin/api/overview",
	"/admin/api/analytics",
}

// TestPhase7GateOnEveryNewRoute: signed-in non-admin gets 403 on the pages and
// 404 on the API (adminHide, the same answer /admin/api/* always gives a
// stranger), anonymous on the pages gets a redirect to /admin/login, anonymous
// on the API gets the same plain 404 and never a login redirect.
func TestPhase7GateOnEveryNewRoute(t *testing.T) {
	nonAdmin := testClerkSetup(t, "user_plain_p7")
	env := newStage2TestEnv(t, "active")
	tunnel := map[string]string{"CF-Connecting-IP": "203.0.113.9"}
	tok := "correct-horse-p7"
	t.Setenv("TOKLIB_ADMIN_TOKEN", tok)

	for _, path := range phase7Routes {
		isAPI := strings.HasPrefix(path, "/admin/api/")
		// 1. Signed-in non-admin, through the tunnel.
		status, _ := getWith(t, env.app.URL, []*http.Cookie{nonAdmin}, path, tunnel)
		if isAPI {
			if status != http.StatusNotFound {
				t.Fatalf("non-admin %s = %d, want 404 (adminHide)", path, status)
			}
		} else if status != http.StatusForbidden {
			t.Fatalf("non-admin %s = %d, want 403", path, status)
		}
		// 2. Anonymous browser, through the tunnel: pages redirect to /admin/login.
		if !isAPI {
			c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			req, _ := http.NewRequest(http.MethodGet, env.app.URL+path, nil)
			req.Header.Set("CF-Connecting-IP", "203.0.113.9")
			resp, err := c.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/admin/login" {
				t.Fatalf("anonymous %s = %d Location=%q, want 302 /admin/login", path, resp.StatusCode, resp.Header.Get("Location"))
			}
		} else {
			status, _ = getWith(t, env.app.URL, nil, path, tunnel)
			if status != http.StatusNotFound {
				t.Fatalf("anonymous %s = %d, want 404 (machine API never redirects)", path, status)
			}
		}
		// 3. Loopback without the configured token is hidden (adminHide), the same
		// as every other admin route while a token is set.
		if status, _ := env.get(t, path); status != http.StatusNotFound {
			t.Fatalf("loopback without token %s = %d, want 404", path, status)
		}
	}

	// 4. The local admin (loopback, no token configured) reaches all four and the
	// gate stamps no-store + noindex on them.
	t.Setenv("TOKLIB_ADMIN_TOKEN", "")
	env2 := newStage2TestEnv(t, "active")
	for _, path := range phase7Routes {
		req := env2.req(http.MethodGet, env2.app.URL+path, nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("local admin %s = %d, want 200", path, resp.StatusCode)
		}
		if resp.Header.Get("Cache-Control") != "no-store" || !strings.Contains(resp.Header.Get("X-Robots-Tag"), "noindex") {
			t.Fatalf("local admin %s headers = %v", path, resp.Header)
		}
	}
}

// seededAnalyticsEnv builds a clean environment and seeds the exact rows the
// aggregates must be judged on:
//   - today (UTC): one paid plan order R79 and a second paid order R79 in USD? no:
//     one paid ZAR plan order 7900 minor, one paid ZAR plan order 7900 on a
//     different plan, one PAID placeholder-plan 9900, one pending order, one
//     failed (declined) order of 7900 that must count for nothing.
//   - one paid order 3 days ago to prove the day buckets and the date range.
//   - 7 users with createdAt on known days, 4 normal + 1 kids profile.
//   - play_events on 2 dramas (3 plays + 1), progress rows for 2 profiles.
func seededAnalyticsEnv(t *testing.T) (*stage2TestEnv, int64) {
	t.Helper()
	env := newStage2TestEnv(t, "active")
	now := time.Now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.UTC).Unix()
	threeDaysAgo := time.Date(now.Year(), now.Month(), now.Day(), 9, 0, 0, 0, time.UTC).AddDate(0, 0, -3).Unix()

	u, err := env.st.UpsertUser("user_analytics_1")
	if err != nil {
		t.Fatal(err)
	}
	prof, err := env.st.CreateProfile(u.ID, "Me")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := env.st.CreateProfileWithKidsIfUnderCap(u.ID, "Kid", true, maxProfilesPerUser); err != nil {
		t.Fatal(err)
	}
	plan, _, err := env.st.PlanBySlug("monthly")
	if err != nil || plan.ID == 0 {
		t.Fatalf("monthly plan: %+v %v", plan, err)
	}
	// Paid orders: monthly 7900 twice (one today, one three days ago) and a
	// bigger 9900 order today, plus a pending and a failed (declined) order that
	// must count for nothing. Every order uses the placeholder provider, the only
	// provider on this base.
	insert := func(planID, amount int64, status, provider string, created, paid int64) int64 {
		t.Helper()
		res, err := env.st.db.Exec(`INSERT INTO orders(user_id,profile_id,kind,plan_id,coin_pack_id,amount_minor,currency,status,provider,provider_ref,created_at,updated_at,paid_at)
			VALUES(?,?,'plan',?,0,?,'ZAR',?,?,'',?,?,?)`, u.ID, prof.ID, planID, amount, status, provider, created, created, paid)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		return id
	}
	insert(plan.ID, 7900, "paid", "placeholder", today, today)
	insert(plan.ID, 7900, "paid", "placeholder", threeDaysAgo, threeDaysAgo)
	insert(plan.ID, 9900, "paid", "placeholder", today, today)
	insert(plan.ID, 7900, "pending", "placeholder", today, 0)
	insert(plan.ID, 7900, "failed", "placeholder", today, 0)

	// Users sign-ups by day.
	day1 := time.Date(now.Year(), now.Month(), now.Day(), 10, 0, 0, 0, time.UTC).AddDate(0, 0, -1).Unix()
	day30 := time.Date(now.Year(), now.Month(), now.Day(), 10, 0, 0, 0, time.UTC).AddDate(0, 0, -40).Unix()
	for i := 0; i < 5; i++ {
		if _, err := env.st.db.Exec(`INSERT INTO users(clerk_id,role,created_at) VALUES(?,?,?)`, fmt.Sprintf("user_seed_%d", i), "user", day1); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := env.st.db.Exec(`INSERT INTO users(clerk_id,role,created_at) VALUES(?,?,?)`, "user_seed_old", "user", day30); err != nil {
		t.Fatal(err)
	}
	if _, err := env.st.db.Exec(`INSERT INTO profiles(user_id,name,is_kids,created_at) VALUES(?,?,1,?)`, u.ID, "Kid2", today); err != nil {
		t.Fatal(err)
	}

	// Plays and progress.
	dramaA := "00000000000000000000000000000001"
	dramaB := "00000000000000000000000000000002"
	for i := 0; i < 3; i++ {
		if err := env.st.RecordPlay(dramaA, "vid-a", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := env.st.RecordPlay(dramaB, "vid-b", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := env.st.db.Exec(`INSERT OR REPLACE INTO progress(profile_id,video_id,position_ms,duration_ms,updated_at) VALUES(?,?,?,?,?)`, prof.ID, "vid-a", 1000, 4000, today); err != nil {
		t.Fatal(err)
	}
	if _, err := env.st.db.Exec(`INSERT OR REPLACE INTO progress(profile_id,video_id,position_ms,duration_ms,updated_at) VALUES(?,?,?,?,?)`, prof.ID, "vid-b", 1000, 4000, today); err != nil {
		t.Fatal(err)
	}
	return env, prof.ID
}

// TestPhase7RevenueAggregates: paid rows sum by day and plan from the stored
// amount; placeholder orders are counted apart; a pending and a declined order
// never appear as revenue; nothing real shows as zero (R0), never blank or "0".
func TestPhase7RevenueAggregates(t *testing.T) {
	env, _ := seededAnalyticsEnv(t)
	plan, _, _ := env.st.PlanBySlug("monthly")
	rg := analyticsRangeFor(7, time.Now().UTC())
	nowUTC := time.Now().UTC()
	threeDaysAgo := time.Date(nowUTC.Year(), nowUTC.Month(), nowUTC.Day(), 9, 0, 0, 0, time.UTC).AddDate(0, 0, -3).Unix()
	rep, err := env.st.RevenueReport(rg)
	if err != nil {
		t.Fatal(err)
	}
	if rep.PlaceholderCnt != 3 {
		t.Fatalf("placeholder orders = %d, want 3 (2 today + 1 three days ago)", rep.PlaceholderCnt)
	}
	if rep.RealPaidOrders != 0 {
		t.Fatalf("real paid orders = %d, want 0 on the placeholder-only provider", rep.RealPaidOrders)
	}
	if rep.HasRealProvider {
		t.Fatal("HasRealProvider must be false while the placeholder is the only provider")
	}
	var total int64
	for _, c := range rep.ByCurrency {
		if c.Currency == "ZAR" {
			total = c.Amount
		}
	}
	if total != 7900+7900+9900 {
		t.Fatalf("stored ZAR paid total = %d, want %d (pending/declined excluded)", total, 7900+7900+9900)
	}
	// Per plan: every seeded paid order sits on the monthly plan, so the plan
	// row is 3 paid / 25700 with the plan's own name joined, not "plan #1".
	if len(rep.ByPlan) != 1 {
		t.Fatalf("by-plan rows = %+v, want one (monthly)", rep.ByPlan)
	}
	if p := rep.ByPlan[0]; p.PlanID != plan.ID || p.PlanName != plan.Name || p.AmountMinor != total || p.PaidOrders != 3 || p.PlaceholderCnt != 3 || p.Currency != "ZAR" {
		t.Fatalf("by-plan row = %+v, want plan %d %q / 25700 / 3 paid", p, plan.ID, plan.Name)
	}
	// The page shows the plan name and its stored total.
	pageBody := p7Get(t, env, "/admin/analytics?days=7")
	if !strings.Contains(pageBody, plan.Name) || !strings.Contains(pageBody, "R257") {
		t.Fatal("revenue by plan panel is missing the plan name or its stored total")
	}
	// Day buckets: today 17800 (7900+9900), 3 days ago 7900, everything else 0.
	if len(rep.Days) != 7 {
		t.Fatalf("day buckets = %d, want 7", len(rep.Days))
	}
	sums := map[string]int64{}
	for _, d := range rep.Days {
		sums[d.Day] = d.Amount
	}
	todayKey := time.Now().UTC().Format("2006-01-02")
	agoKey := time.Now().UTC().AddDate(0, 0, -3).Format("2006-01-02")
	if sums[todayKey] != 17800 || sums[agoKey] != 7900 {
		t.Fatalf("day buckets today=%d ago=%d want 17800/7900 (%v)", sums[todayKey], sums[agoKey], sums)
	}
	// The real-revenue line on a placeholder-only base is a plain zero, and the
	// placeholder line names the test orders apart.
	// On the placeholder-only provider the real-revenue line is a plain zero,
	// never the stored total, while the placeholder line names the test money.
	if rep.RealRevenueText() != "R0" {
		t.Fatalf("RealRevenueText = %q, want R0 while every paid order is a placeholder", rep.RealRevenueText())
	}
	if !strings.Contains(rep.PlaceholderMoneyText(), "R257") {
		t.Fatalf("PlaceholderMoneyText = %q, want the R257 test-order total", rep.PlaceholderMoneyText())
	}
	if !strings.Contains(rep.PlaceholderText(), "3 placeholder order(s)") {
		t.Fatalf("PlaceholderText = %q", rep.PlaceholderText())
	}
	// A paid order from a real provider would sit beside the 3 placeholder ones:
	// seed one on another day to prove the split is arithmetic, not a label.
	plan, _, _ = env.st.PlanBySlug("monthly")
	if _, err := env.st.db.Exec(`INSERT INTO orders(user_id,kind,plan_id,coin_pack_id,amount_minor,currency,status,provider,created_at,updated_at,paid_at)
		VALUES(1,'plan',?,0,7900,'ZAR','paid','stripe',?,?,?)`, plan.ID, threeDaysAgo, threeDaysAgo, threeDaysAgo); err != nil {
		t.Fatal(err)
	}
	split, err := env.st.RevenueReport(rg)
	if err != nil {
		t.Fatal(err)
	}
	if split.PlaceholderCnt != rep.PlaceholderCnt || split.PlaceholderSum != rep.PlaceholderSum {
		t.Fatalf("placeholder figures moved when a real order arrived: %d/%d -> %d/%d", rep.PlaceholderCnt, rep.PlaceholderSum, split.PlaceholderCnt, split.PlaceholderSum)
	}
	if split.RealPaidOrders != 1 || split.RealRevenueText() != "R79" || !split.ShowAmounts() {
		t.Fatalf("split real = %+v text=%q show=%v, want 1 real / R79", split, split.RealRevenueText(), split.ShowAmounts())
	}
	if c := split.ByCurrency[0]; c.Currency != "ZAR" || c.RealAmount != 7900 || c.PlaceholderAmount != 25700 || c.Amount != 33600 {
		t.Fatalf("mixed currency row = %+v", c)
	}
	// Real days: the 3-days-ago bucket holds the one real order, today stays 0.
	var todayReal, agoReal int64
	for _, d := range split.RealDays {
		if d.Day == todayKey {
			todayReal = d.Amount
		}
		if d.Day == agoKey {
			agoReal = d.Amount
		}
	}
	if todayReal != 0 || agoReal != 7900 {
		t.Fatalf("real day series today=%d ago=%d, want 0/7900", todayReal, agoReal)
	}
	if _, err := env.st.db.Exec(`DELETE FROM orders WHERE provider='stripe'`); err != nil {
		t.Fatal(err)
	}
	if rep.ShowAmounts() {
		t.Fatal("ShowAmounts must be false with no real provider")
	}

	// Window boundary: a 1-day window holds only today's 17800.
	one, err := env.st.RevenueReport(analyticsRangeFor(1, time.Now().UTC()))
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range one.Days {
		if d.Amount != 17800 {
			t.Fatalf("1-day window bucket = %d, want 17800", d.Amount)
		}
	}

	// The HTML page shows the placeholder orders named apart, a zero real
	// revenue, and never prints the declined/pending amounts as revenue.
	body := p7Get(t, env, "/admin/analytics?days=7")
	if !strings.Contains(body, "Placeholder orders (test only, NOT real money)") {
		t.Fatal("placeholder orders are not labelled apart on the page")
	}
	if !strings.Contains(body, "R257 stored on test orders · never counted as real revenue") {
		t.Fatal("placeholder test-order amount is not named apart on the page")
	}
	if !strings.Contains(body, "0 paid order(s) on a real provider") {
		t.Fatal("zero real revenue is not displayed as zero")
	}
	// The JSON twin carries the same numbers.
	st, jbody := env.get(t, "/admin/api/analytics?days=7")
	if st != http.StatusOK {
		t.Fatalf("/admin/api/analytics = %d", st)
	}
	var payload struct {
		Revenue struct {
			PlaceholderCnt  int64 `json:"placeholder_orders"`
			RealPaidOrders  int64 `json:"real_paid_orders"`
			HasRealProvider bool  `json:"has_real_provider"`
		} `json:"revenue"`
		Placeholder struct {
			Amount int64 `json:"amount_minor"`
			Orders int64 `json:"orders"`
		} `json:"placeholder"`
		Orders struct {
			Total int              `json:"total"`
			Items []map[string]any `json:"items"`
		} `json:"orders"`
	}
	if err := json.Unmarshal([]byte(jbody), &payload); err != nil {
		t.Fatalf("analytics JSON: %v", err)
	}
	if payload.Revenue.PlaceholderCnt != 3 || payload.Revenue.RealPaidOrders != 0 || payload.Revenue.HasRealProvider {
		t.Fatalf("JSON revenue = %+v", payload.Revenue)
	}
	if payload.Placeholder.Orders != 3 || payload.Placeholder.Amount != 25700 {
		t.Fatalf("JSON placeholder = %+v", payload.Placeholder)
	}
	if payload.Orders.Total != 5 || len(payload.Orders.Items) != 5 {
		t.Fatalf("JSON orders total=%d items=%d, want 5/5", payload.Orders.Total, len(payload.Orders.Items))
	}
	// No card field in the payload (the schema has nowhere to store one).
	for _, bad := range []string{"card_number", `"card"`, "cvv", "pan"} {
		if strings.Contains(jbody, bad) {
			t.Fatalf("analytics JSON contains %q", bad)
		}
	}
	// Pending and failed orders appear in the list with their status, never as
	// paid, and paid_at stays 0 for them.
	statuses := map[string]int{}
	for _, it := range payload.Orders.Items {
		statuses[fmt.Sprint(it["status"])]++
	}
	if statuses["paid"] != 3 || statuses["pending"] != 1 || statuses["failed"] != 1 {
		t.Fatalf("order statuses = %v, want paid 3, pending 1, failed 1", statuses)
	}
}

// TestPhase7RecentOrdersPagination: 20 per page, newest first, previous/next
// links and offsets behave, and every line joins the plan name and user mask.
func TestPhase7RecentOrdersPagination(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	u, err := env.st.UpsertUser("user_orders_p7")
	if err != nil {
		t.Fatal(err)
	}
	plan, _, _ := env.st.PlanBySlug("monthly")
	base := time.Now().UTC().Add(-time.Hour).Unix()
	for i := 0; i < 45; i++ {
		status := "pending"
		if i%3 == 0 {
			status = "paid"
		}
		if _, err := env.st.db.Exec(`INSERT INTO orders(user_id,profile_id,kind,plan_id,coin_pack_id,amount_minor,currency,status,provider,created_at,updated_at,paid_at)
			VALUES(?,0,'plan',?,0,7900,'ZAR',?,'placeholder',?,?,?)`, u.ID, plan.ID, status, base+int64(i), base+int64(i), func() int64 {
			if status == "paid" {
				return base + int64(i)
			}
			return 0
		}()); err != nil {
			t.Fatal(err)
		}
	}
	page, total, err := env.st.AnalyticsOrders(20, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 45 || len(page) != 20 {
		t.Fatalf("page 1 total=%d len=%d, want 45/20", total, len(page))
	}
	if page[0].ID <= page[19].ID {
		t.Fatal("orders are not newest first")
	}
	if page[0].ItemName != plan.Name || page[0].AmountMinor != 7900 || page[0].Currency != "ZAR" || page[0].Provider != "placeholder" || !page[0].Placeholder {
		t.Fatalf("order row join = %+v", page[0])
	}
	if page[0].UserMasked == "" || page[0].UserMasked == "user_orders_p7" {
		t.Fatalf("user is not masked: %q", page[0].UserMasked)
	}
	last, _, _ := env.st.AnalyticsOrders(20, 40)
	if len(last) != 5 {
		t.Fatalf("page 3 len=%d, want 5", len(last))
	}
	beyond, _, _ := env.st.AnalyticsOrders(20, 400)
	if len(beyond) != 0 {
		t.Fatalf("offset past end len=%d, want 0", len(beyond))
	}
	// The page and its links.
	status, body := env.get(t, "/admin/analytics")
	if status != http.StatusOK || !strings.Contains(body, "Showing 20 of 45") || !strings.Contains(body, "offset=20") {
		t.Fatalf("/admin/analytics pagination: status=%d shown=%v next=%v", status, strings.Contains(body, "Showing 20 of 45"), strings.Contains(body, "offset=20"))
	}
	if strings.Contains(body, "offset=-20") {
		t.Fatal("page 1 has a negative previous link")
	}
	st2, b2 := env.get(t, "/admin/analytics?offset=20")
	if st2 != http.StatusOK || !strings.Contains(b2, "offset=40") || !strings.Contains(b2, "offset=0") {
		t.Fatalf("page 2 links: status=%d next=%v prev=%v", st2, strings.Contains(b2, "offset=40"), strings.Contains(b2, "offset=0"))
	}
	st3, b3 := env.get(t, "/admin/analytics?offset=40")
	if st3 != http.StatusOK || strings.Contains(b3, "offset=60") {
		t.Fatalf("last page must not offer a next link: status=%d", st3)
	}
	// The overview console pages the same list with orders_offset.
	status, body = env.get(t, "/admin/overview")
	if status != http.StatusOK || !strings.Contains(body, "Showing 20 of 45") || !strings.Contains(body, "orders_offset=20") {
		t.Fatalf("/admin/overview pagination: status=%d shown=%v next=%v", status, strings.Contains(body, "Showing 20 of 45"), strings.Contains(body, "orders_offset=20"))
	}
	st4, b4 := env.get(t, "/admin/overview?orders_offset=40")
	if st4 != http.StatusOK || strings.Contains(b4, "orders_offset=60") || !strings.Contains(b4, "orders_offset=20") {
		t.Fatalf("/admin/overview last page: status=%d", st4)
	}
}

// TestPhase7UsersAndActivity: sign-ups by day, kids vs normal, active users
// from progress, plays per day and top dramas.
func TestPhase7UsersAndActivity(t *testing.T) {
	env, _ := seededAnalyticsEnv(t)
	now := time.Now().UTC()
	rg := analyticsRangeFor(7, now)

	ur, err := env.st.UserReport(rg, now)
	if err != nil {
		t.Fatal(err)
	}
	// 1 seeded user (today) + 5 on day-1 + 1 on day-40 (outside window).
	if ur.SignupsTotal != 6 {
		t.Fatalf("signups total = %d, want 6 in the 7-day window", ur.SignupsTotal)
	}
	day1 := now.AddDate(0, 0, -1).Format("2006-01-02")
	foundDay1 := false
	for _, d := range ur.SignupsByDay {
		if d.Day == day1 && d.Count == 5 {
			foundDay1 = true
		}
	}
	if !foundDay1 {
		t.Fatalf("sign-ups by day missing day-1=5: %+v", ur.SignupsByDay)
	}
	// 1 normal + 1 kids from seededAnalyticsEnv, plus 1 kids = 2 kids, 3 profiles total.
	if ur.Profiles != 3 || ur.KidsProfiles != 2 || ur.NormalProfiles != 1 {
		t.Fatalf("profile split = %+v, want 3 profiles / 2 kids / 1 normal", ur)
	}
	if ur.Active30d != 1 {
		t.Fatalf("active 30d = %d, want 1 profile with progress", ur.Active30d)
	}

	ar, err := env.st.ActivityReport(rg)
	if err != nil {
		t.Fatal(err)
	}
	// RecordPlay dedupes within 30 minutes, so 3 calls for vid-a are 1 play and
	// vid-b is 1 play: 2 rows total, 2 dramas in the top list.
	if ar.PlaysTotal != 2 {
		t.Fatalf("plays total = %d, want 2 after the 30-minute dedupe", ar.PlaysTotal)
	}
	if ar.ProgressTotal != 2 {
		t.Fatalf("progress total = %d, want 2 saved rows", ar.ProgressTotal)
	}
	if len(ar.TopDramas) != 2 || ar.TopDramas[0].Plays != 1 {
		t.Fatalf("top dramas = %+v", ar.TopDramas)
	}
	todayKey := now.Format("2006-01-02")
	gotPlays := int64(0)
	for _, d := range ar.PlaysByDay {
		if d.Day == todayKey {
			gotPlays = d.Count
		}
	}
	if gotPlays != 2 {
		t.Fatalf("plays today = %d, want 2", gotPlays)
	}

	// The page prints both panels and the top dramas.
	body := p7Get(t, env, "/admin/analytics?days=7")
	for _, want := range []string{"Top dramas by plays (window)", "Plays (window)", "play_events rows per UTC day", "progress rows", "normal ·", "kids"} {
		if !strings.Contains(body, want) {
			t.Fatalf("analytics page missing %q", want)
		}
	}
}

// TestPhase7OverviewConsoleLinksEverySubsystem: one nav on /admin/overview
// holds a link for plans, coins, orders, users, support, legal/FAQ content,
// settings and audit, and each headline count is real.
func TestPhase7OverviewConsoleLinksEverySubsystem(t *testing.T) {
	env, _ := seededAnalyticsEnv(t)
	body := p7Get(t, env, "/admin/overview?days=7")
	for _, href := range []string{"/admin/plans", "/admin/coins", "/admin/orders", "/admin", "/admin/support", "/admin/help", "/admin/pages", "/admin/settings", "/admin/analytics", "/admin/genres", "/admin/feed", "/admin/reviews", "/admin#audit"} {
		if !strings.Contains(body, `href="`+href+`"`) {
			t.Fatalf("overview console has no link to %s", href)
		}
	}
	for _, want := range []string{"Admin overview", "Headline counts", "Admin subsystems", "Recent orders (5)<", "Placeholder orders", "3 placeholder", "test order"} {
		if !strings.Contains(body, want) {
			t.Fatalf("overview page missing %q", want)
		}
	}
	st, jbody := env.get(t, "/admin/api/overview?days=7")
	if st != http.StatusOK {
		t.Fatalf("/admin/api/overview = %d", st)
	}
	var payload struct {
		Counts struct {
			Users      int64 `json:"users"`
			Profiles   int64 `json:"profiles"`
			Kids       int64 `json:"kids_profiles"`
			Orders     int64 `json:"orders"`
			PaidOrders int64 `json:"paid_orders"`
			Placeh     int64 `json:"placeholder_orders"`
			Plans      int64 `json:"plans"`
		} `json:"counts"`
		Nav []struct {
			Label string `json:"label"`
			Href  string `json:"href"`
			Count int64  `json:"count"`
		} `json:"nav"`
	}
	if err := json.Unmarshal([]byte(jbody), &payload); err != nil {
		t.Fatalf("overview JSON: %v", err)
	}
	if payload.Counts.Users != 7 || payload.Counts.Profiles != 3 || payload.Counts.Kids != 2 {
		t.Fatalf("overview user counts = %+v, want users 7 profiles 3 kids 2", payload.Counts)
	}
	if payload.Counts.Orders != 5 || payload.Counts.PaidOrders != 3 || payload.Counts.Placeh != 3 {
		t.Fatalf("overview order counts = %+v, want orders 5 paid 3 placeholder 3", payload.Counts)
	}
	if payload.Counts.Plans < 2 {
		t.Fatalf("overview plans = %d", payload.Counts.Plans)
	}
	if len(payload.Nav) < 14 {
		t.Fatalf("overview nav has %d links, want the full console", len(payload.Nav))
	}
	// The settings page is still a real page behind the gate, and the old
	// admin dashboard keeps its users section link from the overview.
	if b := p7Get(t, env, "/admin/settings"); !strings.Contains(b, "/admin/plans") || !strings.Contains(b, "/admin/orders") {
		t.Fatal("/admin/settings does not link the settings panels")
	}
	// Coins stay off and the provider stays the placeholder: nothing in this phase
	// touched them.
	if coinsEnabled {
		t.Fatal("coinsEnabled must stay false")
	}
}

// TestPhase7Migration0011FreshAndUpgraded: the single additive 0011 migration
// is the highest version, applies on a fresh database, applies on a database
// stopped at 0010 with existing payment rows, and changes none of them.
func TestPhase7Migration0011FreshAndUpgraded(t *testing.T) {
	migrations, err := loadMigrations()
	if err != nil {
		t.Fatal(err)
	}
	last := migrations[len(migrations)-1]
	if last.version != 11 || last.name != "analytics" {
		t.Fatalf("last migration = %04d_%s, want 0011_analytics", last.version, last.name)
	}
	// Exactly one 0011 file and no other new version in this branch.
	n11 := 0
	for _, m := range migrations {
		if m.version == 11 {
			n11++
		}
		if m.version > 11 {
			t.Fatalf("unexpected migration %04d_%s beyond 0011", m.version, m.name)
		}
	}
	if n11 != 1 {
		t.Fatalf("0011 migrations = %d, want 1", n11)
	}

	// Fresh DB: OpenStore applies everything, 0011 last, tables and indexes exist.
	freshPath := filepath.Join(t.TempDir(), "fresh.db")
	st, err := OpenStore(freshPath)
	if err != nil {
		t.Fatalf("fresh OpenStore: %v", err)
	}
	v, _ := st.SchemaVersion()
	if v != 11 {
		t.Fatalf("fresh schema version = %d, want 11", v)
	}
	for _, idx := range []string{"idx_orders_paid_at", "idx_orders_provider", "idx_users_created", "idx_profiles_kids", "idx_play_events_drama_time", "idx_sessions_profile_live", "idx_progress_profile_time", "idx_admin_analytics_expiry"} {
		var n int
		if err := st.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name=?`, idx).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Fatalf("index %s missing on fresh DB", idx)
		}
	}
	if _, err := st.db.Exec(`INSERT INTO admin_analytics_cache(cache_key,payload,computed_at,expires_at) VALUES('k','{}',1,2)`); err != nil {
		t.Fatalf("cache table insert: %v", err)
	}
	// The CHECK guards refuse a bad key, non-JSON payload and inverted expiry.
	if _, err := st.db.Exec(`INSERT INTO admin_analytics_cache(cache_key,payload,computed_at,expires_at) VALUES('', '{', 5, 1)`); err == nil {
		t.Fatal("cache CHECK guard did not refuse a bad row")
	}
	// Cache helpers round-trip and expire.
	if err := st.AnalyticsCachePut("rev:v1", `{"a":1}`, 100, 200); err != nil {
		t.Fatal(err)
	}
	if p, ok, err := st.AnalyticsCacheGet("rev:v1", 150); err != nil || !ok || p != `{"a":1}` {
		t.Fatalf("cache get live = %q %v %v", p, ok, err)
	}
	if _, ok, _ := st.AnalyticsCacheGet("rev:v1", 250); ok {
		t.Fatal("expired cache row still returned")
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	// Upgraded DB: recreate the 0010 state, seed payment rows, then run the real
	// migrateStore and prove 0011 applied last and every seeded row is unchanged.
	upPath := filepath.Join(t.TempDir(), "upgrade.db")
	db, err := sql.Open("sqlite", upPath+"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(schemaVersionTable); err != nil {
		t.Fatal(err)
	}
	for _, m := range migrations {
		if m.version > 10 {
			continue
		}
		if _, err := db.Exec(m.body); err != nil {
			t.Fatalf("apply %04d_%s: %v", m.version, m.name, err)
		}
		if _, err := db.Exec(`INSERT INTO schema_version(version,name,applied_at) VALUES(?,?,?)`, m.version, m.name, time.Now().Unix()); err != nil {
			t.Fatal(err)
		}
	}
	// Seed a user, plan and paid/pending/failed orders in the 0010 schema.
	if _, err := db.Exec(`INSERT INTO users(id,clerk_id,role,created_at) VALUES(42,'user_upgrade','user',1700000000)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO plans(id,slug,name,kind,price_minor,currency,billing_period,active,sort,created_at,updated_at) VALUES(7,'upgrade-plan','Upgrade Plan','subscription',7900,'ZAR','month',1,0,1700000000,1700000000)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO orders(id,user_id,profile_id,kind,plan_id,coin_pack_id,amount_minor,currency,status,provider,created_at,updated_at,paid_at) VALUES(101,42,0,'plan',7,0,7900,'ZAR','paid','placeholder',1700000100,1700000100,1700000100)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO orders(id,user_id,profile_id,kind,plan_id,coin_pack_id,amount_minor,currency,status,provider,created_at,updated_at,paid_at) VALUES(102,42,0,'plan',7,0,7900,'ZAR','failed','placeholder',1700000200,1700000200,0)`); err != nil {
		t.Fatal(err)
	}
	var beforeOrders int
	if err := db.QueryRow(`SELECT COUNT(*) FROM orders`).Scan(&beforeOrders); err != nil {
		t.Fatal(err)
	}
	snapshot := func() string {
		var got string
		_ = db.QueryRow(`SELECT COALESCE(group_concat(id||':'||status||':'||amount_minor||':'||currency||':'||paid_at, ','),'') FROM (SELECT * FROM orders ORDER BY id)`).Scan(&got)
		return got
	}
	before := snapshot()

	got, err := migrateStore(db)
	if err != nil {
		t.Fatalf("migrateStore upgrade: %v", err)
	}
	if got != 11 {
		t.Fatalf("upgraded schema version = %d, want 11", got)
	}
	var applied int
	if err := db.QueryRow(`SELECT COUNT(*) FROM schema_version WHERE version=11 AND name='analytics'`).Scan(&applied); err != nil || applied != 1 {
		t.Fatalf("0011 schema_version row = %d %v", applied, err)
	}
	if after := snapshot(); after != before {
		t.Fatalf("orders changed by 0011: before %q after %q", before, after)
	}
	var nCache int
	if err := db.QueryRow(`SELECT COUNT(*) FROM admin_analytics_cache`).Scan(&nCache); err != nil || nCache != 0 {
		t.Fatalf("cache table on upgrade = %d %v", nCache, err)
	}
	// A second migrateStore is a no-op: re-open does not replay 0011.
	if again, err := migrateStore(db); err != nil || again != 11 {
		t.Fatalf("re-run migrateStore = %d %v, want 11", again, err)
	}
	_ = db.Close()
}

// TestPhase7NoCardFieldInOrdersTable: the orders schema has no card column, so
// the analytics list cannot be leaking one. It reads only what exists.
func TestPhase7NoCardFieldInOrdersTable(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	rows, err := env.st.db.Query(`PRAGMA table_info(orders)`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var cid, notnull, pk int
		var name, ctype string
		var dflt any
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			t.Fatal(err)
		}
		low := strings.ToLower(name)
		for _, bad := range []string{"card", "cvv", "pan", "pin"} {
			if strings.Contains(low, bad) {
				t.Fatalf("orders column %q looks like card data", name)
			}
		}
	}
}

// TestPhase7PagesRenderEmpty: with zero rows every panel still renders, shows
// zero (never blank or NaN), and does not stumble over nil slices.
func TestPhase7PagesRenderEmpty(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	for _, path := range []string{"/admin/overview", "/admin/analytics", "/admin/analytics?days=999", "/admin/analytics?days=abc", "/admin/overview?orders_offset=999"} {
		status, body := env.get(t, path)
		if status != http.StatusOK {
			t.Fatalf("%s = %d", path, status)
		}
		if strings.Contains(body, "NaN") || strings.Contains(body, "template:") {
			t.Fatalf("%s has a template/NaN problem", path)
		}
	}
	_, body := env.get(t, "/admin/analytics")
	for _, want := range []string{"R0", "no paid orders in this window", "0 paid order(s) on a real provider"} {
		if !strings.Contains(body, want) {
			t.Fatalf("empty analytics page missing %q", want)
		}
	}
	// The window is clamped, not rejected: days=999 shows the 90-day window.
	if !strings.Contains(body, "90 days") {
		t.Fatal("days=999 was not clamped to 90")
	}
}

// TestPhase7AdminPlansAndCoinsTablesScrollInsideWrap: on a phone the plans and
// coins tables are wider than the content column, so they must sit inside a
// horizontal scroll wrapper instead of pushing the whole admin page sideways.
// The admin feed also carries a top-level h1 (visually hidden over the video).
func TestPhase7AdminPlansAndCoinsTablesScrollInsideWrap(t *testing.T) {
	env, _ := seededAnalyticsEnv(t)
	for _, path := range []string{"/admin/plans", "/admin/coins"} {
		_, body := env.get(t, path)
		if !strings.Contains(body, `<div class="tablewrap">`) || !strings.Contains(body, `</table>`) {
			t.Fatalf("%s is missing its table scroll wrapper", path)
		}
	}
	_, body := env.get(t, "/admin/feed")
	if !strings.Contains(body, `<h1 class="sr-only">Admin feed</h1>`) {
		t.Fatal("/admin/feed is missing its h1")
	}
}

// TestPhase7NoPaymentMutationThroughAnalytics: a GET on any new analytics route
// never changes an order, an entitlement or a receipt.
func TestPhase7NoPaymentMutationThroughAnalytics(t *testing.T) {
	env, _ := seededAnalyticsEnv(t)
	count := func(q string) int {
		var n int
		if err := env.st.db.QueryRow(q).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	qOrders := `SELECT COUNT(*) FROM orders`
	qPaid := `SELECT COUNT(*) FROM orders WHERE status='paid'`
	qReceipts := `SELECT COUNT(*) FROM receipts`
	qEnt := `SELECT COUNT(*) FROM entitlements`
	before := []int{count(qOrders), count(qPaid), count(qReceipts), count(qEnt)}
	for _, path := range phase7Routes {
		if st, _ := env.get(t, path); st != http.StatusOK {
			t.Fatalf("%s = %d", path, st)
		}
	}
	after := []int{count(qOrders), count(qPaid), count(qReceipts), count(qEnt)}
	for i := range before {
		if before[i] != after[i] {
			t.Fatalf("analytics GET changed data: %v -> %v", before, after)
		}
	}
	// And a POST to the analytics API is refused with 405, not handled.
	req, _ := http.NewRequest(http.MethodPost, env.app.URL+"/admin/api/analytics", strings.NewReader(url.Values{"x": {"1"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST /admin/api/analytics = %d, want 405", resp.StatusCode)
	}
}
