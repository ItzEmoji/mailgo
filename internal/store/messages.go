package store

import (
	"context"
	"database/sql"
	"encoding/json"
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
		var blobID int64
		if err := tx.QueryRowContext(ctx, `INSERT INTO blobs (raw) VALUES (?) RETURNING id`, m.Raw).Scan(&blobID); err != nil {
			return err
		}
		for _, d := range deliveries {
			recipients, err := json.Marshal(d.Recipients)
			if err != nil {
				return err
			}
			var folderID, uid int64
			err = tx.QueryRowContext(ctx, `
				UPDATE folders SET uid_next = uid_next + 1 WHERE mailbox_id = ? AND name = ?
				RETURNING id, uid_next - 1`, d.MailboxID, Inbox).Scan(&folderID, &uid)
			if err != nil {
				return translate(err)
			}
			_, err = tx.ExecContext(ctx, `
				INSERT INTO messages (folder_id, uid, blob_id, size, received_at, envelope_from, envelope_to,
				                      sender, recipients, subject, has_attachments)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				folderID, uid, blobID, len(m.Raw), m.ReceivedAt.Unix(), m.EnvelopeFrom, string(recipients),
				m.Sender, m.Recipients, m.Subject, m.HasAttachments)
			if err != nil {
				return err
			}
		}
		return nil
	})
}
