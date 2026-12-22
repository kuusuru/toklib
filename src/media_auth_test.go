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
