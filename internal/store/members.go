package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"
)

// SessionKey names a session: a client and the session id that client uses.
type SessionKey struct {
	Client string
	ID     string
}

// Member is a participant with a stable name.
type Member struct {
	ID    int64
	Name  string
	Owner bool
	// Client is the client of the session that has the name. Only MemberByName fills it in.
	Client string
}

// Presence says whether a member's session is there to be woken.
type Presence string

// The presence values. They are part of the JSON output and stay stable.
const (
	// Live: the client process of the session runs.
	Live Presence = "live"
	// Away: the client process ended. The name returns with a resume.
	Away Presence = "away"
	// Unknown: the client process is not known or cannot be judged from here, because it is in
	// another PID namespace. Such a session counts as live.
	Unknown Presence = "unknown"
	// NoSession: no session is bound to the name.
	NoSession Presence = "none"
)

// MemberStatus is one line of the member list.
type MemberStatus struct {
	Name     string     `json:"name"`
	Owner    bool       `json:"owner"`
	Presence Presence   `json:"presence"`
	Client   string     `json:"client,omitempty"`
	Session  string     `json:"session,omitempty"`
	LastSeen *time.Time `json:"last_seen,omitempty"`
	// Watcher is Live, Unknown or NoSession.
	Watcher Presence `json:"watcher"`
	// Ping says whether the member is pinged when it has no watcher.
	Ping PingStatus `json:"ping"`
	// PingProposed says that the member proposed how to wake it and waits for the owner.
	PingProposed bool `json:"ping_proposed"`
	Unread       int  `json:"unread"`
}

// JoinRequest binds a session to a name. Session is nil for a caller that has no session id and
// will name itself in every command.
type JoinRequest struct {
	Name     string
	Session  *SessionKey
	Process  Process
	TakeOver bool
}

// JoinResult describes what join did.
type JoinResult struct {
	Name string `json:"name"`
	// Previous is the name the session had before.
	Previous string `json:"previous,omitempty"`
	// Replaced is the presence of the session that lost the name.
	Replaced Presence `json:"replaced,omitempty"`
	Bound    bool     `json:"bound"`
	// Ping is stopped when the name had a ping that wakes the session before.
	Ping   PingStatus `json:"ping"`
	Unread int        `json:"unread"`
}

type binding struct {
	key      SessionKey
	memberID int64
	process  Process
	lastSeen int64
}

const bindingColumns = "SELECT client, session_id, member_id, pid, pid_start, last_seen_at FROM sessions "

func scanBinding(row interface{ Scan(...any) error }) (binding, error) {
	var b binding
	err := row.Scan(&b.key.Client, &b.key.ID, &b.memberID, &b.process.PID, &b.process.Start, &b.lastSeen)
	return b, err
}

func (s *Store) presence(p Process) Presence {
	if p.PID == 0 {
		return Unknown
	}
	return s.opt.Check(p)
}

// Join gives the session a name. The name is free when nobody has it or when the client process of
// the session that has it ended. Everything else needs TakeOver, including a session whose process
// is not known, because it may still be there. A caller without a session gets nothing from taking a
// name, it would only cut off the session that has it. So it needs TakeOver for an away session too.
func (s *Store) Join(ctx context.Context, req JoinRequest) (JoinResult, error) {
	if err := CheckName(req.Name); err != nil {
		return JoinResult{}, err
	}
	if req.Session != nil {
		if err := checkSession(*req.Session); err != nil {
			return JoinResult{}, err
		}
	}

	var res JoinResult
	err := s.writeChecked(ctx, func(tx *sql.Tx, presence func(Process) (Presence, error)) error {
		res = JoinResult{Name: req.Name, Bound: req.Session != nil}
		now := s.now()

		m, err := memberByName(ctx, tx, req.Name)
		if isKind(err, KindNotFound) {
			m.Name = req.Name
			err = tx.QueryRowContext(ctx, "INSERT INTO members (name, created_at) VALUES (?, ?) RETURNING id", req.Name, now).Scan(&m.ID)
		}
		if err != nil {
			return err
		}
		if m.Owner {
			return fail(KindRefused, "%s is the owner, a session cannot join under that name", req.Name)
		}

		holder, err := scanBinding(tx.QueryRowContext(ctx, bindingColumns+"WHERE member_id = ?", m.ID))
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil && (req.Session == nil || holder.key != *req.Session) {
			if res.Replaced, err = presence(holder.process); err != nil {
				return err
			}
			if !req.TakeOver && (res.Replaced != Away || req.Session == nil) {
				state := map[Presence]string{Live: "is live", Unknown: "may still be live", Away: "is away and can come back"}[res.Replaced]
				return fail(KindNameInUse, "%s belongs to the %s session %s, which %s. Choose another name or repeat the command with --take-over", req.Name, holder.key.Client, holder.key.ID, state)
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE member_id = ?", m.ID); err != nil {
				return err
			}
		}

		if req.Session != nil {
			err := tx.QueryRowContext(ctx, `SELECT m.name FROM sessions s JOIN members m ON m.id = s.member_id
				WHERE s.client = ? AND s.session_id = ? AND m.id <> ?`, req.Session.Client, req.Session.ID, m.ID).Scan(&res.Previous)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO sessions (client, session_id, member_id, pid, pid_start, joined_at, last_seen_at)
				VALUES (?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT (client, session_id) DO UPDATE SET member_id = excluded.member_id, pid = excluded.pid,
					pid_start = excluded.pid_start, last_seen_at = excluded.last_seen_at,
					joined_at = CASE WHEN member_id = excluded.member_id THEN joined_at ELSE excluded.joined_at END`,
				req.Session.Client, req.Session.ID, m.ID, req.Process.PID, req.Process.Start, now, now)
			if err != nil {
				return err
			}
		}
		session, err := sessionOf(ctx, tx, m.ID)
		if err != nil {
			return err
		}
		if req.TakeOver && holder.key == session {
			if err := s.takenOver(req.Name); err != nil {
				return err
			}
		}
		res.Ping = s.pingFor(req.Name, session)
		return tx.QueryRowContext(ctx, "SELECT count(*) FROM deliveries WHERE member_id = ? AND read_at IS NULL", m.ID).Scan(&res.Unread)
	})
	return res, err
}

// Leave releases the name. The member and its mailbox stay, so the name can be joined again.
func (s *Store) Leave(ctx context.Context, m Member) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE member_id = ?", m.ID)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n > 0 {
			return err
		}
		return fail(KindNotJoined, "no session is joined as %s", m.Name)
	})
}

// MemberByName finds a member.
func (s *Store) MemberByName(ctx context.Context, name string) (Member, error) {
	var m Member
	err := s.read(ctx, func(tx *sql.Tx) (err error) {
		m, err = memberByName(ctx, tx, name)
		return err
	})
	return m, err
}

func memberByName(ctx context.Context, q querier, name string) (Member, error) {
	var m Member
	err := q.QueryRowContext(ctx, `SELECT m.id, m.name, m.is_owner, coalesce(s.client, '')
		FROM members m LEFT JOIN sessions s ON s.member_id = m.id WHERE m.name = ? AND `+present, name).Scan(&m.ID, &m.Name, &m.Owner, &m.Client)
	if errors.Is(err, sql.ErrNoRows) {
		return m, fail(KindNotFound, "there is no member named %q", name)
	}
	return m, err
}

// Seen records that the session of a member runs in this process now. It does nothing when the name
// meanwhile belongs to a session of another client.
func (s *Store) Seen(ctx context.Context, m Member, client string, process Process) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE sessions SET pid = ?, pid_start = ?, last_seen_at = ? WHERE member_id = ? AND client = ?",
			process.PID, process.Start, s.now(), m.ID, client)
		return err
	})
}

// MemberBySession finds the member a session is joined as. It records that the session was seen and
// where it runs now, which is how a resumed session becomes live again.
func (s *Store) MemberBySession(ctx context.Context, key SessionKey, process Process) (Member, error) {
	if err := checkSession(key); err != nil {
		return Member{}, err
	}
	var m Member
	err := s.writeChecked(ctx, func(tx *sql.Tx, presence func(Process) (Presence, error)) error {
		process := process
		b, err := scanBinding(tx.QueryRowContext(ctx, bindingColumns+"WHERE client = ? AND session_id = ?", key.Client, key.ID))
		if errors.Is(err, sql.ErrNoRows) {
			return fail(KindNotJoined, "the %s session %s has not joined", key.Client, key.ID)
		}
		if err != nil {
			return err
		}
		// A caller that cannot name its process keeps the recorded one, unless that one ended.
		if process.PID == 0 {
			state, err := presence(b.process)
			if err != nil {
				return err
			}
			if state == Live {
				process = b.process
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE sessions SET pid = ?, pid_start = ?, last_seen_at = ? WHERE member_id = ?",
			process.PID, process.Start, s.now(), b.memberID); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, "SELECT id, name, is_owner FROM members WHERE id = ?", b.memberID).Scan(&m.ID, &m.Name, &m.Owner)
	})
	return m, err
}

// Members lists everybody, by name.
func (s *Store) Members(ctx context.Context) ([]MemberStatus, error) {
	type row struct {
		status            MemberStatus
		session, watchers []Process
	}
	var rows []row
	err := s.read(ctx, func(tx *sql.Tx) (err error) {
		rows, err = collect(ctx, tx, func(r *sql.Rows) (row, error) {
			var (
				v                             row
				client, session, start        sql.NullString
				watchStart, memberWatchStart  sql.NullString
				pid, watchPID, memberWatchPID sql.NullInt64
				seen                          sql.NullInt64
			)
			err := r.Scan(&v.status.Name, &v.status.Owner, &client, &session, &pid, &start, &seen,
				&watchPID, &watchStart, &memberWatchPID, &memberWatchStart, &v.status.Unread)
			v.status.Client, v.status.Session, v.status.LastSeen = client.String, session.String, toTimePtr(seen)
			if pid.Valid {
				v.session = []Process{{int(pid.Int64), start.String}}
			}
			if watchPID.Valid {
				v.watchers = append(v.watchers, Process{int(watchPID.Int64), watchStart.String})
			}
			if memberWatchPID.Valid {
				v.watchers = append(v.watchers, Process{int(memberWatchPID.Int64), memberWatchStart.String})
			}
			return v, err
		}, `SELECT m.name, m.is_owner, s.client, s.session_id, s.pid, s.pid_start, s.last_seen_at,
				w.pid, w.pid_start, n.pid, n.pid_start,
				(SELECT count(*) FROM deliveries d WHERE d.member_id = m.id AND d.read_at IS NULL)
			FROM members m
			LEFT JOIN sessions s ON s.member_id = m.id
			LEFT JOIN watchers w ON w.client = s.client AND w.session_id = s.session_id
			LEFT JOIN watchers n ON n.client = '' AND n.session_id = m.name
			WHERE `+present+` ORDER BY m.name`)
		return err
	})
	if err != nil {
		return nil, err
	}

	pings, err := s.wakeNames()
	if err != nil {
		return nil, err
	}

	// The process checks run after the transaction, because they can be slow.
	list := make([]MemberStatus, 0, len(rows))
	for _, r := range rows {
		r.status.Presence = NoSession
		if len(r.session) > 0 {
			r.status.Presence = s.presence(r.session[0])
		}
		r.status.Watcher = NoSession
		for _, w := range r.watchers {
			if p := s.presence(w); p == Live || p == Unknown && r.status.Watcher != Live {
				r.status.Watcher = p
			}
		}
		r.status.Ping = PingOff
		if slices.Contains(pings, r.status.Name) {
			if v, err := s.loadWake(r.status.Name); err == nil {
				session := SessionKey{r.status.Client, r.status.Session}
				r.status.Ping, r.status.PingProposed = v.status(session), v.proposed(session).Type != ""
			}
		}
		list = append(list, r.status)
	}
	return list, nil
}
