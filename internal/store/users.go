package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"modernc.org/sqlite"
	sqlitelib "modernc.org/sqlite/lib"
)

// Errors that callers are expected to handle.
var (
	ErrNotFound  = errors.New("not found")
	ErrExists    = errors.New("already exists")
	ErrSetupDone = errors.New("an admin account already exists")
	ErrLastAdmin = errors.New("the last active admin cannot be deleted, disabled or demoted")
)

// Role says what a user may do in the web UI.
type Role string

// The two roles.
const (
	RoleAdmin Role = "admin"
	RoleUser  Role = "user"
)

// User is a person who signs in to the web UI.
type User struct {
	ID           int64
	Name         string
	PasswordHash string
	Role         Role
	Disabled     bool
	IntroDone    bool
	CreatedAt    time.Time
}

const userColumns = `id, name, password_hash, role, disabled, intro_done, created_at`

type scanner interface{ Scan(dest ...any) error }

func scanUser(row scanner) (*User, error) {
	var u User
	var created int64
	err := row.Scan(&u.ID, &u.Name, &u.PasswordHash, &u.Role, &u.Disabled, &u.IntroDone, &created)
	if err != nil {
		return nil, translate(err)
	}
	u.CreatedAt = time.Unix(created, 0)
	return &u, nil
}

// CreateInitialAdmin creates the first admin. The check and the insert share
// one write transaction, so only one of two simultaneous calls can succeed.
func (s *Store) CreateInitialAdmin(ctx context.Context, name, passwordHash string) (*User, error) {
	var user *User
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		exists, err := adminExists(ctx, tx)
		if err != nil {
			return err
		}
		if exists {
			return ErrSetupDone
		}
		user, err = insertUser(ctx, tx, name, passwordHash, RoleAdmin)
		return err
	})
	return user, err
}

// AdminExists reports whether the initial setup is done.
func (s *Store) AdminExists(ctx context.Context) (bool, error) { return adminExists(ctx, s.db) }

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func adminExists(ctx context.Context, q querier) (exists bool, err error) {
	err = q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE role = 'admin')`).Scan(&exists)
	return exists, err
}

// CreateUser adds a user.
func (s *Store) CreateUser(ctx context.Context, name, passwordHash string, role Role) (*User, error) {
	return insertUser(ctx, s.db, name, passwordHash, role)
}

func insertUser(ctx context.Context, q querier, name, passwordHash string, role Role) (*User, error) {
	return scanUser(q.QueryRowContext(ctx,
		`INSERT INTO users (name, password_hash, role, created_at) VALUES (?, ?, ?, ?) RETURNING `+userColumns,
		name, passwordHash, role, time.Now().Unix()))
}

// UserByID returns one user.
func (s *Store) UserByID(ctx context.Context, id int64) (*User, error) {
	return scanUser(s.db.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE id = ?`, id))
}

// UserByName returns one user. Upper and lower case are equal.
func (s *Store) UserByName(ctx context.Context, name string) (*User, error) {
	return scanUser(s.db.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE name = ?`, name))
}

// Users returns all users, sorted by name.
func (s *Store) Users(ctx context.Context) ([]*User, error) {
	return queryAll(ctx, s.db, scanUser, `SELECT `+userColumns+` FROM users ORDER BY name`)
}

// UpdateUser changes name, role and disabled state. Disabling a user also ends
// their sessions.
func (s *Store) UpdateUser(ctx context.Context, id int64, name string, role Role, disabled bool) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if role != RoleAdmin || disabled {
			if err := checkOtherAdmin(ctx, tx, id); err != nil {
				return err
			}
		}
		res, err := tx.ExecContext(ctx, `UPDATE users SET name = ?, role = ?, disabled = ? WHERE id = ?`, name, role, disabled, id)
		if err := requireRow(res, err); err != nil {
			return err
		}
		if disabled {
			_, err = tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, id)
		}
		return err
	})
}

// DeleteUser removes a user with all their mailboxes and messages.
func (s *Store) DeleteUser(ctx context.Context, id int64) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if err := checkOtherAdmin(ctx, tx, id); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, id)
		return requireRow(res, err)
	})
}

// checkOtherAdmin fails if the user is the only active admin.
func checkOtherAdmin(ctx context.Context, tx *sql.Tx, id int64) error {
	var last bool
	err := tx.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM users WHERE id = ?1 AND role = 'admin' AND NOT disabled)
		   AND NOT EXISTS (SELECT 1 FROM users WHERE id <> ?1 AND role = 'admin' AND NOT disabled)`, id).Scan(&last)
	if err != nil {
		return err
	}
	if last {
		return ErrLastAdmin
	}
	return nil
}

// SetPasswordHash changes the account password and ends all sessions.
func (s *Store) SetPasswordHash(ctx context.Context, id int64, hash string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE users SET password_hash = ? WHERE id = ?`, hash, id)
		if err := requireRow(res, err); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, id)
		return err
	})
}

// CreateSession stores a session and removes expired ones.
func (s *Store) CreateSession(ctx context.Context, tokenHash []byte, userID int64, expires time.Time) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, time.Now().Unix()); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO sessions (token_hash, user_id, expires_at) VALUES (?, ?, ?)`,
			tokenHash, userID, expires.Unix())
		return translate(err)
	})
}

// SessionUser returns the active user that a valid session belongs to.
func (s *Store) SessionUser(ctx context.Context, tokenHash []byte) (*User, error) {
	return scanUser(s.db.QueryRowContext(ctx, `
		SELECT `+userColumns+` FROM users
		WHERE NOT disabled AND id = (SELECT user_id FROM sessions WHERE token_hash = ? AND expires_at > ?)`,
		tokenHash, time.Now().Unix()))
}

// DeleteSession ends one session.
func (s *Store) DeleteSession(ctx context.Context, tokenHash []byte) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
	return err
}

func requireRow(res sql.Result, err error) error {
	if err != nil {
		return translate(err)
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return ErrNotFound
	}
	return err
}

// translate turns driver errors into the errors of this package.
func translate(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) && sqliteErr.Code() == sqlitelib.SQLITE_CONSTRAINT_UNIQUE {
		return ErrExists
	}
	return err
}

// SetIntroDone records that the user finished or skipped the introduction.
func (s *Store) SetIntroDone(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE users SET intro_done = 1 WHERE id = ?`, id)
	return requireRow(res, err)
}
