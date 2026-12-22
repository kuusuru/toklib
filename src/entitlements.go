package main

import (
	"errors"
	"net/http"
	"time"
)

var errInvalidRole = errors.New("invalid role")

// Entitlement is one local access grant. It carries no card data and no
// payment-provider identifiers: those stay with the checkout phase.
type Entitlement struct {
	ID        int64
	UserID    int64
	ProfileID int64
	Kind      string
	DramaID   string
	ExpiresAt int64
	CreatedAt int64
}

// HasEntitlement reports an unexpired grant for this profile, either a drama
// grant for the given drama or an account-wide grant (empty drama id).
func (s *Store) HasEntitlement(profileID int64, dramaID string) (bool, error) {
	if profileID <= 0 {
		return false, nil
	}
	var n int
	err := s.reader().QueryRow(`SELECT COUNT(*) FROM entitlements
		WHERE profile_id=? AND (drama_id='' OR drama_id=?) AND (expires_at=0 OR expires_at>?)`,
		profileID, dramaID, time.Now().Unix()).Scan(&n)
	return n > 0, err
}

// GrantEntitlement adds one grant and returns its id. expiresAt 0 means no expiry.
func (s *Store) GrantEntitlement(userID, profileID int64, kind, dramaID string, expiresAt int64) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO entitlements(user_id,profile_id,kind,drama_id,expires_at,created_at) VALUES(?,?,?,?,?,?)`,
		userID, profileID, kind, dramaID, expiresAt, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// canIssuePlayback is the one entitlement decision used before a signed link is
// issued. A video flagged paid/locked upstream is never playable, whatever the
// local grant. While the paywall is off, every free episode is included.
func (s *Server) canIssuePlayback(r *http.Request, v Video) bool {
	if v.ID == "" || v.Paid {
		return false
	}
	profileID, ok := s.viewer(r).DataProfile()
	if !ok {
		return false
	}
	if s.st.AdminSetting(paywallEnabledKey) != "1" {
		return true
	}
	if ent, err := s.st.HasEntitlement(profileID, v.DramaID); err == nil && ent {
		return true
	}
	limit := mustAtoi(s.st.AdminSetting(freeEpisodeLimitKey))
	return v.EpisodeNumber > 0 && v.EpisodeNumber <= limit
}

// signedPlayURL returns the short-lived playback URL for a video, or "" when
// the viewer is not allowed to receive one. It is the only place a /s/v link is
// minted.
func (s *Server) signedPlayURL(r *http.Request, v Video) string {
	if s.signer == nil || !s.canIssuePlayback(r, v) {
		return ""
	}
	profileID, _ := s.viewer(r).DataProfile()
	return s.signer.issue(v.ID, profileID, time.Now())
}

// playbackViewer requires a signed-in viewer with a selected profile for the
// playback APIs. Signing a link for an anonymous caller would hand it to anyone
// (V7), so these endpoints answer 401 instead.
func (s *Server) playbackViewer(w http.ResponseWriter, r *http.Request) bool {
	if !s.viewer(r).SignedIn() {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "sign in to play"})
		return false
	}
	if _, ok := s.viewer(r).DataProfile(); !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "choose a profile to play"})
		return false
	}
	return true
}

// playbackJSON is the public video DTO with only a signed play link. When the
// viewer may not play it, the play field is removed rather than left unsigned.
func (s *Server) playbackJSON(r *http.Request, v Video) map[string]any {
	m := publicVideoJSON(v)
	if play := s.signedPlayURL(r, v); play != "" {
		m["play"] = play
	} else {
		delete(m, "play")
		m["has_play"] = false
	}
	return m
}
