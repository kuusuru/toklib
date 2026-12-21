package main

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// P3.4: one rating/short review per profile per drama. A new or edited review
// goes back to pending until an admin approves it; only approved reviews are
// public, so the average and the public list never count a pending edit.

const (
	maxReviewBodyLen     = 500
	reviewStatusPending  = "pending"
	reviewStatusApproved = "approved"
	reviewStatusRejected = "rejected"
)

type Review struct {
	ID          int64  `json:"id"`
	ProfileID   int64  `json:"profile_id"`
	DramaID     string `json:"drama_id"`
	Rating      int    `json:"rating"`
	Body        string `json:"body"`
	Status      string `json:"status"`
	ModeratedBy string `json:"moderated_by,omitempty"`
	CreatedAt   int64  `json:"created_at"`
	UpdatedAt   int64  `json:"updated_at"`
	// ProfileName is filled on public/admin reads from the profiles join; never
	// a Clerk id or any secret.
	ProfileName string `json:"profile_name,omitempty"`
}

// ReviewUpsert creates or replaces a profile's review for one drama and always
// resets it to pending. Rating must be 1-5; body is capped at 500 runes.
func (s *Store) ReviewUpsert(profileID int64, dramaID string, rating int, body string) (Review, error) {
	if profileID <= 0 {
		return Review{}, errors.New("review needs a profile")
	}
	if _, ok := CanonicalVideoID(dramaID); !ok {
		return Review{}, errors.New("review needs a drama id")
	}
	if rating < 1 || rating > 5 {
		return Review{}, errors.New("rating must be between 1 and 5")
	}
	body = scrubTranslationText(body, maxReviewBodyLen)
	now := time.Now().Unix()
	_, err := s.db.Exec(`INSERT INTO reviews(profile_id,drama_id,rating,body,status,moderated_by,created_at,updated_at)
		VALUES(?,?,?,?,?, '', ?, ?)
		ON CONFLICT(profile_id,drama_id) DO UPDATE SET rating=excluded.rating, body=excluded.body,
		status='pending', moderated_by='', updated_at=excluded.updated_at`,
		profileID, dramaID, rating, body, reviewStatusPending, now, now)
	if err != nil {
		return Review{}, err
	}
	got, _, err := s.ReviewGet(profileID, dramaID)
	return got, err
}

// ReviewGet returns a profile's own review, whatever its moderation status.
func (s *Store) ReviewGet(profileID int64, dramaID string) (Review, bool, error) {
	var r Review
	err := s.reader().QueryRow(`SELECT id,profile_id,drama_id,rating,body,status,moderated_by,created_at,updated_at
		FROM reviews WHERE profile_id=? AND drama_id=?`, profileID, dramaID).
		Scan(&r.ID, &r.ProfileID, &r.DramaID, &r.Rating, &r.Body, &r.Status, &r.ModeratedBy, &r.CreatedAt, &r.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return r, false, nil
	}
	return r, err == nil, err
}

func (s *Store) ReviewDelete(profileID int64, dramaID string) (bool, error) {
	res, err := s.db.Exec(`DELETE FROM reviews WHERE profile_id=? AND drama_id=?`, profileID, dramaID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// ReviewSummary is the public aggregate over approved reviews only.
type ReviewSummary struct {
	Average float64 `json:"average"`
	Count   int64   `json:"count"`
}

func (s *Store) ReviewSummary(dramaID string) (ReviewSummary, error) {
	var sum ReviewSummary
	err := s.reader().QueryRow(`SELECT COALESCE(AVG(rating),0), COUNT(*) FROM reviews WHERE drama_id=? AND status=?`,
		dramaID, reviewStatusApproved).Scan(&sum.Average, &sum.Count)
	// Round to one decimal place for display; JSON callers get the same value.
	if sum.Average > 0 {
		sum.Average = float64(int(sum.Average*10+0.5)) / 10
	}
	return sum, err
}

// ReviewsApproved pages approved reviews for one drama, newest first.
func (s *Store) ReviewsApproved(dramaID string, limit, offset int) ([]Review, int64, error) {
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	var total int64
	if err := s.reader().QueryRow(`SELECT COUNT(*) FROM reviews WHERE drama_id=? AND status=?`, dramaID, reviewStatusApproved).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.reader().Query(`SELECT r.id,r.drama_id,r.rating,r.body,r.created_at,r.updated_at,
		COALESCE(p.name,'') FROM reviews r LEFT JOIN profiles p ON p.id=r.profile_id
		WHERE r.drama_id=? AND r.status=? ORDER BY r.updated_at DESC LIMIT ? OFFSET ?`,
		dramaID, reviewStatusApproved, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Review{}
	for rows.Next() {
		var r Review
		if err := rows.Scan(&r.ID, &r.DramaID, &r.Rating, &r.Body, &r.CreatedAt, &r.UpdatedAt, &r.ProfileName); err != nil {
			return nil, 0, err
		}
		out = append(out, r)
	}
	return out, total, rows.Err()
}

// ReviewAdminList pages the moderation queue for one status (any status when
// status is empty), newest first.
func (s *Store) ReviewAdminList(status string, limit, offset int) ([]Review, int64, error) {
	if status != reviewStatusPending && status != reviewStatusApproved && status != reviewStatusRejected {
		status = ""
	}
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	var total int64
	var err error
	if status == "" {
		err = s.reader().QueryRow(`SELECT COUNT(*) FROM reviews`).Scan(&total)
	} else {
		err = s.reader().QueryRow(`SELECT COUNT(*) FROM reviews WHERE status=?`, status).Scan(&total)
	}
	if err != nil {
		return nil, 0, err
	}
	var rows *sql.Rows
	if status == "" {
		rows, err = s.reader().Query(`SELECT r.id,r.profile_id,r.drama_id,r.rating,r.body,r.status,r.moderated_by,r.created_at,r.updated_at,
			COALESCE(p.name,'') FROM reviews r LEFT JOIN profiles p ON p.id=r.profile_id
			ORDER BY r.updated_at DESC LIMIT ? OFFSET ?`, limit, offset)
	} else {
		rows, err = s.reader().Query(`SELECT r.id,r.profile_id,r.drama_id,r.rating,r.body,r.status,r.moderated_by,r.created_at,r.updated_at,
			COALESCE(p.name,'') FROM reviews r LEFT JOIN profiles p ON p.id=r.profile_id
			WHERE r.status=? ORDER BY r.updated_at DESC LIMIT ? OFFSET ?`, status, limit, offset)
	}
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Review{}
	for rows.Next() {
		var r Review
		if err := rows.Scan(&r.ID, &r.ProfileID, &r.DramaID, &r.Rating, &r.Body, &r.Status, &r.ModeratedBy, &r.CreatedAt, &r.UpdatedAt, &r.ProfileName); err != nil {
			return nil, 0, err
		}
		out = append(out, r)
	}
	return out, total, rows.Err()
}

// ReviewSetStatus approves or rejects one review, recording who moderated it.
func (s *Store) ReviewSetStatus(id int64, status, moderatedBy string) (bool, error) {
	if status != reviewStatusApproved && status != reviewStatusRejected {
		return false, fmt.Errorf("status must be %s or %s", reviewStatusApproved, reviewStatusRejected)
	}
	res, err := s.db.Exec(`UPDATE reviews SET status=?, moderated_by=?, updated_at=? WHERE id=?`,
		status, CleanText(moderatedBy, 80), time.Now().Unix(), id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}
