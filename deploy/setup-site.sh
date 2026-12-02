#!/usr/bin/env bash
# One-time (and safe to re-run) setup of the host that serves the public
# installation site. Run as root on the host, from a directory containing
# caddy.service and Caddyfile.site. Tested on Amazon Linux 2023; needs
# systemd, curl and tar. After this, `make deploy-site` publishes the site.
set -euo pipefail

CADDY_VERSION="${CADDY_VERSION:-2.11.9}"

# The user that owns Caddy, and where the site's releases go.
id caddy >/dev/null 2>&1 || useradd --system --home-dir /var/lib/caddy --shell /sbin/nologin caddy
install -d -o caddy -g caddy -m 750 /var/lib/caddy
install -d -o root  -g root  -m 755 /etc/caddy
install -d -o root  -g root  -m 755 /var/www/jove-site/releases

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

# deploy-site.sh replaces the Caddyfile on each publish, keeping the one
# before it for rollback, so a first one has to be there.
[ -s /etc/caddy/Caddyfile ] || install -m 644 Caddyfile.site /etc/caddy/Caddyfile
install -m 644 caddy.service /etc/systemd/system/caddy.service
systemctl daemon-reload
systemctl enable --now --quiet caddy
