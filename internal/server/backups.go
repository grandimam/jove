package server

import (
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"jove.run/jove/internal/api"
)

const (
	// backupMaxAge is how old the newest backup may be before health calls
	// the backups stale: a day, plus room for a slow or late daily run.
	backupMaxAge = 26 * time.Hour
	// backupCheckEvery is how long health reuses what it found, so checking
	// health stays cheap however often it's asked.
	backupCheckEvery = time.Minute
	// backupStamp is how deploy/jove-backup.sh names a finished backup's
	// directory, in UTC. One still being written is .partial-<stamp>.
	backupStamp = "20060102T150405Z"
)

// backupCheck tells health whether the daily backups are keeping up. They
// go in <db dir>/backups (deploy/jove-backup.sh, docs/operations.md); a
// server without that directory doesn't keep them, and health says nothing.
type backupCheck struct {
	dir string // "" when the database isn't a file
	log *slog.Logger

	mu     sync.Mutex
	at     time.Time // when status was worked out; zero if never
	status string
}

func newBackupCheck(dbPath string, log *slog.Logger) *backupCheck {
	c := &backupCheck{log: log}
	if dbPath != "" {
		c.dir = filepath.Join(filepath.Dir(dbPath), "backups")
	}
	return c
}

// Status is api.BackupsOK, api.BackupsStale or api.BackupsMissing, or ""
// when there's no backups directory. It looks again at most once every
// backupCheckEvery.
func (c *backupCheck) Status(now time.Time) string {
	if c.dir == "" {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.at.IsZero() && now.Sub(c.at) < backupCheckEvery {
		return c.status
	}
	status, err := backupStatus(c.dir, now)
	if err != nil {
		c.log.Warn("couldn't check the backups", "dir", c.dir, "err", err)
	}
	c.status, c.at = status, now
	return status
}

// backupStatus judges the newest finished backup in dir by the time in its
// name. It returns "" if dir doesn't exist, and api.BackupsMissing, with the
// error, if dir can't be read.
func backupStatus(dir string, now time.Time) (string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return api.BackupsMissing, err
	}
	var newest time.Time
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		t, err := time.Parse(backupStamp, e.Name())
		if err == nil && t.After(newest) {
			newest = t
		}
	}
	switch {
	case newest.IsZero():
		return api.BackupsMissing, nil
	case now.Sub(newest) > backupMaxAge:
		return api.BackupsStale, nil
	}
	return api.BackupsOK, nil
}
