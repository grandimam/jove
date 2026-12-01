#!/usr/bin/env bash
# Build jove for Linux, copy it and the service files to the host, and
# (re)start everything.
#
#   JOVE_DEPLOY_HOST=ec2-user@1.2.3.4 JOVE_DEPLOY_KEY=~/key.pem ./deploy/deploy.sh
set -euo pipefail

: "${JOVE_DEPLOY_HOST:?set JOVE_DEPLOY_HOST, e.g. ec2-user@1.2.3.4}"
ssh_opts=(-o BatchMode=yes)
[ -n "${JOVE_DEPLOY_KEY:-}" ] && ssh_opts+=(-i "$JOVE_DEPLOY_KEY")

cd "$(dirname "$0")/.."
# The public URL comes from the Caddyfile's site address unless overridden.
JOVE_PUBLIC_URL="${JOVE_PUBLIC_URL:-https://$(awk '$2 == "{" && $1 !~ /^#/ { print $1; exit }' deploy/Caddyfile)}"
# The product's landing page is for jove.run itself; self-hosted servers skip it.
if [ -z "${JOVE_LANDING:-}" ]; then
	case "$JOVE_PUBLIC_URL" in https://jove.run) JOVE_LANDING=true ;; *) JOVE_LANDING=false ;; esac
fi
version=$(git describe --tags --always --dirty 2>/dev/null || echo dev)
echo "building the web UI"
make web >/dev/null
echo "building jove $version for linux/amd64"
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 GOTOOLCHAIN=local \
	go build -trimpath -ldflags "-s -w -X jove.run/jove/internal/cli.Version=$version" -o bin/jove-linux-amd64 ./cmd/jove

stage=$(ssh "${ssh_opts[@]}" "$JOVE_DEPLOY_HOST" mktemp -d)
scp -q "${ssh_opts[@]}" bin/jove-linux-amd64 deploy/setup.sh deploy/jove.service deploy/caddy.service deploy/Caddyfile \
	deploy/backup-setup.sh deploy/jove-backup.sh deploy/jove-backup.service deploy/jove-backup.timer "$JOVE_DEPLOY_HOST:$stage/"
ssh "${ssh_opts[@]}" "$JOVE_DEPLOY_HOST" "set -e
	cd $stage
	sudo JOVE_PUBLIC_URL=$JOVE_PUBLIC_URL JOVE_LANDING=$JOVE_LANDING bash setup.sh
	sudo install -m 755 jove-linux-amd64 /usr/local/bin/jove
	sudo systemctl restart jove
	sudo systemctl reload-or-restart caddy
	cd / && rm -rf $stage
	sleep 1
	systemctl is-active jove caddy
	/usr/local/bin/jove version
	sleep 1
	code=\$(sudo journalctl -u jove -n 200 --no-pager -o cat | grep -o 'setup_code=[A-Z0-9-]*' | tail -1 | cut -d= -f2)
	if [ -n \"\$code\" ] && ! curl -fsS http://127.0.0.1:7070/v1/auth/status | grep -q '\"configured\":true'; then
		echo
		echo \"Not connected to GitHub yet. Open $JOVE_PUBLIC_URL/setup and enter the setup code: \$code\"
	fi"
echo "deployed to $JOVE_PUBLIC_URL. Health: $(curl -fsS --max-time 10 "$JOVE_PUBLIC_URL/v1/health" || echo 'not reachable yet (the certificate may still be issuing)')"
