#!/usr/bin/env bash
# Hard-kills the broker (kill -9) with messages pending and in flight, restarts
# it and checks that nothing acknowledged was lost. It starts its own broker on
# :8162 in a throwaway directory. BIN is the broker binary (default: the one
# `make build` leaves in kqm/runtime/bin).
set -u
HERE=$(cd "$(dirname "$0")" && pwd)
BIN=${BIN:-$HERE/../../../kqm/runtime/bin/kqm-api}; PORT=8162
[ -x "$BIN" ] || { echo "no broker binary at $BIN (run make build in kqm, or set BIN)"; exit 2; }
WORK=$(mktemp -d); cd "$WORK"   # std-jsondb needs a path relative to the cwd
export KAHADB_DIR=$WORK/kahadb JSONDB_PATH=./users JWT_SECRET=${JWT_SECRET:-durability-test-secret} JWT_ALLOW_DEV_SECRET=1
export DECISION_RULESET_DIR=$HERE/../decisions KQM_ALLOW_DEV_PASSWORDS=1   # dev users: admin-change-me / app-change-me
BASE=http://127.0.0.1:$PORT; fail=0
j() { python3 -c "import sys,json;d=json.load(sys.stdin);print(eval(sys.argv[1]))" "$1"; }
req() { local a=(-s -m 15 -X "$1" "$BASE$2" -H "Authorization: Bearer $3"); [ -n "${4:-}" ] && a+=(-d "$4"); curl "${a[@]}"; }
check() { [ $# = 3 ] || { echo "FAIL malformed"; fail=1; return; }; [ "$2" = "$3" ] && echo "ok   $1" || { echo "FAIL $1: got '$2' want '$3'"; fail=1; }; }
start() { $BIN --port $PORT --stomp "" --amqp "" >/dev/null 2>&1 & PID=$!; for _ in $(seq 40); do curl -s -m1 $BASE/health >/dev/null && return; sleep .25; done; echo "broker did not start"; exit 1; }
trap 'kill -9 $PID 2>/dev/null; cd /; rm -rf $WORK' EXIT

start
U=$(curl -s -X POST $BASE/api/connections -d '{"clientId":"d","username":"app","password":"app-change-me"}' | j "d['data']['token']")
SUB=$(req POST /api/destinations/queues/dur.q/subscriptions $U '{"prefetch":1,"ackTimeoutSec":2}' | j "d['data']['subscriptionId']")
DS=$(req POST /api/destinations/topics/dur.t/subscriptions $U '{"durable":true,"subscriptionName":"keep"}' | j "d['data']['subscriptionId']")
for i in 1 2 3; do req POST /api/destinations/queues/dur.q/messages $U "{\"body\":{\"n\":$i}}" >/dev/null; done
req POST /api/destinations/queues/dur.q/messages $U '{"body":"vol","persistent":false}' >/dev/null
req POST /api/destinations/topics/dur.t/messages $U '{"body":"t1"}' >/dev/null
req GET "/api/subscriptions/$SUB/messages?max=1" $U >/dev/null          # n=1 now in flight

kill -9 $PID; wait $PID 2>/dev/null; start                                # crash + restart
sleep 4                                                                  # ack timeout + sweeper

R=$(req GET "/api/subscriptions/$SUB/messages?max=1" $U)          # same token, same subscription, no re-login
check "session + subscription survive; in-flight message redelivered" "$(echo "$R" | j "[(m['body']['n'], m['redelivered']) for m in d['data']['messages']]")" "[(1, True)]"
req POST /api/subscriptions/$SUB/acks $U "{\"messageIds\":[\"$(echo "$R" | j "d['data']['messages'][0]['id']")\"],\"type\":\"ack\"}" >/dev/null
ALL=$(req POST /api/destinations/queues/dur.q/subscriptions $U '{"prefetch":10}' | j "d['data']['subscriptionId']")
GOT=$(req GET "/api/subscriptions/$ALL/messages?max=10" $U | j "sorted(str(m['body']['n']) for m in d['data']['messages'] if isinstance(m['body'],dict))")
check "the other persistent messages survived" "$GOT" "['2', '3']"
check "non-persistent message is gone, without an error" "$(req GET "/api/subscriptions/$ALL/messages?max=10" $U | j "d['success']")" True
check "durable topic subscriber kept its message" "$(req GET "/api/subscriptions/$DS/messages?max=5" $U | j "[m['body'] for m in d['data']['messages']]")" "['t1']"

kill -TERM $PID; wait $PID 2>/dev/null
check "graceful stop wrote a checkpoint" "$(test -s $KAHADB_DIR/index.ckpt && echo yes || echo no)" yes
start
check "restart from checkpoint serves requests" "$(curl -s $BASE/health | j "d['data']['status']")" up
[ $fail = 0 ] && echo "DURABLE" || { echo "FAILED"; exit 1; }
