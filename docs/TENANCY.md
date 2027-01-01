# Serving small B2B customers

A tenant is a customer organization. A database is a logical PostgreSQL database. It can live on the same PostgreSQL server as many other databases. A request slot is a loaded Go engine with its own working set, connection pools and workers. Billing plans and tenant access remain separate decisions.

| Choose | Good fit | Cost or limit |
| --- | --- | --- |
| Bounded fleet | Intermittent use across many small organizations | Cold loads, eviction and periodic maintenance |
| Always-warm fleet | Frequent use, prompt timers and webhook delivery | Each configured organization keeps its engine and workers |
| Dedicated deployment | A large working set, contractual isolation or latency guarantees | Separate operational capacity and rollout |

Start small with a shared cluster. Group tenants by region, workload and maintenance commitments. Use separate databases, restricted credentials, identities and keys. Assign one exact hostname per tenant at a trusted proxy. A host selects a deployment. The deployment must still authenticate the caller. Verify database privileges independently. A shared process and cluster share failure and resource domains.

## Bounded fleet

Use [the host configuration](GUIDE.md#host-and-identity-configuration). Initialize each database under its matching tenant key first. Set a positive MaxResidentRows for every host. Example for a machine sized for eight hot workspaces and one maintenance engine

```sh
go run ./cmd/binnenkern -fleet /run/secrets/fleet.json -fleet-capacity 8 -fleet-sweep 1m -port 8182
```

Without the capacity flag, all hosts warm independently at startup. With it, the first request loads one engine. Concurrent first requests to the same host share that load. An idle engine can be replaced in least-recently-used order. A running request holds its slot through response completion. Unknown hosts receive 404. A failed load has a five-second cooldown. If every slot is in use, a cold request receives 503 with Retry-After. Never blindly retry an ambiguous write. Use version checks and [idempotency](GUIDE.md#operating-the-postgresql-runtime).

The separate maintenance pass visits parked and recently opened tenants sequentially. It starts after the configured delay and waits that delay again after finishing. For a tenant and then each of its companies, one after the other, it checks due jobs, privacy schedules, expired diagnostics when observation is enabled and at most one due delivery per configured destination. It also does what they would do by themselves: schedules, automations and those that waited, calls to other services, reports by email, campaigns and emails that are due. After 20 seconds it starts nothing new, except one turn of each kind of work in the company that it is in, and the next pass goes on with the rest. A step that is under way ends first. With a mail server that does not answer, that can take two minutes. It works with others as well: it reads mailboxes and outside calendars, asks after online payments, charges saved cards that are due, reads the daily rates and lets companies hear from each other, two of them at a time. Everything goes at the pace of an open tenant, and each email, payment or order is taken in once, also when several servers do this. One company waits at most 20 seconds for the servers of others, all of them side by side. The central bank gets 20 seconds more, and a mailbox that was too slow gets a minute at its next turn. Payments and refunds that the time was too short for stay due, and get up to 90 seconds at their next turn for as long as the provider keeps answering. When refunds or the list of news took all the time, the next turn begins with the others, so that refunds, news, payments and saved cards each get a turn. With a provider that is slow to everybody, such turns follow each other, so a pass over many workspaces takes longer. What fails rests for two minutes, then for longer each time, up to an hour, and ten minutes for payments. When two workspaces got no answer from the same server, such as that of Stripe or of Google, the others wait only a second for its first answer, or nine to renew a sign-in, until it answers or ten minutes are over. About once a minute one of them, each in its turn, still gets its whole time, so that a provider that is only slow is reached too. A pass over 100 workspaces waited under three minutes in all for a silent payment provider in our measurement. These rests are in memory, so after a restart everything gets a turn. Once an hour it deletes the recordings of calls whose time is over. Established warm engines run their usual workers. Maintenance uses the same database decisions and delivery leases. A receiver still needs to deduplicate by ticket. Expired frames are filtered on read even before pruning. Monitor failed passes and actual physical deletion lag.

**Budget for the entire sweep.** A minute between passes plus 30 seconds of work means approximately 90 seconds between visits under steady load. Slow databases, integrations and failing hosts delay the rest. Startup, restarts and sustained overload can lengthen this further. Use warm deployments for strict deadlines. Keep observation enabled when retained observations need pruning.

## Workspaces that people make themselves

With `-signup` a [workspace that somebody made](GUIDE.md#let-companies-sign-up) joins the pool within a few seconds, without a new start. Each one is a database that every sweep visits, so set `Most` to what the sweep and your backups can carry. `binnenkern workspaces` lists them. Run one server with the same sign-up file: a second one would keep workspaces open that the first one also serves.

## Size by activity

- Measure peak distinct organizations with overlapping requests. Include polling, bots and dashboards. A single busy organization can still consume CPU. Rate-limit at the proxy before a cold request allocates a slot.
- The main pool permits four connections per engine, or twelve when a list is too long to stay in memory, and Observe permits one more. At capacity eight, nine engines including maintenance can have up to 45 such pool connections. Reserve additional headroom for setup, database administration, other replicas and migrations. Limits apply per process. Count rows and measure actual memory with representative records, tasks and history.
- Budget storage, backups, upgrades and restore drills per logical database. Each sweep still visits the directory. This mode saves resident compute. It does not remove per-database costs or make a million idle organizations free.
- Track 503s, time spent opening tenants, pass duration, queue age and paid revenue per active organization. If switching dominates, enlarge the pool, split the fleet or move hot tenants. To promote one, drain traffic and workers, remove its host from the old deployment and restart with the same database, tenant key, identity and key material. Verify a scoped read and the delivery queue before switching traffic. Keep one authoritative writer deployment during cutover.

## Reproduce a measurement

On a local PostgreSQL test cluster with permission to create disposable databases, run

```sh
bash tests/fleet.sh
bash tests/fleet.sh --measure
```

Local sample on 2026-12-21 with Go 1.26.1 and PostgreSQL 16.13, in-process handlers and two tiny Fieldwork databases sharing one slot. Twenty alternating reads included eviction and loading. Twenty immediate repeats reused the engine.

| GET deal 100 | p50 | p95 |
| --- | ---: | ---: |
| Cold | 29.19 ms | 37.45 ms |
| Warm | 0.43 ms | 0.55 ms |

The timing run excludes race instrumentation, a public network and a reverse proxy. It measures a small working set. Measure your own concurrency, database size and cold ratio before pricing. No universal tenant density or cost per seat follows from this sample.

## Why separate databases for now?

Shared tables could reduce provisioning and migration costs further. They require tenant-aware keys, references, uniqueness, policies, catalog versioning, workflow claims, audit and analytics queries, backup, erasure and restore. A missed filter on any one path could expose a customer. Schema isolation also needs a replacement for the shared kern namespace and a verified connection boundary. Neither layout is supported today. Revisit once measured per-database costs dominate compute and the complete isolation suite can run against a second storage layout.
