#!/usr/bin/env bash
# Publish the installation page without changing the application or its data.
# JOVE_DEPLOY_HOST=ec2-user@host JOVE_DEPLOY_KEY=path/to/key.pem make deploy-site
set -euo pipefail
: "${JOVE_DEPLOY_HOST:?set JOVE_DEPLOY_HOST}"
ssh_opts=(-o BatchMode=yes -o StrictHostKeyChecking=yes)
[ -n "${JOVE_DEPLOY_KEY:-}" ] && ssh_opts+=(-i "$JOVE_DEPLOY_KEY")
cd "$(dirname "$0")/.."
make site
release="$(git rev-parse --short HEAD)-$(date -u +%Y%m%dT%H%M%SZ)"
stage=$(ssh "${ssh_opts[@]}" "$JOVE_DEPLOY_HOST" mktemp -d)
archive=$(mktemp)
trap 'rm -f "$archive"' EXIT
tar -czf "$archive" -C dist/site .
scp -q "${ssh_opts[@]}" "$archive" "$JOVE_DEPLOY_HOST:$stage/site.tar.gz"
scp -q "${ssh_opts[@]}" deploy/Caddyfile.site "$JOVE_DEPLOY_HOST:$stage/Caddyfile"
ssh "${ssh_opts[@]}" "$JOVE_DEPLOY_HOST" "sudo bash -s -- '$stage' '$release'" <<'REMOTE'
set -euo pipefail
stage=$1
release=/var/www/jove-site/releases/$2
exec 9>/var/lock/jove-site-deploy.lock
flock -w 60 9
install -d -m 755 /var/www/jove-site/releases "$release"
tar --no-same-owner -xzf "$stage/site.tar.gz" -C "$release"
chmod -R a+rX "$release"
test -s "$release/index.html"
test -s "$release/install.sh"
caddy validate --config "$stage/Caddyfile" --adapter caddyfile
previous=$(readlink /var/www/jove-site/current || true)
cp -p /etc/caddy/Caddyfile "$stage/Caddyfile.previous"
ln -sfn "$release" /var/www/jove-site/current.next
mv -Tf /var/www/jove-site/current.next /var/www/jove-site/current
rollback() {
  cp -p "$stage/Caddyfile.previous" /etc/caddy/Caddyfile
  if [ -n "$previous" ]; then ln -sfn "$previous" /var/www/jove-site/current; fi
  systemctl reload caddy
}
install -m 644 "$stage/Caddyfile" /etc/caddy/Caddyfile
if ! systemctl reload caddy; then rollback; exit 1; fi
# The gateway at tools.grandimam.net forwards /jove/ here, so check the
# origin. --fail-early: otherwise only the last URL decides the exit status.
if ! curl -fsS --fail-early --retry 6 --retry-all-errors --retry-delay 2 --max-time 10 \
  --resolve jove.origin.grandimam.net:443:127.0.0.1 \
  https://jove.origin.grandimam.net/jove/ \
  https://jove.origin.grandimam.net/jove/install.sh > /dev/null; then
  rollback
  exit 1
fi
# Keep the old configuration alongside this immutable release for rollback.
install -m 600 "$stage/Caddyfile.previous" "$release/../$2.Caddyfile.previous"
rm -rf "$stage"
echo "Published $release"
REMOTE
echo 'Published https://tools.grandimam.net/jove/ (origin https://jove.origin.grandimam.net/jove/)'
