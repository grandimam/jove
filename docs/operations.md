# Operating the installation site

jove runs on people's own computers; there's no application server to
operate. What runs on a host is the public installation site,
`https://tools.grandimam.net/jove/`: static files served by Caddy
(`deploy/Caddyfile.site`).

`tools.grandimam.net` is a shared gateway on another host, configured in
another repository. It forwards every request under `/jove/` to
`https://jove.origin.grandimam.net` with the path unchanged and that `Host`,
and redirects a bare `/jove` to `/jove/`. On the site's own host, Caddy serves
`jove.origin.grandimam.net`: files under `/jove/` come from the current
release, and any other path redirects to `https://tools.grandimam.net/jove/`.
It also redirects the former addresses, `jove.grandimam.dev` and `jove.run`,
to the same paths under `https://tools.grandimam.net/jove`.

Caddy gets a certificate for each of those names itself, so each must resolve
to the site's host. In particular, `jove.origin.grandimam.net` must point there
before publishing a Caddyfile that serves it, or the HTTPS check after the
publish fails and it rolls back.

## Setting up a host and publishing

Set up a fresh host once, as root, from a directory holding
`deploy/setup-site.sh`, `deploy/caddy.service` and `deploy/Caddyfile.site`:

```sh
sudo bash setup-site.sh
```

It installs Caddy (checked against the release's checksums), its systemd unit
and a first Caddyfile. Then, from your computer:

```sh
JOVE_DEPLOY_HOST=ec2-user@<host> JOVE_DEPLOY_KEY=<key.pem> make deploy-site
```

That builds `dist/site`, uploads it as a new release beside the old ones,
switches to it and reloads Caddy, and rolls back if the HTTPS check fails. The
check runs on the host against `https://jove.origin.grandimam.net/jove/` and
`/jove/install.sh`, so it doesn't depend on the gateway.

A host that used to run the jove application server may still have its
`jove.service` and daily `jove-backup.timer`, with the database, key and
backups in `/var/lib/jove`. Nothing in this repository uses them any more;
stop and disable them by hand once you no longer need that data.

## Uptime monitoring

`.github/workflows/uptime-check.yml` checks the installation site at
`https://tools.grandimam.net/jove/` every 10 minutes, through the gateway, as
visitors see it. It runs `deploy/check-uptime.sh --issues`, checking that:

- `/jove/` serves the landing page's HTML;
- the gateway's TLS certificate has more than 14 days left;
- `/jove/install.sh` serves the installer rather than an HTML fallback.

The public site has no app API, hosted board or GitHub sign-in, and its
releases contain no user data.

A failed check is retried once, 30 seconds later, so a single blip doesn't
count. If it still fails, the run opens an issue titled `tools.grandimam.net/jove is down`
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

While the installation site is down, every run comments on the issue and sends an email:
one every 10 minutes. To stay quiet during planned maintenance, turn the
workflow off and back on:

```sh
gh workflow disable uptime-check.yml
gh workflow enable uptime-check.yml
```

To run the checks yourself:

```sh
make uptime                                     # check the installation site; never touches issues
./deploy/check-uptime.sh --dry-run              # also print the gh commands it would run
gh workflow run uptime-check.yml                      # run the workflow now
```

systemd restarts Caddy (`Restart=always`) if it crashes, so the check mostly
catches what a restart can't fix: the host or its network is down, the disk
is full, or the certificate isn't renewing.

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
  tools.grandimam.net/jove. The checks run from GitHub's network, so a problem only some
  networks see may not show up.
- **Shorter certificates.** Caddy renews when about a third of a
  certificate's life is left. If the certificates get much shorter, such as
  Let's Encrypt's 6-day ones, set `UPTIME_CERT_DAYS` lower in the workflow's
  `env` so healthy certificates don't raise alerts.
