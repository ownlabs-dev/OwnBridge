#!/usr/bin/env bash
# End-to-end test: a local OwnMail as the remote mail server, OwnBridge
# with -allow-private-hosts, and the Go test in internal/e2e (build tag
# e2e) as a real MCP client and OAuth program. With Docker running, the
# test also starts its own Dovecot container (shared mailboxes, quota and
# the out-of-office reply over ManageSieve; skipped without Docker, or
# with E2E_DOVECOT=0).
#
#   OWNMAIL_BIN=/path/to/ownmail scripts/e2e.sh
#
# Needs Go, Node (for the web interface), curl and jq. Environment:
#   OWNMAIL_BIN     an OwnMail binary (required)
#   OWNBRIDGE_BIN   an OwnBridge binary to test instead of building one
#   E2E_KEEP=1      keep the data directories and logs (and print where)
#   E2E_RUN         passed to go test -run
#   E2E_DOVECOT=0   skip the Dovecot part
#   E2E_STALWART=1  also start Stalwart in Docker (scripts/stalwart-test.sh) and
#                   run the JMAP tests against it (TestJMAPStalwart); the
#                   JMAP tests against OwnMail (TestJMAPOwnMail) always run
#   E2E_OWNMAIL_JMAP=0  skip the JMAP tests against OwnMail
#
# Everything it starts runs on 127.0.0.1 and is stopped at the end; the
# work directory is removed unless E2E_KEEP=1.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
: "${OWNMAIL_BIN:?set OWNMAIL_BIN to an OwnMail binary}"
for tool in go curl jq; do
	command -v "$tool" >/dev/null || { echo "e2e: $tool is needed" >&2; exit 2; }
done

# Short: OwnMail's admin socket lives below its data directory.
WORK=$(mktemp -d "${TMPDIR:-/tmp}/obe2e.XXXXXX")
if [ ${#WORK} -gt 40 ]; then
	rm -rf "$WORK"
	WORK=$(mktemp -d /tmp/obe2e.XXXXXX)
fi
PIDS=()
cleanup() {
	local status=$?
	for pid in "${PIDS[@]}"; do
		kill "$pid" 2>/dev/null || true
	done
	for pid in "${PIDS[@]}"; do
		wait "$pid" 2>/dev/null || true
	done
	if [ -n "${STALWART_STARTED:-}" ]; then
		STALWART_NAME=$STALWART_STARTED "$ROOT/scripts/stalwart-test.sh" stop || true
	fi
	if [ "$status" -ne 0 ]; then
		for log in "$WORK"/ownmail.log "$WORK"/ownbridge.log; do
			[ -f "$log" ] && { echo "--- $(basename "$log") (last 40 lines)"; tail -n 40 "$log"; } >&2
		done
	fi
	if [ "${E2E_KEEP:-}" = 1 ]; then
		echo "e2e: kept $WORK" >&2
	else
		rm -rf "$WORK"
	fi
	exit "$status"
}
trap cleanup EXIT INT TERM

# free_port prints a port on 127.0.0.1 that nothing listens on.
free_port() {
	local p
	for _ in $(seq 1 200); do
		p=$((20000 + RANDOM % 40000))
		if ! (exec 3<>"/dev/tcp/127.0.0.1/$p") 2>/dev/null; then
			echo "$p"
			return
		fi
	done
	echo "e2e: no free port" >&2
	exit 1
}

# wait_for runs the command until it succeeds, at most $1 seconds.
wait_for() {
	local secs=$1
	shift
	for _ in $(seq 1 $((secs * 4))); do
		"$@" >/dev/null 2>&1 && return 0
		sleep 0.25
	done
	echo "e2e: timed out waiting for: $*" >&2
	return 1
}

listening() { (exec 3<>"/dev/tcp/127.0.0.1/$1") 2>/dev/null; }

setup_code() { sed -n 's/.*setup_code=\([A-Z0-9-]*\).*/\1/p' "$1" | head -n 1; }

# ---- OwnBridge binary ----
if [ -n "${OWNBRIDGE_BIN:-}" ]; then
	BRIDGE_BIN=$OWNBRIDGE_BIN
else
	echo "e2e: building OwnBridge with the web interface" >&2
	if [ -s "${NVM_DIR:-$HOME/.nvm}/nvm.sh" ]; then
		export NVM_DIR="${NVM_DIR:-$HOME/.nvm}"
		# shellcheck disable=SC1091
		. "$NVM_DIR/nvm.sh" >/dev/null
	fi
	command -v node >/dev/null || { echo "e2e: node is needed to build the web interface" >&2; exit 2; }
	(cd "$ROOT/web" && { [ -d node_modules ] || npm ci --no-audit --no-fund; } && npm run build) >"$WORK/web-build.log" 2>&1 ||
		{ tail -n 40 "$WORK/web-build.log" >&2; exit 1; }
	(cd "$ROOT" && go build -tags webui -o "$WORK/ownbridge" ./cmd/ownbridge)
	BRIDGE_BIN=$WORK/ownbridge
fi

# ---- OwnMail ----
MAIL_HTTP=$(free_port) MAIL_SMTP=$(free_port) MAIL_SUB=$(free_port) MAIL_SUBS=$(free_port) MAIL_IMAPS=$(free_port) MAIL_SIEVE=$(free_port)
MAIL_HOST=mail.example.test
DOMAIN=example.test
ALICE_PW="alice-$(head -c 12 /dev/urandom | od -An -tx1 | tr -d ' \n')"
BOB_PW="bob-$(head -c 12 /dev/urandom | od -An -tx1 | tr -d ' \n')"
mkdir -p "$WORK/om" "$WORK/ob"
"$OWNMAIL_BIN" serve -data "$WORK/om" -listen "127.0.0.1:$MAIL_HTTP" -hostname "$MAIL_HOST" -tls internal \
	-smtp "127.0.0.1:$MAIL_SMTP" -submission "127.0.0.1:$MAIL_SUB" -submissions "127.0.0.1:$MAIL_SUBS" \
	-imaps "127.0.0.1:$MAIL_IMAPS" -managesieve "127.0.0.1:$MAIL_SIEVE" \
	-update-check=false -error-reports=false -reach-check=false >"$WORK/ownmail.log" 2>&1 &
PIDS+=($!)
wait_for 30 grep -q setup_code= "$WORK/ownmail.log"
OM="http://127.0.0.1:$MAIL_HTTP"
JAR=$WORK/ownmail.jar
H='X-Ownmail-Request: 1'
om() { curl -fsS -b "$JAR" -c "$JAR" -H "$H" -H 'Content-Type: application/json' "$@"; }
om -X POST "$OM/api/setup" -d "$(jq -n --arg code "$(setup_code "$WORK/ownmail.log")" \
	'{code: $code, email: "admin@example.org", password: "ownmail-admin-password"}')" >/dev/null
om -X POST "$OM/api/mail/domains" -d "{\"domain\":\"$DOMAIN\"}" >/dev/null
om -X POST "$OM/api/mail/domains/$DOMAIN/activate" | jq -e '.active == true' >/dev/null
om -X POST "$OM/api/mail/domains/$DOMAIN/mailboxes" -d "$(jq -n --arg pw "$ALICE_PW" '{local_part: "alice", password: $pw}')" >/dev/null
om -X POST "$OM/api/mail/domains/$DOMAIN/mailboxes" -d "$(jq -n --arg pw "$BOB_PW" '{local_part: "bob", password: $pw}')" >/dev/null
wait_for 30 listening "$MAIL_IMAPS"
wait_for 30 listening "$MAIL_SUBS"
wait_for 30 listening "$MAIL_SIEVE"
# The mail service loads new mailboxes a moment after the API created them.
wait_for 30 grep -q 'mailboxes=2' "$WORK/ownmail.log"

# ---- Stalwart (optional) ----
if [ "${E2E_STALWART:-}" = 1 ]; then
	command -v docker >/dev/null || { echo "e2e: E2E_STALWART=1 needs docker" >&2; exit 2; }
	export STALWART_NAME="ownbridge-e2e-stalwart-$$"
	echo "e2e: starting Stalwart ($STALWART_NAME)" >&2
	"$ROOT/scripts/stalwart-test.sh" start >"$WORK/stalwart.env"
	STALWART_STARTED=$STALWART_NAME
	# shellcheck disable=SC1091
	. "$WORK/stalwart.env"
	unset STALWART_NAME
fi

# ---- OwnBridge ----
BRIDGE_PORT=$(free_port)
BRIDGE_URL="http://127.0.0.1:$BRIDGE_PORT"
"$BRIDGE_BIN" serve -data "$WORK/ob" -listen "127.0.0.1:$BRIDGE_PORT" -public-url "$BRIDGE_URL" \
	-allow-private-hosts >"$WORK/ownbridge.log" 2>&1 &
PIDS+=($!)
wait_for 30 grep -q setup_code= "$WORK/ownbridge.log"
wait_for 30 curl -fsS "$BRIDGE_URL/healthz"

# ---- The test ----
echo "e2e: OwnMail on $OM (IMAP $MAIL_IMAPS, submission $MAIL_SUBS, ManageSieve $MAIL_SIEVE), OwnBridge on $BRIDGE_URL" >&2
cd "$ROOT"
E2E_BRIDGE_URL=$BRIDGE_URL \
E2E_BRIDGE_SETUP_CODE=$(setup_code "$WORK/ownbridge.log") \
E2E_BRIDGE_DATA=$WORK/ob \
E2E_BRIDGE_LOG=$WORK/ownbridge.log \
E2E_MAIL_HTTP=127.0.0.1:$MAIL_HTTP \
E2E_MAIL_HOSTNAME=$MAIL_HOST \
E2E_MAIL_IMAPS=127.0.0.1:$MAIL_IMAPS \
E2E_MAIL_SUBMISSIONS=127.0.0.1:$MAIL_SUBS \
E2E_MAIL_SIEVE=127.0.0.1:$MAIL_SIEVE \
E2E_MAIL_DOMAIN=$DOMAIN \
E2E_ALICE_PASSWORD=$ALICE_PW \
E2E_BOB_PASSWORD=$BOB_PW \
	go test -tags e2e -count=1 -v -timeout 15m ${E2E_RUN:+-run "$E2E_RUN"} ./internal/e2e/
