package store

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/foobar-beer/agent-bridge/internal/app"
	"github.com/foobar-beer/agent-bridge/internal/wake"
)

// wakeDir holds one file for every member with a ping or a proposal for one. They are files and no table, because a
// new schema version would end the running watchers of an older program. A file is only written while
// the write lock of the database is held, so processes that work at the same time never decide twice.
const wakeDir = "wake"

// The times between two pings of one member. Every ping can cost the owner money.
const (
	// pingGap is the shortest time between two requests to a URL, which can be a paid service.
	pingGap = 2 * time.Minute
	// commandGap is the same for a command on this machine. It only joins messages that arrive together.
	commandGap = 5 * time.Second
	// PingAhead is how long the process of a sender waits for a ping that is due only later, because nobody
	// may look again. It covers pingGap and the first try after an error.
	PingAhead = 2 * time.Minute
	// pingRepeat is the time until a member that does not look is pinged again. It doubles each time.
	pingRepeat = time.Hour
	// refusedRetry is the time after an answer that is an error. It doubles each time.
	refusedRetry = time.Minute
	// longestWait ends the doubling.
	longestWait = 24 * time.Hour
	// unreachableRetry is the time after an attempt that sent nothing. It is short, because the sender
	// may sit in a sandbox and the next one may not. A process that fails again and again waits longer by
	// itself.
	unreachableRetry = 2 * time.Second
	// pingLease is how long a process that took over a ping may be late with it. It has to be longer
	// than wake.Timeout. After it others assume that the process was stopped.
	pingLease = 30 * time.Second
)

// wakeFile is the content of a file in wakeDir. It contains the secret.
type wakeFile struct {
	// Method is what the owner confirmed. Its type is empty before that.
	Method wake.Method `json:"method"`
	// Session had the name at that time. The method wakes this session and no other one, so it rests
	// while the name belongs to somebody else.
	Session SessionKey `json:"session"`
	// Stopped is set when a session took the name over that looks like the one before.
	Stopped bool      `json:"stopped,omitempty"`
	State   wakeState `json:"state"`
	// Proposal is what the member wants. It is never used before the owner confirmed it.
	Proposal *proposal `json:"proposal,omitempty"`
}

// proposal is a URL or the arguments of a command.
type proposal struct {
	URL     string     `json:"url,omitempty"`
	Args    []string   `json:"args,omitempty"`
	Session SessionKey `json:"session"`
}

// status says whether a member whose name belongs to session is pinged.
func (v wakeFile) status(session SessionKey) PingStatus {
	switch {
	case v.Method.Type == "":
		return PingOff
	case v.Stopped || v.Session != session || session == (SessionKey{}):
		return PingStopped
	}
	return PingActive
}

// proposed returns what waits for the owner. Its type is empty without a proposal. One of an earlier
// session is void.
func (v wakeFile) proposed(session SessionKey) wake.Method {
	switch p := v.Proposal; {
	case p == nil || p.Session != session, session == (SessionKey{}):
		return wake.Method{}
	case p.URL != "":
		return wake.Method{Type: wake.Webhook, URL: p.URL}
	case len(p.Args) > 0:
		return wake.Method{Type: wake.Command, Args: p.Args}
	}
	return wake.Method{}
}

// fill puts the values that belong to a member into a command.
func fill(method wake.Method, name string, session SessionKey) wake.Method {
	if method.Type != wake.Command {
		return method
	}
	return method.Fill(map[string]string{"session": session.ID, "name": name})
}

// PingStatus says whether a member is pinged.
type PingStatus string

// The values are part of the JSON output and stay stable.
const (
	PingOff    PingStatus = "off"
	PingActive PingStatus = "active"
	// PingStopped: the name has another session now or none and the ping would wake the one before.
	PingStopped PingStatus = "stopped"
)

// errNoPing means that a member is not pinged.
var errNoPing = errors.New("no ping")

// sessionOf returns the session of a member, which is empty without one.
func sessionOf(ctx context.Context, q querier, member int64) (SessionKey, error) {
	b, err := scanBinding(q.QueryRowContext(ctx, bindingColumns+"WHERE member_id = ?", member))
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return b.key, err
}

// wakeState decides when the next ping may go out. Times are milliseconds since 1970 as in the database.
type wakeState struct {
	// Looked is the newest message at the time when the member last looked at its inbox. Held are the
	// messages of paused threads that it had not read then. They wake it when the thread continues.
	Looked int64   `json:"looked"`
	Held   []int64 `json:"held,omitempty"`
	// PingedAt is the last ping that was sent. Ignored counts them since the member last looked.
	PingedAt int64 `json:"pinged_at,omitempty"`
	Ignored  int   `json:"ignored,omitempty"`
	// Reacted is set when the member looks after a process took over the next ping. The request may have
	// woken it by then, before its result is stored.
	Reacted bool `json:"reacted,omitempty"`
	// FailedAt is the last failure since then. Refused counts the answers that were an error.
	FailedAt int64 `json:"failed_at,omitempty"`
	Refused  int   `json:"refused,omitempty"`
	// Outcome and Detail describe the last attempt.
	Outcome wake.Outcome `json:"outcome,omitempty"`
	Detail  string       `json:"detail,omitempty"`
	// By is the process that sends the next ping, At is when.
	By string `json:"by,omitempty"`
	At int64  `json:"at,omitempty"`
}

// react records that the member did something with its mail, so its last ping was not in vain.
func (s *wakeState) react() { s.Ignored, s.Reacted = 0, true }

func doubled(d time.Duration, times int) int64 {
	for ; times > 1 && d < longestWait; times-- {
		d *= 2
	}
	return min(d, longestWait).Milliseconds()
}

// next is the earliest time for a ping.
func (v wakeFile) next(now int64) int64 {
	s, at := v.State, now
	if s.PingedAt != 0 {
		wait := pingGap.Milliseconds()
		if v.Method.Type == wake.Command {
			wait = commandGap.Milliseconds()
		}
		if s.Ignored > 0 {
			wait = doubled(pingRepeat, s.Ignored)
		}
		at = max(at, s.PingedAt+wait)
	}
	if s.FailedAt != 0 {
		wait := unreachableRetry.Milliseconds()
		if s.Refused > 0 {
			wait = doubled(refusedRetry, s.Refused)
		}
		at = max(at, s.FailedAt+wait)
	}
	return at
}

// taken says that another process than by sends the next ping.
func (s wakeState) taken(by string, now int64) bool {
	return s.By != "" && s.By != by && now < s.At+pingLease.Milliseconds()
}

func (s *Store) wakePath(name string) string { return filepath.Join(s.dir, wakeDir, name+".json") }

// proposalPath is where a proposed command is. The first program with pings knows no commands. While it
// still runs it would drop one from the other file as soon as it records a ping there.
func (s *Store) proposalPath(name string) string {
	return filepath.Join(s.dir, wakeDir, name+".proposal")
}

// wakeNames lists the members with a file. Most mailboxes have none, so this has to be cheap.
func (s *Store) wakeNames() ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(s.dir, wakeDir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	var names []string
	for _, e := range entries {
		if name, ok := strings.CutSuffix(e.Name(), ".json"); ok {
			names = append(names, name)
		}
	}
	return names, err
}

// private refuses a file or a directory that other users can open.
func private(path string, info fs.FileInfo, mode string) error {
	if info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%s holds the secret of a ping and other users can open it: run chmod %s on it. When others may have read it, get a new secret", path, mode)
	}
	return nil
}

// loadWake reads the file of a member. Without one the error is fs.ErrNotExist.
func (s *Store) loadWake(name string) (wakeFile, error) {
	var v wakeFile
	dir, path := filepath.Join(s.dir, wakeDir), s.wakePath(name)
	info, err := os.Stat(dir)
	if err != nil {
		return v, err
	}
	if err := private(dir, info, "700"); err != nil {
		return v, err
	}
	f, err := os.Open(path)
	if err != nil {
		return v, err
	}
	defer f.Close()
	if info, err = f.Stat(); err != nil {
		return v, err
	}
	if err := private(path, info, "600"); err != nil {
		return v, err
	}
	// The error of the decoder can repeat a part of the file.
	if json.NewDecoder(f).Decode(&v) != nil {
		return v, fmt.Errorf("%s cannot be read, switch the ping off and set it again", path)
	}
	if v.Method.Type != "" {
		if err := v.Method.Check(); err != nil {
			return v, fmt.Errorf("%s cannot be used: %w", path, err)
		}
	}
	if v.Proposal == nil {
		raw, err := os.ReadFile(s.proposalPath(name))
		if errors.Is(err, fs.ErrNotExist) {
			return v, nil
		}
		if err == nil {
			err = json.Unmarshal(raw, &v.Proposal)
		}
		if err != nil {
			return v, fmt.Errorf("%s cannot be read, remove it: %w", s.proposalPath(name), err)
		}
	}
	return v, nil
}

func (s *Store) saveWake(name string, v wakeFile) error {
	if err := os.MkdirAll(filepath.Join(s.dir, wakeDir), 0o700); err != nil {
		return explain(s.dir, err)
	}
	if v.Proposal != nil && v.Proposal.URL == "" {
		if err := s.replaceFile(s.proposalPath(name), v.Proposal); err != nil {
			return err
		}
		v.Proposal = nil
		return s.replaceFile(s.wakePath(name), v)
	}
	if err := s.replaceFile(s.wakePath(name), v); err != nil {
		return err
	}
	if err := os.Remove(s.proposalPath(name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return explain(s.dir, err)
	}
	return nil
}

func (s *Store) replaceFile(path string, content any) error {
	raw, err := json.MarshalIndent(content, "", "  ")
	if err != nil {
		return err
	}
	// A rename replaces the file in one step, so an interrupted write never loses the secret. A
	// leftover of one is removed first, because an existing file would keep its mode.
	os.Remove(path + ".new")
	f, err := os.OpenFile(path+".new", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return explain(s.dir, err)
	}
	_, err = f.Write(raw)
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return explain(s.dir, os.Rename(path+".new", path))
}

// dropWake removes everything about the ping of a member.
func (s *Store) dropWake(name string) error {
	for _, path := range []string{s.wakePath(name) + ".new", s.wakePath(name), s.proposalPath(name) + ".new", s.proposalPath(name)} {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return explain(s.dir, err)
		}
	}
	return nil
}

// updateWake changes the state of a ping. It does nothing when the member has none.
func (s *Store) updateWake(ctx context.Context, name string, change func(*wakeState)) error {
	if _, err := os.Stat(s.wakePath(name)); err != nil {
		return nil
	}
	return s.write(ctx, func(*sql.Tx) error {
		v, err := s.loadWake(name)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		change(&v.State)
		return s.saveWake(name, v)
	})
}

func pingTarget(ctx context.Context, q querier, by Member, name string, now time.Time) (Member, error) {
	if !by.Owner {
		return Member{}, fail(KindRefused, "only the owner can manage pings")
	}
	if err := CheckName(name); err != nil {
		return Member{}, err
	}
	m, err := memberByName(ctx, q, name)
	if isKind(err, KindNotFound) {
		err = fail(KindNotFound, "there is no member named %s yet. The bot has to join first, Grok Bot does it with: %s join %[1]s --client grok-bot --session %[3]s", name, app.Name, NewSessionID(name, now))
	}
	if err == nil && m.Owner {
		err = fail(KindRefused, "%s is the owner, only an agent can be pinged", name)
	}
	return m, err
}

// sessionToWake returns the session of a member that is about to get a ping. Without one there is nobody
// to wake. The next session that joins would stop the ping again.
func sessionToWake(ctx context.Context, q querier, m Member, now time.Time) (SessionKey, error) {
	session, err := sessionOf(ctx, q, m.ID)
	if err == nil && session == (SessionKey{}) {
		err = fail(KindRefused, "no session has the name %s now, so there is nobody to wake. The agent has to join first, Grok Bot does it with: %s join %[1]s --client grok-bot --session %[3]s", m.Name, app.Name, NewSessionID(m.Name, now))
	}
	return session, err
}

// ProposePing stores the URL or the command that wakes the calling member, until the owner confirms it
// with SetPing. It never touches a ping that is set. It returns the proposal as the owner will see it.
// stored is false when it is in use already.
func (s *Store) ProposePing(ctx context.Context, m Member, method wake.Method) (proposed wake.Method, stored bool, status PingStatus, err error) {
	if method.Type == wake.Command {
		err = wake.CheckArgs(method.Args)
	} else {
		err = wake.CheckURL(method.URL)
	}
	if err != nil {
		return method, false, "", fail(KindInvalid, "%v", err)
	}
	if m.Owner {
		return method, false, "", fail(KindRefused, "an agent proposes how to wake it, the owner uses: %s wake set NAME", app.Name)
	}
	err = s.write(ctx, func(tx *sql.Tx) error {
		session, err := sessionToWake(ctx, tx, m, s.opt.Now())
		if err != nil {
			return err
		}
		v, err := s.loadWake(m.Name)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		proposed = fill(method, m.Name, session)
		status = v.status(session)
		if stored = status != PingActive || !proposed.Same(v.Method); !stored {
			return nil
		}
		v.Proposal = &proposal{proposed.URL, proposed.Args, session}
		return s.saveWake(m.Name, v)
	})
	return proposed, stored, status, err
}

// ProposedPing returns what a member proposed. Its type is empty without a proposal.
func (s *Store) ProposedPing(ctx context.Context, by Member, name string) (method wake.Method, err error) {
	err = s.read(ctx, func(tx *sql.Tx) error {
		m, err := pingTarget(ctx, tx, by, name, s.opt.Now())
		if err != nil {
			return err
		}
		session, err := sessionToWake(ctx, tx, m, s.opt.Now())
		if err != nil {
			return err
		}
		v, err := s.loadWake(name)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if method = v.proposed(session); err == nil && method.Type == "" && v.Proposal != nil && v.Proposal.Session == session {
			return fail(KindInvalid, "the proposal of %s is empty. Ask it to propose again how to wake it, or decline that with: %s wake off %[1]s --as %[3]s", name, app.Name, by.Name)
		}
		return err
	})
	return method, err
}

// SetPing gives a member a ping or replaces the one it has. Messages that are there already do not
// cause one, unless they waited for the ping that is replaced. seen is the proposal that the owner knew
// of. It is settled by that, a newer one stays. It returns the method with the values of the member.
func (s *Store) SetPing(ctx context.Context, by Member, name string, method, seen wake.Method) (wake.Method, error) {
	if err := method.Check(); err != nil {
		return method, fail(KindInvalid, "%v", err)
	}
	err := s.write(ctx, func(tx *sql.Tx) error {
		m, err := pingTarget(ctx, tx, by, name, s.opt.Now())
		if err != nil {
			return err
		}
		v, err := s.loadWake(name)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		old := v.State
		v.State = wakeState{Looked: old.Looked, Held: old.Held, PingedAt: old.PingedAt}
		if v.Method.Type == "" {
			if v.State.Looked, v.State.Held, err = lookedAt(ctx, tx, m.ID); err != nil {
				return err
			}
		}
		if v.Session, err = sessionToWake(ctx, tx, m, s.opt.Now()); err != nil {
			return err
		}
		method = fill(method, name, v.Session)
		if p := v.proposed(v.Session); p.Same(seen) || p.Same(method) {
			v.Proposal = nil
		}
		v.Method, v.Stopped = method, false
		return s.saveWake(name, v)
	})
	return method, err
}

// takenOver stops the ping of a name whose new session cannot be told from the one before. That is so
// for a client without session ids, when both use the same one.
func (s *Store) takenOver(name string) error {
	v, err := s.loadWake(name)
	if err != nil {
		return nil // Without a file or with one that cannot be used nobody is pinged.
	}
	v.Stopped, v.Proposal = true, nil
	return s.saveWake(name, v)
}

// pingFor returns the status of a ping when the name belongs to session.
func (s *Store) pingFor(name string, session SessionKey) PingStatus {
	v, err := s.loadWake(name)
	if err != nil {
		return PingOff
	}
	return v.status(session)
}

// pingToLose says what a removal of the member deletes. A file that cannot be used wakes nobody. It
// counts as a stopped ping, because it can still hold a secret.
func (s *Store) pingToLose(name string, session SessionKey) (status PingStatus, proposed bool) {
	v, err := s.loadWake(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return PingOff, false
	case err != nil:
		return PingStopped, false
	}
	return v.status(session), v.proposed(session).Type != ""
}

// DropPing switches a ping off and deletes its secret and a proposal. It returns false when there was
// neither.
func (s *Store) DropPing(ctx context.Context, by Member, name string) (dropped bool, err error) {
	err = s.write(ctx, func(tx *sql.Tx) error {
		if _, err := pingTarget(ctx, tx, by, name, s.opt.Now()); err != nil {
			return err
		}
		_, err := os.Stat(s.wakePath(name))
		dropped = err == nil
		return s.dropWake(name)
	})
	return dropped, err
}

// PingMethod returns how a member is woken, for a try. The result contains the secret.
func (s *Store) PingMethod(ctx context.Context, by Member, name string) (wake.Method, error) {
	var v wakeFile
	err := s.read(ctx, func(tx *sql.Tx) error {
		m, err := pingTarget(ctx, tx, by, name, s.opt.Now())
		if err != nil {
			return err
		}
		session, err := sessionOf(ctx, tx, m.ID)
		if err != nil {
			return err
		}
		if v, err = s.loadWake(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		switch status := v.status(session); {
		case status == PingStopped:
			if session == (SessionKey{}) {
				return fail(KindRefused, "the ping of %s is stopped, because no session has the name now. It works again when the same session joins, another one needs a ping of its own", name)
			}
			return fail(KindRefused, "the ping of %s is stopped, because another session has the name now. Set it again for that session", name)
		case status == PingOff && v.proposed(session).Type != "":
			return fail(KindRefused, "%s proposed how to wake it and you have not confirmed that yet, use: %s wake set %[1]s --as %[3]s", name, app.Name, by.Name)
		case status == PingOff:
			return fail(KindNotFound, "%s has no ping", name)
		}
		return nil
	})
	if err != nil {
		return wake.Method{}, err
	}
	return v.Method, nil
}

// lookedAt returns the newest message and the unread ones of the member in paused threads.
func lookedAt(ctx context.Context, tx *sql.Tx, member int64) (last int64, held []int64, err error) {
	if err := tx.QueryRowContext(ctx, "SELECT coalesce(max(id), 0) FROM messages").Scan(&last); err != nil {
		return 0, nil, err
	}
	held, err = collect(ctx, tx, func(r *sql.Rows) (id int64, err error) { return id, r.Scan(&id) },
		`SELECT m.id FROM deliveries d JOIN messages m ON m.id = d.message_id JOIN threads t ON t.id = m.thread_id
			WHERE d.member_id = ? AND d.read_at IS NULL AND t.paused_at IS NOT NULL ORDER BY m.id`, member)
	return last, held, err
}

// mailWaits says whether there is mail that wakes: unread, not in a paused thread, not announced by a
// watcher and not there yet when the member last looked at its inbox.
func mailWaits(ctx context.Context, tx *sql.Tx, member int64, state wakeState) (bool, error) {
	ids, err := collect(ctx, tx, func(r *sql.Rows) (id int64, err error) { return id, r.Scan(&id) },
		`SELECT m.id FROM deliveries d JOIN messages m ON m.id = d.message_id JOIN threads t ON t.id = m.thread_id
			WHERE d.member_id = ? AND d.read_at IS NULL AND d.notified_at IS NULL AND t.paused_at IS NULL`, member)
	return slices.ContainsFunc(ids, func(id int64) bool { return id > state.Looked || slices.Contains(state.Held, id) }), err
}

// watched says whether a member has a watcher. One that cannot be judged from here counts.
func watched(ctx context.Context, tx *sql.Tx, m Member, presence func(Process) (Presence, error)) (bool, error) {
	list, err := collect(ctx, tx, func(r *sql.Rows) (p Process, err error) { return p, r.Scan(&p.PID, &p.Start) },
		`SELECT w.pid, w.pid_start FROM watchers w WHERE (w.client = '' AND w.session_id = ?1)
			OR EXISTS (SELECT 1 FROM sessions s WHERE s.member_id = ?2 AND s.client = w.client AND s.session_id = w.session_id)`, m.Name, m.ID)
	for _, p := range list {
		state, err := presence(p)
		if err != nil || state != Away {
			return true, err
		}
	}
	return false, err
}

// waiting returns the ping of a member and whether mail waits for it that nobody else announces. The
// error is errNoPing for a member that is not pinged.
func (s *Store) waiting(ctx context.Context, tx *sql.Tx, name string, presence func(Process) (Presence, error)) (v wakeFile, waits bool, err error) {
	m, err := memberByName(ctx, tx, name)
	if isKind(err, KindNotFound) {
		return v, false, errNoPing
	}
	if err != nil {
		return v, false, err
	}
	session, err := sessionOf(ctx, tx, m.ID)
	if err != nil {
		return v, false, err
	}
	if v, err = s.loadWake(name); errors.Is(err, fs.ErrNotExist) || err == nil && v.status(session) != PingActive {
		return v, false, errNoPing
	}
	if err != nil {
		return v, false, err
	}
	if waits, err = mailWaits(ctx, tx, m.ID, v.State); err != nil || !waits {
		return v, false, err
	}
	w, err := watched(ctx, tx, m, presence)
	return v, !w, err
}

// duePing is a member that needs a ping now or soon.
type duePing struct {
	name string
	file wakeFile
	at   int64
}

// duePings lists the pings that by could send now or within ahead, the first one first. It also returns
// the ones that by took over before and that are not needed any more.
func (s *Store) duePings(ctx context.Context, tx *sql.Tx, names []string, by string, ahead time.Duration, presence func(Process) (Presence, error)) (due, stale []duePing, err error) {
	now := s.now()
	for _, name := range names {
		v, waits, err := s.waiting(ctx, tx, name, presence)
		if errors.Is(err, errNotChecked) {
			return nil, nil, err
		}
		if err != nil {
			// One file that cannot be used does not stop the pings of the others.
			continue
		}
		p := duePing{name, v, v.next(now)}
		switch {
		case waits && !v.State.taken(by, now) && p.at <= now+ahead.Milliseconds():
			due = append(due, p)
		case by != "" && v.State.By == by:
			stale = append(stale, p)
		}
	}
	slices.SortStableFunc(due, func(a, b duePing) int { return cmp.Compare(a.at, b.at) })
	return due, stale, nil
}

// PingsDue lists the members for which a process should be started that pings them. It is cheap
// without any ping. ahead is 0 or PingAhead.
func (s *Store) PingsDue(ctx context.Context, ahead time.Duration) ([]string, error) {
	names, err := s.wakeNames()
	if err != nil || len(names) == 0 {
		return nil, err
	}
	var due []duePing
	err = s.checked(ctx, s.read, func(tx *sql.Tx, presence func(Process) (Presence, error)) (err error) {
		due, _, err = s.duePings(ctx, tx, names, "", ahead, presence)
		return err
	})
	names = nil
	for _, p := range due {
		names = append(names, p.name)
	}
	return names, err
}

// PingJob is a ping that one process took over.
type PingJob struct {
	Member string
	Method wake.Method
	// Wait is the time until it may be sent. After it the process has to ask again with ClaimPing,
	// because the member may have looked by then.
	Wait time.Duration
}

// ClaimPing takes over the next ping that is due now or within ahead. by names the process. While it has a ping
// nobody else gets the same one. It passes over the members in except. The result is nil when there is
// nothing to do.
func (s *Store) ClaimPing(ctx context.Context, by string, ahead time.Duration, except ...string) (*PingJob, error) {
	names, err := s.wakeNames()
	names = slices.DeleteFunc(names, func(name string) bool { return slices.Contains(except, name) })
	if err != nil || len(names) == 0 {
		return nil, err
	}
	var job *PingJob
	err = s.checked(ctx, s.write, func(tx *sql.Tx, presence func(Process) (Presence, error)) error {
		job = nil
		due, stale, err := s.duePings(ctx, tx, names, by, ahead, presence)
		if err != nil {
			return err
		}
		for _, p := range stale {
			p.file.State.By, p.file.State.At = "", 0
			if err := s.saveWake(p.name, p.file); err != nil {
				return err
			}
		}
		if len(due) == 0 {
			return nil
		}
		p := due[0]
		p.file.State.By, p.file.State.At, p.file.State.Reacted = by, p.at, false
		job = &PingJob{Member: p.name, Method: p.file.Method, Wait: time.Duration(p.at-s.now()) * time.Millisecond}
		return s.saveWake(p.name, p.file)
	})
	return job, err
}

// FinishPing records what came of a ping. It records nothing when the ping was changed meanwhile.
func (s *Store) FinishPing(ctx context.Context, by, name string, res wake.Result) error {
	return s.updateWake(ctx, name, func(v *wakeState) {
		if v.By != by {
			return
		}
		v.By, v.At, v.Outcome, v.Detail = "", 0, res.Outcome, res.Detail
		if res.Outcome.Sent() {
			v.PingedAt, v.FailedAt, v.Refused = s.now(), 0, 0
			if !v.Reacted {
				v.Ignored++
			}
			return
		}
		v.FailedAt = s.now()
		if res.Outcome == wake.Refused {
			v.Refused++
		}
	})
}

// PingState says what happened to the ping of a recipient.
type PingState string

// The ping states. They are part of the JSON output and stay stable.
const (
	// Pinged: the ping was accepted.
	Pinged PingState = "pinged"
	// PingUnanswered: the ping was sent and no answer came.
	PingUnanswered PingState = "unanswered"
	// PingStarted: the ping is on its way.
	PingStarted PingState = "started"
	// PingScheduled: the member was pinged a moment ago, so the next ping goes out later.
	PingScheduled PingState = "scheduled"
	// PingedBefore: the member was pinged before and has not looked at its inbox since.
	PingedBefore PingState = "pinged_before"
	// PingFailed: the ping could not be sent or was refused.
	PingFailed PingState = "failed"
)

// Ping is what a sender hears about a recipient that can be pinged.
type Ping struct {
	Member string    `json:"member"`
	State  PingState `json:"state"`
	// At is the time of the ping, of a scheduled one or of the next try after a failure.
	At     *time.Time `json:"at,omitempty"`
	Detail string     `json:"detail,omitempty"`
}

// Pings says for each of the members whether it was pinged since a time. A member that has no ping or
// needs none is left out.
func (s *Store) Pings(ctx context.Context, members []string, since time.Time) ([]Ping, error) {
	names, err := s.wakeNames()
	names = slices.DeleteFunc(names, func(name string) bool { return !slices.Contains(members, name) })
	if err != nil || len(names) == 0 {
		return nil, err
	}
	var list []Ping
	err = s.checked(ctx, s.read, func(tx *sql.Tx, presence func(Process) (Presence, error)) error {
		list = nil
		for _, name := range names {
			v, waits, err := s.waiting(ctx, tx, name, presence)
			switch {
			case errors.Is(err, errNotChecked):
				return err
			case errors.Is(err, errNoPing):
			case err != nil:
				list = append(list, Ping{Member: name, State: PingFailed, Detail: err.Error()})
			default:
				if p, ok := v.report(waits, since.UnixMilli(), s.now()); ok {
					p.Member = name
					list = append(list, p)
				}
			}
		}
		return nil
	})
	return list, err
}

func (v wakeFile) report(waits bool, since, now int64) (Ping, bool) {
	s := v.State
	ping := func(state PingState, at int64, detail string) (Ping, bool) {
		t := toTime(at)
		return Ping{State: state, At: &t, Detail: detail}, true
	}
	next := v.next(now)
	switch {
	case s.PingedAt >= since && s.Outcome == wake.Accepted:
		return ping(Pinged, s.PingedAt, s.Detail)
	case s.PingedAt >= since && s.Outcome == wake.Unanswered:
		return ping(PingUnanswered, s.PingedAt, s.Detail)
	case !waits:
		return Ping{}, false
	case s.FailedAt >= since:
		return ping(PingFailed, next, s.Detail)
	case s.taken("", now) && s.At > now:
		return ping(PingScheduled, s.At, "")
	case s.taken("", now), next <= now:
		return Ping{State: PingStarted}, true
	case s.FailedAt != 0:
		return ping(PingFailed, next, s.Detail)
	case s.Ignored > 0:
		return ping(PingedBefore, s.PingedAt, "")
	}
	return ping(PingScheduled, next, "")
}

// PingInfo is the ping of a member as the owner sees it. It contains no secret and only the host of
// a URL. A command is there as a whole.
type PingInfo struct {
	Member string     `json:"member"`
	Status PingStatus `json:"status"`
	// Client is the client of the session that has the name. It is empty without one.
	Client string `json:"client,omitempty"`
	// Proposed is the host of a URL or the command that waits for the owner, also while another one is
	// active.
	Proposed     string    `json:"proposed,omitempty"`
	ProposedType wake.Type `json:"proposed_type,omitempty"`
	Type         wake.Type `json:"type,omitempty"`
	Target       string    `json:"target,omitempty"`
	// Auth is hmac or bearer. A command has none.
	Auth string `json:"auth,omitempty"`
	// PingedAt is the last ping that was sent, FailedAt a failure after it.
	PingedAt *time.Time `json:"pinged_at"`
	FailedAt *time.Time `json:"failed_at"`
	Detail   string     `json:"detail,omitempty"`
	// Ignored counts the pings since the member last looked at its inbox.
	Ignored int `json:"pings_since_last_look"`
	// Error says why the ping cannot be used.
	Error string `json:"error,omitempty"`
}

// NeedsProposal says that the command of a member woke the session before and that the new session has not
// proposed one yet. The owner cannot just confirm it again, because it names the old session.
func (p PingInfo) NeedsProposal() bool {
	return p.Status == PingStopped && p.Type == wake.Command && p.Client != "" && p.Proposed == ""
}

// PingInfos lists every member with its ping for the owner.
func (s *Store) PingInfos(ctx context.Context, by Member) ([]PingInfo, error) {
	if !by.Owner {
		return nil, fail(KindRefused, "only the owner can manage pings")
	}
	list := []PingInfo{}
	err := s.read(ctx, func(tx *sql.Tx) error {
		type row struct {
			name    string
			session SessionKey
		}
		rows, err := collect(ctx, tx, func(r *sql.Rows) (v row, err error) {
			return v, r.Scan(&v.name, &v.session.Client, &v.session.ID)
		}, `SELECT m.name, coalesce(s.client, ''), coalesce(s.session_id, '') FROM members m LEFT JOIN sessions s ON s.member_id = m.id
			WHERE m.is_owner = 0 AND `+present+" ORDER BY m.name")
		list = list[:0]
		for _, r := range rows {
			v, err := s.loadWake(r.name)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				list = append(list, PingInfo{Member: r.name, Status: PingOff, Error: err.Error()})
				continue
			}
			info := PingInfo{Member: r.name, Status: v.status(r.session), Client: r.session.Client}
			if p := v.proposed(r.session); p.Type != "" {
				info.Proposed, info.ProposedType = p.Target(), p.Type
			}
			if info.Status != PingOff {
				info.Type, info.Target = v.Method.Type, v.Method.Target()
				if v.Method.Type == wake.Webhook {
					info.Auth = "hmac"
				}
				if v.Method.Bearer {
					info.Auth = "bearer"
				}
				info.Detail, info.Ignored = v.State.Detail, v.State.Ignored
				if t := toTime(v.State.PingedAt); v.State.PingedAt != 0 {
					info.PingedAt = &t
				}
				if t := toTime(v.State.FailedAt); v.State.FailedAt != 0 {
					info.FailedAt = &t
				}
			}
			list = append(list, info)
		}
		return err
	})
	return list, err
}
