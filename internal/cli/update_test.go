package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fakeReleases serves releases the way GitHub does: .../latest redirects to
// the newest tag's page, and downloads redirect to where the file is kept.
type fakeReleases struct {
	latest   string
	releases map[string]map[string][]byte // tag → file name → contents
}

func (f *fakeReleases) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/releases/latest":
		http.Redirect(w, r, "/releases/tag/"+f.latest, http.StatusFound)
	case strings.HasPrefix(r.URL.Path, "/releases/download/"):
		http.Redirect(w, r, "/storage/"+strings.TrimPrefix(r.URL.Path, "/releases/download/"), http.StatusFound)
	case strings.HasPrefix(r.URL.Path, "/storage/"):
		tag, name, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/storage/"), "/")
		body, ok := f.releases[tag][name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(body)
	default:
		http.NotFound(w, r)
	}
}

// release builds a release's files: an archive for this machine holding a
// "jove" that says it's version (or says, if given), and its checksums.
func release(t *testing.T, version string, says ...string) map[string][]byte {
	t.Helper()
	claim := version
	if len(says) > 0 {
		claim = says[0]
	}
	script := []byte(fmt.Sprintf("#!/bin/sh\necho jove %s\n", claim))
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "jove", Mode: 0o755, Size: int64(len(script)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	tw.Write(script)
	tw.Close()
	gz.Close()
	asset := fmt.Sprintf("jove_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	sum := sha256.Sum256(buf.Bytes())
	return map[string][]byte{
		asset:           buf.Bytes(),
		"checksums.txt": []byte(fmt.Sprintf("%s  jove_other_os.tar.gz\n%s  %s\n", strings.Repeat("0", 64), hex.EncodeToString(sum[:]), asset)),
	}
}

// newUpdater returns an updater for a jove at version, installed in a
// temporary directory, that downloads from f.
func newUpdater(t *testing.T, f *fakeReleases, version string) (*updater, *bytes.Buffer) {
	t.Helper()
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("releases are built for macOS and Linux only")
	}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	exe := filepath.Join(t.TempDir(), "jove")
	if err := os.WriteFile(exe, []byte("old jove"), 0o755); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	return &updater{
		releases: srv.URL + "/releases",
		client:   srv.Client(),
		goos:     runtime.GOOS,
		goarch:   runtime.GOARCH,
		exe:      exe,
		current:  version,
		out:      &out,
	}, &out
}

// installed is what the jove file now holds.
func installed(t *testing.T, u *updater) string {
	t.Helper()
	b, err := os.ReadFile(u.exe)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// leftovers are files other than jove in its directory.
func leftovers(t *testing.T, u *updater) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(u.exe))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if e.Name() != "jove" {
			names = append(names, e.Name())
		}
	}
	return names
}

func TestUpdateInstallsTheLatestRelease(t *testing.T) {
	f := &fakeReleases{latest: "v0.3.0", releases: map[string]map[string][]byte{"v0.3.0": release(t, "v0.3.0")}}
	u, out := newUpdater(t, f, "v0.2.0")
	if err := u.update(context.Background(), "", false); err != nil {
		t.Fatalf("update: %v\n%s", err, out)
	}
	contains(t, out.String(), "Downloading jove v0.3.0", "Updated jove v0.2.0 → v0.3.0", "Restart any runner")
	if got := installed(t, u); !strings.Contains(got, "echo jove v0.3.0") {
		t.Errorf("installed jove is %q, want the v0.3.0 release", got)
	}
	if fi, err := os.Stat(u.exe); err != nil || fi.Mode().Perm() != 0o755 {
		t.Errorf("installed jove's mode is %v (%v), want 0755", fi.Mode(), err)
	}
	if l := leftovers(t, u); len(l) > 0 {
		t.Errorf("files left next to jove: %v", l)
	}
}

func TestUpdateInstallsAPinnedVersion(t *testing.T) {
	f := &fakeReleases{latest: "v0.3.0", releases: map[string]map[string][]byte{
		"v0.3.0": release(t, "v0.3.0"),
		"v0.1.0": release(t, "v0.1.0"),
	}}
	u, out := newUpdater(t, f, "v0.2.0-14-g8aec33e")
	if err := u.update(context.Background(), "0.1.0", false); err != nil {
		t.Fatalf("update: %v\n%s", err, out)
	}
	if got := installed(t, u); !strings.Contains(got, "echo jove v0.1.0") {
		t.Errorf("installed jove is %q, want the v0.1.0 release", got)
	}
}

func TestUpdateLeavesJoveAlone(t *testing.T) {
	f := &fakeReleases{latest: "v0.3.0", releases: map[string]map[string][]byte{
		"v0.3.0": release(t, "v0.3.0"),
		"v0.4.0": release(t, "v0.4.0", "v0.0.1"), // says it's another version
	}}
	tamper := func(files map[string][]byte) map[string][]byte {
		out := map[string][]byte{}
		for k, v := range files {
			if strings.HasSuffix(k, ".tar.gz") {
				v = append(append([]byte{}, v...), 0)
			}
			out[k] = v
		}
		return out
	}
	f.releases["v0.5.0"] = tamper(release(t, "v0.5.0"))

	for _, tc := range []struct {
		name    string
		current string
		pin     string
		wantOut string // printed, with no error
		wantErr string
	}{
		{name: "already the latest", current: "v0.3.0", wantOut: "v0.3.0 is the latest release"},
		{name: "already the pinned version", current: "v0.3.0", pin: "v0.3.0", wantOut: "v0.3.0 is already installed"},
		{name: "newer than the latest", current: "v0.4.1", wantOut: "newer than the latest release (v0.3.0)"},
		{name: "built from source", current: "v0.2.0-14-g8aec33e", wantErr: "was built from source"},
		{name: "dev build", current: "dev", wantErr: "was built from source"},
		{name: "no such release", current: "v0.3.0", pin: "v9.9.9", wantErr: "there's no jove release v9.9.9"},
		{name: "checksum mismatch", current: "v0.3.0", pin: "v0.5.0", wantErr: "doesn't match the release's checksum"},
		{name: "binary claims another version", current: "v0.3.0", pin: "v0.4.0", wantErr: `says it's "jove v0.0.1"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u, out := newUpdater(t, f, tc.current)
			err := u.update(context.Background(), tc.pin, false)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("update: got error %v, want one containing %q", err, tc.wantErr)
				}
			} else {
				if err != nil {
					t.Fatalf("update: %v", err)
				}
				contains(t, out.String(), tc.wantOut)
			}
			if got := installed(t, u); got != "old jove" {
				t.Errorf("jove was replaced with %q", got)
			}
			if l := leftovers(t, u); len(l) > 0 {
				t.Errorf("files left next to jove: %v", l)
			}
		})
	}
}

func TestUpdateForceReplacesASourceBuild(t *testing.T) {
	f := &fakeReleases{latest: "v0.3.0", releases: map[string]map[string][]byte{"v0.3.0": release(t, "v0.3.0")}}
	u, out := newUpdater(t, f, "dev")
	if err := u.update(context.Background(), "", true); err != nil {
		t.Fatalf("update --force: %v\n%s", err, out)
	}
	if got := installed(t, u); !strings.Contains(got, "echo jove v0.3.0") {
		t.Errorf("installed jove is %q, want the v0.3.0 release", got)
	}
}

func TestUpdateSaysHowToReinstallWhenItCantWrite(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write to any directory")
	}
	f := &fakeReleases{latest: "v0.3.0", releases: map[string]map[string][]byte{"v0.3.0": release(t, "v0.3.0")}}
	u, _ := newUpdater(t, f, "v0.2.0")
	dir := filepath.Dir(u.exe)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })

	err := u.update(context.Background(), "", false)
	const want = "reinstall with: curl -fsSL https://tools.grandimam.net/jove/install.sh | sh"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("update: got error %v, want one containing %q", err, want)
	}
	if got := installed(t, u); got != "old jove" {
		t.Errorf("jove was replaced with %q", got)
	}
}

func TestNewer(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"v0.3.0", "v0.2.9", true},
		{"v0.10.0", "v0.9.0", true},
		{"v1.0.0", "v0.99.99", true},
		{"v0.2.0", "v0.2.0", false},
		{"v0.2.0", "v0.3.0", false},
		{"dev", "v0.1.0", false},
		{"v0.2.0-14-g8aec33e", "v0.2.0", false},
	} {
		if got := newer(tc.a, tc.b); got != tc.want {
			t.Errorf("newer(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}
