package server_test

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"jove.run/jove/internal/server"
	"jove.run/jove/internal/store"
)

// backupHealth starts a server on a database file in a fresh directory,
// lets setup prepare that directory, and returns /v1/health's body.
func backupHealth(t *testing.T, setup func(backups string)) (body string, again func() string) {
	t.Helper()
	dir := t.TempDir()
	setup(filepath.Join(dir, "backups"))
	st, err := store.Open(context.Background(), filepath.Join(dir, "jove.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	_, url, _ := newServerWith(t, server.Config{Store: st})
	get := func() string {
		t.Helper()
		resp, err := http.Get(url + "/v1/health")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("health: %d %s %v", resp.StatusCode, b, err)
		}
		return string(b)
	}
	return get(), get
}

// backup makes a finished backup taken age ago, as deploy/jove-backup.sh names it.
func backup(t *testing.T, backups string, age time.Duration) string {
	t.Helper()
	dir := filepath.Join(backups, time.Now().Add(-age).UTC().Format("20060102T150405Z"))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func mkdir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestHealthReportsBackups(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, backups string)
		want  string
	}{
		{"no backups directory", func(*testing.T, string) {}, `{"status":"ok","version":"test"}`},
		{"empty", func(t *testing.T, b string) { mkdir(t, b) }, `{"status":"ok","version":"test","backups":"missing"}`},
		{"only unfinished or unrelated", func(t *testing.T, b string) {
			mkdir(t, filepath.Join(b, ".partial-"+time.Now().UTC().Format("20060102T150405Z")))
			mkdir(t, filepath.Join(b, "lost+found"))
			if err := os.WriteFile(filepath.Join(b, time.Now().UTC().Format("20060102T150405Z")), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}, `{"status":"ok","version":"test","backups":"missing"}`},
		{"recent", func(t *testing.T, b string) { backup(t, b, 25*time.Hour) }, `{"status":"ok","version":"test","backups":"ok"}`},
		{"stale", func(t *testing.T, b string) { backup(t, b, 27*time.Hour) }, `{"status":"ok","version":"test","backups":"stale"}`},
		{"newest counts", func(t *testing.T, b string) {
			backup(t, b, 50*time.Hour)
			backup(t, b, time.Hour)
			backup(t, b, 27*time.Hour)
		}, `{"status":"ok","version":"test","backups":"ok"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := backupHealth(t, func(b string) { tc.setup(t, b) })
			if got != tc.want+"\n" {
				t.Errorf("health = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestHealthCachesBackups(t *testing.T) {
	var newest string
	got, again := backupHealth(t, func(b string) { newest = backup(t, b, time.Hour) })
	if got != `{"status":"ok","version":"test","backups":"ok"}`+"\n" {
		t.Fatalf("health = %s", got)
	}
	// Health doesn't look again within the minute.
	if err := os.Remove(newest); err != nil {
		t.Fatal(err)
	}
	if got := again(); got != `{"status":"ok","version":"test","backups":"ok"}`+"\n" {
		t.Fatalf("health right after = %s", got)
	}
}
