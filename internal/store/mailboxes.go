package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Mailbox is an email address with its own message store.
type Mailbox struct {
	ID          int64
	OwnerID     int64 // 0 for the catch-all store
	OwnerName   string
	Address     string
	DisplayName string
	CreatedAt   time.Time
	Messages    int64
	Unread      int64 // unread messages in INBOX
	Size        int64 // bytes of all messages
}

// AppPassword is a generated password for SMTP, IMAP or both. The password
// itself is not stored.
type AppPassword struct {
	ID        int64
	MailboxID int64
	Label     string
	AllowSMTP bool
	AllowIMAP bool
	CreatedAt time.Time
	LastUsed  time.Time // zero if never used
}

// Folder is an IMAP folder inside a mailbox.
type Folder struct {
	Name       string
	SpecialUse string // the IMAP attribute, such as \Sent
}

const mailboxQuery = `
	SELECT m.id, coalesce(m.owner_id, 0), coalesce(u.name, ''), m.address, m.display_name, m.created_at,
	       count(msg.id), count(CASE WHEN f.name = 'INBOX' AND msg.seen = 0 THEN 1 END), coalesce(sum(msg.size), 0)
	FROM mailboxes m
	LEFT JOIN users u ON u.id = m.owner_id
	LEFT JOIN folders f ON f.mailbox_id = m.id
	LEFT JOIN messages msg ON msg.folder_id = f.id `

func scanMailbox(row scanner) (*Mailbox, error) {
	var m Mailbox
	var created int64
	err := row.Scan(&m.ID, &m.OwnerID, &m.OwnerName, &m.Address, &m.DisplayName, &created, &m.Messages, &m.Unread, &m.Size)
	if err != nil {
		return nil, translate(err)
	}
	m.CreatedAt = time.Unix(created, 0)
	return &m, nil
}

// CreateMailbox adds a mailbox with its first folders.
func (s *Store) CreateMailbox(ctx context.Context, ownerID int64, address, displayName string, folders []Folder) (*Mailbox, error) {
	var id int64
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx,
			`INSERT INTO mailboxes (owner_id, address, display_name, created_at) VALUES (?, ?, ?, ?) RETURNING id`,
			ownerID, address, displayName, time.Now().Unix()).Scan(&id)
		if err != nil {
			return translate(err)
		}
		for _, f := range folders {
			if err := insertFolder(ctx, tx, id, f); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.MailboxByID(ctx, id)
}

func insertFolder(ctx context.Context, tx *sql.Tx, mailboxID int64, f Folder) error {
	var validity int64
	err := tx.QueryRowContext(ctx, `UPDATE uid_validity SET last = max(last + 1, unixepoch()) RETURNING last`).Scan(&validity)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO folders (mailbox_id, name, special_use, uid_validity) VALUES (?, ?, ?, ?)`,
		mailboxID, f.Name, f.SpecialUse, validity)
	return translate(err)
}

// MailboxByID returns one mailbox.
func (s *Store) MailboxByID(ctx context.Context, id int64) (*Mailbox, error) {
	return scanMailbox(s.db.QueryRowContext(ctx, mailboxQuery+`WHERE m.id = ? GROUP BY m.id`, id))
}

// MailboxesByOwner returns the mailboxes of one user.
func (s *Store) MailboxesByOwner(ctx context.Context, ownerID int64) ([]*Mailbox, error) {
	return s.mailboxes(ctx, `WHERE m.owner_id = ? GROUP BY m.id ORDER BY m.address`, ownerID)
}

// Mailboxes returns all mailboxes except the catch-all store.
func (s *Store) Mailboxes(ctx context.Context) ([]*Mailbox, error) {
	return s.mailboxes(ctx, `WHERE m.owner_id IS NOT NULL GROUP BY m.id ORDER BY m.address`)
}

func (s *Store) mailboxes(ctx context.Context, where string, args ...any) ([]*Mailbox, error) {
	return queryAll(ctx, s.db, scanMailbox, mailboxQuery+where, args...)
}

// RenameMailbox changes the display name.
func (s *Store) RenameMailbox(ctx context.Context, id int64, displayName string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE mailboxes SET display_name = ? WHERE id = ?`, displayName, id)
	return requireRow(res, err)
}

// DeleteMailbox removes a mailbox with its messages and app passwords. The
// catch-all store cannot be deleted.
func (s *Store) DeleteMailbox(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM mailboxes WHERE id = ? AND owner_id IS NOT NULL`, id)
	return requireRow(res, err)
}

// CreateAppPassword stores the hash of a new app password.
func (s *Store) CreateAppPassword(ctx context.Context, mailboxID int64, label string, hash []byte, smtp, imap bool) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO app_passwords (mailbox_id, label, secret_hash, allow_smtp, allow_imap, created_at)
		VALUES (?, ?, ?, ?, ?, ?)`, mailboxID, label, hash, smtp, imap, time.Now().Unix())
	return translate(err)
}

// AppPasswords returns the app passwords of a mailbox, newest first.
func (s *Store) AppPasswords(ctx context.Context, mailboxID int64) ([]*AppPassword, error) {
	return queryAll(ctx, s.db, scanAppPassword, `
		SELECT id, mailbox_id, label, allow_smtp, allow_imap, created_at, coalesce(last_used_at, 0)
		FROM app_passwords WHERE mailbox_id = ? ORDER BY id DESC`, mailboxID)
}

func scanAppPassword(row scanner) (*AppPassword, error) {
	var p AppPassword
	var created, used int64
	if err := row.Scan(&p.ID, &p.MailboxID, &p.Label, &p.AllowSMTP, &p.AllowIMAP, &created, &used); err != nil {
		return nil, translate(err)
	}
	p.CreatedAt = time.Unix(created, 0)
	if used != 0 {
		p.LastUsed = time.Unix(used, 0)
	}
	return &p, nil
}

// DeleteAppPassword removes an app password of the given mailbox.
func (s *Store) DeleteAppPassword(ctx context.Context, mailboxID, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM app_passwords WHERE id = ? AND mailbox_id = ?`, id, mailboxID)
	return requireRow(res, err)
}

// UseAppPassword finds the mailbox for a login and records the time of use. It
// returns ErrNotFound if the address, password or scope does not match, or if
// the owner is disabled.
func (s *Store) UseAppPassword(ctx context.Context, address string, hash []byte, smtp, imap bool) (*Mailbox, error) {
	var mailboxID int64
	err := s.db.QueryRowContext(ctx, `
		UPDATE app_passwords SET last_used_at = unixepoch()
		WHERE secret_hash = ? AND (allow_smtp OR NOT ?) AND (allow_imap OR NOT ?)
		  AND mailbox_id = (SELECT m.id FROM mailboxes m JOIN users u ON u.id = m.owner_id
		                    WHERE m.address = ? AND NOT u.disabled)
		RETURNING mailbox_id`, hash, smtp, imap, address).Scan(&mailboxID)
	if err != nil {
		return nil, translate(err)
	}
	return s.MailboxByID(ctx, mailboxID)
}

func queryAll[T any](ctx context.Context, db *sql.DB, scan func(scanner) (T, error), query string, args ...any) (all []T, err error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return nil, err
		}
		all = append(all, item)
	}
	return all, rows.Err()
}
