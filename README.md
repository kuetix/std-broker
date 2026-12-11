# std-broker

An ActiveMQ-Classic-style message broker written as **WSL workflows** over a handful of tiny Go leaves.
Queues, topics, durable subscriptions, transactions, dead-lettering, redelivery, an admin REST API.
Storage is [std-kahadb](../kahadb) (embedded, crash-safe); no external server.

The workflows are embedded in the package, so an application needs no files on disk:

```go
import (
    broker  "github.com/kuetix/std-broker"
    modules "github.com/kuetix/std-broker/modules"
)

modules.Enable()                       // std-core, http, auth, kahadb, jsondb, fs, decision, reqlimit, ai
engine.RunWorkflow("production", &domain.Options{
    Workflow:        broker.StartupWorkflow,
    EmbedFS:         &broker.WorkflowsFS,
    EmbedFSRootPath: broker.WorkflowsFSPath,
    Args:            []string{"port=8161"},
    /* EngineName, ConfigName, ... */
})
modules.Shutdown()                     // checkpoints the journal
```

The startup workflow declares the REST, STOMP and AMQP listeners itself (`stompListen` / `amqpListen` args; `off`
disables one). The console ([kqm/frontend](../../kqm/frontend)) is mounted by the application; `kqm/cmd/api` is the
reference wiring (about 100 lines).

## What the application must provide

- **Environment:** `JWT_SECRET` (or `JWT_ALLOW_DEV_SECRET=1` for development), `KAHADB_DIR`, `JSONDB_PATH`.
- **`DECISION_RULESET_DIR`** pointing at a directory with `destination-acl.json` and `redelivery-policy.json`
  (std-decision reads rulesets from disk). This package ships the defaults in `decisions/`; policy stays
  yours to override.
- **User passwords:** `KQM_ADMIN_PASSWORD` and `KQM_APP_PASSWORD` seed the `admin` and `app` users on first
  start (at least 8 characters). They are read only when the user has to be created; an existing account is
  never changed. Unset outside development (`APP_ENV=development` or `KQM_ALLOW_DEV_PASSWORDS=1`) the broker
  refuses to start. In development it uses the `*-change-me` defaults from `bootstrap/users.wsl`, with a warning.

## Go leaves (namespace `kqm`)

`clock`, `ids`, `destination`, `json`, `list`, `value`, `env`, `scheduler`, `flow`, `rest`. Protocol listeners are the `gateway/listener` transitions of [std-gateway](../gateway), started by `startup.wsl`.
Each is a few lines; the rules live in `workflows/broker/**` (connection, producer, consumer, region,
tx, journal, maintenance, admin, ...). Regenerate `modules/di.go`, `meta.go` and `modules.json`
with `kue update` after changing a leaf.

## Known issues

`/api/admin/stats` reports a negative `admissionControl.activeRequests` and nonsense latencies (untraced).

## Architecture

It follows the [ActiveMQ Classic code overview](https://activemq.apache.org/components/classic/documentation/code-overview):

| ActiveMQ | here |
|---|---|
| Transport / `ConnectionInfo`, `KeepAliveInfo` | HTTP (`std-http`), `connection/open·keepalive·close` — JWT (`std-auth`) + session record in the store |
| `BrokerFilter` chain | `filters/authenticate`, `filters/authorize` (`std-decision` ruleset `decisions/destination-acl.json` (in this package)), `filters/admin` (+ TOTP via `std-authenticator`), admission control (`std-reqlimit`) |
| `Region` (queue / topic) | `region/route`, `fanout`, `deliver_one`, `dead_letter`, `reclaim`, `drain_sub` |
| Queue: competing consumers, prefetch, ack | `consumer/subscribe·receive·ack`, `region/ack_one·nack` |
| Topic: fan-out, wildcards `*` `>`, durable subs | `region/fanout`, `deliver_if_match`; durable id `dur-<user>-<name>` |
| `PersistenceAdapter` / KahaDB | **`std-kahadb`** (new): journal + checkpointed index, embedded. `store/put·get·del`: persistent → journalled, non-persistent → memory only. Users: `std-jsondb`. Audit log: `journal/append` → `std-fs` |
| Redelivery policy / DLQ | `decisions/redelivery-policy.json` → `ActiveMQ.DLQ` |
| Advisory messages | `advisory/publish` → `ActiveMQ.Advisory.*` topics (broker-write-only) |
| Transactions | `tx/begin·commit·rollback` |
| JMX / management | `admin/stats·destinations·browse·purge`, `admin/diagnose` (`std-ai`); admin = role check via `std-decision` |
| InactivityMonitor, recovery | `maintenance/sweep*` (scheduled every 5s); journal replay at startup is automatic (std-kahadb) |


Paths such as `workflows/broker/**` and `decisions/` are inside this package. The route table is
`workflows/solutions/broker/routes.wsl`. The API is pull-based: clients
`POST /api/destinations/{queues|topics}/{name}/subscriptions`, poll `GET /api/subscriptions/{id}/messages?max=N`
and settle with `POST …/acks` (`type`: `ack` | `nack` | `poison`). Protocol clients (STOMP, AMQP) are served by
[std-gateway](../gateway); the console by [kqm/frontend](../../kqm/frontend).

## Decision rulesets

`decisions/destination-acl.json` and `decisions/redelivery-policy.json` are the broker's default policy.
std-decision reads rulesets from disk: point `DECISION_RULESET_DIR` at this directory (kqm's `.env` and
Dockerfile do), or at your own copy to change the policy.

## Checks

```
make test         # Go leaves
make smoke        # black-box check of a RUNNING broker (queues, topics, wildcards, durable subs, tx, DLQ, ACL)
make durability   # starts its own broker, kill -9s it mid-flight, checks nothing acknowledged is lost
```
Both scripts need a broker binary built by an application (`BIN`, default `../../kqm/runtime/bin/kqm-api`) and
the development users (`APP_ENV=development` or `KQM_ALLOW_DEV_PASSWORDS=1`).

After changing a Go leaf: `kue update` in this directory regenerates `modules/di.go`, `meta.go`, `modules.json`.

## Honest limits

- **Wire protocols:** REST, STOMP 1.0-1.2 and AMQP 1.0 (std-gateway). **No OpenWire** and no JMS client library.
- No message **priority ordering**, JMS **selectors**, **network connectors**, scheduled/delayed delivery, or virtual destinations.
- Delivery is **at-least-once**; ordering is FIFO per queue, but a nack puts the message back at the head.
- **Single node.** The journal has one writer (flock); there is no replication or failover.
- Durability: a process crash loses nothing; a power loss can lose ~100 ms of writes unless `KAHADB_SYNC=always`.
- A topic message is only kept for subscriptions that existed when it was sent. Durable subscriptions keep collecting while their client is away; non-durable ones are dropped when the connection closes or expires.
- Every message costs one HTTP request plus a chain of nested workflows — correct and inspectable, not fast.
- **Dropped when Redis went away**: the admin TOTP gate (`std-authenticator` stores its secrets in Redis), and with them `std-push`, `std-social-oauth` and `std-cli`, none of which fit this broker. `std-mysql` is not used either. `std-auth` still links a Redis client transitively but never contacts it.
- **Verified**: `make smoke` (queues, topics, wildcards, durable subs, transactions, DLQ, ACL), `make durability` (kill -9 and graceful restart), the engine's own `go test -race` suite. **Not exercised end to end**: `admin/diagnose` success path (needs `AI_API_KEY`; the no-key 503 is tested).
- `std-jsondb` resolves `JSONDB_PATH` relative to the working directory; keep it relative.

## Engine quirks this codebase works around (engine v1.2.0)

Documented where they bite, in comments: session aliases and `let` names collide with
transition parameter names and route variables (`name`, `kind`); `$ctx["Parent"]` must not be set
by a nested call (it makes the callee run twice); object literals don't evaluate function calls or
`${…}` — bind with `let` first; a failed provider call aborts the request even with `continue on fail`.


## Engine quirks this package works around (engine v1.2.0)

Documented where they bite, in comments: session aliases and `let` names collide with transition parameter
names and route variables (`name`, `kind`); a string literal equal to an argument name is replaced by its value;
`$ctx["Parent"]` must not be set by a nested call (it makes the callee run twice); object literals don't evaluate
function calls or `${…}`, so bind with `let` first; a map parameter must be named `config`; `kqm/flow.Call`
reports a failed callee as `ok=false` instead of a step error; a failed provider call aborts the request even
with `continue on fail`.

## What is not in this package

The HTTP API: the route table, the 24 endpoint workflows and the startup solution belong to the application (see `kqm/workflows`), since that is what changes from one deployment to the next. Layer them over this package with `domain.UnionFS(&app.WorkflowsFS, &broker.WorkflowsFS)`.

## Persistent and durable

*Persistent* is a property of a message (it is journalled and survives a restart; a non-persistent message lives in memory only and is
lost on restart without an error). *Durable* is a property of a topic subscription (it keeps collecting messages while its client is away).
Queues are always durable. Each protocol has its own default for a message, so say it explicitly when it matters:

| protocol | persistent | durable subscription |
|---|---|---|
| REST | `persistent` (default **true**) | `{durable: true, subscriptionName}` when subscribing |
| STOMP | `persistent:true` header (default **false**, as in ActiveMQ) | `activemq.subscriptionName` header on SUBSCRIBE |
| AMQP 1.0 | the `durable` header (default **false**, per the spec) | source durability + link name; detach with close destroys it |
| STOMP over WebSocket | as STOMP | as STOMP |
| MQTT | QoS 1 and 2 persistent, QoS 0 not | clean-session off |
| `kqm send` | **persistent** by default; `--non-persistent` opts out | `kqm receive/tail --durable NAME` |

The console can publish with either mode, create a durable subscription on a topic and remove any subscription (Consumers page; the messages waiting in it go with it).
