package main

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
)

func TestOnboardingPicksAndForYou(t *testing.T) {
	env := newSignedInStage2TestEnv(t, "active")
	putDrama(t, env.st, Drama{ID: "7719000000000000401", Title: "Romance One", Cover: "https://example.com/r.jpg", Themes: []DramaTag{{Name: "Romance"}}}, "theme:1", 1)
	putDrama(t, env.st, Drama{ID: "7719000000000000402", Title: "Comedy One", Cover: "https://example.com/c.jpg", Themes: []DramaTag{{Name: "Comedy"}}}, "theme:1", 1)
	romance, ok := genreByName(t, env.st, "Romance")
	if !ok {
		t.Fatal("romance genre missing")
	}

	// No picks yet: no For You shelf.
	if got := env.svc.ForYouForProfile(env.profileID); len(got) != 0 {
		t.Fatalf("ForYou without picks = %d items, want 0", len(got))
	}

	// Pick romance only (plus a bogus id that must be dropped).
	body := `{"genre_ids":[` + strconv.FormatInt(romance.ID, 10) + `,99999]}`
	req := env.req(http.MethodPost, env.app.URL+"/api/onboarding/genres", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST onboarding = %d", resp.StatusCode)
	}
	picks, err := env.st.ProfileGenres(env.profileID)
	if err != nil || len(picks) != 1 || picks[0] != romance.ID {
		t.Fatalf("stored picks = %v (err %v), want [%d]", picks, err, romance.ID)
	}
	// For You returns only the picked genre.
	for _, it := range env.svc.ForYouForProfile(env.profileID) {
		if it.ID != "7719000000000000401" {
			t.Fatalf("ForYou contains %s, want only romance drama", it.ID)
		}
	}
	// Other user isolation: fresh profile has no picks and no shelf.
	u2, err := env.st.UpsertUser("user_onboarding_other")
	if err != nil {
		t.Fatal(err)
	}
	p2, err := env.st.CreateProfile(u2.ID, "Other")
	if err != nil {
		t.Fatal(err)
	}
	if got := env.svc.ForYouForProfile(p2.ID); len(got) != 0 {
		t.Fatalf("other profile ForYou = %d, want 0", len(got))
	}
	if picks, _ := env.st.ProfileGenres(p2.ID); len(picks) != 0 {
		t.Fatalf("other profile picks = %v, want none", picks)
	}
	// Clearing picks (skip/retriable) removes the shelf again.
	req = env.req(http.MethodPost, env.app.URL+"/api/onboarding/genres", strings.NewReader(`{"genre_ids":[]}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got := env.svc.ForYouForProfile(env.profileID); len(got) != 0 {
		t.Fatalf("ForYou after clear = %d, want 0", len(got))
	}
}
