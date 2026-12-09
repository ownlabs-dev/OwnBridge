#!/usr/bin/env bash
# A throwaway Stalwart mail server in Docker for the JMAP tests
# (internal/remote/jmap, build tag e2e): domain example.test with the
# users alice and bob, a disk quota for alice and an API key of alice.
# Besides JMAP (443) it publishes IMAP (993) and submission (465), for
# OwnBridge's connection test (internal/e2e).
#
#   eval "$(scripts/stalwart-test.sh start)"
#   go test -tags e2e -count=1 -run TestE2E -v ./internal/remote/jmap/
#   scripts/stalwart-test.sh stop
#
# start prints the JMAP_E2E_* variables as export lines (and the admin
# sign-in as a comment). Everything lives in memory (tmpfs) inside one
# container, removed with its anonymous volumes by stop. The image stays.
#
# Environment:
#   STALWART_IMAGE  the image (default stalwartlabs/stalwart:v1.2.4)
#   STALWART_NAME   the container's name (default ownbridge-jmap-stalwart)
#
# Needs docker, curl and jq.
set -euo pipefail

IMAGE=${STALWART_IMAGE:-stalwartlabs/stalwart:v1.2.4}
NAME=${STALWART_NAME:-ownbridge-jmap-stalwart}
HOSTNAME_=mail.example.test
DOMAIN=example.test

for tool in docker curl jq; do
	command -v "$tool" >/dev/null || { echo "stalwart-test: $tool is needed" >&2; exit 2; }
done

rand() { head -c 12 /dev/urandom | od -An -tx1 | tr -d ' \n'; }

stop() {
	# -v removes the container's anonymous volumes, nothing else.
	docker rm -f -v "$NAME" >/dev/null 2>&1 || true
}

start() {
	if docker inspect "$NAME" >/dev/null 2>&1; then
		echo "stalwart-test: a container $NAME exists; run '$0 stop' first" >&2
		exit 1
	fi
	local admin_pw alice_pw bob_pw
	admin_pw="admin-$(rand)"
	alice_pw="alice-$(rand)"
	bob_pw="bob-$(rand)"

	# The data store's settings are written inside the container; data and
	# settings live on tmpfs, so no volume is left behind.
	docker run -d --rm --name "$NAME" \
		-e STALWART_RECOVERY_ADMIN="admin:$admin_pw" \
		-e STALWART_HOSTNAME="$HOSTNAME_" \
		--tmpfs /etc/stalwart:uid=2000,gid=2000,mode=0700 \
		--tmpfs /var/lib/stalwart:uid=2000,gid=2000,mode=0700 \
		-p 127.0.0.1::443 -p 127.0.0.1::993 -p 127.0.0.1::465 \
		--entrypoint /bin/sh "$IMAGE" -c \
		'printf %s "{\"@type\":\"RocksDb\",\"path\":\"/var/lib/stalwart/data\"}" > /etc/stalwart/config.json && exec /usr/local/bin/stalwart --config /etc/stalwart/config.json' \
		>/dev/null
	trap 'status=$?; [ $status -ne 0 ] && { docker logs "$NAME" 2>&1 | tail -n 20 >&2; stop; }; exit $status' EXIT

	local port url
	port=$(docker port "$NAME" 443/tcp | head -n 1 | sed 's/.*://')
	local imaps subs
	imaps=$(docker port "$NAME" 993/tcp | head -n 1 | sed 's/.*://')
	subs=$(docker port "$NAME" 465/tcp | head -n 1 | sed 's/.*://')
	url="https://127.0.0.1:$port"
	local ok=
	for _ in $(seq 1 120); do
		if curl -fsk -o /dev/null -u "admin:$admin_pw" "$url/jmap/session"; then
			ok=1
			break
		fi
		sleep 0.5
	done
	[ -n "$ok" ] || { echo "stalwart-test: the server did not come up" >&2; exit 1; }

	# Management is JMAP too (objects x:Domain, x:Account, x:ApiKey).
	jmap() { # user:password, method calls (JSON)
		curl -fsSk -u "$1" -H 'Content-Type: application/json' "$url/jmap/" \
			-d "{\"using\":[\"urn:ietf:params:jmap:core\",\"urn:stalwart:jmap\"],\"methodCalls\":$2}"
	}
	local out domain_id
	out=$(jmap "admin:$admin_pw" "[[\"x:Domain/set\",{\"create\":{\"d\":{\"name\":\"$DOMAIN\"}}},\"0\"]]")
	domain_id=$(jq -er '.methodResponses[0][1].created.d.id' <<<"$out") ||
		{ echo "stalwart-test: creating the domain failed: $out" >&2; exit 1; }
	out=$(jmap "admin:$admin_pw" "$(jq -nc --arg d "$domain_id" --arg a "$alice_pw" --arg b "$bob_pw" '[["x:Account/set",{create:{
		alice:{"@type":"User",name:"alice",domainId:$d,quotas:{maxDiskQuota:104857600},credentials:{"0":{"@type":"Password",secret:$a}}},
		bob:{"@type":"User",name:"bob",domainId:$d,credentials:{"0":{"@type":"Password",secret:$b}}}}},"0"]]')")
	jq -e '.methodResponses[0][1].created | has("alice") and has("bob")' <<<"$out" >/dev/null ||
		{ echo "stalwart-test: creating the users failed: $out" >&2; exit 1; }
	out=$(jmap "alice@$DOMAIN:$alice_pw" '[["x:ApiKey/set",{"create":{"k":{"description":"ownbridge test"}}},"0"]]')
	local token
	token=$(jq -er '.methodResponses[0][1].created.k.secret' <<<"$out") ||
		{ echo "stalwart-test: creating the API key failed: $out" >&2; exit 1; }
	trap - EXIT

	local version
	version=$(docker image inspect "$IMAGE" --format '{{index .Config.Labels "org.opencontainers.image.version"}}' 2>/dev/null || true)
	cat <<EOF
# Stalwart ${version:-$IMAGE} in container $NAME at $url (admin:$admin_pw)
export JMAP_E2E_URL=alice@$HOSTNAME_
export JMAP_E2E_CONNECT=127.0.0.1:$port
export JMAP_E2E_ALICE_USER=alice@$DOMAIN
export JMAP_E2E_ALICE_PASS=$alice_pw
export JMAP_E2E_BOB_USER=bob@$DOMAIN
export JMAP_E2E_BOB_PASS=$bob_pw
export JMAP_E2E_ALICE_TOKEN=$token
export JMAP_E2E_EXPECT_QUOTA=1
export JMAP_E2E_IMAPS=127.0.0.1:$imaps
export JMAP_E2E_SUBMISSIONS=127.0.0.1:$subs
EOF
}

case "${1:-}" in
start) start ;;
stop) stop ;;
*)
	echo "usage: $0 start|stop" >&2
	exit 2
	;;
esac
