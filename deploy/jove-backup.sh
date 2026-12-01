#!/usr/bin/env bash
# Back up the jove database and the key that encrypts its secrets, into
# $JOVE_BACKUP_DIR/<UTC timestamp>/, and keep the newest $JOVE_BACKUP_KEEP.
# A database backup is useless without its key, so they're kept together.
#
# Installed as /usr/local/bin/jove-backup and run daily by jove-backup.timer,
# as the jove user. Run it by hand with: sudo systemctl start jove-backup
#
# SQLite's online backup is consistent while jove is running. Each backup is
# checked with PRAGMA integrity_check before it counts.
set -euo pipefail
umask 077

db="${JOVE_DB:-/var/lib/jove/jove.db}"
key="${JOVE_KEY:-$db.key}"
dir="${JOVE_BACKUP_DIR:-/var/lib/jove/backups}"
keep="${JOVE_BACKUP_KEEP:-14}"

# sqlite3 would quietly create an empty database rather than fail.
[ -f "$db" ] || { echo "no database at $db" >&2; exit 1; }
install -d -m 700 "$dir"
stamp=$(date -u +%Y%m%dT%H%M%SZ)
# Build in a hidden directory and rename it when complete, so a backup that
# failed halfway is never mistaken for a good one.
work="$dir/.partial-$stamp"
rm -rf "$work"
mkdir -m 700 "$work"
trap 'rm -rf "$work"' EXIT

sqlite3 -cmd '.timeout 30000' "$db" ".backup '$work/jove.db'"
# Make the copy one self-contained file (the live database is in WAL mode);
# jove switches it back to WAL when it opens it.
sqlite3 "$work/jove.db" 'PRAGMA journal_mode=DELETE;' >/dev/null
check=$(sqlite3 "$work/jove.db" 'PRAGMA integrity_check;')
if [ "$check" != ok ]; then
	echo "integrity_check failed on the backup of $db:" >&2
	echo "$check" >&2
	exit 1
fi
install -m 600 "$key" "$work/jove.db.key"
(cd "$work" && sha256sum jove.db jove.db.key > SHA256SUMS && chmod 600 SHA256SUMS)

mv "$work" "$dir/$stamp"
trap - EXIT
echo "backed up $db to $dir/$stamp ($(stat -c %s "$dir/$stamp/jove.db") bytes, integrity_check ok)"

# Keep the newest $keep backups.
find "$dir" -mindepth 1 -maxdepth 1 -type d -name '2*Z' -printf '%f\n' | sort | head -n "-$keep" |
	while read -r old; do
		rm -rf "${dir:?}/$old"
		echo "removed old backup $dir/$old"
	done
