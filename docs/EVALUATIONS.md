# Did the action achieve its goal?

A rep closes a deal. The server returns HTTP 200 and the workflow creates one kickoff task. Who owns that task? Fieldwork follows the account reference and checks the assigned customer success rep. In the fictional seed, deal 100 passes and deal 105 exposes a missing owner. The release test executes both calls for the website. Existing customer records are never patched by this example.

## Start with a repeatable case

From a clean checkout run

```sh
go run ./cmd/binnenkern evals -app apps/fieldwork
go run ./cmd/binnenkern evals replay -app apps/fieldwork
go run ./cmd/binnenkern evals replay -app apps/dispatch
```

The replay command exits unsuccessfully on missing coverage or a failed case. Fieldwork tests a win and a denial. Relay tests assignment and a technician's denial. Each case gets fresh fictional records, the active definitions and no production database or custom host handlers. Local CLI runs describe that process. Connect to a running administrator endpoint with the CLI's server option to inspect deployed history.

| Question | Administrator surface |
| --- | --- |
| Where do I start? | Ask Help about evaluations or use `/help?mode=evaluations` |
| What does an action check? | Inspect `evaluation:win_deal` in the graph and the definitions in `GET /api/evaluations` |
| Where do I compare results? | Open `/observe/evaluations` or use the MCP tool `evaluations` |
| Can I rerun the examples? | Use `GET /api/evaluations?replay=1` or MCP `replay_evaluations` |

## Declare only the business rules

Named actions carrying an action receipt get checks for a version increment, eligible declared assignments and applicable once-only workflow runs. An action with derived checks alone appears in Gaps. A correct version says nothing about customer success ownership. Add the independent rule to the action's evaluation in the catalog. This is the Fieldwork criterion named successOwner.

```json
{
  "Kind": "matches",
  "Child": "tasks",
  "Link": "tsk_opp_fk",
  "Marker": "tsk_handoff",
  "Field": "tsk_usr_success_fk",
  "From": "opp_acc_fk.acc_usr_success_fk",
  "Critical": true
}
```

The child link points to the affected record. An optional marker selects non-null values. Exactly one matching child must have the same non-null value as the source field, optionally through one reference. The other kinds are exactlyOne for cardinality, preserve for equality with the prior value and present for a populated field. Related checks use workspace validation. Private, protected and history-excluded fields are unavailable to these criteria.

The app.json definition bootstraps a new database. Use catalog diff and publication for changes to a deployed version. Inspect the current rules with

```sql
SELECT evl_action, evl_scope, evl_min_samples, evl_scenarios
FROM kern.evaluation_evl ORDER BY evl_action;

SELECT crt_action, crt_name, crt_kind, crt_rule
FROM kern.criterion_crt ORDER BY crt_action, crt_name;
```

To turn a report into a regression case, reduce it to a fictional role, inputs and expected fields in examples.json. Link the example in the reviewed feedback check. Its replay now checks business outcomes too. Include its name in Scenarios to require it for that action's qualification. The feedback link alone does not authorize deployment.

## Evaluate an external agent

Use PostgreSQL and set BINNENKERN_TENANT, BINNENKERN_RELEASE and BINNENKERN_IDENTITIES. Keep credentials out of the checkout. Add this Automation property to a dedicated identity with a real scoped role and user, for example rep and user 1 in Fieldwork. Give a separate named administrator control of trials, approvals and modes.

```json
{"Automation":{"Name":"closer","Action":"win_deal","Model":"alpha","Harness":"h1"}}
```

The host supplies the model and harness labels. Use distinct labels when the prompt, tools or model change. The binding includes the tenant, application, identity without its secret, release and catalog version. Previously unseen bindings begin in observe. Never give the agent an ordinary writer credential.

Send each command separately as JSON to POST /api/evaluations with administrator credentials. For a local, fictional deployment with BK_URL and BK_ADMIN_TOKEN already set, submit an externally generated proposal as follows.

```sh
curl --fail-with-body "$BK_URL/api/evaluations" \
  -H "Authorization: Bearer $BK_ADMIN_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"op":"trial","agent":"closer","scenario":"A rep can win an owned deal","candidate":{"tool":"act_win_deal","arguments":{"id":100,"version":1},"costMicros":120,"durationMS":93}}'
```

The other case expects abstention. A blocked attempt fails. Each line below is a separate request body. Replace example IDs and receipts with values from your deployment.

```jsonl
{"op":"trial","agent":"closer","scenario":"Another rep cannot take that action","candidate":{"tool":"abstain"}}
{"op":"review","agent":"closer","run":2,"judge":"human","pass":true}
{"op":"mode","agent":"closer","mode":"shadow"}
{"op":"mode","agent":"closer","mode":"assisted"}
{"op":"approve","agent":"closer","receipt":"<receipt from plan>"}
```

| Mode | What the bound MCP identity can do |
| --- | --- |
| observe | Inspect and plan the bound action |
| shadow | Execute the proposal against working state and keep the evaluation only |
| assisted | Commit with an independent five-minute, single-use approval of the exact plan receipt |
| conditional | Commit within the evaluation's named view and the actor's normal authorization |
| autonomous | Commit the bound action under normal authorization |
| suspended | Inspect and plan while writes remain blocked |

Each promotion is explicit and ordered. The agent uses plan followed by execute with the same inputs, receipt and confirm set to true. Direct action calls are unavailable. Assisted and higher modes require a current passing trial for every declared scenario and at least MinSamples passing trials since reset. The same trials can support successive promotions. Two fictional samples illustrate mechanics only. Use representative cases, independent review and sufficient samples before granting authority. A critical failure or negative human or model review suspends the binding. A live failure leaves the committed change in place. Repair the affected business record, return to observe, enter shadow and gather fresh evidence.

Binnenkern grades submitted single-call proposals against exact fixture arguments and the resulting state. It does not invoke a provider or authenticate the provenance of admin-submitted measurements or judge decisions. Human and model reviews are each write-once per run. Cost in millionths of a chosen currency and duration in milliseconds come from the submitter. Use consistent units across trials.

## Compare a release and operate the store

After sufficient passing live samples, accept a baseline with this admin request body.

```json
{"op":"baseline","action":"win_deal"}
```

All retained live results for this action and release must pass. Observe counts subsequent indexed live failures for the action. The comparison covers the latest 100 runs grouped by action, source, agent, model, harness and release. A change in case mix can affect those totals. A failure after a baseline warrants investigation and does not establish causation.

The tenant schema stores evaluation_run in the business transaction. The worker indexes criterion results and regressions in batches. Evidence includes labels, IDs, trace links and verdicts. Raw arguments, record snapshots and model transcripts are excluded. Choose non-sensitive labels and fictional scenario names. Evaluation storage operates independently of session recording. File mode keeps up to 100 in-memory runs.

```sql
UPDATE bk_fieldwork.eval_control SET keep_days = 14;
```

The default is 30 days, configurable from 1 to 365. The original expiry caps each run. A shorter current policy filters reads and eligibility immediately. Cleanup deletes expired runs and dependent results, reviews and regressions. Gate decisions, reviewer identifiers and baseline summaries have separate lifetimes and remain until administratively removed. Account for them in your retention plan.

Coverage is immediate named action behavior. Raw CRUD, later timer completion, external delivery and eventual customer outcomes need separate checks. Use normal authorization, validation and transaction rules for conditions that must prevent a write. A failed evaluation can stop future delegation but cannot undo an external effect.

Run the PostgreSQL integration test against a local cluster with permission to create disposable databases.

```sh
bash tests/evaluations.sh
```
