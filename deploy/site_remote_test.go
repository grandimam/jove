// Package deploy holds no Go code. Its tests run site-remote.sh, the part of
// publishing the installation site that runs on the server, in a fake home
// directory, with stand-ins for curl (the gateway's check), flock and mv.
package deploy

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const release = "20261204T120000Z-761267a"

// host is a fake home directory on the server.
type host struct {
	t       *testing.T
	home    string
	base    string // ~/jove-site
	curlLog string
	env     []string
}

func newHost(t *testing.T) *host {
	t.Helper()
	home := t.TempDir()
	bin := t.TempDir()
	h := &host{t: t, home: home, base: filepath.Join(home, "jove-site"), curlLog: filepath.Join(bin, "curl.log")}
	// Lightsail has util-linux flock and GNU mv; these stand-ins accept only
	// the calls the script makes, and let the tests run on macOS too.
	writeFile(t, filepath.Join(bin, "flock"), `#!/bin/sh
[ "$#" -eq 3 ] && [ "$1" = -w ] && [ "$3" = 9 ] || { echo "flock: unexpected arguments: $*" >&2; exit 2; }
`, 0o755)
	writeFile(t, filepath.Join(bin, "mv"), `#!/bin/sh
[ "$#" -eq 3 ] && [ "$1" = -Tf ] || { echo "mv: unexpected arguments: $*" >&2; exit 2; }
exec perl -e 'rename($ARGV[0], $ARGV[1]) or die "mv: $!\n"' "$2" "$3"
`, 0o755)
	// curl stands in for the gateway: it logs its arguments and the index.html
	// that ~/jove-site/current leads to, and fails when CURL_FAIL is set.
	writeFile(t, filepath.Join(bin, "curl"), `#!/bin/sh
printf '%s\n' "$*" >>"$CURL_LOG"
cat "$HOME/jove-site/current/index.html" >>"$CURL_LOG" 2>/dev/null || echo "(no current)" >>"$CURL_LOG"
[ -z "$CURL_FAIL" ]
`, 0o755)
	h.env = append(os.Environ(), "HOME="+home, "PATH="+bin+":"+os.Getenv("PATH"), "CURL_LOG="+h.curlLog, "CURL_FAIL=")
	return h
}

// site is a build of the site whose index.html says index.
func site(index string) map[string]string {
	return map[string]string{"index.html": index, "install.sh": "#!/bin/sh\n", "assets/app.js": "app"}
}

// upload puts a build where deploy-site.sh uploads it, packed the way it
// packs dist/site, with modes that only the owner can read.
func (h *host) upload(id string, files map[string]string) {
	h.t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	must(h.t, tw.WriteHeader(&tar.Header{Name: "./", Typeflag: tar.TypeDir, Mode: 0o700}))
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	dirs := map[string]bool{}
	for _, name := range names {
		if dir := path.Dir(name); dir != "." && !dirs[dir] {
			dirs[dir] = true
			must(h.t, tw.WriteHeader(&tar.Header{Name: "./" + dir + "/", Typeflag: tar.TypeDir, Mode: 0o700}))
		}
		body := files[name]
		must(h.t, tw.WriteHeader(&tar.Header{Name: "./" + name, Typeflag: tar.TypeReg, Mode: 0o600, Size: int64(len(body))}))
		_, err := tw.Write([]byte(body))
		must(h.t, err)
	}
	must(h.t, tw.Close())
	must(h.t, gz.Close())
	h.uploadBytes(id, buf.Bytes())
}

func (h *host) uploadBytes(id string, b []byte) {
	h.t.Helper()
	writeFile(h.t, h.archive(id), string(b), 0o600)
}

// archive is where deploy-site.sh uploads a build: the home directory, which
// is writable even when ~/jove-site isn't.
func (h *host) archive(id string) string { return filepath.Join(h.home, "jove-site-"+id+".tar.gz") }

// published sets up a release as an earlier publish left it, and points
// current at it when current is true.
func (h *host) published(id, index string, current bool) {
	h.t.Helper()
	dir := filepath.Join(h.base, "releases", id)
	must(h.t, os.MkdirAll(dir, 0o755))
	writeFile(h.t, filepath.Join(dir, "index.html"), index, 0o644)
	writeFile(h.t, filepath.Join(dir, "install.sh"), "#!/bin/sh\n", 0o644)
	if current {
		os.Remove(filepath.Join(h.base, "current"))
		must(h.t, os.Symlink("releases/"+id, filepath.Join(h.base, "current")))
	}
}

// run runs site-remote.sh as deploy-site.sh does, with extra environment.
func (h *host) run(id string, env ...string) (string, error) {
	h.t.Helper()
	script, err := filepath.Abs("site-remote.sh")
	must(h.t, err)
	cmd := exec.Command("bash", script, id)
	cmd.Dir = h.home
	cmd.Env = append(append([]string{}, h.env...), env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// current is where ~/jove-site/current points, or "" if it doesn't exist.
func (h *host) current() string {
	h.t.Helper()
	target, err := os.Readlink(filepath.Join(h.base, "current"))
	if errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	must(h.t, err)
	return target
}

// releases are the names in ~/jove-site/releases, oldest first.
func (h *host) releases() []string {
	h.t.Helper()
	entries, err := os.ReadDir(filepath.Join(h.base, "releases"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	must(h.t, err)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// checks are the curl calls made, each as its arguments and the index.html
// that current led to at the time.
func (h *host) checks() [][2]string {
	h.t.Helper()
	b, err := os.ReadFile(h.curlLog)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	must(h.t, err)
	lines := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	var calls [][2]string
	for i := 0; i+1 < len(lines); i += 2 {
		calls = append(calls, [2]string{lines[i], lines[i+1]})
	}
	return calls
}

func TestPublishFirstRelease(t *testing.T) {
	h := newHost(t)
	h.upload(release, site("new"))
	if out, err := h.run(release); err != nil {
		t.Fatalf("site-remote.sh: %v\n%s", err, out)
	}

	if got, want := h.current(), "releases/"+release; got != want {
		t.Errorf("current → %q, want the relative %q", got, want)
	}
	if b, err := os.ReadFile(filepath.Join(h.base, "current", "index.html")); err != nil || string(b) != "new" {
		t.Errorf("current/index.html is %q (%v), want the new build's", b, err)
	}
	if _, err := os.Stat(h.archive(release)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the upload is still there (%v)", err)
	}

	// The gateway's container reads the files as another user.
	dir := filepath.Join(h.base, "releases", release)
	for name, want := range map[string]fs.FileMode{
		h.base:                              0o755,
		filepath.Join(h.base, "releases"):   0o755,
		dir:                                 0o555,
		filepath.Join(dir, "assets"):        0o555,
		filepath.Join(dir, "index.html"):    0o444,
		filepath.Join(dir, "install.sh"):    0o444,
		filepath.Join(dir, "assets/app.js"): 0o444,
	} {
		fi, err := os.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm()&want != want {
			t.Errorf("%s has mode %v, want at least %v", name, fi.Mode().Perm(), want)
		}
	}

	calls := h.checks()
	if len(calls) != 1 {
		t.Fatalf("curl ran %d times, want once: %q", len(calls), calls)
	}
	args, seen := calls[0][0], calls[0][1]
	for _, want := range []string{"-fsS", "--fail-early", "--resolve tools.grandimam.net:443:127.0.0.1", "https://tools.grandimam.net/jove/ https://tools.grandimam.net/jove/install.sh"} {
		if !strings.Contains(args, want) {
			t.Errorf("curl %s: missing %q", args, want)
		}
	}
	if seen != "new" {
		t.Errorf("during the check current led to %q, want the new build", seen)
	}

	// The container sees ~/jove-site at another path, /srv/jove-site, so the
	// link has to work from there too.
	moved := filepath.Join(t.TempDir(), "srv-jove-site")
	if err := os.Rename(h.base, moved); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(moved, "current", "index.html")); err != nil || string(b) != "new" {
		t.Errorf("seen from another path, current/index.html is %q (%v), want the new build's", b, err)
	}
}

func TestPublishSwitchesBackWhenTheCheckFails(t *testing.T) {
	h := newHost(t)
	old := "20261201T000000Z-1111111"
	h.published(old, "old", true)
	h.upload(release, site("new"))
	out, err := h.run(release, "CURL_FAIL=1")
	if err == nil {
		t.Fatalf("site-remote.sh succeeded, want it to fail:\n%s", out)
	}
	if !strings.Contains(out, "current is back on releases/"+old) {
		t.Errorf("output doesn't say current is back on the old release:\n%s", out)
	}
	if got, want := h.current(), "releases/"+old; got != want {
		t.Errorf("current → %q, want %q", got, want)
	}
	if got := h.releases(); len(got) != 1 || got[0] != old {
		t.Errorf("releases are %q, want only %q", got, old)
	}
	if calls := h.checks(); len(calls) != 1 || calls[0][1] != "new" {
		t.Errorf("checks %q, want one, made while current led to the new build", calls)
	}
}

func TestFirstPublishFailingItsCheckPublishesNothing(t *testing.T) {
	h := newHost(t)
	h.upload(release, site("new"))
	out, err := h.run(release, "CURL_FAIL=1")
	if err == nil {
		t.Fatalf("site-remote.sh succeeded, want it to fail:\n%s", out)
	}
	if got := h.current(); got != "" {
		t.Errorf("current → %q, want no current", got)
	}
	if got := h.releases(); len(got) != 0 {
		t.Errorf("releases are %q, want none", got)
	}
}

func TestPublishRefusesAnIncompleteBuild(t *testing.T) {
	for name, upload := range map[string]func(h *host){
		"no install.sh":    func(h *host) { h.upload(release, map[string]string{"index.html": "new"}) },
		"empty index":      func(h *host) { h.upload(release, site("")) },
		"not an archive":   func(h *host) { h.uploadBytes(release, []byte("not a tarball")) },
		"nothing uploaded": func(h *host) {},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHost(t)
			old := "20261201T000000Z-1111111"
			h.published(old, "old", true)
			upload(h)
			out, err := h.run(release)
			if err == nil {
				t.Fatalf("site-remote.sh succeeded, want it to fail:\n%s", out)
			}
			if got, want := h.current(), "releases/"+old; got != want {
				t.Errorf("current → %q, want %q", got, want)
			}
			if got := h.releases(); len(got) != 1 || got[0] != old {
				t.Errorf("releases are %q, want only %q", got, old)
			}
			if calls := h.checks(); len(calls) != 0 {
				t.Errorf("curl ran: %q", calls)
			}
			if _, err := os.Stat(h.archive(release)); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the upload is still there (%v)", err)
			}
		})
	}
}

func TestPublishKeepsTheNewestFiveReleases(t *testing.T) {
	h := newHost(t)
	var old []string
	for _, day := range []string{"01", "02", "03", "04", "05", "06"} {
		id := "202611" + day + "T000000Z-abcdef0"
		old = append(old, id)
		h.published(id, "old "+day, day == "06")
	}
	h.upload(release, site("new"))
	if out, err := h.run(release); err != nil {
		t.Fatalf("site-remote.sh: %v\n%s", err, out)
	}
	want := append(append([]string{}, old[2:]...), release)
	if got := h.releases(); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("releases are %q, want %q", got, want)
	}
}

func TestPublishRejectsBadReleaseNames(t *testing.T) {
	for _, id := range []string{"", "../outside", "761267a-20261204T120000Z", "20261204T120000Z-../../x", "20261204T120000Z-761267a/.."} {
		h := newHost(t)
		if out, err := h.run(id); err == nil {
			t.Errorf("site-remote.sh %q succeeded, want it to refuse:\n%s", id, out)
		}
		if _, err := os.Stat(h.base); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("site-remote.sh %q created %s (%v)", id, h.base, err)
		}
	}
}

func TestPublishRefusesACurrentThatIsntALink(t *testing.T) {
	h := newHost(t)
	must(t, os.MkdirAll(filepath.Join(h.base, "current"), 0o755))
	h.upload(release, site("new"))
	out, err := h.run(release)
	if err == nil || !strings.Contains(out, "must be a link to a release") {
		t.Fatalf("site-remote.sh: %v, want it to refuse a current directory:\n%s", err, out)
	}
	if fi, err := os.Lstat(filepath.Join(h.base, "current")); err != nil || !fi.IsDir() {
		t.Errorf("current was changed (%v)", err)
	}
}

func TestPublishSaysHowToFixADirectoryItCantWrite(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write to any directory")
	}
	// As when Docker creates ~/jove-site, as root, for the gateway's mount:
	// empty, or holding releases from before.
	for name, releases := range map[string]bool{"empty": false, "with releases": true} {
		t.Run(name, func(t *testing.T) {
			h := newHost(t)
			must(t, os.MkdirAll(h.base, 0o755))
			if releases {
				must(t, os.MkdirAll(filepath.Join(h.base, "releases"), 0o755))
			}
			must(t, os.Chmod(h.base, 0o555))
			t.Cleanup(func() { os.Chmod(h.base, 0o755) })
			h.upload(release, site("new"))
			out, err := h.run(release)
			if err == nil || !strings.Contains(out, "sudo chown -R") {
				t.Fatalf("site-remote.sh: %v, want it to say how to take ownership:\n%s", err, out)
			}
			if _, err := os.Stat(h.archive(release)); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the upload is still there (%v)", err)
			}
		})
	}
}

func writeFile(t *testing.T, name, body string, mode fs.FileMode) {
	t.Helper()
	must(t, os.WriteFile(name, []byte(body), mode))
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
