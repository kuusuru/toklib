package main

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Phase 5 store: plans/passes, coin packs, orders and receipts. Every amount is
// an integer number of minor units copied from the plan row by the server, never
// from a request body.

const (
	maxPlanName     = 80
	maxPlanBenefits = 10
	maxBenefitLen   = 120
)

var planBillingPeriods = []string{"day", "week", "month", "year", "once"}

func validBillingPeriod(p string) bool {
	for _, v := range planBillingPeriods {
		if p == v {
			return true
		}
	}
	return false
}

func validCurrency(c string) bool {
	if len(c) != 3 {
		return false
	}
	for _, r := range c {
		if r < 'A' || r > 'Z' {
			return false
		}
	}
	return true
}

// parseMoneyMinor reads a human price ("79", "79.9", "R79.99") as exact minor
// units. No float ever touches the amount.
func parseMoneyMinor(raw string) (int64, error) {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(strings.ToUpper(raw), "R") {
		raw = strings.TrimSpace(raw[1:])
	}
	if raw == "" {
		return 0, errors.New("a price is required")
	}
	if strings.HasPrefix(raw, "-") {
		// A leading minus is rejected outright: "-0.01" would otherwise parse
		// as a zero whole part with an unsigned 1 cent and pass as +0.01.
		return 0, errors.New("the price must be a positive number")
	}
	parts := strings.Split(raw, ".")
	if len(parts) > 2 {
		return 0, errors.New("the price has at most two decimals")
	}
	// Bound before multiplying: whole*100 must never be able to wrap. The
	// largest accepted total is 100000000 minor units = 1000000 whole units.
	const maxWhole = 1000000
	whole, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || whole < 0 {
		return 0, errors.New("the price must be a positive number")
	}
	if whole > maxWhole {
		return 0, errors.New("that price is too high")
	}
	var cents int64
	if len(parts) == 2 {
		c := parts[1]
		if c == "" {
			c = "0"
		}
		if len(c) == 1 {
			c += "0"
		}
		if len(c) > 2 {
			return 0, errors.New("the price has at most two decimals")
		}
		n, cerr := strconv.ParseInt(c, 10, 64)
		if cerr != nil {
			return 0, errors.New("the price has at most two decimals")
		}
		cents = n
	}
	total := whole*100 + cents
	if total > 100000000 {
		return 0, errors.New("that price is too high")
	}
	return total, nil
}

// moneyLabel formats minor units for display: R79, R79.50.
func moneyLabel(minor int64, currency string) string {
	sym := currency + " "
	switch currency {
	case "ZAR":
		sym = "R"
	case "USD":
		sym = "$"
	case "EUR":
		sym = "€"
	case "GBP":
		sym = "£"
	}
	if minor%100 == 0 {
		return fmt.Sprintf("%s%d", sym, minor/100)
	}
	return fmt.Sprintf("%s%d.%02d", sym, minor/100, minor%100)
}

// Plan is one subscription or once-off pass on the storefront.
type Plan struct {
	ID            int64
	Slug          string
	Name          string
	Kind          string
	PriceMinor    int64
	Currency      string
	BillingPeriod string
	PeriodDays    int
	Benefits      string
	Active        bool
	BestValue     bool
	Sort          int
	CreatedAt     int64
	UpdatedAt     int64
}

func (p Plan) PriceLabel() string { return moneyLabel(p.PriceMinor, p.Currency) }

// PeriodLabel is the short line under a plan name.
func (p Plan) PeriodLabel() string {
	switch p.BillingPeriod {
	case "month":
		return "Renews every month"
	case "year":
		return "Billed once a year"
	case "week":
		return "Renews every week"
	case "day":
		return "Renews every day"
	}
	return "Pay once"
}

// BenefitList splits the stored newline-separated benefits.
func (p Plan) BenefitList() []string {
	out := []string{}
	for _, line := range strings.Split(p.Benefits, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// IsPass reports a once-off plan (the 30-day pass).
func (p Plan) IsPass() bool { return p.Kind == "pass" || p.BillingPeriod == "once" }

// CoinPack is one coin tier. Coins stay off in this phase: packs render in admin
// only and checkout refuses them.
type CoinPack struct {
	ID         int64
	Slug       string
	Name       string
	Coins      int
	PriceMinor int64
	Currency   string
	Active     bool
	Sort       int
	CreatedAt  int64
	UpdatedAt  int64
}

func (c CoinPack) PriceLabel() string { return moneyLabel(c.PriceMinor, c.Currency) }

// Order is one checkout attempt. A pending order exists before the provider is
// called; only a succeeded result moves it to paid.
type Order struct {
	ID            int64
	UserID        int64
	ProfileID     int64
	Kind          string
	PlanID        int64
	CoinPackID    int64
	AmountMinor   int64
	Currency      string
	Status        string
	Provider      string
	ProviderRef   string
	FailureReason string
	CreatedAt     int64
	UpdatedAt     int64
	PaidAt        int64
	// ItemName is joined from the plan or coin pack for display.
	ItemName string
}

func (o Order) Code() string       { return fmt.Sprintf("TL-%04d", o.ID) }
func (o Order) PriceLabel() string { return moneyLabel(o.AmountMinor, o.Currency) }
func (o Order) Paid() bool         { return o.Status == "paid" }
func (o Order) Pending() bool      { return o.Status == "pending" }
func (o Order) StatusLabel() string {
	if o.Status == "" {
		return ""
	}
	return strings.ToUpper(o.Status[:1]) + o.Status[1:]
}

func (o Order) When() string { return time.Unix(o.CreatedAt, 0).UTC().Format("2006-01-02 15:04") }

// Receipt is the durable proof of a paid order.
type Receipt struct {
	ID          int64
	OrderID     int64
	UserID      int64
	ProfileID   int64
	Description string
	AmountMinor int64
	Currency    string
	CreatedAt   int64
}

func (r Receipt) Code() string       { return fmt.Sprintf("RC-%04d", r.ID) }
func (r Receipt) PriceLabel() string { return moneyLabel(r.AmountMinor, r.Currency) }
func (r Receipt) When() string       { return time.Unix(r.CreatedAt, 0).UTC().Format("2006-01-02") }

func scanPlan(row interface{ Scan(...any) error }) (Plan, error) {
	var p Plan
	var active, best int
	err := row.Scan(&p.ID, &p.Slug, &p.Name, &p.Kind, &p.PriceMinor, &p.Currency, &p.BillingPeriod, &p.PeriodDays,
		&p.Benefits, &active, &best, &p.Sort, &p.CreatedAt, &p.UpdatedAt)
	p.Active, p.BestValue = active != 0, best != 0
	return p, err
}

const planColumns = `id,slug,name,kind,price_minor,currency,billing_period,period_days,benefits,active,best_value,sort,created_at,updated_at`

func (s *Store) Plans(onlyActive bool) ([]Plan, error) {
	q := `SELECT ` + planColumns + ` FROM plans`
	if onlyActive {
		q += ` WHERE active=1`
	}
	q += ` ORDER BY sort, id`
	rows, err := s.reader().Query(q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Plan{}
	for rows.Next() {
		p, err := scanPlan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) PlanByID(id int64) (Plan, bool, error) {
	p, err := scanPlan(s.reader().QueryRow(`SELECT `+planColumns+` FROM plans WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return p, false, nil
	}
	return p, err == nil, err
}

func (s *Store) PlanBySlug(slug string) (Plan, bool, error) {
	p, err := scanPlan(s.reader().QueryRow(`SELECT `+planColumns+` FROM plans WHERE slug=?`, slug))
	if errors.Is(err, sql.ErrNoRows) {
		return p, false, nil
	}
	return p, err == nil, err
}

// normalizeBenefits caps the count and each line, and keeps one per line.
func normalizeBenefits(raw string) string {
	out := []string{}
	for _, line := range strings.Split(raw, "\n") {
		t := CleanText(line, maxBenefitLen)
		if t == "" {
			continue
		}
		out = append(out, t)
		if len(out) == maxPlanBenefits {
			break
		}
	}
	return strings.Join(out, "\n")
}

// SavePlan inserts (ID 0) or updates one plan. It validates every field the
// storage CHECK also guards, so a bad value fails with a clear Go error first.
func (s *Store) SavePlan(p Plan) (Plan, error) {
	p.Name = CleanText(p.Name, maxPlanName)
	p.Slug = normalizeContentSlug(p.Slug)
	if p.Slug == "" {
		p.Slug = normalizeContentSlug(p.Name)
	}
	if !validContentSlug(p.Slug) {
		return Plan{}, errors.New("plan needs a valid slug")
	}
	if p.Name == "" {
		return Plan{}, errors.New("plan needs a name")
	}
	if p.Kind != "subscription" && p.Kind != "pass" {
		return Plan{}, errors.New("plan kind must be subscription or pass")
	}
	if p.PriceMinor < 0 || p.PriceMinor > 100000000 {
		return Plan{}, errors.New("plan price is out of range")
	}
	if p.Currency == "" {
		p.Currency = "ZAR"
	}
	if !validCurrency(p.Currency) {
		return Plan{}, errors.New("plan currency must be three uppercase letters")
	}
	if !validBillingPeriod(p.BillingPeriod) {
		return Plan{}, errors.New("plan billing period is not allowed")
	}
	if p.PeriodDays < 0 || p.PeriodDays > 3660 {
		return Plan{}, errors.New("plan period days are out of range")
	}
	p.Benefits = normalizeBenefits(p.Benefits)
	now := time.Now().Unix()
	if p.ID > 0 {
		res, err := s.db.Exec(`UPDATE plans SET slug=?,name=?,kind=?,price_minor=?,currency=?,billing_period=?,period_days=?,benefits=?,active=?,best_value=?,updated_at=? WHERE id=?`,
			p.Slug, p.Name, p.Kind, p.PriceMinor, p.Currency, p.BillingPeriod, p.PeriodDays, p.Benefits, boolInt(p.Active), boolInt(p.BestValue), now, p.ID)
		if err != nil {
			return Plan{}, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return Plan{}, ErrNotFound
		}
	} else {
		if p.Sort == 0 {
			_ = s.db.QueryRow(`SELECT COALESCE(MAX(sort),0)+10 FROM plans`).Scan(&p.Sort)
		}
		res, err := s.db.Exec(`INSERT INTO plans(slug,name,kind,price_minor,currency,billing_period,period_days,benefits,active,best_value,sort,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			p.Slug, p.Name, p.Kind, p.PriceMinor, p.Currency, p.BillingPeriod, p.PeriodDays, p.Benefits, boolInt(p.Active), boolInt(p.BestValue), p.Sort, now, now)
		if err != nil {
			return Plan{}, err
		}
		p.ID, _ = res.LastInsertId()
	}
	got, _, err := s.PlanByID(p.ID)
	return got, err
}

func (s *Store) DeletePlan(id int64) (bool, error) {
	res, err := s.db.Exec(`DELETE FROM plans WHERE id=?`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *Store) SetPlanActive(id int64, active bool) (bool, error) {
	res, err := s.db.Exec(`UPDATE plans SET active=?, updated_at=? WHERE id=?`, boolInt(active), time.Now().Unix(), id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *Store) MovePlan(id int64, up bool) error { return s.moveSort("plans", id, up, "", 0) }

// --- Coin packs -------------------------------------------------------------

func scanCoinPack(row interface{ Scan(...any) error }) (CoinPack, error) {
	var c CoinPack
	var active int
	err := row.Scan(&c.ID, &c.Slug, &c.Name, &c.Coins, &c.PriceMinor, &c.Currency, &active, &c.Sort, &c.CreatedAt, &c.UpdatedAt)
	c.Active = active != 0
	return c, err
}

const coinPackColumns = `id,slug,name,coins,price_minor,currency,active,sort,created_at,updated_at`

func (s *Store) CoinPacks(onlyActive bool) ([]CoinPack, error) {
	q := `SELECT ` + coinPackColumns + ` FROM coin_packs`
	if onlyActive {
		q += ` WHERE active=1`
	}
	q += ` ORDER BY sort, id`
	rows, err := s.reader().Query(q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CoinPack{}
	for rows.Next() {
		c, err := scanCoinPack(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) CoinPackByID(id int64) (CoinPack, bool, error) {
	c, err := scanCoinPack(s.reader().QueryRow(`SELECT `+coinPackColumns+` FROM coin_packs WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return c, false, nil
	}
	return c, err == nil, err
}

func (s *Store) CoinPackBySlug(slug string) (CoinPack, bool, error) {
	c, err := scanCoinPack(s.reader().QueryRow(`SELECT `+coinPackColumns+` FROM coin_packs WHERE slug=?`, slug))
	if errors.Is(err, sql.ErrNoRows) {
		return c, false, nil
	}
	return c, err == nil, err
}

func (s *Store) SaveCoinPack(c CoinPack) (CoinPack, error) {
	c.Name = CleanText(c.Name, maxPlanName)
	c.Slug = normalizeContentSlug(c.Slug)
	if c.Slug == "" {
		c.Slug = normalizeContentSlug(c.Name)
	}
	if !validContentSlug(c.Slug) {
		return CoinPack{}, errors.New("coin pack needs a valid slug")
	}
	if c.Name == "" {
		return CoinPack{}, errors.New("coin pack needs a name")
	}
	if c.Coins < 0 || c.Coins > 1000000 {
		return CoinPack{}, errors.New("coin amount is out of range")
	}
	if c.PriceMinor < 0 || c.PriceMinor > 100000000 {
		return CoinPack{}, errors.New("coin pack price is out of range")
	}
	if c.Currency == "" {
		c.Currency = "ZAR"
	}
	if !validCurrency(c.Currency) {
		return CoinPack{}, errors.New("coin pack currency must be three uppercase letters")
	}
	now := time.Now().Unix()
	if c.ID > 0 {
		res, err := s.db.Exec(`UPDATE coin_packs SET slug=?,name=?,coins=?,price_minor=?,currency=?,active=?,updated_at=? WHERE id=?`,
			c.Slug, c.Name, c.Coins, c.PriceMinor, c.Currency, boolInt(c.Active), now, c.ID)
		if err != nil {
			return CoinPack{}, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return CoinPack{}, ErrNotFound
		}
	} else {
		if c.Sort == 0 {
			_ = s.db.QueryRow(`SELECT COALESCE(MAX(sort),0)+10 FROM coin_packs`).Scan(&c.Sort)
		}
		res, err := s.db.Exec(`INSERT INTO coin_packs(slug,name,coins,price_minor,currency,active,sort,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?)`,
			c.Slug, c.Name, c.Coins, c.PriceMinor, c.Currency, boolInt(c.Active), c.Sort, now, now)
		if err != nil {
			return CoinPack{}, err
		}
		c.ID, _ = res.LastInsertId()
	}
	got, _, err := s.CoinPackByID(c.ID)
	return got, err
}

func (s *Store) DeleteCoinPack(id int64) (bool, error) {
	res, err := s.db.Exec(`DELETE FROM coin_packs WHERE id=?`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *Store) SetCoinPackActive(id int64, active bool) (bool, error) {
	res, err := s.db.Exec(`UPDATE coin_packs SET active=?, updated_at=? WHERE id=?`, boolInt(active), time.Now().Unix(), id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *Store) MoveCoinPack(id int64, up bool) error {
	return s.moveSort("coin_packs", id, up, "", 0)
}

// --- Orders and receipts ----------------------------------------------------

const orderColumns = `o.id,o.user_id,o.profile_id,o.kind,o.plan_id,o.coin_pack_id,o.amount_minor,o.currency,o.status,o.provider,o.provider_ref,o.failure_reason,o.created_at,o.updated_at,o.paid_at,COALESCE(p.name,c.name,'')`

const orderFrom = ` FROM orders o LEFT JOIN plans p ON p.id=o.plan_id LEFT JOIN coin_packs c ON c.id=o.coin_pack_id`

func scanOrder(row interface{ Scan(...any) error }) (Order, error) {
	var o Order
	err := row.Scan(&o.ID, &o.UserID, &o.ProfileID, &o.Kind, &o.PlanID, &o.CoinPackID, &o.AmountMinor, &o.Currency,
		&o.Status, &o.Provider, &o.ProviderRef, &o.FailureReason, &o.CreatedAt, &o.UpdatedAt, &o.PaidAt, &o.ItemName)
	return o, err
}

// CreatePlanOrder makes a pending order for an active plan. The amount and
// currency are read from the plan row here, so a client cannot influence them.
func (s *Store) CreatePlanOrder(userID, profileID, planID int64) (Order, error) {
	plan, ok, err := s.PlanByID(planID)
	if err != nil {
		return Order{}, err
	}
	if !ok || !plan.Active {
		return Order{}, ErrNotFound
	}
	now := time.Now().Unix()
	res, err := s.db.Exec(`INSERT INTO orders(user_id,profile_id,kind,plan_id,coin_pack_id,amount_minor,currency,status,provider,created_at,updated_at)
		VALUES(?,?,'plan',?,0,?,?,'pending','placeholder',?,?)`,
		userID, profileID, plan.ID, plan.PriceMinor, plan.Currency, now, now)
	if err != nil {
		return Order{}, err
	}
	id, _ := res.LastInsertId()
	got, ok, err := s.OrderByID(id)
	if !ok && err == nil {
		err = ErrNotFound
	}
	return got, err
}

// CreateCoinPackOrder is the same for a coin pack. The checkout handler refuses
// coin purchases in this phase; the method exists so the real phase has one path.
func (s *Store) CreateCoinPackOrder(userID, profileID, packID int64) (Order, error) {
	pack, ok, err := s.CoinPackByID(packID)
	if err != nil {
		return Order{}, err
	}
	if !ok || !pack.Active {
		return Order{}, ErrNotFound
	}
	now := time.Now().Unix()
	res, err := s.db.Exec(`INSERT INTO orders(user_id,profile_id,kind,plan_id,coin_pack_id,amount_minor,currency,status,provider,created_at,updated_at)
		VALUES(?,?,'coin_pack',0,?,?,?,'pending','placeholder',?,?)`,
		userID, profileID, pack.ID, pack.PriceMinor, pack.Currency, now, now)
	if err != nil {
		return Order{}, err
	}
	id, _ := res.LastInsertId()
	got, ok, err := s.OrderByID(id)
	if !ok && err == nil {
		err = ErrNotFound
	}
	return got, err
}

func (s *Store) OrderByID(id int64) (Order, bool, error) {
	o, err := scanOrder(s.reader().QueryRow(`SELECT `+orderColumns+orderFrom+` WHERE o.id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return o, false, nil
	}
	return o, err == nil, err
}

// OrderForUser is the owner-scoped read used by the success/failed pages.
func (s *Store) OrderForUser(id, userID int64) (Order, bool, error) {
	o, err := scanOrder(s.reader().QueryRow(`SELECT `+orderColumns+orderFrom+` WHERE o.id=? AND o.user_id=?`, id, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return o, false, nil
	}
	return o, err == nil, err
}

// SetOrderResult records the provider's answer. It only moves a pending order,
// so a repeated callback can never pay twice. changed is true only for the one
// transition that may grant an entitlement.
func (s *Store) SetOrderResult(orderID int64, result PaymentResult, provider string) (Order, bool, error) {
	status := "failed"
	if result.Succeeded() {
		status = "paid"
	}
	now := time.Now().Unix()
	res, err := s.db.Exec(`UPDATE orders SET status=?, provider=?, provider_ref=?, failure_reason=?, updated_at=?, paid_at=? WHERE id=? AND status='pending'`,
		status, CleanText(provider, 40), CleanText(result.Reference, 80), CleanText(result.FailureReason, 200), now, func() int64 {
			if status == "paid" {
				return now
			}
			return 0
		}(), orderID)
	if err != nil {
		return Order{}, false, err
	}
	n, _ := res.RowsAffected()
	o, ok, err := s.OrderByID(orderID)
	if !ok && err == nil {
		err = ErrNotFound
	}
	return o, n > 0, err
}

// CreateReceiptForOrder writes one receipt per paid order (UNIQUE order_id), so
// a retry returns the existing receipt instead of a duplicate.
func (s *Store) CreateReceiptForOrder(o Order, description string) (Receipt, bool, error) {
	res, err := s.db.Exec(`INSERT OR IGNORE INTO receipts(order_id,user_id,profile_id,description,amount_minor,currency,created_at) VALUES(?,?,?,?,?,?,?)`,
		o.ID, o.UserID, o.ProfileID, CleanText(description, 200), o.AmountMinor, o.Currency, time.Now().Unix())
	if err != nil {
		return Receipt{}, false, err
	}
	n, _ := res.RowsAffected()
	rec, ok, err := s.ReceiptForOrder(o.ID)
	return rec, n > 0 && ok, err
}

// ReceiptForOrder reads the receipt of one order, if it exists.
func (s *Store) ReceiptForOrder(orderID int64) (Receipt, bool, error) {
	var rec Receipt
	err := s.reader().QueryRow(`SELECT id,order_id,user_id,profile_id,description,amount_minor,currency,created_at FROM receipts WHERE order_id=?`, orderID).
		Scan(&rec.ID, &rec.OrderID, &rec.UserID, &rec.ProfileID, &rec.Description, &rec.AmountMinor, &rec.Currency, &rec.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return rec, false, nil
	}
	return rec, err == nil, err
}

// Orders pages every order newest first, with the item name joined.
func (s *Store) Orders(limit, offset int) ([]Order, int64, error) {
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
	rows, err := s.reader().Query(`SELECT `+orderColumns+orderFrom+` ORDER BY o.id DESC LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, total, err
	}
	defer rows.Close()
	out := []Order{}
	for rows.Next() {
		o, err := scanOrder(rows)
		if err != nil {
			return out, total, err
		}
		out = append(out, o)
	}
	return out, total, rows.Err()
}

// Receipts pages receipts newest first.
func (s *Store) Receipts(limit, offset int) ([]Receipt, int64, error) {
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	if offset < 0 {
		offset = 0
	}
	var total int64
	if err := s.reader().QueryRow(`SELECT COUNT(*) FROM receipts`).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.reader().Query(`SELECT id,order_id,user_id,profile_id,description,amount_minor,currency,created_at FROM receipts ORDER BY id DESC LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, total, err
	}
	defer rows.Close()
	out := []Receipt{}
	for rows.Next() {
		var rec Receipt
		if err := rows.Scan(&rec.ID, &rec.OrderID, &rec.UserID, &rec.ProfileID, &rec.Description, &rec.AmountMinor, &rec.Currency, &rec.CreatedAt); err != nil {
			return out, total, err
		}
		out = append(out, rec)
	}
	return out, total, rows.Err()
}

// Entitlements pages the local access grants so the admin can see what a
// payment produced.
func (s *Store) Entitlements(limit, offset int) ([]Entitlement, int64, error) {
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	if offset < 0 {
		offset = 0
	}
	var total int64
	if err := s.reader().QueryRow(`SELECT COUNT(*) FROM entitlements`).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.reader().Query(`SELECT id,user_id,profile_id,kind,drama_id,expires_at,created_at FROM entitlements ORDER BY id DESC LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, total, err
	}
	defer rows.Close()
	out := []Entitlement{}
	for rows.Next() {
		var e Entitlement
		if err := rows.Scan(&e.ID, &e.UserID, &e.ProfileID, &e.Kind, &e.DramaID, &e.ExpiresAt, &e.CreatedAt); err != nil {
			return out, total, err
		}
		out = append(out, e)
	}
	return out, total, rows.Err()
}

// EntitlementUntil is the display expiry: "No expiry" for an open grant.
func (e Entitlement) Until() string {
	if e.ExpiresAt == 0 {
		return "No expiry"
	}
	return time.Unix(e.ExpiresAt, 0).UTC().Format("2 Jan 2006")
}

// Granted is the creation date for the admin list.
func (e Entitlement) Granted() string {
	return time.Unix(e.CreatedAt, 0).UTC().Format("2006-01-02 15:04")
}
