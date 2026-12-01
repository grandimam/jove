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

jove watches them too. When `backups` exists beside its database, as
`/var/lib/jove/backups` does after the first run, `/v1/health` adds
`"backups"`: `"ok"` if the newest finished backup is under 26 hours old,
`"stale"` if it's older and `"missing"` if there are none. Unfinished
`.partial-*` directories don't count, and a server without that directory
leaves the field out. It says only that word, never paths or times, and
looks again at most once a minute. The uptime check fails on `stale` or
`missing` (see [Uptime monitoring](#uptime-monitoring)), so if the daily
backup stops working, an alert goes up about two hours after the first run
it misses.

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

## Uptime monitoring

`.github/workflows/uptime-check.yml` checks jove.run every 10 minutes from GitHub
Actions, which costs nothing for a public repo. It runs
`deploy/check-uptime.sh --issues`, which checks that:

- `/v1/health` answers 200 with `"status":"ok"` within 10 seconds (the run's
  log records the version it reports);
- `/` serves the web app's HTML;
- `/v1/auth/status` says `"configured":true`, so people can still sign in
  with GitHub;
- the TLS certificate has more than 14 days left. Caddy renews about 30 days
  ahead, so this means renewal is failing;
- `/install.sh` is the install script, not the page the web app serves for
  unknown paths;
- `/v1/health` doesn't report the backups as `"stale"` or `"missing"` (see
  [Backups](#backups)). It passes on `"ok"`, and on no `"backups"` field at
  all, saying it's not reported: a server that keeps no backups beside its
  database, or runs a version from before the field, doesn't fail it.

A failed check is retried once, 30 seconds later, so a single blip doesn't
count. If it still fails, the run opens an issue titled `jove.run is down`
with the label `uptime`, saying which checks failed, the errors, the time and
a link to the run, or comments on that issue if it's already open. The run
then fails, so GitHub sends its failed-run email. When all the checks pass
again, it comments `Back up after N minutes` (counted from when the issue was
opened) and closes the issue.

Leave the `uptime` label to the workflow: it treats any open issue with that
label as the current outage.

Who hears about it:

- Issue notifications go to people watching the repo. You watch your own
  repos by default; keep the watch on "All Activity", or a custom watch that
  includes issues. GitHub Mobile can push them to your phone.
- For a scheduled workflow, failed-run emails go to the person who last
  changed its `cron` line, or who last re-enabled the workflow, if their
  settings (Settings → Notifications → Actions) allow it. If someone else
  edits the schedule or turns the workflow back on, the emails go to them.

While jove.run is down, every run comments on the issue and sends an email:
one every 10 minutes. To stay quiet during planned maintenance, turn the
workflow off and back on:

```sh
gh workflow disable uptime-check.yml
gh workflow enable uptime-check.yml
```

To run the checks yourself:

```sh
make uptime                                     # check jove.run; never touches issues
./deploy/check-uptime.sh --dry-run              # also print the gh commands it would run
UPTIME_URL=https://jove.example.com make uptime # check another server
gh workflow run uptime-check.yml                      # run the workflow now
```

systemd restarts jove (`Restart=on-failure`) and Caddy (`Restart=always`) if
they crash, so the check mostly catches what a restart can't fix: the host or
its network is down, the disk is full, the certificate isn't renewing or
GitHub got disconnected. Caddy's restart setting arrived after jove.run was
first set up and takes effect on the next `make deploy`.

### Caveats

- **GitHub turns the schedule off after 60 days of quiet.** In a public repo,
  GitHub disables scheduled workflows when the repo has had no activity, such
  as a push, for 60 days. Monitoring then stops silently: no runs, no issues,
  no emails. A push resets the 60 days. To check and turn it back on (or use
  "Enable workflow" on the workflow's page in the Actions tab):

  ```sh
  gh workflow list --all          # "disabled_inactivity" means it's off
  gh workflow enable uptime-check.yml
  ```

- **Schedules are best effort.** GitHub can delay scheduled runs when Actions
  is busy, especially at the start of each hour, and under heavy load it can
  drop queued runs. This is why the workflow runs at :03, :13 and so on rather
  than on the hour. Expect some gaps longer than 10 minutes: an outage shorter
  than a gap can go unnoticed, and an alert can arrive 20 minutes or more
  after the site went down.
- **It relies on GitHub.** If GitHub Actions is down, nothing checks
  jove.run. The checks run from GitHub's network, so a problem only some
  networks see may not show up.
- **Shorter certificates.** Caddy renews when about a third of a
  certificate's life is left. If the certificates get much shorter, such as
  Let's Encrypt's 6-day ones, set `UPTIME_CERT_DAYS` lower in the workflow's
  `env` so healthy certificates don't raise alerts.
