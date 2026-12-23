package main

import (
	"crypto/subtle"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
)

// Secure tunnel admin access.
//
// Two ways in:
//   - A direct loopback request (the server's own ops path, no forwarding headers)
//     keeps the old behaviour: open when no token is configured, otherwise the token.
//   - Anything arriving through the tunnel must be a Clerk-signed-in admin whose user id
//     is in TOKLIB_ADMIN_USER_IDS. ?token= is never accepted over forwarded requests, so
//     no token ever appears in a URL, a log or a Referer.
//
// HTML views get a clean redirect to /admin/login when signed out, or a plain 403 for a
// signed-in non-admin. API and mutating paths get a plain 404/403 with no data and no HTML
// redirect.

const adminCookie = "toklib_admin"

func adminTokenConfigured() bool {
	return strings.TrimSpace(os.Getenv("TOKLIB_ADMIN_TOKEN")) != ""
}

func subtleEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// adminTokenValid checks the loopback token path: ?token= or the cookie set from it.
func adminTokenValid(r *http.Request) bool {
	tok := strings.TrimSpace(os.Getenv("TOKLIB_ADMIN_TOKEN"))
	if tok == "" {
		return true
	}
	if q := r.URL.Query().Get("token"); q != "" && subtleEqual(q, tok) {
		return true
	}
	if c, err := r.Cookie(adminCookie); err == nil && subtleEqual(c.Value, tok) {
		return true
	}
	return false
}

// adminRequestForwarded reports whether a proxy forwarded this request (the tunnel sets
// CF-Connecting-IP, X-Forwarded-For and/or X-Forwarded-Proto).
func adminRequestForwarded(r *http.Request) bool {
	return r.Header.Get("CF-Connecting-IP") != "" ||
		r.Header.Get("X-Forwarded-For") != "" ||
		r.Header.Get("Forwarded") != "" || r.Header.Get("X-Real-IP") != "" ||
		strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")) != ""
}

// requestHTTPS reports the browser-facing scheme. TLS on the connection wins over a
// forwarding header: a spoofed X-Forwarded-Proto: http cannot downgrade a real TLS request.
func requestHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	p := strings.ToLower(strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0]))
	return p == "https"
}

func loopbackRequest(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// adminHTMLView reports a human-facing admin page, the only kind of request that may get
// a login redirect. API paths and every non-GET stay machine answers.
func adminHTMLView(r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	p := r.URL.Path
	if strings.HasPrefix(p, "/admin/api/") || strings.HasPrefix(p, "/api/") {
		return false
	}
	// A file request (qr.png and friends) is not a page: it must not get a login
	// redirect that a browser would try to render as an image.
	last := p[strings.LastIndex(p, "/")+1:]
	return !strings.Contains(last, ".")
}

type adminVerdict int

const (
	adminAllow adminVerdict = iota
	adminLogin
	adminDeny
	adminHide
)

func (s *Server) adminVerdict(r *http.Request) adminVerdict {
	// A kids profile is refused the admin area even on the local path and even
	// when the account holds the admin role: the restriction belongs to the
	// active profile, not the account.
	if s.viewerIsKids(r) {
		if adminHTMLView(r) {
			return adminDeny
		}
		return adminHide
	}
	if !adminRequestForwarded(r) && loopbackRequest(r) {
		if adminTokenConfigured() && !adminTokenValid(r) {
			return adminHide
		}
		return adminAllow
	}
	pv := s.viewer(r)
	if !pv.SignedIn() {
		if adminHTMLView(r) {
			return adminLogin
		}
		return adminHide
	}
	if pv.Role != "admin" {
		if adminHTMLView(r) {
			return adminDeny
		}
		return adminHide
	}
	return adminAllow
}

// adminActor is the audit identity: the Clerk user id, "loopback" for the local ops
// path, or "anonymous". It is never a token, cookie or password.
func (s *Server) adminActor(r *http.Request) string {
	if pv := s.viewer(r); pv.SignedIn() {
		return pv.ClerkID
	}
	if !adminRequestForwarded(r) && loopbackRequest(r) {
		return "loopback"
	}
	return "anonymous"
}

func adminClientIP(r *http.Request) string {
	if ip := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); ip != "" {
		return ip
	}
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		return strings.TrimSpace(strings.Split(xff, ",")[0])
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

// adminAudit writes one structured line per admin access decision. Only the actor, the
// request shape and the outcome: no token, cookie, query string or body.
func adminAudit(r *http.Request, actor, outcome string) {
	log.Printf("admin audit actor=%q method=%s path=%q action=access outcome=%s ip=%q",
		actor, r.Method, r.URL.Path, outcome, adminClientIP(r))
}

// setAdminHeaders applies the admin response policy: never cached, never indexed, never
// framed. The Clerk frontend origin stays allowed for frames only through s.csp() when
// sign-in is configured.
func (s *Server) setAdminHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Cloudflare-CDN-Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.Header().Set("Content-Security-Policy", s.csp()+"; frame-ancestors 'none'")
}

// adminOnly is the gate on every admin route.
func (s *Server) adminOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.setAdminHeaders(w)
		verdict := s.adminVerdict(r)
		actor := s.adminActor(r)
		switch verdict {
		case adminLogin:
			adminAudit(r, actor, "redirect_login")
			// A clean target: any ?token= in the refused URL never reaches the next
			// page's Referer.
			http.Redirect(w, r, "/admin/login", http.StatusFound)
			return
		case adminDeny:
			adminAudit(r, actor, "forbidden")
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			http.Error(w, "this account is not allowed to use the admin area", http.StatusForbidden)
			return
		case adminHide:
			adminAudit(r, actor, "not_found")
			http.NotFound(w, r)
			return
		}
		adminAudit(r, actor, "allowed")
		// Loopback ?token= auth: keep the token out of later URLs and subresources.
		if !adminRequestForwarded(r) {
			if tok := strings.TrimSpace(os.Getenv("TOKLIB_ADMIN_TOKEN")); tok != "" {
				if q := r.URL.Query().Get("token"); q != "" && subtleEqual(q, tok) {
					http.SetCookie(w, &http.Cookie{Name: adminCookie, Value: tok, Path: "/", HttpOnly: true, Secure: requestHTTPS(r), SameSite: http.SameSiteStrictMode})
					if r.Method == http.MethodGet {
						u := *r.URL
						qv := u.Query()
						qv.Del("token")
						u.RawQuery = qv.Encode()
						http.Redirect(w, r, u.String(), http.StatusFound)
						return
					}
				}
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		next(w, r)
	}
}

// AdminLoginView is the dedicated /admin/login page.
type AdminLoginView struct {
	Title          string
	Enabled        bool
	SignedIn       bool
	IsAdmin        bool
	PublishableKey string
	FrontendAPI    string
	ClerkScript    string
	ClerkUI        string
}

// handleAdminLoginPage is the one admin route outside the gate: it is the way in.
func (s *Server) handleAdminLoginPage(w http.ResponseWriter, r *http.Request) {
	s.setAdminHeaders(w)
	pv := s.viewer(r)
	if pv.SignedIn() && pv.Role == "admin" {
		adminAudit(r, pv.ClerkID, "already_admin")
		http.Redirect(w, r, "/admin", http.StatusFound)
		return
	}
	v := AdminLoginView{Title: "Admin sign in", Enabled: clerkConfigured(), SignedIn: pv.SignedIn(), IsAdmin: pv.Role == "admin"}
	if v.Enabled {
		v.PublishableKey = strings.TrimSpace(os.Getenv("CLERK_PUBLISHABLE_KEY"))
		v.FrontendAPI = clerkFrontendAPI()
		v.ClerkScript = clerkScriptURL()
		v.ClerkUI = clerkUIURL()
	}
	adminAudit(r, s.adminActor(r), "login_page")
	s.render(w, "admin_login", v, http.StatusOK)
}
