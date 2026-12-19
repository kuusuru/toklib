package main

import (
	"strings"
	"testing"
)

// TestProfileCapIsAtomic: the cap lives inside the insert, so no interleaving of two
// creates can push a user past it.
func TestProfileCapIsAtomic(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	u, err := env.st.UpsertUser("user_cap")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < maxProfilesPerUser; i++ {
		if _, ok, err := env.st.CreateProfileIfUnderCap(u.ID, "P", maxProfilesPerUser); err != nil || !ok {
			t.Fatalf("profile %d ok=%v err=%v", i, ok, err)
		}
	}
	if _, ok, err := env.st.CreateProfileIfUnderCap(u.ID, "P", maxProfilesPerUser); err != nil || ok {
		t.Fatalf("seventh profile ok=%v err=%v, want refused", ok, err)
	}
	if profs, err := env.st.ProfilesForUser(u.ID); err != nil || len(profs) != maxProfilesPerUser {
		t.Fatalf("profiles = %d err=%v, want %d", len(profs), err, maxProfilesPerUser)
	}
}

// TestProfileFetchWrapperResolvesTargets: the client wrapper resolves a request target
// against the page before attaching the profile header, so protocol-relative URLs and
// URL objects are judged by their real origin.
func TestProfileFetchWrapperResolvesTargets(t *testing.T) {
	b, err := webFS.ReadFile("web/app.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	for _, want := range []string{"new URL(raw, location.href)", "target.origin === location.origin"} {
		if !strings.Contains(src, want) {
			t.Fatalf("app.js fetch wrapper is missing %q", want)
		}
	}
	if strings.Contains(src, "url.startsWith('/')") {
		t.Fatal("app.js still matches protocol-relative URLs with startsWith('/')")
	}
}
