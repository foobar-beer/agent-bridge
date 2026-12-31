package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// noticesName is the file that says what the owner was shown on the desktop. Like the files of the pings
// it is only written while the write lock of the database is held. It is no table for the same reason.
const noticesName = "notify.json"

const (
	// noticeLease is how long a process may take for one notice, see KeepNotices. It has to be longer than
	// notify.Timeout. After it others assume that the process was stopped.
	noticeLease = 10 * time.Second
	// firstNotice is how old a message may be when the first program that knows notices sees it.
	firstNotice = time.Minute
	// replaceFor is how long a notice of a thread replaces the one before. The desktop gives the same
	// numbers again after a restart.
	replaceFor = 12 * time.Hour
)

type noticeFile struct {
	Off bool `json:"off,omitempty"`
	// Seen is the newest message that needs no notice any more. Pauses does the same for the paused threads
	// with the number of the pause, because a thread can be paused again.
	Seen   int64           `json:"seen"`
	Pauses map[int64]int64 `json:"pauses,omitempty"`
	// Shown holds the last notice of a thread, so that the next one replaces it.
	Shown map[int64]shownNotice `json:"shown,omitempty"`
	// Focus is the terminal app while the owner looks at it.
	Focus *Process `json:"focus,omitempty"`
	// By is the process that shows the notices since At.
	By string `json:"by,omitempty"`
	At int64  `json:"at,omitempty"`
	// ShownAt is the last success, FailedAt a failure after it with its reason.
	ShownAt  int64  `json:"shown_at,omitempty"`
	FailedAt int64  `json:"failed_at,omitempty"`
	Detail   string `json:"detail,omitempty"`
}

type shownNotice struct {
	ID uint32 `json:"id"`
	At int64  `json:"at"`
}

// OwnerNotice is what the owner is told on the desktop about one thread, as it is now. It never contains
// the text of a message.
type OwnerNotice struct {
	ThreadID int64
	Title    string
	// From wrote the message that needs the owner, or otherwise the newest unread one. It is empty when
	// there is only a pause.
	From       string
	NeedsOwner bool
	Paused     bool
	// Others are the participants without the owner.
	Others []string
	Unread int
	// Replace is the notice of the same thread from before, or 0.
	Replace uint32
}

// NoticeJob are the notices that one process took over.
type NoticeJob struct {
	Notices []OwnerNotice
	seen    int64
	pauses  map[int64]int64
}

func (s *Store) loadNotices(ctx context.Context, tx *sql.Tx) (v noticeFile, isNew bool, err error) {
	path := filepath.Join(s.dir, noticesName)
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		// What is older than the first look was there before the notices and would come all at once.
		before := s.now() - firstNotice.Milliseconds()
		if err := tx.QueryRowContext(ctx, "SELECT coalesce(max(id), 0) FROM messages WHERE created_at < ?", before).Scan(&v.Seen); err != nil {
			return v, true, err
		}
		v.Pauses, err = pausedThreads(ctx, tx, before)
		return v, true, err
	}
	if err != nil {
		return v, false, err
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return v, false, fmt.Errorf("%s cannot be read, remove it: %w", path, err)
	}
	return v, false, nil
}

func (s *Store) saveNotices(v noticeFile) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(s.dir, noticesName)
	if err := os.WriteFile(path+".new", raw, 0o600); err != nil {
		return explain(s.dir, err)
	}
	return explain(s.dir, os.Rename(path+".new", path))
}

// updateNotices changes the file in the write lock.
func (s *Store) updateNotices(ctx context.Context, change func(*sql.Tx, *noticeFile) error) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		v, _, err := s.loadNotices(ctx, tx)
		if err == nil {
			err = change(tx, &v)
		}
		if err != nil {
			return err
		}
		return s.saveNotices(v)
	})
}

// pausedThreads returns the number of the pause for every thread that was paused before a time.
func pausedThreads(ctx context.Context, tx *sql.Tx, before int64) (map[int64]int64, error) {
	pauses := map[int64]int64{}
	_, err := collect(ctx, tx, func(r *sql.Rows) (id int64, err error) {
		var n int64
		err = r.Scan(&id, &n)
		pauses[id] = n
		return id, err
	}, "SELECT id, pauses FROM threads WHERE paused_at < ? AND done_at IS NULL", before)
	return pauses, err
}

// unseen returns the threads that need a notice with the job for them, still without the notices. A message
// that a watcher of the owner announced or that the owner read needs no notice.
func (s *Store) unseen(ctx context.Context, tx *sql.Tx, v noticeFile) (NoticeJob, []int64, error) {
	job := NoticeJob{seen: v.Seen}
	threads, err := collect(ctx, tx, func(r *sql.Rows) (id int64, err error) {
		var newest int64
		err = r.Scan(&id, &newest)
		job.seen = max(job.seen, newest)
		return id, err
	}, `SELECT m.thread_id, max(m.id) FROM deliveries d JOIN messages m ON m.id = d.message_id
		WHERE d.member_id = (SELECT id FROM members WHERE is_owner = 1) AND d.read_at IS NULL AND d.notified_at IS NULL AND m.id > ?
		GROUP BY m.thread_id ORDER BY 2`, v.Seen)
	if err != nil {
		return job, nil, err
	}
	if job.pauses, err = pausedThreads(ctx, tx, s.now()+1); err != nil {
		return job, nil, err
	}
	for _, id := range slices.Sorted(maps.Keys(job.pauses)) {
		if v.Pauses[id] != job.pauses[id] && !slices.Contains(threads, id) {
			threads = append(threads, id)
		}
	}
	return job, threads, nil
}

func (v noticeFile) taken(by string, now int64) bool {
	return v.By != "" && v.By != by && now < v.At+noticeLease.Milliseconds()
}

// NoticesDue says whether a process should be started that shows notices to the owner.
func (s *Store) NoticesDue(ctx context.Context) (bool, error) {
	due, isNew := false, false
	err := s.read(ctx, func(tx *sql.Tx) error {
		v, first, err := s.loadNotices(ctx, tx)
		if err != nil || v.Off || v.taken("", s.now()) {
			due, isNew = false, false
			return err
		}
		_, threads, err := s.unseen(ctx, tx, v)
		due, isNew = len(threads) > 0, first
		return err
	})
	if err == nil && isNew {
		// From here on nothing is too old, also when nobody can show it for hours.
		err = s.updateNotices(ctx, func(*sql.Tx, *noticeFile) error { return nil })
	}
	return due, err
}

// ClaimNotices takes over all notices that wait. by names the process. The result is nil when there is
// nothing to show, also because the owner sees it already: in the terminal app or by a watcher.
func (s *Store) ClaimNotices(ctx context.Context, by string) (*NoticeJob, error) {
	var claimed *NoticeJob
	err := s.writeChecked(ctx, func(tx *sql.Tx, presence func(Process) (Presence, error)) error {
		claimed = nil
		v, _, err := s.loadNotices(ctx, tx)
		if err != nil || v.Off || v.taken(by, s.now()) {
			return err
		}
		job, threads, err := s.unseen(ctx, tx, v)
		if err != nil {
			return err
		}
		if len(threads) == 0 {
			if v.By == "" {
				return nil
			}
			v.By, v.At = "", 0
			return s.saveNotices(v)
		}
		sees, err := s.ownerSees(ctx, tx, v, presence)
		if err != nil {
			return err
		}
		if sees {
			v.settle(job)
			v.By, v.At = "", 0
			return s.saveNotices(v)
		}
		for _, id := range threads {
			n, err := ownerNotice(ctx, tx, id)
			if err != nil {
				return err
			}
			if shown := v.Shown[id]; s.now() < shown.At+replaceFor.Milliseconds() {
				n.Replace = shown.ID
			}
			job.Notices = append(job.Notices, n)
		}
		v.By, v.At = by, s.now()
		claimed = &job
		return s.saveNotices(v)
	})
	return claimed, err
}

// ownerSees says that the owner looks at the terminal app or has a watcher. One that cannot be judged from
// here does not count, because a notice too many is better than none.
func (s *Store) ownerSees(ctx context.Context, tx *sql.Tx, v noticeFile, presence func(Process) (Presence, error)) (bool, error) {
	if v.Focus != nil {
		if p, err := presence(*v.Focus); err != nil || p == Live {
			return true, err
		}
	}
	var owner Member
	if err := tx.QueryRowContext(ctx, "SELECT id, name FROM members WHERE is_owner = 1").Scan(&owner.ID, &owner.Name); err != nil {
		return false, err
	}
	return watched(ctx, tx, owner, func(p Process) (Presence, error) {
		state, err := presence(p)
		if state == Unknown {
			state = Away
		}
		return state, err
	})
}

// KeepNotices prolongs a claim before the next notice of it. It returns false when another process has
// taken the notices over meanwhile.
func (s *Store) KeepNotices(ctx context.Context, by string) (bool, error) {
	mine := false
	err := s.updateNotices(ctx, func(_ *sql.Tx, v *noticeFile) error {
		if mine = v.By == by; mine {
			v.At = s.now()
		}
		return nil
	})
	return mine, err
}

func ownerNotice(ctx context.Context, tx *sql.Tx, id int64) (OwnerNotice, error) {
	n := OwnerNotice{ThreadID: id}
	var needs, newest sql.NullString
	// The rule for a message that needs the owner is the one of Overview.
	err := tx.QueryRowContext(ctx, `WITH mail AS (
			SELECT m.id, m.needs_owner, f.name, d.read_at, d.acked_at
			FROM deliveries d JOIN messages m ON m.id = d.message_id JOIN members f ON f.id = m.sender_id JOIN members o ON o.id = d.member_id
			WHERE o.is_owner = 1 AND m.thread_id = ?1)
		SELECT t.title, t.paused_at IS NOT NULL AND t.done_at IS NULL,
			(SELECT count(*) FROM mail WHERE read_at IS NULL),
			(SELECT name FROM mail WHERE read_at IS NULL ORDER BY id DESC LIMIT 1),
			(SELECT name FROM mail WHERE needs_owner AND acked_at IS NULL AND t.done_at IS NULL AND id > coalesce(
				(SELECT max(m.id) FROM messages m JOIN members o ON o.id = m.sender_id WHERE m.thread_id = ?1 AND o.is_owner = 1), 0)
				ORDER BY id DESC LIMIT 1)
		FROM threads t WHERE t.id = ?1`, id).Scan(&n.Title, &n.Paused, &n.Unread, &newest, &needs)
	if err != nil {
		return n, err
	}
	n.From, n.NeedsOwner = newest.String, needs.Valid
	if needs.Valid {
		n.From = needs.String
	}
	n.Others, err = collect(ctx, tx, func(r *sql.Rows) (name string, err error) { return name, r.Scan(&name) },
		"SELECT m.name FROM participants p JOIN members m ON m.id = p.member_id WHERE p.thread_id = ? AND m.is_owner = 0 ORDER BY m.name", id)
	return n, err
}

func (v *noticeFile) settle(job NoticeJob) { v.Seen, v.Pauses = max(v.Seen, job.seen), job.pauses }

// FinishNotices records what was shown, by thread with the number that the desktop gave it. With a failure
// everything stays due. What was shown already is replaced by the next try then.
func (s *Store) FinishNotices(ctx context.Context, by string, job *NoticeJob, shown map[int64]uint32, failure error) error {
	return s.updateNotices(ctx, func(tx *sql.Tx, v *noticeFile) error {
		if v.By != by {
			return nil
		}
		now := s.now()
		maps.DeleteFunc(v.Shown, func(_ int64, old shownNotice) bool { return now >= old.At+replaceFor.Milliseconds() })
		if v.Shown == nil {
			v.Shown = map[int64]shownNotice{}
		}
		for id, number := range shown {
			v.Shown[id] = shownNotice{number, now}
		}
		if failure != nil {
			v.By, v.At, v.FailedAt, v.Detail = "", 0, now, failure.Error()
			return nil
		}
		v.settle(*job)
		v.ShownAt, v.FailedAt, v.Detail = now, 0, ""
		// The sender sees that the owner was notified, as with a watcher.
		_, err := tx.ExecContext(ctx, `UPDATE deliveries SET notified_at = ? WHERE notified_at IS NULL AND read_at IS NULL AND message_id <= ?
			AND member_id = (SELECT id FROM members WHERE is_owner = 1)`, now, job.seen)
		return err
	})
}

// SwitchNotices turns the notices of the desktop on or off. What happened while they were off is not
// shown later.
func (s *Store) SwitchNotices(ctx context.Context, by Member, on bool) error {
	if !by.Owner {
		return fail(KindRefused, "only the owner can change the notifications")
	}
	return s.updateNotices(ctx, func(tx *sql.Tx, v *noticeFile) error {
		if on && v.Off {
			job, _, err := s.unseen(ctx, tx, *v)
			if err != nil {
				return err
			}
			v.settle(job)
		}
		v.Off = !on
		return nil
	})
}

// LookAt records that the owner looks at the terminal app, which is the process self, or that this ended.
func (s *Store) LookAt(ctx context.Context, self Process, looks bool) error {
	return s.updateNotices(ctx, func(_ *sql.Tx, v *noticeFile) error {
		switch {
		case looks:
			v.Focus = &self
		case v.Focus != nil && *v.Focus == self:
			v.Focus = nil
		}
		return nil
	})
}

// NoticeStatus is the state of the notifications for the owner.
type NoticeStatus struct {
	On       bool       `json:"on"`
	ShownAt  *time.Time `json:"shown_at"`
	FailedAt *time.Time `json:"failed_at"`
	Detail   string     `json:"detail,omitempty"`
}

// Notices returns the state of the notifications.
func (s *Store) Notices(ctx context.Context) (NoticeStatus, error) {
	var res NoticeStatus
	err := s.read(ctx, func(tx *sql.Tx) error {
		v, _, err := s.loadNotices(ctx, tx)
		res = NoticeStatus{On: !v.Off, Detail: v.Detail}
		if t := toTime(v.ShownAt); v.ShownAt != 0 {
			res.ShownAt = &t
		}
		if t := toTime(v.FailedAt); v.FailedAt != 0 {
			res.FailedAt = &t
		}
		return err
	})
	return res, err
}
