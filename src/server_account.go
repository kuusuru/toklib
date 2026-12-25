package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
)

// TokLib account surface: Clerk sign-in, the Netflix-style profile picker and its API.
// The Clerk secret key is never read here; only the public publishable key reaches the page.

const maxProfilesPerUser = 6

// profileCookieName carries the picker's choice. The server reads it in
// viewerForUser; the picker sets it via POST /api/profiles/select.
const profileCookieName = "toklib_profile"

// profileRememberMaxAge is how long a "remember this profile" pick lasts.
const profileRememberMaxAge = 30 * 24 * 60 * 60

type SignInView struct {
	Title          string
	Mode           string
	Enabled        bool
	SignedIn       bool
	DisplayName    string
	PublishableKey string
	FrontendAPI    string
	ClerkScript    string
	ClerkUI        string
}

type ProfilesView struct {
	Title          string
	Profiles       []Profile
	ActiveProfile  int64
	MaxProfiles    int
	IsAdmin        bool
	PublishableKey string
	FrontendAPI    string
	ClerkScript    string
}

func clerkConfigured() bool {
	return strings.TrimSpace(os.Getenv("CLERK_PUBLISHABLE_KEY")) != "" && clerkFrontendAPI() != ""
}

func (s *Server) profileSelected(r *http.Request, pv Viewer) bool {
	if !pv.SignedIn() {
		return false
	}
	if s.profileRemembered(r, pv) {
		return true
	}
	if raw := strings.TrimSpace(r.Header.Get("X-Profile-Id")); raw != "" {
		if pid, err := strconv.ParseInt(raw, 10, 64); err == nil && pid > 0 {
			_, ok, perr := s.st.ProfileForUser(pv.UserID, pid)
			return perr == nil && ok
		}
	}
	return false
}

// handleAPISession is the public account state the hub header needs: whether Clerk is
// configured and whether this visitor is signed in. It never carries a secret.
func (s *Server) handleAPISession(w http.ResponseWriter, r *http.Request) {
	pv := s.viewer(r)
	out := map[string]any{"clerk_enabled": clerkConfigured(), "signed_in": pv.SignedIn()}
	if pv.SignedIn() {
		out["is_admin"] = pv.Role == "admin"
		out["profile_id"] = pv.ProfileID
		out["profile_selected"] = s.profileSelected(r, pv)
		episodesWatched := 0
		if pv.ProfileID > 0 {
			if n, err := s.st.ProfileEpisodesWatchedCount(pv.ProfileID); err == nil {
				episodesWatched = n
			}
		}
		out["episodes_watched"] = episodesWatched
		if p, ok, err := s.st.ProfileForUser(pv.UserID, pv.ProfileID); err == nil && ok {
			out["profile_name"] = p.Name
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleSignUpPage(w http.ResponseWriter, r *http.Request) {
	s.renderClerkPage(w, r, "signup")
}

func (s *Server) handleSignInPage(w http.ResponseWriter, r *http.Request) {
	s.renderClerkPage(w, r, "signin")
}

// renderClerkPage serves the shared sign-in/sign-up shell. Both mounts point at each
// other, so the widget can switch between them without leaving the app.
func (s *Server) renderClerkPage(w http.ResponseWriter, r *http.Request, mode string) {
	v := SignInView{Title: "Sign in", Mode: mode, Enabled: clerkConfigured()}
	if mode == "signup" {
		v.Title = "Sign up"
	}
	if pv := s.viewer(r); pv.SignedIn() {
		v.SignedIn = true
		if p, ok, _ := s.st.ProfileForUser(pv.UserID, pv.ProfileID); ok {
			v.DisplayName = p.Name
		}
	}
	if v.Enabled {
		v.PublishableKey = strings.TrimSpace(os.Getenv("CLERK_PUBLISHABLE_KEY"))
		v.FrontendAPI = clerkFrontendAPI()
		v.ClerkScript = clerkScriptURL()
		v.ClerkUI = clerkUIURL()
	}
	s.render(w, "signin", v, http.StatusOK)
}

func (s *Server) handleProfilesPage(w http.ResponseWriter, r *http.Request) {
	pv := s.viewer(r)
	if !pv.SignedIn() {
		http.Redirect(w, r, "/signin", http.StatusFound)
		return
	}
	// This page is both the gate's picker and the destination of the header's
	// "Switch profile" / "Account & settings" entries, so it always renders. It used to
	// bounce a remembered profile straight back to /, which made both menu items look
	// dead.
	profs, err := s.st.ProfilesForUser(pv.UserID)
	if err != nil {
		log.Printf("profiles: %v", err)
		http.Error(w, "could not load profiles", http.StatusInternalServerError)
		return
	}
	v := ProfilesView{Title: "Who is watching?", Profiles: profs, ActiveProfile: pv.ProfileID, MaxProfiles: maxProfilesPerUser, IsAdmin: pv.Role == "admin"}
	if clerkConfigured() {
		v.PublishableKey = strings.TrimSpace(os.Getenv("CLERK_PUBLISHABLE_KEY"))
		v.FrontendAPI = clerkFrontendAPI()
		v.ClerkScript = clerkScriptURL()
	}
	s.render(w, "profiles", v, http.StatusOK)
}

// handleAPIConfig hands the PWA the public Clerk settings. The secret key is never part
// of this response.
func (s *Server) handleAPIConfig(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"clerk_enabled": false}
	if clerkConfigured() {
		out["clerk_enabled"] = true
		out["clerk_publishable_key"] = strings.TrimSpace(os.Getenv("CLERK_PUBLISHABLE_KEY"))
		out["clerk_frontend_api"] = clerkFrontendAPI()
	}
	writeJSON(w, http.StatusOK, out)
}

func profileJSON(p Profile) map[string]any {
	return map[string]any{"id": p.ID, "name": p.Name, "avatar": p.Avatar, "is_kids": p.IsKids}
}

func (s *Server) handleAPIProfilesList(w http.ResponseWriter, r *http.Request) {
	pv := s.viewer(r)
	if !pv.SignedIn() {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "sign in first"})
		return
	}
	profs, err := s.st.ProfilesForUser(pv.UserID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "profiles unavailable"})
		return
	}
	out := make([]map[string]any, 0, len(profs))
	for _, p := range profs {
		out = append(out, profileJSON(p))
	}
	writeJSON(w, http.StatusOK, map[string]any{"profiles": out, "active": pv.ProfileID, "max": maxProfilesPerUser})
}

// handleAPIProfilesSelect makes a profile the active one. remember=true keeps
// the cookie for 30 days so the picker is skipped; remember=false is a session
// cookie, so the next sign-in shows the picker again.
func (s *Server) handleAPIProfilesSelect(w http.ResponseWriter, r *http.Request) {
	pv := s.viewer(r)
	if !pv.SignedIn() {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "sign in first"})
		return
	}
	var body struct {
		ID        int64 `json:"id"`
		ProfileID int64 `json:"profile_id"`
		Remember  bool  `json:"remember"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
		writeJSONError(w, ErrBadInput)
		return
	}
	if body.ID <= 0 {
		body.ID = body.ProfileID
	}
	if body.ID <= 0 {
		writeJSONError(w, ErrBadInput)
		return
	}
	p, ok, err := s.st.ProfileForUser(pv.UserID, body.ID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "profiles unavailable"})
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "profile not found"})
		return
	}
	maxAge := 0
	if body.Remember {
		maxAge = profileRememberMaxAge
	}
	http.SetCookie(w, &http.Cookie{
		Name:     profileCookieName,
		Value:    strconv.FormatInt(p.ID, 10),
		Path:     "/",
		HttpOnly: true,
		Secure:   requestHTTPS(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   maxAge,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "profile": profileJSON(p), "remember": body.Remember})
}

// handleAPIProfilesRename renames one of the user's own profiles. The default profile
// is created as "Me", and until this endpoint existed there was no way to change it.
func (s *Server) handleAPIProfilesRename(w http.ResponseWriter, r *http.Request) {
	pv := s.viewer(r)
	if !pv.SignedIn() {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "sign in first"})
		return
	}
	var body struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 2048)).Decode(&body); err != nil || body.ID <= 0 {
		writeJSONError(w, ErrBadInput)
		return
	}
	name := CleanText(body.Name, 30)
	if name == "" {
		writeJSONError(w, ErrBadInput)
		return
	}
	p, ok, err := s.st.RenameProfile(pv.UserID, body.ID, name)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "profiles unavailable"})
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "profile not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "profile": profileJSON(p)})
}

// handleAPIProfilesUpdate edits one of the viewer's own profiles: its name and
// the kids flag. The store WHERE clause is owner-scoped, and a real change is
// written to the audit log with the Clerk user as actor.
func (s *Server) handleAPIProfilesUpdate(w http.ResponseWriter, r *http.Request) {
	pv := s.viewer(r)
	if !pv.SignedIn() {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "sign in first"})
		return
	}
	var body struct {
		ID     int64  `json:"id"`
		Name   string `json:"name"`
		IsKids *bool  `json:"is_kids"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil || body.ID <= 0 {
		writeJSONError(w, ErrBadInput)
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
	name := CleanText(body.Name, 20)
	if name == "" {
		name = before.Name
	}
	kids := before.IsKids
	if body.IsKids != nil {
		kids = *body.IsKids
	}
	after, ok, err := s.st.UpdateProfile(pv.UserID, body.ID, name, kids)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not update profile"})
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "profile not found"})
		return
	}
	if before.Name != after.Name || before.IsKids != after.IsKids {
		oldV := fmt.Sprintf("%s/kids=%t", before.Name, before.IsKids)
		newV := fmt.Sprintf("%s/kids=%t", after.Name, after.IsKids)
		if err := s.st.LogAdminAction(pv.ClerkID, "profile.update", strconv.FormatInt(after.ID, 10), oldV, newV, adminClientIP(r)); err != nil {
			log.Printf("profile update audit %d: %v", after.ID, err)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "profile": profileJSON(after)})
}

// profileRemembered reports whether the request carries a cookie naming one of
// the viewer's own profiles: the picker's choice survived a sign-in.
func (s *Server) profileRemembered(r *http.Request, pv Viewer) bool {
	if !pv.SignedIn() {
		return false
	}
	c, err := r.Cookie(profileCookieName)
	if err != nil {
		return false
	}
	pid, perr := strconv.ParseInt(strings.TrimSpace(c.Value), 10, 64)
	if perr != nil || pid <= 0 {
		return false
	}
	_, ok, err := s.st.ProfileForUser(pv.UserID, pid)
	return err == nil && ok
}

// profileGate sends a signed-in visitor with no remembered profile to the
// picker; anonymous and remembered visitors pass straight through.
func (s *Server) profileGate(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if pv := s.viewer(r); pv.SignedIn() && !s.profileRemembered(r, pv) {
			http.Redirect(w, r, "/profiles", http.StatusFound)
			return
		}
		next(w, r)
	}
}

func (s *Server) handleAPIProfilesCreate(w http.ResponseWriter, r *http.Request) {
	pv := s.viewer(r)
	if !pv.SignedIn() {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "sign in first"})
		return
	}
	var body struct {
		Name   string `json:"name"`
		IsKids bool   `json:"is_kids"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
		writeJSONError(w, ErrBadInput)
		return
	}
	name := CleanText(body.Name, 20)
	if name == "" {
		writeJSONError(w, ErrBadInput)
		return
	}
	// The cap is enforced inside the insert, so two parallel requests cannot both pass a
	// count check and end up with seven profiles.
	p, ok, err := s.st.CreateProfileWithKidsIfUnderCap(pv.UserID, name, body.IsKids, maxProfilesPerUser)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create profile"})
		return
	}
	if !ok {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "profile limit reached"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"profile": profileJSON(p)})
}
