# Operating the installation site

jove runs on people's own computers; there's no application server to
operate. What's hosted is the public installation site,
`https://tools.grandimam.net/jove/`, and its installer,
`https://tools.grandimam.net/jove/install.sh`: static files served by the
shared Caddy gateway on the main Lightsail instance (`23.23.195.11`).

That gateway is configured in the grandimam/blog repository, not here. It
mounts `~/jove-site` from the instance read-only at `/srv/jove-site`, serves
`/jove/*` from `/srv/jove-site/current` with this site's security headers,
redirects a bare `/jove` to `/jove/`, and redirects the former addresses,
`jove.grandimam.dev` and `jove.run`, to the same paths under
`https://tools.grandimam.net/jove`. This repository ships only the files.

## Publishing

From your computer:

```sh
JOVE_DEPLOY_HOST=ec2-user@23.23.195.11 JOVE_DEPLOY_KEY=<key.pem> make deploy-site
```

`deploy/deploy-site.sh` builds `dist/site`, uploads it as
`~/jove-site-<release>.tar.gz` and runs `deploy/site-remote.sh` on the
instance, without sudo. That script:

- unpacks the build into `~/jove-site/releases/<UTC time>-<commit>`, readable
  by everyone, and refuses it unless `index.html` and `install.sh` are there
  and not empty;
- points `~/jove-site/current` at it in one step. The link is relative
  (`releases/<release>`), because the gateway's container sees the directory
  at another path;
- checks `https://tools.grandimam.net/jove/` and `/jove/install.sh` through
  the gateway on the instance
  (`curl --resolve tools.grandimam.net:443:127.0.0.1`). If either fails,
  `current` goes back to the release before and the new one is deleted;
- keeps the newest five releases and deletes older ones.

The gateway's mount needs `~/jove-site` to exist. If the gateway starts
first, Docker creates it as root and publishing can't write to it; the
script then says how to take it back (`sudo chown -R ec2-user: ~/jove-site`).
Creating it first as `ec2-user` avoids that: `mkdir ~/jove-site`, or a
publish, which creates it even when its check fails because the gateway
doesn't serve `/jove/` yet. `current` only appears once a check passes.

`go test ./deploy/` runs `site-remote.sh` against a temporary home
directory, with stand-ins for the check, `flock` and GNU `mv`.

## The former Jove instance

The site used to run on its own instance, `34.197.165.102`, which is being
deleted. Before it is, point the `jove.run` DNS A record at `23.23.195.11`:
released versions of jove (v0.1.0 to v0.2.2) tell people to reinstall with
`curl -fsSL https://jove.run/install.sh | sh`, and that only keeps working
while the gateway answers for `jove.run`. `jove.grandimam.dev` goes away with
the domain.

That instance may also still have the old application server's
`jove.service` and daily `jove-backup.timer`, with the database, key and
backups in `/var/lib/jove`. Copy anything you want to keep before deleting
it.

## Uptime monitoring

`.github/workflows/uptime-check.yml` checks the installation site at
`https://tools.grandimam.net/jove/` every 10 minutes, as visitors see it. It runs `deploy/check-uptime.sh --issues`, checking that:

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

The gateway, its restarts and its certificate belong to the grandimam/blog
repository's deployment, so an alert here can mean the gateway or the main
instance is down rather than anything in this repository: for example the
instance or its network is down, the disk is full, the certificate isn't
renewing, or the gateway lost its `/jove/` route or mount.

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
