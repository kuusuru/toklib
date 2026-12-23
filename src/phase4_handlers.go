package main

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
)

// Phase 4 API additions: profile delete, watch-history management and the
// richer likes response. All three are owner-scoped through the viewer's
// validated profile, never a client-supplied profile id.

// handleAPIProfilesDelete removes one of the viewer's own profiles. It needs an
// explicit confirm, refuses the active profile, and the store refuses the last
// profile of the account.
func (s *Server) handleAPIProfilesDelete(w http.ResponseWriter, r *http.Request) {
	pv := s.viewer(r)
	if !pv.SignedIn() {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "sign in first"})
		return
	}
	var body struct {
		ID      int64 `json:"id"`
		Confirm bool  `json:"confirm"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 2048)).Decode(&body); err != nil || body.ID <= 0 {
		writeJSONError(w, ErrBadInput)
		return
	}
	if !body.Confirm {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "confirm is required to delete a profile"})
		return
	}
	if body.ID == pv.ProfileID {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "switch to another profile before deleting this one"})
		return
	}
	before, ok, err := s.st.ProfileForUser(pv.UserID, body.ID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "profiles unavailable"})
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "profile not found"})
		return
	}
	done, err := s.st.DeleteProfile(pv.UserID, body.ID)
	if err != nil {
		log.Printf("profile delete %d: %v", body.ID, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not delete the profile"})
		return
	}
	if !done {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "the last profile cannot be deleted"})
		return
	}
	if err := s.st.LogAdminAction(pv.ClerkID, "profile.delete", strconv.FormatInt(body.ID, 10), before.Name, "", adminClientIP(r)); err != nil {
		log.Printf("profile delete audit %d: %v", body.ID, err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": true, "id": body.ID})
}

// handleDeleteHistoryItem removes one watch-history row for the active profile.
func (s *Server) handleDeleteHistoryItem(w http.ResponseWriter, r *http.Request) {
	profile, ok := socialProfile(w, r, s)
	if !ok {
		return
	}
	video, ok := CanonicalVideoID(strings.TrimSpace(r.PathValue("video")))
	if !ok {
		writeJSONError(w, ErrBadInput)
		return
	}
	done, err := s.st.ProgressDelete(profile, video)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "history unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": done, "video_id": video})
}

// handleClearHistory empties the active profile's watch history.
func (s *Server) handleClearHistory(w http.ResponseWriter, r *http.Request) {
	profile, ok := socialProfile(w, r, s)
	if !ok {
		return
	}
	n, err := s.st.ProgressClear(profile)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "history unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "cleared": n})
}
