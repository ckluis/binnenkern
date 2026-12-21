# How much should the catalog do?

A field prefix gives a stable name. A foreign key gives a relationship. Neither says whether a rep can close a sale. Fieldwork declares ownership, a named open condition and an action. Go verifies the caller, current record and proposed effects. Help and MCP expose the permitted choices. An HTML page chooses what to display.

Use a catalog condition when a rule is shared by a view, an action and a report. Use a trusted Go operation for a calculation whose implementation belongs in code. Use an outbox destination for external side effects. A pricing service call inside a database decision could delay unrelated writes or run twice during retry.

## An example worth inspecting

[Fieldwork](../apps/fieldwork/app.json) declares apply_discount with a percentage handler, reads and writes opp_amount and retains 85 percent. An embedded host can replace the calculation with a [registered Go operation](GUIDE.md#operating-a-catalog-backed-application). The host must deploy the handler before publishing its binding. Go changes require rebuilding the executable. Editing an HTML component only needs a file deployment and a fresh request.

[The extension contract](../framework/operation.go) gives the function declared fields and inputs. The engine checks proposed writes against the declared names and field types. [The tests](../framework/product_test.go) reject undeclared writes, protected bindings and self-approval. This interface deliberately limits effects. It cannot model every bespoke process. For work outside the contract, keep a separate Go service and integrate through versioned APIs or deliveries.

## Changing a definition

Inspect downstream dependencies, export the current catalog version, review a diff and exercise the application checks. A rollback publishes an earlier definition as a new version. It cannot undo an external delivery, reverse an incompatible physical migration or restore deleted data. Use a staged migration and test the inverse on an isolated copy.

## Leaving Binnenkern

1. Inventory tenant databases, catalog versions, custom functions, templates, secrets and external destinations. Pause writes and deliveries at an agreed cutoff. Record the last applied revision per consumer.
2. Keep a restorable PostgreSQL backup, catalog export and separately protected keys and erasure records. Test restore on an isolated system. The catalog export describes definitions. Business rows require a separate export.
3. Map typed application tables to the new schema. Preserve relationships, identifiers, timestamps and currency units. Reconcile counts, open workflow steps, pending deliveries and aggregate totals. Change feeds exclude some protected data. Plan authorized handling of encrypted values and deletion obligations separately.
4. Reimplement policy checks and business effects in the target. Replay authorization, failure and reconciliation tests before routing traffic. Retain a controlled rollback window and retire the old credentials after verification.

See [the catalog guide](GUIDE.md#database-catalog-and-derived-ontology), [runtime](GUIDE.md#operating-the-postgresql-runtime) and [privacy lifecycle](GUIDE.md#operating-the-privacy-lifecycle).
