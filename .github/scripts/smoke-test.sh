#!/usr/bin/env bash
# Smoke-test a tldr-server image: run it hardened and check every interface.
# Usage: smoke-test.sh <image>
set -euo pipefail

image="${1:?usage: smoke-test.sh <image>}"
name="tldr-smoke-$$"
port="${SMOKE_PORT:-18080}"
sshport="${SMOKE_SSH_PORT:-12222}"
base="http://127.0.0.1:${port}"

cleanup() {
  docker logs "$name" 2>&1 | tail -20 || true
  docker rm -f "$name" >/dev/null 2>&1 || true
}
trap cleanup EXIT

fail() { echo "FAIL: $*" >&2; exit 1; }

docker run -d --name "$name" \
  --read-only --cap-drop ALL --security-opt no-new-privileges \
  --tmpfs /data:rw,size=16m,uid=65532,gid=65532 \
  -p "127.0.0.1:${port}:8080" -p "127.0.0.1:${sshport}:2222" "$image" >/dev/null

for _ in $(seq 1 30); do
  curl -fsS "$base/healthz" >/dev/null 2>&1 && break
  sleep 1
done

[ "$(curl -fsS "$base/healthz")" = "ok" ] || fail "/healthz"

out="$(curl -fsS "$base/tar")"
grep -q "tar" <<<"$out" || fail "curl /tar"
grep -q $'\e\[' <<<"$out" || fail "curl /tar has no colors"

out="$(curl -fsS "$base/tar?nocolor")"
grep -q $'\e' <<<"$out" && fail "?nocolor still colored"
curl -fsS "$base/linux/tar?lang=it" >/dev/null || fail "/linux/tar?lang=it"
out="$(curl -fsS "$base/search?q=tar")"
grep -q '^tar ' <<<"$out" || fail "/search"

ctype="$(curl -fsS -o /dev/null -w '%{content_type}' -H 'Accept: text/html' "$base/tar")"
[[ "$ctype" == text/html* ]] || fail "browser did not get HTML ($ctype)"

out="$(curl -fsSI -H 'Accept: text/html' "$base/tar")"
grep -qi "^content-security-policy: default-src 'none'" <<<"$out" || fail "CSP header"

status="$(curl -fsS "$base/api/status")"
grep -q '"commands":' <<<"$status" || fail "/api/status"
grep -q '"version":"v' <<<"$status" || fail "/api/status has no pages version"
grep -q '"update":{"enabled":true' <<<"$status" || fail "/api/status has no updater state"
out="$(curl -fsS "$base/api/pages/common/tar")"
grep -q '"name":"tar"' <<<"$out" || fail "/api/pages"

code="$(curl -s -o /dev/null -w '%{http_code}' "$base/definitely-not-a-command")"
[ "$code" = "404" ] || fail "missing page returned $code"

sshq() {
  ssh -p "$sshport" -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null \
    -o LogLevel=ERROR -o ConnectTimeout=5 smoke@127.0.0.1 "$@"
}
out="$(sshq tar)" || fail "ssh tar"
grep -q "tar" <<<"$out" || fail "ssh tar output"
grep -q $'\e\[' <<<"$out" || fail "ssh tar has no colors"
out="$(sshq git commit --no-color)" || fail "ssh git commit"
grep -q "git commit" <<<"$out" || fail "ssh git commit output"
out="$(sshq -- -s tar)" || fail "ssh search"
grep -q '^tar ' <<<"$out" || fail "ssh search output"
# Interactive browser: open it in a pseudo-terminal, search, quit.
if command -v script >/dev/null; then
  tui="$( { sleep 2; printf 'tar'; sleep 1; printf '\r'; sleep 1; printf 'q'; sleep 1; } |
    script -qfec "ssh -tt -p $sshport -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR smoke@127.0.0.1" /dev/null 2>&1 || true)"
  grep -q "Archiving utility" <<<"$tui" || fail "ssh interactive browser"
fi
set +e
sshq 'tar; id' >/dev/null 2>&1; code=$?
set -e
[ "$code" = "2" ] || fail "ssh accepted a shell command (exit $code)"
logs="$(docker logs "$name" 2>&1)"
grep -q "ssh host key" <<<"$logs" || fail "no ssh host key log"

out="$(docker exec "$name" /tldr-server query tar)" || fail "query subcommand"
grep -q tar <<<"$out" || fail "query subcommand output"
docker exec "$name" /tldr-server healthcheck || fail "healthcheck subcommand"

[ "$(docker inspect -f '{{.Config.User}}' "$image")" = "65532:65532" ] || fail "image does not run as non-root"

echo "smoke test passed"
