package main

import (
	"crypto/rand"
	"crypto/rsa"
	"net/http"
	"testing"
	"time"
)

// Clerk-backed tests need a verifier and a token. These helpers mint both locally:
// no network, no real Clerk keys.

// testClerkSetup points the process at a local JWKS and issuer. Call it before a
// server is constructed, then send the returned cookie with requests.
func testClerkSetup(t *testing.T, sub string) *http.Cookie {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	srv := jwksServer(t, "k1", &key.PublicKey, nil)
	t.Setenv("TOKLIB_CLERK_JWKS_URL", srv.URL)
	t.Setenv("TOKLIB_CLERK_ISSUER", "https://clerk.test")
	tok := signTestJWT(t, key, "k1", map[string]any{"sub": sub, "iss": "https://clerk.test", "exp": time.Now().Add(time.Hour).Unix()})
	return &http.Cookie{Name: "__session", Value: tok}
}

// signedInServer builds a Server over st with a local Clerk verifier, and returns it
// with a session cookie and the profile id that belongs to the signed-in user.
func signedInServer(t *testing.T, st *Store) (*Server, *http.Cookie, int64) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	srv := jwksServer(t, "k1", &key.PublicKey, nil)
	s := &Server{st: st, clerk: newJWKSCache(srv.URL, "https://clerk.test")}
	tok := signTestJWT(t, key, "k1", map[string]any{"sub": "user_test", "iss": "https://clerk.test", "exp": time.Now().Add(time.Hour).Unix()})
	u, err := st.UpsertUser("user_test")
	if err != nil {
		t.Fatal(err)
	}
	prof, err := st.CreateProfile(u.ID, "Me")
	if err != nil {
		t.Fatal(err)
	}
	return s, &http.Cookie{Name: "__session", Value: tok}, prof.ID
}

// testProfile creates the user and default profile a signed-in request would.
func testProfile(t *testing.T, st *Store, sub string) int64 {
	t.Helper()
	u, err := st.UpsertUser(sub)
	if err != nil {
		t.Fatal(err)
	}
	prof, err := st.CreateProfile(u.ID, "Me")
	if err != nil {
		t.Fatal(err)
	}
	return prof.ID
}
