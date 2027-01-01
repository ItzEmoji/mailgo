CREATE TABLE users (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    name          TEXT    NOT NULL UNIQUE COLLATE NOCASE,
    password_hash TEXT    NOT NULL,
    role          TEXT    NOT NULL CHECK (role IN ('admin', 'user')),
    disabled      INTEGER NOT NULL DEFAULT 0 CHECK (disabled IN (0, 1)),
    intro_done    INTEGER NOT NULL DEFAULT 0 CHECK (intro_done IN (0, 1)),
    created_at    INTEGER NOT NULL
) STRICT;

CREATE TABLE sessions (
    token_hash BLOB    PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    expires_at INTEGER NOT NULL
) STRICT;
CREATE INDEX sessions_user ON sessions (user_id);

-- The catch-all store is the one mailbox without an owner.
CREATE TABLE mailboxes (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    owner_id     INTEGER REFERENCES users (id) ON DELETE CASCADE,
    address      TEXT    NOT NULL UNIQUE COLLATE NOCASE,
    display_name TEXT    NOT NULL DEFAULT '',
    created_at   INTEGER NOT NULL,
    CHECK ((owner_id IS NULL) = (address = ''))
) STRICT;
CREATE INDEX mailboxes_owner ON mailboxes (owner_id);

CREATE TABLE app_passwords (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    mailbox_id   INTEGER NOT NULL REFERENCES mailboxes (id) ON DELETE CASCADE,
    label        TEXT    NOT NULL,
    secret_hash  BLOB    NOT NULL UNIQUE,
    allow_smtp   INTEGER NOT NULL CHECK (allow_smtp IN (0, 1)),
    allow_imap   INTEGER NOT NULL CHECK (allow_imap IN (0, 1)),
    created_at   INTEGER NOT NULL,
    last_used_at INTEGER,
    CHECK (allow_smtp OR allow_imap)
) STRICT;
CREATE INDEX app_passwords_mailbox ON app_passwords (mailbox_id);

CREATE TABLE folders (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    mailbox_id   INTEGER NOT NULL REFERENCES mailboxes (id) ON DELETE CASCADE,
    name         TEXT    NOT NULL,
    special_use  TEXT    NOT NULL DEFAULT '',
    subscribed   INTEGER NOT NULL DEFAULT 1 CHECK (subscribed IN (0, 1)),
    uid_validity INTEGER NOT NULL,
    uid_next     INTEGER NOT NULL DEFAULT 1,
    UNIQUE (mailbox_id, name)
) STRICT;

-- Remembers the last UIDVALIDITY, so that a folder that is deleted and created
-- again never gets the same value twice.
CREATE TABLE uid_validity (
    id   INTEGER PRIMARY KEY CHECK (id = 1),
    last INTEGER NOT NULL
) STRICT;

-- Raw messages, byte for byte. Copies of a message share one blob.
CREATE TABLE blobs (
    id  INTEGER PRIMARY KEY AUTOINCREMENT,
    raw BLOB NOT NULL
) STRICT;

CREATE TABLE messages (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    folder_id       INTEGER NOT NULL REFERENCES folders (id) ON DELETE CASCADE,
    uid             INTEGER NOT NULL,
    blob_id         INTEGER NOT NULL REFERENCES blobs (id),
    size            INTEGER NOT NULL,
    received_at     INTEGER NOT NULL,
    envelope_from   TEXT    NOT NULL DEFAULT '',
    envelope_to     TEXT    NOT NULL DEFAULT '[]', -- JSON array
    sender          TEXT    NOT NULL DEFAULT '',
    recipients      TEXT    NOT NULL DEFAULT '',
    subject         TEXT    NOT NULL DEFAULT '',
    has_attachments INTEGER NOT NULL DEFAULT 0 CHECK (has_attachments IN (0, 1)),
    -- IMAP flags in lower case, each surrounded by spaces: ' \seen \flagged '
    flags           TEXT    NOT NULL DEFAULT ' ',
    seen            INTEGER NOT NULL GENERATED ALWAYS AS (instr(flags, ' \seen ') > 0) STORED,
    UNIQUE (folder_id, uid)
) STRICT;
CREATE INDEX messages_blob ON messages (blob_id);

CREATE TRIGGER messages_delete_unused_blob AFTER DELETE ON messages
WHEN NOT EXISTS (SELECT 1 FROM messages WHERE blob_id = OLD.blob_id)
BEGIN
    DELETE FROM blobs WHERE id = OLD.blob_id;
END;

INSERT INTO uid_validity (id, last) VALUES (1, unixepoch());
INSERT INTO mailboxes (owner_id, address, display_name, created_at)
VALUES (NULL, '', 'Catch-all', unixepoch());
INSERT INTO folders (mailbox_id, name, uid_validity)
SELECT mailboxes.id, 'INBOX', uid_validity.last FROM mailboxes, uid_validity;
