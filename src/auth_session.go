package main

import (
	"crypto/rand"
	"encoding/base64"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// Browser session endpoints.
//
// Clerk's own __session cookie is a short-lived JWT: on a page that does not load Clerk
// JS it expires after about a minute and the visitor is dropped. After a Clerk sign-in the
// browser posts here with a fresh Bearer token, and the server issues its own revocable,
// SQLite-backed cookie that app pages can keep using without Clerk JS.

const sessionCookieName = "toklib_session"

// sessionTTL is bounded: 14 days by default, 1 hour to 30 days when the deployment
// overrides it. A bad value falls back to the default instead of failing the request.
func sessionTTL() time.Duration {
	hours := 14 * 24
	if v := strings.TrimSpace(os.Getenv("TOKLIB_SESSION_TTL_HOURS")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 1 && n <= 24*30 {
			hours = n
		}
	}
	return time.Duration(hours) * time.Hour
}

func newSessionToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// setSessionCookie writes the session cookie. Secure follows the browser-facing scheme
// (TLS wins over a forwarded header), so the cookie is never sent over plain http.
func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, tok string, maxAge int) {
	c := &http.Cookie{
		Name:     sessionCookieName,
		Value:    tok,
		Path:     "/",
		HttpOnly: true,
		Secure:   requestHTTPS(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   maxAge,
	}
	if maxAge < 0 {
		c.Expires = time.Unix(1, 0)
	}
	http.SetCookie(w, c)
}

// sessionViewer resolves the viewer from our own cookie. A missing, expired or revoked
// row is a plain anonymous fallthrough, never an error for the page.
func (s *Server) sessionViewer(r *http.Request, tok string) (Viewer, bool) {
	ss, ok, err := s.st.SessionByTokenHash(hashSessionToken(tok))
	if err != nil || !ok {
		return Viewer{}, false
	}
	u, err := s.st.UserByID(ss.UserID)
	if err != nil {
		return Viewer{}, false
	}
	v := s.viewerForUser(r, u.ClerkID, u.ID, u.Role)
	return v, true
}

// handleAuthSession exchanges a verified Clerk Bearer token for the server session.
// The token is never logged or echoed: only the rejection reason is.
func (s *Server) handleAuthSession(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	tok := ""
	if a := r.Header.Get("Authorization"); strings.HasPrefix(a, "Bearer ") {
		tok = strings.TrimSpace(strings.TrimPrefix(a, "Bearer "))
	}
	if tok == "" {
		log.Printf("auth session rejected: no bearer token")
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "missing token"})
		return
	}
	if s.clerk == nil {
		log.Printf("auth session rejected: Clerk is not configured")
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "sign-in is not configured"})
		return
	}
	claims, err := s.clerk.verify(tok)
	if err != nil {
		// The error carries a reason, never the token.
		log.Printf("auth session rejected: %v", err)
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "invalid token"})
		return
	}
	u, err := s.st.UpsertUser(claims.Sub)
	if err != nil {
		log.Printf("auth session user: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "could not save the session"})
		return
	}
	v := s.viewerForUser(r, claims.Sub, u.ID, u.Role)
	raw, err := newSessionToken()
	if err != nil {
		log.Printf("auth session token: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "could not save the session"})
		return
	}
	ttl := sessionTTL()
	if err := s.st.CreateSession(u.ID, v.ProfileID, hashSessionToken(raw), time.Now().Add(ttl).Unix(), r.UserAgent(), adminClientIP(r)); err != nil {
		log.Printf("auth session store: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "could not save the session"})
		return
	}
	s.setSessionCookie(w, r, raw, int(ttl.Seconds()))
	redirect := "/profiles"
	if v.Role == "admin" {
		redirect = "/admin"
	} else if v.ProfileID > 0 {
		if picks, err := s.st.ProfileGenres(v.ProfileID); err == nil && len(picks) == 0 {
			redirect = "/onboarding"
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "signed_in": true, "redirect": redirect})
}

// handleAuthSignout revokes the server session and clears the cookie. The global
// Handler already refuses cross-site POSTs and the cookie is SameSite=Lax, so a
// third-party page cannot trigger this.
func (s *Server) handleAuthSignout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
		if err := s.st.RevokeSession(hashSessionToken(c.Value)); err != nil {
			log.Printf("auth signout revoke: %v", err)
		}
	}
	s.setSessionCookie(w, r, "", -1)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
