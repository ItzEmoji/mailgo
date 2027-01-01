package service

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/itzemoji/mailgo/internal/store"
)

// Scope is a protocol that an app password can be used for.
type Scope int

// The two protocols.
const (
	ScopeSMTP Scope = iota
	ScopeIMAP
)

// Folders that every new mailbox gets, with their IMAP special-use attributes.
var initialFolders = []store.Folder{
	{Name: "INBOX"},
	{Name: "Sent", SpecialUse: `\Sent`},
	{Name: "Drafts", SpecialUse: `\Drafts`},
	{Name: "Trash", SpecialUse: `\Trash`},
	{Name: "Junk", SpecialUse: `\Junk`},
}

// Plain ASCII addresses are enough for test mailboxes. Senders may use any
// address, so this applies to mailboxes only.
var addressPattern = regexp.MustCompile(
	`^[a-z0-9_%+-]+(\.[a-z0-9_%+-]+)*@[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$`)

// Mailboxes lists the actor's own mailboxes.
func (s *Service) Mailboxes(ctx context.Context, actor *store.User) ([]*store.Mailbox, error) {
	return s.store.MailboxesByOwner(ctx, actor.ID)
}

// Mailbox returns one of the actor's own mailboxes. For a mailbox of somebody
// else it returns store.ErrNotFound, so that IDs reveal nothing.
func (s *Service) Mailbox(ctx context.Context, actor *store.User, id int64) (*store.Mailbox, error) {
	mailbox, err := s.store.MailboxByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if mailbox.OwnerID != actor.ID {
		return nil, store.ErrNotFound
	}
	return mailbox, nil
}

// CreateMailbox creates a mailbox for the actor.
func (s *Service) CreateMailbox(ctx context.Context, actor *store.User, address, displayName string) (*store.Mailbox, error) {
	return s.createMailbox(ctx, actor.ID, address, displayName)
}

func (s *Service) createMailbox(ctx context.Context, ownerID int64, address, displayName string) (*store.Mailbox, error) {
	address, err := s.normalizeAddress(address)
	if err != nil {
		return nil, err
	}
	displayName, err = checkLabel("display name", displayName)
	if err != nil {
		return nil, err
	}
	mailbox, err := s.store.CreateMailbox(ctx, ownerID, address, displayName, initialFolders)
	if errors.Is(err, store.ErrExists) {
		return nil, InputError(fmt.Sprintf("The address %s is already in use. Choose another one.", address))
	}
	return mailbox, err
}

// RenameMailbox changes the display name of one of the actor's mailboxes.
func (s *Service) RenameMailbox(ctx context.Context, actor *store.User, id int64, displayName string) error {
	if _, err := s.Mailbox(ctx, actor, id); err != nil {
		return err
	}
	displayName, err := checkLabel("display name", displayName)
	if err != nil {
		return err
	}
	return s.store.RenameMailbox(ctx, id, displayName)
}

// DeleteMailbox deletes one of the actor's mailboxes with all messages.
func (s *Service) DeleteMailbox(ctx context.Context, actor *store.User, id int64) error {
	if _, err := s.Mailbox(ctx, actor, id); err != nil {
		return err
	}
	return s.store.DeleteMailbox(ctx, id)
}

// AppPasswords lists the app passwords of one of the actor's mailboxes.
func (s *Service) AppPasswords(ctx context.Context, actor *store.User, mailboxID int64) ([]*store.AppPassword, error) {
	if _, err := s.Mailbox(ctx, actor, mailboxID); err != nil {
		return nil, err
	}
	return s.store.AppPasswords(ctx, mailboxID)
}

// CreateAppPassword generates an app password. This is the only time that the
// password is available.
func (s *Service) CreateAppPassword(ctx context.Context, actor *store.User, mailboxID int64, label string, smtp, imap bool) (string, error) {
	if _, err := s.Mailbox(ctx, actor, mailboxID); err != nil {
		return "", err
	}
	label, err := checkLabel("label", label)
	if err != nil {
		return "", err
	}
	if label == "" {
		return "", InputError("Enter a label, for example the name of your application.")
	}
	if !smtp && !imap {
		return "", InputError("Choose SMTP, IMAP or both.")
	}
	password := rand.Text() // at least 128 bits
	return password, s.store.CreateAppPassword(ctx, mailboxID, label, hashToken(password), smtp, imap)
}

// RevokeAppPassword deletes an app password. New logins fail immediately.
func (s *Service) RevokeAppPassword(ctx context.Context, actor *store.User, mailboxID, id int64) error {
	if _, err := s.Mailbox(ctx, actor, mailboxID); err != nil {
		return err
	}
	return s.store.DeleteAppPassword(ctx, mailboxID, id)
}

// SignInMailbox checks an SMTP or IMAP login. Account passwords never work
// here, because only app passwords are looked up.
func (s *Service) SignInMailbox(ctx context.Context, address, password string, scope Scope) (*store.Mailbox, error) {
	mailbox, err := s.store.UseAppPassword(ctx, strings.TrimSpace(address), hashToken(password), scope == ScopeSMTP, scope == ScopeIMAP)
	if errors.Is(err, store.ErrNotFound) {
		return nil, ErrBadCredentials
	}
	return mailbox, err
}

func (s *Service) normalizeAddress(address string) (string, error) {
	address = strings.ToLower(strings.TrimSpace(address))
	if address != "" && !strings.Contains(address, "@") {
		address += "@" + strings.ToLower(s.domain)
	}
	local, _, _ := strings.Cut(address, "@")
	if len(address) > 254 || len(local) > 64 || !addressPattern.MatchString(address) {
		return "", InputError("Enter an address such as orders@" + s.domain + ".")
	}
	return address, nil
}

func checkLabel(what, value string) (string, error) {
	value = strings.TrimSpace(value)
	if utf8.RuneCountInString(value) > maxNameLength || !utf8.ValidString(value) || strings.ContainsFunc(value, unicode.IsControl) {
		return "", InputError(fmt.Sprintf("Use a %s of at most %d printable characters.", what, maxNameLength))
	}
	return value, nil
}
