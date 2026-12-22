package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Short-lived playback links.
//
// /s/v/{id} proxies the video and has no other per-user gate, so the link is
// the gate: HMAC-SHA256 over video id, expiry, profile id and key id. The key
// comes from the environment only. The profile id is also checked against the
// resolved viewer, so a copied link does not work for another session.

const (
	signedMediaTTL     = 4 * time.Hour // covers one episode plus seeks
	signedMediaParam   = "sig"
	signedExpiryParam  = "exp"
	signedProfileParam = "prof"
	signedKeyParam     = "kid"
)

type mediaSigner struct {
	activeID  string
	activeKey []byte
	prevID    string
	prevKey   []byte
}

// loadMediaSigner reads the signing keys from the environment. A missing key
// is a startup error: an ephemeral fallback would silently invalidate every
// playback link on restart. Local development opts in with
// TOKLIB_DEV_EPHEMERAL_SIGNING=1.
func loadMediaSigner() (*mediaSigner, error) {
	m := &mediaSigner{
		activeID: strings.TrimSpace(os.Getenv("TOKLIB_URL_SIGNING_KEY_ID")),
		prevID:   strings.TrimSpace(os.Getenv("TOKLIB_URL_SIGNING_PREV_KEY_ID")),
	}
	if m.activeID == "" {
		m.activeID = "k1"
	}
	if k := strings.TrimSpace(os.Getenv("TOKLIB_URL_SIGNING_KEY")); k != "" {
		m.activeKey = []byte(k)
	}
	if k := strings.TrimSpace(os.Getenv("TOKLIB_URL_SIGNING_PREV_KEY")); k != "" {
		m.prevKey = []byte(k)
	}
	if m.prevID == "" {
		m.prevID = "prev"
	}
	if len(m.activeKey) == 0 {
		if os.Getenv("TOKLIB_DEV_EPHEMERAL_SIGNING") != "1" {
			return nil, fmt.Errorf("TOKLIB_URL_SIGNING_KEY is not set: playback links need a stable key (set TOKLIB_DEV_EPHEMERAL_SIGNING=1 only for local development)")
		}
		b := make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			return nil, err
		}
		m.activeKey, m.activeID = b, "ephemeral"
		log.Printf("signed playback: TOKLIB_URL_SIGNING_KEY is not set; using an ephemeral key, links stop working on restart")
	} else if len(m.activeKey) < 32 {
		log.Printf("signed playback: TOKLIB_URL_SIGNING_KEY is shorter than 32 bytes; use a long random key (openssl rand -hex 32)")
	}
	if len(m.prevKey) > 0 && len(m.prevKey) < 32 {
		log.Printf("signed playback: TOKLIB_URL_SIGNING_PREV_KEY is shorter than 32 bytes; use a long random key")
	}
	return m, nil
}

func (m *mediaSigner) keyFor(kid string) []byte {
	switch {
	case kid == m.activeID:
		return m.activeKey
	case kid == m.prevID && len(m.prevKey) > 0:
		return m.prevKey
	}
	return nil
}

func (m *mediaSigner) payload(id string, exp, profileID int64, kid string) string {
	return "v|" + id + "|" + strconv.FormatInt(exp, 10) + "|" + strconv.FormatInt(profileID, 10) + "|" + kid
}

func (m *mediaSigner) mac(id string, exp, profileID int64, kid string) string {
	key := m.keyFor(kid)
	if key == nil {
		return ""
	}
	h := hmac.New(sha256.New, key)
	h.Write([]byte(m.payload(id, exp, profileID, kid)))
	return hex.EncodeToString(h.Sum(nil))
}

// issue mints one playback URL for the active key.
func (m *mediaSigner) issue(id string, profileID int64, now time.Time) string {
	if m == nil || id == "" || profileID <= 0 {
		return ""
	}
	exp := now.Add(signedMediaTTL).Unix()
	sig := m.mac(id, exp, profileID, m.activeID)
	if sig == "" {
		return ""
	}
	q := url.Values{}
	q.Set(signedExpiryParam, strconv.FormatInt(exp, 10))
	q.Set(signedProfileParam, strconv.FormatInt(profileID, 10))
	q.Set(signedKeyParam, m.activeID)
	q.Set(signedMediaParam, sig)
	return "/s/v/" + id + "?" + q.Encode()
}

// signFeed rewrites every slide's play link as a signed URL for this viewer.
func (s *Server) signFeed(r *http.Request, v *FeedView) {
	for i := range v.Items {
		v.Items[i].Video.Play = s.signedPlayURL(r, v.Items[i].Video)
	}
}

// verifyMediaSignature checks the link and that it belongs to this viewer.
// It never says which part failed: the caller answers a plain 404.
func (s *Server) verifyMediaSignature(r *http.Request, id string) bool {
	m := s.signer
	if m == nil {
		return false
	}
	q := r.URL.Query()
	exp, err := strconv.ParseInt(q.Get(signedExpiryParam), 10, 64)
	if err != nil || exp < time.Now().Unix() {
		return false
	}
	profileID, err := strconv.ParseInt(q.Get(signedProfileParam), 10, 64)
	if err != nil || profileID <= 0 {
		return false
	}
	kid, got := q.Get(signedKeyParam), q.Get(signedMediaParam)
	want := m.mac(id, exp, profileID, kid)
	if want == "" || len(got) != len(want) || !hmac.Equal([]byte(got), []byte(want)) {
		return false
	}
	pid, ok := s.viewer(r).DataProfile()
	return ok && pid == profileID
}
