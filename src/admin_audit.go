package main

import (
	"log"
	"net/http"
	"time"
)

// auditAdmin records one admin mutation. The change already happened, so a
// failed audit write is logged, never turned into a failed request.
func (s *Server) auditAdmin(r *http.Request, action, target, oldValue, newValue string) {
	if err := s.st.LogAdminAction(s.adminActor(r), action, target, oldValue, newValue, adminClientIP(r)); err != nil {
		log.Printf("admin audit %s %s: %v", action, target, err)
	}
}

// When renders the row timestamp for the admin page.
func (e AdminAuditEntry) When() string {
	return time.Unix(e.CreatedAt, 0).UTC().Format("2006-01-02 15:04")
}

// MaskedActor keeps the audit identity recognisable without printing it in full.
func (e AdminAuditEntry) MaskedActor() string {
	if len(e.Actor) <= 12 {
		return e.Actor
	}
	return e.Actor[:8] + "…" + e.Actor[len(e.Actor)-4:]
}

// AdminAuditEntry is one durable who-changed-what row. Rows are append-only:
// the migration installs triggers that refuse UPDATE and DELETE.
type AdminAuditEntry struct {
	ID        int64
	Actor     string
	Action    string
	Target    string
	OldValue  string
	NewValue  string
	IP        string
	CreatedAt int64
}

// LogAdminAction records one admin mutation. Callers pass the resolved actor
// (never a token or cookie), the action, the target, and the before/after values.
func (s *Store) LogAdminAction(actor, action, target, oldValue, newValue, ip string) error {
	_, err := s.db.Exec(`INSERT INTO admin_audit(actor,action,target,old_value,new_value,ip,created_at) VALUES(?,?,?,?,?,?,?)`,
		actor, action, target, oldValue, newValue, ip, time.Now().Unix())
	return err
}

// AdminAuditRecent returns the newest audit rows for the admin page.
func (s *Store) AdminAuditRecent(limit int) ([]AdminAuditEntry, error) {
	if limit <= 0 || limit > 200 {
		limit = 25
	}
	rows, err := s.reader().Query(`SELECT id,actor,action,target,old_value,new_value,ip,created_at FROM admin_audit ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AdminAuditEntry
	for rows.Next() {
		var e AdminAuditEntry
		if err := rows.Scan(&e.ID, &e.Actor, &e.Action, &e.Target, &e.OldValue, &e.NewValue, &e.IP, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// SetUserRole stores the server-side role. Only "admin" and "user" are valid.
func (s *Store) SetUserRole(userID int64, role string) error {
	if role != "admin" && role != "user" {
		return errInvalidRole
	}
	_, err := s.db.Exec(`UPDATE users SET role=? WHERE id=?`, role, userID)
	return err
}

// CountAdmins counts accounts holding the admin role in the database.
func (s *Store) CountAdmins() (int, error) {
	var n int
	err := s.reader().QueryRow(`SELECT COUNT(*) FROM users WHERE role='admin'`).Scan(&n)
	return n, err
}

// RevokeSessionsForUser revokes every live session of one account, so a role
// change or a sign-out-everywhere takes effect on the next request.
func (s *Store) RevokeSessionsForUser(userID int64) (int64, error) {
	res, err := s.db.Exec(`UPDATE sessions SET revoked_at=? WHERE user_id=? AND revoked_at=0`, time.Now().Unix(), userID)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}
