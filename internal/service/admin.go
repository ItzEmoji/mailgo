package service

import (
	"context"

	"github.com/itzemoji/mailgo/internal/store"
)

// User returns one user for an admin.
func (s *Service) User(ctx context.Context, actor *store.User, id int64) (*store.User, error) {
	if err := requireAdmin(actor); err != nil {
		return nil, err
	}
	return s.store.UserByID(ctx, id)
}

// AllMailboxes lists the mailboxes of all users for an admin. It gives no
// access to their messages.
func (s *Service) AllMailboxes(ctx context.Context, actor *store.User) ([]*store.Mailbox, error) {
	if err := requireAdmin(actor); err != nil {
		return nil, err
	}
	return s.store.Mailboxes(ctx)
}

// CatchAll returns the catch-all store for an admin.
func (s *Service) CatchAll(ctx context.Context, actor *store.User) (*store.Mailbox, error) {
	if err := requireAdmin(actor); err != nil {
		return nil, err
	}
	id, err := s.store.CatchAllID(ctx)
	if err != nil {
		return nil, err
	}
	return s.store.MailboxByID(ctx, id)
}

// CreateMailboxFor creates a mailbox for a user as an admin.
func (s *Service) CreateMailboxFor(ctx context.Context, actor *store.User, ownerID int64, address, displayName string) (*store.Mailbox, error) {
	if _, err := s.User(ctx, actor, ownerID); err != nil {
		return nil, err
	}
	return s.createMailbox(ctx, ownerID, address, displayName)
}

// DeleteAnyMailbox deletes the mailbox of any user as an admin.
func (s *Service) DeleteAnyMailbox(ctx context.Context, actor *store.User, id int64) error {
	if err := requireAdmin(actor); err != nil {
		return err
	}
	return s.store.DeleteMailbox(ctx, id)
}
