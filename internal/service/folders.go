package service

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/itzemoji/mailgo/internal/store"
)

const maxFolderName = 255

// FolderAccess gives a signed-in mail client access to one mailbox. Only
// OpenMailbox creates it, so holding one proves that the app password was
// valid.
type FolderAccess struct {
	service   *Service
	mailboxID int64
}

// OpenMailbox signs in to a mailbox for IMAP.
func (s *Service) OpenMailbox(ctx context.Context, address, password string) (*FolderAccess, error) {
	mailbox, err := s.SignInMailbox(ctx, address, password, ScopeIMAP)
	if err != nil {
		return nil, err
	}
	return &FolderAccess{service: s, mailboxID: mailbox.ID}, nil
}

// Subscribe reports changes of the mailbox, see events.Subscribe.
func (a *FolderAccess) Subscribe() (<-chan struct{}, func()) { return a.service.Subscribe(a.mailboxID) }

// Folders returns all folders.
func (a *FolderAccess) Folders(ctx context.Context) ([]*store.FolderState, error) {
	return a.service.store.FolderStates(ctx, a.mailboxID)
}

// Folder returns one folder.
func (a *FolderAccess) Folder(ctx context.Context, name string) (*store.FolderState, error) {
	return a.service.store.FolderState(ctx, a.mailboxID, name)
}

// Messages returns the state of all messages in a folder, in UID order.
func (a *FolderAccess) Messages(ctx context.Context, f *store.FolderState) ([]store.MessageState, error) {
	return a.service.store.MessageStates(ctx, f.ID)
}

// Raw returns the raw content of a message.
func (a *FolderAccess) Raw(ctx context.Context, f *store.FolderState, uid uint32) ([]byte, error) {
	return a.service.store.RawMessage(ctx, f.ID, uid)
}

// Create adds a folder.
func (a *FolderAccess) Create(ctx context.Context, name string) error {
	if err := checkFolderName(name); err != nil {
		return err
	}
	return a.changed(a.service.store.CreateFolder(ctx, a.mailboxID, name))
}

// Delete removes a folder with its messages.
func (a *FolderAccess) Delete(ctx context.Context, name string) error {
	if name == store.Inbox {
		return InputError("INBOX cannot be deleted")
	}
	return a.changed(a.service.store.DeleteFolder(ctx, a.mailboxID, name))
}

// Rename renames a folder and the folders below it.
func (a *FolderAccess) Rename(ctx context.Context, from, to string) error {
	if from == store.Inbox {
		return InputError("INBOX cannot be renamed")
	}
	if strings.HasPrefix(to, from+"/") {
		return InputError("a folder cannot be moved into itself")
	}
	if err := checkFolderName(to); err != nil {
		return err
	}
	return a.changed(a.service.store.RenameFolder(ctx, a.mailboxID, from, to))
}

// SetSubscribed changes the subscription of a folder.
func (a *FolderAccess) SetSubscribed(ctx context.Context, name string, subscribed bool) error {
	return a.service.store.SetSubscribed(ctx, a.mailboxID, name, subscribed)
}

// Append stores a message in a folder and returns its UID.
func (a *FolderAccess) Append(ctx context.Context, f *store.FolderState, raw []byte, flags []string, receivedAt time.Time) (uint32, error) {
	uid, err := a.service.store.Append(ctx, f.ID, newMessage(raw, receivedAt), flags)
	return uid, a.changed(err)
}

// UpdateFlags changes the flags of messages and returns the new flags by UID.
func (a *FolderAccess) UpdateFlags(ctx context.Context, f *store.FolderState, uids []uint32, update func([]string) []string) (map[uint32][]string, error) {
	flags, err := a.service.store.UpdateFlags(ctx, f.ID, uids, update)
	return flags, a.changed(err)
}

// Copy copies or moves messages to another folder.
func (a *FolderAccess) Copy(ctx context.Context, f *store.FolderState, uids []uint32, dest *store.FolderState, move bool) ([]store.UIDPair, error) {
	pairs, err := a.service.store.Copy(ctx, f.ID, uids, dest.ID, move)
	return pairs, a.changed(err)
}

// Expunge removes the messages that are marked as deleted.
func (a *FolderAccess) Expunge(ctx context.Context, f *store.FolderState, uids []uint32) ([]uint32, error) {
	deleted, err := a.service.store.Expunge(ctx, f.ID, uids)
	return deleted, a.changed(err)
}

func (a *FolderAccess) changed(err error) error {
	if err == nil {
		a.service.publish(a.mailboxID)
	}
	return err
}

func checkFolderName(name string) error {
	if name == "" || len(name) > maxFolderName || !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl) ||
		strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") || strings.Contains(name, "//") {
		return InputError(fmt.Sprintf("use a folder name of at most %d bytes without empty parts", maxFolderName))
	}
	return nil
}
