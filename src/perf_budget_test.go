package main

import (
	"bytes"
	"compress/gzip"
	"regexp"
	"strings"
	"testing"
)

// Performance budgets. They are enforced twice: `go test` runs them here, and
// scripts/perf-budget.sh parses the `perf-budget` lines below for a one-screen report.
// Sizes are gzip -9 bytes, the same compression the browser gets.
const (
	hubFirstPaintBudget = 86_016    // 84 KiB: hub.js plus every chunk it statically imports
	hubCSSBudget        = 8_192     // 8 KiB
	appJSBudget         = 40_960    // 40 KiB
	appCSSBudget        = 12_288    // 12 KiB
	shellBudget         = 47 * 1024 // third video slot + half-swipe preview (round 2)
)

func gzipSize(b []byte) int {
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	_, _ = zw.Write(b)
	_ = zw.Close()
	return buf.Len()
}

// staticChunkImport matches esbuild's static chunk imports in the built entry.
var staticChunkImport = regexp.MustCompile(`from"\./(chunk-[A-Za-z0-9]+\.js)"`)

func budgetCheck(t *testing.T, name string, value, budget int) {
	t.Helper()
	t.Logf("perf-budget %s value=%d budget=%d", name, value, budget)
	if value > budget {
		t.Fatalf("%s is %d B, over its %d B budget", name, value, budget)
	}
}

// TestPerfBudgetHubFirstPaint covers everything the browser must download and parse
// before the hub can paint: the entry plus its static chunks. Dynamic chunks (the search
// dialog) are excluded on purpose, that is what the split is for.
func TestPerfBudgetHubFirstPaint(t *testing.T) {
	hub, err := webFS.ReadFile("web/hub/hub.js")
	if err != nil {
		t.Fatal(err)
	}
	first := gzipSize(hub)
	assets := []string{"hub.js"}
	for _, m := range staticChunkImport.FindAllStringSubmatch(string(hub), -1) {
		b, err := webFS.ReadFile("web/hub/" + m[1])
		if err != nil {
			t.Fatalf("hub.js imports %s but it is not embedded: %v", m[1], err)
		}
		first += gzipSize(b)
		assets = append(assets, m[1])
	}
	t.Logf("perf-budget hub-first-paint-assets assets=%d list=%s", len(assets), strings.Join(assets, ","))
	budgetCheck(t, "hub-first-paint", first, hubFirstPaintBudget)

	css, err := webFS.ReadFile("web/hub/hub.css")
	if err != nil {
		t.Fatal(err)
	}
	budgetCheck(t, "hub-css", gzipSize(css), hubCSSBudget)
}

// TestPerfBudgetShell covers the server-rendered app shell that every page pays for.
func TestPerfBudgetShell(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	get := func(path string) []byte {
		t.Helper()
		resp, body := getBody(t, env.app.URL+path, nil)
		if resp.StatusCode != 200 {
			t.Fatalf("%s status=%d", path, resp.StatusCode)
		}
		return body
	}
	assets := map[string][]byte{
		"index.html": get("/"),
		"app.css":    get("/static/app.css"),
		"app.js":     get("/static/app.js"),
		"manifest":   get("/manifest.webmanifest"),
		"sw.js":      get("/sw.js"),
	}
	total := 0
	for _, name := range []string{"index.html", "app.css", "app.js", "manifest", "sw.js"} {
		n := gzipSize(assets[name])
		total += n
		t.Logf("perf-budget shell-%s value=%d", name, n)
	}
	budgetCheck(t, "app-js", gzipSize(assets["app.js"]), appJSBudget)
	budgetCheck(t, "app-css", gzipSize(assets["app.css"]), appCSSBudget)
	budgetCheck(t, "shell", total, shellBudget)
}
