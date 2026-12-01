#!/usr/bin/env bash
# Install the daily backup of the jove database and its key: jove-backup.sh,
# jove-backup.service and jove-backup.timer. Run as root on the host, from a
# directory containing them. setup.sh runs it on every deploy; `make
# backup-setup` runs it on an existing host without redeploying jove. Safe
# to re-run.
set -euo pipefail
cd "$(dirname "$0")"

command -v sqlite3 >/dev/null || dnf install -y -q sqlite
install -m 755 jove-backup.sh      /usr/local/bin/jove-backup
install -m 644 jove-backup.service /etc/systemd/system/jove-backup.service
install -m 644 jove-backup.timer   /etc/systemd/system/jove-backup.timer
systemctl daemon-reload
systemctl enable --quiet --now jove-backup.timer
