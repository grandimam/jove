#!/usr/bin/env bash
# One-time (and safe to re-run) setup of a jove host. Run as root on the
# host, from a directory containing jove.service, caddy.service, Caddyfile
# and the backup files (backup-setup.sh, jove-backup.sh, jove-backup.service,
# jove-backup.timer). Tested on Amazon Linux 2023; needs systemd, curl and
# tar.
set -euo pipefail

CADDY_VERSION="${CADDY_VERSION:-2.11.9}"

: "${JOVE_PUBLIC_URL:?set JOVE_PUBLIC_URL, e.g. https://jove.example.com}"

# Users that own the services.
id jove  >/dev/null 2>&1 || useradd --system --home-dir /var/lib/jove  --shell /sbin/nologin jove
id caddy >/dev/null 2>&1 || useradd --system --home-dir /var/lib/caddy --shell /sbin/nologin caddy
install -d -o caddy -g caddy -m 750 /var/lib/caddy
install -d -o root  -g root  -m 755 /etc/caddy
install -d -o root  -g jove  -m 750 /etc/jove

# The server's environment. Secrets don't live here: the key that encrypts
# them is created beside the database, in /var/lib/jove.
umask 027
touch /etc/jove/jove.env
sed -i '/^JOVE_ACCESS_TOKEN=/d; /^JOVE_PUBLIC_URL=/d; /^JOVE_LANDING=/d' /etc/jove/jove.env # the token was a pre-sign-in stopgap
echo "JOVE_PUBLIC_URL=${JOVE_PUBLIC_URL}" >> /etc/jove/jove.env
echo "JOVE_LANDING=${JOVE_LANDING:-false}" >> /etc/jove/jove.env
chown root:jove /etc/jove/jove.env
chmod 640 /etc/jove/jove.env

# Caddy, verified against the release's published checksums.
if ! /usr/local/bin/caddy version 2>/dev/null | grep -q "v${CADDY_VERSION} "; then
	tmp=$(mktemp -d)
	trap 'rm -rf "$tmp"' EXIT
	base="https://github.com/caddyserver/caddy/releases/download/v${CADDY_VERSION}"
	tarball="caddy_${CADDY_VERSION}_linux_amd64.tar.gz"
	curl -fsSL -o "$tmp/$tarball" "$base/$tarball"
	curl -fsSL -o "$tmp/checksums.txt" "$base/caddy_${CADDY_VERSION}_checksums.txt"
	(cd "$tmp" && grep " ${tarball}\$" checksums.txt | sha512sum -c -)
	tar -xzf "$tmp/$tarball" -C "$tmp" caddy
	install -m 755 "$tmp/caddy" /usr/local/bin/caddy
	echo "installed caddy v${CADDY_VERSION}"
fi

install -m 644 Caddyfile     /etc/caddy/Caddyfile
install -m 644 jove.service  /etc/systemd/system/jove.service
install -m 644 caddy.service /etc/systemd/system/caddy.service
systemctl daemon-reload
systemctl enable --quiet jove caddy

# Daily backups of the database and its key (docs/operations.md).
bash backup-setup.sh
