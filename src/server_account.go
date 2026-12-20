package main

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
)

// TokLib account surface: Clerk sign-in, the Netflix-style profile picker and its API.
// The Clerk secret key is never read here; only the public publishable key reaches the page.

const maxProfilesPerUser = 6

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
	MaxProfiles    int
	PublishableKey string
	FrontendAPI    string
	ClerkScript    string
}

func clerkConfigured() bool {
	return strings.TrimSpace(os.Getenv("CLERK_PUBLISHABLE_KEY")) != "" && clerkFrontendAPI() != ""
}

// handleAPISession is the public account state the hub header needs: whether Clerk is
// configured and whether this visitor is signed in. It never carries a secret.
func (s *Server) handleAPISession(w http.ResponseWriter, r *http.Request) {
	pv := s.viewer(r)
	out := map[string]any{"clerk_enabled": clerkConfigured(), "signed_in": pv.SignedIn()}
	if pv.SignedIn() {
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
	profs, err := s.st.ProfilesForUser(pv.UserID)
	if err != nil {
		log.Printf("profiles: %v", err)
		http.Error(w, "could not load profiles", http.StatusInternalServerError)
		return
	}
	v := ProfilesView{Title: "Who is watching?", Profiles: profs, MaxProfiles: maxProfilesPerUser}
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

func (s *Server) handleAPIProfilesCreate(w http.ResponseWriter, r *http.Request) {
	pv := s.viewer(r)
	if !pv.SignedIn() {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "sign in first"})
		return
	}
	var body struct {
		Name string `json:"name"`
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
	p, ok, err := s.st.CreateProfileIfUnderCap(pv.UserID, name, maxProfilesPerUser)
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
