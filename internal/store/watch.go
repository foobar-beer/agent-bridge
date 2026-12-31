package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"slices"
)

// ErrReplaced ends a watcher after a newer one started for the same session.
var ErrReplaced = errors.New("a newer watcher took over")

// WatchTarget is what a watcher follows: a session, whoever it is joined as, or a fixed member.
type WatchTarget struct {
	Session SessionKey
	// Member is used when Session is empty.
	Member string
}

func (t WatchTarget) key() SessionKey {
	if t.Session == (SessionKey{}) {
		return SessionKey{ID: t.Member}
	}
	return t.Session
}

// NoticeType says what a notice announces.
type NoticeType string

// The notice types. They are part of the JSON output and stay stable.
const (
	// NewMessage announces a message.
	NewMessage NoticeType = "message"
	// ThreadPause tells the owner that a thread was paused. It has no message.
	ThreadPause NoticeType = "pause"
)

// Notice is one announcement of a watcher. It never contains the body of a message.
type Notice struct {
	Type        NoticeType `json:"type"`
	ID          int64      `json:"id,omitempty"`
	ThreadID    int64      `json:"thread_id"`
	ThreadTitle string     `json:"thread_title"`
	From        string     `json:"from,omitempty"`
	NeedsOwner  bool       `json:"needs_owner"`

	// pause is the number of the pause in its thread.
	pause int64
}

// Watch delivers notices for one target.
type Watch struct {
	s      *Store
	target WatchTarget
	token  string
	member int64
	// announced holds message ids. pauses holds the number of the announced pause by thread,
	// because a thread can be paused again.
	announced map[int64]bool
	pauses    map[int64]int64
	version   int64
	seen      bool
}

// StartWatch registers a watcher. An older watcher of the same target ends at its next check, so
// that a client which restarts its watcher never loses the new one to a leftover.
func (s *Store) StartWatch(ctx context.Context, target WatchTarget, self Process) (*Watch, error) {
	key := target.key()
	if target.Session != (SessionKey{}) {
		if err := checkSession(key); err != nil {
			return nil, err
		}
	}
	w := &Watch{s: s, target: target, token: rand.Text(), announced: map[int64]bool{}, pauses: map[int64]int64{}}
	err := s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO watchers (client, session_id, token, pid, pid_start, started_at) VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (client, session_id) DO UPDATE SET token = excluded.token, pid = excluded.pid,
				pid_start = excluded.pid_start, started_at = excluded.started_at`,
			key.Client, key.ID, w.token, self.PID, self.Start, s.now())
		return err
	})
	return w, err
}

// Close removes the registration, unless a newer watcher already has it.
func (w *Watch) Close(ctx context.Context) error {
	return w.s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM watchers WHERE token = ?", w.token)
		return err
	})
}

// Next returns what to announce now. The first call returns everything unread, later calls what this
// watcher has not announced yet. The owner also gets one notice for every pause. It is cheap while
// nothing changes, so it can be polled.
func (w *Watch) Next(ctx context.Context) ([]Notice, error) {
	// The version is read before the messages. A message that arrives in between changes it again.
	var version int64
	if err := w.s.retry(ctx, func() error {
		return w.s.db.QueryRowContext(ctx, "PRAGMA data_version").Scan(&version)
	}); err != nil {
		return nil, err
	}
	if w.seen && version == w.version {
		return nil, nil
	}
	if _, err := w.s.version(ctx); err != nil {
		return nil, err
	}

	// Look first and take the write lock only when there is something to announce.
	var fresh []Notice
	err := w.s.read(ctx, func(tx *sql.Tx) (err error) {
		fresh, err = w.pending(ctx, tx)
		return err
	})
	if err == nil && len(fresh) > 0 {
		err = w.s.write(ctx, func(tx *sql.Tx) (err error) {
			if fresh, err = w.pending(ctx, tx); err != nil {
				return err
			}
			for _, n := range fresh {
				if n.Type != NewMessage {
					continue
				}
				if _, err := tx.ExecContext(ctx, "UPDATE deliveries SET notified_at = coalesce(notified_at, ?) WHERE message_id = ? AND member_id = ?",
					w.s.now(), n.ID, w.member); err != nil {
					return err
				}
			}
			return nil
		})
	}
	if err != nil {
		return nil, err
	}
	for _, n := range fresh {
		if n.Type == ThreadPause {
			w.pauses[n.ThreadID] = n.pause
		} else {
			w.announced[n.ID] = true
		}
	}
	w.version, w.seen = version, true
	return fresh, nil
}

func (w *Watch) pending(ctx context.Context, tx *sql.Tx) ([]Notice, error) {
	key := w.target.key()
	var token string
	err := tx.QueryRowContext(ctx, "SELECT token FROM watchers WHERE client = ? AND session_id = ?", key.Client, key.ID).Scan(&token)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if token != w.token {
		return nil, ErrReplaced
	}

	var member int64
	var owner bool
	if w.target.Session != (SessionKey{}) {
		err = tx.QueryRowContext(ctx, "SELECT member_id FROM sessions WHERE client = ? AND session_id = ?", key.Client, key.ID).Scan(&member)
	} else {
		err = tx.QueryRowContext(ctx, "SELECT id, is_owner FROM members WHERE name = ?", w.target.Member).Scan(&member, &owner)
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if member != w.member {
		w.member = member
		clear(w.announced)
		clear(w.pauses)
	}

	// A pause holds back the agents and never the owner. The condition is paused_at and not the state,
	// because a thread that was closed while it was paused stays quiet.
	list, err := collect(ctx, tx, func(r *sql.Rows) (Notice, error) {
		n := Notice{Type: NewMessage}
		return n, r.Scan(&n.ID, &n.ThreadID, &n.ThreadTitle, &n.From, &n.NeedsOwner)
	}, `SELECT m.id, t.id, t.title, f.name, m.needs_owner
		FROM deliveries d
		JOIN messages m ON m.id = d.message_id
		JOIN threads t ON t.id = m.thread_id
		JOIN members f ON f.id = m.sender_id
		WHERE d.member_id = ? AND d.read_at IS NULL AND (? OR t.paused_at IS NULL) ORDER BY m.id`, member, owner)
	if err != nil {
		return nil, err
	}
	list = slices.DeleteFunc(list, func(n Notice) bool { return w.announced[n.ID] })
	if !owner {
		return list, nil
	}

	// The owner hears of every pause, also in threads the owner takes no part in.
	pauses, err := collect(ctx, tx, func(r *sql.Rows) (Notice, error) {
		n := Notice{Type: ThreadPause}
		return n, r.Scan(&n.ThreadID, &n.ThreadTitle, &n.pause)
	}, "SELECT id, title, pauses FROM threads WHERE paused_at IS NOT NULL AND done_at IS NULL ORDER BY paused_at, id")
	if err != nil {
		return nil, err
	}
	return append(list, slices.DeleteFunc(pauses, func(n Notice) bool { return w.pauses[n.ThreadID] == n.pause })...), nil
}
