#!/usr/bin/env bash
# Checks the public installation site and its TLS certificate. Set
# UPTIME_MODE=server to check a self-hosted application's API, sign-in and
# backups too. A failed check
# is retried once after a pause, so a single blip doesn't count as an outage.
#
#   make uptime                          check and print the results
#   ./deploy/check-uptime.sh --issues    ...then open, update or close the alert issue
#   ./deploy/check-uptime.sh --dry-run   ...printing the gh commands that would change issues
#
# The uptime workflow (.github/workflows/uptime-check.yml) runs it with --issues.
# It exits 0 when every check passes, 1 when a check still fails after its
# retry and 2 when the alert issue couldn't be updated.
#
# Settings, from the environment:
#   UPTIME_URL          the site to check (https://jove.grandimam.dev)
#   UPTIME_MODE         site (default), or server for a self-hosted app
#   UPTIME_TIMEOUT      seconds each request may take (10)
#   UPTIME_RETRY_DELAY  seconds to wait before retrying failed checks (30)
#   UPTIME_CERT_DAYS    fail when the certificate expires within this many days (14)
#   UPTIME_LABEL        the alert issue's label (uptime)
# --issues uses the gh CLI, so it needs GH_TOKEN (or gh auth login) and,
# outside a clone of the repo, GH_REPO=owner/repo.
set -uo pipefail
export LC_ALL=C

base=${UPTIME_URL:-https://jove.grandimam.dev}
base=${base%/}
timeout=${UPTIME_TIMEOUT:-10}
retry_delay=${UPTIME_RETRY_DELAY:-30}
cert_days=${UPTIME_CERT_DAYS:-14}
label=${UPTIME_LABEL:-uptime}

issues=false
dry_run=false
for arg in "$@"; do
	case "$arg" in
	--issues) issues=true ;;
	--dry-run) issues=true dry_run=true ;;
	-h | --help)
		awk 'NR > 1 && /^#/ { sub(/^# ?/, ""); print; next } NR > 1 { exit }' "$0"
		exit 0
		;;
	*)
		echo "check-uptime: unknown argument $arg (see --help)" >&2
		exit 2
		;;
	esac
done

hostport=${base#*://}
hostport=${hostport%%/*}
host=${hostport%%:*}
port=443
case "$hostport" in *:*) port=${hostport##*:} ;; esac

tmp=$(mktemp -d) || exit 2
trap 'rm -rf "$tmp"' EXIT

# fetch NAME URL: GET URL into $tmp/NAME, setting code, secs and ctype, or err
# when the request itself failed (DNS, connection, TLS or timeout).
fetch() {
	local out rc
	err=""
	out=$(curl -sS --max-time "$timeout" -A jove-uptime-check -o "$tmp/$1" \
		-w '%{http_code} %{time_total} %{content_type}' "$2" 2>"$tmp/$1.err")
	rc=$?
	read -r code secs ctype <<<"$out"
	if [ "$rc" -ne 0 ]; then
		err="$2: $(head -n 1 "$tmp/$1.err")"
		return 1
	fi
	secs=$(printf '%.2f' "$secs")
}

# get NAME URL: fetch, insisting on HTTP 200.
get() {
	fetch "$1" "$2" || { detail=$err; return 1; }
	[ "$code" = 200 ] || { detail="HTTP $code from $2"; return 1; }
}

# snippet FILE: the start of a response on one line, for error messages.
snippet() { head -c 100 "$1" | tr '\r\n\t' '   '; }

# to_epoch DATE: openssl's "Feb 28 20:20:00 2027 GMT" as Unix time, with GNU
# date (Linux) or BSD date (macOS).
to_epoch() {
	date -u -d "$1" +%s 2>/dev/null || date -u -j -f '%b %e %T %Y %Z' "$1" +%s 2>/dev/null
}

# Each check sets detail, saying what it found, and fails if something's wrong.

check_health() {
	local url=$base/v1/health
	get health "$url" || return 1
	if ! grep -q '"status":"ok"' "$tmp/health"; then
		detail="$url didn't say \"status\":\"ok\": $(snippet "$tmp/health")"
		return 1
	fi
	version=$(sed -n 's/.*"version":"\([^"]*\)".*/\1/p' "$tmp/health")
	detail="ok in ${secs}s, version ${version:-unknown}"
}

check_home() {
	get home "$base/" || return 1
	case "$ctype" in
	text/html*) ;;
	*) detail="$base/ isn't HTML (Content-Type: ${ctype:-none})"; return 1 ;;
	esac
	if ! grep -qi '<html' "$tmp/home"; then
		detail="$base/ has no <html> tag: $(snippet "$tmp/home")"
		return 1
	fi
	detail="HTML in ${secs}s"
}

check_auth() {
	local url=$base/v1/auth/status
	get auth "$url" || return 1
	if grep -q '"configured":true' "$tmp/auth"; then
		detail="connected"
	elif grep -q '"configured":false' "$tmp/auth"; then
		detail="GitHub sign-in isn't connected (\"configured\":false), so nobody can sign in; set it up again at $base/setup"
		return 1
	else
		detail="$url didn't say whether GitHub is configured: $(snippet "$tmp/auth")"
		return 1
	fi
}

check_tls() {
	local rc reason notafter end days=""
	# perl's alarm limits how long openssl can take; it has no timeout of its own.
	{ perl -e 'alarm shift; exec @ARGV' "$timeout" \
		openssl s_client -connect "$host:$port" -servername "$host" \
		</dev/null >"$tmp/tls" 2>"$tmp/tls.err"; } 2>/dev/null
	rc=$?
	if [ "$rc" -eq 142 ]; then
		detail="no TLS handshake with $host:$port within ${timeout}s"
		return 1
	fi
	if ! openssl x509 -in "$tmp/tls" -out "$tmp/cert.pem" 2>/dev/null; then
		# Keep the reason from openssl's "<id>:error:<code>:<lib>:<func>:<reason>:<file>:<line>:<reason>".
		reason=$(grep -m 1 -iE 'errno|error|refused|unknown' "$tmp/tls.err" |
			tr -d '\r' | sed -E 's/^[0-9A-F]+:error:([^:]*:){5}[0-9]+://')
		detail="couldn't get the certificate from $host:$port${reason:+: $reason}"
		return 1
	fi
	notafter=$(openssl x509 -in "$tmp/cert.pem" -noout -enddate | cut -d= -f2)
	if end=$(to_epoch "$notafter"); then
		days=$(((end - $(date +%s)) / 86400))
	fi
	if ! openssl x509 -in "$tmp/cert.pem" -noout -checkend $((cert_days * 86400)) >/dev/null; then
		detail="the certificate expires $notafter${days:+ ($days days left)}; Caddy renews about 30 days ahead, so renewal is failing"
		return 1
	fi
	detail="valid until $notafter${days:+ ($days days)}"
}

check_install() {
	local url=$base/install.sh
	get install "$url" || return 1
	# The web app answers unknown paths with its HTML page, so a 200 alone
	# doesn't mean the script is there.
	if [ "$(head -c 2 "$tmp/install")" != '#!' ]; then
		detail="$url isn't a shell script: $(snippet "$tmp/install")"
		return 1
	fi
	detail="a shell script, $(wc -c <"$tmp/install" | tr -d ' ') bytes"
}

check_backups() {
	local url=$base/v1/health backups
	get backups "$url" || return 1
	backups=$(sed -n 's/.*"backups":"\([^"]*\)".*/\1/p' "$tmp/backups")
	case "$backups" in
	ok) detail="the newest backup is under 26 hours old" ;;
	"") detail="not reported: the server keeps no backups beside its database, or predates this check" ;;
	stale)
		detail="the newest backup is over 26 hours old, so the daily backup is failing; see journalctl -u jove-backup on the host"
		return 1
		;;
	missing)
		detail="there are no finished backups; see journalctl -u jove-backup on the host"
		return 1
		;;
	*)
		detail="$url said \"backups\":\"$backups\", which this check doesn't know"
		return 1
		;;
	esac
}

names=(health home auth tls install backups)
titles=("API health" "home page" "GitHub sign-in" "TLS certificate" "install.sh" "backups")
case "${UPTIME_MODE:-site}" in
site) names=(home tls install); titles=("home page" "TLS certificate" "install.sh") ;;
server) ;;
*) echo 'UPTIME_MODE must be site or server' >&2; exit 2 ;;
esac
status=()
details=()
version=""

# say LINE: print LINE and keep it for the workflow's job summary.
say() { printf '%s\n' "$1" | tee -a "$tmp/report"; }

# run I: run check I and record its result.
run() {
	detail=""
	if "check_${names[$1]}"; then status[$1]=ok; else status[$1]=FAIL; fi
	details[$1]=$detail
	say "$(printf '  %-4s  %-16s %s' "${status[$1]}" "${titles[$1]}" "$detail")"
}

# failing: the indexes of the checks that are failing.
failing() {
	local i
	for i in "${!names[@]}"; do
		[ "${status[$i]}" = ok ] || echo "$i"
	done
}

say "Checking $base at $(date -u '+%Y-%m-%d %H:%M:%S UTC')"
for i in "${!names[@]}"; do run "$i"; done

retry=($(failing))
if [ ${#retry[@]} -gt 0 ]; then
	[ ${#retry[@]} -eq 1 ] && what="the failed check" || what="the ${#retry[@]} failed checks"
	say "Retrying $what in ${retry_delay}s"
	sleep "$retry_delay"
	for i in "${retry[@]}"; do run "$i"; done
fi

failed=($(failing))
if [ ${#failed[@]} -eq 0 ]; then
	say "All ${#names[@]} checks passed."
else
	say "${#failed[@]} of ${#names[@]} checks failed."
	if [ -n "${GITHUB_ACTIONS:-}" ]; then
		for i in "${failed[@]}"; do
			echo "::error title=${titles[$i]}::$(printf '%s' "${details[$i]}" | sed 's/%/%25/g')"
		done
	fi
fi
if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
	{ echo '```'; cat "$tmp/report"; echo '```'; } >>"$GITHUB_STEP_SUMMARY"
fi

$issues || exit $((${#failed[@]} > 0))

# The alert issue. At most one is open at a time: it's opened on the first
# failure, commented on while checks keep failing and closed once they pass.

# gh_write ARGS...: run a gh command that changes the repo or, with
# --dry-run, show it (and the body it would post) instead.
gh_write() {
	local a
	if ! $dry_run; then
		gh "$@"
		return
	fi
	printf '[dry-run] gh'
	printf ' %q' "$@"
	printf '\n'
	for a in "$@"; do
		[ "$a" = "$tmp/body.md" ] && sed 's/^/[dry-run]   | /' "$a"
	done
	return 0
}

# md TEXT: TEXT made safe to drop into Markdown, where <html> would vanish.
md() { printf '%s' "$1" | sed 's/</\&lt;/g'; }

now=$(date -u '+%Y-%m-%d %H:%M UTC')
run_url=""
if [ -n "${GITHUB_RUN_ID:-}" ]; then
	run_url="${GITHUB_SERVER_URL:-https://github.com}/${GITHUB_REPOSITORY}/actions/runs/${GITHUB_RUN_ID}"
fi

if ! open=$(gh issue list --state open --label "$label" --limit 1 --json number,createdAt \
	--jq '.[] | "\(.number) \(.createdAt | fromdateiso8601 | floor)"'); then
	echo "check-uptime: couldn't look for an open '$label' issue" >&2
	exit 2
fi
issue=${open%% *}
opened=${open#* }

if [ ${#failed[@]} -gt 0 ]; then
	{
		if [ -z "$issue" ]; then
			echo "$host failed ${#failed[@]} of ${#names[@]} uptime checks at $now, each retried once:"
		else
			echo "Still failing ${#failed[@]} of ${#names[@]} checks at $now:"
		fi
		echo
		for i in "${failed[@]}"; do
			echo "- **${titles[$i]}**: $(md "${details[$i]}")"
		done
		echo
		[ -n "$version" ] && echo "The API reports version $version."
		[ -n "$run_url" ] && echo "Run: $run_url"
		if [ -z "$issue" ]; then
			echo
			echo "The uptime workflow comments here each time the checks fail and closes this issue when they all pass again. To check by hand, run \`make uptime\`."
		fi
	} >"$tmp/body.md"
	if [ -z "$issue" ]; then
		gh_write label create "$label" --color d73a4a --force \
			--description "$host is down (opened and closed by the uptime workflow)" ||
			echo "check-uptime: couldn't create the '$label' label" >&2
		gh_write issue create --title "$host is down" --label "$label" --body-file "$tmp/body.md" || exit 2
	else
		gh_write issue comment "$issue" --body-file "$tmp/body.md" || exit 2
	fi
	exit 1
fi

if [ -n "$issue" ]; then
	minutes=$((($(date +%s) - opened + 30) / 60))
	[ "$minutes" -eq 1 ] && unit=minute || unit=minutes
	gh_write issue close "$issue" --reason completed \
		--comment "Back up after $minutes $unit: all checks passed at $now${version:+, running $version}.${run_url:+ Run: $run_url}" || exit 2
fi
exit 0
