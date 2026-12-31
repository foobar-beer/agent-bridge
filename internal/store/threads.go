package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// ThreadState is open, paused or done.
type ThreadState string

// The thread states. They are part of the JSON output and stay stable.
const (
	ThreadOpen   ThreadState = "open"
	ThreadPaused ThreadState = "paused"
	ThreadDone   ThreadState = "done"
)

func stateOf(paused, done sql.NullInt64) ThreadState {
	switch {
	case done.Valid:
		return ThreadDone
	case paused.Valid:
		return ThreadPaused
	}
	return ThreadOpen
}

// Thread is a conversation.
type Thread struct {
	ID           int64       `json:"id"`
	Title        string      `json:"title"`
	State        ThreadState `json:"state"`
	CreatedAt    time.Time   `json:"created_at"`
	LastAt       time.Time   `json:"last_message_at"`
	MessageCount int         `json:"message_count"`
	Participants []string    `json:"participants"`
}

// ThreadDetail is a thread with all of its messages.
type ThreadDetail struct {
	Thread
	Messages []Message `json:"messages"`
}

const threadColumns = `SELECT t.id, t.title, t.paused_at, t.done_at, t.created_at,
	(SELECT count(*) FROM messages m WHERE m.thread_id = t.id),
	(SELECT max(m.created_at) FROM messages m WHERE m.thread_id = t.id) FROM threads t `

func scanThread(row interface{ Scan(...any) error }) (Thread, error) {
	var t Thread
	var paused, done, last sql.NullInt64
	var created int64
	err := row.Scan(&t.ID, &t.Title, &paused, &done, &created, &t.MessageCount, &last)
	t.State, t.CreatedAt, t.LastAt = stateOf(paused, done), toTime(created), toTime(last.Int64)
	return t, err
}

func threadByID(ctx context.Context, q querier, id int64) (Thread, error) {
	t, err := scanThread(q.QueryRowContext(ctx, threadColumns+"WHERE t.id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return t, fail(KindNotFound, "there is no thread t%d", id)
	}
	if err != nil {
		return t, err
	}
	t.Participants, err = participants(ctx, q, id)
	return t, err
}

func participants(ctx context.Context, q querier, id int64) ([]string, error) {
	return collect(ctx, q, func(r *sql.Rows) (name string, err error) { return name, r.Scan(&name) },
		"SELECT m.name FROM participants p JOIN members m ON m.id = p.member_id WHERE p.thread_id = ? ORDER BY m.name", id)
}

// Threads lists the threads a member takes part in, or every thread when member is nil. The most
// recent one comes first.
func (s *Store) Threads(ctx context.Context, member *Member) ([]Thread, error) {
	var list []Thread
	err := s.read(ctx, func(tx *sql.Tx) (err error) {
		scan := func(r *sql.Rows) (Thread, error) { return scanThread(r) }
		const order = "ORDER BY 7 DESC, t.id DESC"
		if member == nil {
			list, err = collect(ctx, tx, scan, threadColumns+order)
		} else {
			list, err = collect(ctx, tx, scan, threadColumns+"WHERE t.id IN (SELECT thread_id FROM participants WHERE member_id = ?) "+order, member.ID)
		}
		for i := 0; err == nil && i < len(list); i++ {
			list[i].Participants, err = participants(ctx, tx, list[i].ID)
		}
		return err
	})
	return list, err
}

// ThreadStatus is a thread as one member sees it.
type ThreadStatus struct {
	Thread
	// Joined says that the member takes part in the thread.
	Joined bool
	// Unread counts the messages for the member that it has not read.
	Unread int
	// NeedsOwner says that a message for the member waits for the owner. An acknowledgement, a later
	// message of the member and closing the thread settle it. Reading alone does not.
	NeedsOwner bool
}

// Overview lists every thread the way m sees it, the most recent one first.
func (s *Store) Overview(ctx context.Context, m Member) ([]ThreadStatus, error) {
	// The program may run for days while a newer one can migrate the database.
	if _, err := s.version(ctx); err != nil {
		return nil, err
	}
	var list []ThreadStatus
	err := s.read(ctx, func(tx *sql.Tx) (err error) {
		list, err = collect(ctx, tx, func(r *sql.Rows) (v ThreadStatus, err error) {
			v.Thread, err = scanThread(extra{r, []any{&v.Joined, &v.Unread, &v.NeedsOwner}})
			return v, err
		}, `SELECT t.id, t.title, t.paused_at, t.done_at, t.created_at, c.messages, c.last,
				EXISTS (SELECT 1 FROM participants p WHERE p.thread_id = t.id AND p.member_id = ?1),
				coalesce(d.unread, 0),
				t.done_at IS NULL AND coalesce(d.needs, 0) > coalesce(c.own, 0)
			FROM threads t
			JOIN (SELECT thread_id, count(*) messages, max(created_at) last, max(CASE WHEN sender_id = ?1 THEN id END) own
				FROM messages GROUP BY thread_id) c ON c.thread_id = t.id
			LEFT JOIN (SELECT m.thread_id, sum(d.read_at IS NULL) unread, max(CASE WHEN m.needs_owner AND d.acked_at IS NULL THEN m.id END) needs
				FROM deliveries d JOIN messages m ON m.id = d.message_id
				WHERE d.member_id = ?1 GROUP BY m.thread_id) d ON d.thread_id = t.id
			ORDER BY c.last DESC, t.id DESC`, m.ID)
		if err != nil {
			return err
		}
		type part struct {
			thread int64
			name   string
		}
		parts, err := collect(ctx, tx, func(r *sql.Rows) (v part, err error) { return v, r.Scan(&v.thread, &v.name) },
			"SELECT p.thread_id, m.name FROM participants p JOIN members m ON m.id = p.member_id ORDER BY m.name")
		names := map[int64][]string{}
		for _, p := range parts {
			names[p.thread] = append(names[p.thread], p.name)
		}
		for i := range list {
			list[i].Participants = names[list[i].ID]
		}
		return err
	})
	return list, err
}

// extra scans the columns after those of a thread.
type extra struct {
	row  *sql.Rows
	more []any
}

func (e extra) Scan(dest ...any) error { return e.row.Scan(append(dest, e.more...)...) }

// Thread returns one thread with its messages. It marks nothing as read.
func (s *Store) Thread(ctx context.Context, id int64) (ThreadDetail, error) {
	var d ThreadDetail
	err := s.read(ctx, func(tx *sql.Tx) (err error) {
		if d.Thread, err = threadByID(ctx, tx, id); err != nil {
			return err
		}
		d.Messages, err = messages(ctx, tx, "m.thread_id = ?", id)
		return err
	})
	return d, err
}

// Enter makes the owner a participant without a message. Later messages are delivered to the owner,
// earlier ones are not. Everybody else becomes a participant by writing or by being addressed.
func (s *Store) Enter(ctx context.Context, m Member, id int64) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		if _, err := threadByID(ctx, tx, id); err != nil {
			return err
		}
		if !m.Owner {
			return fail(KindRefused, "only the owner can join thread t%d without writing in it", id)
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO participants (thread_id, member_id, joined_at) VALUES (?, ?, ?) ON CONFLICT DO NOTHING", id, m.ID, s.now())
		return err
	})
}

// Finish marks a thread as done. A participant can do that, but only the owner can close a paused
// thread, so that closing does not become a way around the pause.
func (s *Store) Finish(ctx context.Context, m Member, id int64) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		t, err := threadByID(ctx, tx, id)
		if err != nil {
			return err
		}
		if !m.Owner {
			if t.State == ThreadPaused {
				return fail(KindRefused, "thread t%d is paused, only the owner can close or continue it", id)
			}
			var member bool
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM participants WHERE thread_id = ? AND member_id = ?)", id, m.ID).Scan(&member); err != nil {
				return err
			}
			if !member {
				return fail(KindRefused, "%s does not take part in thread t%d", m.Name, id)
			}
		}
		_, err = tx.ExecContext(ctx, "UPDATE threads SET done_at = coalesce(done_at, ?) WHERE id = ?", s.now(), id)
		return err
	})
}

// Continue opens a paused or finished thread again and starts the count of the limit from zero. Only
// the owner can do that.
func (s *Store) Continue(ctx context.Context, m Member, id int64) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		if _, err := threadByID(ctx, tx, id); err != nil {
			return err
		}
		if !m.Owner {
			return fail(KindRefused, "only the owner can continue thread t%d", id)
		}
		var last int64
		if err := tx.QueryRowContext(ctx, "SELECT coalesce(max(id), 0) FROM messages").Scan(&last); err != nil {
			return err
		}
		return resume(ctx, tx, id, last)
	})
}

func resume(ctx context.Context, tx *sql.Tx, id, limitFrom int64) error {
	_, err := tx.ExecContext(ctx, "UPDATE threads SET paused_at = NULL, done_at = NULL, limit_from = ? WHERE id = ?", limitFrom, id)
	return err
}
