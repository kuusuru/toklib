package main

import (
	"os"
	"testing"
)

// TestMain lets the whole suite run without a signing key: the ephemeral key is
// a development-only fallback, and production must set TOKLIB_URL_SIGNING_KEY.
func TestMain(m *testing.M) {
	if os.Getenv("TOKLIB_URL_SIGNING_KEY") == "" {
		os.Setenv("TOKLIB_DEV_EPHEMERAL_SIGNING", "1")
	}
	os.Exit(m.Run())
}
