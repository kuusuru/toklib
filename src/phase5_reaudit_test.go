package main

import (
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// Phase 5 re-audit follow-ups (24 Dec 2026): parseMoneyMinor must reject an
// overflow before it multiplies, and the admin price hint must name the
// currency code instead of assuming rand.

func TestParseMoneyMinorBoundsBeforeMultiply(t *testing.T) {
	tooHigh := []string{
		"92233720368547759",   // whole*100 would wrap negative
		"9223372036854775807", // MaxInt64 whole units
		"184467440737095516",  // wraps to a small positive after *100
		"1000001",             // one unit over the cap
		"1000000.01",          // cap + 1 cent
		"R1000001",
		"R184467440737095516",
		" 99999999999999999999 ",
		"-0.01",
		"-1",
		"-0",
		"R-0.01",
	}
	for _, in := range tooHigh {
		got, err := parseMoneyMinor(in)
		if err == nil {
			t.Errorf("parseMoneyMinor(%q) = %d, nil; want an overflow error", in, got)
		}
		if got < 0 {
			t.Errorf("parseMoneyMinor(%q) returned a negative amount %d", in, got)
		}
	}

	ok := map[string]int64{
		"79":         7900,
		"79.5":       7950,
		"79.99":      7999,
		"R79.99":     7999,
		"0":          0,
		"1000000":    100000000, // exactly the cap
		"1000000.00": 100000000,
	}
	for in, want := range ok {
		got, err := parseMoneyMinor(in)
		if err != nil || got != want {
			t.Errorf("parseMoneyMinor(%q) = %d, %v; want %d, nil", in, got, err, want)
		}
	}
}

// The overflow string used in the auditor's finding is refused by the admin
// save route too, and leaves the plan untouched.
func TestPhase5AdminPlanSaveRejectsOverflowPrice(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	before, _, _ := env.st.PlanByID(1)
	for _, bad := range []string{
		"92233720368547759",
		"184467440737095516",
		"18446744073709551.616",
	} {
		resp := env.postForm(t, "/admin/plans/save", url.Values{
			"id": {"1"}, "name": {"Monthly"}, "slug": {"monthly"}, "kind": {"subscription"},
			"price": {bad}, "currency": {"ZAR"}, "billing_period": {"month"}, "period_days": {"30"},
		})
		if loc := resp.Header.Get("Location"); !strings.Contains(loc, "error=bad") {
			t.Fatalf("overflow price %q redirected to %q, want error=bad", bad, loc)
		}
	}
	after, _, _ := env.st.PlanByID(1)
	if after.PriceMinor != before.PriceMinor || after.PriceMinor < 0 {
		t.Fatalf("plan price changed by an overflow input: before %d after %d", before.PriceMinor, after.PriceMinor)
	}
}

// The admin editors must not say "rand": the currency field is editable, so the
// hint names the currency code and the price is described in major units.
func TestPhase5AdminPriceHintNamesCurrencyCode(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	for _, path := range []string{"/admin/plans?new=1", "/admin/coins?new=1"} {
		status, body := env.get(t, path)
		if status != 200 {
			t.Fatalf("%s = %d", path, status)
		}
		low := strings.ToLower(body)
		if strings.Contains(low, "price in rand") || strings.Contains(low, "rand:") {
			t.Errorf("%s still says the price is in rand", path)
		}
		if !strings.Contains(low, "currency code") {
			t.Errorf("%s price hint does not mention the currency code", path)
		}
		if !strings.Contains(body, `name="currency"`) {
			t.Errorf("%s has no currency field", path)
		}
		if !strings.Contains(low, "currency code, e.g. zar") {
			t.Errorf("%s currency field has no currency-code hint of its own", path)
		}
	}
	// Seeded plan price is prefilled in major units and round-trips exactly.
	p1, _, _ := env.st.PlanByID(1)
	status, body := env.get(t, "/admin/plans?edit=1")
	want := `value="` + strconv.FormatInt(p1.PriceMinor/100, 10) + `"`
	if status != 200 || !strings.Contains(body, want) {
		t.Fatalf("/admin/plans?edit=1 = %d, want prefilled %s (plan price %d)", status, want, p1.PriceMinor)
	}
}

// The provider the server uses is the placeholder and nothing else, and coins
// stay off the storefront and API.
func TestPhase5ReauditProviderIsPlaceholderOnly(t *testing.T) {
	if got := paymentProvider().Name(); got != "placeholder" {
		t.Fatalf("paymentProvider().Name() = %q, want placeholder", got)
	}
	if _, ok := paymentProvider().(PlaceholderProvider); !ok {
		t.Fatalf("paymentProvider() is %T, want PlaceholderProvider", paymentProvider())
	}
	if coinsEnabled {
		t.Fatal("coinsEnabled must be false")
	}
}
