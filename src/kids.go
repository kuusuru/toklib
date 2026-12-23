package main

import "net/http"

// Kids profiles are a server-side restriction, not a UI hint. The flag lives on
// the profile row (profiles.is_kids) and every gate that must refuse a kids
// profile calls viewerIsKids, so a later playback or purchase gate reuses the
// same decision instead of re-reading the cookie itself.

// viewerProfile returns the active profile of the signed-in viewer, owner-checked.
func (s *Server) viewerProfile(r *http.Request) (Profile, bool) {
	pv := s.viewer(r)
	if !pv.SignedIn() || pv.ProfileID <= 0 {
		return Profile{}, false
	}
	p, ok, err := s.st.ProfileForUser(pv.UserID, pv.ProfileID)
	if err != nil || !ok {
		return Profile{}, false
	}
	return p, true
}

// viewerIsKids reports whether the active profile is a kids profile. No profile
// (anonymous, loopback, ops) is never treated as kids.
func (s *Server) viewerIsKids(r *http.Request) bool {
	p, ok := s.viewerProfile(r)
	return ok && p.IsKids
}
