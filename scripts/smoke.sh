#!/usr/bin/env bash
# Black-box smoke test against a running broker (BASE, default :8161). Uses the
# development users (admin-change-me / app-change-me), so start that broker with
# APP_ENV=development or KQM_ALLOW_DEV_PASSWORDS=1. Exits non-zero on the first miss.
set -u
BASE=${BASE:-http://127.0.0.1:8161}
fail=0
j() { python3 -c "import sys,json;d=json.load(sys.stdin);print(eval(sys.argv[1]))" "$1"; }
req() { # method path token [json]
  local args=(-s -m 15 -X "$1" "$BASE$2" -H "Authorization: Bearer $3")
  [ -n "${4:-}" ] && args+=(-d "$4")
  curl "${args[@]}"
}
check() {
  [ $# = 3 ] || { echo "FAIL $1: malformed check ($# args)"; fail=1; return; }
  if [ "$2" = "$3" ]; then echo "ok   $1"; else echo "FAIL $1: got '$2' want '$3'"; fail=1; fi
}

login() { curl -s -m 10 -X POST "$BASE/api/connections" -d "{\"clientId\":\"smoke-$1\",\"username\":\"$1\",\"password\":\"$2\"}" | j "d['data']['token']"; }
U=$(login app app-change-me); ADM=$(login admin admin-change-me)
Q=smoke.$RANDOM

SUB=$(req POST /api/destinations/queues/$Q/subscriptions $U '{"prefetch":2,"ackTimeoutSec":30,"maxRedeliveries":1}' | j "d['data']['subscriptionId']")
for i in 1 2 3; do req POST /api/destinations/queues/$Q/messages $U "{\"body\":{\"n\":$i}}" >/dev/null; done

R=$(req GET "/api/subscriptions/$SUB/messages?max=10" $U)
check "prefetch caps dispatch at 2"     "$(echo "$R" | j "d['data']['count']")" 2
check "FIFO order"                      "$(echo "$R" | j "[m['body']['n'] for m in d['data']['messages']]")" "[1, 2]"
check "prefetch full -> nothing more"   "$(req GET "/api/subscriptions/$SUB/messages?max=10" $U | j "d['data']['count']")" 0

M1=$(echo "$R" | j "d['data']['messages'][0]['id']"); M2=$(echo "$R" | j "d['data']['messages'][1]['id']")
ACK=$(req POST /api/subscriptions/$SUB/acks $U "{\"messageIds\":[\"$M1\"],\"type\":\"ack\"}")
check "ack frees a slot" "$(echo "$ACK" | j "len(d['data']['acked'])")" 1
req POST /api/subscriptions/$SUB/acks $U "{\"messageIds\":[\"$M2\"],\"type\":\"nack\"}" >/dev/null
AGAIN=$(req GET "/api/subscriptions/$SUB/messages?max=1" $U)
check "nack redelivers" "$(echo "$AGAIN" | j "d['data']['messages'][0]['redelivered']")" True

check "non-admin refused on admin API"  "$(curl -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $U" $BASE/api/admin/stats)" 403
check "admin sees the queue"            "$(req GET /api/admin/destinations $ADM | j "any(x['name']=='$Q' for x in d['data']['destinations'])")" True
check "bad token -> 401"                "$(curl -s -o /dev/null -w '%{http_code}' -X POST $BASE/api/destinations/queues/$Q/messages -H 'Authorization: Bearer nope' -d '{}')" 401

req DELETE /api/admin/queues/$Q/messages $ADM >/dev/null

# ---- topics: exact + wildcard + durable fan-out
T=smk$RANDOM
SA=$(req POST /api/destinations/topics/$T.sport/subscriptions $U '{}' | j "d['data']['subscriptionId']")
SB=$(req POST "/api/destinations/topics/$T.*/subscriptions" $U '{"durable":true,"subscriptionName":"smk"}' | j "d['data']['subscriptionId']")
req POST /api/destinations/topics/$T.sport/messages $U '{"body":"s"}' >/dev/null
req POST /api/destinations/topics/$T.tech/messages  $U '{"body":"t"}' >/dev/null
check "exact topic sub gets only its topic" "$(req GET "/api/subscriptions/$SA/messages?max=10" $U | j "[m['body'] for m in d['data']['messages']]")" "['s']"
check "wildcard durable sub gets both"       "$(req GET "/api/subscriptions/$SB/messages?max=10" $U | j "sorted(m['body'] for m in d['data']['messages'])")" "['s', 't']"
req DELETE /api/subscriptions/$SB $U >/dev/null; req DELETE /api/subscriptions/$SA $U >/dev/null

# ---- a topic body is shared: one subscriber acking must not free it for the others
FT=smk.fan.$RANDOM
FA=$(req POST /api/destinations/topics/$FT/subscriptions $U '{}' | j "d['data']['subscriptionId']")
FB=$(req POST /api/destinations/topics/$FT/subscriptions $U '{}' | j "d['data']['subscriptionId']")
req POST /api/destinations/topics/$FT/messages $U '{"body":"shared"}' >/dev/null
FM=$(req GET "/api/subscriptions/$FA/messages?max=1" $U | j "d['data']['messages'][0]['id']")
req POST /api/subscriptions/$FA/acks $U "{\"messageIds\":[\"$FM\"]}" >/dev/null
check "ack by one subscriber keeps the body for the other" "$(req GET "/api/subscriptions/$FB/messages?max=1" $U | j "[m['body'] for m in d['data']['messages']]")" "['shared']"
req DELETE /api/subscriptions/$FA $U >/dev/null; req DELETE /api/subscriptions/$FB $U >/dev/null

# ---- admin message browser: pagination in delivery order, headers + body, read-only
PQ=smk.page.$RANDOM
for i in 1 2 3 4 5; do req POST /api/destinations/queues/$PQ/messages $U "{\"body\":{\"n\":$i},\"correlationId\":\"c$i\"}" >/dev/null; done
pgreq() { req GET "/api/admin/messages?kind=queue&name=$PQ&offset=$1&max=$2" $ADM; }
check "page 1 is the oldest two"        "$(pgreq 0 2 | j "[m['message']['body']['n'] for m in d['data']['messages']]")" "[1, 2]"
check "page 3 is the remainder"         "$(pgreq 4 2 | j "[m['message']['body']['n'] for m in d['data']['messages']]")" "[5]"
check "total is reported"               "$(pgreq 0 1 | j "d['data']['total']")" 5
check "headers are included"            "$(pgreq 0 1 | j "d['data']['messages'][0]['message']['correlationId']")" c1
check "browsing consumed nothing"       "$(req GET /api/admin/destinations $ADM | j "[x['pending'] for x in d['data']['destinations'] if x['name']=='$PQ'][0]")" 5
check "non-admin cannot browse"         "$(curl -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $U" "$BASE/api/admin/messages?kind=queue&name=$PQ")" 403
check "bad kind is refused"             "$(curl -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $ADM" "$BASE/api/admin/messages?kind=../x&name=a")" 400
req DELETE /api/admin/queues/$PQ/messages $ADM >/dev/null

# ---- transactions: invisible until commit, gone after rollback
TQ=smk.tx.$RANDOM
TS=$(req POST /api/destinations/queues/$TQ/subscriptions $U '{"prefetch":10}' | j "d['data']['subscriptionId']")
TX=$(req POST /api/transactions $U '{}' | j "d['data']['transactionId']")
req POST /api/destinations/queues/$TQ/messages $U "{\"body\":1,\"transactionId\":\"$TX\"}" >/dev/null
check "staged message invisible"  "$(req GET "/api/subscriptions/$TS/messages?max=5" $U | j "d['data']['count']")" 0
check "commit publishes it"       "$(req POST /api/transactions/$TX/commit $U '{}' >/dev/null; req GET "/api/subscriptions/$TS/messages?max=5" $U | j "d['data']['count']")" 1
TX2=$(req POST /api/transactions $U '{}' | j "d['data']['transactionId']")
req POST /api/destinations/queues/$TQ/messages $U "{\"body\":2,\"transactionId\":\"$TX2\"}" >/dev/null
req POST /api/transactions/$TX2/rollback $U '{}' >/dev/null
check "rolled back message never appears" "$(req GET "/api/subscriptions/$TS/messages?max=5" $U | j "d['data']['count']")" 0
check "replayed commit rejected"  "$(curl -s -o /dev/null -w '%{http_code}' -X POST $BASE/api/transactions/$TX/commit -H "Authorization: Bearer $U" -d '{}')" 404
req DELETE /api/admin/queues/$TQ/messages $ADM >/dev/null

# ---- poison -> dead-letter queue
PQ=smk.dlq.$RANDOM
PS=$(req POST /api/destinations/queues/$PQ/subscriptions $U '{"prefetch":5}' | j "d['data']['subscriptionId']")
req POST /api/destinations/queues/$PQ/messages $U '{"body":"bad"}' >/dev/null
PM=$(req GET "/api/subscriptions/$PS/messages?max=1" $U | j "d['data']['messages'][0]['id']")
DLQ0=$(req GET /api/admin/destinations $ADM | j "next((x['pending'] for x in d['data']['destinations'] if x['name']=='ActiveMQ.DLQ'),0)")
req POST /api/subscriptions/$PS/acks $U "{\"messageIds\":[\"$PM\"],\"type\":\"poison\"}" >/dev/null
check "poison message lands in the DLQ" "$(req GET /api/admin/destinations $ADM | j "next(x['pending'] for x in d['data']['destinations'] if x['name']=='ActiveMQ.DLQ')")" "$((DLQ0+1))"
[ $fail = 0 ] && echo "ALL OK" || { echo "FAILED"; exit 1; }
