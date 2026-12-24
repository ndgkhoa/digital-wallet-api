#!/usr/bin/env bash
# One chaos run: load while services die and the bank is cut, then checks
# that every invariant holds and each acknowledged transfer exists once.
#
# Usage: test/chaos/run.sh [duration in seconds]   (make chaos CHAOS_SECONDS=600)
set -euo pipefail

seconds=${1:-600}
customers=${CUSTOMERS:-500}
out=${OUT:-chaos-out}
compose=(docker compose -f deploy/compose.yaml -f deploy/compose.load.yaml -f deploy/compose.chaos.yaml)
mkdir -p "$out"
: >"$out/actions.log"

log() { printf '%s %s\n' "$(date -u +%H:%M:%S)" "$*" | tee -a "$out/actions.log"; }
psql_wallet() { "${compose[@]}" exec -T postgres psql -U postgres -d wallet -tA "$@"; }

log "start the stack and seed $customers customers"
"${compose[@]}" up -d --wait --build
"${compose[@]}" run --rm --no-deps wallet seed --customers "$customers" >/dev/null

log "load for ${seconds}s"
k6 run --quiet --no-thresholds -e ACK_LOG=1 -e CUSTOMERS="$customers" -e RATE=100 -e DURATION="${seconds}s" \
  test/load/transfers.js >"$out/transfers.log" 2>&1 &
transfers=$!
k6 run --quiet --no-thresholds -e CUSTOMERS="$customers" -e WITHDRAWAL_RATE=10 -e DEPOSIT_RATE=10 -e DURATION="${seconds}s" \
  test/load/funding.js >"$out/funding.log" 2>&1 &
funding=$!

# Faults start once k6 sends transfers and stop a minute before it does.
start=$SECONDS
until grep -q '^.*ack ' "$out/transfers.log" 2>/dev/null; do
  ((SECONDS - start < 300)) || { log "FAIL: k6 never started sending transfers"; exit 1; }
  sleep 2
done
sleep 10
end=$((start + seconds - 60))
while ((SECONDS < end)); do
  case $((RANDOM % 4)) in
    0)
      log "SIGKILL the service"
      docker kill -s KILL "$("${compose[@]}" ps -q wallet)" >/dev/null
      sleep 3
      "${compose[@]}" start wallet >/dev/null
      ;;
    1)
      log "SIGKILL the worker"
      docker kill -s KILL "$("${compose[@]}" ps -q worker)" >/dev/null
      sleep 3
      "${compose[@]}" start worker >/dev/null
      ;;
    2)
      log "restart Postgres"
      "${compose[@]}" restart postgres >/dev/null
      ;;
    3)
      log "cut the bank off for 20s"
      curl -fsS -X POST -d '{"enabled":false}' http://127.0.0.1:8474/proxies/bank >/dev/null
      sleep 20
      curl -fsS -X POST -d '{"enabled":true}' http://127.0.0.1:8474/proxies/bank >/dev/null
      ;;
  esac
  sleep $((15 + RANDOM % 20))
done

wait "$transfers" "$funding" || true
log "load done; heal everything and let the jobs drain"
curl -fsS -X POST -d '{"enabled":true}' http://127.0.0.1:8474/proxies/bank >/dev/null
"${compose[@]}" up -d --wait

# Drained: no withdrawal waits for the bank and no funding job is left.
# A job failed four times waits about ten minutes for its fifth attempt.
for _ in $(seq 1 180); do
  waiting=$(psql_wallet -c "SELECT (SELECT count(*) FROM withdrawals WHERE status IN ('pending', 'processing'))
    + (SELECT count(*) FROM river_job WHERE state IN ('available', 'running', 'retryable', 'scheduled')
       AND kind IN ('deposit.reported', 'withdrawal.requested', 'withdrawal.reported'))")
  [[ $waiting == 0 ]] && break
  sleep 5
done
log "waiting after drain: $waiting"

log "check the invariants"
"${compose[@]}" run --rm --no-deps worker verify --simulator http://banksim:8090 | tee "$out/verify.log"

{ grep -oE 'ack [0-9a-f-]{36}' "$out/transfers.log" || true; } | cut -d' ' -f2 | sort >"$out/acks.txt"
acked=$(wc -l <"$out/acks.txt" | tr -d ' ')
unique=$(sort -u "$out/acks.txt" | wc -l | tr -d ' ')
missing=$({
  echo "CREATE TEMP TABLE acks (id uuid); COPY acks FROM STDIN;"
  cat "$out/acks.txt"
  echo '\.'
  echo "SELECT count(*) FROM acks a WHERE NOT EXISTS (SELECT 1 FROM transfers t WHERE t.id = a.id AND t.status = 'completed');"
} | psql_wallet -q)
faults=$(grep -cE 'SIGKILL|restart|cut' "$out/actions.log")
log "acknowledged transfers: $acked, unique: $unique, missing: $missing, faults injected: $faults"

if [[ $acked == 0 || $acked != "$unique" || $missing != 0 ]]; then
  log "FAIL: an acknowledged transfer is missing or was acknowledged twice"
  exit 1
fi
log "PASS"
