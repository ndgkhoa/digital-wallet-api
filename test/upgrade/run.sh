#!/usr/bin/env bash
# Upgrade test: the last release under the new migrations, then the new one.
set -euo pipefail

previous=${1:?usage: test/upgrade/run.sh <previous release, such as 1.0.0>}
old="ghcr.io/ndgkhoa/digital-wallet-api:$previous"
new="digital-wallet-api:local"
out=upgrade-out
compose=(docker compose -f deploy/compose.yaml)

cleanup() { "${compose[@]}" down -v --remove-orphans >/dev/null 2>&1 || true; }
trap cleanup EXIT

# The last release's own collection and sample data are its clients.
rm -rf "$out" && mkdir -p "$out"
git archive "v$previous" bruno | tar -x -C "$out"

# Each run starts with fresh rate-limit counters: the runs follow each other.
old_collection() {
  echo "== $1"
  shift
  "${compose[@]}" exec -T redis redis-cli FLUSHALL >/dev/null
  (cd "$out/bruno" && npx --no bru run --env local --exclude-tags=grpc,needs-grpc "$@")
}

cleanup
WALLET_IMAGE=$old "${compose[@]}" up -d --wait
WALLET_IMAGE=$old "${compose[@]}" run --rm --no-deps wallet seed
old_collection "previous release on its own schema" --bail

make --no-print-directory image
WALLET_IMAGE=$new "${compose[@]}" run --rm --no-deps migrate
old_collection "previous release on the new schema" --bail

WALLET_IMAGE=$new "${compose[@]}" up -d --wait --no-deps wallet worker
old_collection "new release, called as the previous one was" --reporter-json ../new.json || true
failed=$(jq -r '.[0].results[] | select(([.testResults[]? | select(.status != "pass")] | length) > 0 or .error != null) | .test.filename' "$out/new.json" | sort)
allowed=$(grep -v '^#' test/upgrade/known-changes.txt | awk -F'|' -v v="$previous" '$1 == v {print $2}' | sort)
unexpected=$(comm -23 <(echo "$failed") <(echo "$allowed") | sed '/^$/d')
if [ -n "$unexpected" ]; then
  echo "the new release breaks what $previous's clients did:"; echo "$unexpected"; exit 1
fi
stale=$(comm -13 <(echo "$failed") <(echo "$allowed") | sed '/^$/d')
if [ -n "$stale" ]; then
  echo "listed in known-changes.txt but no longer failing; remove:"; echo "$stale"; exit 1
fi
WALLET_IMAGE=$new "${compose[@]}" run --rm --no-deps wallet verify
echo "upgrade from $previous passed"
