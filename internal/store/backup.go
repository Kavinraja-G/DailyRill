package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	backupPrefix     = "dailyrill-"
	preUpgradePrefix = "before-upgrade-from-v"
	keepBackups      = 7
	keepPreUpgrade   = 3
	stampLayout      = "20060102T150405.000Z"
)

type backupState struct {
	mu      sync.Mutex // one backup at a time
	errMu   sync.Mutex
	lastErr error
}

type Backup struct {
	Name      string    `json:"name"`
	Size      int64     `json:"size"`
	CreatedAt time.Time `json:"created_at"`
}

func (s *Store) backupDir() string { return filepath.Join(s.dir, "backups") }

// ErrOwnBackups is returned for Postgres, which has better tools for this.
var ErrOwnBackups = errors.New("DailyRill does not back up Postgres; use pg_dump or your provider's backups")

// Backup writes a verified copy of the database and removes old ones. Reading
// and writing continue meanwhile.
func (s *Store) Backup(ctx context.Context) (string, error) {
	if s.w.pg {
		return "", ErrOwnBackups
	}
	path, err := s.backup(ctx, backupPrefix)
	if err == nil {
		err = prune(s.backupDir(), backupPrefix, s.KeepBackups)
	}
	s.backups.errMu.Lock()
	s.backups.lastErr = err
	s.backups.errMu.Unlock()
	return path, err
}

func (s *Store) backup(ctx context.Context, prefix string) (string, error) {
	s.backups.mu.Lock()
	defer s.backups.mu.Unlock()
	if err := os.MkdirAll(s.backupDir(), 0o700); err != nil {
		return "", err
	}
	final := filepath.Join(s.backupDir(), prefix+time.Now().UTC().Format(stampLayout)+".db")
	tmp := final + ".tmp"
	defer os.Remove(tmp)

	// Its own connection, so a long copy does not block the writer.
	db, err := sql.Open("sqlite", dsn(filepath.Join(s.dir, dbName)))
	if err != nil {
		return "", err
	}
	_, err = db.ExecContext(ctx, "VACUUM INTO ?", tmp)
	if err = errors.Join(err, db.Close()); err != nil {
		return "", fmt.Errorf("copy database: %w", err)
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		return "", err
	}
	if err := syncFile(tmp); err != nil {
		return "", err
	}
	if err := Verify(ctx, tmp); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, final); err != nil {
		return "", err
	}
	syncDir(s.backupDir())
	return final, nil
}

// Backups lists backups, newest first, and the error of the latest run, if any.
func (s *Store) Backups() ([]Backup, error, error) {
	if s.w.pg {
		return []Backup{}, nil, nil
	}
	entries, err := os.ReadDir(s.backupDir())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, nil, err
	}
	list := []Backup{}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || filepath.Ext(e.Name()) != ".db" {
			continue
		}
		// The file's own date changes when someone copies the folder.
		at, err := time.Parse(stampLayout, stamp(e.Name()))
		if err != nil {
			at = info.ModTime().UTC()
		}
		list = append(list, Backup{e.Name(), info.Size(), at})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].CreatedAt.After(list[j].CreatedAt) })
	for i := range list {
		list[i].CreatedAt = list[i].CreatedAt.Truncate(time.Second)
	}
	s.backups.errMu.Lock()
	defer s.backups.errMu.Unlock()
	return list, s.backups.lastErr, nil
}

// Verify checks that path is an intact DailyRill database.
func Verify(ctx context.Context, path string) error {
	if _, err := os.Stat(path); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", fileURI(path, "mode=ro&immutable=1"))
	if err != nil {
		return err
	}
	defer db.Close()
	var result string
	if err := db.QueryRowContext(ctx, "PRAGMA integrity_check(1)").Scan(&result); err != nil {
		return fmt.Errorf("integrity check: %w", err)
	}
	if result != "ok" {
		return fmt.Errorf("integrity check failed: %s", result)
	}
	var n int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM meta").Scan(&n); err != nil {
		return errors.New("this file is not a DailyRill database")
	}
	return nil
}

// Restore replaces the database in dir with a backup. The current database is
// kept beside it and its new name returned. The server must be stopped.
func Restore(ctx context.Context, dir, backup string) (kept string, err error) {
	unlock, err := Lock(dir)
	if err != nil {
		return "", err
	}
	defer unlock()
	path := filepath.Join(dir, dbName)
	tmp := path + ".restoring"
	removeTmp := func() {
		for _, suffix := range []string{"", "-wal", "-shm"} {
			os.Remove(tmp + suffix)
		}
	}
	removeTmp() // left by an interrupted restore
	defer removeTmp()
	if err := copyWithLog(ctx, tmp, backup); err != nil {
		return "", err
	}
	if err := Verify(ctx, tmp); err != nil {
		return "", err
	}
	if _, err := os.Stat(path); err == nil {
		// Move the write-ahead log too: it holds the newest changes.
		kept = filepath.Join(dir, "before-restore-"+time.Now().UTC().Format(stampLayout)+".db")
		for _, suffix := range []string{"-wal", "-shm", ""} {
			if err := os.Rename(path+suffix, kept+suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
				return "", err
			}
		}
	}
	if err := os.Rename(tmp, path); err != nil {
		return kept, err
	}
	syncDir(dir)
	return kept, nil
}

// Lock makes sure one server uses dir at a time. SQLite's own file lock works
// on every platform and is released by the system if the process dies.
func Lock(dir string) (unlock func(), err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", fileURI(filepath.Join(dir, "server.lock"), ""))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("BEGIN EXCLUSIVE"); err != nil {
		db.Close()
		if strings.Contains(err.Error(), "locked") {
			return nil, ErrInUse
		}
		return nil, err
	}
	return func() { db.Close() }, nil
}

// stamp is the part of a backup's name that says when it was made.
func stamp(name string) string {
	name = strings.TrimSuffix(name, ".db")
	return name[max(0, len(name)-len(stampLayout)):]
}

func prune(dir, prefix string, keep int) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var names []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), prefix) && strings.HasSuffix(e.Name(), ".db") {
			names = append(names, e.Name())
		}
	}
	if len(names) <= keep {
		return nil
	}
	sort.Slice(names, func(i, j int) bool { return stamp(names[i]) > stamp(names[j]) })
	for _, name := range names[keep:] {
		if e := os.Remove(filepath.Join(dir, name)); !errors.Is(e, os.ErrNotExist) { // another run may be faster
			err = errors.Join(err, e)
		}
	}
	return err
}

// copyWithLog copies a database. One that an earlier restore set aside after a
// crash has its newest changes in a write-ahead log beside it; those are merged
// into the copy. src itself is not touched.
func copyWithLog(ctx context.Context, dst, src string) error {
	if err := copyFile(dst, src); err != nil {
		return err
	}
	if err := copyFile(dst+"-wal", src+"-wal"); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	db, err := sql.Open("sqlite", dsn(dst))
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
	return errors.Join(err, db.Close(), syncFile(dst))
}

func copyFile(dst, src string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Sync(), out.Close())
}

func syncFile(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

// syncDir makes a rename durable. Windows cannot sync folders, so errors are ignored.
func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
}
