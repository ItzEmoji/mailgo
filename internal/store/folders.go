package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// FolderState is what IMAP needs to know about a folder.
type FolderState struct {
	ID          int64
	Name        string
	SpecialUse  string
	Subscribed  bool
	UIDValidity uint32
	UIDNext     uint32
}

// MessageState is what IMAP needs to know about a message in a list.
type MessageState struct {
	UID        uint32
	Flags      []string // in lower case
	Size       int64
	ReceivedAt time.Time
}

const folderStateQuery = `SELECT id, name, special_use, subscribed, uid_validity, uid_next FROM folders WHERE mailbox_id = ?`

func scanFolderState(row scanner) (*FolderState, error) {
	var f FolderState
	err := row.Scan(&f.ID, &f.Name, &f.SpecialUse, &f.Subscribed, &f.UIDValidity, &f.UIDNext)
	return &f, translate(err)
}

// FolderStates returns all folders of a mailbox, sorted by name.
func (s *Store) FolderStates(ctx context.Context, mailboxID int64) ([]*FolderState, error) {
	return queryAll(ctx, s.db, scanFolderState, folderStateQuery+` ORDER BY name`, mailboxID)
}

// FolderState returns one folder.
func (s *Store) FolderState(ctx context.Context, mailboxID int64, name string) (*FolderState, error) {
	return scanFolderState(s.db.QueryRowContext(ctx, folderStateQuery+` AND name = ?`, mailboxID, name))
}

// MessageStates returns the messages of a folder in UID order.
func (s *Store) MessageStates(ctx context.Context, folderID int64) ([]MessageState, error) {
	return queryAll(ctx, s.db, func(row scanner) (m MessageState, err error) {
		var flags string
		var received int64
		err = row.Scan(&m.UID, &flags, &m.Size, &received)
		m.Flags, m.ReceivedAt = strings.Fields(flags), time.Unix(received, 0)
		return m, err
	}, `SELECT uid, flags, size, received_at FROM messages WHERE folder_id = ? ORDER BY uid`, folderID)
}

// RawMessage returns the raw content of a message.
func (s *Store) RawMessage(ctx context.Context, folderID int64, uid uint32) (raw []byte, err error) {
	err = s.db.QueryRowContext(ctx, `
		SELECT b.raw FROM messages m JOIN blobs b ON b.id = m.blob_id WHERE m.folder_id = ? AND m.uid = ?`,
		folderID, uid).Scan(&raw)
	return raw, translate(err)
}

// CreateFolder adds a folder, and its missing parents, to a mailbox.
func (s *Store) CreateFolder(ctx context.Context, mailboxID int64, name string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if err := createParents(ctx, tx, mailboxID, name); err != nil {
			return err
		}
		return insertFolder(ctx, tx, mailboxID, Folder{Name: name})
	})
}

func createParents(ctx context.Context, tx *sql.Tx, mailboxID int64, name string) error {
	for i, r := range name {
		if r != '/' {
			continue
		}
		var exists bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM folders WHERE mailbox_id = ? AND name = ?)`,
			mailboxID, name[:i]).Scan(&exists)
		if err != nil {
			return err
		}
		if !exists {
			if err := insertFolder(ctx, tx, mailboxID, Folder{Name: name[:i]}); err != nil {
				return err
			}
		}
	}
	return nil
}

// DeleteFolder removes a folder with its messages.
func (s *Store) DeleteFolder(ctx context.Context, mailboxID int64, name string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM folders WHERE mailbox_id = ? AND name = ?`, mailboxID, name)
	return requireRow(res, err)
}

// RenameFolder renames a folder and the folders below it.
func (s *Store) RenameFolder(ctx context.Context, mailboxID int64, from, to string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if err := createParents(ctx, tx, mailboxID, to); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `UPDATE folders SET name = ? WHERE mailbox_id = ? AND name = ?`, to, mailboxID, from)
		if err := requireRow(res, err); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
			UPDATE folders SET name = ?1 || substr(name, length(?2) + 1)
			WHERE mailbox_id = ?3 AND substr(name, 1, length(?2) + 1) = ?2 || '/'`, to, from, mailboxID)
		return translate(err)
	})
}

// SetSubscribed changes the subscription of a folder.
func (s *Store) SetSubscribed(ctx context.Context, mailboxID int64, name string, subscribed bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE folders SET subscribed = ? WHERE mailbox_id = ? AND name = ?`, subscribed, mailboxID, name)
	return requireRow(res, err)
}

// nextUID reserves the next UID of a folder.
func nextUID(ctx context.Context, tx *sql.Tx, folderID int64) (uid uint32, err error) {
	err = tx.QueryRowContext(ctx, `UPDATE folders SET uid_next = uid_next + 1 WHERE id = ? RETURNING uid_next - 1`, folderID).Scan(&uid)
	return uid, translate(err)
}

// Append stores a message in a folder and returns its UID.
func (s *Store) Append(ctx context.Context, folderID int64, m NewMessage, flags []string) (uid uint32, err error) {
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		if uid, err = nextUID(ctx, tx, folderID); err != nil {
			return err
		}
		blobID, err := insertBlob(ctx, tx, m.Raw)
		if err != nil {
			return err
		}
		return insertMessage(ctx, tx, folderID, uid, blobID, m, nil, flags)
	})
	return uid, err
}

// UpdateFlags changes the flags of messages. It returns the new flags by UID
// and skips messages that no longer exist.
func (s *Store) UpdateFlags(ctx context.Context, folderID int64, uids []uint32, update func([]string) []string) (map[uint32][]string, error) {
	result := make(map[uint32][]string, len(uids))
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		for _, uid := range uids {
			var id int64
			var old string
			err := tx.QueryRowContext(ctx, `SELECT id, flags FROM messages WHERE folder_id = ? AND uid = ?`, folderID, uid).Scan(&id, &old)
			if err == sql.ErrNoRows {
				continue
			} else if err != nil {
				return err
			}
			flags := update(strings.Fields(old))
			if _, err := tx.ExecContext(ctx, `UPDATE messages SET flags = ? WHERE id = ?`, encodeFlags(flags), id); err != nil {
				return err
			}
			result[uid] = flags
		}
		return nil
	})
	return result, err
}

func encodeFlags(flags []string) string {
	if len(flags) == 0 {
		return " "
	}
	return " " + strings.Join(flags, " ") + " "
}

// UIDPair connects a copied message with its original.
type UIDPair struct{ Source, Dest uint32 }

// Copy copies messages to another folder and, for a move, deletes the
// originals. It skips messages that no longer exist.
func (s *Store) Copy(ctx context.Context, folderID int64, uids []uint32, destID int64, move bool) (pairs []UIDPair, err error) {
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		for _, uid := range uids {
			var id int64
			err := tx.QueryRowContext(ctx, `SELECT id FROM messages WHERE folder_id = ? AND uid = ?`, folderID, uid).Scan(&id)
			if err == sql.ErrNoRows {
				continue
			} else if err != nil {
				return err
			}
			newUID, err := nextUID(ctx, tx, destID)
			if err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, `
				INSERT INTO messages (folder_id, uid, blob_id, size, received_at, envelope_from, envelope_to,
				                      sender, recipients, subject, has_attachments, flags)
				SELECT ?, ?, blob_id, size, received_at, envelope_from, envelope_to,
				       sender, recipients, subject, has_attachments, flags
				FROM messages WHERE id = ?`, destID, newUID, id)
			if err != nil {
				return err
			}
			if move {
				if _, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE id = ?`, id); err != nil {
					return err
				}
			}
			pairs = append(pairs, UIDPair{Source: uid, Dest: newUID})
		}
		return nil
	})
	return pairs, err
}

// Expunge removes those of the given messages that have the \Deleted flag. It
// returns their UIDs in ascending order.
func (s *Store) Expunge(ctx context.Context, folderID int64, uids []uint32) ([]uint32, error) {
	list, err := json.Marshal(uids)
	if err != nil {
		return nil, err
	}
	deleted, err := queryAll(ctx, s.db, func(row scanner) (uid uint32, err error) {
		err = row.Scan(&uid)
		return uid, err
	}, `DELETE FROM messages
		WHERE folder_id = ? AND instr(flags, ' \deleted ') > 0 AND uid IN (SELECT value FROM json_each(?))
		RETURNING uid`, folderID, string(list))
	slices.Sort(deleted)
	return deleted, err
}
