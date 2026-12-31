package store

import (
	"context"
	"database/sql"
	"fmt"
)

// Delete removes a thread with its messages and their delivery state for good. Only the owner can do
// that. With dry it checks everything and removes nothing. It returns the thread as it was.
//
// A trigger protects every message from deletion. It is taken away and put back inside the same
// transaction, so no other process ever sees a database without it. The format of the database stays
// the same that way and older programs that still run keep working with it.
func (s *Store) Delete(ctx context.Context, m Member, id int64, dry bool) (Thread, error) {
	t, _, err := s.delete(ctx, m, id, func(Thread) bool { return !dry })
	return t, err
}

// DeleteShown deletes a thread that somebody saw before confirming. When it is different by now it
// stays and the result is the thread as it is.
func (s *Store) DeleteShown(ctx context.Context, m Member, shown Thread) (t Thread, deleted bool, err error) {
	return s.delete(ctx, m, shown.ID, func(t Thread) bool { return sameThread(t, shown) })
}

func (s *Store) delete(ctx context.Context, m Member, id int64, wanted func(Thread) bool) (t Thread, deleted bool, err error) {
	err = s.write(ctx, func(tx *sql.Tx) (err error) {
		deleted = false
		if t, err = threadByID(ctx, tx, id); err != nil {
			return err
		}
		if !m.Owner {
			return fail(KindRefused, "only the owner can delete thread t%d", id)
		}
		if deleted = wanted(t); !deleted {
			return nil
		}
		return deleteThreads(ctx, tx, []Thread{t})
	})
	deleted = deleted && err == nil
	if deleted {
		s.emptyLog(ctx)
	}
	return t, deleted, err
}

func deleteThreads(ctx context.Context, tx *sql.Tx, threads []Thread) error {
	const name = "messages_never_go"
	var trigger string
	if err := tx.QueryRowContext(ctx, "SELECT sql FROM sqlite_master WHERE type = 'trigger' AND name = ?", name).Scan(&trigger); err != nil {
		return fmt.Errorf("find the protection of the messages: %w", err)
	}
	// SQLite looks for an answer to every deleted message. Without the index each look reads all
	// messages. It exists only inside this transaction too.
	for _, q := range []string{"DROP TRIGGER " + name, "CREATE INDEX messages_answers ON messages (reply_to)"} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	for _, t := range threads {
		for _, q := range []string{
			"DELETE FROM deliveries WHERE message_id IN (SELECT id FROM messages WHERE thread_id = ?)",
			"DELETE FROM messages WHERE thread_id = ?",
			"DELETE FROM participants WHERE thread_id = ?",
			"DELETE FROM threads WHERE id = ?",
		} {
			if _, err := tx.ExecContext(ctx, q, t.ID); err != nil {
				return err
			}
		}
	}
	for _, q := range []string{"DROP INDEX messages_answers", trigger} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

// emptyLog removes deleted text from the write-ahead log too. When others are reading it stays there
// until the log is used again, which is no reason to fail.
func (s *Store) emptyLog(ctx context.Context) {
	_, _ = s.db.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
}

// missing explains why there is no message or thread with this number. The numbers are never used
// again, so one that was given out before belongs to something that was deleted.
func missing(ctx context.Context, q querier, table string, id int64) error {
	what, name := "message", fmt.Sprintf("m%d", id)
	if table == "threads" {
		what, name = "thread", fmt.Sprintf("t%d", id)
	}
	var last int64
	err := q.QueryRowContext(ctx, "SELECT coalesce(max(seq), 0) FROM sqlite_sequence WHERE name = ?", table).Scan(&last)
	if err != nil {
		return err
	}
	if id > 0 && id <= last {
		return fail(KindNotFound, "%s %s was deleted by the owner", what, name)
	}
	return fail(KindNotFound, "there is no %s %s", what, name)
}
