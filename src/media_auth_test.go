package main

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"testing"
	"time"
)

// newMediaSession creates a user, profile and session for signed media tests.
func newMediaSession(t *testing.T, st *Store, tag string) (*http.Cookie, int64) {
	t.Helper()
	u, err := st.UpsertUser(fmt.Sprintf("user_media_%s_%d", tag, time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	p, err := st.CreateProfile(u.ID, "Me")
	if err != nil {
		t.Fatal(err)
	}
	raw := fmt.Sprintf("media-token-%s-%d", tag, time.Now().UnixNano())
	if err := st.CreateSession(u.ID, p.ID, hashSessionToken(raw), time.Now().Add(time.Hour).Unix(), "", ""); err != nil {
		t.Fatal(err)
	}
	return &http.Cookie{Name: sessionCookieName, Value: raw}, p.ID
}

// signMediaPath signs /s/v/{id} for one profile with the server's active key.
func signMediaPath(srv *Server, id string, profileID int64) string {
	exp := time.Now().Add(time.Hour).Unix()
	kid := srv.signer.activeID
	sig := srv.signer.mac(id, exp, profileID, kid)
	q := url.Values{}
	q.Set(signedExpiryParam, strconv.FormatInt(exp, 10))
	q.Set(signedProfileParam, strconv.FormatInt(profileID, 10))
	q.Set(signedKeyParam, kid)
	q.Set(signedMediaParam, sig)
	return "/s/v/" + id + "?" + q.Encode()
}

// mediaHdr is the session cookie plus any extra request headers.
func mediaHdr(c *http.Cookie, extra map[string]string) map[string]string {
	h := map[string]string{"Cookie": c.String()}
	for k, v := range extra {
		h[k] = v
	}
	return h
}

// mediaAuth lazily creates one signed-in profile per test env.
func (e *testEnv) mediaAuth(t *testing.T) (*http.Cookie, int64) {
	t.Helper()
	if e.mediaCookie == nil {
		e.mediaCookie, e.mediaProfile = newMediaSession(t, e.st, "env")
	}
	return e.mediaCookie, e.mediaProfile
}

// mediaPath signs /s/v/{id} for the env's media profile.
func (e *testEnv) mediaPath(t *testing.T, id string) string {
	t.Helper()
	_, pid := e.mediaAuth(t)
	return signMediaPath(e.srv, id, pid)
}

// mediaHeaders is the session cookie plus any extra request headers.
func (e *testEnv) mediaHeaders(t *testing.T, extra map[string]string) map[string]string {
	t.Helper()
	c, _ := e.mediaAuth(t)
	return mediaHdr(c, extra)
}

// signInMedia gives a stage2 test env one signed-in viewer for /watch pages.
func (e *stage2TestEnv) signInMedia(t *testing.T) {
	t.Helper()
	if e.cookie == nil {
		e.cookie, e.profileID = newMediaSession(t, e.st, "stage2")
	}
}

// signInProfile gives a stage2 test env a signed-in viewer with a remembered profile cookie.
func (e *stage2TestEnv) signInProfile(t *testing.T) {
	t.Helper()
	e.signInMedia(t)
	e.profileCookie = &http.Cookie{Name: profileCookieName, Value: strconv.FormatInt(e.profileID, 10)}
}

// mediaAuth is the stage2 env's signed-in viewer.
func (e *stage2TestEnv) mediaAuth(t *testing.T) (*http.Cookie, int64) {
	t.Helper()
	e.signInMedia(t)
	return e.cookie, e.profileID
}

// mediaPath signs /s/v/{id} for a stage2 test env.
func (e *stage2TestEnv) mediaPath(t *testing.T, id string) string {
	t.Helper()
	e.signInMedia(t)
	return signMediaPath(e.srv, id, e.profileID)
}

// mediaHeaders is the stage2 env's session cookie plus extra headers, using the
// same profile the signed path is bound to.
func (e *stage2TestEnv) mediaHeaders(t *testing.T, extra map[string]string) map[string]string {
	t.Helper()
	e.signInMedia(t)
	return mediaHdr(e.cookie, extra)
}

// TestSignedMediaLinkRejectsUnsignedExpiredForgedAndWrongProfile proves every
// way a /s/v link can be wrong answers the same plain 404.
func TestSignedMediaLinkRejectsUnsignedExpiredForgedAndWrongProfile(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	env.signInMedia(t)
	id := fakeEpisodeID(1)
	signer := env.srv.signer
	pid := env.profileID
	link := func(exp, profile int64, kid, sig string) string {
		q := url.Values{}
		q.Set(signedExpiryParam, strconv.FormatInt(exp, 10))
		q.Set(signedProfileParam, strconv.FormatInt(profile, 10))
		q.Set(signedKeyParam, kid)
		q.Set(signedMediaParam, sig)
		return "/s/v/" + id + "?" + q.Encode()
	}
	if st, _ := env.get(t, signMediaPath(env.srv, id, pid)); st != http.StatusOK && st != http.StatusPartialContent {
		t.Fatalf("valid link status=%d", st)
	}
	future := time.Now().Add(time.Hour).Unix()
	past := time.Now().Add(-time.Minute).Unix()
	good := signer.mac(id, future, pid, signer.activeID)
	tampered := []byte(good)
	if tampered[0] == '0' {
		tampered[0] = '1'
	} else {
		tampered[0] = '0'
	}
	cases := map[string]string{
		"unsigned":      "/s/v/" + id,
		"expired":       link(past, pid, signer.activeID, signer.mac(id, past, pid, signer.activeID)),
		"forged":        link(future, pid, signer.activeID, string(tampered)),
		"wrong profile": link(future, pid+1, signer.activeID, signer.mac(id, future, pid+1, signer.activeID)),
		"unknown kid":   link(future, pid, "nope", good),
	}
	for name, path := range cases {
		if st, _ := env.get(t, path); st != http.StatusNotFound {
			t.Fatalf("%s link status=%d, want 404", name, st)
		}
	}
}

// dramaMedia lazily creates the drama env's media viewer.
func (e *dramaTestEnv) dramaMedia(t *testing.T) {
	t.Helper()
	if e.mediaCookie == nil {
		e.mediaCookie, e.mediaProfile = newMediaSession(t, e.st, "drama")
	}
}

// mediaPath signs /s/v/{id} for a drama test env.
func (e *dramaTestEnv) mediaPath(t *testing.T, id string) string {
	t.Helper()
	e.dramaMedia(t)
	return signMediaPath(e.srv, id, e.mediaProfile)
}

// mediaHeaders is the drama env's session cookie plus extra headers.
func (e *dramaTestEnv) mediaHeaders(t *testing.T, extra map[string]string) map[string]string {
	t.Helper()
	e.dramaMedia(t)
	return mediaHdr(e.mediaCookie, extra)
}
