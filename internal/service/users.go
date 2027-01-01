// Package service holds the rules of mailgo: who may do what, and where mail
// goes. SMTP, IMAP and the web UI all use it, so each rule exists only once.
package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/itzemoji/mailgo/internal/store"
)

const (
	// SessionLifetime is how long a sign-in lasts.
	SessionLifetime = 30 * 24 * time.Hour

	minPasswordLength = 8
	maxPasswordLength = 256
	maxNameLength     = 64
)

// Errors that the web UI and the protocol servers turn into messages.
var (
	ErrBadCredentials = errors.New("the user name or password is wrong")
	ErrForbidden      = errors.New("you are not allowed to do this")
)

// InputError describes input that the user can correct.
type InputError string

func (e InputError) Error() string { return string(e) }

// Service applies the rules on top of the store.
type Service struct {
	events
	store         *store.Store
	domain        string // added to mailbox addresses that are entered without one
	rejectUnknown bool   // refuse mail for unknown addresses
	// dummyHash is checked for unknown users, so that the response time does
	// not show which user names exist.
	dummyHash string
}

// New creates a service. The domain completes mailbox addresses without one.
func New(st *store.Store, domain string, rejectUnknown bool) *Service {
	return &Service{store: st, domain: domain, rejectUnknown: rejectUnknown, dummyHash: hashPassword(rand.Text())}
}

// SetupNeeded reports whether the initial admin must still be created.
func (s *Service) SetupNeeded(ctx context.Context) (bool, error) {
	exists, err := s.store.AdminExists(ctx)
	return !exists, err
}

// Setup creates the initial admin. It works only while no admin exists.
func (s *Service) Setup(ctx context.Context, name, password string) (*store.User, error) {
	name, err := checkUserInput(name, password)
	if err != nil {
		return nil, err
	}
	if needed, err := s.SetupNeeded(ctx); err != nil {
		return nil, err
	} else if !needed {
		return nil, store.ErrSetupDone // skip the expensive hash
	}
	return s.store.CreateInitialAdmin(ctx, name, hashPassword(password))
}

// SignIn checks an account password and returns a new session token.
func (s *Service) SignIn(ctx context.Context, name, password string) (string, error) {
	user, err := s.store.UserByName(ctx, strings.TrimSpace(name))
	if errors.Is(err, store.ErrNotFound) {
		verifyPassword(s.dummyHash, password)
		return "", ErrBadCredentials
	} else if err != nil {
		return "", err
	}
	if !verifyPassword(user.PasswordHash, password) || user.Disabled {
		return "", ErrBadCredentials
	}
	return s.newSession(ctx, user.ID)
}

func (s *Service) newSession(ctx context.Context, userID int64) (string, error) {
	token := rand.Text()
	return token, s.store.CreateSession(ctx, hashToken(token), userID, time.Now().Add(SessionLifetime))
}

// SessionUser returns the user of a session token, or store.ErrNotFound.
func (s *Service) SessionUser(ctx context.Context, token string) (*store.User, error) {
	return s.store.SessionUser(ctx, hashToken(token))
}

// SignOut ends a session.
func (s *Service) SignOut(ctx context.Context, token string) error {
	return s.store.DeleteSession(ctx, hashToken(token))
}

// ChangePassword changes the user's own account password. It ends all sessions
// and returns a token for a new one.
func (s *Service) ChangePassword(ctx context.Context, user *store.User, current, replacement string) (string, error) {
	if !verifyPassword(user.PasswordHash, current) {
		return "", InputError("The current password is wrong.")
	}
	if err := checkPassword(replacement); err != nil {
		return "", err
	}
	if err := s.store.SetPasswordHash(ctx, user.ID, hashPassword(replacement)); err != nil {
		return "", err
	}
	return s.newSession(ctx, user.ID)
}

// Users lists all users for an admin.
func (s *Service) Users(ctx context.Context, actor *store.User) ([]*store.User, error) {
	if err := requireAdmin(actor); err != nil {
		return nil, err
	}
	return s.store.Users(ctx)
}

// CreateUser adds a user as an admin.
func (s *Service) CreateUser(ctx context.Context, actor *store.User, name, password string, role store.Role) (*store.User, error) {
	if err := requireAdmin(actor); err != nil {
		return nil, err
	}
	if err := checkRole(role); err != nil {
		return nil, err
	}
	name, err := checkUserInput(name, password)
	if err != nil {
		return nil, err
	}
	user, err := s.store.CreateUser(ctx, name, hashPassword(password), role)
	return user, nameTaken(err)
}

// UpdateUser changes a user as an admin.
func (s *Service) UpdateUser(ctx context.Context, actor *store.User, id int64, name string, role store.Role, disabled bool) error {
	if err := requireAdmin(actor); err != nil {
		return err
	}
	if err := checkRole(role); err != nil {
		return err
	}
	name, err := checkName(name)
	if err != nil {
		return err
	}
	return nameTaken(s.store.UpdateUser(ctx, id, name, role, disabled))
}

// ResetPassword sets another user's account password as an admin.
func (s *Service) ResetPassword(ctx context.Context, actor *store.User, id int64, password string) error {
	if err := requireAdmin(actor); err != nil {
		return err
	}
	if err := checkPassword(password); err != nil {
		return err
	}
	return s.store.SetPasswordHash(ctx, id, hashPassword(password))
}

// DeleteUser removes a user with their mailboxes and messages as an admin.
func (s *Service) DeleteUser(ctx context.Context, actor *store.User, id int64) error {
	if err := requireAdmin(actor); err != nil {
		return err
	}
	return s.store.DeleteUser(ctx, id)
}

// ResetAdminPassword is the local recovery command. Whoever can run it already
// has access to the database, so it needs no acting user.
func (s *Service) ResetAdminPassword(ctx context.Context, name, password string) error {
	if err := checkPassword(password); err != nil {
		return err
	}
	user, err := s.store.UserByName(ctx, name)
	if errors.Is(err, store.ErrNotFound) || err == nil && user.Role != store.RoleAdmin {
		return InputError(fmt.Sprintf("There is no admin named %q.", name))
	} else if err != nil {
		return err
	}
	return s.store.SetPasswordHash(ctx, user.ID, hashPassword(password))
}

func requireAdmin(actor *store.User) error {
	if actor == nil || actor.Disabled || actor.Role != store.RoleAdmin {
		return ErrForbidden
	}
	return nil
}

func checkUserInput(name, password string) (string, error) {
	name, err := checkName(name)
	if err != nil {
		return "", err
	}
	return name, checkPassword(password)
}

func checkName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", InputError("Enter a user name.")
	}
	if utf8.RuneCountInString(name) > maxNameLength || !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl) {
		return "", InputError(fmt.Sprintf("Use a user name of at most %d printable characters.", maxNameLength))
	}
	return name, nil
}

func checkPassword(password string) error {
	if n := utf8.RuneCountInString(password); n < minPasswordLength || n > maxPasswordLength {
		return InputError(fmt.Sprintf("Use a password with %d to %d characters.", minPasswordLength, maxPasswordLength))
	}
	return nil
}

func checkRole(role store.Role) error {
	if role != store.RoleAdmin && role != store.RoleUser {
		return InputError("Choose the role admin or user.")
	}
	return nil
}

func nameTaken(err error) error {
	if errors.Is(err, store.ErrExists) {
		return InputError("This user name is already taken. Choose another one.")
	}
	return err
}

// hashToken hashes a random token. A fast hash is enough, because the tokens
// have at least 128 bits of entropy and cannot be guessed.
func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}
