package main

import (
	"log"
	"net/http"
	"strconv"
)

// Phase 5 admin: plans/passes editor, coin pack editor and the orders,
// receipts and entitlements ledger. All routes are adminOnly and every
// mutation is audited with auditAdmin.

type AdminPlansView struct {
	Title        string
	Plans        []Plan
	Edit         *Plan
	Notice       string
	Error        string
	SignedIn     bool
	CoinsEnabled bool
}

type AdminCoinsView struct {
	Title    string
	Packs    []CoinPack
	Edit     *CoinPack
	Notice   string
	Error    string
	SignedIn bool
}

type AdminOrdersView struct {
	Title             string
	Orders            []Order
	Receipts          []Receipt
	Entitlements      []Entitlement
	OrdersTotal       int
	ReceiptsTotal     int
	EntitlementsTotal int
	Offset            int
	Notice            string
	Error             string
	SignedIn          bool
}

func (s *Server) handleAdminPlansPage(w http.ResponseWriter, r *http.Request) {
	v := AdminPlansView{Title: "Admin · Plans", SignedIn: s.viewer(r).SignedIn(), CoinsEnabled: coinsEnabled}
	v.Notice, v.Error = adminFlash(r.URL.Query().Get("saved"), r.URL.Query().Get("error"))
	plans, err := s.st.Plans(false)
	if err != nil {
		log.Printf("admin plans: %v", err)
		v.Error = "Could not read plans."
	}
	v.Plans = plans
	id := formInt64(r, "edit")
	if id > 0 {
		if p, ok, _ := s.st.PlanByID(id); ok {
			v.Edit = &p
		}
	}
	if v.Edit == nil && r.URL.Query().Get("new") == "1" {
		v.Edit = &Plan{Kind: "subscription", Currency: "ZAR", BillingPeriod: "month", PeriodDays: 30, Active: true}
	}
	s.render(w, "admin_plans", v, http.StatusOK)
}

func (s *Server) handleAdminPlanSave(w http.ResponseWriter, r *http.Request) {
	id := formInt64(r, "id")
	var before Plan
	if id > 0 {
		before, _, _ = s.st.PlanByID(id)
	}
	price, err := parseMoneyMinor(r.FormValue("price"))
	if err != nil {
		adminRedirectError(w, r, "/admin/plans?edit="+strconv.FormatInt(id, 10), "bad")
		return
	}
	period, _ := strconv.Atoi(r.FormValue("period_days"))
	p := Plan{
		ID: id, Slug: r.FormValue("slug"), Name: r.FormValue("name"), Kind: r.FormValue("kind"),
		PriceMinor: price, Currency: r.FormValue("currency"), BillingPeriod: r.FormValue("billing_period"),
		PeriodDays: period, Benefits: r.FormValue("benefits"),
		Active: r.FormValue("active") == "1", BestValue: r.FormValue("best_value") == "1",
	}
	got, err := s.st.SavePlan(p)
	if err != nil {
		log.Printf("admin plan save: %v", err)
		adminRedirectError(w, r, "/admin/plans", "save")
		return
	}
	action := "plan.create"
	if id > 0 {
		action = "plan.update"
	}
	s.auditAdmin(r, action, got.Slug, before.Name, got.Name+" "+got.PriceLabel())
	http.Redirect(w, r, "/admin/plans?edit="+strconv.FormatInt(got.ID, 10)+"&saved=plan", http.StatusSeeOther)
}

func (s *Server) handleAdminPlanDelete(w http.ResponseWriter, r *http.Request) {
	id := formInt64(r, "id")
	before, _, _ := s.st.PlanByID(id)
	done, err := s.st.DeletePlan(id)
	if err != nil || !done {
		adminRedirectError(w, r, "/admin/plans", "notfound")
		return
	}
	s.auditAdmin(r, "plan.delete", before.Slug, before.Name, "")
	adminRedirect(w, r, "/admin/plans", "deleted")
}

func (s *Server) handleAdminPlanActive(w http.ResponseWriter, r *http.Request) {
	id := formInt64(r, "id")
	active := r.FormValue("active") == "1"
	if done, err := s.st.SetPlanActive(id, active); err != nil || !done {
		adminRedirectError(w, r, "/admin/plans", "notfound")
		return
	}
	s.auditAdmin(r, "plan.active", strconv.FormatInt(id, 10), "", strconv.FormatBool(active))
	adminRedirect(w, r, "/admin/plans", "plan")
}

func (s *Server) handleAdminPlanMove(w http.ResponseWriter, r *http.Request) {
	id := formInt64(r, "id")
	if err := s.st.MovePlan(id, r.FormValue("dir") == "up"); err != nil {
		log.Printf("admin plan move: %v", err)
		adminRedirectError(w, r, "/admin/plans", "save")
		return
	}
	s.auditAdmin(r, "plan.reorder", strconv.FormatInt(id, 10), "", r.FormValue("dir"))
	adminRedirect(w, r, "/admin/plans", "plan")
}

func (s *Server) handleAdminCoinsPage(w http.ResponseWriter, r *http.Request) {
	v := AdminCoinsView{Title: "Admin · Coin packs", SignedIn: s.viewer(r).SignedIn()}
	v.Notice, v.Error = adminFlash(r.URL.Query().Get("saved"), r.URL.Query().Get("error"))
	packs, err := s.st.CoinPacks(false)
	if err != nil {
		log.Printf("admin coin packs: %v", err)
		v.Error = "Could not read coin packs."
	}
	v.Packs = packs
	id := formInt64(r, "edit")
	if id > 0 {
		if c, ok, _ := s.st.CoinPackByID(id); ok {
			v.Edit = &c
		}
	}
	if v.Edit == nil && r.URL.Query().Get("new") == "1" {
		v.Edit = &CoinPack{Currency: "ZAR", Active: false}
	}
	s.render(w, "admin_coins", v, http.StatusOK)
}

func (s *Server) handleAdminCoinSave(w http.ResponseWriter, r *http.Request) {
	id := formInt64(r, "id")
	price, err := parseMoneyMinor(r.FormValue("price"))
	if err != nil {
		adminRedirectError(w, r, "/admin/coins?edit="+strconv.FormatInt(id, 10), "bad")
		return
	}
	coins, _ := strconv.Atoi(r.FormValue("coins"))
	c := CoinPack{ID: id, Slug: r.FormValue("slug"), Name: r.FormValue("name"), Coins: coins,
		PriceMinor: price, Currency: r.FormValue("currency"), Active: r.FormValue("active") == "1"}
	got, err := s.st.SaveCoinPack(c)
	if err != nil {
		log.Printf("admin coin pack save: %v", err)
		adminRedirectError(w, r, "/admin/coins", "save")
		return
	}
	action := "coinpack.create"
	if id > 0 {
		action = "coinpack.update"
	}
	s.auditAdmin(r, action, got.Slug, "", got.Name)
	http.Redirect(w, r, "/admin/coins?edit="+strconv.FormatInt(got.ID, 10)+"&saved=plan", http.StatusSeeOther)
}

func (s *Server) handleAdminCoinDelete(w http.ResponseWriter, r *http.Request) {
	id := formInt64(r, "id")
	before, _, _ := s.st.CoinPackByID(id)
	done, err := s.st.DeleteCoinPack(id)
	if err != nil || !done {
		adminRedirectError(w, r, "/admin/coins", "notfound")
		return
	}
	s.auditAdmin(r, "coinpack.delete", before.Slug, before.Name, "")
	adminRedirect(w, r, "/admin/coins", "deleted")
}

func (s *Server) handleAdminCoinActive(w http.ResponseWriter, r *http.Request) {
	id := formInt64(r, "id")
	active := r.FormValue("active") == "1"
	if done, err := s.st.SetCoinPackActive(id, active); err != nil || !done {
		adminRedirectError(w, r, "/admin/coins", "notfound")
		return
	}
	s.auditAdmin(r, "coinpack.active", strconv.FormatInt(id, 10), "", strconv.FormatBool(active))
	adminRedirect(w, r, "/admin/coins", "plan")
}

func (s *Server) handleAdminCoinMove(w http.ResponseWriter, r *http.Request) {
	id := formInt64(r, "id")
	if err := s.st.MoveCoinPack(id, r.FormValue("dir") == "up"); err != nil {
		log.Printf("admin coin pack move: %v", err)
		adminRedirectError(w, r, "/admin/coins", "save")
		return
	}
	s.auditAdmin(r, "coinpack.reorder", strconv.FormatInt(id, 10), "", r.FormValue("dir"))
	adminRedirect(w, r, "/admin/coins", "plan")
}

func (s *Server) handleAdminOrdersPage(w http.ResponseWriter, r *http.Request) {
	v := AdminOrdersView{Title: "Admin · Orders", SignedIn: s.viewer(r).SignedIn(), Offset: parsePageParam(r, "offset", 0, 1000000)}
	v.Notice, v.Error = adminFlash(r.URL.Query().Get("saved"), r.URL.Query().Get("error"))
	const limit = 25
	var err error
	var ordersTotal, receiptsTotal, entitlementsTotal int64
	v.Orders, ordersTotal, err = s.st.Orders(limit, v.Offset)
	if err != nil {
		log.Printf("admin orders: %v", err)
		v.Error = "Could not read orders."
	}
	v.Receipts, receiptsTotal, _ = s.st.Receipts(limit, v.Offset)
	v.Entitlements, entitlementsTotal, _ = s.st.Entitlements(limit, v.Offset)
	v.OrdersTotal, v.ReceiptsTotal, v.EntitlementsTotal = int(ordersTotal), int(receiptsTotal), int(entitlementsTotal)
	s.render(w, "admin_orders", v, http.StatusOK)
}
