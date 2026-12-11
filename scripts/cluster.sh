#!/usr/bin/env bash
# Three kqm processes as a replicated cluster on localhost. Kills the leader twice (kill -9) and checks that a
# new leader appears, that nothing acknowledged is lost, and that user accounts (including a password changed
# after the cluster started) are the same on every node. BIN is the broker binary (default: kqm/runtime/bin).
set -u
HERE=$(cd "$(dirname "$0")" && pwd)
BIN=${BIN:-$HERE/../../../kqm/runtime/bin/kqm-api}
[ -x "$BIN" ] || { echo "no broker binary at $BIN (run make build in kqm, or set BIN)"; exit 2; }
WORK=$(mktemp -d); fail=0
REST=(18201 18202 18203); RAFT=(17001 17002 17003)
PEERS="n1=127.0.0.1:${RAFT[0]},n2=127.0.0.1:${RAFT[1]},n3=127.0.0.1:${RAFT[2]}"
export APP_ENV=development JWT_SECRET=cluster-test-secret-0123456789 KQM_ADMIN_PASSWORD=adminpass-1 KQM_APP_PASSWORD=apppass-123
export DECISION_RULESET_DIR=$HERE/../decisions
j() { python3 -c "import sys,json;d=json.load(sys.stdin);print(eval(sys.argv[1]))" "$1" 2>/dev/null; }
check() { [ "$2" = "$3" ] && echo "ok   $1" || { echo "FAIL $1: got '$2' want '$3'"; fail=1; }; }
PIDS=(0 0 0)
start() { # index
  local i=$1; mkdir -p "$WORK/n$i"
  ( cd "$WORK/n$i" && exec "$BIN" --port "${REST[$i]}" --stomp "" --amqp "" --ws "" --mqtt "" \
      --cluster-id "n$((i+1))" --peers "$PEERS" --raft-bind "127.0.0.1:${RAFT[$i]}" >"$WORK/n$i.log" 2>&1 ) &
  PIDS[$i]=$!
}
trap 'for p in "${PIDS[@]}"; do kill -9 $p 2>/dev/null; done; rm -rf "$WORK"' EXIT
code() { curl -s -m 2 -o /dev/null -w '%{http_code}' "http://127.0.0.1:${REST[$1]}/health"; }
# prints the index of the one node answering 200, waiting up to 40 s; $@ = indexes to ignore
leader() {
  for _ in $(seq 160); do
    for i in 0 1 2; do
      case " $* " in *" $i "*) continue;; esac
      [ "$(code $i)" = 200 ] && { echo $i; return; }
    done; sleep .25
  done; echo -1
}
req() { local a=(-s -m 15 -X "$2" "http://127.0.0.1:${REST[$1]}$3" -H "Authorization: Bearer $4"); [ -n "${5:-}" ] && a+=(-d "$5"); curl "${a[@]}"; }
login() { curl -s -m 10 -X POST "http://127.0.0.1:${REST[$1]}/api/connections" -d "{\"clientId\":\"c\",\"username\":\"$2\",\"password\":\"$3\"}" | j "d['data']['token']"; }

for i in 0 1 2; do start $i; done
L=$(leader); check "a leader is elected" "$([ "$L" -ge 0 ] && echo yes)" yes
others=0; for i in 0 1 2; do [ $i != "$L" ] && [ "$(code $i)" = 503 ] && others=$((others+1)); done
check "the other two nodes answer 503 (standby)" "$others" 2

T=$(login "$L" admin adminpass-1); check "login with the seeded admin password" "$([ -n "$T" ] && echo yes)" yes
r=$(req "$L" PUT /api/users/admin/password "$T" '{"newPassword":"changed-pass-9","currentPassword":"adminpass-1"}' | j "d['data']['updated']")
check "password changed through the leader" "$r" True
T=$(login "$L" admin changed-pass-9)
for n in 1 2 3 4 5; do req "$L" POST /api/destinations/queues/cl.q/messages "$T" "{\"body\":{\"n\":$n},\"persistent\":true}" >/dev/null; done
check "5 persistent messages queued" "$(req "$L" GET '/api/admin/queues/cl.q/messages?max=50' "$T" | j "d['data']['count']")" 5

kill -9 "${PIDS[$L]}"; wait "${PIDS[$L]}" 2>/dev/null
L2=$(leader "$L"); check "a new leader after kill -9 of the first" "$([ "$L2" -ge 0 ] && [ "$L2" != "$L" ] && echo yes)" yes
check "the old password no longer works" "$(login "$L2" admin adminpass-1)" ""
T2=$(login "$L2" admin changed-pass-9); check "the changed password works on the new leader" "$([ -n "$T2" ] && echo yes)" yes
check "all 5 acknowledged messages survived" "$(req "$L2" GET '/api/admin/queues/cl.q/messages?max=50' "$T2" | j "d['data']['count']")" 5
for n in 6 7 8; do req "$L2" POST /api/destinations/queues/cl.q/messages "$T2" "{\"body\":{\"n\":$n},\"persistent\":true}" >/dev/null; done

start "$L"   # the first leader comes back and must catch up as a follower
for _ in $(seq 60); do [ "$(code "$L")" = 503 ] && break; sleep .5; done
check "the restarted node rejoins as a follower" "$(code "$L")" 503
sleep 3
kill -9 "${PIDS[$L2]}"; wait "${PIDS[$L2]}" 2>/dev/null
L3=$(leader "$L2"); check "a third leader after the second kill" "$([ "$L3" -ge 0 ] && echo yes)" yes
T3=$(login "$L3" admin changed-pass-9)
check "all 8 messages are on the third leader" "$(req "$L3" GET '/api/admin/queues/cl.q/messages?max=50' "$T3" | j "d['data']['count']")" 8
[ $fail = 0 ] && echo "CLUSTER OK" || { echo "CLUSTER FAILED (logs in $WORK)"; trap - EXIT; }
exit $fail
