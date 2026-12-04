package cli

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

// releasesURL is where jove's releases are published, the same place
// install.sh downloads from. Tests point it at a fake.
var releasesURL = "https://github.com/grandimam/jove/releases"

// installCommand reinstalls jove with the installer from the public site.
const installCommand = "curl -fsSL https://tools.grandimam.net/jove/install.sh | sh"

// maxBinary caps how much of an archive is read as the binary: a release is
// about 12 MB, so anything near this is not one.
const maxBinary = 256 << 20

func updateCmd() *cobra.Command {
	var version string
	var force bool
	cmd := &cobra.Command{
		Use:   "update",
		Short: "Update jove to the latest release",
		Long: `Update replaces this jove with the latest release, downloaded the same way
as the installer: the build for this OS and CPU, checked against the
release's SHA-256 checksums before it's installed.

Runners already running keep the old version until you restart them.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			exe, err := os.Executable()
			if err != nil {
				return fmt.Errorf("can't find this jove's own file: %w", err)
			}
			if exe, err = filepath.EvalSymlinks(exe); err != nil {
				return fmt.Errorf("can't find this jove's own file: %w", err)
			}
			u := &updater{
				releases: releasesURL,
				client:   &http.Client{Timeout: 5 * time.Minute},
				goos:     runtime.GOOS,
				goarch:   runtime.GOARCH,
				exe:      exe,
				current:  Version,
				out:      cmd.OutOrStdout(),
			}
			return u.update(cmd.Context(), version, force)
		},
	}
	cmd.Flags().StringVar(&version, "version", "", "install this release, such as v0.2.0, instead of the latest")
	cmd.Flags().BoolVar(&force, "force", false, "install even if this jove is the same or newer, or was built from source")
	return cmd
}

// updater downloads a release and puts it in place of exe.
type updater struct {
	releases string // base URL of the releases, without a trailing slash
	client   *http.Client
	goos     string
	goarch   string
	exe      string // the file to replace, symbolic links resolved
	current  string // the running version
	out      io.Writer
}

func (u *updater) update(ctx context.Context, want string, force bool) error {
	if (u.goos != "darwin" && u.goos != "linux") || (u.goarch != "amd64" && u.goarch != "arm64") {
		return fmt.Errorf("there's no jove release for %s/%s (macOS and Linux on amd64 or arm64 only)", u.goos, u.goarch)
	}
	pinned := want != ""
	if pinned {
		if !strings.HasPrefix(want, "v") {
			want = "v" + want
		}
	} else {
		latest, err := u.latest(ctx)
		if err != nil {
			return err
		}
		want = latest
	}

	if !force {
		switch {
		case want == u.current:
			if pinned {
				fmt.Fprintf(u.out, "jove %s is already installed.\n", want)
			} else {
				fmt.Fprintf(u.out, "jove %s is the latest release; nothing to update.\n", want)
			}
			return nil
		case !pinned && !isRelease(u.current):
			return fmt.Errorf("this jove (%s) was built from source, so the latest release (%s) may be older than it\n  Rebuild from source to update it, or pass --force to install %s anyway.", u.current, want, want)
		case !pinned && isRelease(want) && newer(u.current, want):
			fmt.Fprintf(u.out, "jove %s is newer than the latest release (%s); nothing to update.\n", u.current, want)
			return nil
		}
	}

	asset := fmt.Sprintf("jove_%s_%s.tar.gz", u.goos, u.goarch)
	base := u.releases + "/download/" + want
	fmt.Fprintf(u.out, "Downloading jove %s for %s/%s…\n", want, u.goos, u.goarch)
	sums, err := u.get(ctx, base+"/checksums.txt", 1<<20)
	if err != nil {
		if errors.Is(err, errNotFound) && pinned {
			return fmt.Errorf("there's no jove release %s (see %s)", want, u.releases)
		}
		return fmt.Errorf("couldn't download the release's checksums: %w", err)
	}
	sum, err := checksumFor(sums, asset)
	if err != nil {
		return err
	}
	archive, err := u.get(ctx, base+"/"+asset, maxBinary)
	if err != nil {
		return fmt.Errorf("couldn't download %s: %w", asset, err)
	}
	if got := sha256.Sum256(archive); hex.EncodeToString(got[:]) != sum {
		return fmt.Errorf("%s doesn't match the release's checksum; not installing it", asset)
	}
	bin, err := extractJove(archive)
	if err != nil {
		return fmt.Errorf("%s: %w", asset, err)
	}
	if err := u.install(ctx, bin, want); err != nil {
		return err
	}

	fmt.Fprintf(u.out, "✓ Updated jove %s → %s (%s)\n", u.current, want, u.exe)
	fmt.Fprintln(u.out, "  Restart any runner that's already running: it keeps the old version until then.")
	return nil
}

// latest is the tag of the newest release. GitHub answers .../releases/latest
// with a redirect to .../releases/tag/<tag>, which saves using its API and
// its rate limit.
func (u *updater) latest(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, u.releases+"/latest", nil)
	if err != nil {
		return "", err
	}
	c := *u.client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := c.Do(req)
	if err != nil {
		return "", fmt.Errorf("couldn't check for the latest release: %w", err)
	}
	resp.Body.Close()
	loc, err := resp.Location()
	if err != nil || !strings.Contains(loc.Path, "/releases/tag/") {
		return "", fmt.Errorf("couldn't check for the latest release: %s answered %s without saying which it is", u.releases+"/latest", resp.Status)
	}
	return path.Base(loc.Path), nil
}

var errNotFound = errors.New("not found")

// get downloads url, refusing more than limit bytes.
func (u *updater) get(ctx context.Context, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := u.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, errNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %s", url, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("%s is larger than expected", url)
	}
	return body, nil
}

// checksumFor finds asset's SHA-256 in a checksums file written by
// `shasum -a 256` ("<hex>  <name>" per line).
func checksumFor(sums []byte, asset string) (string, error) {
	sc := bufio.NewScanner(bytes.NewReader(sums))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == asset {
			if len(fields[0]) != sha256.Size*2 {
				break
			}
			return strings.ToLower(fields[0]), nil
		}
	}
	return "", fmt.Errorf("%s isn't in the release's checksums", asset)
}

// extractJove returns the "jove" file from a release archive.
func extractJove(archive []byte) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil, errors.New("there's no jove in the archive")
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg || path.Clean(h.Name) != "jove" {
			continue
		}
		bin, err := io.ReadAll(io.LimitReader(tr, maxBinary+1))
		if err != nil {
			return nil, err
		}
		if len(bin) > maxBinary {
			return nil, errors.New("its jove is larger than expected")
		}
		return bin, nil
	}
}

// install writes bin next to exe, checks that it runs and is the version
// expected, and renames it over exe. The rename swaps the file in one step:
// running jove processes keep the old one, and on macOS they aren't killed
// for a code signature that no longer matches, as they would be if exe were
// overwritten in place.
func (u *updater) install(ctx context.Context, bin []byte, version string) error {
	dir := filepath.Dir(u.exe)
	tmp, err := os.CreateTemp(dir, ".jove-update-*")
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return fmt.Errorf("can't write to %s, where this jove is installed\n  Run `sudo jove update`, or reinstall with: %s", dir, installCommand)
		}
		return fmt.Errorf("couldn't write the new jove next to %s: %w", u.exe, err)
	}
	done := false
	defer func() {
		if !done {
			os.Remove(tmp.Name())
		}
	}()
	if _, err := tmp.Write(bin); err != nil {
		tmp.Close()
		return fmt.Errorf("couldn't write the new jove: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("couldn't write the new jove: %w", err)
	}
	if err := os.Chmod(tmp.Name(), 0o755); err != nil {
		return err
	}

	vctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(vctx, tmp.Name(), "version").Output()
	if err != nil {
		return fmt.Errorf("the downloaded jove doesn't run on this machine (%v); this one is unchanged", err)
	}
	if got := strings.TrimSpace(string(out)); got != "jove "+version {
		return fmt.Errorf("the downloaded jove says it's %q, not jove %s; this one is unchanged", got, version)
	}

	if err := os.Rename(tmp.Name(), u.exe); err != nil {
		return fmt.Errorf("couldn't replace %s: %w", u.exe, err)
	}
	done = true
	return nil
}

var releaseTag = regexp.MustCompile(`^v(\d+)\.(\d+)\.(\d+)$`)

// isRelease reports whether v is a release tag such as v0.2.0, rather than
// a build from source ("dev", or "v0.2.0-14-g8aec33e" from git describe).
func isRelease(v string) bool { return releaseTag.MatchString(v) }

// newer reports whether release tag a is newer than release tag b.
func newer(a, b string) bool {
	pa, pb := releaseTag.FindStringSubmatch(a), releaseTag.FindStringSubmatch(b)
	if pa == nil || pb == nil {
		return false
	}
	for i := 1; i <= 3; i++ {
		x, _ := strconv.Atoi(pa[i])
		y, _ := strconv.Atoi(pb[i])
		if x != y {
			return x > y
		}
	}
	return false
}
