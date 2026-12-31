// Package store keeps the mailbox in SQLite and holds all of its rules: who may take a name, who
// receives a message, when a thread is paused and what a watcher announces. Commands, hooks and the
// terminal app are thin layers over it.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/foobar-beer/agent-bridge/internal/app"
	"github.com/foobar-beer/agent-bridge/internal/config"
)

// FileName is the database file inside the data directory.
const FileName = "mailbox.db"

// busyLimit is how long an operation waits for other processes before it gives up.
const busyLimit = 20 * time.Second

// Process identifies one run of a process. The zero value means that it is not known.
type Process struct {
	PID   int
	Start string
}

// Options are the parts of the outside world the store depends on.
type Options struct {
	Config config.Config
	// Now is the clock.
	Now func() time.Time
	// Check says whether a process runs: Live, Away or Unknown. It can be slow, so the store never
	// calls it while it holds a lock.
	Check func(Process) Presence
}

// Store is an open mailbox. It uses a single connection and is safe for concurrent use.
type Store struct {
	db  *sql.DB
	dir string
	opt Options
}

// Open opens the mailbox in dir. It creates and migrates it when needed.
func Open(ctx context.Context, dir string, opt Options) (*Store, error) {
	if err := CheckName(opt.Config.Owner); err != nil {
		return nil, config.Errorf(dir, "owner: %v", err)
	}
	path := filepath.Join(dir, FileName)
	if err := secure(dir, path); err != nil {
		return nil, explain(dir, err)
	}

	// immediate: a transaction that writes takes the write lock at its start, so it never has to
	// restart because another process wrote in the meantime. FULL: a sent message survives a power
	// failure. secure_delete: a deleted thread is overwritten, not only forgotten.
	dsn := url.URL{Scheme: "file", Path: path, RawQuery: url.Values{
		"_txlock": {"immediate"},
		"_pragma": {"busy_timeout(5000)", "journal_mode(WAL)", "synchronous(FULL)", "foreign_keys(1)", "secure_delete(1)"},
	}.Encode()}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	// PRAGMA data_version compares states of one connection, so there has to be exactly one.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	s := &Store{db: db, dir: dir, opt: opt}
	if err := s.prepare(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close releases the database.
func (s *Store) Close() error { return s.db.Close() }

// secure makes sure that only the user can read the directory and the database. SQLite gives its
// -wal and -shm files the mode of the database.
func secure(dir, path string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create the data directory: %w", err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if info.Mode().Perm()&0o077 != 0 {
		// Never tighten a directory that is used for something else, such as /tmp.
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		own := []string{config.FileName, config.ClientsFile, FileName, FileName + "-wal", FileName + "-shm", FileName + "-journal", draftsName, draftsName + ".new", wakeDir, noticesName, noticesName + ".new"}
		for _, e := range entries {
			if !slices.Contains(own, e.Name()) {
				return fmt.Errorf("%s is open to other users and holds other files, such as %s: choose another directory or run chmod 700 on it", dir, e.Name())
			}
		}
		if err := os.Chmod(dir, 0o700); err != nil {
			return err
		}
	}

	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err == nil {
		return f.Close()
	}
	if !errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("create the database: %w", err)
	}
	if info, err = os.Stat(path); err != nil {
		return err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return os.Chmod(path, 0o600)
	}
	return nil
}

// prepare brings the schema and the owner's name up to date.
func (s *Store) prepare(ctx context.Context) error {
	version, err := s.version(ctx)
	if err != nil {
		return err
	}
	if version < len(migrations) {
		if err := s.migrate(ctx); err != nil {
			return err
		}
	}

	name := s.opt.Config.Owner
	current, err := ownerName(ctx, s.db)
	if err != nil || current == name {
		return err
	}
	return s.write(ctx, func(tx *sql.Tx) error {
		current, err := ownerName(ctx, tx)
		if err != nil || current == name {
			return err
		}
		if _, err := memberByName(ctx, tx, name); err == nil {
			return config.Errorf(s.dir, "owner: another member already has the name %q", name)
		} else if !isKind(err, KindNotFound) {
			return err
		}
		if current == "" {
			_, err = tx.ExecContext(ctx, "INSERT INTO members (name, is_owner, created_at) VALUES (?, 1, ?)", name, s.now())
		} else {
			_, err = tx.ExecContext(ctx, "UPDATE members SET name = ? WHERE is_owner = 1", name)
		}
		return err
	})
}

// migrate runs the missing migrations. It reads the version again under the write lock, because
// another process may have migrated while this one waited, possibly a newer program.
func (s *Store) migrate(ctx context.Context) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		var version int
		if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
			return err
		}
		if err := checkVersion(version); err != nil {
			return err
		}
		for ; version < len(migrations); version++ {
			if _, err := tx.ExecContext(ctx, migrations[version]); err != nil {
				return fmt.Errorf("migrate the database to version %d: %w", version+1, err)
			}
		}
		_, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", version))
		return err
	})
}

func ownerName(ctx context.Context, q querier) (string, error) {
	var name string
	err := q.QueryRowContext(ctx, "SELECT name FROM members WHERE is_owner = 1").Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return name, err
}

// version returns the schema version. It refuses a database from a newer program.
func (s *Store) version(ctx context.Context) (int, error) {
	var v int
	err := s.retry(ctx, func() error { return s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v) })
	if err != nil {
		return 0, fmt.Errorf("open the database: %w", err)
	}
	return v, checkVersion(v)
}

// Revision returns a number that differs from the last one when another process changed the mailbox
// in between. Changes made through this Store do not count. It is cheap, so it can be polled.
func (s *Store) Revision(ctx context.Context) (int64, error) {
	var v int64
	err := s.retry(ctx, func() error { return s.db.QueryRowContext(ctx, "PRAGMA data_version").Scan(&v) })
	return v, err
}

func checkVersion(v int) error {
	if v > len(migrations) {
		return fail(KindNewer, "the database has version %d and this %s only knows version %d: update %s", v, app.Name, len(migrations), app.Name)
	}
	return nil
}

// querier is a database or a transaction.
type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// write runs fn in a transaction that holds the write lock from its start.
func (s *Store) write(ctx context.Context, fn func(*sql.Tx) error) error {
	return s.transact(ctx, nil, fn)
}

var errNotChecked = errors.New("a process has to be checked first")

// writeChecked is write for a decision that depends on running processes. Checking one can start a
// program, which must not happen while other processes wait for the lock. So the first question for a
// process ends the transaction, the check runs outside and fn starts again. Because fn reads the
// binding again, a session that changed in the meantime leads to a new question.
func (s *Store) writeChecked(ctx context.Context, fn func(tx *sql.Tx, presence func(Process) (Presence, error)) error) error {
	return s.checked(ctx, s.write, fn)
}

// checked does the same with write or read as the transaction.
func (s *Store) checked(ctx context.Context, transaction func(context.Context, func(*sql.Tx) error) error, fn func(tx *sql.Tx, presence func(Process) (Presence, error)) error) error {
	known := map[Process]Presence{}
	for {
		var open Process
		err := transaction(ctx, func(tx *sql.Tx) error {
			return fn(tx, func(p Process) (Presence, error) {
				if p.PID == 0 {
					return Unknown, nil
				}
				if v, ok := known[p]; ok {
					return v, nil
				}
				open = p
				return "", errNotChecked
			})
		})
		if !errors.Is(err, errNotChecked) {
			return err
		}
		known[open] = s.presence(open)
	}
}

// read runs fn on one consistent state of the database.
func (s *Store) read(ctx context.Context, fn func(*sql.Tx) error) error {
	return s.transact(ctx, &sql.TxOptions{ReadOnly: true}, fn)
}

func (s *Store) transact(ctx context.Context, opts *sql.TxOptions, fn func(*sql.Tx) error) error {
	return s.retry(ctx, func() error {
		tx, err := s.db.BeginTx(ctx, opts)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := fn(tx); err != nil {
			return err
		}
		return tx.Commit()
	})
}

// retry repeats fn while other processes hold a lock. SQLite waits by itself in most cases, but some
// locks, such as the one for switching to WAL, fail at once. A failed attempt was rolled back, so
// repeating it cannot store anything twice.
func (s *Store) retry(ctx context.Context, fn func() error) error {
	deadline := time.Now().Add(busyLimit)
	for {
		err := fn()
		if err == nil || !isBusy(err) || time.Now().After(deadline) {
			return explain(s.dir, err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(5+rand.IntN(45)) * time.Millisecond):
		}
	}
}

// explain names the directory when it cannot be written. SQLite only says "unable to open database
// file" then, also for reading, because WAL mode needs files next to the database.
func explain(dir string, err error) error {
	var e *sqlite.Error
	blocked := errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EROFS)
	if errors.As(err, &e) {
		code := e.Code() & 0xff
		blocked = code == sqlite3.SQLITE_CANTOPEN || code == sqlite3.SQLITE_READONLY
	}
	if !blocked {
		return err
	}
	return fmt.Errorf("%s has to be writable, also for reading messages. The sandbox of an AI client may block it, then allow the directory there: %w", dir, err)
}

func isBusy(err error) bool {
	var e *sqlite.Error
	if !errors.As(err, &e) {
		return false
	}
	switch e.Code() & 0xff {
	case sqlite3.SQLITE_BUSY, sqlite3.SQLITE_LOCKED, sqlite3.SQLITE_PROTOCOL:
		return true
	}
	return false
}

func isKind(err error, kind Kind) bool {
	var e *Error
	return errors.As(err, &e) && e.Kind == kind
}

// Times are stored as milliseconds since 1970.
func (s *Store) now() int64 { return s.opt.Now().UnixMilli() }

func toTime(ms int64) time.Time { return time.UnixMilli(ms).UTC() }

func toTimePtr(ms sql.NullInt64) *time.Time {
	if !ms.Valid {
		return nil
	}
	t := toTime(ms.Int64)
	return &t
}

// collect runs a query and scans every row.
func collect[T any](ctx context.Context, q querier, scan func(*sql.Rows) (T, error), query string, args ...any) ([]T, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []T{}
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, v)
	}
	return list, rows.Err()
}
