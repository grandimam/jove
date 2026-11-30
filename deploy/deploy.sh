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
version=$(git describe --tags --always --dirty 2>/dev/null || echo dev)
echo "building the web UI"
make web >/dev/null
echo "building jove $version for linux/amd64"
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 GOTOOLCHAIN=local \
	go build -trimpath -ldflags "-s -w -X jove.run/jove/internal/cli.Version=$version" -o bin/jove-linux-amd64 ./cmd/jove

stage=$(ssh "${ssh_opts[@]}" "$JOVE_DEPLOY_HOST" mktemp -d)
scp -q "${ssh_opts[@]}" bin/jove-linux-amd64 deploy/setup.sh deploy/jove.service deploy/caddy.service deploy/Caddyfile "$JOVE_DEPLOY_HOST:$stage/"
ssh "${ssh_opts[@]}" "$JOVE_DEPLOY_HOST" "set -e
	cd $stage
	sudo bash setup.sh
	sudo install -m 755 jove-linux-amd64 /usr/local/bin/jove
	sudo systemctl restart jove
	sudo systemctl reload-or-restart caddy
	cd / && rm -rf $stage
	sleep 1
	systemctl is-active jove caddy
	/usr/local/bin/jove version"
echo "deployed. Health: $(curl -fsS --max-time 10 https://jove.run/v1/health || echo 'not reachable over HTTPS yet (certificate may still be issuing)')"
