#!/usr/bin/env bash
# Smoke-test a tldr-server image: run it hardened and check every interface.
# Usage: smoke-test.sh <image>
set -euo pipefail

image="${1:?usage: smoke-test.sh <image>}"
name="tldr-smoke-$$"
port="${SMOKE_PORT:-18080}"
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
  -p "127.0.0.1:${port}:8080" "$image" >/dev/null

for _ in $(seq 1 30); do
  curl -fsS "$base/healthz" >/dev/null 2>&1 && break
  sleep 1
done

[ "$(curl -fsS "$base/healthz")" = "ok" ] || fail "/healthz"

out="$(curl -fsS "$base/tar")"
grep -q "tar" <<<"$out" || fail "curl /tar"
grep -q $'\e\[' <<<"$out" || fail "curl /tar has no colors"

curl -fsS "$base/tar?nocolor" | grep -q $'\e' && fail "?nocolor still colored"
curl -fsS "$base/linux/tar?lang=it" >/dev/null || fail "/linux/tar?lang=it"
curl -fsS "$base/search?q=tar" | grep -q '^tar ' || fail "/search"

ctype="$(curl -fsS -o /dev/null -w '%{content_type}' -H 'Accept: text/html' "$base/tar")"
[[ "$ctype" == text/html* ]] || fail "browser did not get HTML ($ctype)"

curl -fsSI -H 'Accept: text/html' "$base/tar" | grep -qi "^content-security-policy: default-src 'none'" || fail "CSP header"

status="$(curl -fsS "$base/api/status")"
grep -q '"commands":' <<<"$status" || fail "/api/status"
grep -q '"version":"v' <<<"$status" || fail "/api/status has no pages version"
curl -fsS "$base/api/pages/common/tar" | grep -q '"name":"tar"' || fail "/api/pages"

code="$(curl -s -o /dev/null -w '%{http_code}' "$base/definitely-not-a-command")"
[ "$code" = "404" ] || fail "missing page returned $code"

docker exec "$name" /tldr-server query tar | grep -q tar || fail "query subcommand"
docker exec "$name" /tldr-server healthcheck || fail "healthcheck subcommand"

[ "$(docker inspect -f '{{.Config.User}}' "$image")" = "65532:65532" ] || fail "image does not run as non-root"

echo "smoke test passed"
