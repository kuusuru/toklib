package main

import (
	"bytes"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"
)

// TestAdminGate: the TikTok account worker and the raw feed live behind the admin gate.
// With no token only a direct loopback request may enter; a tunnel-forwarded request or
// a non-admin path never does. With a token, every admin route needs it.
func TestAdminGate(t *testing.T) {
	env := newStage2TestEnv(t, "active")

	// No token configured: direct loopback (the test client) works.
	status, page := env.get(t, "/admin")
	if status != 200 || !strings.Contains(page, "TikTok account worker") {
		t.Fatalf("/admin status=%d admin=%v", status, strings.Contains(page, "TikTok account worker"))
	}

	// The same request through the tunnel carries CF-Connecting-IP and is refused.
	req, err := http.NewRequest(http.MethodGet, env.app.URL+"/admin", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("CF-Connecting-IP", "203.0.113.9")
	noFollow := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noFollow.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	// Through the tunnel the HTML admin view now sends signed-out visitors to the
	// dedicated login page instead of hiding the surface.
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/admin/login" {
		t.Fatalf("tunnel /admin status=%d location=%q, want 302 /admin/login", resp.StatusCode, resp.Header.Get("Location"))
	}

	// The old user-facing sign-in surface is gone completely.
	for _, path := range []string{"/login", "/login/qr.png", "/api/login/status"} {
		if st, _ := env.get(t, path); st != 404 {
			t.Fatalf("%s status=%d, want 404", path, st)
		}
	}
	if resp, err := http.Post(env.app.URL+"/api/login/password", "application/json", strings.NewReader(`{}`)); err != nil || resp.StatusCode != 404 {
		t.Fatalf("old password route = %v %v", resp, err)
	} else {
		resp.Body.Close()
	}

	// With a token, nothing is open without it.
	t.Setenv("TOKLIB_ADMIN_TOKEN", "correct-horse")
	for _, path := range []string{"/admin", "/admin/feed", "/admin/api/login/status"} {
		if st, _ := env.get(t, path); st != 404 {
			t.Fatalf("%s without the token status=%d, want 404", path, st)
		}
	}
	// ?token= sets the cookie once, the redirect drops it from the URL, and the cookie opens it.
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	resp, err = client.Get(env.app.URL + "/admin?token=correct-horse")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	resp, err = client.Get(env.app.URL + "/admin")
	if err != nil {
		t.Fatal(err)
	}
	body := make([]byte, 4096)
	n, _ := resp.Body.Read(body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(body[:n]), "TikTok account worker") {
		t.Fatalf("tokened /admin status=%d", resp.StatusCode)
	}
}

// TestUserPagesCarryNoCreatorOrAccountSurface: a pure drama app. No served user page or
// public JSON may carry a creator handle, the account state or a sign-in link; the admin
// feed keeps handles.
func TestUserPagesCarryNoCreatorOrAccountSurface(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	const creator = "skybridgetv_ca_01"

	paths := []string{
		"/", "/discover", "/drama/7715233405928641556", "/watch/" + fakeEpisodeID(1),
		"/mylist", "/series/s_0000000001", "/resolve?url=7715233405928641556",
		"/api/home", "/api/library",
	}
	for _, path := range paths {
		status, body := env.get(t, path)
		if status != 200 && status != 404 {
			t.Fatalf("%s status=%d", path, status)
		}
		lower := strings.ToLower(body)
		for _, unwanted := range []string{creator, "data-handle", "login_state", "logged_in", `href="/login"`, "for-you"} {
			if strings.Contains(lower, strings.ToLower(unwanted)) {
				t.Fatalf("%s still carries %q", path, unwanted)
			}
		}
	}

	// The admin feed keeps the creator handle for the operator; the same template
	// rendered for a user page does not.
	tpl, err := loadTemplates()
	if err != nil {
		t.Fatal(err)
	}
	view := FeedView{Items: []SlideView{{Video: Video{ID: fakeVideoID, Creator: Creator{Handle: creator}}}}}
	var buf bytes.Buffer
	if err := tpl.ExecuteTemplate(&buf, "feed", FeedView{Admin: true, Items: view.Items}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), creator) {
		t.Fatal("admin feed template does not show the creator handle")
	}
	buf.Reset()
	if err := tpl.ExecuteTemplate(&buf, "feed", view); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), creator) || strings.Contains(buf.String(), "data-handle") {
		t.Fatal("user feed template still shows the creator surface")
	}
}

// TestAdminPanelOverview: /admin carries the dashboard overview and the
// display-only configuration section, built from existing data only.
func TestAdminPanelOverview(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	_, page := env.get(t, "/admin")
	for _, want := range []string{"Dashboard overview", "Catalog Dramas", "views", "plays (7d)", "Player UX &amp; Custom Lists Limit", "Auth, Worker &amp; Security"} {
		if !strings.Contains(page, want) {
			t.Fatalf("/admin missing %q", want)
		}
	}
	if strings.Contains(page, "CLERK_SECRET_KEY") || strings.Contains(page, "sk_test") {
		t.Fatalf("/admin printed a secret")
	}
}
