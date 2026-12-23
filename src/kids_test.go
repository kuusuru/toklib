package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"testing"
)

// Kids profiles are enforced on the server: the flag round-trips through the
// profiles API and a kids profile is refused /admin even when the account is an
// admin.

func doWithCookies(t *testing.T, method, url string, cookies []*http.Cookie, body []byte, headers map[string]string) (*http.Response, []byte) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, url, rd)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, b
}

func TestKidsProfileRoundTripAndAdminRefusal(t *testing.T) {
	session := testClerkSetup(t, "user_kids")
	env := newStage2TestEnv(t, "active")
	u, err := env.st.UpsertUser("user_kids")
	if err != nil {
		t.Fatal(err)
	}
	if err := env.st.SetUserRole(u.ID, "admin"); err != nil {
		t.Fatal(err)
	}
	kids, ok, err := env.st.CreateProfileWithKidsIfUnderCap(u.ID, "Kid", true, maxProfilesPerUser)
	if err != nil || !ok {
		t.Fatalf("create kids = %v %v", ok, err)
	}
	adult, _, err := env.st.CreateProfileWithKidsIfUnderCap(u.ID, "Adult", false, maxProfilesPerUser)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := env.st.CreateProfileWithKidsIfUnderCap(u.ID, "", true, maxProfilesPerUser); err == nil {
		t.Fatal("empty profile name accepted")
	}
	kidsCookie := &http.Cookie{Name: profileCookieName, Value: strconv.FormatInt(kids.ID, 10)}

	// The flag comes back from the profiles API.
	resp, body := doWithCookies(t, http.MethodGet, env.app.URL+"/api/profiles", []*http.Cookie{session}, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list profiles = %d", resp.StatusCode)
	}
	var list struct {
		Profiles []struct {
			ID     int64 `json:"id"`
			IsKids bool  `json:"is_kids"`
		} `json:"profiles"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatal(err)
	}
	seen := false
	for _, p := range list.Profiles {
		if p.ID == kids.ID {
			seen = p.IsKids
		}
	}
	if !seen {
		t.Fatal("kids flag did not round-trip through the profiles API")
	}

	// Editing the flag is owner-scoped and audited.
	payload, _ := json.Marshal(map[string]any{"id": kids.ID, "is_kids": false})
	if resp, _ := doWithCookies(t, http.MethodPost, env.app.URL+"/api/profiles/update", []*http.Cookie{session}, payload, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("update profile = %d", resp.StatusCode)
	}
	if p, _, _ := env.st.ProfileForUser(u.ID, kids.ID); p.IsKids {
		t.Fatal("kids flag was not cleared")
	}
	if !hasAuditAction(t, env.st, "profile.update") {
		t.Fatal("no audit row for the profile change")
	}
	if _, _, err := env.st.UpdateProfile(u.ID, adult.ID, "Adult", true); err != nil {
		t.Fatal(err)
	}
	if p, _, _ := env.st.ProfileForUser(u.ID, kids.ID); p.IsKids {
		t.Fatal("editing the adult profile changed the kid profile")
	}
	// Keep the adult profile non-kids for the gate check below.
	if _, _, err := env.st.UpdateProfile(u.ID, adult.ID, "Adult", false); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := env.st.UpdateProfile(u.ID+1, kids.ID, "Stolen", true); ok {
		t.Fatal("another user updated a profile that is not theirs")
	}
	// Put the kids flag back for the gate check.
	if _, _, err := env.st.UpdateProfile(u.ID, kids.ID, "Kid", true); err != nil {
		t.Fatal(err)
	}

	tunnel := map[string]string{"CF-Connecting-IP": "203.0.113.9"}
	// A kids profile is refused even though the account is an admin.
	resp, _ = doWithCookies(t, http.MethodGet, env.app.URL+"/admin", []*http.Cookie{session, kidsCookie}, nil, tunnel)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("kids /admin = %d, want 403", resp.StatusCode)
	}
	// The same account on a non-kids profile is allowed.
	adultCookie := &http.Cookie{Name: profileCookieName, Value: strconv.FormatInt(adult.ID, 10)}
	resp, _ = doWithCookies(t, http.MethodGet, env.app.URL+"/admin", []*http.Cookie{session, adultCookie}, nil, tunnel)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("adult admin /admin = %d, want 200", resp.StatusCode)
	}
}
