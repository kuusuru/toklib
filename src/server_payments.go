package main

import (
	"context"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Phase 5 checkout. Prices always come from the plans table; a request can only
// name a plan id and a payment method. The placeholder provider moves no money.

// coinsEnabled stays false in this phase: coin packs exist in admin and in the
// store, but no purchase path is open.
const coinsEnabled = false

// PlansView backs /plans.
type PlansView struct {
	Title          string
	Plans          []Plan
	CoinPacks      []CoinPack
	CoinsEnabled   bool
	PaywallEnabled bool
	SignedIn       bool
	Kids           bool
	Notice         string
	Error          string
}

// MethodView is one payment-method choice.
type MethodView struct {
	Value string
	Label string
}

// CheckoutView backs /checkout.
type CheckoutView struct {
	Title    string
	Plan     *Plan
	Coin     *CoinPack
	Methods  []MethodView
	Notice   string
	Error    string
	Kids     bool
	SignedIn bool
}

// PaymentResultView backs /payment/success and /payment/failed.
type PaymentResultView struct {
	Title   string
	Success bool
	Order   Order
	Receipt *Receipt
	Plan    *Plan
	Error   string
}

// PaywallView is the data behind the player sheet and the drama unlock banner.
// It carries no secret: plan names and prices are public storefront data.
type PaywallView struct {
	Enabled      bool
	Locked       bool
	HasAccess    bool
	Kids         bool
	SignedIn     bool
	Plans        []Plan
	DramaTitle   string
	Episode      int
	EpisodeTotal int
}

// UnlockLabel is the drama banner headline.
func (v PaywallView) UnlockLabel() string {
	if v.EpisodeTotal > 0 {
		return "Unlock all " + strconv.Itoa(v.EpisodeTotal) + " episodes"
	}
	return "Unlock all episodes"
}

// paywallFor gathers the paywall state for one drama/episode. It is called by
// the drama and watch handlers, so both surfaces read the same plans and the
// same entitlement rule.
func (s *Server) paywallFor(r *http.Request, dramaID string, episode, total int, title string) PaywallView {
	v := PaywallView{DramaTitle: title, Episode: episode, EpisodeTotal: total}
	if s == nil || s.st == nil {
		return v
	}
	v.Enabled = s.st.AdminSetting(paywallEnabledKey) == "1"
	pv := s.viewer(r)
	v.SignedIn = pv.SignedIn()
	v.Kids = s.viewerIsKids(r)
	if profile, ok := pv.DataProfile(); ok && dramaID != "" {
		if ent, err := s.st.HasEntitlement(profile, dramaID); err == nil && ent {
			v.HasAccess = true
		}
	}
	v.Locked = v.Enabled && !v.HasAccess
	// A kids profile never sees a buy button: the server refuses the purchase too.
	if v.Locked && !v.Kids {
		if plans, err := s.st.Plans(true); err == nil {
			v.Plans = plans
		}
	}
	return v
}

func paymentMethodViews() []MethodView {
	out := make([]MethodView, 0, len(paymentMethods))
	for _, m := range paymentMethods {
		out = append(out, MethodView{Value: m, Label: paymentMethodLabel(m)})
	}
	return out
}

func (s *Server) handlePlansPage(w http.ResponseWriter, r *http.Request) {
	v := PlansView{Title: "Plans", CoinsEnabled: coinsEnabled, PaywallEnabled: s.st.AdminSetting(paywallEnabledKey) == "1"}
	pv := s.viewer(r)
	v.SignedIn = pv.SignedIn()
	v.Kids = s.viewerIsKids(r)
	plans, err := s.st.Plans(true)
	if err != nil {
		log.Printf("plans: %v", err)
		v.Error = "Plans are unavailable right now."
	}
	v.Plans = plans
	if coinsEnabled {
		v.CoinPacks, _ = s.st.CoinPacks(true)
	}
	s.render(w, "plans", v, http.StatusOK)
}

func (s *Server) handleAPIPlans(w http.ResponseWriter, r *http.Request) {
	plans, err := s.st.Plans(true)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "plans unavailable"})
		return
	}
	out := make([]map[string]any, 0, len(plans))
	for _, p := range plans {
		out = append(out, map[string]any{
			"id": p.ID, "slug": p.Slug, "name": p.Name, "kind": p.Kind,
			"price_minor": p.PriceMinor, "price_label": p.PriceLabel(), "currency": p.Currency,
			"billing_period": p.BillingPeriod, "period_days": p.PeriodDays,
			"benefits": p.BenefitList(), "best_value": p.BestValue,
		})
	}
	w.Header().Set("Cache-Control", "public, s-maxage=30, stale-while-revalidate=60")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "coins_enabled": coinsEnabled, "plans": out})
}

// checkoutTarget resolves the ?plan= or ?pack= slug to a row. Coin packs are
// refused while coins are off.
func (s *Server) checkoutTarget(r *http.Request) (*Plan, *CoinPack, string) {
	if slug := strings.TrimSpace(r.URL.Query().Get("pack")); slug != "" {
		if !coinsEnabled {
			return nil, nil, "coins are not available in this phase"
		}
		if c, ok, _ := s.st.CoinPackBySlug(slug); ok && c.Active {
			return nil, &c, ""
		}
		return nil, nil, "that pack was not found"
	}
	slug := strings.TrimSpace(r.URL.Query().Get("plan"))
	if slug == "" {
		return nil, nil, "choose a plan first"
	}
	p, ok, err := s.st.PlanBySlug(slug)
	if err != nil || !ok || !p.Active {
		return nil, nil, "that plan was not found"
	}
	return &p, nil, ""
}

func (s *Server) handleCheckoutPage(w http.ResponseWriter, r *http.Request) {
	plan, coin, msg := s.checkoutTarget(r)
	v := CheckoutView{Title: "Checkout", Plan: plan, Coin: coin, Methods: paymentMethodViews()}
	pv := s.viewer(r)
	v.SignedIn = pv.SignedIn()
	v.Kids = s.viewerIsKids(r)
	if msg != "" {
		v.Error = msg
	}
	if !v.SignedIn {
		v.Notice = "Sign in to complete your purchase."
	}
	if v.Kids {
		v.Error = "This is a kids profile. Ask a parent to manage a purchase."
	}
	s.render(w, "checkout", v, http.StatusOK)
}

// handleCheckoutSubmit runs the whole placeholder purchase. Nothing in the form
// is trusted for the amount: only the plan id selects a row, and the row's price
// is copied into the order.
func (s *Server) handleCheckoutSubmit(w http.ResponseWriter, r *http.Request) {
	pv := s.viewer(r)
	if !pv.SignedIn() {
		http.Redirect(w, r, "/signin", http.StatusFound)
		return
	}
	profileID, ok := pv.DataProfile()
	if !ok {
		http.Redirect(w, r, "/profiles", http.StatusFound)
		return
	}
	if s.viewerIsKids(r) {
		http.Error(w, "a kids profile cannot make a purchase", http.StatusForbidden)
		return
	}
	planID, _ := strconv.ParseInt(strings.TrimSpace(r.FormValue("plan_id")), 10, 64)
	plan, ok, err := s.st.PlanByID(planID)
	if err != nil || !ok || !plan.Active {
		http.Redirect(w, r, "/plans?error=plan", http.StatusSeeOther)
		return
	}
	method := strings.TrimSpace(r.FormValue("method"))
	if !validPaymentMethod(method) {
		method = "card"
	}
	order, err := s.st.CreatePlanOrder(pv.UserID, profileID, plan.ID)
	if err != nil {
		log.Printf("checkout order: %v", err)
		http.Redirect(w, r, "/plans?error=order", http.StatusSeeOther)
		return
	}
	provider := paymentProvider()
	result, err := provider.Charge(context.Background(), PaymentRequest{
		OrderID:     order.ID,
		AmountMinor: order.AmountMinor,
		Currency:    order.Currency,
		Method:      method,
		TestOutcome: r.FormValue("test_outcome"),
		Description: "TokLib " + plan.Name,
	})
	if err != nil {
		log.Printf("checkout charge order %d: %v", order.ID, err)
		result = PaymentResult{Status: paymentDeclined, FailureReason: "The payment could not be started."}
	}
	updated, changed, err := s.st.SetOrderResult(order.ID, result, provider.Name())
	if err != nil {
		log.Printf("checkout result order %d: %v", order.ID, err)
		http.Redirect(w, r, "/plans?error=result", http.StatusSeeOther)
		return
	}
	if updated.Paid() && changed {
		// Receipt first, then the access grant. Both are idempotent per order.
		if _, _, err := s.st.CreateReceiptForOrder(updated, "TokLib "+plan.Name+" · "+updated.PriceLabel()); err != nil {
			log.Printf("checkout receipt order %d: %v", order.ID, err)
		}
		expires := int64(0)
		if plan.PeriodDays > 0 {
			expires = time.Now().AddDate(0, 0, plan.PeriodDays).Unix()
		}
		kind := "subscription"
		if plan.IsPass() {
			kind = "pass"
		}
		if _, err := s.st.GrantEntitlement(updated.UserID, updated.ProfileID, kind, "", expires); err != nil {
			log.Printf("checkout entitlement order %d: %v", order.ID, err)
		}
	}
	if updated.Paid() {
		http.Redirect(w, r, "/payment/success?order="+strconv.FormatInt(updated.ID, 10), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/payment/failed?order="+strconv.FormatInt(updated.ID, 10), http.StatusSeeOther)
}

// handlePaymentResult renders the success or failed screen from a real order row,
// owner-scoped so one account cannot read another's receipt.
func (s *Server) handlePaymentResult(w http.ResponseWriter, r *http.Request, success bool) {
	pv := s.viewer(r)
	id, _ := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("order")), 10, 64)
	v := PaymentResultView{Title: "Payment", Success: success}
	if !pv.SignedIn() || id <= 0 {
		http.Redirect(w, r, "/plans", http.StatusFound)
		return
	}
	o, ok, err := s.st.OrderForUser(id, pv.UserID)
	if err != nil || !ok {
		v.Error = "That order was not found."
		s.render(w, "payment_result", v, http.StatusNotFound)
		return
	}
	v.Order = o
	if o.PlanID > 0 {
		if p, ok, _ := s.st.PlanByID(o.PlanID); ok {
			v.Plan = &p
		}
	}
	if success != o.Paid() {
		// The URL cannot change the truth of an order.
		target := "/payment/failed"
		if o.Paid() {
			target = "/payment/success"
		}
		http.Redirect(w, r, target+"?order="+strconv.FormatInt(o.ID, 10), http.StatusSeeOther)
		return
	}
	if success {
		if rec, ok, err := s.st.ReceiptForOrder(o.ID); err == nil && ok {
			v.Receipt = &rec
		}
	}
	s.render(w, "payment_result", v, http.StatusOK)
}

func (s *Server) handlePaymentSuccess(w http.ResponseWriter, r *http.Request) {
	s.handlePaymentResult(w, r, true)
}

func (s *Server) handlePaymentFailed(w http.ResponseWriter, r *http.Request) {
	s.handlePaymentResult(w, r, false)
}
