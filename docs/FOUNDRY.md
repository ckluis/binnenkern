# Running a portfolio

One Go server can serve multiple products, each with many customer databases. The optional reporting database lets a desk read signals without occupying customer request slots. One tenant owns its records, decisions, audit trail and recordings. A fleet operator has a separate identity and assignments.

## Try the release

Use a disposable local PostgreSQL cluster with permission to create and drop test databases. The test provisions Fieldwork, Relay and the reporting store, initializes the two products, observes a subscription, and runs a two-product change through a one-slot pool. No external provider accounts are used.

```bash
bash tests/starter.sh
bash tests/foundry.sh
bash tests/observe.sh
```

## Add a resource

In a fresh working directory within the repository, use the built CLI or the following commands from the repository root. Use a fresh output path.

```bash
go run ./cmd/binnenkern new lending
go run ./cmd/binnenkern resource project_prj -app lending > lending/projects.json
go run ./cmd/binnenkern package -app lending -snapshot lending/projects.json
```

This produces an additive package for a project table with prj_id, prj_version and prj_name. Edit the package to refine the route, descriptions, relationships and privacy rules. Run package again to validate. Generation checks the candidate against the current model and examples. Installation requires a database and its expected active version. Review the resulting role access, examples and data classifications before admitting real records. The generator does not infer consent or business policy.

## Manage a fleet

Use the [deployment directory](TENANCY.md) and protected identity files. Provision a separate empty database and restricted database role per customer. The deployment keys are hostnames. Here is one test entry. Paths are relative to the process working directory. Bootstrap is an explicit initialization input. The sample seed contains fictional records. Supply your own initial state for a real application.

```json
{
 "north.example.test":{
   "Tenant":"north","Dir":"apps/fieldwork","DatabaseEnv":"NORTH_DATABASE_URL",
   "IdentityFile":"/run/secrets/north.json","MaxResidentRows":1000,
   "Bootstrap":"apps/fieldwork/seed.json"
 }
}
```

```bash
go run ./cmd/binnenkern fleet plan /run/secrets/fleet.json
```

Review the targets, operations and catalog bases. Treat the receipt as sensitive because it fingerprints configuration inputs. It detects drift. OS and database permissions authorize the deployer. Keep inputs immutable for the duration of the deployment.

```bash
go run ./cmd/binnenkern fleet apply /run/secrets/fleet.json "$RECEIPT"
```

Append identical host arguments to both commands to deploy a subset. Each target is rechecked before work. Existing installations are verified, or use Snapshot pointing to a compatible exported JSON catalog for versioned publication. Physical changes require the separate migration or package path. A failed batch can have committed earlier targets. Review the output, inspect the failed target and re-plan. Remove Bootstrap after provisioning. Restart for directory changes. Provisioning infrastructure, backups, decommissioning and credential rotation stay with the deployer.

## Serve reports

Follow [operator setup](OPERATOR.md). Add StoreEnv with the name of an environment variable containing the reporting database URL and optionally StaleSeconds (default 300, range 60–86400). Use a dedicated database and credentials with permission to create bk_hub. Keep the operator file and all secrets outside source control. The store uses a trusted server connection. Only deploy it across products inside the same administrative boundary.

```bash
export BINNENKERN_OPERATORS=/run/secrets/operators.json
go run ./cmd/binnenkern fleet sync /run/secrets/fleet.json
go run ./cmd/binnenkern -fleet /run/secrets/fleet.json -fleet-capacity 8 -fleet-sweep 1m -port 8182
```

Warm engines report every 30 seconds. The maintenance cycle visits parked tenants. Set the freshness limit above a complete sweep plus scheduling delay. The desk reads the store for GET / and GET /api/portfolio. If the store is disabled, those reads use customer engines directly. Store failure does not trigger an automatic fan-out.

| Measure | Interpretation |
| --- | --- |
| Current | Only fresh assigned tenants. Issues include failures, overdue or dead deliveries, missed evaluations, expired offers and pauses. |
| Base MRR | Observed unexpired offer prices in USD cents. No cash, tax, metered usage, currency conversion or provider reconciliation. |
| Movements | Latest 30 observed changes. A first positive price counts as activation. Multiple changes between samples can be missed. |
| Seven days | Last sample per reporting customer per UTC day. The last 100 retained outcomes can overlap across days. Never sum those windows as unique events. |

Use opaque permanent tenant keys. Do not reuse a key when offboarding. Define your own retention and deletion policy for the reporting database and backups. The seven-day display is not a storage expiry. Removing an assignment removes dashboard access, leaving historical rows in storage.

## Change availability

Define Rollouts in the product catalog. For example, Fieldwork uses the following entry.

```json
{"calls":{"Target":"action:log_call","Percent":100}}
```

An operations user opens Controls on a tenant or posts a JSON array to /rollout on the operator origin with a matching Origin. Copy target, catalog and generation from the current report. Use a maximum of 50 distinct assigned tenants per batch.

```json
[{"Tenant":"north","Key":"calls","Target":"action:log_call","Percent":10,"Generation":0,"Catalog":1}]
```

Each product, tenant and key has a fixed bucket. Coverage applies per tenant, never per user. Repeat the percentage across the intended cohort. Use zero for off or 100 for on. A rollout only narrows existing access. Templates can use {{if enabled "calls"}} around a control. The server enforces the decision independently. Results are applied, stale or unconfirmed. On a timeout confirm current state before retrying. The next sample reflects the new decision.

## Publish delivery status

Optional PublicStatus belongs in the operator file. Map each public slug to a fixed list of at least five distinct configured tenants. For example, use {"delivery":["north","south","east","west","central"]}. Allow anonymous GET only for /status/delivery at the gateway. This shows a coarse job and delivery summary. A missing or stale report yields unavailable. It measures background delivery, not HTTP uptime. Each page caches for ten seconds and has a shared budget of 120 requests per minute per process. Add gateway controls for internet traffic.
