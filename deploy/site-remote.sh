#!/usr/bin/env bash
# Runs on the main Lightsail instance, as the deploy user and without sudo;
# deploy-site.sh sends it over ssh after uploading a build of the site to
# ~/jove-site-<release>.tar.gz, which it always removes:
#
#   bash site-remote.sh <release>
#
# It unpacks the build into ~/jove-site/releases/<release>, points
# ~/jove-site/current at it, checks https://tools.grandimam.net/jove/ through
# the gateway on this machine and keeps the newest five releases. If the
# check fails, current goes back to the release it pointed at before.
#
# The gateway (configured in the grandimam/blog repository) mounts
# ~/jove-site read-only at /srv/jove-site and serves /jove/* from
# /srv/jove-site/current, so current is a relative link: an absolute one
# would name a path that doesn't exist inside the container.
set -euo pipefail
export LC_ALL=C
umask 022

keep=5
release_id=${1:-}
# deploy-site.sh names releases <UTC time>-<commit>, so they sort by age.
if [[ ! "$release_id" =~ ^[0-9]{8}T[0-9]{6}Z-[0-9a-f]{7,40}$ ]]; then
	echo "site-remote: invalid release name '$release_id'" >&2
	exit 1
fi
base=$HOME/jove-site
release=$base/releases/$release_id
archive=$HOME/jove-site-$release_id.tar.gz
trap 'rm -f "$archive"' EXIT

if ! mkdir -p "$base/releases" 2>/dev/null || [[ ! -w "$base" || ! -w "$base/releases" ]]; then
	echo "site-remote: $base isn't writable by $(id -un). If Docker created it when the gateway started, run: sudo chown -R $(id -un): $base" >&2
	exit 1
fi
# The gateway's container reads the releases; nothing else here is secret.
chmod 755 "$base" "$base/releases"

# One publish at a time.
exec 9>"$base/.deploy.lock"
flock -w 60 9

previous=""
if [[ -L "$base/current" ]]; then
	previous=$(readlink "$base/current")
elif [[ -e "$base/current" ]]; then
	echo "site-remote: $base/current must be a link to a release, not a file or directory" >&2
	exit 1
fi
if [[ -e "$release" ]]; then
	echo "site-remote: $release already exists" >&2
	exit 1
fi
if [[ ! -f "$archive" ]]; then
	echo "site-remote: no upload at $archive" >&2
	exit 1
fi

mkdir "$release"
if ! tar -xzf "$archive" -C "$release" || [[ ! -s "$release/index.html" || ! -s "$release/install.sh" ]]; then
	rm -rf "$release"
	echo "site-remote: $archive isn't a build of the site (it needs a non-empty index.html and install.sh)" >&2
	exit 1
fi
chmod -R a+rX "$release"

# point TARGET: make current a link to TARGET in one step, so the gateway
# never sees it missing.
point() {
	ln -sfn "$1" "$base/current.next"
	mv -Tf "$base/current.next" "$base/current"
}
point "releases/$release_id"

if ! curl -fsS --fail-early --retry 6 --retry-all-errors --retry-delay 2 --max-time 10 \
	--resolve tools.grandimam.net:443:127.0.0.1 \
	https://tools.grandimam.net/jove/ \
	https://tools.grandimam.net/jove/install.sh >/dev/null; then
	if [[ -n "$previous" ]]; then
		point "$previous"
		echo "site-remote: https://tools.grandimam.net/jove/ failed its check; current is back on $previous" >&2
	else
		rm -f "$base/current"
		echo "site-remote: https://tools.grandimam.net/jove/ failed its check; nothing was published before, so nothing is now" >&2
	fi
	rm -rf "$release"
	exit 1
fi

# Keep the newest $keep releases, and never the one now published.
releases=()
for dir in "$base"/releases/*; do
	if [[ -d "$dir" && ! -L "$dir" ]]; then releases+=("${dir##*/}"); fi
done
for ((i = 0; i < ${#releases[@]} - keep; i++)); do
	if [[ "${releases[$i]}" != "$release_id" ]]; then rm -rf "$base/releases/${releases[$i]}"; fi
done

echo "Published $release_id"
