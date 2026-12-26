package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Server struct {
	svc    *Service
	up     *Upstream
	st     *Store
	tpl    *template.Template
	mux    *http.ServeMux
	rl     *serverRateLimits
	clerk  *jwksCache
	signer *mediaSigner
}

type IndexView struct {
	Title string
	Error string
}

type SlideView struct {
	Video      Video
	Index      int
	PartLabel  string
	PartNumber int
	SeriesID   string
	DramaHref  string
	DramaLabel string
}

type FeedView struct {
	Title       string
	Kind        string
	Items       []SlideView
	Series      *DramaSeries
	SwitchHref  string
	SwitchLabel string
	Note        string
	Error       string
	StartMs     int64
	// Admin keeps creator handles and the TikTok feed inside the token-gated admin
	// view; every user-facing render leaves it false.
	Admin bool
	More  string
}

// NotFoundView backs the styled 404 fallback page for unmatched routes.
type NotFoundView struct {
	Title   string
	Heading string
	Message string
	Path    string
}

func userPageOffset(r *http.Request) int {
	return parsePageParam(r, "users_offset", 0, 100000)
}

type LoginView struct {
	Title         string
	UsersOffset   int
	UsersTotal    int
	Enabled       bool
	Active        bool
	StateLabel    string
	PasswordSaved bool
	Users         []AdminUserView
	Catalog       CatalogCounts
	Translations  TranslationStats
	SignedIn      bool
	Center        AdminCenterData
	ClerkEnabled  bool
	ClerkPK       string
	ClerkScript   string
}

// AdminUserView is one signed-in account line in the admin center.
type AdminUserView struct {
	ID       int64
	ClerkID  string
	Role     string
	Profiles []string
}

// MaskedID keeps a Clerk id recognisable without printing it in full.
func (u AdminUserView) MaskedID() string {
	if len(u.ClerkID) <= 12 {
		return u.ClerkID
	}
	return u.ClerkID[:8] + "…" + u.ClerkID[len(u.ClerkID)-4:]
}

var (
	reSeriesID = regexp.MustCompile(`^s_[a-f0-9]{10}$`)
)

func NewServer(_ *Config, svc *Service, st *Store) (*Server, error) {
	tpl, err := loadTemplates()
	if err != nil {
		return nil, err
	}
	s := &Server{svc: svc, up: svc.up, st: st, tpl: tpl, mux: http.NewServeMux(), rl: newServerRateLimits(time.Now)}
	signer, err := loadMediaSigner()
	if err != nil {
		return nil, err
	}
	s.signer = signer
	if u := clerkJWKSURL(); u != "" {
		s.clerk = newJWKSCache(u, clerkIssuer())
	}
	s.routes()
	return s, nil
}

func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.rateLimit(w, r) {
			return
		}
		if (r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch || r.Method == http.MethodDelete) && crossSite(r) {
			http.Error(w, "cross-site request refused", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Security-Policy", s.csp())
		w.Header().Set("X-Content-Type-Options", "nosniff")
		// same-origin, not no-referrer: Chromium sends "Origin: null" on classic form
		// posts under no-referrer, which the cross-site guard below then refuses. With
		// same-origin no referrer leaves this origin, and same-origin posts keep a real
		// Origin header.
		w.Header().Set("Referrer-Policy", "same-origin")
		s.serveMux(w, withViewerCache(r))
	})
}

// crossSite reports a state-changing request a browser sent from another origin.
// Requests without Origin or Referer (curl, apps) are not browser cross-site posts.
// The scheme must match the scheme the browser used: behind the tunnel that is
// X-Forwarded-Proto (Cloudflare sends https), so an http Origin on the https site is
// refused as well as a different host.
func crossSite(r *http.Request) bool {
	proto := "http"
	if r.TLS != nil {
		// A real TLS connection wins: a spoofed X-Forwarded-Proto: http cannot
		// downgrade it.
		proto = "https"
	} else if p := strings.ToLower(strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0])); p == "https" || p == "http" {
		proto = p
	}
	for _, h := range []string{"Origin", "Referer"} {
		v := r.Header.Get(h)
		if v == "" {
			continue
		}
		u, err := url.Parse(v)
		if err != nil || !strings.EqualFold(u.Host, r.Host) {
			return true
		}
		if s := strings.ToLower(u.Scheme); s != "http" && s != "https" {
			return true
		} else if proto == "https" && s != "https" {
			return true
		}
	}
	return false
}

func (s *Server) routes() {
	f := s.mux.HandleFunc
	f("GET /{$}", s.profileGate(s.handleDramaHome))
	f("GET /api/home", s.handleHomeJSON)
	f("GET /api/catalog", s.handleCatalogAPI)
	f("GET /api/catalog/search", s.handleCatalogSearchAPI)
	f("POST /api/catalog/sync", s.adminOnly(s.handleCatalogSyncAPI))
	f("GET /api/cache/stats", s.adminOnly(s.handleCacheStats))
	f("POST /api/cache/purge", s.adminOnly(s.handleCachePurge))
	f("GET /discover", s.profileGate(s.handleDiscoverPage))
	f("GET /genre/{slug}", s.handleGenrePage)
	f("GET /trending", s.handleTrendingPage)
	f("GET /drama/{id}", s.handleDramaPage)
	f("GET /watch/{id}", s.handleWatchPage)
	f("GET /mylist", s.handleMyListPage)
	f("GET /signin", s.handleSignInPage)
	f("GET /signup", s.handleSignUpPage)
	// Clerk's /sso-callback lands on a subpath of the sign-in pages; the wildcard keeps
	// the handoff on the same shell instead of a 404.
	f("GET /signin/{rest...}", s.handleSignInPage)
	f("GET /signup/{rest...}", s.handleSignUpPage)
	f("GET /profile", s.profileGate(s.handleProfilePage))
	f("GET /api/profile/stats", s.handleAPIProfileStats)
	f("GET /profiles", s.handleProfilesPage)
	f("GET /onboarding", s.handleOnboardingPage)
	f("GET /api/onboarding/genres", s.handleAPIOnboardingGenres)
	f("POST /api/onboarding/genres", s.handleAPIOnboardingGenres)
	f("GET /api/config", s.handleAPIConfig)
	// Liveness for deploys and QA: commit, schema, db and cold-tier state. No auth, but it
	// stays under the global rate limit and CSP middleware like every other route.
	f("GET /healthz", s.handleHealthz)
	f("GET /api/session", s.handleAPISession)
	f("POST /api/auth/session", s.handleAuthSession)
	f("POST /api/auth/signout", s.handleAuthSignout)
	f("GET /api/profiles", s.handleAPIProfilesList)
	f("POST /api/profiles", s.handleAPIProfilesCreate)
	f("POST /api/profiles/select", s.handleAPIProfilesSelect)
	f("POST /api/profiles/rename", s.handleAPIProfilesRename)
	f("POST /api/profiles/update", s.handleAPIProfilesUpdate)
	f("POST /api/profiles/delete", s.handleAPIProfilesDelete)
	f("GET /resolve", s.adminOnly(s.handleResolvePage))
	f("GET /series/{id}", s.adminOnly(s.handleSeriesPage))
	f("GET /api/prefetch/{id}", s.handleAPIPrefetch)
	f("GET /api/video/{id}", s.handleAPIVideo)
	f("GET /api/episodes/{id}", s.handleAPIEpisodes)
	// Admin surface: the TikTok account worker and the raw feed with creator handles.
	// Every admin route goes through the gate (token, or direct loopback when no token).
	f("GET /admin/login", s.handleAdminLoginPage)
	f("GET /admin/login/{rest...}", s.handleAdminLoginPage)
	f("GET /admin", s.adminOnly(s.handleAdminPage))
	f("GET /admin/genres", s.adminOnly(s.handleAdminGenresPage))
	f("POST /admin/genres/rename", s.adminOnly(s.handleAdminGenreRename))
	f("POST /admin/genres/merge", s.adminOnly(s.handleAdminGenreMerge))
	f("POST /admin/genres/assign", s.adminOnly(s.handleAdminGenreAssign))
	f("POST /admin/genres/remove", s.adminOnly(s.handleAdminGenreRemove))
	f("GET /admin/feed", s.adminOnly(s.handleAdminFeed))
	f("POST /admin/translations/translate", s.adminOnly(s.handleAdminTranslateNudge))
	f("POST /admin/settings", s.adminOnly(s.handleAdminSettingsSave))
	f("GET /admin/settings", s.adminOnly(s.handleAdminSettingsPage))
	f("GET /admin/api/translations", s.adminOnly(s.handleAdminTranslationsAPI))
	f("GET /admin/login/qr.png", s.adminOnly(s.handleLoginQR))
	f("GET /admin/api/login/status", s.adminOnly(s.handleAPILoginStatus))
	f("POST /admin/api/login/password", s.adminOnly(s.handleAPIPasswordLogin))
	f("GET /admin/api/feed", s.adminOnly(s.handleAPIFeed))
	// The feed page's infinite scroll fetches /api/feed. It carries creator handles, so it
	// sits behind the same admin gate as the feed page itself.
	f("GET /api/feed", s.adminOnly(s.handleAPIFeed))
	f("GET /api/dramas/{id}/reviews", s.handleReviewsList)
	f("GET /api/dramas/{id}/review", s.handleMyReview)
	f("POST /api/dramas/{id}/review", s.handleReviewSave)
	f("DELETE /api/dramas/{id}/review", s.handleReviewDelete)
	f("GET /admin/reviews", s.adminOnly(s.handleAdminReviewsPage))
	f("POST /admin/reviews/moderate", s.adminOnly(s.handleAdminReviewModerate))
	// Phase 4: help center, support inbox and editable pages.
	f("GET /help", s.handleHelpPage)
	f("POST /help/contact", s.handleHelpContact)
	f("GET /pages/{slug}", s.handleSitePage)
	f("GET /admin/help", s.adminOnly(s.handleAdminHelpPage))
	f("POST /admin/help/category", s.adminOnly(s.handleAdminHelpCategorySave))
	f("POST /admin/help/category/delete", s.adminOnly(s.handleAdminHelpCategoryDelete))
	f("POST /admin/help/category/move", s.adminOnly(s.handleAdminHelpCategoryMove))
	f("POST /admin/help/faq", s.adminOnly(s.handleAdminHelpFAQSave))
	f("POST /admin/help/faq/delete", s.adminOnly(s.handleAdminHelpFAQDelete))
	f("POST /admin/help/faq/move", s.adminOnly(s.handleAdminHelpFAQMove))
	f("GET /admin/support", s.adminOnly(s.handleAdminSupportPage))
	f("GET /admin/support/{id}", s.adminOnly(s.handleAdminSupportTicketPage))
	f("POST /admin/support/reply", s.adminOnly(s.handleAdminSupportReply))
	f("POST /admin/support/update", s.adminOnly(s.handleAdminSupportUpdate))
	f("GET /admin/pages", s.adminOnly(s.handleAdminPagesPage))
	f("POST /admin/pages/save", s.adminOnly(s.handleAdminPageSave))
	f("POST /admin/pages/visible", s.adminOnly(s.handleAdminPageVisible))
	f("POST /admin/pages/move", s.adminOnly(s.handleAdminPageMove))
	f("POST /admin/pages/delete", s.adminOnly(s.handleAdminPageDelete))
	// Phase 5: placeholder payments, plans, coin packs and the orders ledger.
	f("GET /plans", s.handlePlansPage)
	f("GET /api/plans", s.handleAPIPlans)
	f("GET /checkout", s.handleCheckoutPage)
	f("POST /checkout", s.handleCheckoutSubmit)
	f("GET /payment/success", s.handlePaymentSuccess)
	f("GET /payment/failed", s.handlePaymentFailed)
	f("GET /admin/plans", s.adminOnly(s.handleAdminPlansPage))
	f("POST /admin/plans/save", s.adminOnly(s.handleAdminPlanSave))
	f("POST /admin/plans/delete", s.adminOnly(s.handleAdminPlanDelete))
	f("POST /admin/plans/active", s.adminOnly(s.handleAdminPlanActive))
	f("POST /admin/plans/move", s.adminOnly(s.handleAdminPlanMove))
	f("GET /admin/coins", s.adminOnly(s.handleAdminCoinsPage))
	f("POST /admin/coins/save", s.adminOnly(s.handleAdminCoinSave))
	f("POST /admin/coins/delete", s.adminOnly(s.handleAdminCoinDelete))
	f("POST /admin/coins/active", s.adminOnly(s.handleAdminCoinActive))
	f("POST /admin/coins/move", s.adminOnly(s.handleAdminCoinMove))
	f("GET /admin/orders", s.adminOnly(s.handleAdminOrdersPage))
	// Phase 7: the single admin console and the analytics views behind the same gate.
	f("GET /admin/overview", s.adminOnly(s.handleAdminOverviewPage))
	f("GET /admin/analytics", s.adminOnly(s.handleAdminAnalyticsPage))
	f("GET /admin/api/overview", s.adminOnly(s.handleAdminOverviewAPI))
	f("GET /admin/api/analytics", s.adminOnly(s.handleAdminAnalyticsAPI))
	f("POST /admin/users/role", s.adminOnly(s.handleAdminUserRole))
	f("POST /admin/users/revoke", s.adminOnly(s.handleAdminUserRevoke))
	f("GET /api/library", s.handleAPILibrary)
	f("POST /api/progress", s.handlePostProgress)
	f("POST /api/watched", s.handlePostWatched)
	f("POST /api/watched/unmark", s.handlePostWatchedUnmark)
	f("POST /api/bookmark", s.handlePostBookmark)
	f("POST /api/admin/hq/override", s.adminOnly(s.handleAdminHQOverride))
	f("GET /api/admin/hq/status", s.adminOnly(s.handleAdminHQStatus))
	f("GET /admin/hq", s.adminOnly(s.handleAdminHQPage))
	f("POST /api/like", s.handlePostLike)
	f("GET /api/likes", s.handleGetLikes)
	f("GET /api/lists", s.handleGetLists)
	f("POST /api/lists", s.handlePostList)
	f("POST /api/lists/{id}", s.handlePostListUpdate)
	f("DELETE /api/lists/{id}", s.handleDeleteList)
	f("GET /api/lists/{id}", s.handleGetListItems)
	f("POST /api/lists/{id}/items", s.handlePostListItem)
	f("DELETE /api/lists/{id}/items/{drama}", s.handleDeleteListItem)
	f("GET /api/history", s.handleGetHistory)
	f("DELETE /api/history", s.handleClearHistory)
	f("DELETE /api/history/{video}", s.handleDeleteHistoryItem)
	f("GET /s/a/{id}", s.adminOnly(s.handleMedia))
	f("GET /s/{kind}/{id}", s.handleMedia)
	f("GET /static/{name}", s.handleStatic)
	f("GET /static/hub/{name}", s.handleHubStatic)
	f("GET /manifest.webmanifest", func(w http.ResponseWriter, r *http.Request) {
		// Like sw.js: never edge-cached, so a manifest change reaches installs without waiting out a TTL.
		w.Header().Set("Cloudflare-CDN-Cache-Control", "no-store")
		s.serveEmbedded(w, r, "manifest.webmanifest", "application/manifest+json")
	})
	f("GET /sw.js", func(w http.ResponseWriter, r *http.Request) {
		// The service worker must be revalidated on every load: a stale worker keeps
		// serving the previous shell.
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Cloudflare-CDN-Cache-Control", "no-store")
		s.serveEmbedded(w, r, "sw.js", "text/javascript; charset=utf-8")
	})
	s.routesV1()
	f("GET /icons/{name}", func(w http.ResponseWriter, r *http.Request) {
		switch r.PathValue("name") {
		case "icon-192.png", "icon-512.png", "icon-maskable-192.png", "icon-maskable-512.png", "apple-touch-icon.png":
			s.serveEmbedded(w, r, "icons/"+r.PathValue("name"), "image/png")
		default:
			http.NotFound(w, r)
		}
	})
	f("GET /splash/{name}", func(w http.ResponseWriter, r *http.Request) {
		n := r.PathValue("name")
		if !strings.HasPrefix(n, "splash-") || !strings.HasSuffix(n, ".png") || strings.Contains(n, "/") || strings.Contains(n, "..") {
			http.NotFound(w, r)
			return
		}
		s.serveEmbedded(w, r, "splash/"+n, "image/png")
	})
}

type statusProbe struct {
	hdr  http.Header
	code int
	body []byte
}

func (p *statusProbe) Header() http.Header         { return p.hdr }
func (p *statusProbe) WriteHeader(code int)        { p.code = code }
func (p *statusProbe) Write(b []byte) (int, error) {
	if p.code == 0 {
		p.code = http.StatusOK
	}
	p.body = append(p.body, b...)
	return len(b), nil
}

// serveMux intercepts only true ServeMux 404s so 405 Method Not Allowed,
// trailing-slash redirects, and methodless routes keep Go's exact semantics.
func (s *Server) serveMux(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	if (r.Method != http.MethodGet && r.Method != http.MethodHead) ||
		strings.HasPrefix(p, "/static/") || strings.HasPrefix(p, "/s/") ||
		strings.HasPrefix(p, "/icons/") || strings.HasPrefix(p, "/splash/") {
		s.mux.ServeHTTP(w, r)
		return
	}
	h, pattern := s.mux.Handler(r)
	if pattern != "" {
		s.mux.ServeHTTP(w, r)
		return
	}
	probe := &statusProbe{hdr: make(http.Header)}
	h.ServeHTTP(probe, r)
	if probe.code == http.StatusNotFound {
		s.handleNotFound(w, r)
		return
	}
	for k, vals := range probe.hdr {
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	if probe.code != 0 {
		w.WriteHeader(probe.code)
	}
	_, _ = w.Write(probe.body)
}

func (s *Server) handleNotFound(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	if strings.HasPrefix(p, "/static/") || strings.HasPrefix(p, "/s/") || strings.HasPrefix(p, "/icons/") || strings.HasPrefix(p, "/splash/") {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Cloudflare-CDN-Cache-Control", "no-store")
	if strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/admin/api/") {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	s.render(w, "notfound", NotFoundView{
		Title:   "Page not found",
		Heading: "Page not found",
		Message: "The page you're looking for doesn't exist or may have moved.",
		Path:    p,
	}, http.StatusNotFound)
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	types := map[string]string{
		"app.css":        "text/css; charset=utf-8",
		"app.js":         "text/javascript; charset=utf-8",
		"content.css":    "text/css; charset=utf-8",
		"tokens.css":     "text/css; charset=utf-8",
		"components.css": "text/css; charset=utf-8",
		"pages.css":      "text/css; charset=utf-8",
		"ui.js":          "text/javascript; charset=utf-8",
		"drama.css":      "text/css; charset=utf-8",
		"drama.js":       "text/javascript; charset=utf-8",
		"episodes.js":    "text/javascript; charset=utf-8",
		"install.js":     "text/javascript; charset=utf-8",
		"pwa.js":         "text/javascript; charset=utf-8",
		"player.css":           "text/css; charset=utf-8",
		"player.js":            "text/javascript; charset=utf-8",
		"playback-settings.js": "text/javascript; charset=utf-8",
		"profile.js":           "text/javascript; charset=utf-8",
		"discover.js":          "text/javascript; charset=utf-8",
		"social.js":            "text/javascript; charset=utf-8",
		"hq.js":          "text/javascript; charset=utf-8",
		"admin.js":       "text/javascript; charset=utf-8",
		"admin.css":      "text/css; charset=utf-8",
		"admin-feed.js":  "text/javascript; charset=utf-8",
	}
	types["onboarding-fallback.jpg"] = "image/jpeg"
	if ct, ok := types[r.PathValue("name")]; ok {
		s.serveEmbedded(w, r, r.PathValue("name"), ct)
		return
	}
	http.NotFound(w, r)
}

func (s *Server) render(w http.ResponseWriter, name string, data any, status int) {
	// Render into a buffer first so a template error never ships a half page
	// with a 200 status.
	var buf bytes.Buffer
	if err := s.tpl.ExecuteTemplate(&buf, name, data); err != nil {
		log.Printf("template %s: %v", name, err)
		http.Error(w, "template error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// HTML is never edge-cached: Cloudflare honours this even where it would cache by
	// default extension rules.
	w.Header().Set("Cloudflare-CDN-Cache-Control", "no-store")
	if w.Header().Get("Cache-Control") == "" {
		w.Header().Set("Cache-Control", "no-store")
	}
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

// renderHead writes the first half of a streamed page: headers, status and the
// template part that can be painted before any slow work finishes.
func (s *Server) renderHead(w http.ResponseWriter, name string, data any, status int) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cloudflare-CDN-Cache-Control", "no-store")
	if w.Header().Get("Cache-Control") == "" {
		w.Header().Set("Cache-Control", "no-store")
	}
	w.WriteHeader(status)
	if err := s.tpl.ExecuteTemplate(w, name, data); err != nil {
		log.Printf("template %s: %v", name, err)
	}
}

// renderPart writes the rest of a page whose head is already on the wire, so it
// must not set headers or a status again.
func (s *Server) renderPart(w http.ResponseWriter, name string, data any) {
	if err := s.tpl.ExecuteTemplate(w, name, data); err != nil {
		log.Printf("template %s: %v", name, err)
	}
}

// flushResponse pushes what has been written so far to the client, so a browser
// paints the page head while the server is still working on the rest.
func flushResponse(w http.ResponseWriter) {
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
}

func friendlyError(err error) string {
	switch {
	case errors.Is(err, ErrBadInput):
		return "That does not look like a link, @handle or video ID."
	case errors.Is(err, ErrNotFound):
		return "Nothing was found for that link."
	case errors.Is(err, ErrSoftBlocked):
		return "The source is challenging requests from this server right now. Try again in a moment."
	case errors.Is(err, ErrNoItems):
		return "That video is not playable right now. It may need a login, or be private, removed or region-limited."
	}
	return "Could not load that right now. Check the link or try again shortly."
}

func viewFromResult(res *ResolveResult, startMs int64) FeedView {
	v := FeedView{Kind: res.Kind, Note: CleanText(res.Note, 200), StartMs: startMs, Title: "TokLib"}
	add := func(vid Video, i int, label string, part int, sid string) {
		v.Items = append(v.Items, SlideView{Video: vid, Index: i, PartLabel: CleanText(label, 24), PartNumber: part, SeriesID: sid})
	}
	switch {
	case res.Kind == "video" && res.Video != nil:
		v.Title = CleanText(res.Video.Creator.Nickname, 40)
		sid, label, part := "", "", 0
		if res.Video.DramaID != "" && res.Video.EpisodeNumber > 0 {
			sid, part, label = dramaSeriesID(res.Video.DramaID), res.Video.EpisodeNumber, "Episode "+strconv.Itoa(res.Video.EpisodeNumber)
		}
		add(*res.Video, 0, label, part, sid)
	case res.Kind == "creator":
		v.Title = "Creator"
		if res.Creator != nil {
			if v.Title = CleanText(res.Creator.Nickname, 40); v.Title == "" {
				v.Title = "@" + res.Creator.Handle
			}
		}
		link := map[string]*DramaSeries{}
		for i := range res.SeriesList {
			ds := &res.SeriesList[i]
			for _, p := range ds.Parts {
				if _, exists := link[p.Video.ID]; !exists {
					link[p.Video.ID] = ds
				}
			}
		}
		for i, vid := range res.Videos {
			add(vid, i, "", 0, "")
			if ds, ok := link[vid.ID]; ok {
				v.Items[len(v.Items)-1].DramaHref = "/series/" + ds.ID
				v.Items[len(v.Items)-1].DramaLabel = "Watch Full Drama"
			}
		}
		if len(res.SeriesList) > 0 {
			ds := res.SeriesList[0]
			for _, cand := range res.SeriesList {
				if len(cand.Parts) > len(ds.Parts) {
					ds = cand
				}
			}
			v.SwitchHref, v.SwitchLabel = "/series/"+ds.ID, fmt.Sprintf("Drama queue (%d parts)", len(ds.Parts))
		}
	case res.Kind == "series" && res.Series != nil:
		ds := res.Series
		v.Series = ds
		if v.Title = CleanText(ds.Title, 40); v.Title == "" {
			v.Title = "Drama"
		}
		for i, p := range ds.Parts {
			add(p.Video, i, p.Label, p.Number, ds.ID)
		}
		if h, ok := ValidHandle(ds.Handle); ok {
			v.SwitchHref, v.SwitchLabel = "/resolve?url=%40"+h, "Creator feed"
		}
	}
	return v
}

func queryInput(r *http.Request) string {
	if q := strings.TrimSpace(r.URL.Query().Get("url")); q != "" {
		return q
	}
	return strings.TrimSpace(r.URL.Query().Get("q"))
}

func parseStartMs(r *http.Request) int64 {
	n, err := strconv.ParseInt(r.URL.Query().Get("t"), 10, 64)
	if err != nil || n < 0 || n > 86_400_000 {
		return 0
	}
	return n
}

func (s *Server) renderFeedError(w http.ResponseWriter, msg string, status int) {
	s.render(w, "feed", FeedView{Title: "TokLib", Kind: "error", Error: msg}, status)
}

func friendlyFeedError(err error) string {
	if errors.Is(err, ErrNoCollector) {
		return "The live feed needs the browser collector on this server. Paste a link or @handle below."
	}
	return "Could not load the feed right now. Try again in a moment, or paste a link or @handle below."
}

func feedSlides(videos []Video, startMs int64) FeedView {
	v := FeedView{Title: "Feed", Kind: "home", More: "1", StartMs: startMs}
	for i, vid := range videos {
		v.Items = append(v.Items, SlideView{Video: vid, Index: i})
	}
	return v
}

func loginStateLabel(st string) string {
	switch st {
	case loginActive:
		return "Signed in"
	case loginExpired:
		return "Session expired — sign in again"
	case loginAwaiting:
		return "Waiting for scan"
	}
	return "Not signed in"
}

func (s *Server) handleAdminPage(w http.ResponseWriter, r *http.Request) {
	st := loginAnonymous
	enabled := s.svc.up != nil && s.svc.up.LoginEnabled()
	if s.svc.up != nil {
		st = s.svc.up.LoginState()
	}
	// The page polls /admin/api/login/status itself; never queue the page render behind the collector.
	saved := s.svc.up != nil && s.svc.up.PasswordLoginSaved()
	v := LoginView{Title: "Admin", Enabled: enabled, Active: st == loginActive, StateLabel: loginStateLabel(st), PasswordSaved: saved}
	v.ClerkEnabled = clerkConfigured()
	if v.ClerkEnabled {
		v.ClerkPK = strings.TrimSpace(os.Getenv("CLERK_PUBLISHABLE_KEY"))
		v.ClerkScript = clerkScriptURL()
	}
	if pv := s.viewer(r); pv.SignedIn() {
		v.SignedIn = true
	}
	v.Catalog, _ = s.st.CatalogCounts()
	v.Translations = s.svc.TranslationStats()
	userPage, userTotal, uerr := s.st.AdminUsersPage(25, parsePageParam(r, "users_offset", 0, 100000))
	v.UsersOffset, v.UsersTotal = userPageOffset(r), userTotal
	if uerr == nil && len(userPage) > 0 {
		ids := make([]int64, len(userPage))
		for i, u := range userPage {
			ids[i] = u.ID
		}
		byUser, _ := s.st.ProfilesForUsers(ids)
		for _, u := range userPage {
			av := AdminUserView{ID: u.ID, ClerkID: u.ClerkID, Role: u.Role}
			for _, prof := range byUser[u.ID] {
				name := prof.Name
				if prof.IsKids {
					name += " (kids)"
				}
				av.Profiles = append(av.Profiles, name)
			}
			v.Users = append(v.Users, av)
		}
	}
	v.Center = s.adminCenterData(r)
	s.render(w, "login", v, http.StatusOK)
}

func (s *Server) handleLoginQR(w http.ResponseWriter, r *http.Request) {
	if s.svc.up == nil || !s.svc.up.LoginEnabled() {
		http.Error(w, "sign-in is not enabled on this server", http.StatusNotFound)
		return
	}
	if s.svc.up.LoginState() == loginActive {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
	defer cancel()
	png, err := s.svc.up.BeginLoginQR(ctx)
	if err != nil {
		log.Printf("login qr: %v", err)
		http.Error(w, "could not load a TikTok login QR code right now", http.StatusBadGateway)
		return
	}
	if len(png) == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(png)
}

func (s *Server) handleAPILoginStatus(w http.ResponseWriter, r *http.Request) {
	enabled := s.svc.up != nil && s.svc.up.LoginEnabled()
	st := loginAnonymous
	notice := ""
	if s.svc.up != nil {
		st = s.svc.up.LoginState()
	}
	if enabled && st == loginAwaiting {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		_, _ = s.svc.up.CheckLoginStatus(ctx)
		cancel()
		st = s.svc.up.LoginState()
	}
	if s.svc.up != nil && st != loginActive {
		notice = s.svc.up.LoginNotice()
	}
	writeJSON(w, http.StatusOK, map[string]any{"enabled": enabled, "state": st, "label": loginStateLabel(st), "notice": notice})
}

// handleAPIPasswordLogin signs in to TikTok's web login inside the persistent collector profile.
// The request may carry username/password once from the login form, or rely on the server-side
// saved login; nothing is logged except the step and resulting state. Optional code submits a
// TikTok email verification code on the open verification page.
func (s *Server) handleAPIPasswordLogin(w http.ResponseWriter, r *http.Request) {
	if s.svc.up == nil || !s.svc.up.LoginEnabled() {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "step": "error", "message": "Sign-in is not enabled on this server."})
		return
	}
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Code     string `json:"code"`
		Reset    bool   `json:"reset"`
		Newpass  string `json:"newpass"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "step": "error", "message": "Enter the TikTok username and password."})
		return
	}
	if len(body.Username) > 200 || len(body.Password) > 300 || len(body.Code) > 20 || len(body.Newpass) > 300 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "step": "error", "message": "Those sign-in details are too long."})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 100*time.Second)
	defer cancel()
	// Durable who-did-what row for the one admin POST that changes the collector
	// session. Only the outcome: never the username, password, code or new password.
	action := "login.password"
	if body.Reset {
		action = "login.password_reset"
	}
	var res PasswordLoginResult
	var err error
	if body.Reset {
		res, err = s.svc.up.ResetLogin(ctx, strings.TrimSpace(body.Code), body.Newpass)
	} else {
		res, err = s.svc.up.PasswordLogin(ctx, strings.TrimSpace(body.Username), body.Password, strings.TrimSpace(body.Code))
	}
	if err != nil {
		log.Printf("login password: worker unavailable: %v", err)
		s.auditAdmin(r, action, "tiktok-web", "", "worker-error")
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "step": "error", "state": s.svc.up.LoginState(), "message": "Could not reach TikTok sign-in right now. Try again or use the QR code."})
		return
	}
	st := s.svc.up.LoginState()
	log.Printf("login password: ok=%v logged_in=%v step=%q state=%s", res.OK, res.LoggedIn, res.Step, st)
	outcome := "failed"
	if res.OK || res.LoggedIn {
		outcome = "ok"
	} else if res.Step != "" {
		outcome = "step:" + res.Step
	}
	s.auditAdmin(r, action, "tiktok-web", "", outcome)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        res.OK || res.LoggedIn,
		"logged_in": res.LoggedIn,
		"state":     st,
		"step":      res.Step,
		"message":   res.Message,
		"label":     loginStateLabel(st),
	})
}

// handleAdminFeed renders the ad-filtered For You feed, with creator handles, inside the
// admin view only: the TikTok feed is a collector input, not a user surface.
func (s *Server) handleAdminFeed(w http.ResponseWriter, r *http.Request) {
	videos, err := s.svc.HomeFeed(r.Context(), false, nil)
	if err != nil {
		log.Printf("admin feed: %v", err)
		v := feedSlides(nil, parseStartMs(r))
		v.Admin = true
		v.Error = friendlyFeedError(err)
		s.render(w, "feed", v, http.StatusOK)
		return
	}
	v := feedSlides(videos, parseStartMs(r))
	v.Admin = true
	s.signFeed(r, &v)
	s.render(w, "feed", v, http.StatusOK)
}

type feedAPIItem struct {
	ID      string `json:"id"`
	Play    string `json:"play"`
	Cover   string `json:"cover"`
	Handle  string `json:"handle"`
	Nick    string `json:"nick"`
	Caption string `json:"caption"`
}

// handleAPIFeed returns one fresh ad-filtered batch for infinite scroll; exclude is a
// comma-separated list of video IDs already on the client.
func (s *Server) handleAPIFeed(w http.ResponseWriter, r *http.Request) {
	exclude := map[string]bool{}
	for i, part := range strings.Split(r.URL.Query().Get("exclude"), ",") {
		if i >= 300 {
			break
		}
		if id, ok := CanonicalVideoID(part); ok {
			exclude[id] = true
		}
	}
	videos, err := s.svc.HomeFeed(r.Context(), true, exclude)
	if err != nil {
		log.Printf("api feed: %v", err)
		writeJSONError(w, err)
		return
	}
	items := make([]feedAPIItem, 0, len(videos))
	for _, v := range videos {
		items = append(items, feedAPIItem{ID: v.ID, Play: s.signedPlayURL(r, v), Cover: v.Cover, Handle: v.Creator.Handle, Nick: CleanText(v.Creator.Nickname, 40), Caption: v.Caption})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleResolvePage(w http.ResponseWriter, r *http.Request) {
	q := queryInput(r)
	if q == "" {
		s.render(w, "index", IndexView{Title: "Home", Error: "Paste a link or @handle."}, http.StatusOK)
		return
	}
	res, err := s.svc.ResolveInput(r.Context(), q)
	if err != nil {
		log.Printf("resolve page error: %v", err)
		s.renderFeedError(w, friendlyError(err), http.StatusOK)
		return
	}
	if res.Kind == "video" && res.Video != nil {
		if id, ok := CanonicalVideoID(res.Video.ID); ok {
			target := "/watch/" + id
			if start := parseStartMs(r); start > 0 {
				target += "?t=" + strconv.FormatInt(start, 10)
			}
			w.Header().Set("Cache-Control", "no-store")
			http.Redirect(w, r, target, http.StatusFound)
			return
		}
	}
	fv := viewFromResult(res, parseStartMs(r))
	s.signFeed(r, &fv)
	s.render(w, "feed", fv, http.StatusOK)
}

func (s *Server) handleSeriesPage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !reSeriesID.MatchString(id) {
		s.renderFeedError(w, "Nothing was found for that drama.", http.StatusNotFound)
		return
	}
	ds, err := s.svc.ResolveSeries(r.Context(), id)
	if err != nil {
		s.renderFeedError(w, "Nothing was found for that drama.", http.StatusNotFound)
		return
	}
	if r.URL.Query().Get("earlier") == "1" && ds.NeedsEarlier {
		if deep, derr := s.svc.DeepenSeries(r.Context(), id); derr == nil && deep != nil && len(deep.Parts) >= len(ds.Parts) {
			ds = deep
		} else if derr != nil {
			log.Printf("deepen series %s: %v", id, derr)
		}
	}
	fv := viewFromResult(&ResolveResult{Kind: "series", Series: ds}, parseStartMs(r))
	s.signFeed(r, &fv)
	s.render(w, "feed", fv, http.StatusOK)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if w.Header().Get("Cache-Control") == "" {
		w.Header().Set("Cache-Control", "no-store")
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeJSONError(w http.ResponseWriter, err error) {
	status := http.StatusBadGateway
	if errors.Is(err, ErrBadInput) {
		status = http.StatusBadRequest
	} else if errors.Is(err, ErrNotFound) {
		status = http.StatusNotFound
	}
	writeJSON(w, status, map[string]string{"error": friendlyError(err)})
}

// handleAPIPrefetch fills the bounded RAM prebuffer for an upcoming video (async by default;
// ?sync=1 waits for the fill, used by tests and warm-up checks).
func (s *Server) handleAPIPrefetch(w http.ResponseWriter, r *http.Request) {
	if !s.playbackViewer(w, r) {
		return
	}
	id, ok := CanonicalVideoID(r.PathValue("id"))
	if !ok {
		writeJSONError(w, ErrBadInput)
		return
	}
	if s.svc.pre != nil {
		if e, hit := s.svc.pre.Get(id); hit {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "bytes": len(e.data), "total": e.total, "cached": true})
			return
		}
	}
	if s.adminParam(r, "sync") {
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()
		if err := s.svc.PrefetchVideo(ctx, id); err != nil {
			writeJSONError(w, err)
			return
		}
		if e, hit := s.svc.pre.Get(id); hit {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "bytes": len(e.data), "total": e.total, "cached": true})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		_ = s.svc.PrefetchVideo(ctx, id)
	}()
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
}

// isAdminRequest reports whether the request passes the admin check (loopback
// or an admin actor), without redirecting anything.
func (s *Server) isAdminRequest(r *http.Request) bool { return s.adminVerdict(r) == adminAllow }

// adminParam honours a ?param=1 knob only for admin requests.
func (s *Server) adminParam(r *http.Request, param string) bool {
	return r.URL.Query().Get(param) == "1" && s.isAdminRequest(r)
}

func (s *Server) handleAPIVideo(w http.ResponseWriter, r *http.Request) {
	if !s.playbackViewer(w, r) {
		return
	}
	v, err := s.svc.ResolveVideo(r.Context(), r.PathValue("id"), s.adminParam(r, "force"))
	if err != nil {
		writeJSONError(w, err)
		return
	}
	// Public DTO: creator identity stays in the admin backend, and the play
	// link is signed for this viewer only.
	writeJSON(w, http.StatusOK, map[string]any{"video": s.playbackJSON(r, *v)})
}

// structToMap round-trips a struct through its JSON tags into a mutable map.
func structToMap(v any) map[string]any {
	b, _ := json.Marshal(v)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return m
}

// publicVideoJSON is the public Video DTO: everything except the creator object.
func publicVideoJSON(v Video) map[string]any {
	m := structToMap(v)
	delete(m, "creator")
	return m
}

func episodeFriendlyError(err error) string {
	switch {
	case errors.Is(err, ErrNotDrama):
		return "This video is not part of a drama series."
	case errors.Is(err, ErrLoginUnavailable):
		return "Episode lists need the browser collector on this server."
	case errors.Is(err, ErrNotLoggedIn), errors.Is(err, ErrSessionExpired):
		return "The episode list is not available right now. Try again shortly."
	default:
		return "Could not load the episode list right now. Try again."
	}
}

func (s *Server) handleAPIEpisodes(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cloudflare-CDN-Cache-Control", "no-store")
	if !s.playbackViewer(w, r) {
		return
	}
	id, ok := CanonicalVideoID(r.PathValue("id"))
	if !ok {
		writeJSONError(w, ErrBadInput)
		return
	}
	force := s.adminParam(r, "refresh")
	// A drama id is not an episode id. The catalog knows it locally, so answer at once
	// instead of asking upstream for a series that cannot exist (live: 15 s, then 502).
	if row, found, err := s.st.CatalogGet(id); err == nil && found && row.Drama.ID == id {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": episodeFriendlyError(ErrNotDrama)})
		return
	}
	ds, err := s.svc.DramaSeriesForVideo(r.Context(), id, force)
	if err != nil {
		log.Printf("api episodes %s: %v", id, err)
		status := http.StatusBadGateway
		switch {
		case errors.Is(err, ErrNotDrama):
			status = http.StatusNotFound
		case errors.Is(err, ErrBadInput):
			status = http.StatusBadRequest
		case errors.Is(err, ErrLoginUnavailable), errors.Is(err, ErrNotLoggedIn), errors.Is(err, ErrSessionExpired):
			status = http.StatusServiceUnavailable
		}
		writeJSON(w, status, map[string]any{"ok": false, "error": episodeFriendlyError(err)})
		return
	}
	// Public DTO: no series or episode creator identity on the way out.
	parts := make([]map[string]any, 0, len(ds.Parts))
	for _, part := range ds.Parts {
		pm := structToMap(part)
		pm["video"] = s.playbackJSON(r, part.Video)
		parts = append(parts, pm)
	}
	if profile, ok := s.viewer(r).DataProfile(); ok {
		s.applyAPIProgress(parts, ds.ID, profile)
	}
	sm := structToMap(*ds)
	delete(sm, "handle")
	sm["parts"] = parts
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "series": sm})
}

func (s *Server) handleAPILibrary(w http.ResponseWriter, r *http.Request) {
	profile, ok := s.viewer(r).DataProfile()
	if !ok {
		// Signed-out visitors get nothing: no legacy profile 0 rows.
		writeJSON(w, http.StatusOK, map[string]any{"continue": []any{}, "bookmarks": []any{}})
		return
	}
	prog, err := s.st.ProgressList(20, profile)
	marks, merr := s.st.BookmarkList(profile)
	if err != nil || merr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "library unavailable"})
		return
	}
	// One Continue card per series, never on a finished episode: the card points at the
	// newest unfinished save, else at the next free episode of the same series when the
	// local series cache knows it. A drama with nothing left to watch leaves the shelf.
	firstByKey := make(map[string]Progress, len(prog))
	unfinishedByKey := make(map[string]Progress, len(prog))
	order := make([]string, 0, len(prog))
	for _, p := range prog {
		key := continueKey(p, s.dramaTitleFor(p))
		if _, ok := firstByKey[key]; !ok {
			firstByKey[key] = p
			order = append(order, key)
		}
		if _, ok := unfinishedByKey[key]; !ok && !progressFinished(p) {
			unfinishedByKey[key] = p
		}
	}
	cont := make([]ContinueItem, 0, len(order))
	for _, key := range order {
		p := firstByKey[key]
		if progressFinished(p) {
			// A finished episode hands off to the next episode first; an older
			// unfinished save must not outrank the episode the viewer just finished.
			if np, ok := s.nextEpisodeProgress(p); ok {
				p = np
			} else if u, ok := unfinishedByKey[key]; ok {
				p = u
			} else {
				continue
			}
		}
		// The creator handle stays in the admin backend; user rows never carry it.
		p.Handle = ""
		title := s.continueCardTitle(p)
		cont = append(cont, ContinueItem{Progress: p, Title: title, EpisodeTotal: s.dramaEpisodeTotal(p.SeriesID)})
	}
	// Order by last watched, not by which row the grouping happened to keep.
	sort.SliceStable(cont, func(i, j int) bool { return cont[i].UpdatedAt > cont[j].UpdatedAt })
	// Creator bookmarks stay in the admin backend too.
	userMarks := make([]Bookmark, 0, len(marks))
	for _, b := range marks {
		if b.Kind != "creator" {
			userMarks = append(userMarks, b)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"continue": cont, "bookmarks": userMarks})
}

var reEpisodePrefix = regexp.MustCompile(`(?i)^\s*(?:ep\.?|episode|part)\s*\d+\s*(?:of\s+)?`)

// continueKey groups Continue cards: normalised drama title first, then series id, then
// the video itself.
func continueKey(p Progress, title string) string {
	if k := canonicalTitleKey(title); k != "" {
		return "t:" + k
	}
	if p.SeriesID != "" {
		return "s:" + p.SeriesID
	}
	return "v:" + p.VideoID
}

// progressFinished mirrors resumePositionMs: a row at (or within 2 s / 5% of) its
// duration is finished, so it must never anchor a Continue card.
func progressFinished(p Progress) bool {
	if p.DurationMs <= 0 {
		return false
	}
	return p.PositionMs >= p.DurationMs-2000 || p.PositionMs > p.DurationMs*95/100
}

// nextEpisodeProgress finds the first free, playable episode after p in the cached
// series, so a finished episode hands the Continue card to the next one.
func (s *Server) nextEpisodeProgress(p Progress) (Progress, bool) {
	if p.SeriesID == "" || p.Part <= 0 {
		return Progress{}, false
	}
	var ds DramaSeries
	if _, _, ok, err := s.st.CacheGet("series:"+p.SeriesID, &ds); err != nil || !ok {
		return Progress{}, false
	}
	var next *Part
	for i := range ds.Parts {
		part := &ds.Parts[i]
		if part.Number <= p.Part || part.Video.Paid || !part.Video.HasPlay || part.Video.ID == "" {
			continue
		}
		if next == nil || part.Number < next.Number {
			next = part
		}
	}
	if next == nil {
		return Progress{}, false
	}
	h := next.Video.Creator.Handle
	if h == "" {
		h = ds.Handle
	}
	return Progress{
		VideoID:    next.Video.ID,
		Handle:     h,
		Caption:    next.Video.Caption,
		Cover:      LocalCoverRoute(next.Video.ID),
		SeriesID:   p.SeriesID,
		Part:       next.Number,
		DurationMs: int64(next.Video.Duration) * 1000,
		UpdatedAt:  p.UpdatedAt,
	}, true
}

// continueCardTitle names a Continue card: the cached drama title when known,
// else the caption minus any "Ep 4 of ..." / "Episode 4 ..." prefix, so a card
// is never bare "Episode".
func (s *Server) continueCardTitle(p Progress) string {
	if title := s.dramaTitleFor(p); title != "" {
		return title
	}
	title := cleanDisplayTitle(reEpisodePrefix.ReplaceAllString(p.Caption, ""))
	return strings.TrimSpace(strings.Trim(title, "-–—:·"))
}

// dramaTitleFor reads a drama title from the cached series only, so the library
// stays a local read. Empty when the series is not cached.
func (s *Server) dramaTitleFor(p Progress) string {
	if p.SeriesID == "" {
		return ""
	}
	var ds DramaSeries
	if _, _, ok, err := s.st.CacheGet("series:"+p.SeriesID, &ds); err == nil && ok {
		return cleanDisplayTitle(ds.Title)
	}
	return ""
}

// dramaEpisodeTotal reads the cached series only, so Continue stays a local read.
func (s *Server) dramaEpisodeTotal(seriesID string) int {
	if seriesID == "" {
		return 0
	}
	var ds DramaSeries
	if _, _, ok, err := s.st.CacheGet("series:"+seriesID, &ds); err == nil && ok {
		return len(ds.Parts)
	}
	return 0
}

func (s *Server) handlePostProgress(w http.ResponseWriter, r *http.Request) {
	profile, ok := s.viewer(r).DataProfile()
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "sign in to save progress"})
		return
	}
	var p Progress
	if json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&p) != nil {
		writeJSONError(w, ErrBadInput)
		return
	}
	id, ok := CanonicalVideoID(p.VideoID)
	if !ok {
		writeJSONError(w, ErrBadInput)
		return
	}
	p.VideoID, p.Caption, p.Cover = id, CleanText(p.Caption, 200), LocalCoverRoute(id)
	p.PositionMs = max(p.PositionMs, 0)
	if p.DurationMs < 0 || p.DurationMs > 86_400_000 {
		p.DurationMs = 0
	}
	if h, ok := ValidHandle(p.Handle); ok {
		p.Handle = h
	} else {
		p.Handle = ""
	}
	if !reSeriesID.MatchString(p.SeriesID) {
		p.SeriesID = ""
	}
	if p.Part < 0 || p.Part > 9999 {
		p.Part = 0
	}
	if err := s.st.ProgressPut(p, profile); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not save progress"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handlePostBookmark(w http.ResponseWriter, r *http.Request) {
	profile, ok := s.viewer(r).DataProfile()
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "sign in to use My List"})
		return
	}
	var b Bookmark
	if json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b) != nil {
		writeJSONError(w, ErrBadInput)
		return
	}
	b.Label, b.Subtitle = CleanText(b.Label, 80), CleanText(b.Subtitle, 120)
	switch b.Kind {
	case "creator":
		h, ok := ValidHandle(b.Key)
		if !ok {
			writeJSONError(w, ErrBadInput)
			return
		}
		b.Key = h
		if b.Label == "" {
			b.Label = "@" + h
		}
	case "series":
		if !reSeriesID.MatchString(b.Key) {
			writeJSONError(w, ErrBadInput)
			return
		}
		if b.Label == "" {
			b.Label = "Drama"
		}
	case "drama":
		id, ok := CanonicalVideoID(b.Key)
		if !ok {
			writeJSONError(w, ErrBadInput)
			return
		}
		b.Key = id
		if b.Label == "" {
			b.Label = "Drama"
		}
	default:
		writeJSONError(w, ErrBadInput)
		return
	}
	added, err := s.st.BookmarkToggle(b, profile)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not update bookmark"})
		return
	}
	// Watch later: saving a drama pre-warms its storage with the same enqueue-on-start
	// path the player uses, so the first episode it opens is already cold-tier backed.
	if added && b.Kind == "drama" {
		s.svc.StartDramaColdPrefetch(b.Key)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"added": added})
}
