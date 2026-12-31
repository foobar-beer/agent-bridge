package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
)

// A member that was removed but still appears in conversations keeps its row under a name such as
// "beta (removed)". No member can take or address a name with a space, so the row is out of the way
// and the old name is free. The format of the database stays the same that way.
const present = "instr(m.name, ' ') = 0"

// RemoveRequest says who has to go.
type RemoveRequest struct {
	// Name is one member. Without it every member whose session is away goes, unless a ping wakes it.
	Name string
	// WithThreads also deletes every thread the members take part in.
	WithThreads bool
	// Confirmed also does what needs a confirmation: deleting threads, giving up unread messages and
	// removing a member whose session may still be live.
	Confirmed bool
	// Dry changes nothing.
	Dry bool
	// Shown is what somebody saw before confirming. When anything is different by now, nothing is
	// changed and the result says what would go instead.
	Shown *Removal
}

// RemovedMember is a member as it was.
type RemovedMember struct {
	// ID tells a member from an earlier one with the same name.
	ID       int64    `json:"-"`
	Name     string   `json:"name"`
	Presence Presence `json:"presence"`
	Unread   int      `json:"unread"`
	// Ping is not off when a ping is deleted with the member, PingProposed says the same of a proposal.
	Ping         PingStatus `json:"ping"`
	PingProposed bool       `json:"ping_proposed"`
}

// Removal is what a request removes.
type Removal struct {
	// Removed is false when nothing was changed.
	Removed bool            `json:"removed"`
	Members []RemovedMember `json:"members"`
	// Threads are the ones that members take part in. They are deleted only with WithThreads.
	Threads []Thread `json:"threads"`
	// Pinged are members that are away and stay all the same, because a ping still wakes them.
	Pinged []string `json:"kept_with_ping,omitempty"`
}

// NeedsConfirmation says that more than an unused name would be lost.
func (r Removal) NeedsConfirmation(withThreads bool) bool {
	return withThreads && len(r.Threads) > 0 || slices.ContainsFunc(r.Members, func(m RemovedMember) bool {
		return m.Unread > 0 || m.Presence == Live || m.Presence == Unknown || m.Ping != PingOff || m.PingProposed
	})
}

func (r Removal) equal(o Removal) bool {
	return slices.Equal(r.Members, o.Members) && slices.EqualFunc(r.Threads, o.Threads, sameThread)
}

// sameThread says that a thread is still what it was. A single message is never deleted, so an equal
// number means the same messages.
func sameThread(a, b Thread) bool {
	return a.ID == b.ID && a.MessageCount == b.MessageCount && slices.Equal(a.Participants, b.Participants)
}

// Remove takes members out of the mailbox. Only the owner can do that. When a confirmation is needed
// and missing it changes nothing and returns what would go.
func (s *Store) Remove(ctx context.Context, by Member, req RemoveRequest) (Removal, error) {
	var res Removal
	err := s.writeChecked(ctx, func(tx *sql.Tx, presence func(Process) (Presence, error)) error {
		res = Removal{Members: []RemovedMember{}, Threads: []Thread{}}
		if !by.Owner {
			return fail(KindRefused, "only the owner can remove a member")
		}

		type candidate struct {
			id      int64
			name    string
			owner   bool
			bound   bool
			process Process
			session SessionKey
			unread  int
			// Its watchers: the one of its session and the one that names it.
			watchers [2]struct {
				pid   sql.NullInt64
				start sql.NullString
			}
		}
		found, err := collect(ctx, tx, func(r *sql.Rows) (v candidate, err error) {
			return v, r.Scan(&v.id, &v.name, &v.owner, &v.bound, &v.process.PID, &v.process.Start, &v.session.Client, &v.session.ID, &v.unread,
				&v.watchers[0].pid, &v.watchers[0].start, &v.watchers[1].pid, &v.watchers[1].start)
		}, `SELECT m.id, m.name, m.is_owner, s.member_id IS NOT NULL, coalesce(s.pid, 0), coalesce(s.pid_start, ''),
				coalesce(s.client, ''), coalesce(s.session_id, ''),
				(SELECT count(*) FROM deliveries d WHERE d.member_id = m.id AND d.read_at IS NULL),
				w.pid, w.pid_start, n.pid, n.pid_start
			FROM members m LEFT JOIN sessions s ON s.member_id = m.id
			LEFT JOIN watchers w ON w.client = s.client AND w.session_id = s.session_id
			LEFT JOIN watchers n ON n.client = '' AND n.session_id = m.name
			WHERE `+present+` AND (m.name = ?1 OR (?1 = '' AND m.is_owner = 0 AND s.member_id IS NOT NULL)) ORDER BY m.name`, req.Name)
		if err != nil {
			return err
		}
		if req.Name != "" && len(found) == 0 {
			return fail(KindNotFound, "there is no member named %q", req.Name)
		}

		for _, c := range found {
			if c.owner {
				return fail(KindRefused, "%s is the owner and cannot be removed", c.name)
			}
			state := NoSession
			if c.bound {
				if state, err = presence(c.process); err != nil {
					return err
				}
			}
			// Whoever has a running watcher is still there, whatever became of the recorded process.
			for _, w := range c.watchers {
				if !w.pid.Valid {
					continue
				}
				p, err := presence(Process{int(w.pid.Int64), w.start.String})
				if err != nil {
					return err
				}
				if p == Live || p == Unknown && state != Live {
					state = p
				}
			}
			if req.Name == "" && (state == Live || state == Unknown) {
				continue
			}
			ping, proposed := s.pingToLose(c.name, c.session)
			if req.Name == "" && ping == PingActive {
				res.Pinged = append(res.Pinged, c.name)
				continue
			}
			res.Members = append(res.Members, RemovedMember{c.id, c.name, state, c.unread, ping, proposed})
		}

		threads := map[int64]bool{}
		for _, m := range res.Members {
			list, err := collect(ctx, tx, func(r *sql.Rows) (v int64, err error) { return v, r.Scan(&v) },
				"SELECT thread_id FROM participants WHERE member_id = ? ORDER BY thread_id", m.ID)
			if err != nil {
				return err
			}
			for _, v := range list {
				if threads[v] {
					continue
				}
				threads[v] = true
				t, err := threadByID(ctx, tx, v)
				if err != nil {
					return err
				}
				res.Threads = append(res.Threads, t)
			}
		}
		slices.SortFunc(res.Threads, func(a, b Thread) int { return int(a.ID - b.ID) })

		if len(res.Members) == 0 || req.Dry || !req.Confirmed && res.NeedsConfirmation(req.WithThreads) {
			return nil
		}
		if req.Shown != nil && !res.equal(*req.Shown) {
			return nil
		}
		if req.WithThreads {
			if err := deleteThreads(ctx, tx, res.Threads); err != nil {
				return err
			}
		}
		for _, m := range res.Members {
			if err := removeMember(ctx, tx, m.ID, m.Name); err != nil {
				return err
			}
			// Before the commit, so that a new member with the name never inherits a ping.
			if err := s.dropWake(m.Name); err != nil {
				return err
			}
		}
		res.Removed = true
		return nil
	})
	if err == nil && res.Removed && req.WithThreads {
		s.emptyLog(ctx)
	}
	return res, err
}

func removeMember(ctx context.Context, tx *sql.Tx, id int64, name string) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE member_id = ?", id); err != nil {
		return err
	}
	// A watcher that names the member would go on with whoever gets the name next. Without its row it
	// ends at its next check. A watcher of a session stays, because the session can join again.
	if _, err := tx.ExecContext(ctx, "DELETE FROM watchers WHERE client = '' AND session_id = ?", name); err != nil {
		return err
	}
	var used bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM participants WHERE member_id = ?1)
		OR EXISTS (SELECT 1 FROM messages WHERE sender_id = ?1) OR EXISTS (SELECT 1 FROM deliveries WHERE member_id = ?1)
		OR EXISTS (SELECT 1 FROM threads WHERE created_by = ?1)`, id).Scan(&used); err != nil {
		return err
	}
	if !used {
		_, err := tx.ExecContext(ctx, "DELETE FROM members WHERE id = ?", id)
		return err
	}
	for n := 1; ; n++ {
		old := name + " (removed)"
		if n > 1 {
			old = fmt.Sprintf("%s (removed %d)", name, n)
		}
		var taken bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM members WHERE name = ?)", old).Scan(&taken); err != nil {
			return err
		}
		if !taken {
			_, err := tx.ExecContext(ctx, "UPDATE members SET name = ? WHERE id = ?", old, id)
			return err
		}
	}
}

// OnlyInHistory says that a participant or a sender is no member: it was removed or imported. No message
// reaches it.
func OnlyInHistory(name string) bool { return strings.Contains(name, " ") }
