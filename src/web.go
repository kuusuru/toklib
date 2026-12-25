package main

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/binary"
	"encoding/hex"
	"html/template"
	"io/fs"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

//go:embed web
var webFS embed.FS

// cspBase is the tight default. The only external hosts are the two the Cloudflare Web
// Analytics beacon needs (Cloudflare injects it at the edge): its script and its RUM
// endpoint. Keep them exact, never a wildcard.
const cspBase = "default-src 'self'; media-src 'self' blob:; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self' https://static.cloudflareinsights.com; connect-src 'self' https://cloudflareinsights.com"

// csp adds the Clerk frontend origin (script, API, avatars, frames) only when sign-in is
// configured. Everything else stays on 'self'.
func (s *Server) csp() string {
	api := clerkFrontendAPI()
	if s.clerk == nil || api == "" {
		return cspBase
	}
	origin := "https://" + api
	return "default-src 'self'; media-src 'self' blob:; img-src 'self' data: " + origin + " https://img.clerk.com; style-src 'self' 'unsafe-inline'; script-src 'self' " + origin + " https://cdn.protect.clerk.com https://challenges.cloudflare.com https://static.cloudflareinsights.com; worker-src 'self' blob:; connect-src 'self' " + origin + " https://*.client.protect.clerk.com:* https://cloudflareinsights.com; frame-src " + origin + " https://challenges.cloudflare.com"
}

const swVersionPlaceholder = "__SW_VERSION__"

// shellVersion is a short content hash of every embedded web asset (with the sw.js
// version placeholder blanked so the hash is not self-referential). It changes on every
// CSS/JS/template/service-worker edit, driving both the versioned asset URLs and the
// service worker cache name.
var shellVersion = computeShellVersion(webFS)

func computeShellVersion(fsys fs.FS) string {
	h := sha256.New()
	var names []string
	_ = fs.WalkDir(fsys, "web", func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			names = append(names, path)
		}
		return nil
	})
	sort.Strings(names)
	for _, name := range names {
		b, err := fs.ReadFile(fsys, name)
		if err != nil {
			continue
		}
		if name == "web/sw.js" {
			b = bytes.ReplaceAll(b, []byte(swVersionPlaceholder), nil)
		}
		// The customer shell version covers only the app shell assets. Admin
		// pages and admin.css/admin.js have their own adminShellVersion, so a
		// change here never bumps the customer cache or gzip budget.
		if pathIsAdminAsset(name) {
			continue
		}
		_, _ = h.Write([]byte(name))
		_, _ = h.Write([]byte{0})
		_ = binary.Write(h, binary.BigEndian, uint64(len(b)))
		_, _ = h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

// adminShellVersion is the same short hash over the admin-only assets. It
// drives the versioned URLs on /admin* pages via assetAdminURL.
var adminShellVersion = computeAdminShellVersion()

func computeAdminShellVersion() string {
	h := sha256.New()
	var names []string
	_ = fs.WalkDir(webFS, "web", func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && pathIsAdminAsset(path) {
			names = append(names, path)
		}
		return nil
	})
	sort.Strings(names)
	for _, name := range names {
		b, err := fs.ReadFile(webFS, name)
		if err != nil {
			continue
		}
		_, _ = h.Write([]byte(name))
		_, _ = h.Write([]byte{0})
		_ = binary.Write(h, binary.BigEndian, uint64(len(b)))
		_, _ = h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

// pathIsAdminAsset reports whether an embedded web asset is only ever loaded
// by /admin* pages. pages.html.tmpl is not: it renders the customer app too.
func pathIsAdminAsset(name string) bool {
	switch name {
	case "web/admin.css", "web/admin.js":
		return true
	}
	return false
}

// assetAdminURL versions admin-only assets with their own hash.
func assetAdminURL(name string) string {
	return "/static/" + name + "?v=" + adminShellVersion
}

func readEmbeddedAsset(name string) ([]byte, error) {
	b, err := webFS.ReadFile("web/" + name)
	if err != nil {
		return nil, err
	}
	if name == "sw.js" {
		b = bytes.ReplaceAll(b, []byte(swVersionPlaceholder), []byte(shellVersion))
	}
	return b, nil
}

func assetURL(name string) string {
	return "/static/" + name + "?v=" + shellVersion
}

// hubAssetVersions maps compiled hub file names to their content hashes. It is computed once
// because embedded assets never change at runtime.
var hubAssetVersions = hubAssets()

// assetVersionValid reports whether a ?v= query really carries this asset's current content
// hash. Only then is a long-lived immutable cache safe (the URL changes with the bytes).
func assetVersionValid(name, v string) bool {
	if v == "" {
		return false
	}
	switch name {
	case "app.css", "app.js", "tokens.css", "components.css", "pages.css", "ui.js", "drama.css", "drama.js", "install.js", "pwa.js", "player.css", "player.js", "playback-settings.js", "profile.js", "discover.js", "social.js", "hq.js", "content.css", "onboarding-fallback.jpg":
		return v == shellVersion
	case "hub/hub.css", "hub/hub.js":
		return v == hubAssetVersions[strings.TrimPrefix(name, "hub/")]
	}
	if strings.HasPrefix(name, "hub/") {
		// Split chunks carry a content hash in their own file name, so the name is the version.
		base := strings.TrimPrefix(name, "hub/")
		_, ok := hubAssetVersions[base]
		return ok && strings.HasPrefix(base, "chunk-")
	}
	return false
}

func loadTemplates() (*template.Template, error) {
	b, err := webFS.ReadFile("web/pages.html.tmpl")
	if err != nil {
		return nil, err
	}
	hub := hubAssetVersions
	return template.New("pages").Funcs(template.FuncMap{
		"asset":       assetURL,
		"assetAdmin":  assetAdminURL,
		"add":         func(a, b int) int { return a + b },
		"urlquery":    func(s string) string { return url.QueryEscape(s) },
		"listPeriods": func() []string { return planBillingPeriods },
		// moneyMajor renders a stored minor-unit amount back into the major-unit
		// text the admin price field parses ("79" for 7900), so resaving an
		// unchanged plan can never multiply its price.
		"moneyMajor": func(minor int64) string {
			return strconv.FormatFloat(float64(minor)/100, 'f', -1, 64)
		},
		// money renders stored minor units with their currency for read-only
		// analytics tables, e.g. R79.50. It never parses user input.
		"money":   moneyLabel,
		"percent": analyticsPercent,
		// Admin visual pass helpers: chart geometry (never parses input) and
		// the console nav filter.
		"max":                 maxInt,
		"sub":                 func(a, b int) int { return a - b },
		"linePoints":          linePoints,
		"areaPoints":          areaPoints,
		"lower":               strings.ToLower,
		"visibleNav":          visibleNav,
		"templateCurrent":     templateCurrent,
		"analyticsBarWidth":   analyticsBarWidth,
		"analyticsBarVisible": analyticsBarVisible,
		"daysHaveCount":       daysHaveCount,
		"analyticsDayCount":   analyticsDayCount,

		"hubasset": func(name string) string {
			v := hub[name]
			if v == "" {
				return "/static/hub/" + name
			}
			return "/static/hub/" + name + "?v=" + v
		},
	}).Parse(string(b))
}

// hubAssets returns the compiled React hub bundle names under web/hub plus a short content hash
// of each file, so templates can serve content-versioned /static/hub/<name>?v=<hash> URLs.
func hubAssets() map[string]string {
	out := map[string]string{}
	entries, err := fs.ReadDir(webFS, "web/hub")
	if err != nil {
		return out
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".js") && !strings.HasSuffix(e.Name(), ".css") {
			continue
		}
		b, err := fs.ReadFile(webFS, "web/hub/"+e.Name())
		if err != nil {
			continue
		}
		sum := sha256.Sum256(b)
		out[e.Name()] = hex.EncodeToString(sum[:])[:12]
	}
	return out
}

func (s *Server) handleHubStatic(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	// Only names the build actually produced: hub.js, hub.css and split chunk files.
	if _, ok := hubAssetVersions[name]; !ok {
		http.NotFound(w, r)
		return
	}
	ct := "text/javascript; charset=utf-8"
	if strings.HasSuffix(name, ".css") {
		ct = "text/css; charset=utf-8"
	}
	s.serveEmbedded(w, r, "hub/"+name, ct)
}

func (s *Server) serveEmbedded(w http.ResponseWriter, r *http.Request, name, ctype string) {
	b, err := readEmbeddedAsset(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	sum := sha256.Sum256(b)
	etag := `"` + hex.EncodeToString(sum[:]) + `"`
	w.Header().Set("Content-Type", ctype)
	if assetVersionValid(name, r.URL.Query().Get("v")) {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	w.Header().Set("ETag", etag)
	if name == "sw.js" {
		w.Header().Set("Service-Worker-Allowed", "/")
	}
	if inm := r.Header.Get("If-None-Match"); inm != "" {
		for _, raw := range strings.Split(inm, ",") {
			tag := strings.TrimSpace(raw)
			tag = strings.TrimPrefix(tag, "W/")
			if tag == etag || tag == "*" {
				w.WriteHeader(http.StatusNotModified)
				return
			}
		}
	}
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(b)
	}
}
