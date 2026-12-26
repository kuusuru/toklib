package main

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// Phase 5 tests: the placeholder payment layer can never take real money, the
// server price is the only price, a decline grants nothing, a success grants
// exactly one entitlement plus a receipt, kids are refused, and every admin
// mutation is gated and audited.

// postFormWith sends an urlencoded form with the given cookies and headers and
// does not follow the redirect, so the handler's Location can be checked.
func postFormWith(t *testing.T, baseURL string, cookies []*http.Cookie, path string, form url.Values, headers map[string]string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, baseURL+path, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, c := range cookies {
		req.AddCookie(c)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

// getWith sends a GET with the given cookies and headers.
func getWith(t *testing.T, baseURL string, cookies []*http.Cookie, path string, headers map[string]string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, baseURL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	return readAllString(resp)
}

func readAllString(resp *http.Response) (int, string) {
	var b strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		b.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return resp.StatusCode, b.String()
}

// orderIDFromLocation pulls the numeric order id out of a /payment/...?order=
// redirect.
func orderIDFromLocation(t *testing.T, loc string) int64 {
	t.Helper()
	u, err := url.Parse(loc)
	if err != nil {
		t.Fatalf("bad redirect %q: %v", loc, err)
	}
	id, err := strconv.ParseInt(u.Query().Get("order"), 10, 64)
	if err != nil || id <= 0 {
		t.Fatalf("redirect %q carries no order id", loc)
	}
	return id
}

func TestPhase5CheckoutUsesServerPrice(t *testing.T) {
	env := newSignedInStage2TestEnv(t, "active")
	plan, ok, err := env.st.PlanBySlug("monthly")
	if err != nil || !ok {
		t.Fatalf("seeded monthly plan missing: %v", err)
	}
	// A client that sends its own price fields is ignored: only plan_id is read.
	resp := postFormWith(t, env.app.URL, []*http.Cookie{env.cookie}, "/checkout", url.Values{
		"plan_id":      {strconv.FormatInt(plan.ID, 10)},
		"method":       {"card"},
		"price":        {"1"},
		"price_minor":  {"1"},
		"amount_minor": {"1"},
		"total":        {"0.01"},
	}, nil)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("checkout = %d, want 303", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); !strings.HasPrefix(loc, "/payment/success?order=") {
		t.Fatalf("checkout redirected to %q", loc)
	}
	o, ok, err := env.st.OrderByID(orderIDFromLocation(t, resp.Header.Get("Location")))
	if err != nil || !ok {
		t.Fatalf("order missing: %v", err)
	}
	if o.AmountMinor != plan.PriceMinor || o.Currency != plan.Currency {
		t.Fatalf("order amount = %d %s, want the server plan price %d %s", o.AmountMinor, o.Currency, plan.PriceMinor, plan.Currency)
	}
	if o.PlanID != plan.ID || o.Kind != "plan" {
		t.Fatalf("order plan = %d kind=%s", o.PlanID, o.Kind)
	}
}

func TestPhase5DeclineGrantsNothing(t *testing.T) {
	env := newSignedInStage2TestEnv(t, "active")
	plan, _, _ := env.st.PlanBySlug("monthly")
	resp := postFormWith(t, env.app.URL, []*http.Cookie{env.cookie}, "/checkout", url.Values{
		"plan_id":      {strconv.FormatInt(plan.ID, 10)},
		"method":       {"card"},
		"test_outcome": {"decline"},
	}, nil)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("decline checkout = %d, want 303", resp.StatusCode)
	}
	loc := resp.Header.Get("Location")
	if !strings.HasPrefix(loc, "/payment/failed?order=") {
		t.Fatalf("decline redirected to %q", loc)
	}
	o, _, _ := env.st.OrderByID(orderIDFromLocation(t, loc))
	if o.Status != "failed" || o.PaidAt != 0 {
		t.Fatalf("declined order status = %s paid_at=%d", o.Status, o.PaidAt)
	}
	if _, ok, _ := env.st.ReceiptForOrder(o.ID); ok {
		t.Fatal("a declined order wrote a receipt")
	}
	if _, total, _ := env.st.Entitlements(10, 0); total != 0 {
		t.Fatalf("a declined order granted %d entitlements", total)
	}
	if has, _ := env.st.HasEntitlement(env.profileID, ""); has {
		t.Fatal("a declined order granted access")
	}
}

func TestPhase5SuccessGrantsOneEntitlementAndReceipt(t *testing.T) {
	env := newSignedInStage2TestEnv(t, "active")
	plan, _, _ := env.st.PlanBySlug("monthly")
	resp := postFormWith(t, env.app.URL, []*http.Cookie{env.cookie}, "/checkout", url.Values{
		"plan_id":      {strconv.FormatInt(plan.ID, 10)},
		"method":       {"apple_pay"},
		"test_outcome": {"success"},
	}, nil)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("checkout = %d", resp.StatusCode)
	}
	o, _, _ := env.st.OrderByID(orderIDFromLocation(t, resp.Header.Get("Location")))
	if !o.Paid() || o.Provider != "placeholder" || o.ProviderRef == "" {
		t.Fatalf("paid order = %+v", o)
	}
	rec, ok, err := env.st.ReceiptForOrder(o.ID)
	if err != nil || !ok {
		t.Fatalf("receipt missing: %v", err)
	}
	if rec.AmountMinor != o.AmountMinor || rec.UserID != o.UserID {
		t.Fatalf("receipt = %+v does not match order %+v", rec, o)
	}
	ents, total, _ := env.st.Entitlements(10, 0)
	if total != 1 || len(ents) != 1 {
		t.Fatalf("success granted %d entitlements, want 1", total)
	}
	if ents[0].Kind != "subscription" || ents[0].DramaID != "" || ents[0].ProfileID != env.profileID {
		t.Fatalf("entitlement = %+v", ents[0])
	}
	if ents[0].ExpiresAt == 0 {
		t.Fatal("a 30-day plan granted no expiry")
	}
	if has, _ := env.st.HasEntitlement(env.profileID, ""); !has {
		t.Fatal("granted entitlement does not unlock the profile")
	}
	// A second provider callback cannot pay the same order twice.
	if _, changed, err := env.st.SetOrderResult(o.ID, PaymentResult{Status: paymentSucceeded}, "placeholder"); err != nil || changed {
		t.Fatalf("second result changed=%v err=%v, want no change", changed, err)
	}
	if _, total2, _ := env.st.Entitlements(10, 0); total2 != 1 {
		t.Fatalf("a repeated callback granted again: %d entitlements", total2)
	}
}

func TestPhase5KidsProfileCannotCheckout(t *testing.T) {
	env := newSignedInStage2TestEnv(t, "active")
	u, _ := env.st.UpsertUser("user_test")
	kid, ok, err := env.st.CreateProfileWithKidsIfUnderCap(u.ID, "Kid", true, maxProfilesPerUser)
	if err != nil || !ok {
		t.Fatalf("create kids profile: %v %v", ok, err)
	}
	kidCookie := &http.Cookie{Name: profileCookieName, Value: strconv.FormatInt(kid.ID, 10)}
	plan, _, _ := env.st.PlanBySlug("monthly")
	resp := postFormWith(t, env.app.URL, []*http.Cookie{env.cookie, kidCookie}, "/checkout", url.Values{
		"plan_id": {strconv.FormatInt(plan.ID, 10)},
		"method":  {"card"},
	}, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("kids checkout = %d, want 403", resp.StatusCode)
	}
	if _, total, _ := env.st.Orders(10, 0); total != 0 {
		t.Fatalf("kids checkout created %d orders", total)
	}
}

func TestPhase5AdminPlanCRUDGatedValidatedAudited(t *testing.T) {
	nonAdmin := testClerkSetup(t, "user_plain")
	env := newStage2TestEnv(t, "active")
	tunnel := map[string]string{"CF-Connecting-IP": "203.0.113.9"}

	// A signed-in non-admin is refused the page and every mutation.
	if status, _ := getWith(t, env.app.URL, []*http.Cookie{nonAdmin}, "/admin/plans", tunnel); status != http.StatusForbidden {
		t.Fatalf("non-admin /admin/plans = %d, want 403", status)
	}
	resp := postFormWith(t, env.app.URL, []*http.Cookie{nonAdmin}, "/admin/plans/save", url.Values{"id": {"1"}, "price": {"1"}}, tunnel)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("non-admin plan save = %d, want 404", resp.StatusCode)
	}
	if p, _, _ := env.st.PlanByID(1); p.PriceMinor == 1 {
		t.Fatal("a non-admin changed a plan")
	}

	// The loopback admin path renders the editor with a confirm on delete.
	status, body := env.get(t, "/admin/plans")
	if status != http.StatusOK || !strings.Contains(body, "Plans &amp; passes editor") {
		t.Fatalf("/admin/plans = %d editor=%v", status, strings.Contains(body, "Plans &amp; passes editor"))
	}
	if !strings.Contains(body, `data-confirm=`) {
		t.Fatal("plan delete has no confirmation")
	}

	// Validation: a bad price and an out-of-range period are both rejected.
	plansBefore, _ := env.st.Plans(false)
	resp = env.postForm(t, "/admin/plans/save", url.Values{
		"name": {"Bad price"}, "slug": {"bad-price"}, "kind": {"subscription"},
		"price": {"abc"}, "currency": {"ZAR"}, "billing_period": {"month"}, "period_days": {"30"},
	})
	if loc := resp.Header.Get("Location"); !strings.Contains(loc, "error=bad") {
		t.Fatalf("bad price redirected to %q", loc)
	}
	resp = env.postForm(t, "/admin/plans/save", url.Values{
		"name": {"Bad period"}, "slug": {"bad-period"}, "kind": {"subscription"},
		"price": {"50"}, "currency": {"ZAR"}, "billing_period": {"month"}, "period_days": {"9999"},
	})
	if loc := resp.Header.Get("Location"); !strings.Contains(loc, "error=save") {
		t.Fatalf("bad period redirected to %q", loc)
	}
	if plansAfter, _ := env.st.Plans(false); len(plansAfter) != len(plansBefore) {
		t.Fatalf("invalid saves changed the plan count %d -> %d", len(plansBefore), len(plansAfter))
	}

	// Create.
	resp = env.postForm(t, "/admin/plans/save", url.Values{
		"name": {"Test plan"}, "slug": {"test-plan"}, "kind": {"subscription"},
		"price": {"45.50"}, "currency": {"ZAR"}, "billing_period": {"month"}, "period_days": {"30"},
		"benefits": {"One perk\nTwo perks"}, "active": {"1"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create plan = %d", resp.StatusCode)
	}
	p, ok, _ := env.st.PlanBySlug("test-plan")
	if !ok || p.PriceMinor != 4550 || !p.Active {
		t.Fatalf("created plan = %+v ok=%v", p, ok)
	}
	if !hasAuditAction(t, env.st, "plan.create") {
		t.Fatal("no audit row for plan create")
	}

	// Update.
	env.postForm(t, "/admin/plans/save", url.Values{
		"id": {strconv.FormatInt(p.ID, 10)}, "name": {"Test plan v2"}, "slug": {"test-plan"},
		"kind": {"pass"}, "price": {"50"}, "currency": {"ZAR"}, "billing_period": {"once"}, "period_days": {"0"},
	})
	if got, _, _ := env.st.PlanByID(p.ID); got.Name != "Test plan v2" || got.Kind != "pass" || got.PriceMinor != 5000 {
		t.Fatalf("updated plan = %+v", got)
	}
	if !hasAuditAction(t, env.st, "plan.update") {
		t.Fatal("no audit row for plan update")
	}

	// Publish toggle and reorder.
	env.postForm(t, "/admin/plans/active", url.Values{"id": {strconv.FormatInt(p.ID, 10)}, "active": {"0"}})
	if got, _, _ := env.st.PlanByID(p.ID); got.Active {
		t.Fatal("plan still active after hide")
	}
	env.postForm(t, "/admin/plans/move", url.Values{"id": {strconv.FormatInt(p.ID, 10)}, "dir": {"up"}})
	for _, action := range []string{"plan.active", "plan.reorder"} {
		if !hasAuditAction(t, env.st, action) {
			t.Fatalf("no audit row for %s", action)
		}
	}

	// Delete.
	env.postForm(t, "/admin/plans/delete", url.Values{"id": {strconv.FormatInt(p.ID, 10)}})
	if _, ok, _ := env.st.PlanByID(p.ID); ok {
		t.Fatal("plan still exists after delete")
	}
	if !hasAuditAction(t, env.st, "plan.delete") {
		t.Fatal("no audit row for plan delete")
	}
}

func TestPhase5CoinsAndRewardsStayOff(t *testing.T) {
	env := newSignedInStage2TestEnv(t, "active")
	if coinsEnabled {
		t.Fatal("coins are enabled in this phase")
	}
	if packs, _ := env.st.CoinPacks(true); len(packs) != 0 {
		t.Fatalf("seeded coin packs are active: %d", len(packs))
	}

	// Admin can store and edit a pack, but that never opens a purchase path.
	resp := env.postForm(t, "/admin/coins/save", url.Values{
		"name": {"Test coins"}, "slug": {"test-coins"}, "coins": {"50"},
		"price": {"9.99"}, "currency": {"ZAR"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create coin pack = %d", resp.StatusCode)
	}
	pack, ok, _ := env.st.CoinPackBySlug("test-coins")
	if !ok || pack.PriceMinor != 999 {
		t.Fatalf("coin pack = %+v ok=%v", pack, ok)
	}
	if !hasAuditAction(t, env.st, "coinpack.create") {
		t.Fatal("no audit row for coin pack create")
	}
	// The store refuses an inactive pack, and even an active one is refused by
	// the checkout page while coins are off.
	if _, err := env.st.CreateCoinPackOrder(1, 1, pack.ID); err == nil {
		t.Fatal("store sold an inactive coin pack")
	}
	env.postForm(t, "/admin/coins/active", url.Values{"id": {strconv.FormatInt(pack.ID, 10)}, "active": {"1"}})
	if status, body := env.get(t, "/checkout?pack=test-coins"); status != http.StatusOK || !strings.Contains(body, "coins are not available") {
		t.Fatalf("/checkout?pack = %d contains refusal=%v", status, strings.Contains(body, "coins are not available"))
	}
	// A post that names only a pack creates no order.
	resp = env.postForm(t, "/checkout", url.Values{"pack": {"test-coins"}, "method": {"card"}})
	if loc := resp.Header.Get("Location"); !strings.HasPrefix(loc, "/plans?error=") {
		t.Fatalf("pack-only checkout redirected to %q", loc)
	}
	if _, total, _ := env.st.Orders(10, 0); total != 0 {
		t.Fatalf("a coin pack created %d orders", total)
	}
	_, api := env.get(t, "/api/plans")
	if !strings.Contains(api, `"coins_enabled":false`) {
		t.Fatalf("/api/plans advertises coins: %s", api)
	}

	// The admin ledger pages render.
	for path, want := range map[string]string{
		"/admin/coins":  "Coin packs",
		"/admin/orders": "Orders, receipts &amp; entitlements",
	} {
		if status, body := env.get(t, path); status != http.StatusOK || !strings.Contains(body, want) {
			t.Fatalf("%s = %d contains %q=%v", path, status, want, strings.Contains(body, want))
		}
	}
}

func TestPhase5PaywallBannerSheetAndKidsRule(t *testing.T) {
	env := newSignedInStage2TestEnv(t, "active")
	if err := env.st.SetAdminSetting(paywallEnabledKey, "1"); err != nil {
		t.Fatal(err)
	}
	status, html := env.get(t, "/drama/7715233405928641556")
	if status != http.StatusOK {
		t.Fatalf("/drama = %d", status)
	}
	for _, want := range []string{"unlockbanner", "Unlock all 116 episodes", "/checkout?plan=monthly", "Monthly membership"} {
		if !strings.Contains(html, want) {
			t.Fatalf("drama banner missing %q", want)
		}
	}

	// A kids profile sees the grown-up note and no buy link.
	u, _ := env.st.UpsertUser("user_test")
	kid, ok, err := env.st.CreateProfileWithKidsIfUnderCap(u.ID, "Kid", true, maxProfilesPerUser)
	if err != nil || !ok {
		t.Fatalf("create kids profile: %v %v", ok, err)
	}
	kidCookie := &http.Cookie{Name: profileCookieName, Value: strconv.FormatInt(kid.ID, 10)}
	status, kidsHTML := getWith(t, env.app.URL, []*http.Cookie{env.cookie, kidCookie}, "/drama/7715233405928641556", nil)
	if status != http.StatusOK || !strings.Contains(kidsHTML, "More episodes need a grown-up") {
		t.Fatalf("kids banner = %d contains note=%v", status, strings.Contains(kidsHTML, "More episodes need a grown-up"))
	}
	if strings.Contains(kidsHTML, "/checkout?plan=") {
		t.Fatal("kids banner shows a buy link")
	}

	// Entitlement-locked episode (> free_episode_limit, not upstream-paid) carries plans and /plans.
	env.signInMedia(t)
	status, watch := env.get(t, "/watch/"+fakeEpisodeID(10))
	if status != http.StatusOK || !strings.Contains(watch, "paywallsheet") || !strings.Contains(watch, "Unlock now") {
		t.Fatalf("entitlement-locked watch sheet = %d sheet=%v unlock=%v", status, strings.Contains(watch, "paywallsheet"), strings.Contains(watch, "Unlock now"))
	}
	if !strings.Contains(watch, fmt.Sprintf("/checkout?plan=%s", "monthly")) {
		t.Fatal("entitlement-locked watch sheet has no checkout link")
	}
	if !strings.Contains(watch, `href="/plans"`) {
		t.Fatal("entitlement-locked watch page has no /plans link")
	}

	// Upstream-paid episode stays honestly unavailable with no paywall CTA.
	status, upstreamWatch := env.get(t, "/watch/"+fakeEpisodeID(2))
	if status != http.StatusOK {
		t.Fatalf("upstream-paid watch = %d", status)
	}
	for _, want := range []string{"Unavailable to stream", "Paid episode — skipped"} {
		if !strings.Contains(upstreamWatch, want) {
			t.Fatalf("upstream-paid watch missing %q", want)
		}
	}
	for _, forbid := range []string{"paywallsheet", "/plans", "/checkout"} {
		if strings.Contains(upstreamWatch, forbid) {
			t.Fatalf("upstream-paid watch must not contain %q", forbid)
		}
	}
}
