package main

import (
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Phase 4 support: a contact form turns into a ticket with a message thread.
// The admin inbox lists, filters, replies and changes status or assignee. No
// secret ever enters these tables: the form has no password field at all.

const (
	maxTicketName     = 80
	maxTicketEmail    = 160
	maxTicketOrder    = 40
	maxTicketSubject  = 120
	maxTicketMessage  = 4000
	maxTicketReply    = 4000
	maxTicketAssignee = 80
)

var (
	reTicketEmail    = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)
	ticketStatuses   = []string{"open", "pending", "resolved", "closed"}
	ticketPriorities = []string{"low", "medium", "high", "urgent"}
)

func validTicketStatus(s string) bool {
	for _, v := range ticketStatuses {
		if s == v {
			return true
		}
	}
	return false
}

func validTicketPriority(s string) bool {
	for _, v := range ticketPriorities {
		if s == v {
			return true
		}
	}
	return false
}

// SupportTicket is one contact request. Message is the first message, kept on
// the ticket row for list views; the full thread lives in support_messages.
type SupportTicket struct {
	ID          int64
	ProfileID   int64
	UserID      int64
	Name        string
	Email       string
	OrderNumber string
	Subject     string
	Message     string
	Status      string
	Priority    string
	Assignee    string
	CreatedAt   int64
	UpdatedAt   int64
	ReplyCount  int
}

// Code is the human ticket number shown to the user and in the admin inbox.
func (t SupportTicket) Code() string { return fmt.Sprintf("TL-%04d", t.ID) }

func (t SupportTicket) When() string {
	return time.Unix(t.UpdatedAt, 0).UTC().Format("2006-01-02 15:04")
}

func (t SupportTicket) StatusLabel() string {
	if t.Status == "" {
		return ""
	}
	return strings.ToUpper(t.Status[:1]) + t.Status[1:]
}

// SupportMessage is one entry in a ticket thread. Internal notes are for
// admins only and are never shown to the customer.
type SupportMessage struct {
	ID         int64
	TicketID   int64
	AuthorKind string
	Author     string
	Body       string
	Internal   bool
	CreatedAt  int64
}

func (m SupportMessage) When() string {
	return time.Unix(m.CreatedAt, 0).UTC().Format("2006-01-02 15:04")
}

// FromAdmin reports whether the message was written by a staff member.
func (m SupportMessage) FromAdmin() bool { return m.AuthorKind == "admin" }

// CreateSupportTicket stores a validated contact request and its first
// message in one transaction. Status starts open, priority medium.
func (s *Store) CreateSupportTicket(t SupportTicket, body string) (SupportTicket, error) {
	t.Name = CleanText(t.Name, maxTicketName)
	t.Email = CleanText(t.Email, maxTicketEmail)
	t.OrderNumber = CleanText(t.OrderNumber, maxTicketOrder)
	t.Subject = CleanText(t.Subject, maxTicketSubject)
	body = CleanText(body, maxTicketMessage)
	if body == "" {
		return SupportTicket{}, errors.New("a support message is required")
	}
	if t.Email != "" && !reTicketEmail.MatchString(t.Email) {
		return SupportTicket{}, errors.New("that email address is not valid")
	}
	if t.Subject == "" {
		first := body
		if i := strings.IndexByte(first, '\n'); i >= 0 {
			first = first[:i]
		}
		t.Subject = CleanText(first, maxTicketSubject)
	}
	if t.Status == "" || !validTicketStatus(t.Status) {
		t.Status = "open"
	}
	if t.Priority == "" || !validTicketPriority(t.Priority) {
		t.Priority = "medium"
	}
	now := time.Now().Unix()
	tx, err := s.db.Begin()
	if err != nil {
		return SupportTicket{}, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.Exec(`INSERT INTO support_tickets(profile_id,user_id,name,email,order_number,subject,message,status,priority,assignee,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,'',?,?)`,
		t.ProfileID, t.UserID, t.Name, t.Email, t.OrderNumber, t.Subject, body, t.Status, t.Priority, now, now)
	if err != nil {
		return SupportTicket{}, err
	}
	t.ID, _ = res.LastInsertId()
	t.Message, t.CreatedAt, t.UpdatedAt = body, now, now
	if _, err := tx.Exec(`INSERT INTO support_messages(ticket_id,author_kind,author,body,internal,created_at) VALUES(?,?,?,?,0,?)`,
		t.ID, "user", t.Name, body, now); err != nil {
		return SupportTicket{}, err
	}
	if err := tx.Commit(); err != nil {
		return SupportTicket{}, err
	}
	return t, nil
}

func scanSupportTicket(row interface{ Scan(...any) error }) (SupportTicket, error) {
	var t SupportTicket
	err := row.Scan(&t.ID, &t.ProfileID, &t.UserID, &t.Name, &t.Email, &t.OrderNumber, &t.Subject, &t.Message,
		&t.Status, &t.Priority, &t.Assignee, &t.CreatedAt, &t.UpdatedAt)
	return t, err
}

const supportTicketColumns = `id,profile_id,user_id,name,email,order_number,subject,message,status,priority,assignee,created_at,updated_at`

// SupportTickets pages the inbox for one status (empty = all), optionally
// filtered by a search over the code, name, email and subject.
func (s *Store) SupportTickets(status, search string, limit, offset int) ([]SupportTicket, int64, error) {
	if status != "" && !validTicketStatus(status) {
		status = ""
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	where := []string{"1=1"}
	args := []any{}
	if status != "" {
		where = append(where, "status=?")
		args = append(args, status)
	}
	if q := strings.TrimSpace(search); q != "" {
		pat := likePattern(q)
		where = append(where, `(name LIKE ? ESCAPE '\' OR email LIKE ? ESCAPE '\' OR subject LIKE ? ESCAPE '\' OR ('TL-'||printf('%04d',id)) LIKE ? ESCAPE '\')`)
		args = append(args, pat, pat, pat, pat)
	}
	cond := strings.Join(where, " AND ")
	var total int64
	if err := s.reader().QueryRow(`SELECT COUNT(*) FROM support_tickets WHERE `+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.reader().Query(`SELECT `+supportTicketColumns+` FROM support_tickets WHERE `+cond+` ORDER BY updated_at DESC, id DESC LIMIT ? OFFSET ?`,
		append(args, limit, offset)...)
	if err != nil {
		return nil, total, err
	}
	defer rows.Close()
	out := []SupportTicket{}
	for rows.Next() {
		t, err := scanSupportTicket(rows)
		if err != nil {
			return out, total, err
		}
		out = append(out, t)
	}
	return out, total, rows.Err()
}

func (s *Store) SupportTicketByID(id int64) (SupportTicket, bool, error) {
	t, err := scanSupportTicket(s.reader().QueryRow(`SELECT `+supportTicketColumns+` FROM support_tickets WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return t, false, nil
	}
	return t, err == nil, err
}

// SupportMessages returns a ticket's thread oldest first. includeInternal is
// false for any customer-facing render.
func (s *Store) SupportMessages(ticketID int64, includeInternal bool) ([]SupportMessage, error) {
	q := `SELECT id,ticket_id,author_kind,author,body,internal,created_at FROM support_messages WHERE ticket_id=?`
	if !includeInternal {
		q += ` AND internal=0`
	}
	q += ` ORDER BY id`
	rows, err := s.reader().Query(q, ticketID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SupportMessage{}
	for rows.Next() {
		var m SupportMessage
		var internal int
		if err := rows.Scan(&m.ID, &m.TicketID, &m.AuthorKind, &m.Author, &m.Body, &internal, &m.CreatedAt); err != nil {
			return nil, err
		}
		m.Internal = internal != 0
		out = append(out, m)
	}
	return out, rows.Err()
}

// AddSupportReply appends an admin or system message and optionally moves the
// ticket status. Assignee and priority stay as they are unless passed.
func (s *Store) AddSupportReply(ticketID int64, authorKind, author, body string, internal bool, newStatus, assignee string) (bool, error) {
	body = CleanText(body, maxTicketReply)
	if body == "" {
		return false, errors.New("a reply is required")
	}
	if authorKind != "admin" && authorKind != "system" && authorKind != "user" {
		authorKind = "admin"
	}
	if newStatus != "" && !validTicketStatus(newStatus) {
		return false, errors.New("invalid ticket status")
	}
	now := time.Now().Unix()
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.Exec(`INSERT INTO support_messages(ticket_id,author_kind,author,body,internal,created_at) VALUES(?,?,?,?,?,?)`,
		ticketID, authorKind, CleanText(author, 120), body, boolInt(internal), now)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, ErrNotFound
	}
	if _, err := tx.Exec(`UPDATE support_tickets SET updated_at=? WHERE id=?`, now, ticketID); err != nil {
		return false, err
	}
	if newStatus != "" {
		if _, err := tx.Exec(`UPDATE support_tickets SET status=? WHERE id=?`, newStatus, ticketID); err != nil {
			return false, err
		}
	}
	if assignee != "" {
		if _, err := tx.Exec(`UPDATE support_tickets SET assignee=? WHERE id=?`, CleanText(assignee, maxTicketAssignee), ticketID); err != nil {
			return false, err
		}
	}
	return true, tx.Commit()
}

// UpdateSupportTicket changes status, priority and assignee together. Empty
// values mean "keep what is there", read back in the same transaction.
func (s *Store) UpdateSupportTicket(id int64, status, priority, assignee string) (SupportTicket, bool, error) {
	cur, ok, err := s.SupportTicketByID(id)
	if err != nil || !ok {
		return cur, false, err
	}
	if status == "" {
		status = cur.Status
	}
	if priority == "" {
		priority = cur.Priority
	}
	if !validTicketStatus(status) || !validTicketPriority(priority) {
		return cur, false, errors.New("invalid ticket status or priority")
	}
	assignee = CleanText(assignee, maxTicketAssignee)
	_, err = s.db.Exec(`UPDATE support_tickets SET status=?,priority=?,assignee=?,updated_at=? WHERE id=?`,
		status, priority, assignee, time.Now().Unix(), id)
	if err != nil {
		return cur, false, err
	}
	got, ok, err := s.SupportTicketByID(id)
	return got, ok, err
}

// SupportTicketCounts returns the number of tickets per status.
func (s *Store) SupportTicketCounts() (map[string]int64, error) {
	rows, err := s.reader().Query(`SELECT status,COUNT(*) FROM support_tickets GROUP BY status`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var status string
		var n int64
		if err := rows.Scan(&status, &n); err != nil {
			return nil, err
		}
		out[status] = n
	}
	return out, rows.Err()
}
