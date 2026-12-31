package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// imported marks the people of a conversation that took place somewhere else. They are rows of their own
// and never the member with the same name, who did not write here. The space keeps everybody else away
// from the name, see present.
const imported = " (imported)"

// Imported says that a name belongs to an imported conversation.
func Imported(name string) bool { return strings.HasSuffix(name, imported) }

// History is a conversation from another place. A message comes after the one that it answers.
type History struct {
	Title    string
	Messages []PastMessage
}

// PastMessage is one message of it. From and To are the names in that place.
type PastMessage struct {
	From   string
	To     []string
	SentAt time.Time
	Body   string
	// Answers is the index of an earlier message in the same History, or -1.
	Answers int
}

// ImportedThread says what an import did or would do with one conversation.
type ImportedThread struct {
	// ID is 0 for a thread that would be new.
	ID           int64    `json:"id,omitempty"`
	Title        string   `json:"title"`
	Authors      []string `json:"authors"`
	MessageCount int      `json:"message_count"`
	// New counts the messages that were not in the mailbox before.
	New int `json:"new_messages"`
}

// errDry takes back what an import did.
var errDry = errors.New("only a try")

// Import stores conversations as history, all of them or nothing. Only the owner can do that. With dry it
// does the same and takes everything back.
//
// History wakes nobody: its people are no members, its deliveries count as read and its threads are done.
// A message that is there already, with the same author and text, is not stored again. New ones go into
// the thread where the others are.
func (s *Store) Import(ctx context.Context, by Member, list []History, dry bool) ([]ImportedThread, error) {
	var res []ImportedThread
	err := s.write(ctx, func(tx *sql.Tx) error {
		res = []ImportedThread{}
		if !by.Owner {
			return fail(KindRefused, "only the owner can import conversations")
		}
		known, err := importedBefore(ctx, tx)
		if err != nil {
			return err
		}
		for _, h := range list {
			t, isNew, err := s.importThread(ctx, tx, h, known)
			if err != nil {
				return err
			}
			if isNew && dry {
				t.ID = 0
			}
			res = append(res, t)
		}
		if dry {
			return errDry
		}
		return nil
	})
	if errors.Is(err, errDry) {
		err = nil
	}
	return res, err
}

type pastKey struct{ from, body string }

type place struct{ message, thread int64 }

// importedBefore finds the messages of earlier imports.
func importedBefore(ctx context.Context, tx *sql.Tx) (map[pastKey]place, error) {
	known := map[pastKey]place{}
	_, err := collect(ctx, tx, func(r *sql.Rows) (k pastKey, err error) {
		var p place
		err = r.Scan(&k.from, &k.body, &p.message, &p.thread)
		known[k] = p
		return k, err
	}, "SELECT f.name, m.body, m.id, m.thread_id FROM messages m JOIN members f ON f.id = m.sender_id WHERE f.name LIKE '%' || ?", imported)
	return known, err
}

func (s *Store) importThread(ctx context.Context, tx *sql.Tx, h History, known map[pastKey]place) (t ImportedThread, isNew bool, err error) {
	t = ImportedThread{Title: h.Title, Authors: []string{}, MessageCount: len(h.Messages)}
	places := make([]place, len(h.Messages))
	authors := map[string]bool{}
	for i, m := range h.Messages {
		from := m.From + imported
		if !authors[from] {
			authors[from] = true
			t.Authors = append(t.Authors, from)
		}
		places[i] = known[pastKey{from, m.Body}]
		if t.ID == 0 {
			t.ID = places[i].thread
		}
	}

	now := s.now()
	for i, m := range h.Messages {
		if places[i].message != 0 {
			continue
		}
		if err := checkBody(m.Body); err != nil {
			return t, isNew, err
		}
		from, err := importedMember(ctx, tx, m.From, now)
		if err != nil {
			return t, isNew, err
		}
		if t.ID == 0 {
			title, err := cleanTitle(h.Title)
			if err != nil {
				return t, isNew, err
			}
			isNew = true
			if err := tx.QueryRowContext(ctx, "INSERT INTO threads (title, created_by, created_at, done_at) VALUES (?, ?, ?, ?) RETURNING id",
				title, from, m.SentAt.UnixMilli(), now).Scan(&t.ID); err != nil {
				return t, isNew, err
			}
		}
		// An answer is always in the thread of the message that it answers.
		p, reply := place{thread: t.ID}, int64(0)
		if m.Answers >= 0 {
			p.thread, reply = places[m.Answers].thread, places[m.Answers].message
		}
		if err := tx.QueryRowContext(ctx, `INSERT INTO messages (thread_id, sender_id, reply_to, body, created_at)
			VALUES (?, ?, nullif(?, 0), ?, ?) RETURNING id`, p.thread, from, reply, m.Body, m.SentAt.UnixMilli()).Scan(&p.message); err != nil {
			return t, isNew, err
		}
		people := []int64{from}
		for _, name := range m.To {
			to, err := importedMember(ctx, tx, name, now)
			if err != nil {
				return t, isNew, err
			}
			people = append(people, to)
			if _, err := tx.ExecContext(ctx, "INSERT INTO deliveries (message_id, member_id, read_at) VALUES (?, ?, ?) ON CONFLICT DO NOTHING",
				p.message, to, now); err != nil {
				return t, isNew, err
			}
		}
		for _, id := range people {
			if _, err := tx.ExecContext(ctx, "INSERT INTO participants (thread_id, member_id, joined_at) VALUES (?, ?, ?) ON CONFLICT DO NOTHING",
				p.thread, id, m.SentAt.UnixMilli()); err != nil {
				return t, isNew, err
			}
		}
		// The owner may have opened the thread again. History does not count towards its limit.
		if _, err := tx.ExecContext(ctx, "UPDATE threads SET limit_from = ? WHERE id = ?", p.message, p.thread); err != nil {
			return t, isNew, err
		}
		places[i], known[pastKey{m.From + imported, m.Body}] = p, p
		t.New++
	}
	return t, isNew, nil
}

// importedMember returns the row of a name from another place and creates it when needed.
func importedMember(ctx context.Context, tx *sql.Tx, name string, now int64) (id int64, err error) {
	err = tx.QueryRowContext(ctx, `INSERT INTO members (name, created_at) VALUES (?, ?)
		ON CONFLICT (name) DO UPDATE SET name = excluded.name RETURNING id`, name+imported, now).Scan(&id)
	return id, err
}
