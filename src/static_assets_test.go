package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestStaticAssetsReferencedByPagesAreServed is the regression for the live social.js
// 404: the drama page emitted /static/social.js but handleStatic's content-type map did
// not list it, so the request fell through to a 404 and the like button, list picker and
// profile rename did nothing.
//
// It reads the template for every {{asset "..."}} reference, so a new page asset that is
// not added to the map fails here instead of in production.
func TestStaticAssetsReferencedByPagesAreServed(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	tpl, err := os.ReadFile("web/pages.html.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`\{\{asset "([^"]+)"\}\}`)
	seen := map[string]bool{}
	for _, m := range re.FindAllStringSubmatch(string(tpl), -1) {
		name := m[1]
		if seen[name] {
			continue
		}
		seen[name] = true
		resp, body := getBody(t, env.app.URL+"/static/"+name, nil)
		if resp.StatusCode != 200 {
			t.Fatalf("/static/%s status=%d, referenced by the page template but not served", name, resp.StatusCode)
		}
		ct := resp.Header.Get("Content-Type")
		want := "text/javascript"
		switch {
		case strings.HasSuffix(name, ".css"):
			want = "text/css"
		case strings.HasSuffix(name, ".jpg"), strings.HasSuffix(name, ".jpeg"):
			want = "image/jpeg"
		case strings.HasSuffix(name, ".png"):
			want = "image/png"
		}
		if !strings.Contains(ct, want) {
			t.Fatalf("/static/%s content-type = %q, want %s", name, ct, want)
		}
		if len(body) == 0 {
			t.Fatalf("/static/%s is empty", name)
		}
	}
	// The exact asset from the live defect must stay covered.
	if !seen["social.js"] {
		t.Fatal("the page template no longer references social.js: move this regression to the asset that replaced it")
	}
}
