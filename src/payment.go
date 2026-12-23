package main

import (
	"context"
	"strconv"
	"strings"
)

// Phase 5 placeholder payment layer. No real money moves here: there is no
// network client, no provider key and no card field anywhere in this path. The
// real provider will be swapped in behind PaymentProvider later.

const (
	paymentSucceeded = "succeeded"
	paymentDeclined  = "declined"
)

// paymentMethods is the allow-list a checkout form may name. The placeholder
// ignores the choice beyond recording it; a real provider would not.
var paymentMethods = []string{"card", "apple_pay", "google_pay", "eft", "capitec", "wallet"}

func validPaymentMethod(m string) bool {
	for _, v := range paymentMethods {
		if m == v {
			return true
		}
	}
	return false
}

// paymentMethodLabel is the human name for a method.
func paymentMethodLabel(m string) string {
	switch m {
	case "card":
		return "Card"
	case "apple_pay":
		return "Apple Pay"
	case "google_pay":
		return "Google Pay"
	case "eft":
		return "Instant EFT"
	case "capitec":
		return "Capitec Pay"
	case "wallet":
		return "Wallet"
	}
	return m
}

// PaymentRequest is everything a provider may see. Deliberately absent: a card
// number, a CVV, an expiry, a holder name. TestOutcome exists only because this
// is the placeholder; a real provider never receives it.
type PaymentRequest struct {
	OrderID     int64
	AmountMinor int64
	Currency    string
	Method      string
	TestOutcome string
	Description string
}

// PaymentResult is the provider's answer. Reference is a provider-side id, never
// a secret and never a card fragment.
type PaymentResult struct {
	Status        string
	Reference     string
	FailureReason string
}

func (r PaymentResult) Succeeded() bool { return r.Status == paymentSucceeded }

// PaymentProvider is the only way the server asks for money. Charge must be
// idempotent per order id.
type PaymentProvider interface {
	Name() string
	Charge(ctx context.Context, req PaymentRequest) (PaymentResult, error)
}

// PlaceholderProvider always answers immediately, with no network and no keys.
// The deterministic rule: a test outcome of "decline" declines, anything else
// succeeds. Real money can only arrive with a real implementation.
type PlaceholderProvider struct{}

func (PlaceholderProvider) Name() string { return "placeholder" }

func (PlaceholderProvider) Charge(_ context.Context, req PaymentRequest) (PaymentResult, error) {
	if !validPaymentMethod(req.Method) {
		return PaymentResult{Status: paymentDeclined, FailureReason: "Unknown payment method."}, nil
	}
	if strings.EqualFold(strings.TrimSpace(req.TestOutcome), "decline") {
		return PaymentResult{Status: paymentDeclined, FailureReason: "The test payment was declined."}, nil
	}
	return PaymentResult{Status: paymentSucceeded, Reference: "test-order-" + strconv.FormatInt(req.OrderID, 10)}, nil
}

// paymentProvider is the single provider the server uses. One function to swap
// when a real one exists.
func paymentProvider() PaymentProvider { return PlaceholderProvider{} }
