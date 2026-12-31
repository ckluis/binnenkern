# Operate assigned tenants

The optional fleet desk is served by Go on its own host. It uses the existing tenant directory, engine pool and PostgreSQL databases. It never accepts a database URL from a browser. There is no shared-table mode. A tenant administrator cannot turn a tenant identity into an operator through the application API.

## Enable on a test fleet

Start with [the fleet instructions](TENANCY.md). Match the tenant keys below to the Tenant property in the deployment file. Keep the operator file outside the checkout, restrict its permissions and use separate randomly generated secrets for every operator. These placeholders are intentionally too short to start a server.

```json
{
  "Host":"desk.example.test",
  "Users":[
    {"Login":"casey","Role":"support","Secret":"<unique secret>","Tenants":["north","south"]},
    {"Login":"lee","Role":"operations","Secret":"<different secret>","Tenants":["north"]},
    {"Login":"report","Role":"aggregate","Secret":"<third secret>","Tenants":["north","south"]}
  ]
}
```

Each secret must be at least 24 characters. The two-tenant aggregate example intentionally withholds results. Reserve a distinct exact hostname and serve the loopback listener behind a trusted HTTPS reverse proxy. Preserve Host and Origin. Restrict the operator origin to authorized staff. The preview uses Basic authentication and a static directory loaded at startup. Use an identity-aware gateway for MFA and revocation, restart after changing assignments, and never reuse customer credentials. Use opaque tenant and case keys.

```sh
BINNENKERN_OPERATORS=/run/secrets/operators.json \
go run ./cmd/binnenkern -fleet /run/secrets/fleet.json -fleet-capacity 8 -fleet-sweep 1m -port 8182
```

| Identity | Allowed |
| --- | --- |
| Tenant administrator | Open /platform/access using a named administrator login. Authorize, inspect or revoke a grant and lift a tenant pause. |
| Support | View assigned operational summaries. Enter a grant number for a read-only card on one record. Ask a company for a look at its workspace. |
| Operations | Review base MRR and stage rollouts on assigned tenants. Pause automated writes for one assigned tenant. No customer record access. |
| Support or operations with `"Workspaces":true` | The same reports and visits for every workspace from the sign-up, also later ones. Operations can stop, start and retry one there. Rollouts and pausing are for `Tenants` only. |
| Aggregate | Receive combined live evaluation counts only for the complete assigned cohort of at least five tenants. |

The dashboard and GET /api/portfolio use the same limited reports. Plan, job counts, feedback volume and up to 100 recent retained live evaluations per tenant are operational signals. A missing report is marked unavailable. Aggregate statistics are suppressed if any member is missing. The minimum cohort size alone cannot prevent inference through repeated observations. Avoid overlapping reporting identities for the same analyst.

Reports visit assigned engines sequentially with a 15-second request budget. This can load parked engines and evict idle ones. Keep assignments small and avoid frequent polling. This is an on-demand view, not a persisted historical warehouse.

## See the health of every workspace

The desk shows for each workspace what goes wrong in it, with a sentence for everything that needs a look. It has counts, a size and a day. It never shows a text, a name, an email address or the words of an error.

| Signal | What it counts | When it needs a look |
| --- | --- | --- |
| Failed emails | Emails of the last seven days that were given up | From one |
| Automations | Runs of the last seven days that failed | From one |
| Automations that wait | Runs that wait between two steps. Those that should have gone on more than an hour ago, or did not start in that time, are late | From one that is late |
| Schedules | Schedules whose last run left something undone | From one |
| Mailboxes | Mailboxes that cannot be read | From one |
| Outside calendars | Calendars of others that cannot be read | From one |
| Online payments | Whether the payment provider gave no answer for more than an hour | At once |
| Exchange rates | Whether the daily rates do not arrive | At once |
| Between companies | Messages of one company to another that are on their way for more than an hour. Those that wait for an earlier one do not count | From one |
| Server errors | Answers with a code of 500 or more in the last 24 hours, since the server started | From five |
| Database | How often PostgreSQL could not do its work in those 24 hours, for example without room on the disk or without a free connection. A save that fails so gives a message and no server error, so it is counted apart | From one |
| Last use | The last day on which somebody signed in, used a session that is still open, or saved something. The key of a program counts only when it saves. Where sign-ins come from a gateway or an identity file, only saving counts | Never |
| Size | What the workspace takes in PostgreSQL, without its files | Never |
| Room | The records in memory as a part of `MaxResidentRows`. Above that limit a workspace does not open again. With several companies it is the fullest one, and for all but the first it is an estimate of PostgreSQL | From 90% |

The counts and the size of a workspace include those of all its companies. Lists can be long, so a stored report can use counts of up to five minutes ago.

**Workspaces from the sign-up.** Give an operator all of them with `Workspaces`, next to or instead of `Tenants`:

```json
{"Login":"lee","Role":"operations","Secret":"<secret>","Tenants":["north"],"Workspaces":true}
```

The desk reads what each workspace reported last and opens none of them for it. They report every half minute while people use them, and at each maintenance pass otherwise. Without `StoreEnv` the reports are in memory, so after a restart it takes one pass until all of them are back. A workspace without a fresh report says so, and since when. That is after five minutes, or after three times the length of a whole pass when there are many workspaces. `StaleSeconds` is only for the tenants of the fleet, so keep it well above `-fleet-sweep`.

The desk names a workspace by its address. Who made it, and why it could not be made, can hold personal details. For those use `binnenkern workspaces`.

**Stop, start and retry.** Operations stops a workspace, starts it again, or lets a failed one be made again. The desk asks to type the address of the workspace first. After a stop on the desk nobody gets in from the next request on. After one with the command, or from another server, that takes up to three seconds. Pages that were open, and the work that the workspace does by itself, end within about ten seconds. That holds for a maintenance pass that is at work in it too, except for an email that the mail server is just taking in: it gets up to two minutes to confirm it. Automations that wait stay where they are. After a start those that are due go on, each once. Everything in the workspace is kept. The desk lists the last 30 of these with the operator and the time. The list cannot be changed, and what the command does is in it as `command`.

`tests/desk.mjs` of the ERP sends every form of the desk in a real browser. It stops at a form that it does not know, so add new ones there.

## Reproduce a support case

1. Sign in to the north deployment as a named administrator and open /platform/access. Use the fictional Fieldwork resource contacts, record 201, operator casey and ticket case-25. Leave disclosure empty.
2. Sign in to the operator host as casey. Enter the grant number under north. The resulting card exposes field names, labels and predefined non-sensitive enum choices. Other values are masked and private fields are omitted.
3. Revoke the grant on the tenant page. The next read is refused. A new grant can explicitly allow one personal column such as con_name. Keep the phone and email hidden.
4. Inspect the tenant access history. It records successful grants, reads, revocations, pauses and resumes in PostgreSQL. The history view shows the latest 200 events and 100 grants. Rows remain in these tables until managed by the database operator. This log has no independent tamper-proof storage.

A grant binds the tenant database, operator login, catalog version, resource, record ID, record version and a 1–30 minute window. Do not recycle operator login names. The tenant administrator is the approving party. There is no additional internal countersignature. Revocation cannot remove information already viewed. Neither a grant nor a look at the workspace lets support act as somebody else.

Programmatic administrators can GET /api/operator or POST a JSON body to that path. Example bodies follow, one per request.

```jsonl
{"Op":"grant","Operator":"casey","Resource":"contacts","Record":201,"Minutes":10,"Ticket":"case-25"}
{"Op":"revoke","Grant":1}
{"Op":"resume"}
```

The fleet pause blocks commits by identities explicitly bound to Automation. Ordinary staff writes, workflow timers and delivery jobs continue. Lifting the pause leaves individual qualification and suspension decisions intact.

## Look at a workspace with permission

A grant shows one record. When that is not enough, support asks the company for a look at its pages. This needs `Support` in app.json, described in [the guide](GUIDE.md#support-looks-at-a-workspace).

1. Choose Look at the workspace on the desk. Give the case, the reason and how long it takes, from 15 minutes to 8 hours. The company sees your login name and the reason, so write nothing there that it may not read.
2. Every administrator of the company finds the question in the inbox. One of them approves, shortens or refuses it, and chooses whose pages you see. A request that nobody answers lapses after seven days. One person can have three requests waiting at a company, and ask ten times a day.
3. Press Open on the desk, and Enter the workspace now within a minute. The button works once. After an hour you press Open again, as long as the access lasts.
4. Every page has a bar that says you are only looking. Leave ends your session. End it on the desk ends the access as well.

The server refuses everything but reading: saves, exports, prints, files, live connections, calls and outside systems, also when a script asks. Names, addresses and what people wrote are masked unless the administrator ticks them, and private fields never appear. So are the names of customers and suppliers, who can be persons, and titles that people typed. In their place stands the number of the record, so go by that. Searching, filtering and sorting do not look at a masked value. Mail, chats, documents, files, meetings and the assistant stay closed.

An administrator can stop it at any moment, and pages that are open go away within a few seconds. What somebody already read cannot be taken back. The company keeps the list of pages and records that were opened, and of what support searched for there. PostgreSQL refuses to change or empty that list, though whoever manages the database itself can remove that protection.

## Exchange case updates

While the grant is valid, support can acknowledge a report, confirm reproduction, ask the customer to retry or request new evidence. A tenant administrator can report a blocker, intermittent behavior, a persistent issue or a resolution. The audit log supplies the conversation. Refresh to see replies. No free text or customer login is sent to the desk. Revocation ends the exchange. The tenant retains its audit trail.

## Share interaction history

A named administrator with Replay permission may enter the session key from Observe in the access form and check the sharing box, or supply Session in a grant request. Approval attaches up to 30 currently viewable session wireframes. A session can cover more than the record being inspected. The record is case context, not evidence that each event belongs to that record. A grant cannot combine a personal field disclosure and wireframes.

The tenant database holds references to existing observations. Future events are excluded. Each read checks grant, version, expiry and replay policy. Revocation drops references and deleting events cascades. Approval and viewing are audited. Previously delivered content cannot be recalled. Use opaque case identifiers and avoid screenshots.

See [portfolio operations](FOUNDRY.md) for the optional reporting store, rollout controls and status pages.

## Test isolation

The local tests create and drop disposable databases.

```sh
bash tests/fleet.sh
bash tests/evaluations.sh
```
