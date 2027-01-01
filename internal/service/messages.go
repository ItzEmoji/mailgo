package service

import (
	"context"

	"github.com/itzemoji/mailgo/internal/store"
)

// ReadableMailbox returns a mailbox whose messages the actor may read: an own
// mailbox, or the catch-all store for admins. Admins cannot read the messages
// of other users.
func (s *Service) ReadableMailbox(ctx context.Context, actor *store.User, id int64) (*store.Mailbox, error) {
	mailbox, err := s.store.MailboxByID(ctx, id)
	if err != nil {
		return nil, err
	}
	isCatchAll := mailbox.OwnerID == 0
	if isCatchAll && requireAdmin(actor) != nil || !isCatchAll && mailbox.OwnerID != actor.ID {
		return nil, store.ErrNotFound
	}
	return mailbox, nil
}

// Folders returns the folders of a mailbox with their message counts.
func (s *Service) Folders(ctx context.Context, actor *store.User, mailboxID int64) ([]store.FolderInfo, error) {
	if _, err := s.ReadableMailbox(ctx, actor, mailboxID); err != nil {
		return nil, err
	}
	return s.store.FolderCounts(ctx, mailboxID)
}

// SearchMessages returns one page of a folder and the number of all matches.
func (s *Service) SearchMessages(ctx context.Context, actor *store.User, mailboxID int64, folder, text string, limit, offset int) ([]*store.MessageInfo, int, error) {
	if _, err := s.ReadableMailbox(ctx, actor, mailboxID); err != nil {
		return nil, 0, err
	}
	return s.store.SearchMessages(ctx, mailboxID, folder, text, limit, offset)
}

// Message returns one message with its raw content.
func (s *Service) Message(ctx context.Context, actor *store.User, mailboxID, id int64) (*store.MessageInfo, []byte, error) {
	if _, err := s.ReadableMailbox(ctx, actor, mailboxID); err != nil {
		return nil, nil, err
	}
	return s.store.Message(ctx, mailboxID, id)
}

// SetSeen marks a message as read or unread.
func (s *Service) SetSeen(ctx context.Context, actor *store.User, mailboxID, id int64, seen bool) error {
	return s.changeMessages(ctx, actor, mailboxID, func() error { return s.store.SetSeen(ctx, mailboxID, id, seen) })
}

// DeleteMessage deletes a message for good.
func (s *Service) DeleteMessage(ctx context.Context, actor *store.User, mailboxID, id int64) error {
	return s.changeMessages(ctx, actor, mailboxID, func() error { return s.store.DeleteMessage(ctx, mailboxID, id) })
}

// EmptyFolder deletes all messages of a folder for good.
func (s *Service) EmptyFolder(ctx context.Context, actor *store.User, mailboxID int64, folder string) error {
	return s.changeMessages(ctx, actor, mailboxID, func() error { return s.store.EmptyFolder(ctx, mailboxID, folder) })
}

func (s *Service) changeMessages(ctx context.Context, actor *store.User, mailboxID int64, change func() error) error {
	if _, err := s.ReadableMailbox(ctx, actor, mailboxID); err != nil {
		return err
	}
	if err := change(); err != nil {
		return err
	}
	s.publish(mailboxID)
	return nil
}
