package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"
)

// Message is a stored message.
type Message struct {
	ID          int64       `json:"id"`
	ThreadID    int64       `json:"thread_id"`
	ThreadTitle string      `json:"thread_title"`
	ThreadState ThreadState `json:"thread_state"`
	From        string      `json:"from"`
	ReplyTo     int64       `json:"reply_to,omitempty"`
	NeedsOwner  bool        `json:"needs_owner"`
	SentAt      time.Time   `json:"sent_at"`
	Body        string      `json:"body"`
	Deliveries  []Delivery  `json:"deliveries"`
}

// Delivery is the state of a message for one recipient.
type Delivery struct {
	To         string     `json:"to"`
	NotifiedAt *time.Time `json:"notified_at"`
	ReadAt     *time.Time `json:"read_at"`
	AckedAt    *time.Time `json:"acked_at"`
}

// SendRequest is a new message. Without ThreadID and ReplyTo it starts a thread and needs Title and
// To. Otherwise To adds participants to the thread. An agent that names the title of an unfinished
// thread it takes part in writes into that one, unless New is set.
type SendRequest struct {
	From     Member
	ThreadID int64
	ReplyTo  int64
	Title    string
	New      bool
	To       []string
	// Everybody adds all members at the time of sending, without the owner and those in Except.
	Everybody  bool
	Except     []string
	Body       string
	NeedsOwner bool
}

// SendResult describes the stored message.
type SendResult struct {
	ID          int64       `json:"id"`
	ThreadID    int64       `json:"thread_id"`
	ThreadTitle string      `json:"thread_title"`
	ThreadState ThreadState `json:"thread_state"`
	To          []string    `json:"to"`
	// Existing says that the title led the message into a thread that was there before.
	Existing bool `json:"existing_thread,omitempty"`
}

// Send stores a message for every other participant of the thread.
func (s *Store) Send(ctx context.Context, req SendRequest) (SendResult, error) {
	if err := checkBody(req.Body); err != nil {
		return SendResult{}, err
	}
	var res SendResult
	err := s.write(ctx, func(tx *sql.Tx) (err error) {
		res, err = s.send(ctx, tx, req)
		return err
	})
	return res, err
}

func (s *Store) send(ctx context.Context, tx *sql.Tx, req SendRequest) (SendResult, error) {
	now := s.now()
	var none SendResult

	// The recipients come first, so that a misspelled name creates nothing.
	added := []Member{req.From}
	if req.Everybody {
		names, err := collect(ctx, tx, func(r *sql.Rows) (name string, err error) { return name, r.Scan(&name) },
			"SELECT m.name FROM members m WHERE m.is_owner = 0 AND m.id <> ? AND "+present+" ORDER BY m.name", req.From.ID)
		if err != nil {
			return none, err
		}
		req.To = slices.Concat(req.To, slices.DeleteFunc(names, func(name string) bool { return slices.Contains(req.Except, name) }))
	}
	for _, name := range req.To {
		m, err := memberByName(ctx, tx, name)
		if err != nil {
			return none, err
		}
		if m.ID == req.From.ID {
			return none, fail(KindInvalid, "%s cannot send a message to itself", name)
		}
		added = append(added, m)
	}

	if req.ReplyTo != 0 {
		var threadID int64
		err := tx.QueryRowContext(ctx, "SELECT thread_id FROM messages WHERE id = ?", req.ReplyTo).Scan(&threadID)
		if errors.Is(err, sql.ErrNoRows) {
			return none, missing(ctx, tx, "messages", req.ReplyTo)
		}
		if err != nil {
			return none, err
		}
		if req.ThreadID != 0 && req.ThreadID != threadID {
			return none, fail(KindInvalid, "message m%d belongs to thread t%d", req.ReplyTo, threadID)
		}
		req.ThreadID = threadID
	}

	existing := false
	if req.ThreadID == 0 && !req.From.Owner {
		id, err := unfinished(ctx, tx, req.From, req.Title, req.New)
		switch {
		case err != nil:
			return none, err
		case req.New && id != 0:
			return none, fail(KindRefused, "thread t%d has this title and is paused, only the owner can continue it", id)
		}
		req.ThreadID, existing = id, id != 0
	}

	var t Thread
	if req.ThreadID == 0 {
		title, err := cleanTitle(req.Title)
		if err != nil {
			return none, err
		}
		if len(added) == 1 {
			return none, fail(KindInvalid, "a new thread needs at least one recipient")
		}
		t = Thread{Title: title, State: ThreadOpen}
		if err := tx.QueryRowContext(ctx, "INSERT INTO threads (title, created_by, created_at) VALUES (?, ?, ?) RETURNING id",
			title, req.From.ID, now).Scan(&t.ID); err != nil {
			return none, err
		}
	} else {
		var err error
		if t, err = threadByID(ctx, tx, req.ThreadID); err != nil {
			return none, err
		}
		if t.State == ThreadDone && !req.From.Owner {
			return none, fail(KindRefused, "thread t%d is done, start a new one", t.ID)
		}
	}

	for _, m := range added {
		if _, err := tx.ExecContext(ctx, "INSERT INTO participants (thread_id, member_id, joined_at) VALUES (?, ?, ?) ON CONFLICT DO NOTHING",
			t.ID, m.ID, now); err != nil {
			return none, err
		}
	}

	res := SendResult{ThreadID: t.ID, ThreadTitle: t.Title, Existing: existing}
	err := tx.QueryRowContext(ctx, `INSERT INTO messages (thread_id, sender_id, reply_to, body, needs_owner, created_at)
		VALUES (?, ?, nullif(?, 0), ?, ?, ?) RETURNING id`,
		t.ID, req.From.ID, req.ReplyTo, req.Body, req.NeedsOwner, now).Scan(&res.ID)
	if err != nil {
		return none, err
	}

	// A message that needs the owner reaches the owner, who does not become a participant by that.
	res.To, err = collect(ctx, tx, func(r *sql.Rows) (name string, err error) { return name, r.Scan(&name) },
		`SELECT m.name FROM members m WHERE m.id <> ?1 AND `+present+` AND
			(m.id IN (SELECT member_id FROM participants WHERE thread_id = ?2) OR (?3 AND m.is_owner)) ORDER BY m.name`,
		req.From.ID, t.ID, req.NeedsOwner)
	if err != nil {
		return none, err
	}
	if len(res.To) == 0 {
		return none, fail(KindInvalid, "nobody else takes part in thread t%d, add a recipient", t.ID)
	}
	for _, name := range res.To {
		if _, err := tx.ExecContext(ctx, "INSERT INTO deliveries (message_id, member_id) SELECT ?, id FROM members WHERE name = ?", res.ID, name); err != nil {
			return none, err
		}
	}

	res.ThreadState, err = s.applyLimit(ctx, tx, t, req.From, res.ID, now)
	return res, err
}

// unfinished returns the newest thread with this title that m takes part in and that is not done, or 0.
// With paused it looks only at those that are paused.
// Agents tend to start a thread for every message about the same topic. That splits the topic and would
// also lead around a pause.
func unfinished(ctx context.Context, tx *sql.Tx, m Member, title string, paused bool) (int64, error) {
	title, err := cleanTitle(title)
	if err != nil {
		return 0, err
	}
	list, err := collect(ctx, tx, func(r *sql.Rows) (t Thread, err error) { return t, r.Scan(&t.ID, &t.Title) },
		`SELECT t.id, t.title FROM threads t JOIN participants p ON p.thread_id = t.id
			WHERE p.member_id = ? AND t.done_at IS NULL AND (t.paused_at IS NOT NULL OR NOT ?) ORDER BY t.id DESC`, m.ID, paused)
	// SQLite ignores the letter case only in ASCII.
	if i := slices.IndexFunc(list, func(t Thread) bool { return strings.EqualFold(t.Title, title) }); i >= 0 {
		return list[i].ID, err
	}
	return 0, err
}

// applyLimit is the runaway protection. A message from the owner continues the thread and starts the
// count again. Any other message counts. The one that reaches the limit pauses the thread.
func (s *Store) applyLimit(ctx context.Context, tx *sql.Tx, t Thread, from Member, messageID, now int64) (ThreadState, error) {
	if from.Owner {
		return ThreadOpen, resume(ctx, tx, t.ID, messageID)
	}
	limit := s.opt.Config.Pause
	if t.State != ThreadOpen || !limit.Enabled {
		return t.State, nil
	}
	var count int
	err := tx.QueryRowContext(ctx, `SELECT count(*) FROM messages m JOIN threads t ON t.id = m.thread_id
		WHERE t.id = ? AND m.id > t.limit_from AND m.created_at > ?`, t.ID, now-limit.Window.Milliseconds()).Scan(&count)
	if err != nil || count < limit.Messages {
		return ThreadOpen, err
	}
	_, err = tx.ExecContext(ctx, "UPDATE threads SET paused_at = ?, pauses = pauses + 1 WHERE id = ?", now, t.ID)
	return ThreadPaused, err
}

// InboxItem is a received message without its body.
type InboxItem struct {
	ID          int64       `json:"id"`
	ThreadID    int64       `json:"thread_id"`
	ThreadTitle string      `json:"thread_title"`
	ThreadState ThreadState `json:"thread_state"`
	From        string      `json:"from"`
	NeedsOwner  bool        `json:"needs_owner"`
	SentAt      time.Time   `json:"sent_at"`
	ReadAt      *time.Time  `json:"read_at"`
	AckedAt     *time.Time  `json:"acked_at"`
}

// Inbox lists the unread messages of a member, or all of them, oldest first. Paused threads are
// included: a pause stops the waking, it hides nothing.
func (s *Store) Inbox(ctx context.Context, m Member, all bool) ([]InboxItem, error) {
	var list []InboxItem
	var last int64
	var held []int64
	err := s.read(ctx, func(tx *sql.Tx) (err error) {
		if last, held, err = lookedAt(ctx, tx, m.ID); err != nil {
			return err
		}
		list, err = collect(ctx, tx, func(r *sql.Rows) (InboxItem, error) {
			var (
				v                        InboxItem
				paused, done, read, acks sql.NullInt64
				sent                     int64
			)
			err := r.Scan(&v.ID, &v.ThreadID, &v.ThreadTitle, &paused, &done, &v.From, &v.NeedsOwner, &sent, &read, &acks)
			v.ThreadState, v.SentAt, v.ReadAt, v.AckedAt = stateOf(paused, done), toTime(sent), toTimePtr(read), toTimePtr(acks)
			return v, err
		}, `SELECT m.id, t.id, t.title, t.paused_at, t.done_at, f.name, m.needs_owner, m.created_at, d.read_at, d.acked_at
			FROM deliveries d
			JOIN messages m ON m.id = d.message_id
			JOIN threads t ON t.id = m.thread_id
			JOIN members f ON f.id = m.sender_id
			WHERE d.member_id = ? AND (? OR d.read_at IS NULL) ORDER BY m.id`, m.ID, all)
		return err
	})
	if err == nil {
		// The next message may cause a ping again. The list matters more than a failure here.
		_ = s.updateWake(ctx, m.Name, func(v *wakeState) {
			v.Looked, v.Held = max(v.Looked, last), held
			v.react()
		})
	}
	return list, err
}

// Read returns messages and marks those that were sent to m as read. When one of them does not
// exist, nothing is marked.
func (s *Store) Read(ctx context.Context, m Member, ids []int64) ([]Message, error) {
	var list []Message
	err := s.write(ctx, func(tx *sql.Tx) error {
		list = nil
		for _, id := range ids {
			if _, err := tx.ExecContext(ctx, "UPDATE deliveries SET read_at = ? WHERE message_id = ? AND member_id = ? AND read_at IS NULL",
				s.now(), id, m.ID); err != nil {
				return err
			}
			found, err := messages(ctx, tx, "m.id = ?", id)
			if err != nil {
				return err
			}
			if len(found) == 0 {
				return missing(ctx, tx, "messages", id)
			}
			list = append(list, found...)
		}
		return nil
	})
	if err == nil {
		s.reacted(ctx, m)
	}
	return list, err
}

// Ack records that m took care of the messages, which includes having read them. When one of them
// was not sent to m, nothing is recorded.
func (s *Store) Ack(ctx context.Context, m Member, ids []int64) error {
	err := s.write(ctx, func(tx *sql.Tx) error {
		for _, id := range ids {
			res, err := tx.ExecContext(ctx, `UPDATE deliveries SET read_at = coalesce(read_at, ?1), acked_at = coalesce(acked_at, ?1)
				WHERE message_id = ?2 AND member_id = ?3`, s.now(), id, m.ID)
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err != nil {
				return err
			} else if n == 0 {
				var exists bool
				if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM messages WHERE id = ?)", id).Scan(&exists); err != nil {
					return err
				}
				if !exists {
					return missing(ctx, tx, "messages", id)
				}
				return fail(KindNotFound, "no message m%d was sent to %s", id, m.Name)
			}
		}
		return nil
	})
	if err == nil {
		s.reacted(ctx, m)
	}
	return err
}

// reacted records that a member read or acknowledged mail. Unlike the inbox this does not show that it
// knows about the other messages.
func (s *Store) reacted(ctx context.Context, m Member) {
	_ = s.updateWake(ctx, m.Name, (*wakeState).react)
}

// messages loads messages with their deliveries. where is a condition on the message m.
func messages(ctx context.Context, q querier, where string, arg any) ([]Message, error) {
	list, err := collect(ctx, q, func(r *sql.Rows) (Message, error) {
		v := Message{Deliveries: []Delivery{}}
		var paused, done, reply sql.NullInt64
		var sent int64
		err := r.Scan(&v.ID, &v.ThreadID, &v.ThreadTitle, &paused, &done, &v.From, &reply, &v.NeedsOwner, &sent, &v.Body)
		v.ThreadState, v.ReplyTo, v.SentAt = stateOf(paused, done), reply.Int64, toTime(sent)
		return v, err
	}, `SELECT m.id, t.id, t.title, t.paused_at, t.done_at, f.name, m.reply_to, m.needs_owner, m.created_at, m.body
		FROM messages m JOIN threads t ON t.id = m.thread_id JOIN members f ON f.id = m.sender_id
		WHERE `+where+` ORDER BY m.id`, arg)
	if err != nil {
		return nil, err
	}

	type row struct {
		messageID int64
		delivery  Delivery
	}
	deliveries, err := collect(ctx, q, func(r *sql.Rows) (row, error) {
		var v row
		var notified, read, acked sql.NullInt64
		err := r.Scan(&v.messageID, &v.delivery.To, &notified, &read, &acked)
		v.delivery.NotifiedAt, v.delivery.ReadAt, v.delivery.AckedAt = toTimePtr(notified), toTimePtr(read), toTimePtr(acked)
		return v, err
	}, `SELECT m.id, r.name, d.notified_at, d.read_at, d.acked_at
		FROM messages m JOIN deliveries d ON d.message_id = m.id JOIN members r ON r.id = d.member_id
		WHERE `+where+` ORDER BY m.id, r.name`, arg)
	if err != nil {
		return nil, err
	}
	for _, d := range deliveries {
		i, ok := slices.BinarySearchFunc(list, d.messageID, func(m Message, id int64) int { return int(m.ID - id) })
		if ok {
			list[i].Deliveries = append(list[i].Deliveries, d.delivery)
		}
	}
	return list, nil
}
