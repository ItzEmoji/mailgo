package store

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func open(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestPragmasApplyToEveryConnection(t *testing.T) {
	// The directory name checks that special characters survive the DSN.
	s := open(t, filepath.Join(t.TempDir(), "my data #1 50%"))
	for range 3 {
		conn, err := s.db.Conn(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close() }() // keep it busy, so that the pool opens another one
		for pragma, want := range map[string]string{"foreign_keys": "1", "journal_mode": "wal", "busy_timeout": "5000"} {
			var got string
			if err := conn.QueryRowContext(t.Context(), "PRAGMA "+pragma).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Errorf("%s = %s, want %s", pragma, got, want)
			}
		}
	}
}

func TestReopenKeepsData(t *testing.T) {
	dir := t.TempDir()
	first := open(t, dir)
	if _, err := first.db.Exec(`INSERT INTO users (name, password_hash, role, created_at) VALUES ('ada', 'x', 'admin', 1)`); err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if got := count(t, open(t, dir).db, "users"); got != 1 {
		t.Errorf("users after reopening = %d, want 1", got)
	}
}

func TestNewerDatabaseIsRefused(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	if _, err := s.db.Exec("PRAGMA user_version = 999"); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	if again, err := Open(t.Context(), dir); err == nil {
		_ = again.Close()
		t.Error("expected an error for a newer schema")
	} else if !strings.Contains(err.Error(), "newer mailgo") {
		t.Errorf("error = %v, want advice to use a newer mailgo", err)
	}
}

func TestDeletingAUserRemovesMailAndUnusedBlobs(t *testing.T) {
	s := open(t, t.TempDir())
	_, err := s.db.Exec(`
		INSERT INTO users (id, name, password_hash, role, created_at) VALUES (1, 'ada', 'x', 'user', 1);
		INSERT INTO mailboxes (id, owner_id, address, created_at) VALUES (50, 1, 'ada@test.local', 1);
		INSERT INTO folders (id, mailbox_id, name, uid_validity) VALUES (50, 50, 'INBOX', 1), (51, 50, 'Trash', 2);
		INSERT INTO blobs (id, raw) VALUES (1, x'00');
		INSERT INTO messages (folder_id, uid, blob_id, size, received_at) VALUES (50, 1, 1, 1, 1), (51, 1, 1, 1, 1);
		DELETE FROM messages WHERE folder_id = 50;`)
	if err != nil {
		t.Fatal(err)
	}
	if got := count(t, s.db, "blobs"); got != 1 {
		t.Fatalf("blobs while a copy remains = %d, want 1", got)
	}
	if _, err := s.db.Exec("DELETE FROM users WHERE id = 1"); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"messages", "blobs"} {
		if got := count(t, s.db, table); got != 0 {
			t.Errorf("%s after deleting the user = %d, want 0", table, got)
		}
	}
	if got := count(t, s.db, "mailboxes"); got != 1 {
		t.Errorf("mailboxes = %d, want only the catch-all", got)
	}
}

func count(t *testing.T, db *sql.DB, table string) int {
	t.Helper()
	var n int
	if err := db.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
