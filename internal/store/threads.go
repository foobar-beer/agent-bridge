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
