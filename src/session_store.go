package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"
)

// Server-side sign-in sessions.
//
// The browser cookie carries a random token; the database keeps only its SHA-256 hash,
// so a copy of the SQLite file cannot be replayed as a cookie. A session is revocable
// (signout sets revoked_at) and always expires, so the app pages stay signed in without
// needing Clerk JS to refresh the short-lived Clerk JWT on every page.

// Session is one unexpired, unrevoked sign-in row.
type Session struct {
	ID        int64
	UserID    int64
	ProfileID int64
	ExpiresAt int64
}

// hashSessionToken maps a cookie token to the stored lookup value.
func hashSessionToken(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:])
}

// CreateSession stores one hashed token and drops expired rows on the way. The cleanup
// rides the expiry index, so it stays cheap.
func (s *Store) CreateSession(userID, profileID int64, tokenHash string, expiresAt int64, ua, ip string) error {
	now := time.Now().Unix()
	_, _ = s.db.Exec(`DELETE FROM sessions WHERE expires_at < ?`, now)
	_, err := s.db.Exec(`INSERT INTO sessions(token_hash,user_id,profile_id,created_at,expires_at,user_agent,ip) VALUES(?,?,?,?,?,?,?)`,
		tokenHash, userID, profileID, now, expiresAt, truncateStr(ua, 200), truncateStr(ip, 64))
	return err
}

// SessionByTokenHash returns the live session for a token hash: not revoked, not expired.
func (s *Store) SessionByTokenHash(tokenHash string) (Session, bool, error) {
	var ss Session
	err := s.reader().QueryRow(`SELECT id,user_id,profile_id,expires_at FROM sessions WHERE token_hash=? AND revoked_at=0 AND expires_at>?`,
		tokenHash, time.Now().Unix()).Scan(&ss.ID, &ss.UserID, &ss.ProfileID, &ss.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return ss, false, nil
	}
	if err != nil {
		return ss, false, err
	}
	return ss, true, nil
}

// RevokeSession invalidates one token now; a second signout of the same token is a no-op.
func (s *Store) RevokeSession(tokenHash string) error {
	_, err := s.db.Exec(`UPDATE sessions SET revoked_at=? WHERE token_hash=? AND revoked_at=0`, time.Now().Unix(), tokenHash)
	return err
}

// UserByID re-reads the user a session belongs to, so a deleted or re-roled account is
// never trusted from stale cookie state.
func (s *Store) UserByID(id int64) (User, error) {
	var u User
	err := s.reader().QueryRow(`SELECT id,clerk_id,role,created_at FROM users WHERE id=?`, id).Scan(&u.ID, &u.ClerkID, &u.Role, &u.CreatedAt)
	return u, err
}

func truncateStr(v string, n int) string {
	if len(v) <= n {
		return v
	}
	return v[:n]
}
