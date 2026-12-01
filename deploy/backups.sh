#!/usr/bin/env bash
# Backups, run from your machine (docs/operations.md has the restore steps):
#
#   deploy/backups.sh setup   install the daily backup on the host (without
#                             redeploying jove) and take one now
#   deploy/backups.sh pull    copy the newest backup to ~/jove-backups/
#
# Same settings as deploy.sh:
#   JOVE_DEPLOY_HOST=ec2-user@1.2.3.4 JOVE_DEPLOY_KEY=~/key.pem deploy/backups.sh pull
# JOVE_BACKUP_DEST overrides where pulled backups go.
set -euo pipefail

: "${JOVE_DEPLOY_HOST:?set JOVE_DEPLOY_HOST, e.g. ec2-user@1.2.3.4}"
ssh_opts=(-o BatchMode=yes)
[ -n "${JOVE_DEPLOY_KEY:-}" ] && ssh_opts+=(-i "$JOVE_DEPLOY_KEY")
remote_dir=/var/lib/jove/backups

cd "$(dirname "$0")"

setup() {
	local stage
	stage=$(ssh "${ssh_opts[@]}" "$JOVE_DEPLOY_HOST" mktemp -d)
	scp -q "${ssh_opts[@]}" backup-setup.sh jove-backup.sh jove-backup.service jove-backup.timer "$JOVE_DEPLOY_HOST:$stage/"
	ssh "${ssh_opts[@]}" "$JOVE_DEPLOY_HOST" "set -e
		trap 'rm -rf $stage' EXIT
		sudo bash $stage/backup-setup.sh
		sudo systemctl start jove-backup
		sudo journalctl -u jove-backup -n 20 --no-pager -o cat | grep -E '^(backed up|removed)' | tail -3
		systemctl list-timers jove-backup.timer --no-pager"
}

sha256_check() {
	if command -v sha256sum >/dev/null; then sha256sum -c --quiet SHA256SUMS; else shasum -a 256 -c --quiet SHA256SUMS; fi
}

pull() {
	local dest="${JOVE_BACKUP_DEST:-$HOME/jove-backups}" newest
	newest=$(ssh "${ssh_opts[@]}" "$JOVE_DEPLOY_HOST" \
		"sudo find $remote_dir -mindepth 1 -maxdepth 1 -type d -name '2*Z' -printf '%f\n' 2>/dev/null | sort | tail -1")
	[ -n "$newest" ] || { echo "no backups on $JOVE_DEPLOY_HOST yet" >&2; exit 1; }

	umask 077
	mkdir -p "$dest"
	chmod 700 "$dest"
	if [ -e "$dest/$newest" ]; then
		echo "already have $newest"
	else
		work=$(mktemp -d "$dest/.partial-XXXXXX")
		trap 'rm -rf "$work"' EXIT
		ssh "${ssh_opts[@]}" "$JOVE_DEPLOY_HOST" "sudo tar -C $remote_dir -cf - $newest" | tar -xf - -C "$work"
		mv "$work/$newest" "$dest/$newest"
		rm -rf "$work"
		trap - EXIT
	fi
	chmod 700 "$dest/$newest"
	chmod 600 "$dest/$newest"/*

	(cd "$dest/$newest" && sha256_check)
	if command -v sqlite3 >/dev/null; then
		local check
		check=$(sqlite3 -readonly "$dest/$newest/jove.db" 'PRAGMA integrity_check;')
		[ "$check" = ok ] || { echo "integrity_check failed on $dest/$newest/jove.db: $check" >&2; exit 1; }
	fi
	echo "pulled $dest/$newest (checksums ok$(command -v sqlite3 >/dev/null && echo ', integrity_check ok'))"
}

case "${1:-}" in
setup) setup ;;
pull) pull ;;
*)
	echo "usage: $0 setup|pull" >&2
	exit 2
	;;
esac
