package store

// migrations bring a database from version i to i+1. A released entry never changes, a new version
// appends one. The version is kept in PRAGMA user_version.
var migrations = []string{`
CREATE TABLE members (
	id         INTEGER PRIMARY KEY,
	name       TEXT    NOT NULL UNIQUE,
	is_owner   INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL
) STRICT;
CREATE UNIQUE INDEX one_owner ON members (is_owner) WHERE is_owner = 1;

-- A member has at most one session. pid is 0 when the client process is not known.
CREATE TABLE sessions (
	client       TEXT    NOT NULL,
	session_id   TEXT    NOT NULL,
	member_id    INTEGER NOT NULL UNIQUE REFERENCES members (id),
	pid          INTEGER NOT NULL,
	pid_start    TEXT    NOT NULL,
	joined_at    INTEGER NOT NULL,
	last_seen_at INTEGER NOT NULL,
	PRIMARY KEY (client, session_id)
) STRICT;

-- paused_at and done_at are separate, so that closing a paused thread does not wake anybody.
-- pauses counts them, so that a watcher can tell a new pause from the one it announced.
-- limit_from is the last message that does not count towards the pause any more.
CREATE TABLE threads (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	title      TEXT    NOT NULL,
	created_by INTEGER NOT NULL REFERENCES members (id),
	created_at INTEGER NOT NULL,
	paused_at  INTEGER,
	pauses     INTEGER NOT NULL DEFAULT 0,
	done_at    INTEGER,
	limit_from INTEGER NOT NULL DEFAULT 0
) STRICT;

CREATE TABLE participants (
	thread_id INTEGER NOT NULL REFERENCES threads (id),
	member_id INTEGER NOT NULL REFERENCES members (id),
	joined_at INTEGER NOT NULL,
	PRIMARY KEY (thread_id, member_id)
) STRICT, WITHOUT ROWID;
CREATE INDEX participants_member ON participants (member_id);

CREATE TABLE messages (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	thread_id   INTEGER NOT NULL REFERENCES threads (id),
	sender_id   INTEGER NOT NULL REFERENCES members (id),
	reply_to    INTEGER REFERENCES messages (id),
	body        TEXT    NOT NULL,
	needs_owner INTEGER NOT NULL DEFAULT 0,
	created_at  INTEGER NOT NULL
) STRICT;
CREATE INDEX messages_thread ON messages (thread_id, id);

CREATE TRIGGER messages_never_change BEFORE UPDATE ON messages
BEGIN SELECT RAISE(ABORT, 'messages are never edited'); END;
CREATE TRIGGER messages_never_go BEFORE DELETE ON messages
BEGIN SELECT RAISE(ABORT, 'messages are never deleted'); END;

CREATE TABLE deliveries (
	message_id  INTEGER NOT NULL REFERENCES messages (id),
	member_id   INTEGER NOT NULL REFERENCES members (id),
	notified_at INTEGER,
	read_at     INTEGER,
	acked_at    INTEGER,
	PRIMARY KEY (message_id, member_id)
) STRICT, WITHOUT ROWID;
CREATE INDEX deliveries_member ON deliveries (member_id, message_id);
CREATE INDEX deliveries_unread ON deliveries (member_id, message_id) WHERE read_at IS NULL;

-- The active watcher of a session. A watcher started with a member name has an empty client and the
-- name in session_id. A newer watcher replaces the token, which tells the older one to end.
CREATE TABLE watchers (
	client     TEXT    NOT NULL,
	session_id TEXT    NOT NULL,
	token      TEXT    NOT NULL,
	pid        INTEGER NOT NULL,
	pid_start  TEXT    NOT NULL,
	started_at INTEGER NOT NULL,
	PRIMARY KEY (client, session_id)
) STRICT;
`}
