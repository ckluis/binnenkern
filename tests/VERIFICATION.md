# Verification map

| Test | What it exercises |
| --- | --- |
| TestRegionalContext | Viewer language, Dutch Help, business calendar, dates, exchange-rate precision and units |
| TestPairedCurrency | Variable-currency grouping and minor units in memory and PostgreSQL |
| TestFleetDatabases | Operator assignment, masked support, revocation, one-field grants, cohort suppression and tenant-local pauses |
| TestOutcomeContracts | Seed replays in both apps, explicit abstention, graph visibility and a missing customer success owner |
| TestEvalPostgres | Durable trials, receipts, scopes, expired evidence, baseline regression, suspension, restart and release changes |
| TestGuideCLI | A real CLI process against a token-authenticated HTTP server, including clarification, inspection, preview, feedback and inbox |
| TestGuidedDiscovery | All three application menus, authoring cards, graph navigation, focused MCP discovery and role filtering |
| TestGuidedPlan | Invalid references, absent inputs, confirmation, actor permissions, stale receipts and blocked actions |
| TestGuidedFeedback | Draft, reviewer acceptance, failing replay, approved synonym and original reporter retry |
| TestOneWorkspace | Actual response HTML across aliases, counts, roster, forms, search, forecast, guide, one sidebar toggle, filters shared by table and Kanban |
| TestFieldworkNativeActions | Stage changes, stale writes, bulk changes, notes, account creation, task creation and completion, forecast updates |
| TestCRMHotReload | Edit one component after startup and verify the changed HTML across both opportunity views, accounts and a detail URL |
| TestCrossSurface | MCP lifecycle and record edit, generated API, HTML, conflict, persistence, workflow idempotency and rollback |
| TestReadingOnlyFiles | A second app with a different schema, live component reload, escaping, a native form and generated MCP tools |
| TestRoleAndFeedback | Auth, role-filtered discovery, scoped records, private fields and alias review |
| TestOneChangeAcrossInterfaces | A single registry edit changes help, schema, MCP and enforcement. An unresolved foreign key fails startup |
| TestConcurrentWriters | Two edits of the same version produce one success and one conflict |
| TestContractExtension | Reject an undeclared write, protected input and self approval |
| TestProductDatabase | HTTPS provider fixture, tenant routing, real PostgreSQL, plan visibility, replay, quota rollback, expiry, signed webhook failure and retry |
| TestLandingRelease | Landing page fixtures, graph, excerpts, benchmark data and release notes |

See the release checks in the README. The product suite uses local TLS fixtures. Real provider interoperability, production concurrency and external receiver behavior require separate deployment tests.

## Observe verification · 2026-12-19

The two-database integration test covers host isolation, named replay grants, delayed history, live revocation, sampling, shorter deadlines, retention, restart, erasure, filtered observation bodies, MCP errors, feedback links and accepting a proposed check. The JavaScript tests use a simulated document and canvas to check opt-in behavior, text exclusion and clearing an open viewer. The built-in browser walkthrough covered the dashboards, feedback and interactive release page with visual recording disabled.

The mixed workload ran six times using fresh Fieldwork databases, with recording disabled and enabled in alternating pairs. Each run used six readers and two writers, 100 operations per worker. All operations ran as local administrators through in-process HTTP handlers and local PostgreSQL. Each writer owned one distinct deal. Recording here refers to diagnostic telemetry only.

| Diagnostics | Read p95 by run (ms) | Write p95 by run (ms) | Events persisted after shutdown |
|---|---|---|---|
| Off | 5.62, 5.46, 5.56 | 11.08, 10.88, 11.15 | 0 |
| On | 5.43, 5.72, 5.48 | 11.05, 11.44, 10.90 | 2,400 |

At 25,008 accounts the sequential price-edit median was 0.803 ms off and 0.889 ms on. The landing page chart retains the earlier historical comparison. These short measurements exclude production networks, live wireframes, large scoped workspaces and failover. Test sustained load with representative tenant data before committing to an SLA.

## Decision parity and employee workspaces

TestBoundaryParity checks rejected MCP IDs and filters, quarter-hour constraints and mandatory dispatch. TestScopedPages, TestRoleBoardAndReport, TestIntentAndReturn and TestOutcomeReviewAndHandoff cover scoped forms, navigation, help, ownership and regression examples. The three projects supply examples.json. TestProductDatabase holds a receiver open while a second completes 65 tickets across three batches.

Run against disposable local PostgreSQL databases with permission to create and drop databases.

```bash
bash tests/product.sh
bash tests/resilience.sh
```

The resilience rehearsal uses two processes, one offline host, mixed employee, agent and API traffic, and a repeated identical MCP request after discarding the first response. It checks the committed effect count. It does not simulate a storage outage during commit.

In one local handler comparison with 10,008 synthetic accounts, the first admin Accounts response fell from 5,088,644 bytes to 67,240 bytes and median time from 212.21 ms to 13.63 ms. The page now shows a window of results. Startup still materializes tenant state. This measurement excludes browser rendering, network time and sustained concurrent load. Rehearse physical migrations separately before changing a deployed schema.

## Semantic integrity release

TestIntegrity runs against both local state and disposable PostgreSQL. It exercises a designated success owner, a competing identity, held tasks, resumed acceptance, MCP discovery, conversational help, the delivery lifecycle and rejected edits from three clients. TestProjectedPickerAndBindings tests authorized search, the result limit and the same employee template typo that previously passed doctor. TestKernDatabase runs a two-engine expansion, versioned backfill, incompatible timer change, definition rollback and single timer delivery.

```bash
bash tests/integrity.sh
bash tests/catalog.sh
BK_ROUNDS=1000 bash tests/resilience.sh
```

During the local two-process rehearsal, 6,000 reads and 2,000 writes completed after correcting a report revision race. A separate 10,008-account PostgreSQL handler probe reduced an opportunity editor from 796,992 bytes to 16,951 bytes. The browser saved the last synthetic account and cleared its now-invalid primary contact. These are local observations. Customer hardware, external identity systems, network and long-duration resource usage require separate validation.

## December 20 release review

Grades describe the tested reference applications and deployment envelope. Ecosystem maturity is excluded. No external audit or independent customer study was performed.

| Area | Internal assessment | Evidence and limits |
| --- | --- | --- |
| Framework design | A | One view drives the quality rule, owner queue, report link and scoped result. The HTML adapter contains no CRM stage rules. Check TestReleaseSemantics and TestGuidanceOutcomes. |
| AI and developer experience | A | Verification exercises 491 role and term combinations over the three apps. TestGuidedDiscovery compares HTTP and MCP checks. TestGuidanceOutcomes checks unsupported, contradictory and negated actions. Free-form language outside the vocabulary still needs review. |
| Product | A for the feedback cycle | TestGuidedFeedback covers a failing check, a passing fix, reporter retry, reopening, a stale reply, a different reporter and confirmation. Determine customer adoption and repeat issue rates with a real pilot. |
| Data | A for scoped operational reporting | TestDecimalReporting, TestReleaseSemantics and TestRolesPostgres cover decimal output, calendar boundaries, masked presentation, reporting parity, retry, activity redaction and restart. Multicurrency accounting is outside these fixtures. |
| Design | A for the inspected rep workflow | Browser review of the list and board at 1280 and 390 CSS pixels. TestScopedPages covers Fieldwork and Relay. Broader assistive technology and usability studies are outstanding. |
| Operations | A for a bounded tenant | Role, catalog, privacy, recovery, observation, concurrency and upgrade rehearsals. The readiness check rejects a default file preview and accepts an authenticated PostgreSQL tenant with an explicit resident row limit. Long-running mixed workloads at a customer's target concurrency require independent tests. |

Reproduce the event measurement with a disposable local PostgreSQL server. The script creates a separate database at each size, warms up three requests, measures twenty sequential log-call requests and drops its temporary databases.

```sh
BK_BENCH_EVENT=1 bash tests/scale.sh
bash tests/concurrent.sh
```

The local event probe measured a median of 1.20 ms at 25,008 accounts. Running the same benchmark code against the previous framework snapshot measured 64.69 ms for the full-workspace path. This measures server handler time for one event with unrelated account growth. It does not measure network latency, large protected contact sets, long event histories or related-record changes.

## Release and fleet checks

- tests/starter.sh builds a portable binary and generates a new project outside the checkout with an empty environment.
- tests/fleet.sh checks simultaneous cold requests, saturation, eviction, identity separation, persistence, wrong database binding, parked timers, delivery and expired diagnostics. Pass --measure for the two-tenant timing experiment.
- tests/signup.sh lets somebody sign up on a real database: the email, the questions, a workspace that opens and belongs to one person, floods, an attempt that breaks off halfway, and stopping a workspace while the server runs. TestAccountSignOn and the tests next to it sign in at a practice identity provider, with false signatures, wrong recipients, old tokens and swapped people.
- tests/foundry.sh exercises two products and an independent portfolio store. A one-slot pool remains empty for dashboard reads. It checks stale plans, repeated samples, rollout retries, disabled actions, recovery, stale data, anonymous delivery summaries and request limits.
- tests/observe.sh checks grant-bound snapshots alongside the tenant viewing policy. New frames stay outside earlier grants.
- The generated starter rejects a duplicate prefix and deliberately fails a mutated Help expectation before restoring the original example.
- .github/workflows/tests.yml runs the file tests and every PostgreSQL suite in four jobs at once. tests/runner.sh prepares PostgreSQL on that machine and refuses to run anywhere else. Each machine runs four tests next to each other, each with a database of its own; BK_TOGETHER sets that number, and without it they run one by one. A push to main repeats nothing: when a run started by hand passed on exactly that commit, main refers to it. For the ERP, start that run with the full commit of the framework, as in gh workflow run tests.yml --ref BRANCH -f framework=COMMIT.
- TestWrongRulesStopTheStart gives an application rules that contradict each other. TestRights checks that every deliberate mistake in roles, conditions, states and closed dates shows in the list of rights.
