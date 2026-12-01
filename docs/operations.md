# Operating a jove server

A jove server keeps everything in one SQLite database, `/var/lib/jove/jove.db`,
plus the key beside it, `/var/lib/jove/jove.db.key`. The key encrypts the
GitHub App's credentials and people's GitHub tokens in the database, so a
database without its key is useless, and the key is as sensitive as a
password. Back them up together and restore them together.

## Backups

`deploy/setup.sh` installs a daily backup (`jove-backup.timer`, 03:30 UTC).
It runs `/usr/local/bin/jove-backup` (from `deploy/jove-backup.sh`) as the
`jove` user. The script takes SQLite's online backup, which is consistent
while jove is running, checks it with `PRAGMA integrity_check`, and stores it
with a copy of the key:

```
/var/lib/jove/backups/20261201T033012Z/
    jove.db  jove.db.key  SHA256SUMS
```

Directories are 0700 and files 0600. The newest 14 backups are kept. On a
host set up before backups existed, `make backup-setup` installs them without
redeploying jove.

```sh
sudo systemctl start jove-backup            # back up now
systemctl list-timers jove-backup.timer     # when the next one runs
journalctl -u jove-backup                   # what each run did
```

Backups on the host don't survive losing the host. `make backup-pull` copies
the newest one to `~/jove-backups/` on your machine and checks it. It uses
the same `JOVE_DEPLOY_HOST` and `JOVE_DEPLOY_KEY` as `make deploy`. Keep that
directory private: it holds the key.

On Lightsail, automatic snapshots of the instance are a second copy that
needs no machine of yours. They cost a little each month:

```sh
aws lightsail enable-add-on --region <region> --resource-name <instance> \
    --add-on-request 'addOnType=AutoSnapshot,autoSnapshotAddOnRequest={snapshotTimeOfDay=06:00}'
```

## Restoring

On the host, from a backup directory `$b` (one under `/var/lib/jove/backups`,
or one you copied there from `~/jove-backups`):

```sh
b=/var/lib/jove/backups/20261201T033012Z
sudo sh -c "cd $b && sha256sum -c SHA256SUMS"

sudo systemctl stop jove

# Move the current files aside, including -wal and -shm: SQLite would apply
# a leftover -wal to the restored database and corrupt it.
old=/var/lib/jove/replaced-$(date -u +%Y%m%dT%H%M%SZ)
sudo install -d -o jove -g jove -m 700 "$old"
sudo sh -c "mv /var/lib/jove/jove.db /var/lib/jove/jove.db-wal /var/lib/jove/jove.db-shm /var/lib/jove/jove.db.key $old/ 2>/dev/null; true"

sudo install -o jove -g jove -m 600 "$b/jove.db"     /var/lib/jove/jove.db
sudo install -o jove -g jove -m 600 "$b/jove.db.key" /var/lib/jove/jove.db.key

sudo systemctl start jove
curl -fsS http://127.0.0.1:7070/v1/health
curl -fsS http://127.0.0.1:7070/v1/auth/status   # "configured":true means the key matches
```

If the key doesn't match the database, jove refuses to start and says so in
`journalctl -u jove`. Once you're satisfied, delete `$old`.

To restore onto a new host, run `make deploy` against it first, so the user,
directories and services exist, then copy the backup over and follow the
steps above.

## Checking a backup without touching production

Start a local server on a copy. It finds the key at `<db>.key`:

```sh
make build
t=$(mktemp -d) && cp ~/jove-backups/20261201T033012Z/jove.db* "$t/"
./bin/jove server --addr 127.0.0.1:17071 --db "$t/jove.db" &
curl -fsS http://127.0.0.1:17071/v1/health
curl -fsS http://127.0.0.1:17071/v1/auth/status   # expect "configured":true
kill %1 && rm -rf "$t"
```

Use a copy, not the pulled backup itself: the server writes to its database.
The copy holds real secrets, so delete it when you're done.
