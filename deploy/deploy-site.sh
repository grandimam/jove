#!/usr/bin/env bash
# Publish the installation site to the main Lightsail instance, whose shared
# gateway serves it at https://tools.grandimam.net/jove/. Builds dist/site,
# uploads it and runs deploy/site-remote.sh there, which switches to it,
# checks it and switches back if the check fails. Nothing here needs sudo or
# touches the gateway's configuration.
#   JOVE_DEPLOY_HOST=ec2-user@23.23.195.11 JOVE_DEPLOY_KEY=path/to/key.pem make deploy-site
set -euo pipefail
: "${JOVE_DEPLOY_HOST:?set JOVE_DEPLOY_HOST, e.g. ec2-user@23.23.195.11}"
ssh_opts=(-o BatchMode=yes -o StrictHostKeyChecking=yes)
[ -n "${JOVE_DEPLOY_KEY:-}" ] && ssh_opts+=(-i "$JOVE_DEPLOY_KEY")
cd "$(dirname "$0")/.."
make site
# Named by time first, so the releases on the host sort oldest to newest.
release="$(date -u +%Y%m%dT%H%M%SZ)-$(git rev-parse --short HEAD)"
archive=$(mktemp)
trap 'rm -f "$archive"' EXIT
# Leave out macOS extended attributes, which GNU tar on the server warns about.
COPYFILE_DISABLE=1 tar --no-xattrs -czf "$archive" -C dist/site .
# Into the home directory, which exists and is writable even when
# ~/jove-site isn't yet; site-remote.sh deals with that.
scp -q "${ssh_opts[@]}" "$archive" "$JOVE_DEPLOY_HOST:jove-site-$release.tar.gz"
ssh "${ssh_opts[@]}" "$JOVE_DEPLOY_HOST" "bash -s -- '$release'" <deploy/site-remote.sh
echo 'Published https://tools.grandimam.net/jove/'
