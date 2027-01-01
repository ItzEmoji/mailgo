package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"
)

// Inbox is the name of the folder that receives new mail.
const Inbox = "INBOX"

// NewMessage is a message to store. The fields next to Raw are copies for
// lists and searches.
type NewMessage struct {
	Raw            []byte
	ReceivedAt     time.Time
	EnvelopeFrom   string
	Sender         string
	Recipients     string
	Subject        string
	HasAttachments bool
}

// Delivery names a mailbox and the envelope recipients that led to it.
type Delivery struct {
	MailboxID  int64
	Recipients []string
}

// CatchAllID returns the ID of the catch-all store.
func (s *Store) CatchAllID(ctx context.Context) (id int64, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT id FROM mailboxes WHERE owner_id IS NULL`).Scan(&id)
	return id, translate(err)
}

// MailboxIDByAddress finds the mailbox of an address.
func (s *Store) MailboxIDByAddress(ctx context.Context, address string) (id int64, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT id FROM mailboxes WHERE address = ? AND owner_id IS NOT NULL`, address).Scan(&id)
	return id, translate(err)
}

// Deliver stores a message in the INBOX of every given mailbox, or in none of
// them if something fails.
func (s *Store) Deliver(ctx context.Context, m NewMessage, deliveries []Delivery) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		blobID, err := insertBlob(ctx, tx, m.Raw)
		if err != nil {
			return err
		}
		for _, d := range deliveries {
			var folderID int64
			err := tx.QueryRowContext(ctx, `SELECT id FROM folders WHERE mailbox_id = ? AND name = ?`, d.MailboxID, Inbox).Scan(&folderID)
			if err != nil {
				return translate(err)
			}
			uid, err := nextUID(ctx, tx, folderID)
			if err != nil {
				return err
			}
			if err := insertMessage(ctx, tx, folderID, uid, blobID, m, d.Recipients, nil); err != nil {
				return err
			}
		}
		return nil
	})
}

func insertBlob(ctx context.Context, tx *sql.Tx, raw []byte) (id int64, err error) {
	err = tx.QueryRowContext(ctx, `INSERT INTO blobs (raw) VALUES (?) RETURNING id`, raw).Scan(&id)
	return id, err
}

func insertMessage(ctx context.Context, tx *sql.Tx, folderID int64, uid uint32, blobID int64, m NewMessage, envelopeTo, flags []string) error {
	if envelopeTo == nil {
		envelopeTo = []string{}
	}
	recipients, err := json.Marshal(envelopeTo)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO messages (folder_id, uid, blob_id, size, received_at, envelope_from, envelope_to,
		                      sender, recipients, subject, has_attachments, flags)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		folderID, uid, blobID, len(m.Raw), m.ReceivedAt.Unix(), m.EnvelopeFrom, string(recipients),
		m.Sender, m.Recipients, m.Subject, m.HasAttachments, encodeFlags(flags))
	return err
}

// MessageInfo describes a message without its content.
type MessageInfo struct {
	ID             int64
	Folder         string
	ReceivedAt     time.Time
	EnvelopeFrom   string
	EnvelopeTo     []string
	Sender         string
	Recipients     string
	Subject        string
	Size           int64
	Seen           bool
	HasAttachments bool
}

// FolderInfo is a folder with its message counts.
type FolderInfo struct {
	Name     string
	Messages int64
	Unread   int64
}

const messageColumns = `msg.id, f.name, msg.received_at, msg.envelope_from, msg.envelope_to, msg.sender,
	msg.recipients, msg.subject, msg.size, msg.seen, msg.has_attachments`

func scanMessage(row scanner) (*MessageInfo, error) { return scanMessageWith(row) }

func scanMessageWith(row scanner, extra ...any) (*MessageInfo, error) {
	var m MessageInfo
	var received int64
	var envelopeTo string
	dest := []any{&m.ID, &m.Folder, &received, &m.EnvelopeFrom, &envelopeTo, &m.Sender,
		&m.Recipients, &m.Subject, &m.Size, &m.Seen, &m.HasAttachments}
	if err := row.Scan(append(dest, extra...)...); err != nil {
		return nil, translate(err)
	}
	m.ReceivedAt = time.Unix(received, 0)
	return &m, json.Unmarshal([]byte(envelopeTo), &m.EnvelopeTo)
}

// FolderCounts returns the folders of a mailbox, in the order of creation.
func (s *Store) FolderCounts(ctx context.Context, mailboxID int64) ([]FolderInfo, error) {
	return queryAll(ctx, s.db, func(row scanner) (f FolderInfo, err error) {
		err = row.Scan(&f.Name, &f.Messages, &f.Unread)
		return f, err
	}, `SELECT f.name, count(msg.id), count(CASE WHEN msg.seen = 0 THEN 1 END)
		FROM folders f LEFT JOIN messages msg ON msg.folder_id = f.id
		WHERE f.mailbox_id = ? GROUP BY f.id ORDER BY f.id`, mailboxID)
}

// SearchMessages returns one page of a folder, newest first, and the number of
// all matches. The search text may appear in sender, recipients or subject.
func (s *Store) SearchMessages(ctx context.Context, mailboxID int64, folder, text string, limit, offset int) ([]*MessageInfo, int, error) {
	pattern := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(text) + "%"
	const from = ` FROM messages msg JOIN folders f ON f.id = msg.folder_id
		WHERE f.mailbox_id = ?1 AND f.name = ?2
		  AND (msg.sender LIKE ?3 ESCAPE '\' OR msg.recipients LIKE ?3 ESCAPE '\' OR msg.subject LIKE ?3 ESCAPE '\'
		       OR msg.envelope_from LIKE ?3 ESCAPE '\' OR msg.envelope_to LIKE ?3 ESCAPE '\')`
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*)`+from, mailboxID, folder, pattern).Scan(&total); err != nil {
		return nil, 0, err
	}
	messages, err := queryAll(ctx, s.db, scanMessage,
		`SELECT `+messageColumns+from+` ORDER BY msg.uid DESC LIMIT ?4 OFFSET ?5`, mailboxID, folder, pattern, limit, offset)
	return messages, total, err
}

// Message returns a message of the given mailbox with its raw content.
func (s *Store) Message(ctx context.Context, mailboxID, id int64) (*MessageInfo, []byte, error) {
	var raw []byte
	info, err := scanMessageWith(s.db.QueryRowContext(ctx, `
		SELECT `+messageColumns+`, b.raw FROM messages msg
		JOIN folders f ON f.id = msg.folder_id JOIN blobs b ON b.id = msg.blob_id
		WHERE msg.id = ? AND f.mailbox_id = ?`, id, mailboxID), &raw)
	return info, raw, err
}

const inMailbox = ` AND folder_id IN (SELECT id FROM folders WHERE mailbox_id = ?)`

// SetSeen marks a message of the given mailbox as read or unread.
func (s *Store) SetSeen(ctx context.Context, mailboxID, id int64, seen bool) error {
	flags := `replace(flags, ' \seen ', ' ')`
	if seen {
		flags += ` || '\seen '`
	}
	res, err := s.db.ExecContext(ctx, `UPDATE messages SET flags = `+flags+` WHERE id = ?`+inMailbox, id, mailboxID)
	return requireRow(res, err)
}

// DeleteMessage removes a message of the given mailbox.
func (s *Store) DeleteMessage(ctx context.Context, mailboxID, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM messages WHERE id = ?`+inMailbox, id, mailboxID)
	return requireRow(res, err)
}

// EmptyFolder removes all messages of a folder.
func (s *Store) EmptyFolder(ctx context.Context, mailboxID int64, folder string) error {
	_, err := s.db.ExecContext(ctx, `
		DELETE FROM messages WHERE folder_id = (SELECT id FROM folders WHERE mailbox_id = ? AND name = ?)`, mailboxID, folder)
	return err
}
