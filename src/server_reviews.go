package main

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
)

// P3.4 public and admin review handlers. Writes always go through the viewer's
// validated profile (X-Profile-Id is checked against the user); anonymous
// writes are refused. Public reads show approved reviews only.

func reviewDramaID(r *http.Request) (string, bool) {
	id, ok := CanonicalVideoID(r.PathValue("id"))
	return id, ok
}

func parsePageParam(r *http.Request, name string, def, max int) int {
	n, err := strconv.Atoi(r.URL.Query().Get(name))
	if err != nil || n < 0 {
		return def
	}
	if max > 0 && n > max {
		return max
	}
	return n
}

// setReviewNoStore marks an owner-only review response private for both the
// browser and the Cloudflare CDN. writeJSON already sets Cache-Control.
func setReviewNoStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Cloudflare-CDN-Cache-Control", "no-store")
}

// reviewPublicJSON is the public list DTO: no profile id, moderation status or
// moderator identity ever leaves the server on the public route.
func reviewPublicJSON(r Review) map[string]any {
	out := map[string]any{
		"id": r.ID, "drama_id": r.DramaID, "rating": r.Rating, "body": r.Body,
		"created_at": r.CreatedAt, "updated_at": r.UpdatedAt,
	}
	if r.ProfileName != "" {
		out["profile_name"] = r.ProfileName
	}
	return out
}

// reviewOwnerJSON is the signed-in owner's view: status is useful to them,
// moderator identity and internal profile id are not.
func reviewOwnerJSON(r Review) map[string]any {
	return map[string]any{
		"id": r.ID, "drama_id": r.DramaID, "rating": r.Rating, "body": r.Body,
		"status": r.Status, "created_at": r.CreatedAt, "updated_at": r.UpdatedAt,
	}
}

// handleReviewsList lists approved reviews for one drama, paginated, plus the
// approved-only average and count.
func (s *Server) handleReviewsList(w http.ResponseWriter, r *http.Request) {
	id, ok := reviewDramaID(r)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"average": 0, "count": 0, "reviews": []any{}, "total": 0})
		return
	}
	limit := parsePageParam(r, "limit", 20, 50)
	offset := parsePageParam(r, "offset", 0, 1000)
	summary, err := s.st.ReviewSummary(id)
	if err != nil {
		log.Printf("review summary %s: %v", id, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "reviews unavailable"})
		return
	}
	reviews, total, err := s.st.ReviewsApproved(id, limit, offset)
	if err != nil {
		log.Printf("reviews %s: %v", id, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "reviews unavailable"})
		return
	}
	out := make([]map[string]any, 0, len(reviews))
	for _, rev := range reviews {
		out = append(out, reviewPublicJSON(rev))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"average": summary.Average, "count": summary.Count,
		"reviews": out, "total": total, "limit": limit, "offset": offset,
	})
}

// handleMyReview returns the signed-in profile's own review for a drama.
func (s *Server) handleMyReview(w http.ResponseWriter, r *http.Request) {
	setReviewNoStore(w)
	profile, ok := s.viewer(r).DataProfile()
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "sign in to see your review"})
		return
	}
	id, ok := reviewDramaID(r)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"review": nil})
		return
	}
	rev, found, err := s.st.ReviewGet(profile, id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "review unavailable"})
		return
	}
	if !found {
		writeJSON(w, http.StatusOK, map[string]any{"review": nil})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"review": reviewOwnerJSON(rev)})
}

// handleReviewSave creates or edits the signed-in profile's review. Editing
// always resets it to pending, so a stale approval never shows new text.
func (s *Server) handleReviewSave(w http.ResponseWriter, r *http.Request) {
	setReviewNoStore(w)
	profile, ok := s.viewer(r).DataProfile()
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "sign in to rate this drama"})
		return
	}
	id, ok := reviewDramaID(r)
	if !ok {
		writeJSONError(w, ErrBadInput)
		return
	}
	var body struct {
		Rating int    `json:"rating"`
		Body   string `json:"body"`
		Text   string `json:"text"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&body); err != nil {
		writeJSONError(w, ErrBadInput)
		return
	}
	if body.Body == "" {
		body.Body = body.Text
	}
	rev, err := s.st.ReviewUpsert(profile, id, body.Rating, body.Body)
	if err != nil {
		if strings.Contains(err.Error(), "rating") {
			writeJSONError(w, ErrBadInput)
			return
		}
		log.Printf("review save %s: %v", id, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not save your review"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"review": reviewOwnerJSON(rev)})
}

func (s *Server) handleReviewDelete(w http.ResponseWriter, r *http.Request) {
	setReviewNoStore(w)
	profile, ok := s.viewer(r).DataProfile()
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "sign in to edit your review"})
		return
	}
	id, ok := reviewDramaID(r)
	if !ok {
		writeJSONError(w, ErrBadInput)
		return
	}
	deleted, err := s.st.ReviewDelete(profile, id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not delete your review"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": deleted})
}

// AdminReviewsView is the moderation queue under /admin/reviews.
type AdminReviewsView struct {
	Title    string
	Status   string
	Reviews  []Review
	Total    int64
	Offset   int
	Limit    int
	Notice   string
	Error    string
	SignedIn bool
}

func (s *Server) handleAdminReviewsPage(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	if status != reviewStatusPending && status != reviewStatusApproved && status != reviewStatusRejected {
		status = reviewStatusPending
	}
	const limit = 50
	offset := parsePageParam(r, "offset", 0, 1000000)
	reviews, total, err := s.st.ReviewAdminList(status, limit, offset)
	v := AdminReviewsView{Title: "Admin · Reviews", Status: status, Reviews: reviews, Total: total, Offset: offset, Limit: limit, SignedIn: s.viewer(r).SignedIn()}
	if err != nil {
		log.Printf("admin reviews %s: %v", status, err)
		v.Error = "Could not read reviews."
	}
	switch r.URL.Query().Get("done") {
	case "approved":
		v.Notice = "Review approved."
	case "rejected":
		v.Notice = "Review rejected."
	}
	switch r.URL.Query().Get("error") {
	case "update":
		v.Error = "Could not update that review."
	}
	s.render(w, "admin_reviews", v, http.StatusOK)
}

func (s *Server) handleAdminReviewModerate(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(strings.TrimSpace(r.FormValue("id")), 10, 64)
	status := r.FormValue("status")
	actor := s.adminActor(r)
	filter := r.FormValue("filter")
	if filter != reviewStatusPending && filter != reviewStatusApproved && filter != reviewStatusRejected {
		filter = reviewStatusPending
	}
	back := "/admin/reviews?status=" + filter
	offset, _ := strconv.Atoi(r.FormValue("offset"))
	if offset > 0 {
		back += "&offset=" + strconv.Itoa(offset)
	}
	ok, err := s.st.ReviewSetStatus(id, status, actor)
	if err != nil || !ok {
		http.Redirect(w, r, back+"&error=update", http.StatusSeeOther)
		return
	}
	s.auditAdmin(r, "review.moderate", strconv.FormatInt(id, 10), "", status)
	http.Redirect(w, r, back+"&done="+status, http.StatusSeeOther)
}
