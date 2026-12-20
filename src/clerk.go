package main

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Clerk session-token verification for Phase 2 sign-in. Tokens are RS256 JWTs issued by
// Clerk; the signing keys come from the instance JWKS and stay cached in memory, so a
// token check never costs a network call once the keys are known.

var errClerkUnauthorized = errors.New("unauthorized")

type clerkClaims struct {
	Sub string `json:"sub"`
	Iss string `json:"iss"`
	Azp string `json:"azp"`
	Exp int64  `json:"exp"`
	Nbf int64  `json:"nbf"`
	Iat int64  `json:"iat"`
}

type jwksKey struct {
	Kid string `json:"kid"`
	Kty string `json:"kty"`
	Alg string `json:"alg"`
	Use string `json:"use"`
	N   string `json:"n"`
	E   string `json:"e"`
}

type jwksDoc struct {
	Keys []jwksKey `json:"keys"`
}

const (
	jwksTTL      = time.Hour
	jwksMinRetry = 30 * time.Second
	// clerkJSVersion pins the browser SDK served from the instance frontend API, and
	// clerkUIVersion pins the separate UI bundle it needs since Clerk v6.
	clerkJSVersion = "6.50.6"
	clerkUIVersion = "1"
)

// clerkScriptURL is the pinned browser SDK for the instance, or "" when not configured.
func clerkScriptURL() string {
	if api := clerkFrontendAPI(); api != "" {
		return "https://" + api + "/npm/@clerk/clerk-js@" + clerkJSVersion + "/dist/clerk.browser.js"
	}
	return ""
}

// clerkUIURL is the pinned UI bundle Clerk v6 mounts components from.
func clerkUIURL() string {
	if api := clerkFrontendAPI(); api != "" {
		return "https://" + api + "/npm/@clerk/ui@" + clerkUIVersion + "/dist/ui.browser.js"
	}
	return ""
}

type jwksCache struct {
	mu      sync.Mutex
	keys    map[string]*rsa.PublicKey
	fetched time.Time
	client  *http.Client
	url     string
	// issuer is optional: when set, a token's iss must match it.
	issuer string
}

func newJWKSCache(url, issuer string) *jwksCache {
	return &jwksCache{url: url, issuer: issuer, client: &http.Client{Timeout: 5 * time.Second}}
}

// clerkFrontendAPI derives the Clerk frontend API host from the publishable key
// (pk_test_/pk_live_ + base64("host$") on older keys, the host directly on newer ones),
// unless the deployment sets it explicitly.
func clerkFrontendAPI() string {
	if d := strings.TrimSpace(os.Getenv("TOKLIB_CLERK_FRONTEND_API")); d != "" {
		return d
	}
	pk := strings.TrimSpace(os.Getenv("CLERK_PUBLISHABLE_KEY"))
	for _, prefix := range []string{"pk_test_", "pk_live_"} {
		pk = strings.TrimPrefix(pk, prefix)
	}
	if pk == "" {
		return ""
	}
	for _, enc := range []*base64.Encoding{base64.RawURLEncoding, base64.StdEncoding, base64.RawStdEncoding} {
		if b, err := enc.DecodeString(pk); err == nil {
			dom := strings.TrimSuffix(strings.TrimSpace(string(b)), "$")
			if strings.Contains(dom, ".") {
				return dom
			}
		}
	}
	if strings.Contains(pk, ".") {
		return pk
	}
	return ""
}

func clerkJWKSURL() string {
	if u := strings.TrimSpace(os.Getenv("TOKLIB_CLERK_JWKS_URL")); u != "" {
		return u
	}
	if api := clerkFrontendAPI(); api != "" {
		return "https://" + api + "/.well-known/jwks.json"
	}
	return ""
}

func clerkIssuer() string {
	if iss := strings.TrimSpace(os.Getenv("TOKLIB_CLERK_ISSUER")); iss != "" {
		return iss
	}
	if api := clerkFrontendAPI(); api != "" {
		return "https://" + api
	}
	return ""
}

func (c *jwksCache) fetchLocked() error {
	resp, err := c.client.Get(c.url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errClerkUnauthorized
	}
	var doc jwksDoc
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		return err
	}
	keys := make(map[string]*rsa.PublicKey, len(doc.Keys))
	for _, k := range doc.Keys {
		if k.Kty != "RSA" || k.N == "" || k.E == "" {
			continue
		}
		nb, err := base64.RawURLEncoding.DecodeString(k.N)
		if err != nil {
			continue
		}
		eb, err := base64.RawURLEncoding.DecodeString(k.E)
		if err != nil {
			continue
		}
		keys[k.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(nb), E: int(new(big.Int).SetBytes(eb).Int64())}
	}
	if len(keys) == 0 {
		return errClerkUnauthorized
	}
	c.keys = keys
	c.fetched = time.Now()
	return nil
}

func (c *jwksCache) key(kid string) (*rsa.PublicKey, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if k, ok := c.keys[kid]; ok && time.Since(c.fetched) < jwksTTL {
		return k, nil
	}
	// A rotated key (unknown kid) refetches, but never more often than the retry floor.
	if c.keys != nil && time.Since(c.fetched) < jwksMinRetry {
		if k, ok := c.keys[kid]; ok {
			return k, nil
		}
		return nil, errClerkUnauthorized
	}
	if err := c.fetchLocked(); err != nil && c.keys == nil {
		return nil, err
	}
	if k, ok := c.keys[kid]; ok {
		return k, nil
	}
	return nil, errClerkUnauthorized
}

// verify checks the RS256 signature, exp/nbf and (when known) the issuer.
func (c *jwksCache) verify(token string) (*clerkClaims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, errClerkUnauthorized
	}
	headRaw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, errClerkUnauthorized
	}
	var hdr struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if json.Unmarshal(headRaw, &hdr) != nil || hdr.Alg != "RS256" {
		return nil, errClerkUnauthorized
	}
	pub, err := c.key(hdr.Kid)
	if err != nil {
		return nil, err
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, errClerkUnauthorized
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, sum[:], sig); err != nil {
		return nil, errClerkUnauthorized
	}
	claimsRaw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, errClerkUnauthorized
	}
	var claims clerkClaims
	if json.Unmarshal(claimsRaw, &claims) != nil || claims.Sub == "" {
		return nil, errClerkUnauthorized
	}
	now := time.Now().Unix()
	if claims.Exp == 0 || now >= claims.Exp {
		return nil, errClerkUnauthorized
	}
	if claims.Nbf != 0 && now+60 < claims.Nbf {
		return nil, errClerkUnauthorized
	}
	if c.issuer != "" && claims.Iss != c.issuer {
		return nil, errClerkUnauthorized
	}
	// azp pins the origin that started the session to the public site when the
	// deployment names one, so a token minted for another app is refused here.
	if origin := strings.TrimSuffix(strings.TrimSpace(os.Getenv("TOKLIB_PUBLIC_ORIGIN")), "/"); origin != "" && strings.TrimSuffix(claims.Azp, "/") != origin {
		return nil, errClerkUnauthorized
	}
	return &claims, nil
}

// Viewer is who a request acts as. Anonymous requests keep profile 0 (the legacy
// profile); a signed-in user always acts on one of their own profiles.
type Viewer struct {
	ClerkID   string
	UserID    int64
	ProfileID int64
	Role      string
}

func (v Viewer) SignedIn() bool { return v.ClerkID != "" }

// DataProfile is the profile a request may read or write. Anonymous requests have
// none: profile 0 holds legacy rows and is never served to signed-out visitors.
func (v Viewer) DataProfile() (int64, bool) {
	if v.SignedIn() && v.ProfileID > 0 {
		return v.ProfileID, true
	}
	return 0, false
}

// viewerCache memoises the resolved viewer for one request: verification and the
// profile lookup run once, not once per call site.
type viewerCache struct {
	v    Viewer
	done bool
}

type viewerKey struct{}

// withViewerCache seeds the per-request cache; Handler installs it on every request.
func withViewerCache(r *http.Request) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), viewerKey{}, &viewerCache{}))
}

func (s *Server) viewer(r *http.Request) Viewer {
	if c, ok := r.Context().Value(viewerKey{}).(*viewerCache); ok {
		if c.done {
			return c.v
		}
		c.v, c.done = s.resolveViewer(r), true
		return c.v
	}
	return s.resolveViewer(r)
}

// resolveViewer accepts either our own long-lived server session cookie or a Clerk
// session (the __session cookie or a Bearer token). The server session is checked first:
// it outlives Clerk's short-lived JWT on pages that never load Clerk JS.
func (s *Server) resolveViewer(r *http.Request) Viewer {
	if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
		if v, ok := s.sessionViewer(r, c.Value); ok {
			return v
		}
	}
	tok := ""
	if c, err := r.Cookie("__session"); err == nil {
		tok = c.Value
	}
	if a := r.Header.Get("Authorization"); strings.HasPrefix(a, "Bearer ") {
		tok = strings.TrimSpace(strings.TrimPrefix(a, "Bearer "))
	}
	if tok == "" || s.clerk == nil {
		return Viewer{}
	}
	claims, err := s.clerk.verify(tok)
	if err != nil {
		return Viewer{}
	}
	u, err := s.st.UpsertUser(claims.Sub)
	if err != nil {
		return Viewer{}
	}
	return s.viewerForUser(r, claims.Sub, u.ID, u.Role)
}

// viewerForUser resolves the acting profile for a known user: the X-Profile-Id header
// only counts when that profile belongs to the user, otherwise the user's first profile
// (created on first sign-in) is used.
func (s *Server) viewerForUser(r *http.Request, clerkID string, userID int64, role string) Viewer {
	v := Viewer{ClerkID: clerkID, UserID: userID, Role: role}
	for _, id := range strings.Split(os.Getenv("TOKLIB_ADMIN_USER_IDS"), ",") {
		if strings.TrimSpace(id) == clerkID {
			v.Role = "admin"
		}
	}
	profs, err := s.st.ProfilesForUser(userID)
	if err != nil {
		return v
	}
	if pid, perr := strconv.ParseInt(r.Header.Get("X-Profile-Id"), 10, 64); perr == nil && pid > 0 {
		for _, p := range profs {
			if p.ID == pid {
				v.ProfileID = p.ID
				return v
			}
		}
	}
	// Cookie set by the watch branch (toklib_profile, SameSite=Lax): only a
	// profile of this user counts, exactly like the header.
	if c, cerr := r.Cookie(profileCookieName); cerr == nil {
		if pid, perr := strconv.ParseInt(strings.TrimSpace(c.Value), 10, 64); perr == nil && pid > 0 {
			for _, p := range profs {
				if p.ID == pid {
					v.ProfileID = p.ID
					return v
				}
			}
		}
	}
	if len(profs) == 0 {
		if p, cerr := s.st.CreateProfile(userID, "Me"); cerr == nil {
			v.ProfileID = p.ID
		}
		return v
	}
	v.ProfileID = profs[0].ID
	return v
}
