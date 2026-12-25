package main

// routesV1 is the versioned surface for native apps. It registers the same
// handlers as the web API, so resolveViewer, profileGate, adminOnly and the
// global cross-site guard apply exactly as they do on /api: there is no
// parallel auth code and no permissive CORS (P1-P5). /api stays for the
// shipped web client until it is moved.
func (s *Server) routesV1() {
	f := s.mux.HandleFunc
	// Public catalogue and session.
	f("GET /api/v1/home", s.handleHomeJSON)
	f("GET /api/v1/catalog", s.handleCatalogAPI)
	f("GET /api/v1/catalog/search", s.handleCatalogSearchAPI)
	f("GET /api/v1/config", s.handleAPIConfig)
	f("GET /api/v1/session", s.handleAPISession)
	f("POST /api/v1/auth/session", s.handleAuthSession)
	f("POST /api/v1/auth/signout", s.handleAuthSignout)
	// Profiles.
	f("GET /api/v1/profile/stats", s.handleAPIProfileStats)
	f("GET /api/v1/profiles", s.handleAPIProfilesList)
	f("POST /api/v1/profiles", s.handleAPIProfilesCreate)
	f("POST /api/v1/profiles/select", s.handleAPIProfilesSelect)
	f("POST /api/v1/profiles/rename", s.handleAPIProfilesRename)
	f("GET /api/v1/onboarding/genres", s.handleAPIOnboardingGenres)
	f("POST /api/v1/onboarding/genres", s.handleAPIOnboardingGenres)
	// Playback and library.
	f("GET /api/v1/video/{id}", s.handleAPIVideo)
	f("GET /api/v1/episodes/{id}", s.handleAPIEpisodes)
	f("GET /api/v1/prefetch/{id}", s.handleAPIPrefetch)
	f("GET /api/v1/library", s.handleAPILibrary)
	f("POST /api/v1/progress", s.handlePostProgress)
	f("POST /api/v1/bookmark", s.handlePostBookmark)
	// Reviews.
	f("GET /api/v1/dramas/{id}/reviews", s.handleReviewsList)
	f("GET /api/v1/dramas/{id}/review", s.handleMyReview)
	f("POST /api/v1/dramas/{id}/review", s.handleReviewSave)
	f("DELETE /api/v1/dramas/{id}/review", s.handleReviewDelete)
	// Social.
	f("POST /api/v1/like", s.handlePostLike)
	f("GET /api/v1/likes", s.handleGetLikes)
	f("GET /api/v1/lists", s.handleGetLists)
	f("POST /api/v1/lists", s.handlePostList)
	f("POST /api/v1/lists/{id}", s.handlePostListUpdate)
	f("DELETE /api/v1/lists/{id}", s.handleDeleteList)
	f("GET /api/v1/lists/{id}", s.handleGetListItems)
	f("POST /api/v1/lists/{id}/items", s.handlePostListItem)
	f("DELETE /api/v1/lists/{id}/items/{drama}", s.handleDeleteListItem)
	f("GET /api/v1/history", s.handleGetHistory)
}
