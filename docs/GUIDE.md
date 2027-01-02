# Binnenkern

Consistency is a form of automation.

One Go server runs applications from a versioned PostgreSQL catalog or local preview files. See [the catalog guide](#database-catalog-and-derived-ontology). The engine in `framework/` knows about resources, foreign keys, schemas, rules and projections. The sales pipeline is one app in `apps/fieldwork/`. Relay in `apps/dispatch/` uses that engine for equipment maintenance. The small reading app remains a minimal example.

## Discover a running application

Start with Help in the sidebar, or use the CLI against a running demo. Set BINNENKERN_TOKEN in your environment for a named identity. The client sends the same MCP requests locally and remotely. Only use a trusted server. An unauthenticated local demo has editor privileges.

~~~sh
export BINNENKERN_URL=http://127.0.0.1:8182
go run ./cmd/binnenkern guide
go run ./cmd/binnenkern ask "How do I close a deal?"
go run ./cmd/binnenkern ask won -previous "How do I close a deal?"
go run ./cmd/binnenkern explore opportunities
go run ./cmd/binnenkern explain opp_amount
go run ./cmd/binnenkern inspect opportunities 100
go run ./cmd/binnenkern preview win_deal 100 -json
go run ./cmd/binnenkern why "Why can't I complete task 301?"
go run ./cmd/binnenkern ask "How do I merge duplicate accounts?"
~~~

Use feedback with a reviewed question to submit it to the running server. Run inbox to see replies. Editors can run improvements, open /app/feedback to review a proposed test and use check to replay it. A missing workflow requires a passing check before resolution. A role-level check uses the configured default user. Use a multi-actor example to verify ownership and handoffs. Free text is untrusted. Keep personal data out of questions and shell history.

Without BINNENKERN_URL or -server, reads use the local application selected with -app. The test command always runs the local examples and checks. Bare inspect still checks deployment readiness. The plan command remains reserved for catalog changes. Action preview validates declared inputs and eligibility and displays visible before and after values for declared assignments and built-in calculations. Custom handlers and workflow conditions run at execution. Execution can still fail.

### HTTP and MCP discovery

Use /help for HTML. With Accept application/json, /help returns the guide and /help?q=... answers a question. Request /help?mode=fields or /api/fields for the field array. Use mode=goal with previous and q for a clarification. Record guidance accepts resource and id. Editors can ask about the framework or open /help?mode=framework.

Use /mcp?focus=guide for compact discovery. The focus setting only changes tools/list. Every call checks the caller's authority. The full generated tools remain on /mcp. The help resource now returns guidance for named actors and editors. The original dictionary is available at binnenkern://fields.

| Tool | Use |
| --- | --- |
| guide | Start with tasks and counts. Use section feedback for visible reports, quality for assigned checks or targets for permitted subjects. Pass retry alone with a feedback ID to revisit its Help question. |
| ask | Send query and optionally previous. Review a suggestion before forwarding it to feedback. |
| explore | Omit resource for node names or supply a route to see fields, relationships and up to five visible record IDs. |
| explain | Pass a field or qualified node as query. Follow dependency and impact links. |
| inspect | Supply resource and id for blockers, access and effects. |
| plan | Supply action, id and optional inputs. A ready plan returns a receipt. |
| execute | After explicit approval repeat those arguments with receipt and confirm set to true. Replan after a conflict. A receipt detects changed intent. It does not authenticate a user or enforce human approval on direct action endpoints. |
| feedback | Submit a reviewed level, target, message and optional page. Use /help as the page for missing guidance. |

## Try it

From the project root, using Go 1.25 or later, run

    go run ./cmd/binnenkern dev -app apps/fieldwork -port 8182

Open [Fieldwork](http://127.0.0.1:8182/). The first build may download Go modules. A saved HTML, CSS or JavaScript file shows in the open page within about a second. No npm install or frontend build is required.

In a second terminal, from the same project directory, run

    go run ./cmd/binnenkern dev -app apps/reading -port 8183

Open [Reading room](http://127.0.0.1:8183/app/books). Edit `apps/reading/components/book-author.html` and save it. The book form, generated API, field guide and MCP tools all operate on the same records.

### Public sites and workspaces

The repository's `site/` folder is the public website of the framework. Each Go project owns a separate public site. Try Fieldwork or Relay (`apps/dispatch`).

| Project file | Browser URL | Access |
| --- | --- | --- |
| `marketing/index.html` | `/` | Public if present |
| `marketing/pricing.html` | `/pricing` | Example public page you can add |
| `marketing/site.css` | `/site.css` | Public |
| `marketing/login.html` | `/app/login` | Public entry page |
| `pages/opportunities/index.html` | `/app/opportunities` | Workspace policy |
| `public/workspace.css` | `/static/workspace.css` | Workspace policy |

Public HTML is read on request. Use `<a href="{{app}}/login">{{enter}}</a>` to link to the entry page and `{{access}}` for the access explanation. No application template functions, records or scripts are available there. Treat everything placed in marketing files as public. Without a marketing homepage, the root keeps the existing authenticated home redirect.

The entry page links to `/app/`. A password deployment prompts for browser credentials there. Federated bearer access requires your authenticated gateway. An application with [accounts](#people-who-sign-in-with-a-password) has its own page to sign in. With no identities, password or administrator with a password, the local demo opens with editor privileges. Keep it on loopback with fictional data.

Choose a lowercase segment with `BINNENKERN_APP_PREFIX`, the server flag below, a fleet host's `AppPrefix` or Go's `Options.AppPrefix`. Reserved services and page collisions fail startup.

```sh
go run ./cmd/binnenkern -app apps/fieldwork -app-prefix desk -port 8182
```

Now use `/desk/login` and `/desk/opportunities`. Write logical links such as `href="/accounts"` in app templates. The server mounts page links and redirects. Keep service paths like `/api`, `/actions`, `/help`, `/feedback` and `/mcp` stable for integrations. Old business-page bookmarks redirect on browser navigation. Direct clients using legacy routes still pass through the same authorization.

### Follow one sale

1. In the [workspace](http://127.0.0.1:8182/app/), switch to Kanban. Move Route optimization to Closed won.
2. Open [the API record](http://127.0.0.1:8182/api/opportunities/100) and [its HTML page](http://127.0.0.1:8182/app/opportunities/100). Check the stage and revision.
3. Check Tasks for the onboarding action. The rule in `apps/fieldwork/app.json` creates that task once within the same commit.
4. Open the [field dictionary](http://127.0.0.1:8182/app/guide), search for “follow-up”, and suggest a synonym. Accept it in Review feedback. Accepted terms become searchable in help and appear in API and MCP descriptions.
5. Edit `apps/fieldwork/components/company-name.html`, add “Customer” before the name and save. The open page follows. The list, board, account list and deal page all use that file. No Go rebuild is required.

## One CRM

Fieldwork is a directory of templates, styles and registration files. The main index lives at `apps/fieldwork/pages/opportunities/index.html`. The workspace at `/app/` opens `/app/opportunities`. The ?mode=board parameter selects the Kanban component. The same filtered collection drives both views. There is no second CRM, client-side seed store, application rendering script or build step.

The sidebar, toolbar, table, board and drawer are separate components. The table and board select a record through a real link. The framework opens its HTML in a native dialog. Without JavaScript the link opens the same record as a full page. Try [a deal](http://127.0.0.1:8182/opportunities/100) directly. Both the native stage form and a Kanban drop post a revision-checked change through the same Go write path used by the API and MCP.

`framework/live.js` enhances links, forms, drag-and-drop and server-rendered region refreshes. It hears from the server when something changed (see *Show changes at once*) and defers background refresh while the drawer is open or inputs are active. `apps/fieldwork/public/controls.js` manages workspace shortcuts, sidebar collapse and locally saved links. Command/Ctrl K opens search. J and K navigate the drawer. Escape or an outside click dismisses it. The server owns record data. Favorites and saved views use browser storage.

## Documents with lines

An order, an invoice or a journal entry is one record with a table of lines. Declare the relationship in app.json, and the framework saves both in one commit.

```json
{
  "Lines": {
    "order_lines": {"Parent": "orders", "Link": "sol_sor_fk", "Position": "sol_position", "Minimum": 1},
    "posting_lines": {"Parent": "postings", "Link": "jln_jrn_fk", "Position": "jln_position", "Minimum": 2, "Balance": ["jln_debit", "jln_credit"]}
  }
}
```

Send the lines inside their document through forms, the API or MCP. The list replaces the saved lines. A line with its id is kept or changed, a line without one is added, and a saved line you leave out is removed. `Balance` refuses a document whose two columns differ, compared as exact decimals. Lines follow the visibility and lifecycle of their document.

Four registry properties fill in the numbers.

| Property | Example | Effect |
| --- | --- | --- |
| `formula` | `sol_quantity * sol_price * (100 - sol_discount) / 100` | Calculated on every write and rounded once to the unit. `sum(sol_amount)` adds up child records. `highest(rml_level)` takes the largest value among them. When a child has several links to the same parent, the one without a role in its name counts. `given(sol_cpl_fk)` is 1 when a field has a value, and zero is one, and `is(prb_status, Open)` is 1 when it has that value. `by(pml_day, pml_until)` is 1 when both days are filled in and the first is not later than the second. A view as the second argument, as in `sum(sol_remaining, needed)`, counts only the records in that view. Callers cannot write it. |
| `from` | `sol_prd_fk.prd_price` | Copied from the linked record when the line is added or the link changes. A later price change leaves existing lines alone. When the new record gives nothing, an optional field gets empty and another one gets its default, as in a new record. A value that somebody entered then stays. When the new record does give a value, that one replaces it. A form without JavaScript sends the old values along, so there they stay as well. |
| `lasts` | `{"from": "wtm_started", "until": "wtm_stopped"}` | Counts the hours between two moments when the field is empty. A person can enter other hours. With `"most": 10` a clock that ran longer asks for the hours, because it was probably forgotten, in the words of `refusal`. |
| `default` | `$today`, `$now`, `$in30days`, a constant, or `$me` on a link to the people who sign in | Used when a create leaves the field out |

Formulas also accept `min(a, b)`, `max(a, b)` and `ratio(a, b)`, which is a divided by b, or zero when b is zero, and `up(x)`, which rounds up to whole units. A yes/no field counts as 1 or 0, so `dll_quantity * dll_stocked` is the part of a delivery that leaves stock.

A number can be typed until its lines say it. With `"yields": "cod_parts"`, where `cod_parts` is `sum(cop_rate)`, the rate of a tax code is what somebody enters, and the sum of its parts once it has any. Put `data-live` on its input, and the form shows the sum while the lines are written.

Set `minimum` to 0 on a calculated field to refuse any change that would take it below zero. A balance such as `inv_amount - inv_paid` then stops an overpayment, and stock on hand stops a delivery of goods you do not have. The refusal names the record that ran out. Set `refusal` on a field to say it in your own words. With `"finally": true` the limit is judged when the whole change is in. A step on the way may then go past it, such as goods that are held again just before they are back.

A view inside a total has to depend on stored fields of the child records. The app refuses to start when it uses a relative day such as `today`, because the total would change without any record changing. To count lines by the state of their document, copy the state to the line with `from` and `derived`. Lines follow their document, also when an action changes it.

### Copy the lines of a template

A document can take its lines from another one, such as the materials of a work order from its bill of materials. Name the link and the values to copy in `Fill`.

```json
"work_materials": {"Parent": "works", "Link": "wom_wor_fk", "Position": "wom_position",
  "Fill": {"From": "wor_bom_fk", "Each": "bom_lines", "Values": {"wom_prd_fk": "$bml_prd_fk", "wom_per": "$bml_per"}}}
```

`Unless` in `Fill` names a field of the document. Nothing is copied while it has a value, such as the operations of work that a supplier does.

The lines are copied when the document is added without lines of its own, and again when the link changes. They are copies, so a later change to the template leaves existing documents alone. Lines the caller sends are kept.

### Edit lines in a page

Add `data-calculate="orders"` to the form and `data-lines="order_lines"` to the table. Mark each row `data-line` and supply an empty row in a `<template>`. `framework/lines.js` then adds, removes and reorders rows, and asks `POST /query/calculate` for amounts as the user types. That route runs the same calculation as a save and writes nothing. Without JavaScript the form still posts, and rows marked `data-spare` give room for new lines.

`Presentation` accepts `Columns` for the order of fields and `Totals` for the figures under the lines. Role workspaces use both, so a document needs no page of its own there. In templates, `lines` returns the rows, `exact` writes an amount with its cents, `running` adds a running balance, `latest 50 "mov_prd_fk" .prd_id "mov_date" "mov_in" "mov_out"` gives the newest records with their balance and the `count` of all, and `orderBy` and `where` accept a linked field such as `jln_jrn_fk.jrn_date`.

### Create documents from actions

A workflow `Create` step takes `Lines` to copy or compose child rows. `Each` repeats over the lines of the source, `Merge` adds rows that share the given fields, and `Nonzero` drops empty amounts. `$new.invoices` refers to a record created earlier in the same run. An action with `Creates` and `Inputs` collects the fields of the new record, and `Suggest` fills in a starting value. `"Early": {"pay_amount": {"Value": "$inv_less", "Until": "$inv_early_until", "Day": "pay_date"}}` starts it lower while `pay_date` is not after that day, also for many records at once. `If` names a value that has to be there for it. A failure in any step undoes all of them.

`Parts` divides a merged line over what the record it names is made of. A sale with a combined tax code then books the tax of the state and the tax of the city on lines of their own:

```json
{"Into": "posting_lines", "Each": "invoice_lines", "Merge": true, "Nonzero": "jln_net",
 "Values": {"jln_lac_fk": 2200, "jln_txc_fk": "$ivl_txc_fk", "jln_net": "$ivl_home", "jln_credit": "$ivl_tax_home"},
 "Parts": {"Of": "jln_txc_fk", "Lines": "tax_parts", "As": "txp_txc_part_fk", "Share": "txp_rate", "Amounts": ["jln_debit", "jln_credit"]}}
```

`Of` is the link of the line, `Lines` are the lines of the record behind it, and each of those names a part in `As`. The `Amounts` are divided by `Share`, and the last part takes what rounding leaves. Other values, such as the taxed amount, are the same on every part. A record without parts leaves the line as it is.

A document that repeats an old one should not repeat an old tax. `"Today": ["ivl_txc_fk"]` on a rule for lines gives that link the value the new document copies by itself, such as the tax of the customer or the product now. When that differs from the old line, the history of the new document shows both. A value that somebody chose on the old document stays, and the history shows that as well. The app compares the old line with its document, the customer, the product and their history. When those do not show where the value came from, it counts as chosen. That is also so for a document of a record that was merged into another one, once the merge is too old to undo. A credit or a return has to keep what it corrects, so leave it out there.

Two more keys belong to a workflow `Create`. `Each` with a line resource creates one record per line, such as a stock movement for every delivered product. The lines may belong to the source record or to a document made earlier in the same run. `If` names a value, and nothing is created when that value is zero, false or empty.

`Each` and `Lines` go together when every new document needs the same lines, such as one request for each supplier:

```json
{"Create": {"Create": "supplier_quotes", "Each": "request_suppliers",
  "Values": {"sqo_rfq_fk": "$rfq_id", "sqo_sup_fk": "$rqs_sup_fk"},
  "Lines": [{"Into": "supplier_quote_lines", "Each": "request_lines", "Values": {"sql_prd_fk": "$rql_prd_fk", "sql_quantity": "$rql_quantity"}}]}}
```

Give each new document its own share of the lines with `Match`. `"Match": {"sol_whs_fk": "$pck_whs_fk"}` compares a line with the document being made. With the id of the other list and a link, such as `"Match": {"rcl_id": "$ast_rcl_fk"}`, a rule for lines takes the one record that the link names. With `Each` over warehouses you get one pick list per warehouse, each with the lines that leave from there. `Filled` leaves out a document without lines. Add `Nothing` with a sentence, and the action refuses in those words when no document is left. `Marks` works here too: each line then points at the document it went to. Lines that got no place in it are marked as well, so clear those in the next step.

When a rule goes over records of the same kind as its source, `$whs_id` is the record it goes over. Write `$this.whs_id` for the record the action runs on.

A rule can also read a record that refers back to its source. When `bil_rcp_fk` on bills is unique, a receipt has at most one bill. In a rule or `Suggest` on receipts, `$bills` is that bill and `$bills.bil_balance` is one of its fields. The app refuses to start when the reference is not unique, because the rule could then mean several records.

A workflow step with `Of` changes that record instead of the source. `When` then names a view of the other resource:

```json
{"Of": "bills", "When": "settled", "Set": {"bil_status": "Paid"}}
```

`Of` can also name the record itself, through a link of the source or of a document made earlier in the run: `"Of": "$new.credit_uses.cru_inv_paid_fk"`. The step is skipped when no such record exists. The lifecycle of the bill still applies, and its `Via` can name the action on the receipt.

Add `Each` to repeat the change for every line of a document. `Of` then names a link of the line, and each linked record changes once:

```json
{"Each": "payment_lines", "Of": "$pml_inv_paid_fk", "When": "settled", "Set": {"inv_status": "Paid"}}
```

With `Match`, `Each` finds any records instead of lines, such as the payslips of a pay run: `{"Each": "payslips", "Match": {"psl_pyr_fk": "$pyr_id"}, "Of": "$psl_adv_fk", "When": "settled", "Set": {"adv_status": "Settled"}}`.

### Make the records a new one needs

An inquiry becomes a deal, and the deal needs an account and a contact. List those in `First`. They are made in order, before the record itself, and all of it is saved together or not at all.

```json
"convert_lead": {"Resource": "leads", "Scope": "open", "Inputs": ["opp_name", "opp_acc_fk"], "Optional": ["opp_acc_fk"],
  "Creates": {"Create": "opportunities", "Values": {"opp_led_fk": "$led_id"}, "First": [
    {"Create": "accounts", "Fills": "opp_acc_fk", "Same": ["acc_name"], "Values": {"acc_name": "$led_company"}},
    {"Create": "contacts", "Fills": "opp_con_fk", "If": "$led_person", "Same": ["con_acc_fk", "con_email"],
     "Values": {"con_name": "$led_person", "con_email": "$led_email", "con_acc_fk": "$new.accounts"}}]}}
```

- `Fills` names the link of the new record that gets the result. When the caller chose a record for that link, nothing is made.
- `Same` lists fields to compare first. A record with the same values is used again. Capitals and punctuation make no difference.
- A personal value can be copied only into a field with the same purpose that is guarded at least as well.

`alike "accounts" "acc_name" .led_company` returns the records with nearly the same name, so a page can show them before anyone converts. It also ignores legal forms such as *Inc.* and *Ltd*. `reference` takes a last argument with the words for the empty choice, such as *New account*.

### Put the caller or a text into a value

`"$me"` in `Set`, `Values` or a workflow step is the person who runs the action, so `"Set": {"iss_usr_fk": "$me"}` lets people take a record. It fits fields that refer to the identity resource. A text can name fields of the source in braces, such as `"iss_name": "Maintenance of {eqp_name}"`. Personal fields are not allowed there.

### Offer only the records that fit

An input that refers to another record normally accepts any record the caller may read. `Choices` limits it:

```json
"use_credit": {
  "Resource": "credits",
  "Inputs": ["cru_inv_paid_fk", "cru_date"],
  "Choices": {"cru_inv_paid_fk": {"Scope": "open", "Match": {"inv_acc_fk": "$crd_acc_fk"}}},
  "Creates": {"Create": "credit_uses", "Values": {"cru_crd_fk": "$crd_id"}}
}
```

`Match` compares fields of the offered record with values of the source, and `Scope` names a view it has to be in. The server refuses any other record with 422. When nothing fits, the action is not available. When one record fits, it is the suggestion.

In a page, each entry of `commands` has `choices` with the records for every limited input, and `pickers` for the others: `{{template "reference" (index .pickers "asm_usr_fk")}}` draws a list, or a search when there are many records. Role workspaces draw the list on their own, and `/api/capabilities` returns the first 50 as `options`.

### Let people choose the lines

An action can cover part of a document. Name the fields the caller may choose in `Inputs` of a line rule. The value of the rule becomes the suggestion.

```json
"deliver_order": {
  "Resource": "orders",
  "Inputs": ["dlv_date"],
  "Creates": {"Create": "deliveries", "Values": {"dlv_sor_fk": "$sor_id"}, "Lines": [{
    "Into": "delivery_lines", "Each": "order_lines", "Nonzero": "dll_quantity", "Inputs": ["dll_quantity"],
    "Values": {"dll_sol_fk": "$sol_id", "dll_prd_fk": "$sol_prd_fk", "dll_quantity": "$sol_remaining"}
  }]}
}
```

One value must be the id of the source line, here `dll_sol_fk`, because it tells the chosen lines apart. Forms, the API and MCP then accept `"delivery_lines": [{"dll_sol_fk": 7, "dll_quantity": 12}]`. Leave the list out to accept every suggestion. A list you send is complete, and a line you do not name is not delivered. Role workspaces draw the table of quantities on their own. In a template, each entry of `commands` has `lines` with the rows, input names and suggested values.

`Upto` keeps a suggestion within what is there:

```json
"Nonzero": "dll_quantity", "Inputs": ["dll_quantity"], "Upto": ["$sol_reserved", "$sol_bin_fk.bin_free"]
```

The suggestion is then at most the sum of these amounts. An amount of the line itself goes first. Lines that link to the same record share its amount, so two lines for one product do not both get the last units. An empty link means no limit. A caller who sends quantities is not limited by `Upto`. The minimum of the calculated fields decides about those. Without `Inputs` nobody chooses, and `Upto` limits the amount itself. A list made in one press, or by a workflow, then holds what is there. When nothing is available for any line, the action says so.

`"Within": "$sol_bin_fk.bin_usable"` is one more limit, for all of them together. Goods that were reserved before somebody put them on hold are then not suggested. It reads a field of a linked record, lines share it in the same way, and it needs `Upto` next to it.

When a line counts something that holds several, such as a box, `"Per": "$sol_size"` says how many. The limits then count pieces and the suggestion counts whole boxes. If everything fits, a part of a box can go along too.

`Beside` finds one more record for each line, by its values. That can be the stock of the product in a warehouse the caller picks in the same form:

```json
"Inputs": ["sll_quantity"], "Upto": ["$bin_free"], "Less": ["$sol_bin_fk.bin_free"],
"Beside": {"bins": {"bin_prd_fk": "$sol_prd_fk", "bin_whs_fk": "$spl_whs_fk"}}
```

The values come from the line and from the new document, here the warehouse in `spl_whs_fk`. `Values`, `Upto` and `Less` then read the fields of the record that was found. Lines that find the same record share its amounts. When there is no such record, nothing is suggested.

`Less` lists what the line can already get where it is. The suggestion covers only the rest, so an order asks the other warehouse for what its own cannot deliver. It needs `Upto` next to it.

When somebody picks another warehouse in the form, `lines.js` changes the suggestions along with it. An amount that person typed stays. The [preview](#show-the-outcome-first) of the action returns the new amounts in `suggested`.

`Follows` names amounts of the new document that a suggestion depends on. Materials then follow the number of units that a person receives:

```json
"Inputs": ["mil_quantity"], "Nonzero": "mil_quantity", "Follows": ["mis_good"], "Most": "$wom_needed",
"Values": {"mil_wom_fk": "$wom_id", "mil_quantity": "= max(wom_per * mis_good - wom_issued, 0)"}
```

The action has to ask for those amounts in its own `Inputs`. The form changes the suggestions along with them, and an amount that somebody typed stays.

`Most` offers a line although its suggestion is zero. Give the amount that can be chosen at most, such as `"Most": "$wom_issued"` for materials that can go back into stock. The form then shows every line that has something to return.

A second rule without `Each` and `Inputs` adds one line of its own to the chosen ones, such as the shipping cost of a supplier. It is left out when nothing is chosen, and with `Nonzero` when its amount is zero.

While a form is open, the app tries the action with the values entered so far and saves nothing. A refusal appears in the form before anybody presses the button.

### Cover several documents at once

The lines can also come from records that refer to the source, such as the open invoices of a customer. `Link` names their field that points at the source, `Scope` a view they have to be in, and `Sort` their order.

```json
"collect_account": {
  "Resource": "accounts",
  "Inputs": ["pay_amount", "pay_date", "pay_reference"],
  "Creates": {"Create": "payments", "Values": {"pay_acc_fk": "$acc_id"}, "Lines": [{
    "Into": "payment_lines", "Each": "invoices", "Link": "inv_acc_fk", "Scope": "open", "Sort": "inv_due",
    "Spread": "pay_amount", "Inputs": ["pml_amount"], "Nonzero": "pml_amount",
    "Values": {"pml_inv_paid_fk": "$inv_id", "pml_amount": "$inv_balance"}
  }]}
}
```

`Spread` names an amount of the new document that the lines have to add up to. Without a choice, the amount covers the lines in order until it is used up, so the oldest invoice is paid first. Lines the caller sends must add up to exactly that amount, or the server refuses the action. The action is not available when there is nothing to include.

An amount that equals exactly one document pays that document, whatever its age. `Rest` names an amount of the new document that takes what the lines leave, such as a deposit. The lines may then add up to less than the amount, and there may be no lines at all. `Match` limits the lines to records with the same value, for example `{"inv_acc_fk": "$pay_acc_fk"}`.

Some time can pass between saving a document and finishing it. `"Again": ["tsl_lyc_fk", "tsp_gfc_fk"]` names links of the record and its lines that the action looks up once more before it runs, together with everything that was copied along them. A sale that was parked for an hour then pays with what is on the gift card now. When the action does not fit any more, or a limit is passed, it is refused and nothing changes.

`Early` is for documents that cost less until a day, such as an invoice with a discount for paying early: `"Early": {"Value": "$inv_less", "Until": "$inv_early_until", "Day": "pay_date"}`. When the `Day` of the new document is not later than `Until`, each line first gets that lower `Value`. What is left after that fills the lines up to their full amount. An amount that equals the lower value of one document pays that document. In a form, `.until` and `.early` of a line go in `data-until` and `data-early` of its input, and `data-day="pay_date"` on the amount names the date.

In a form, put `data-spread` on the amount and `data-part` on the input of each line. `lines.js` divides a new amount over the lines, and adds up the lines when one of them changes. With `Rest`, add `data-rest` to the amount too, so that it stays when a line gets less.

### Tie records that exist already

An action can also link records instead of creating them. `Attach` names the records, their field that points at the source, and what has to be equal.

```json
"match_line": {
  "Resource": "bank_lines", "Batch": true,
  "Require": {"bkl_status": "Open"}, "Set": {"bkl_status": "Matched"},
  "Attach": {"Each": "posting_lines", "Link": "jln_bkl_cleared_fk", "Scope": "uncleared",
    "Match": {"jln_lac_fk": "$bkl_bnk_fk.bnk_lac_fk"},
    "Amount": "jln_change", "Equals": "bkl_amount", "Suggest": "bank"}
}
```

The caller sends the numbers, such as `"posting_lines": [41, 58]`. Only records without a link can be chosen, inside `Scope` and with the values of `Match`, and their amounts must add up to `Equals`. After that, only an action can change the link. An action with `"Detach": true` clears it again, after its own workflows, so those can still add up what comes loose. `Suggest` lets the caller send nothing: the server then takes the suggestion, but only when it leaves no doubt.

To take in every record that fits instead of asking which, set `"All": true`. `Date` is a path to a day on each record and `Until` the last day that counts, such as a tax return that collects all tax lines of its period:

```json
"Attach": {"Each": "posting_lines", "Link": "jln_txr_filed_fk", "Scope": "untaxed", "All": true, "Date": "jln_jrn_fk.jrn_date", "Until": "$txr_until"}
```

An entry that is added later with a date in that period has no link yet, so the next return picks it up. `Earlier` names a view of the own list, such as returns that were opened again. While one of those has an earlier last day, the action is refused, because the loose records of that period belong to it.

### Rank likely matches

`Suggestions` looks for records that probably belong to an open one. It compares amounts, dates and the words of a text, and says why in plain words.

```json
"Suggestions": {"bank": {"Resource": "bank_lines", "Scope": "open", "Amount": "bkl_amount", "Date": "bkl_date", "Text": ["bkl_text", "bkl_reference"], "Days": 10, "From": [
  {"Resource": "invoices", "Scope": "open", "Amount": "inv_balance", "Date": "inv_due", "Names": ["inv_acc_fk.acc_name"], "Number": true, "Label": "Open invoice", "Action": "receive_line", "Inputs": {"pay_acc_fk": "$inv_acc_fk"}}
]}}
```

`Codes` are unique texts such as a payment reference, `Names` are a customer or a title, and `Number` looks for the number of the record, such as INV-12. `Less` turns the sign, because a bill is money that leaves. Read them with `GET /api/suggestions/bank/7`, with the MCP tool `suggestions`, or with `suggestions "bank" 7` in a template. Each has `reasons`, and `sure` when the amount fits, something else agrees and no other record fits as well. A caller sees only records it may read. In a template, `ready "match_line" ROWS` keeps the rows the action can run on with nothing left to choose.

### Let people write rules for what comes back

Bank fees, a phone bill or interest return every month with no other record to find. `Rules` in `Suggestions` names a list in which people say what to do with them, and `Before` learns from what was done earlier.

```json
"Rules": {"Resource": "bank_rules", "Scope": "active", "Contains": "bru_text", "Match": {"bru_bnk_fk": "$bkl_bnk_fk"}, "Least": "bru_least", "Most": "bru_most", "Way": "bru_way", "Less": "Money out",
  "Label": "Rule", "Action": "book_line", "Inputs": {"bkl_lac_booked_fk": "$bru_lac_fk"}, "Alone": "bru_alone"},
"Before": {"Scope": "matched", "Label": "Booked before", "Action": "book_line", "Inputs": {"bkl_lac_booked_fk": "$bkl_lac_booked_fk"}}
```

- `Contains` is a text field of the rule. Its words have to stand in the text next to each other, whatever the case and punctuation. Commas separate texts of which one is enough.
- `Match`, `Least`, `Most` and `Way` narrow a rule down. What is empty in the rule fits everything. The amounts have no sign, and `Less` is the choice of `Way` that means a negative amount.
- When several rules fit, the longest text decides, then the most limits, then the newest rule.
- `Alone` is a yes or no in the rule. With yes, the rule runs on new records as soon as they are imported. The answer of the import has their number in `followed`.
- `Before` takes the newest earlier record with the same words and the same sign, without words that have digits in them. It only proposes.

They appear among the other suggestions, with `rule`, `alone` and `inputs`. A record with the same amount goes first, because the books may have it already, and then no rule runs without a person. `POST /api/suggestions/bank/follow` with `{"rows": [{"id": 7, "version": 1}]}` does what the rules say with each record, and lists those that were refused, such as in a closed month. In a template, `followed "bank" ROWS` keeps the rows on which a rule decides, and `steady TEXT` leaves out the words with digits, to start a rule from a record. Everything runs with the rights of the caller, so an import by somebody who may not book leaves the lines open.

### Show the outcome first

Send the same body to `POST /api/actions/NAME/preview` and the server runs the action, with its workflow, on a copy of the workspace. Nothing is saved.

```json
{"problem": "", "record": {"inv_balance": {"input": "0.00", "text": "$0.00"}}, "made": {"credits": {"crd_amount": {"input": "4461.63", "text": "$4,461.63"}}}}
```

`record` is the record after the action. `made` holds the documents the action would create, as far as the caller may read them. `problem` is the refusal the caller would get. A text or date that is still empty does not count as a problem, so a half filled form already shows its amounts. Because of that, a preview without a problem is not a promise that the action will be accepted.

In a page, add `data-preview` to the action form. `lines.js` asks for a preview when the form opens and after each change. A form that is always visible gets its first preview when the page loads. `lines.js` fills `data-show="credits.crd_amount"` from a new document, `data-show="inv_balance"` from the record, and `data-problem` with the refusal.

### Spread an amount over due dates

`Instalments` names a resource that holds the parts of a document. The framework writes the parts, and nobody edits them.

```json
"Instalments": {"invoice_parts": {
  "Link": "ivp_inv_fk", "Position": "ivp_position", "Of": "ivp_of",
  "Amount": "ivp_amount", "Open": "ivp_open", "Due": "ivp_due",
  "Document": {"Amount": "inv_amount", "Open": "inv_balance", "Date": "inv_issued", "Due": "inv_due", "Next": "inv_next", "Scope": "open"},
  "Plan": {"Link": "inv_ter_fk", "Steps": "term_lines", "Share": "tel_share", "Days": "tel_days", "MonthEnd": "tel_month_end"}
}}
```

`Plan` reads the lines of the payment terms the document links to: a share in percent and the days after the date of the document. The last part takes the rest, so the parts always add up. A document without a plan has one part, due on its own date.

What is paid or credited covers the earliest part first. `Due` on the document always holds the day its first open part is due, and `Next` what is open on it, which is a good amount to suggest for a payment. Outside `Scope` nothing is open, such as on a draft. Later changes to a plan leave the documents that were made with it alone. Reports by age can group the parts instead of the documents.

To make a total reach something, such as shares that add up to 100, give the calculated field a `minimum` above zero. It is checked when all lines are in.

### Lay an amount out over time

`Spreads` plans an amount of a record month by month, such as the depreciation of a machine, a year of insurance that was paid at once, or a subscription that a customer paid ahead. The framework writes the parts, and an action books each of them.

```json
"Spreads": {"asset_parts": {
  "Link": "asp_ast_fk", "Position": "asp_position", "Status": "asp_status", "From": "asp_from", "Date": "asp_date",
  "Amount": "asp_amount", "Left": "asp_left", "First": "asp_first", "Lock": "books",
  "Document": {"Value": "ast_basis", "Rest": "ast_rest", "Start": "ast_start", "Months": "ast_life",
    "Every": "ast_every", "Steps": {"Month": 1, "Quarter": 3, "Year": 12},
    "Method": "ast_method", "Methods": {"Straight line": "even", "Declining balance": "declining"}, "Rate": "ast_rate",
    "Through": "ast_through", "Next": "ast_next", "Amount": "ast_part", "End": "ast_end", "Scope": "planned"}
}}
```

- `Value` is what is left of the amount now. Let a formula lower it when a part is booked. `Rest` stays at the end.
- `Start` and `Months` say when it runs. `Months` needs a maximum of 1,200 or less. A part ends with the calendar month, quarter, half or year, and a month that is used in part counts by its days.
- `Methods` gives each value of `Method` a meaning. `declining` takes `Rate` percent a year of what is left, and turns even once that is more. Nothing is planned for a value without a meaning, such as *By hand*.
- `Through` is the last day that is booked, and the framework moves it on. `Next`, `Amount` and `End` on the record show the next part and the last day.
- The status has the values `Planned` and `Booked`. What is booked stays. The rest is planned again whenever the record changes, so a new value or a longer life only touches what is still to come. The parts always add up.
- `Lock` names a lock. What falls into a closed stretch moves to the first part after it.

An action on the part that sets it to `Booked` books it, and its workflow writes the journal entry. Parts are booked in order. `First` marks the next one, so a schedule can follow it: `"Resource": "asset_parts", "Scope": "next", "Date": "asp_date", "Past": true`. Without `Past`, a schedule leaves out days from before it first ran.

To stop in the middle of a month, such as on the day of a sale, a workflow books through that day first:

```json
{"Book": {"Spread": "asset_parts", "Through": "$new.disposals.dsp_date"}}
```

The part it makes is `$new.asset_parts`, and later steps can use it. There is none when nothing is left to book, so give a step that needs it an `If`. `"All": true` books everything that is left. A day before the last booked one is refused. With `"Behind": true` nothing is booked then, which suits a plan that never reaches the ledger.

`{"Book": {"Spread": "asset_parts", "Reverse": true}}` takes back everything that was booked, for something that was put in use by mistake. The status needs a third value for it, `Reversed`. Those parts stay in the list, and the plan starts over from the first day. The workflow itself takes the amounts out of the value and the ledger.

#### A loan with interest

With `Interest` on the plan, each part pays back a piece of an amount and the interest on what was open. That is a loan, or anything else that is paid off in time.

```json
"Spreads": {"loan_parts": {
  "Link": "lnp_lon_fk", "Position": "lnp_position", "Status": "lnp_status", "From": "lnp_from", "Date": "lnp_date",
  "Amount": "lnp_amount", "Interest": "lnp_interest", "Left": "lnp_left", "First": "lnp_first", "Undo": true, "Lock": "books",
  "Document": {"Value": "lon_left", "Start": "lon_start", "Opens": "lon_opens", "Months": "lon_months",
    "Every": "lon_every", "Steps": {"Month": 1, "Quarter": 3, "Half year": 6, "Year": 12},
    "Method": "lon_method", "Methods": {"Same payment": "payment", "Same part": "even", "At the end": "end"}, "Rate": "lon_rate",
    "Through": "lon_through", "Next": "lon_next", "Payment": "lon_pays", "Interest": "lon_to_come", "End": "lon_end", "Scope": "planned"}
}}
```

- `payment` keeps what is paid each time the same, `even` keeps the part that goes off the loan the same, and `end` pays back everything with the last one. The last payment takes what rounding left.
- `Rate` is percent a year. A whole period counts by its months, and a shorter or longer one by its days out of 365.
- Payments fall on the day of the month of `Opens`, the first payment, or one period after `Start` when it is empty. A loan that pays on the 31st pays on the last day of a shorter month.
- On the record, `Payment` is kept as what is paid the next time, and `Interest` as all interest that is still to come.
- The action that books a part may take the amount and the interest as inputs, for when the bank took something else. The rest is planned again.
- `Undo` lets an action set the last booked part to `Reversed`. It stays in the list, and the same payment is planned again. A schedule would book that one at once, so let the workflow mark the loan, and leave marked loans out of the view that the schedule follows.

Something extra is booked beside the plan, with the interest through that day:

```json
{"Book": {"Spread": "loan_parts", "Through": "$lon_extra_on", "Amount": "$lon_extra"}}
```

`"All": true` in place of `Amount` pays back what is left. Both are refused while a planned payment from before that day is not booked.

### Bill an agreement by the period and by use

`Billings` works out what the next bill of an agreement holds: a charge for each of its lines, with the days it covers and the price of those days. A schedule makes the bills, and the charges wait in their own list until then, so people can see what is coming.

```json
"Billings": {"charges": {
  "Link": "chg_agr_fk", "Line": "chg_agl_fk", "Kind": "chg_kind", "From": "chg_from", "Through": "chg_through",
  "Share": "chg_share", "Price": "chg_price", "Quantity": "chg_quantity", "Number": "chg_number", "Was": "chg_was",
  "To": "chg_to", "Paid": "chg_paid", "Part": "chg_part",
  "Document": "chg_inv_fk", "State": "chg_state", "Again": ["Cancelled"], "Left": "chg_left",
  "Kinds": {"Period": "Period", "Usage": "Used", "Extra": "More"},
  "Agreement": {"Schedule": "invoices", "Scope": "going", "Start": "agr_start", "Since": "agr_since", "Log": "agr_log",
    "When": "agr_when", "Later": "Afterwards", "Fixed": ["agr_customer"]},
  "Lines": {"Resource": "agreement_lines", "Quantity": "agl_quantity", "Price": "agl_price", "Billed": "agl_billed",
    "Kind": "agl_kind", "Used": "By use", "From": "agl_from", "Until": "agl_until", "Over": "agl_over",
    "Next": {"Price": "agl_new_price", "Day": "agr_rises"}, "Last": {"Price": "agl_old_price", "Day": "agl_risen"}},
  "Usage": {"Resource": "usage", "Line": "usg_agl_fk", "Charge": "usg_chg_fk", "Date": "usg_date", "Free": "chg_included", "Taken": "chg_taken"}}
}
```

- The periods follow the `Repeat` of the `Schedule`. They meet on the next date. A period is billed when it begins, or when it is over for an agreement whose `When` is `Later`. Use is always billed when it is over.
- `Share` is the part of a period that a charge covers, by its days. `Price` is the price of the line for that part, so a first bill from the middle of a month needs nothing special. A line can run from one day until another, and the last day of the agreement ends all of them. A line that joins later counts from the next bill on, unless it has a first day. The framework then writes that day in `From`. The yes/no field in `Over` says that a line has ended, so that totals can leave it out.
- `Billed` is the last day of a line that is on a document. The next charge begins on the day after it. `Start` is the first day that is billed. Without it, an agreement begins on its next date, and the days before that count as billed elsewhere. `Log` is an optional text in which the framework keeps the days of every pause. After a pause, set `Since` to the day on which it goes on.
- `Quantity` is a formula of yours. `Number` holds the quantity of the line on the first day, and what was used is a sum over the records of `Usage`. Each period of use has its own charge, so what is included counts for each. `Free` names what is included, and the framework writes in `Taken` how much of that other charges of the same period have, such as when more is reported after an agreement ended. A new rhythm counts from the next date, so the periods before it keep their own free part. So `max(0, chg_used - max(0, chg_included - chg_taken))` bills only what is above the included number.
- What was used goes on the open charge that covers its day. When that day is on a document already, it goes on the next one, and use of days that are not over yet waits. Use that is reported after an agreement ended gets a charge too, up to the last day, and use from after that is refused. A last day before use that is not billed yet is refused too. An agreement that somebody ends before its last day, or with something left to bill, has nothing to bill any more. Once it is billed, nobody can change it, unless the document gets a status from `Again`. A negative number cannot take back what is billed either: credit that document.
- `Next` and `Last` are for a price that rises. A period has the price of its first day, so a bill made shortly before the rise already has the new price for days after it, and use from before the rise keeps the old one. The price cannot rise again before the last rise has come, or while days from before it are not billed.
- An action that creates a charge of the kind in `Extra` changes the quantity from a day. `Was` copies the quantity from before, with `from`, and a workflow gives the line the new one. More is billed for the rest of the period. Less counts from the next period, and it stops more that was not billed yet on its own day. A change on a later day waits with a share of 0. `To` is the new quantity, and `Paid` the one that those days are billed for already, so `max(0, chg_to - chg_paid)` bills no day twice when a quantity goes down and up again. Two changes on one day become one, and a change cannot begin before the first day of its line or after its last one.
- The framework works out each time which days are owed: all days from the first one on that are on no document that counts, are not left out and are not in a pause. So a document in one of the states of `Again` gives its days back, and the next one takes them along with what holds now, such as another last day or a price that was put right. Set `Left` to leave a charge out for good.
- While a record is outside the `Scope` of the schedule, it rests. A pause begins on its own day. Days from before it that are on no document stay up for billing.
- A line that is on a document cannot be removed. Give it a last day.
- `Part` is for small prices. It is 1, unless rounding the price of a part of a period would change it by more than 0.5%. Then the price stays whole and `Part` holds the share, so multiply the quantity by it.
- Two rare cases are not exact yet. When a change of quantity was billed over several periods and older documents are taken back after it, a period that comes back can have an average, such as 10.47 instead of 10. When a quantity changes three times for the same day, and two older documents around it are taken back, some of the extra quantity can stay unbilled. Check the next bill after such steps.
- `Fixed` names fields that stay once something is billed or used, such as the customer.
- When you add `Billings` to agreements that exist, a last day that said until when documents are made becomes the last day that the last of them covers, so they bill as much as before.

The action that makes the bill copies the open charges and marks them. `Filled` lets the date move on when there is nothing to bill:

```json
"Creates": {"Create": "invoices", "Filled": true, "Lines": [{"Into": "invoice_lines", "Each": "charges", "Link": "chg_agr_fk",
  "Scope": "to_bill", "Marks": "chg_inv_fk", "Nonzero": "ivl_quantity", "Values": {"ivl_quantity": "$chg_quantity", "ivl_price": "$chg_price"}}]}
```

The view `to_bill` leaves out what is on a document that counts, what is left out and what has a share of 0.

### Keep a history of a number

`Trends` writes down how a number of each record goes up and down, with the reason, such as what a subscription brings in each month:

```json
"Trends": {"agreement_steps": {
  "Of": "ags_agr_fk", "Day": "ags_day", "Kind": "ags_kind", "Before": "ags_before", "After": "ags_after", "Change": "ags_change",
  "Value": "agr_monthly", "Start": "agr_start",
  "New": "New", "Again": "Started again", "More": "More", "Less": "Less", "Stopped": "Ended",
  "Ends": {"paused": "Paused"}, "Causes": {"agr_risen": "Price rise"}}
}
```

Every save that changes the number adds one record on that day, also when the change was agreed for a later day, and nobody can edit them. The changes add up to the total of today, and those of a month say how it came from the month before. `Ends` gives another reason while the record is in a view, and `Causes` one for a field that changed in the same save. With a number in the currency of the record in `Own`, and a field for it in `Kept`, a change that comes only from the exchange rate gets the reason in `Rate`. Records from before you add this get a first step on the day in `Start`.

### Offer a choice with a default

`"Optional": ["pay_bnk_fk"]` lets a caller leave an input of an action empty. In an action that changes its own record, `null` empties a field that can be empty, and so does a form that suggested the current value. `"Choices": {"pay_bnk_fk": {"First": true}}` offers all records and starts with the first.

### Set values with rules

These settings belong to a field in registry.json.

- `"derived": true` makes a field that only the application writes. People and API clients can read it, and an attempt to set it is refused.
- `from` can list several sources, such as `"sol_prd_fk.prd_tax_fk, sor_acc_fk.acc_tax_fk"`. The first one with a value wins.
- `"within": ["bil_sup_fk"]` makes a value unique among the records that share another one, such as an invoice number per supplier. With `refusal`, the second one gets that text instead of the general one.

Add `data-copied` to a new form whose lines are filled in already, such as a copy of a plan, and it shows its amounts from the start.

In a page, `data-live` on an input of a `data-calculate` form keeps it equal to what the server works out while someone types, such as a due date that follows the payment terms.

In the lines of a `Create`, `"Net": ["jln_debit", "jln_credit"]` keeps only the difference of two amounts, `"-$crl_amount"` turns an amount around, and `"Filled": true` leaves out a document that would have no lines. `"Nothing": "No paid payslip counts in this time."` next to it refuses the action with that message when nothing is made at all.

### Set rules for a link

These settings belong to a field that refers to another record, except `apart`.

- `"fits": "places"` accepts only records in that view of the other resource, and offers only those in forms and searches. Links that were saved before keep working. With `"outlives": true` next to it, a workflow may also use one that no longer fits, such as the cost center of an old order when it is delivered. What a person chooses, in a form or an action, still has to fit.
- `"differs": "trf_whs_from_fk"` refuses the record that the other field already names, such as a transfer to the warehouse it starts from. With the id of the record itself, such as `"differs": "iss_id"`, a record cannot name itself. An action that offers `Choices` leaves it out.
- `"apart": "pye_until"` belongs to the first day of a record and names its last one. The server then refuses a record that covers a day of another one, such as two years that overlap.
- `"unless": "tim_iss_fk"` asks for this optional field or the other one, such as hours on a project or on an issue. Without either, the server refuses the record.
- `"common": true` next to [`agrees`](#keep-linked-values-together) also accepts a record without that value. With `"agrees": {"sol_acc_fk": "prd_acc_fk"}`, a product that belongs to one customer goes only on orders of that customer, and a product of nobody goes on every order. It is judged again when the change is complete, so the customer of an order cannot change while its lines need the one before.
- `"fixed": "prb_ins_fk"` keeps a value as it was made once that other field has a value, such as the rejected units of a problem that came from an inspection. Actions and rules can still change it.
- `"rests": "prd_onhand"` keeps a value as it is until that amount of the record is zero, such as the owner of goods that are in stock. It works for any field, not only for links.
- `"loose": true` says that the link is a habit. When two records link to the same kind of record, such as a delivery and its order to a customer, the server refuses them if they name different ones. The usual supplier of a product is loose, so a price or a problem can name another supplier. Forms follow the same rule: once a customer is chosen, they offer only the orders of that customer.
- `"cleared": true` lets people remove a document line that this optional link refers to. The link becomes empty and the record stays.

A link can also follow other fields. This one names the stock record of a product in a warehouse:

```json
{"name": "mov_bin_fk", "derived": true, "infer": {"match": {"bin_prd_fk": "mov_prd_fk", "bin_whs_fk": "mov_whs_fk"}, "always": true}}
```

With `always`, every write finds the record that matches and adds it when there is none. Totals such as `sum(mov_in)` then work per product and warehouse. `"if": "sol_stocked"` names a yes/no field, and an optional link stays empty while that is no.

A number that somebody types or scans can name a record too, such as the number of a gift card:

```json
{"name": "crd_name", "type": "string", "unique": true, "bare": true, "default": "$code"},
{"name": "pay_card", "type": "string", "optional": true, "bare": true},
{"name": "pay_crd_fk", "derived": true, "optional": true, "infer": {"match": {"crd_name": "pay_card"}, "always": true, "look": true, "still": true}}
```

`bare` keeps a code in capitals and without spaces and dashes, so it is found however it is written. The default `$code` makes one of twelve signs that nobody can guess, and an action can set it with `"Set": {"crd_name": "$code"}`. The person who types the number does not need the right to read the cards.

`"look": true` next to `always` looks for a match and adds nothing. The link stays empty when there is none. While it is empty it looks again at every write, so a promise that is agreed later still gets on a record that is open. Add `"still": true` when it may only look again after a value it matches on changes. A customer who joins a scheme later then does not turn up on a sale that was paid before. This finds the promise of a service level for a priority:

```json
{"name": "iss_svt_fk", "derived": true, "optional": true, "infer": {"match": {"svt_svl_fk": "iss_svl_fk", "svt_priority": "iss_priority"}, "always": true, "look": true}}
```

A date can end after a number of months, such as a warranty: `"ends": {"from": "eqp_sold", "months": "eqp_months"}`.

`"Named": "{bin_prd_fk} in {bin_whs_fk}"` in `Presentation` puts a title together from fields for records without a name of their own. With nothing between the fields, as in `"{cpm_led_fk}{cpm_con_fk}"`, the first one that is filled in is the title.

### Reach a state in more than one way

`Via` in a lifecycle names the action that may move a record to a state. Give it a list when several may: `"Via": {"Paid": ["collect_invoice", "credit_invoice"]}`.

### Keep a record editable in part

A lifecycle freezes a record outside its `Editable` states. `Partly` names states in between, where people still edit every field that is not in `Frozen`. An asset in use can get a new serial number, while its cost and its owner only change with an action.

In a page, `editable` is true for such a record, and `{{if fixed "assets" .ast_id "ast_price"}}` tells whether one field is closed there, so a form can leave it out.

An action that asks for a frozen field in its `Inputs` may change it, such as the number of an invoice that a supplier sends later. The page and the API still refuse it everywhere else.

### Ask why before a record changes state

A transition can require a value, note when it happened, and clean up when the record leaves the state again:

```json
"Transitions": [{"Resource": "opportunities", "Key": "stage", "Value": "closedLost",
  "Stamp": "lostAt", "Require": "lossReason", "Clears": ["lossReason", "lostTo"]}]
```

The rule holds for every client. To ask for the reason in a page, put `data-ask="lose_deal-12"` on the option of a `data-submit` list. Choosing it then opens the form with that id instead of saving. On a board, `data-ask="lose_deal"` on a `data-lane` opens the dropped record with its own form. When the step depends on where the card came from, name them all, as in `data-ask="take_problem reopen_problem"`. The first one that the record can take opens. A card can carry values of its own: `data-also="id=12&line=3"` on it goes along with the lane it lands in. Put `data-rail` on the element that scrolls when the lanes are not directly inside it, such as the cells of a table.

[The ERP](https://github.com/ckluis/binnenkern-erp) uses `Via` for orders, invoices, credit notes, bills, payments and its journal.

## Template data

The framework loads URL parameters into each view and resolves schema links before rendering. Request helpers include `rows`, `where`, `scope`, `field`, `activity`, `query`, `total` and `probability`. Fieldwork defines its filters in app.json. The generic record-form component derives its inputs from the registry. Collection routes may use either pages/books.html or pages/books/index.html. A detail page uses pages/books/[id].html. Set data-region on a container to make it a refresh boundary. A region outside the live part of the page, such as a count in the navigation, is refreshed with it. `sum` adds up amounts and `difference` subtracts them, both without rounding noise, so a page can compare the result. `average` leaves out records without a value, and `share 3 5` gives 3 of 8 as a whole percentage. `linked "issues/12"` returns the title, number and address of any record, or nothing when the caller may not read it. A form that leaves a choice empty gets the usual value of a new record, from the linked record or the default. Unknown writes, invalid relationships and stale revisions fail on the server.

## What drives what

| Input | Derived behavior |
| --- | --- |
| Table names such as `book_bok` | Field namespace, ID, version and default route |
| `bok_aut_fk` | Link to the unique `aut` resource, foreign key validation, SQL reference and component context |
| Label, description, type, limits, unit, aliases and enum | Write validation, help, OpenAPI, typed clients, MCP schema and money/date HTML |
| Privacy settings and identity | Reader projection of rows, fields, contracts, help and tools |
| `pages/<route>.html` and `pages/<route>/[id].html` | Collection and record routes |
| `components/<tag>.html` | Server-side component expansion on request |
| Version and app workflow | Conflict rejection, activity entries and atomic related writes |

Generate a starter with the new command and replace the registry, seed, pages and components as needed. There is no app switch statement. Supply a resource route override for irregular plurals. Otherwise the default is the table stem plus “s”. Each resource needs its three-letter table suffix, matching field prefixes and integer id/version columns. Descriptions are mandatory. A field's optional `key` names its short property in the seed and workspace snapshot. Public JSON APIs always use full field names.

Templates are trusted files built on Go html/template. Bind text as `{{bok_title}}`. Use `via="bok_aut_fk"` to pass a linked row to a child. Use explicit paths when two references point to the same table. A collection repeats an element marked `each="row" key="bok_id"`. The prototype supports these exact conventions, simple row blocks and component tags with a single via, select or record attribute. It is not a general HTML parser. The app manifest and registry load on startup.

## Clients

| Route | Behavior |
| --- | --- |
| GET /api/contract | Resolved resource definitions with relationships |
| GET /api/fields?q=phase | Search the field registry |
| GET /help | Human guide or JSON with Accept application/json |
| GET /openapi.json | Generated OpenAPI 3.1 contract |
| GET /client.ts | TypeScript record interfaces and list functions |
| GET or POST /api/{resource} | List or create |
| GET or PATCH /api/{resource}/{id} | Read or update with the latest prefixed version field |
| GET /api/snapshot and POST /api/batch | Optional editor API for external clients and all-or-nothing mutations |
| GET /api/revision | Current commit number |
| GET or POST /feedback | Role-filtered inbox, submission and editor decisions |
| POST /mcp | Stateless Streamable HTTP JSON-RPC, protocol 2025-06-18 |

A mobile client can use the same public contract. After checking the current revision, an example update for a fresh seed is

    curl -X PATCH http://127.0.0.1:8182/api/opportunities/100 \
      -H 'Content-Type: application/json' \
      -d '{"opp_version":1,"opp_nextStep":"Confirm terms"}'

### MCP

Connect an HTTP MCP client to `http://127.0.0.1:8182/mcp`. The endpoint supports initialize, notifications, ping, tools/list, tools/call, resources/list and resources/read. It responds with single JSON objects. There is no long-lived SSE channel. Run the read-only shell demonstration against an unauthenticated local demo using

    sh tests/mcp.sh http://127.0.0.1:8182

Tools include help and list/get per resource. Named users and editors can submit feedback. Generic create and update require editor access. Tools require the full canonical ID and version to update. The field guide and API contract are exposed as MCP resources. A model client is optional. The CRM speaks HTTP to Go and does not send records to an LLM.

### Access and storage

The default server binds to loopback and gives local callers editor privileges. Use fictional data. For an editor password, set `BINNENKERN_PASSWORD` and use HTTP Basic with the username demo. Set a distinct `BINNENKERN_READER_TOKEN` together with the password for read-only HTTP Bearer access. Optionally set `BINNENKERN_READER_OWNER=1` to restrict owned resources to owner 1. Resources without an owner are shared. Readers cannot access editor pages, snapshots, feedback, private fields or write tools. This is a local access model. For people with their own password, see [people who sign in](#people-who-sign-in-with-a-password).

The first write persists application state under `apps/<app>/.data/state.json` via atomic replacement. Run one process per app store. The seed uses illustrative dates. The new apps do not import older browser-only records. Export those from the previous workspace separately.

### Optional PostgreSQL

Use an empty development database. Set `BINNENKERN_DATABASE_URL` to its connection URL. Run once to create a fresh schema and seed it

    go run ./cmd/binnenkern -app apps/fieldwork -init-db

Then run the normal command with that environment variable still set. The initializer creates a dedicated bk_fieldwork schema with typed tables, primary keys, foreign keys, registry and revision metadata. It refuses to replace an existing schema. On subsequent starts the stored definition is read and physical column coverage checked. Schema evolution requires an explicit database migration. There is no automatic migration of the old crm schema.

The engine keeps small lists in memory and reads long ones from PostgreSQL when a request needs them, as [Operating envelopes](#operating-envelopes) explains. It validates a candidate state, and stores changed records and shared metadata in one transaction. PostgreSQL servers coordinate mutations through an application lock, then verify both catalog version and record revision. [Saves at the same moment share a transaction](#many-people-who-save-at-once). File mode assumes a single writer. External SQL updates are not streamed. Reports use SQL aggregates, ownership filters, foreign-key joins and a repeatable-read transaction checked against the loaded revision.

## Catalog-driven workspaces

Presentation maps a resource to Title, State, Value, Due and an ordered list of existing Views. State must be an enum. Value must be numeric. Due must be a date. The server validates references, projects records for the acting identity and builds filters, sorting, list summaries and board lanes from those same definitions. An application can add contextual HTML in `workspace/record.html`. Masked titles use a stable record number. The board groups the current page of up to 40 records. The heading totals all filtered records.

The rule of a view can use a field that a role does not see. Without that field the view would show the wrong records, and the right ones would tell what is in the field. So that role has no such view: there is no tab, `scope` and `tally` find nothing, and an old link says why and leads to the whole list. Saved lists, cards, reports, help and the assistant leave it out as well. Actions, locks and pickers keep to their own views, because the server checks those itself.

Quality assigns an existing view to an Owner role and supplies Label, Severity and Remedy. For example, Fieldwork’s pastClose references opportunities.risk. Its count and destination are shared across the sidebar, /api/quality, Help, the quality command and the guide tool’s quality section. A rule runs on the owner's visible records. Administrators can review all rules. Change the view once to change its meaning everywhere.

TimeZone accepts an IANA zone and defaults to that of the server, or UTC when it has none. FiscalStart is a month number and defaults to January. Fiscal years use the starting year. In New York with an April start, 2026-04-01T01:00:00Z is still 2025-Q4. Date-only fields retain their literal day. Report collections include grain and unit. For USD, read exactTotal and exactWeighted with a decimal-aware JSON decoder to preserve cents and hundredths of cents. Inputs still use the framework's numeric type.

## Verify

```sh
go run ./cmd/binnenkern verify -app apps/fieldwork
go run ./cmd/binnenkern verify -app apps/dispatch
go run ./cmd/binnenkern verify -app apps/reading
```

Verification runs reviewed checks and fixture examples, looks for missing operation topics and explicit tool tests, and tries every advertised term under each role with the default fixture identity ID. Role checks run against the selected catalog. Fixture examples read project files. A check can name one expected topic, a required tool and a forbidden alternative. Editors can exercise just the vocabulary with /api/checks?topics=1 or the run_checks MCP tool with topics set to true.

For a configured tenant, use the same resident row budget for verification and service startup. The following limit is illustrative.

```sh
go run ./cmd/binnenkern verify -app apps/fieldwork -ready -max-resident-rows 50000
```

With PostgreSQL, verification also looks at every stored record. It reads long lists a page at a time, while the servers go on working.

Readiness checks the database, explicit tenant, authentication, row budget and delivery state at the time of inspection. Use the platform endpoint on the running instance for worker health. Independent PostgreSQL edits and eligible actions use a row transaction with version checks and journal persistence. Other changes run as a workspace transaction. It validates the records it touched, the documents they belong to and the records that point at them. Capacity planning must include the resident model, projected records, history, workflow metadata and serialized writes.

    go test -race -count=1 -v ./...
    go vet ./...

### Save what every role may do

```sh
go run ./cmd/binnenkern rights -app my-app -save my-app/rights.txt
go run ./cmd/binnenkern rights -app my-app -compare my-app/rights.txt
```

`rights` writes one line for every page a role opens, every record it reads, creates or changes, every field it never sees and every action it runs. It adds what holds an action back, the states of each document and the dates that a closed period locks. The facts about a role come from the same rules its requests meet, so permissions that everyone gets are in the list of each role.

Keep the file next to the application. `-compare` prints a plus for what is new, a minus for what is gone, and exits with 1 when anything differs. A pull request that gives a role one more permission then shows that line. In Go, use `Engine.Rights` and `Engine.CompareRights`.

### Keep the API of your application the same

`binnenkern api -app my-app -save my-app/api.txt` writes down what programs can ask of an application and what they get. With `-compare` it says which changes would break them. [What stays the same](STABILITY.md#check-your-own-application) explains the list, how to announce that something will go, and what Binnenkern itself promises.

### Make deliberate mistakes

Rules are data, so the framework can break them one at a time and see whether anything notices:

```sh
go run ./cmd/binnenkern mistakes -app my-app -rights my-app/rights.txt
go test -c -o /tmp/my.test . && go run ./cmd/binnenkern mistakes -app my-app -only '^condition' -- /tmp/my.test -test.failfast
```

It takes away a condition of an action, a date from a lock, a frozen field, what a state requires or a whole workflow, and gives a role an action, a field or records it should not have. A mistake counts as noticed when the application refuses to start, when the saved list of rights differs, or when the command after `--` fails. The command runs in a copy of the folder that contains the application, without hidden files and without any `BINNENKERN_` setting, so it cannot reach your database. Your own files do not change.

Each missed mistake is printed, then the totals per kind. The exit code is 1 when something was missed. After a change, try only the rules that changed:

```sh
git show main:my-app/app.json > /tmp/before.json
go run ./cmd/binnenkern mistakes -app my-app -since /tmp/before.json -- /tmp/my.test
```

`-sample 40` picks forty, the same ones every time. `-list` only names them. `-workers` sets how many run at once.

The tests exercise the real Go handlers and HTML files without opening a listening port. See tests/VERIFICATION.md for boundaries.

## Feedback from the workspace

A resolved item has a review number. The original named reporter can confirm or reopen it from My feedback. The feedback tool and POST /feedback accept exactly three fields for this operation, for example `{"retest":7,"review":2,"outcome":"still_blocked"}`. A reopened item returns to accepted with its regression check intact. Each new resolution increments the review number, making previous replies stale. Use the returned ID and review in place of these examples.

```sh
go run ./cmd/binnenkern inbox -server "$BINNENKERN_URL"
go run ./cmd/binnenkern retry 7 -server "$BINNENKERN_URL"
go run ./cmd/binnenkern retest 7 2 fixed -server "$BINNENKERN_URL"
```

Open Feedback from a page or record panel. Choose a level and subject, then describe the problem and expected outcome. The app includes a page pattern such as `/opportunities/:id`. It excludes record IDs, query strings and record contents from automatic context. Text you enter is stored in the editor queue.

A form on every page offers only what that page is about: `feedbackNear .pagePath .route` gives the page, the fields and actions of its list, and the workflows. `feedbackTargets` alone gives every subject of the application, which can be thousands. Use that on a page of its own.

| Level | Source | Example target |
|---|---|---|
| Field | Registry | opp_amount |
| Component | HTML component files with optional ComponentLabels in app.json | activity-timeline |
| Page | File routes | /today |
| Workflow | FeedbackWorkflows in app.json | pipeline-review |
| Report | Visible reports | pipeline |
| Action | Visible actions | win_deal |

Named users and editors can discover permitted targets through GET /feedback/targets or the feedback_targets MCP tool. Submit through POST /feedback or the feedback MCP tool.

```json
{"level":"component","target":"opportunity-board","page":"/opportunities","message":"Filtering should bring the matching lane into view."}
```

The original field and message format still works. Field, action and report suggestions can publish a synonym on acceptance. Review feedback in the Field guide, GET /feedback or list_feedback. Decisions remain human actions. Reviewers can reclassify reports, preserve their original field and record a resolution. To resolve a report through POST /feedback, supply its ID and a description of the fix.

```json
{"id":12,"level":"component","target":"opportunity-board","status":"resolved","resolution":"Selecting a stage now shows only that lane."}
```

Fieldwork keeps unsaved activity drafts in memory for the lifetime of the current workspace document. Switching panel tabs or records preserves them. Saving or discarding clears the draft. Reloading or leaving the workspace clears in-memory drafts. Standalone record pages warn on navigation with an unsaved note.

Run `go test ./...` for the server and render checks. The optional `node --test tests/drafts.test.mjs` exercises the browser adapter using simulated form controls.

## Role workflows

Fieldwork adds customer success, forecasting and coaching to the file-based workspace. Existing workspaces keep their sales data. New optional attributes are unknown until entered. The file adapter derives task references on load and persists them on the next write.

- **Sales and coaching.** The first open task by due date and ID on a deal supplies the linked action. Existing independent manual instructions are preserved when they differ from the task. Clear them in Edit to adopt the earliest open task. Updating a linked next step also updates the task. Completing it advances the action or clears it. The table counts overdue tasks and treats logged calls as customer touches.
- **Customer success.** Edit the account to enter the success owner, ARR, next renewal, health assessment, reason and review date. The 90-day view includes today and day 90. Risk counts require an explicit at-risk assessment. Missing health, dates and ARR remain visible. The owner filter follows the account owner for customer success. Handoff acceptance is recorded for a named team member, separate from the sales owner. Historical wins can reuse an existing task. New wins generate a pending kickoff once.
- **Forecast.** Calendar-quarter tabs use remaining target dates for open deals and actual UTC timestamps for wins. Past-close exposure is listed separately. The all-date view includes overdue open deals. Commit and upside are rep-entered categories independent of stage weighting. Quarter targets are entered from Forecast. Undated wins stay out of prior-quarter comparisons. Reopening clears the current win timestamp. Winning again records the new time. The view compares the current records, not immutable finance snapshots. Cash collection has no source.
- **Help and assistants.** The guide matches configured workflow terms and field aliases. The MCP tools `help_goal` and `get_activity`, which only administrators have, also work over GET /help?mode=goal&q=... and GET /activity?resource=opportunities&id=100. The churn topic uses the same account scope as the portfolio. Unknown objectives offer an editable workflow request that requires submission. Use the standard feedback tool with workflow target unlisted. Over these addresses the activity comes with the notes of people, so it is for administrators. Pages show a role its own part. Named identities are configured separately below.

### PostgreSQL upgrades

Events, workflow runs and timers have their own table, `history`. The first start of this release moves them out of the registry row of an existing database, in one transaction. Only starting the server does this. Checks, evaluations and inspections refuse an older database and leave it unchanged. Take a backup and stop every server and reader of the earlier release first. One that still runs refuses requests after the move. There is no automatic way back, so a rollback restores the backup.

Earlier releases left a daily, weekly or monthly schedule that was finished as `Running` in PostgreSQL. After a restart in the same period it could run again on records that fitted only since then, such as a second draft invoice. This release closes those entries at its first start and does not run them again. A record that failed in such a run waits for the next period, so look at the page about schedules for failures and do those by hand. Drafts that an earlier release made twice stay. Check the invoices that schedules drafted in the last periods before you send them.

File-backed workspaces need no SQL. For an existing PostgreSQL installation of the previous Fieldwork registry, stop the server, take a database backup and run the following from the project root. The transaction rejects a different registry definition. A fresh database can use the normal initialization command.

```bash
psql "$BINNENKERN_DATABASE_URL" -X -f apps/fieldwork/migrations/001-roles.sql
```

## Shared reports and actions

In each app, registry.json defines typed fields, references, validation and probabilities. In app.json, Views supplies reusable conditions. Reports composes those conditions into named collections with totals, counts, weights and groups. Metrics can compare two totals by difference or percentage. A percentage with no denominator returns null. Actions declares allowed inputs, preconditions, effects and optional follow-up work. Restart after editing file-mode definitions. With a PostgreSQL catalog, these files only seed the initial definitions. Publish subsequent edits through Studio or the catalog CLI. HTML components and CSS are read from disk without a build step.

| Intent | HTTP | MCP |
|---|---|---|
| Inspect available definitions and schemas | GET /api/operations | describe_operations |
| Sales forecast | GET /api/reports/forecast?period=2026-Q4 | report_forecast |
| Owned open deals | GET /api/reports/pipeline | report_pipeline |
| Upcoming renewals | GET /api/reports/renewals | report_renewals |
| Accept a kickoff | POST /api/actions/accept_handoff | act_accept_handoff |
| Complete a task | POST /api/actions/complete_task | act_complete_task |
| Mark a deal won | POST /api/actions/win_deal | act_win_deal |
| Dispatch workload | GET /api/reports/shift | report_shift |

The Forecast page binds `{{with report "forecast"}}` once and passes its result to three components. The same named report accepts any period below. See /help in a browser, /help?mode=goal&q=win_deal as an editor, and /openapi.json for the permitted operations. JSON writes use the current record id and version, plus exactly the declared inputs. For example, dispatch takes `{"id":401,"version":1,"ord_tec_owner_fk":2}`. A stale version or ineligible record returns 409. Refresh before resubmitting.

### Report on a period

A period is one of these, in the API, in MCP and in the `period` parameter of a page:

| Period | Covers |
|---|---|
| `2026-11` | A month |
| `2026-Q4` | A quarter of the fiscal year that starts in `FiscalStart` |
| `2026` | A fiscal year |
| `2026-11-05..2026-12-04` | Any days, both included. Leave out one end to keep it open |
| `current`, `all` | This quarter, or everything |

`Date` in a collection names the date to filter on. It can sit on a linked record, such as `jln_jrn_fk.jrn_date` for the lines of a journal entry. A role then needs both resources. `"Offset": -1` reads the period before, and `"Until": true` reads everything up to the end of the period. Use the first for a comparison and the second for a balance:

```json
"balance": {"Description": "Balances on a date.", "Metrics": {}, "Collections": {
  "stand": {"Resource": "posting_lines", "Date": "jln_jrn_fk.jrn_date", "Until": true, "Sum": "jln_debit", "Less": "jln_credit", "Groups": ["jln_lac_fk"], "NetBy": ["jln_lac_fk"]}
}}
```

The answer has the first and last day in `from` and `until`. In a page, `report "balance" "2026-11"` asks for one period whatever the address says. `periods "month" 12` lists this month and the eleven before it, and also takes `quarter` or `year`. A negative number lists those that still come, the last one first. `prior`, `periodName` and `periodSpan` give the period before, its name and its days. `Less` and `NetBy` also work for quantities, such as units in and out of a warehouse. In a page, `.Of` reads the balance or the sum of one group: `($sets.units.Of .bin_id)`. `orderBy` sorts rows by a field, and a minus in front, as in `"-per_end"`, puts the highest first.

`yearBefore` gives the same period a year earlier, and `monthsOf` the months in a period, twelve at most, for a column each.

### Let people choose the number of a record

Records are numbered by themselves. Some numbers mean something, such as those of ledger accounts, where 6350 stands between rent and bank fees. `"chosen": true` on the `_id` field lets whoever adds a record give it, in a form, the API and MCP alike. Without one the next number after the highest follows. A number that is taken is refused with the name of the record that has it, and it never changes afterwards.

### Let people arrange a report

A bank, a parent company or a board often wants the same figures in an order of its own. `Arrangements` turns a document with lines into the layout of a report, so people build it without a developer:

```json
"Arrangements": {"layouts": {
  "Lines": "layout_lines", "Groups": "ledger",
  "Name": "lyl_name", "Kind": "lyl_kind", "From": "lyl_lac_fk", "Until": "lyl_lac_to_fk",
  "Kinds": {"Heading": "heading", "Accounts": "groups", "One amount": "sum", "Total": "total", "Result": "result", "Percentage": "share"},
  "Side": "lac_type", "Turned": ["Liability", "Equity", "Income"]
}}
```

`Groups` are the records the report groups by. A line with the meaning `groups` shows every one from `From` through `Until`, and `sum` adds them up. `total` is everything since the last heading or total, `result` everything above, and `share` the last total or result as a percentage of the first total. The values of `Side` in `Turned` count the other way around, so income and costs are both positive. What a total adds up is shown from the side of its first line, so debts among possessions are negative, and a result starts from the side of the first line of all. In a page, `arrange` takes the layout, a report, one of its collections, and the periods that each get a column. A list such as `monthsOf "2026"` gives a column to each of them, and an empty period none:

```html
{{$a := arrange "layouts" .lay_id "income" "now" "2026-11" (yearBefore "2026-11")}}
<tr><th></th>{{range $a.Periods}}<th>{{periodName .}}</th>{{end}}</tr>
{{range $a.Lines}}<tr><td>{{.Name}}</td>{{range .Amounts}}<td>{{exact "jln_debit" .}}</td>{{end}}</tr>{{end}}
```

A line has `Kind` with its meaning, `Name`, `Amounts`, and `Group` with the record when it is one. `Empty` tells for each column of a share that there is nothing to divide by. Show `$a.Missing` too: these have an amount and the same side as others in the layout, but no place in it. `$a.Twice` are counted more than once. Without those two a statement can be wrong and look right.

### Close a period

`Locks` in app.json closes a stretch of time for the whole app:

```json
"Locks": {"books": {
  "Resource": "periods", "Scope": "closed", "Date": "per_end",
  "Dates": ["jrn_date", "mov_date"],
  "Message": "The books are closed through {date}. Use a later date."
}}
```

Every `periods` record in the `closed` view closes all days through its `per_end`. A record with one of the `Dates` can then no longer be added on those days, moved into or out of them, or changed there. That holds for people, roles, actions, workflows and MCP alike, also for a role that cannot see the periods. If any step of an action is refused, nothing of the action is saved. Formulas still settle. `"Later": ["out_status"]` in the lock names fields that can change after that, such as the status of units that go back later.

Only days that are over can be closed, and closing goes forward. To undo it, let an action move the record out of the scope, starting with the last one. `closedThrough "books"` gives a page the last closed day. `$lastMonthEnd` is a default for the date of the next one.

### Let people shape their lists

A page with `source="orders"` keeps the whole state of its list in the address, so a list can be linked, saved and exported.

| Address | Effect |
| --- | --- |
| `where=sor_amount:gte:1000` | One condition. Repeat it for more. Different fields narrow the list, several `eq` values for one field widen it. |
| `where=1~sor_amount:gte:1000&where=1~sor_status:eq:Draft` | Conditions that begin with the same number, from 1 to 99, are a group, and one of them is enough. Several groups and the conditions without a number all have to hold. |
| `cols=sor_name,sor_amount` | The columns and their order. Without it the list shows `List` from `Presentation`. |
| `scope`, `q`, `sort` | A named view, a search and an order. `sort=sor_status,-sor_amount` sorts by several fields, the most important first. A linked record sorts by its name, a choice by its place among the choices. |
| `group=sor_status` | The list in groups, by a choice, a linked record, yes or no, the month of a date, or a field that holds several records, such as labels. |

The comparisons are `eq`, `not`, `gte`, `lte`, `gt`, `lt`, `has` for text and linked names, `in` for a period such as `2026-11` or `thisMonth`, and `missing` or `present`. A named view uses `eq`, `not`, `gte`, `lte`, `gt`, `lt`, `missing` and `present`, and its dates can move along with `today`, `in30days` or `last13days`. A condition that does not fit its field is refused with 422, because skipping it would show too many records. Programs use the same conditions, as in `GET /api/orders?where=sor_status:eq:Draft&limit=50`, and agents give them as `where` to a `list_` tool.

Templates build the controls from `listFields`, `activeFilters`, `columns`, `cell` and `keep`. `"quiet": true` on a field keeps it out of `listFields`, for values that only rules and pages use. A plain form with `filter`, `op` and `value` also works without a script. The framework turns it into a `where`. With `either`, the place of a condition in the address counted from 0, the new condition joins that one in a group. `activeFilters` gives that place as `at`, and `or` for a condition that follows another one of its group. A button with `data-either="{{.at}}"` that opens the popover of the filters fills in every `either` field in it, and gives the popover `data-joins`.

**Widths.** A table with `data-widths="orders"` lets people drag the edge of each head that has a `data-name`. The arrow keys work on the edge too, and two clicks give the usual width back. The browser keeps the widths for that table by the names of the columns, so they also hold with other columns or another order.

**On a phone.** A table with `data-cards="NAME"` shows each row as a card on a narrow screen, so that nobody has to scroll sideways. Each table on a page needs a name of its own. The first line of a card has the number and the state, the second the heading and the amount, and the other values follow with the names of their columns. Empty values stay away. The heads of the columns say where each value goes, and `columns` knows it:

```html
<table data-widths="{{.route}}" data-cards="{{.route}}"><thead><tr><th data-card="number">Number</th>
{{range columns .route}}<th data-name="{{.name}}" data-card="{{.card}}" data-place="{{.place}}">{{.label}}</th>{{end}}</tr></thead>
```

`First` in `Presentation` names the columns that come first, such as `["inv_name", "inv_acc_fk", "inv_status", "inv_balance", "inv_due"]`. The first of them is the heading, the first choice is the state, and the first number is the amount. Without `First` they are `Title`, `Party`, `State`, `Value` and `Due`, and a list without a `Title` takes its first text as the heading. `First` shows no columns that are not in the list. In a table without `data-card` the first column is the heading.

Checkboxes with `data-pick`, links and folded lines keep working. A row with `data-edits` gets a pencil, which gives each value that can change a pencil of its own, also those that are empty. An element with the class `nil` counts as empty. For a screen reader the table stays a table. `--bk-card-edge` is the space at both sides.

**A calendar.** `onCalendar .route` tells whether a list has a day that people see, and `listCalendar .route .allRows` gives a month of it, or the one in `month`. `Day` and `Until` in `Presentation` name the first and the last day of a record. Without them it goes by `Due`, or by the first day in `List`. People can pick another day with `day`. A card also has `about`, the `Party` of the record. A record moves to another day only where `Inline` lets people change that field.

**Groups and orders.** `groups .route .rows .allRows` divides the rows of a page. Each group has `field`, `key`, `label`, `count`, its `rows` on this page, and `all` for its totals. `all` also has the records of the group on other pages, so `total .all "sor_amount"` is right for the whole group. In a field with `many`, a row stands in the group of each record it holds. That list has no pages: each group shows its first 50 rows, and `more` is the address of all of them when there are more. A list without groups gives one group with an empty `field`, so one loop serves both:

```html
{{range $group := groups "orders" .rows .allRows}}<tbody {{if .field}}data-group="{{.key}}"{{end}}>
{{if .field}}<tr><th colspan="9"><button type="button" data-fold>{{.label}}</button> {{.count}} · {{show "sor_amount" (total .all "sor_amount")}}</th></tr>{{end}}
{{range .rows}}…{{end}}</tbody>{{end}}
```

`data-fold` folds a group and remembers it in the tab. The style hides the other rows of `[data-folded]`. Folded rows are never selected. `groupBy .route` lists the fields that can group, `sorting .route` the fields of the order now, each with the address that turns it around and the one that leaves it out. `sortedBy "sor_name"` gives the head of a column its `href` and `also`, the address that keeps the other fields. Put that in `data-also`, and a click with Shift uses it.

**Long menus.** An `<input type="search" data-narrow>` in a popover hides the elements with `data-entry="LABEL"` that do not match. Enter opens the first that does.

**Files.** `/export/orders` takes the same address and returns CSV with the same rows and columns. A role gets only its own records and fields, private fields stay out, and text that a spreadsheet would run as a formula is quoted.

**Saved views.** Point `SavedViews` in app.json to a resource with a name, page, query, owner and two yes/no fields. People then save a list through `POST /views`, for themselves or for everyone. `savedViews` lists what the caller may open. A shared list that sorts or narrows by a field the caller does not see is left out, and so is a hidden column. Give no role access to that resource, since it also holds private views.

```json
"SavedViews": {"Resource": "saved_views", "Name": "viw_name", "Page": "viw_page", "Query": "viw_query",
  "Owner": "viw_usr_fk", "Shared": "viw_shared", "Removed": "viw_removed"}
```

**Several records at once.** Add `"Batch": true` to an action, and `POST /api/actions/NAME/each` runs it on up to 200 records:

```json
{"rows": [{"id": 4, "version": 2}, {"id": 7, "version": 1}], "pay_date": "2026-12-21", "pay_reference": "RUN-21"}
```

Each record is its own decision with its own version check, so one that no longer fits does not stop the rest. The answer lists `done` and `failed`, with a reason for each refusal. An input with a `Suggest` that you leave out gets the suggestion of each record, such as its own balance. `"Assumes": true` does the same when the action runs on one record, for optional inputs that an API client or the assistant leaves out. Lines go in full. A text that must be unique ends with the number of its record. Because of the versions, sending the same request again does nothing twice, also without an idempotency key.

In a page, put the rows in `data-collection`, give each checkbox `data-pick`, `value="ID:VERSION"` and `data-runs="{{runs .route .id}}"`, and add a form with `data-each="NAME"` for each entry of `batches`. An element with `data-when="NAME"` shows when that action fits a selected row. An input with `Choices` works here when they are a view alone, the same for every row. The entry then has them in `choices`.

**The same value for several records.** `POST /api/ROUTE/each` with `{"rows": [...], "values": {"tsk_usr_owner_fk": 4}}` changes fields instead of running an action, under the same rules and with the same answer. `null` empties a field. It needs the right to edit the record kind. Values that must be unique are refused, and so are choices that need an action. In a page, `data-when="-change"` and `data-each="-change"` mark the button and the form, `changes .route` lists the fields, `data-change-field="ROUTE"` goes on the select and `data-change-value` on an empty element that receives the right input.

### Take a change back

After a change in place, on several rows, on a board or on a timeline, the message has *Undo*. Command or Control with Z does the same, one change after the other, and with Shift the change is made again. This works by itself in every page with `live.js`. Each record gets back what it had, also in the fields that followed by themselves. When somebody gave a field another value since then, that record stays as it is and the message says so. Taking back is a change like any other: it needs the same rights, runs the same checks and stands in the history. What an automation did in the meantime, such as sending an email, stays done. A form with lines, and an action, have no such button. A form for an action can name the fields that take its step back in `data-undo`, such as `data-undo="do=open"`.

Programs can use it too. With the header `X-Undo: yes`, the answer to `POST /actions/ROUTE/ID` and `POST /api/ROUTE/each` has `undo`, with a `route` and `rows`. Send `{"undo": rows}` to `POST /api/ROUTE/each` to take the change back.

### Start a form with what counts

`Short` in `Presentation` names the fields a new record starts with:

```json
"Presentation": {"opportunities": {"Short": ["opp_name", "opp_acc_fk", "opp_amount", "opp_closeDate"]}}
```

`formParts .route .id` gives the parts of the form, each with its `Fields` and `More`. The first part has the fields of `Short`, what the address fills in, and own fields. The second has the rest, usually in a closed `<details>`. When a hidden field needs attention, the framework opens it. An existing record has one part with everything. The app refuses to start when a field that every record needs, and that has no default, is not in `Short`.

### Keep a few buttons in sight

Put `data-keep="2"` on the element around the buttons of a record. The next step, which is the button with the class `primary`, and two others stay in sight. The rest moves under More. When several buttons can be the next step, for example taking materials and logging hours, mark them with `data-step`. All of them stay in sight and take the places of the others, so that nobody has to look for their next step. `data-rare` on a button, for example for Cancel, sends it there first, and `data-stay` keeps it out of this. Give the page its own `<div popover data-more>` with a button to decide yourself where the menu is. Without a script all buttons show.

### Answer a dead end

A wrong address, a record that is gone, a page a role has not got, a filter that does not fit or a fault: in a browser each of them shows `pages/problem.html` with the right status. Programs still get plain text or JSON. `problem` describes what happened:

| Name | Meaning |
| --- | --- |
| `kind` | `missing`, `closed`, `refused` or `broken` |
| `code`, `text` | The status, and what the framework said about it. A fault says nothing here, except while you develop. |
| `record`, `id`, `list` | The kind of record in the address, its number, and the list when the role can open it |
| `back` | The same address without filters |
| `title`, `facts`, `others` | When the role may read the record and has no page for it: its title, its fields with `label` and `value`, and other pages of the role that show it |

Nobody learns whether a record exists that they cannot see. Without `problem.html` the framework has a plain page of its own, and so does somebody who is not signed in. An application with this page no longer shows the plain workspace of the framework for its own pages that a role has not got.

### Follow light and dark

Set `color-scheme: light dark` on `:root` and give each color two values with `light-dark()`. The dialogs and sign-in pages of the framework then turn dark as well. Buttons with `data-theme-choice="light"`, `"dark"` and `""` let people choose for their browser. The choice comes back as `data-theme` on `<html>` before the page shows, so nothing flashes:

```css
:root{color-scheme:light dark}
:root[data-theme=light]{color-scheme:light}
:root[data-theme=dark]{color-scheme:dark}
```

### Let people edit where they read

Name the fields in `Presentation`, and people change them in a list or on a record without opening a form:

```json
"Presentation": {"opportunities": {
  "Inline": ["opp_name", "opp_stage", "opp_amount", "opp_usr_owner_fk"],
  "Asks": {"opp_stage": {"closedLost": "lose_deal"}}
}}
```

`edits .route .id` gives the fields that this person may change on this record now. Put them on a row or on a `dl`, and say where each value is:

```html
<tr data-key="{{opp_id}}" data-for="opportunities/{{opp_id}}" data-edits="{{edits "opportunities" .opp_id}}">
<dl data-for="opportunities/{{opp_id}}" data-edits="{{edits "opportunities" .opp_id}}">
  <dt>Value</dt><dd data-name="opp_amount">{{opp_amount}} <button data-edit-field aria-label="Edit value">Edit</button></dd></dl>
```

In a table, `data-name` goes on the head of the column. A pencil shows with the pointer, and E edits the row that has the focus. The right arrow goes from the row to its first value, the arrows go on from cell to cell, and Enter edits the cell. Enter saves, Escape stops, Tab saves and goes to the next field, and leaving the field saves too. The server picks the control, checks the value and refuses a version that is no longer the current one, so a wrong value stays open with the reason under it.

When a colleague saved the record in the meantime and changed something else, both changes stand. When they changed the same value, the person sees that value and chooses between the two.

`Asks` names the action for a choice that needs more, such as a reason. Choosing it opens the form of that action. The action has to set the field to that value.

### Show who changed what

Every save adds an entry to the activity of the record: who, when, and each field with its old and new value. Actions, lines and documents that a flow makes are in it as well. `activity .route .id` returns the entries, the newest first, together with those of records that point at this one.

```html
{{range activity .route .id}}<p>{{.who}} {{.text}} {{range .changes}}{{.label}}: {{.from}} to {{.to}}{{end}}</p>{{end}}
```

A role reads the entries of the records it sees, with the fields it sees. Notes and calls that people write are for administrators and for the roles that name the record under `Notes` in their policy, such as `"Notes": ["accounts", "opportunities"]`. Such a role adds them with a form to `/actions/accounts/7` (`_action` is `note`, `_type` is `Note` or `Call`, `_text` is what happened) and reads what others wrote on these records. In a page, `may "note" "accounts"` tells whether to show the form. Personal, restricted and declared text fields are named without their values. Erasing a person clears the values in the entries along with the text.

### Look through the changes of all records

`allChanges` is the same for every list together: who changed which field of which record, from what to what, the newest first. An administrator has it, and a role with `"Changes": true` in its policy. `readsChanges` tells whether the reader does, so that a menu can leave the page out. What somebody looks for stands in the address of the page:

| In the address | Looks for |
| --- | --- |
| `of=accounts` | one list, with the lines of its records |
| `id=7` | one record of that list, with the ones that were merged into it |
| `field=acc_name` | one field of that list or of its lines |
| `by=3`, `by=auto` | what one person changed, or what happened by itself |
| `from=2026-12-01`, `until=2026-12-31` | days in the time zone of the company |
| `words=oak table` | all these words in the name, the number, the field or the values |

```html
{{with allChanges}}{{range .entries}}<p>{{.who}} {{.number}} {{range .changes}}{{.label}}: {{.from}} to {{.to}}{{end}}</p>{{end}}
{{with .older}}<a href="/changes?{{.}}">Earlier changes</a>{{end}}{{end}}
```

It also gives `lists`, `fields` and `people` to choose from, `newest` with the address of the first page, and `wrong` when the address asks for something that is not there. A page reads about 200,000 events at most, and 40,000 when it looks for words, so with rare words it can be empty and still have an `older`.

`GET /api/record-changes` takes the same words and answers with `entries` and `next`. Pass `next` on as `before` for what came earlier. It is a place in the whole history, so a role can tell from it about how many events there are. With `format=csv` it gives a file with one line for each field, 10,000 lines or a little more, and `X-Next` in the head of the answer when there is more.

The rules are those of the activity. A role finds only records it sees now and fields it sees, also when it searches. A personal, restricted or declared text field is named without its value, and no search finds the value. What was erased or has expired stays away. Notes, calls and conversations are not in it. An administrator also reads what happened to a record that is gone. Support does not open it.

### Let an administrator add fields

A business wants to know things that you did not think of. Say which records may have fields of their own, and what such a field may link to:

```json
"OwnFields": {"Resources": ["accounts", "orders"], "Links": ["users", "contacts"]}
```

An administrator now adds fields without a new version of the application: text, long text, number, amount, date, yes or no, choice, link, email address, phone number, web address and calculation. A field is a column of its own with a name such as `acc_x_tier`, so filters, sorting, exports, imports, the API, inline editing and the activity treat it like any other. It stays when you publish your next version or go back to an earlier one.

Your pages show these fields once you put them there. `ownFields .route` returns the groups with their fields, for this role:

```html
{{range ownFields .route}}<h4>{{or .name "More"}}</h4><dl>{{range .fields}}
  <dt>{{.Label}}</dt><dd>{{cell . $record}}</dd>{{end}}</dl>{{end}}
```

In a form, `takes .route .id $field` tells whether this person may fill it in, and `choices $field $value` gives the choices that are open, with the one the record has. `$field.Own` holds `Kind`, `Required`, `Listed` and `Printed`.

`ownList .route` has everything for a settings page, and is empty for people who are not an administrator. The page sends its changes to `/api/own-fields`:

| `op` | What it does |
|---|---|
| `add` | Needs `resource`, `kind` and `label`. Also takes `description`, `group`, `choices`, `to` for a link, and `formula` with `result` for a calculation. |
| `change` | Changes what you send of the field in `field`. Give a choice as `{"name": "Gold", "was": "Top"}` to rename it on every record. |
| `order` | Puts the names in `fields` first, in that order. |
| `archive`, `restore` | Takes a field away from everybody and keeps the values, or brings it back. |
| `delete` | Drops an archived field with its values. Send its label as `sure`. |

- **Needed** (`required`) asks people and imports for a value. Records that a flow makes and records that were there before still save without it.
- **Needed when** (`when`) asks for a value only while other fields of the record have certain values, such as `[{"field": "acc_x_region", "op": "eq", "values": ["Overseas"]}]`. The tests are those of automations. All of them have to hold, or one of them with `any`.
- **Depends on** (`depends` with `allows`) limits a choice by another choice: `{"North": ["Oslo"], "South": ["Rome", "Lima"]}`. A value that goes with nothing the other field has is refused.
- **Lowest and highest** (`lowest`, `highest`) are the limits of a number or an amount.
- **Differs for every record** (`unique`) refuses a value that another record has, also when two people save at the same moment. It works for texts, numbers and links.
- **Some roles only** (`limited` with `seen`, `guarded` with `changed`) holds in every way in. A calculation is hidden by itself from roles that do not see everything that goes into it.
- **Stays open** (`late`) leaves the field open when the rest of a document is fixed.
- **Personal** keeps values out of the history, away from the assistant and other agents, and clears them when you erase a person. It can’t change later.

The server keeps these rules in every way in. To show them while somebody types, put `data-rules` with the name of the list on the input, and `data-rules-of` with the number of the record. `ownrules.js` then asks `POST /query/rules` which fields are needed and which choices are left. `asks .route .id $field` tells how a field starts: `must`, `live` when it follows another field, the `choices` that are left, and in `first` the field to fill in before. On the settings page, `ownRules .route $name` has the rules of a field and everything they can be made of. The ERP shows how in `own-rules.html`.

**Lines of documents.** Name the lines in `Resources` as well, such as `order_lines`, and an administrator adds fields to them, such as an engraving. Such a field shows in `presentation "order_lines"` before the amount, so a table of lines picks it up, and it goes along when one document is made from another. `/export/orders?_lines=order_lines` gives a file with one row for each line, and the report builder can group and add up by it. `lineParent "order_lines"` names the document.

A calculation such as `[Total] / 2` is in the currency of the record. Where it does not work out, it is empty, and the record still saves. A list has room for 60 of these fields, counting the archived ones. Renaming a choice changes at most 200,000 records at once. Every company has the same fields, and the first one manages them.

### Let an administrator add lists

A business also keeps track of things you have no page for, such as vehicles or contracts. `Lists` lets an administrator add them while the application runs:

```json
"OwnFields": {"Resources": ["accounts", "orders"], "Links": ["users", "contacts"],
  "Lists": {"Places": ["Sales", "Finance"], "Icons": ["truck", "note"]}}
```

`Places` are the headings of your menu that such a list can go under, and `Icons` the pictures you have for it. Both can stay empty.

A list is a resource like any other, with a name such as `x_vehicles`. The API, MCP, search, filters, groups, import, export, files, discussions, activity and the schemas know it at once, on every server. It starts with a name, whether it is in use and, when the application has people, an owner. The administrator adds the other fields, and can link lists to your records and back. These names always start with `x_`, so your next version never brings the same.

You draw all lists with two pages, `pages/_list/index.html` and `pages/_list/[id].html`. The framework puts the name of the list where `:list` stands:

```html
<main id="content" source=":list" record=":id" live>
  <h1>{{code .route}}-{{.id}} {{recordTitle .route .id}}</h1>{{$record := .}}
  {{range recordParts .route}}<h2>{{or .name "Details"}}</h2><dl>{{range .fields}}
    <dt>{{.Label}}</dt><dd>{{cell . $record}}</dd>{{end}}</dl>{{end}}
</main>
```

| Function | What it gives |
|---|---|
| `menuLists` | The lists this person can open, each with `href`, `name`, `one`, `icon` and `place`. `menuLists "Sales"` gives those under one heading, and `menuLists ""` those without. |
| `linkedHere .route .id` | The records that point at this one through an added link, by list: `name`, `rows` with `number`, `title` and `href`, `total`, `all` for the address with all of them and `add` for a new one. |
| `code .route` | What the numbers of a list start with, such as `VEH`. Use it instead of `prefix` where people read the number. |
| `ownLists` | Everything for a settings page. Empty for people who are not an administrator. |

The settings page sends its changes to `/api/own-lists`:

| `op` | What it does |
|---|---|
| `add` | Needs `name`. Also takes `one`, `code`, `about`, `icon`, `place`, `shared` and `roles`. |
| `change` | Changes what you send of the list in `list`. |
| `order` | Puts the names in `lists` first, in that order. |
| `archive`, `restore` | Takes a list away from everybody and keeps its records, or brings it back. |
| `delete` | Drops an archived list that never had a record. |

**A board or a calendar.** With a choice, a yes or no, or a link among its fields, a list can also show as a board, and with a date as a calendar. The administrator says how it opens with `opens` (`list`, `board` or `calendar`), `lanes` for the field that divides the board, and `day` with an optional `until` for the first and the last day in the calendar. People switch with `?mode=board`, `?mode=calendar` or `?mode=list` in the address, and pick another field with `group` or `day`. Filters, search and saved views work in all three.

`listMode .route` gives a page the `mode` to show now and the `modes` there are, each with `name`, `href` and `active`. It is empty for the lists of the application. The other two take the rows of the page:

| Function | What it gives |
|---|---|
| `listBoard .route .allRows` | `lanes` with `label`, `count`, the first 60 `cards`, `more` for the address with all of them, `add` for a new record in this lane, and `put`. Every open choice has a lane, also an empty one. A link divides a board while it points at a list of 30 records at most. |
| `listCalendar .route .allRows` | `month`, `weeks` with `days` and their `cards`, the addresses `before`, `after` and `now`, and how many records are `undated`. A card that lasts several days is on each of them, with `begins`, `ends` and `shows` where its name belongs. An empty card keeps a line free. |

Put `keys` in `data-keys` around it and `put` in `data-put` on each lane or day, and make the cards with `moves` draggable. Dragging then saves, with a way back. For a record with a last day, `data-put-also` names that field, `data-until` has its value and `data-length` the days between, so that it stays as long as it was. The ERP has both in `own-board.html` and `own-calendar.html`.

`roles` says who works with it, such as `{"sales": "write", "support": "read", "rep": "own"}`. With `own`, people see and change only the records they own. Everybody else does not see the list. With several companies each one has records of its own, unless the list is `shared`. That can’t change later.

### Let the framework draw the pages of a list

Not every list deserves a page of its own. Name such lists in `Drawn`, and the framework draws them:

```json
"Drawn": ["technicians", "arrivals"]
```

Each gets three pages at once. `/technicians` is the list, with search, views, sorting, filters and buttons for several records together. `/technicians/1` is the record, with its fields, lines, files, discussion, activity and the records of other lists that link to it. `/technicians?new=yes` and `/technicians/1?edit=yes` are the form, with an editor for lines that adds up while somebody types. Files and discussions show when the application has them.

The record has a button for each action the person can take now, with a form for what the action asks: values, choices, amounts per line and records to tie. The buttons of automations stand next to them. Roles reach these pages through `Pages`, `Create` and `Edit` like any other page, and see the fields and actions they have.

`Presentation` decides what shows. `List` names the columns, `Columns` or `Short` the fields of the form next to those that every record needs, `Actions` the order of the buttons, and `State`, `Totals` and `Value` what the record shows besides its form.

A list with a page file cannot be in `Drawn`, and neither can lines, the bookkeeping of the framework, or a list with one record from `Singles`. The application refuses to start then and names the list. To draw a page yourself, add the file and take the name out.

You can change a part without giving up the rest:

- Set colors on `:root` with `--drawn-brand`, `--drawn-fill`, `--drawn-ink`, `--drawn-dim`, `--drawn-edge`, `--drawn-soft`, `--drawn-page` and `--drawn-round`. The style sheet of your own frame does that.
- Put your own menu and head around the pages with `pages/_drawn/index.html` and `pages/_drawn/[id].html`, where `:list` stands for the name of the list. Load `/drawn.css` there, and use `<drawn-list></drawn-list>` and `<drawn-record></drawn-record>` for the content.
- Replace one part with a component of the same name: `drawn-menu`, `drawn-list`, `drawn-selection`, `drawn-record`, `drawn-actions`, `drawn-form`, `drawn-field`, `drawn-value` or `drawn-line`.

| Function | What it gives |
|---|---|
| `drawnLists` | `name` of the application, and in `lists` the drawn lists this person can open, with `route`, `name` and `current`. |
| `drawnFields .route` | The parts of a record with their `fields`, like `recordParts`, with the amounts and states that the list shows. |
| `drawnForm .route .id` | The parts of the form. |
| `drawnColumns "order_lines"` | The fields of a line. |
| `connected .route .id` | The records of other lists that point at this one, in the shape of `linkedHere`, with the address of a new one in `add`. |

Relay draws its technicians this way. The ERP keeps its own frame around 18 lists, such as arrivals and finished goods.

### Offer add-ons

An add-on is a set of lists and fields that somebody made ready, in one JSON file. Put the ones you ship in the folder `addons` of your application. They are in the catalogue at once, and an administrator can put other files next to them while it runs.

```json
{"addon": "vehicles", "name": "Vehicles", "version": 1, "author": "Fieldwork", "about": "Cars and vans with their checks.",
 "lists": [{"key": "vehicles", "name": "Vehicles", "place": "Sales", "roles": {"sales": "write"}, "lanes": "state"}],
 "fields": [
  {"key": "plate", "on": "vehicles", "label": "Number plate", "kind": "text", "unique": true},
  {"key": "state", "on": "vehicles", "label": "State", "kind": "choice", "choices": ["On the road", "In the garage"]},
  {"key": "van", "on": "accounts", "label": "Usual van", "kind": "link", "to": "vehicles"}]}
```

A list takes what `add` of `/api/own-lists` takes, and a field what `add` of `/api/own-fields` takes. Three words are different. `key` names each part and stays the same in every version. `on` says what a field is for, and `to` what it links to: a list of the file, or records of your application. Conditions, `depends`, `lanes`, `day`, `until` and calculations such as `[monthly] * 12` can use these keys too. Yes and no are `true` and `false`, and a file with another kind of value somewhere is refused. A file holds no code, and everything in it passes the checks of the pages for lists and fields.

`addOns` gives a page the catalogue, and `addOns "vehicles"` also what that one would do now: `open` has `adds` and `removes` with the steps, or `addsNo` and `removesNo` with the reason why not. `addsOK` and `removesOK` say whether it can be done, also when there are no steps. The `settings` of a step are what the field or list has afterwards, and not what the file says. The page sends its changes to `/api/add-ons`:

| `op` | What it does |
|---|---|
| `offer` | Puts the text in `file` in the catalogue. |
| `forget` | Takes such a file out of it. |
| `install` | Adds the one in `addon`, or renews it. With `version`, only when that is still the one in the catalogue, and with `sum` only when it is the same file. |
| `remove` | Archives its lists, and its fields on other records. |

Each of them is one version of the definitions, so all of it works or nothing changes, and an administrator can go back to the version before.

- **A new version** has the same `addon` and a higher `version`. It changes only what its maker changed since the last one. What an administrator changed, archived or deleted stays that way, also when the maker changed the same thing, and a step with `yours` says so. Roles stay as they are. A new version can limit a field to some roles, and never opens up one that was limited. Parts that are gone from the file go into the archive. A field cannot become another kind of field. Give that one a new `key`. It can have the same label, because the old one goes first. Another file with a version that is in the catalogue already is refused. Send the `sum` that `addOns` gives along with `install`, so that nobody installs something else than they looked at.
- **Taking one away** keeps every record. Adding it again brings them back. It is refused while a field that an administrator made needs a part of it.
- **What does not fit** is said before anything changes. A role, a picture or a heading in the menu that your application does not have is left out. A second list with the same name is refused.
- **Making one.** `GET /api/add-ons?make=x_vehicles&make=accounts&name=Vehicles` gives a file with that list and the added fields of accounts. It has no records. `author`, `about` and `version` are optional.

An add-on has no reports, automations or changed forms.

### Let an administrator choose add-ons of others

Add-ons can also come from a list that somebody else keeps. Without a setting there is no such list, and nothing is asked. To allow one, write down where it is, and set `BINNENKERN_MARKET` to the path of these settings, `MarketFile` in a deployment or in the settings of the sign-up, or `Market` in the options:

```json
{"From": "https://example.com/add-ons/index.json",
 "Makers": [{"Name": "Ada's garage", "Keys": ["ed25519:iojj3XQJ8ZX9UtstPLpdcspnCb8dlBIb83SIAbQPb1w="]}],
 "Only": false}
```

`From` is the path of a file, or an address that starts with `https://`. The files of the add-ons are in the same folder. An address in your own network has to be in `BINNENKERN_INSIDE_SERVICES`. The server asks nothing until an administrator presses a button, follows no redirect, and keeps what it read until somebody looks again or the server stops. Each server reads the list for itself.

**Every file is signed by its maker.** So whoever keeps the list can leave an add-on out, or keep an old version in it, and cannot change one. A file that is not exactly what was signed stays out. So does one with signs in its texts that nobody can see, or with more than 200 fields.

**A signature does not say who somebody is.** It says that two versions are from the same maker. In `Makers` you name those whose keys you got from themselves, such as by phone. Of all others an administrator reads that nobody checked who made it, with a short mark of the key to compare. With `"Only": true` the others are not shown.

**One name belongs to one maker.** When an add-on is in use, or was before, only its own maker can renew it. A maker with a new key can do that after you add the key to their `Keys`. An add-on that your application brings, or that came from a file, is never renewed from a list. An administrator can still bring in a file with that name. From then on it counts as one that came from a file, and its maker in the list cannot renew it any more.

`addOnsOfOthers "garage"` gives a page the list with the words that somebody looks for, or nothing when there is no list for this person. `read` is empty until somebody looked. Of each add-on, `maker` is the name that you gave, `author` what it says about itself and `mark` the short mark. `state` is `here`, `used`, `newer`, `no` with the reason in `why`, or empty. Two more words for `/api/add-ons`:

| `op` | What it does |
|---|---|
| `look` | Reads the list again. |
| `bring` | Reads the one in `addon` from the maker in `key`, checks it, and puts it in the catalogue. Nothing is added yet. With `version`, only when that is still the one in the list. |

After `bring` it is an add-on like the others: the page shows every step with all its `settings`, and an administrator decides.

**To offer add-ons yourself**, make a key once and sign the files in a folder. Then put the folder on a web server or on a disk that others can read:

```sh
go run ./cmd/binnenkern market key ~/maker.key
go run ./cmd/binnenkern market sign -key ~/maker.key -name "Ada's garage" my-add-ons
```

Keep the key out of the folder and make a copy of it. Without it you cannot renew your add-ons, and whoever has it can. Others can add their files to the same folder and sign them with their own key. The command does not sign what the `index.json` in that folder says somebody else signed, so leave that file there.

The shape of the list, the command `market`, its settings and the names in Go that go with it are on trial until others use them. They are not part of [what stays the same](STABILITY.md) yet.

### Let an administrator arrange forms

An administrator can also put the fields of a form in another order, under headings, and leave some out for a role. This works for the records in `OwnFields` and for all added lists, without a setting.

`formParts` follows the arrangement. Each part has its `Fields`, and `Headings` gives the heading that a field starts, by the name of the field. `Laid` tells whether somebody arranged the form. Show the fields of a part in order, and a heading where there is one:

```html
{{range formParts .route .id}}{{$part := .}}{{range .Fields}}
  {{with index $part.Headings .Name}}<h2>{{.}}</h2>{{end}}<label>{{.Label}} …</label>{{end}}{{end}}
```

A page of a record with an order of its own can follow an arrangement too. `laidOut .route` tells whether somebody arranged that kind of record, and `placedParts .route .id ""` gives the headings with the fields that have a value or can change on this record. The title is not among them. Name in the last argument the fields that your page shows in a place of its own, such as a long note:

```html
{{if laidOut .route}}{{range placedParts .route .id "dea_note"}}<h2>{{or .name "Details"}}</h2><dl>{{range .fields}}
  <dt>{{.Label}}</dt><dd>{{cell . $record}}</dd>{{end}}</dl>{{end}}
{{else}}<h2>Details</h2> …{{end}}
```

`recordParts .route` gives the same order for the page of a record. A role that does not see a field does not get it from the API, search or exports either. What a role needs for its own work can’t be hidden from it.

`Unasked` and `Later` in `Presentation` keep fields out of the forms you ship. Name in `Unasked` what an action fills in, and in `Later` what makes sense only once the record exists, such as the date it was closed. The address can still give a value, as in `/create?resource=leads&lea_status=New`.

The page for arranging needs no script of your own. `layoutOf .route` has the parts and fields, and these attributes make them move:

| Attribute | Where |
|---|---|
| `data-layout` | The form, which has a hidden input named `layout`. It goes to `/api/layouts` with `op` and `resource`. `reset` brings the usual form back. |
| `data-part`, `data-part-name`, `data-part-fields` | A part, the input with its heading, and the list with its fields. |
| `data-layout-field="name"`, `data-label` | A field. Add `draggable="true"` to move it with the mouse. |
| `data-layout-move="up"` or `"down"` | A button that moves the field, for a keyboard or a phone. |
| `data-layout-short` | A checkbox: the form for a new record starts with this field. |
| `data-layout-role="sales"` | A checkbox: this role sees the field. |
| `data-layout-who` | Says how many roles don’t see it, with the words in `data-all` and `data-some`. |
| `data-part-add`, `data-part-drop`, `data-part-up`, `data-part-new` | Buttons for a part, and the `<template>` of a new one. |
| `data-layout-preview` | Anywhere on the page: the framework draws it again with the form as it is now. Put your form in it, with `inert`. |
| `data-layout-said` | Says where a field went, for a screen reader. |

### Go back to an earlier arrangement

Every change to added fields, lists and forms is a version. `ownVersions` lists them with `id`, `at`, `by`, `message` and `now`, and a POST of `{"version": 12}` to `/api/own-versions` goes back to one. No record is lost: a list or field that came later moves to the archive, with what people filled in.

### Show people what waits for them

An inbox needs no messages. Name the views whose records wait for somebody, and the actions that clear them:

```json
"Inbox": {
  "Marks": {"Resource": "inbox_marks", "Person": "ibm_usr_fk", "Item": "ibm_item", "Read": "ibm_read", "Until": "ibm_until"},
  "Sources": [
    {"Name": "purchases_to_approve", "Label": "Purchases to approve", "Resource": "purchases", "Scope": "requested",
     "Actions": ["approve_purchase"], "Detail": "pur_sup_fk"},
    {"Name": "bills_to_pay", "Label": "Bills to pay", "Resource": "bills", "Scope": "open",
     "Actions": ["settle_bill"], "Value": "bil_balance", "Ahead": 7}
  ]
}
```

A person sees an item when their role can run one of its `Actions` on that record right now. So the buyer who asked for a purchase is not asked to approve it, and an item goes away with the work. A source without actions needs an `Owner` or a list of `Roles`. The approvals of workflows and the queue of a role are in the inbox without a source.

| Key | Effect |
| --- | --- |
| `Owner` | The field with the person. Everybody else skips the item. |
| `Detail` | The field next to the title. Name several with spaces between them to show the first that has a value. |
| `Roles` | Only these roles see the source. The administrator is `admin`. |
| `Due`, `Value`, `Detail` | Fields to show. `Due` and `Value` start from `Presentation`. The earliest due date comes first. |
| `Ahead` | Leaves out what is due in more than this many days. |
| `Link` | Another page for the item, such as `/banks/{bkl_bnk_fk}?line={bkl_id}`. |

`Marks` is optional. It names an ordinary resource that keeps what each person has read or put off. Give no role access to it. An item that is put off comes back as new on its day.

Add `"Open": "Answer"` to a source when the work needs a look first. The item then has a button with that text that opens the record, in place of the button for its first action.

Pages read `inbox`, which holds `items`, `snoozed`, `sources` and the numbers `count`, `unread` and `late`. Programs use `GET /api/inbox`, and agents have the `inbox` tool. `POST /api/inbox` takes the form fields `do` (`read`, `unread`, `snooze` or `wake`), one or more `item` and, to put something off, `until`. The app checks up to 200 records per source and gives the number of others as `more`. A role without pages of its own finds its inbox at the top of `/work`.

**Figures on a home page.** `Homes` lists the numbers a role starts with, and `figures` returns them for the caller. Set the page as `Home` of the role.

```json
"Homes": {"finance": [
  {"Label": "To collect", "Resource": "invoices", "Scope": "open", "Sum": "inv_balance"},
  {"Label": "Overdue", "Resource": "invoices", "Scope": "overdue", "Sum": "inv_balance", "Alert": true}
]}
```

**Counts in a menu.** Use `tally "invoices" "overdue"` for the number of records in a view, and `tallied "invoices" "overdue" "inv_balance"` for a sum. Both remember their answer until a record changes, so a badge on every page costs nothing. `len (scope (rows "invoices") "invoices" "overdue")` prepares every record first, which is slow with many of them.

### Let people talk about a record

`Discussions` gives every record a conversation. Messages, mentions and who follows are ordinary resources that you define, so they are stored and backed up with the rest.

```json
"Discussions": {
  "Messages": {"Resource": "messages", "About": "msg_about", "Text": "msg_text", "Author": "msg_usr_fk",
    "At": "msg_at", "Edited": "msg_edited", "Removed": "msg_removed"},
  "Mentions": {"Resource": "mentions", "Message": "mnt_msg_fk", "Target": "mnt_target"},
  "Follows": {"Resource": "follows", "Person": "flw_usr_fk", "About": "flw_about", "Seen": "flw_seen", "Muted": "flw_muted"},
  "Owners": {"orders": "sor_usr_fk"}}
```

`msg_about`, `mnt_target` and `flw_about` are texts with `"any": true` in the registry. Such a field links to a record of any kind, written as `orders/9`, and the app refuses one that does not exist. Give no role access to these three resources.

Who can read a record can read and join its discussion. A mention never opens anything: when someone cannot open the record, the mention stays silent, and the suggestions say so while you type. A record named as `SOR-9` becomes a link for those who can open it and stays plain text for others.

People hear about new messages in their inbox when they wrote there, were mentioned, or are the owner in `Owners`. They can also follow a record or mute it. A muted record still reports a mention. Only the author changes a message, and an administrator can remove it. Replacing the personal fields of a record also clears what was said about it.

In a page, `discussion "orders" .sor_id` returns the last 50 messages with `count`, `older`, `new`, `may` and `following`, and `mentionedIn "orders" .sor_id` returns the messages elsewhere that name the record. Only that record's messages are read. Put `?messages=N` in the address for more. `data-mentions="orders/9"` on a text area suggests people after `@` and records after `#`, and Command Enter or Ctrl Enter sends. `moment` writes a time as `14:05` today and with the day before that.

Programs use `GET /api/discussions?about=orders/9`. `POST` takes `do` (`post`, `edit`, `remove`, `seen`, `follow` or `mute`) with `about` and `text`, or the `id` of a message. Agents have the tools `discussion` and `post_message`.

**Answers and signs.** `"Under": "msg_msg_under_fk"` in `Messages`, an optional link to the same list, lets people answer below a message. The message then carries `answers`, `answered`, `answerers` and `newAnswers`, and `answersTo ID` returns it with its answers as `root`, `items` and `count`. Post one with `under`. `"Reactions": {"Resource": "reactions", "Message": "rct_msg_fk", "Person": "rct_usr_fk", "Sign": "rct_sign"}` adds signs, where the choices of the field are the signs people can pick. `do=react` with `id` and `sign` puts one there and takes it back.

**Files with a message.** Name a field in [`Files`](#keep-files-with-a-record) for the message, such as `"Message": "fil_msg_fk"`, an optional link to the list of messages. A form with `enctype="multipart/form-data"` then sends up to ten files in `file`, with words or without. They belong to the record or the room, so whoever reads the message opens them, and each message lists them in `files`. `discussion` returns the limit in bytes as `files`. With that in `data-attach` on the form, people also drop or paste files there, and `data-chosen` marks the place in the form where they stand until it is sent. Removing the message deletes its files.

**Pinned messages.** `"Pinned": "msg_pinned"` in `Messages`, an optional text with `"any": true`, lets people pin a message for everybody. `do=pin` and `do=unpin` take its `id`. In a room, only who is in it can do that. `pinned "channels" .chn_id` lists them with an `href` to the place, and a message says whether it is `pinned`.

**Records as cards.** Each message lists the records it names in `cards`, with `route`, `id`, `number`, `noun`, `title` and `href`. Every reader gets the cards of the records they may open, and only the numbers of the others, in `closed`. In a card, `highlights .route .id` gives the state, the amount and the date, and `commands .route .id` what this reader can do with it, so someone can approve a purchase in the conversation about it. Post with `record=orders/9` to share one.

### Channels and direct messages

A room is a record that people talk in. Make a list for it with a [circle](#keep-a-team-private), and name its fields:

```json
"Circles": {"channels": {"Private": "chn_private", "Members": "channel_members", "Of": "cmb_chn_fk",
  "Who": "cmb_usr_fk", "Active": "cmb_active", "Creator": true}},
"Discussions": {
  "Rooms": {"Resource": "channels", "Name": "chn_name", "Direct": "chn_direct", "Key": "chn_key", "Archived": "chn_archived"}}
```

- **Channels:** everybody whose role reads the list finds the open ones, reads them and can join. A private one exists only for its members and for administrators. Whoever makes a channel is in it.
- **Direct messages:** a room of two to nine people that nobody else reads, administrators included. The framework makes it with the first message, and the same people always find the same one, whoever starts. An administrator can see in the list of rooms that it exists and who is in it. Whoever runs the database can read everything, as in any system without encryption between the people themselves.
- **Who is in it:** `do=join`, `leave` and `invite` with `person`. The ordinary forms and the API refuse to change members, or anything of a direct message, so nobody can seat themselves next to others.
- **To whom:** `to=channels/3` writes in a channel and `to=users/5` to a person. Repeat `to` for several people. `do=direct` only opens the conversation and returns its address as `href`, which suits a form with `data-leave`.
- **The inbox** brings a channel only when a message names you or answers something you are part of, and a direct message always. A muted room brings only your name.

In a page, `rooms` lists the rooms the reader is in with `name`, `direct`, `private`, `muted`, `new`, `forMe`, `text`, `by`, `at` and `href`. `room "channels" .chn_id` returns one with its `people` and whether the reader is a `member`, and `unread` counts `rooms` with something new and messages `forMe`. Show the messages with `discussion`. Agents have the tool `rooms`, and `post_message` takes `to`, `record` and `under`.

### Write a text together

`Writing` gives the records of a list a text that several people write in at the same time, such as a document, a note or an article. The text is a row of paragraphs, and each is a record of its own in a list that only the framework writes.

```json
"Writing": {
  "On": {"documents": {"At": "doc_changed", "By": "doc_usr_last_fk", "Excerpt": "doc_start", "Copy": "doc_doc_from_fk"}},
  "Blocks": {"Resource": "blocks", "About": "blk_about", "Key": "blk_key", "Kind": "blk_kind", "Text": "blk_text", "Depth": "blk_depth",
    "Checked": "blk_checked", "Place": "blk_place", "Author": "blk_usr_fk", "At": "blk_at"},
  "Editions": {"Resource": "editions", "About": "edi_about", "Name": "edi_name", "Author": "edi_usr_fk", "At": "edi_at", "Text": "edi_text"}}
```

Whoever may read the record reads its text, and whoever may change the record writes in it. `At`, `By` and `Excerpt` keep on the record who changed the text last, when, and how it starts. `Copy` links a new record to the one whose text it begins with, such as a template. The choices of `Kind` decide which paragraphs there are, out of `text`, `h1`, `h2`, `h3`, `bullet`, `number`, `check`, `quote`, `code`, `line`, `file` and `table`. Make `Text` optional and give it the privacy class `text`.

One element shows the text, and is the editor for whoever may write:

```html
<textarea data-title="documents/{{$id}}" name="doc_name" rows="1" data-saved="{{$name}}" aria-label="Title">{{$name}}</textarea>
<div data-text="documents/{{$id}}" data-list="blocks" data-live="documents/{{$id}}" data-comments="yes"
  aria-label="Text of the document">{{textHTML (written "documents" $id)}}</div>
```

- **Typing:** `# `, `- `, `1. `, `[] ` and `> ` at the start of a line make a heading, a list, a checklist or a quote. `/` opens all kinds, `@` names a colleague, who hears about it, and `#` names a record. Command B, I, E and K make words bold, italic, code or a link. On a phone the same buttons stand above the keyboard.
- **At the same time:** the page sends what changed in a paragraph and what it said before. The server puts the words of both people together, and each page does the same below the cursor. After a lost connection the page sends what was typed in the meantime.
- **Tables:** `/table` starts one, and a table copied from a spreadsheet, a page or Markdown becomes one. Tab goes to the next cell and adds a row after the last, Enter goes down, Shift Enter breaks the line, and the arrows walk through. The buttons above add, move, sort and delete rows and columns. Two people can fill in one table: their changes come together cell by cell, also when somebody adds or moves a row or a column meanwhile. A table has up to 300 rows and 20 columns.
- **Undo** takes back only what you did yourself.
- **Files:** with `data-files` set to the largest number of megabytes, people drop a picture in the text. It is a [file](#keep-files-with-a-record) of the record.
- **Fixed:** `data-fixed` shows the text without the editor.

**Versions.** With `Editions`, the framework keeps the text as it was each time somebody goes on after ten minutes. Post `do=keep` with a `name` to keep one by hand and `do=back` with its `id` to take it back, which is a change like any other. `editions "documents" $id` lists them, `edition "documents" $id .id` returns one, and `textHTML (compared "documents" $id .id)` shows in `<ins>` and `<del>` what changed since. `compared "documents" $id .id $later` compares it with a later edition instead of the text of today. Post `do=back` with a `key` as well to bring back one paragraph. `textHTML (compared "documents" $id .id) "bring-form" "Bring back"` puts a button for that at each paragraph that changed or is gone, for whoever may write. It belongs to the form with that id. Where a list has `Live`, only its writers see older editions.

**Publishing.** Name a field in `Live`, and readers get the text only when somebody publishes it with `do=publish`. They keep that text, its first words included, while the writers go on. `do=withdraw` takes it offline. A reader who may not write finds no record without a published text.

**Comments on a passage.** Give `Discussions.Messages` the fields `Passage`, `Quote` and `Settled`, and set `data-comments` on the text. People select words and write. `comments "documents" $id` returns the comments with `root`, `items`, `count`, `place` and `may`. An element with `data-passage` and `data-quote` marks the words in the text, and a button with `data-to-passage` leads there.

**Suggestions.** Give `Discussions.Messages` the fields `Proposal`, `Before` and `Taken` too, the first two with the privacy class `text`, which suits `Quote` as well as it keeps the words out of the history, and set `data-suggests` on the text. The comment box then also takes other words for the whole paragraph: `do=post` with `passage`, `proposal`, and `was` as the paragraph was. The text stays as it is until somebody who may write in it posts `do=take`. What was written in the paragraph meanwhile stays next to the new words. `do=settle` turns a suggestion down, and is for its author and for writers. In `comments`, the `root` has `proposal` with what would change in the paragraph as it is now, `taken`, and `fits` while the paragraph is still there. `writes` tells whether the reader may take it over.

**Filling in a template.** `"Fill": {"date": ["@today"], "writer": ["@me"], "customer": ["accounts", "orders.sor_acc_fk"]}` next to `Copy` gives words between braces a value when a text starts from another, in the title as well. A path starts with the list of the record in the field of [`Tied`](#keep-a-record-with-what-it-is-about), and `@about` is that record itself. The first path with a value counts. A word works in every language of the app, so `{klant}` does too. What the new writer may not read, or what has no value, stays between its braces. Names of people are left out, because the text is kept: a contact is `Contact #12`. `fills "documents"` lists the words for the reader.

**Finding.** `inTexts "cold room"` returns the records whose text has the words, each with `title`, `text`, `at` and an `href` to the paragraph. `inMessages` does the same for messages. Both give only what the reader may open, and Command K uses them too. `fitting "articles" .iss_name 3` ranks the texts that answer a question. `textWords` returns the text without marks, which a button can put in a letter with `data-into="id-of-the-field"`.

**Taking it elsewhere.** `GET /api/texts?about=documents/7&as=markdown` returns the text as a Markdown file. For paper and PDF, name the list in [`Prints`](#print-documents) and put `{{textHTML (written .route .id)}}` in the component. A button with `data-bring-text="documents/7"` lets a writer choose a Markdown, text or CSV file, which goes to the end of the text.

The page sends steps to `POST /api/texts`, and so can another program: `{"about": "documents/7", "steps": [{"key": "a1b2c3", "kind": "text", "text": "New words", "was": "Old words", "after": "k9x8w7"}]}`. `GET /api/texts?about=documents/7` returns the paragraphs in their order. Agents have the tools `read_text`, `write_text` and `search_texts`, with the rights of their user. They read and write a table as Markdown. Another program may send Markdown or cells with tabs between them as well.

### Keep a record with what it is about

A document about a deal tells what is in the deal. `"Tied": {"documents": "doc_about"}` shows it only to people who can read the record in that field, and hides it everywhere else: in lists, searches, counts, files and messages. The field takes any record and may be empty.

### Judge before you read the others

Several people talk to an applicant, and each of them should make up their own mind. `Blind` keeps the scores of the others from somebody who still has to give one:

```json
"Blind": {"interviews": {
  "Person": "itv_usr_fk", "About": "itv_apl_fk", "While": "planned",
  "Fields": ["itv_score", "itv_notes", "itv_points"], "Above": ["apl_score"]
}}
```

As long as somebody has a record in the view `While` about an applicant, the `Fields` of other people's records about that applicant are empty for them, and so are the fields in `Above` on the applicant, such as an average. `"Drafts": true` also keeps the `Fields` of a record from everybody but its person for as long as it is in `While`, so nobody reads along while somebody still writes. That goes for pages, lists, searches, filters, totals, the history and the API. Their own records and other applicants are not affected. Whoever has nothing left to judge reads everything, and so does an administrator. The app says at the start when a formula or a report would give away what is kept back.

`keptBack "interviews" .itv_id` tells a page that something is missing, so that it can say why.

### Draw together on a canvas

`Canvas` gives the records of a list a board on which several people draw at once. A canvas is an ordinary record, and so is each piece on it, so both are saved, checked and backed up with the rest.

```json
"Canvas": {
  "On": {"canvases": {"At": "cvs_changed", "By": "cvs_usr_last_fk", "Copy": "cvs_cvs_from_fk"}},
  "Pieces": {"Resource": "pieces", "About": "pie_about", "Key": "pie_key", "Kind": "pie_kind", "Text": "pie_text",
    "X": "pie_x", "Y": "pie_y", "Width": "pie_width", "Height": "pie_height", "Color": "pie_color",
    "Record": "pie_record", "From": "pie_from", "To": "pie_to", "Place": "pie_place", "Author": "pie_usr_fk", "At": "pie_at", "Look": "pie_look", "Path": "pie_path"}
}
```

`On` names the lists with a canvas. `At` and `By` tell who drew last. A record whose `Copy` names another one starts with a copy of what is on it, such as a template. The kinds and colors are the choices of the fields `Kind` and `Color`. The page knows `note`, `text`, `box`, `oval`, `diamond`, `frame`, `line`, `pen`, `record` and `file`. A canvas holds up to 3,000 pieces.

`Look` and `Path` may be left out. `Look` is an optional text for what a piece has besides its color. A line is `bent` or `curved`, `dashed`, and `plain` or `both` for no arrow or two. Notes, texts and shapes have `small`, `large` or `huge` words, a pen a width with the same names. Every piece but a line can be `locked`. `Path` keeps what somebody drew by hand, and the kind `pen` needs it. Give it the privacy class `text`, because a hand can write a name, and a limit of 8,000.

```html
<div data-canvas="canvases/{{$id}}" data-list="pieces" data-live="canvases/{{$id}}"
  data-files="{{with attachments "canvases" $id}}{{.limit}}{{end}}" aria-label="{{$name}}"></div>
<span data-canvas-state="canvases/{{$id}}" aria-live="polite"></span>
```

The element takes the height your page gives it. Everything else comes with it: tools, zoom, undo, copying, keys and touch. From the keyboard, Tab goes from piece to piece, X keeps one while you choose more, and M goes to the buttons for what is chosen. `data-files` lets people drop pictures and files, up to that size. `data-fixed="yes"` only shows the canvas. `data-make` offers to turn a note into a record: `[{"route": "tasks", "field": "tsk_name", "label": "Task", "limit": 120, "with": {"tsk_about": "projects/1"}}]`. `sketch "canvases" $id` draws a small picture of a canvas for a list, with straight lines.

A button with `data-canvas-picture="canvases/{{$id}}"` saves the canvas as a picture, or only the pieces somebody chose. When there are frames, people can show them one by one on the whole screen.

**Together.** Two people who move different pieces, or who write in the same note, keep what both did. So do two people who change different things about how one piece looks, when `saw` in a step tells the look before. Undo takes back only what you did yourself. A piece shows who is working on it, and everybody sees where the others point. A locked piece stays as it is, also for other programs: steps for it are left out, and the answer names it under `locked`. Everybody who may draw can take the lock off with a step whose `look` leaves out `locked`.

**Comments on a piece.** With `data-comments="yes"` and the fields `Passage`, `Quote` and `Settled` of `Discussions`, people talk about one piece, just as about a paragraph of a text. The quote comes from the canvas itself. Of a card it is only the number, because not everybody may read the record. `comments "canvases" $id` lists them, and an element with `data-passage` belongs to the piece with that key. Give it `data-of="canvases/{{$id}}"` too: a button with `data-to-passage` in it goes to the piece, and is dimmed when the piece is gone.

**Rights.** Whoever reads the record sees its canvas, and whoever may change the record draws. A card shows its record as it is now, with the title, state and amount, to people who may read that record. Others see its number and kind. The pieces have no list of their own that goes around this, and `inTexts` finds the words on a canvas next to those in texts.

The page sends steps to `POST /api/canvas`, and so can another program: `{"about": "canvases/7", "steps": [{"key": "a1b2c3", "kind": "note", "text": "Ask the driver", "x": 0, "y": 0, "w": 200, "h": 120}, {"key": "k9x8w7", "do": "remove"}]}`. `GET /api/canvas?about=canvases/7` returns the pieces. Agents have the tools `read_canvas` and `draw_canvas`, with the rights of their user.

### Add an assistant

`Assistant` lets people ask a language model about their records, and have it prepare changes. It works with the rights of the person who asks, and it changes nothing by itself: each change waits until that person approves it.

```json
"Singles": ["assistant_limits"],
"Assistant": {
  "Chats": {"Resource": "assistant_chats", "Owner": "ach_usr_fk", "Title": "ach_title", "About": "ach_about", "State": "ach_state", "At": "ach_at"},
  "Turns": {"Resource": "assistant_turns", "Chat": "atn_ach_fk", "Kind": "atn_kind", "Text": "atn_text", "Data": "atn_data", "State": "atn_state", "At": "atn_at"},
  "Spent": {"Resource": "assistant_use", "Month": "asu_month", "Person": "asu_usr_fk", "Questions": "asu_questions", "Read": "asu_read", "Written": "asu_written", "Cost": "asu_cost"},
  "Limit": {"Resource": "assistant_limits", "Field": "asl_budget"},
  "Words": "An opportunity is a possible sale. People also call it a deal."
}
```

The choices of `State` in `Chats` are `idle`, `working` and `waiting`. Those of `Kind` are `question`, `answer`, `look`, `change` and `problem`, and those of `State` in `Turns` are `waiting`, `started`, `done`, `failed` and `declined`. The title, the text and the data need the privacy class `text`. `Words` explains your own terms to the model.

**The model** belongs to the company. An administrator connects one with a key of its own, at Anthropic, OpenAI, Google or OpenRouter, and pays that provider directly. Every company in an installation has its own connection. Without one there is no assistant for other people, and `hasAssistant` is false in their templates.

In a page of an administrator, `(assistant).connection` gives `providers` with `id`, `name` and `keys`, the page where one makes a key. After connecting it also has `provider`, `name`, `model`, `end` with the last letters of the key, and `models` with `id`, `name`, `in`, `out` and `priced`. It never has the key. Forms post to `/api/assistant/connection`:

| `do` | Fields | Effect |
| --- | --- | --- |
| `key` | `provider`, `key` | Checks the key by reading the list of models, keeps it, and chooses a model if it knows a good one |
| `model` | `model`, optional `in` and `out` | Changes the model. The two prices are dollars for a million tokens, and needed when the framework does not know them |
| `models` | | Reads the list again |
| `disconnect` | | Deletes the key |

```html
<form action="/api/assistant/connection" method="post" data-leave data-said="Connected">
  <select name="provider">{{range (assistant).connection.providers}}<option value="{{.id}}">{{.name}}</option>{{end}}</select>
  <input type="password" name="key" required autocomplete="off"><button name="do" value="key">Connect</button></form>
```

**OpenRouter** passes questions on to other providers, and the [settings of its account](https://openrouter.ai/settings/privacy) decide which. They can allow only some providers, or only those that keep no data. The list has only the models that these settings leave for the key and that can look things up, and choosing one reads it again. When a model is blocked later, the assistant says so with the address of the settings.

**The key** is encrypted with the [privacy key](#storage-protection) of the installation. Without one, the framework makes a file `assistant.key` in the data folder. Keep it out of a backup that others can read, and give each server the same file when several work together. When it is lost, an administrator gives the key again. The key is in no list, export or history.

**Prices.** The framework knows the prices of current models from the day it was released, and OpenRouter tells its own with each answer. Check them on your bill: the budget counts with them, and the provider decides.

**Where questions go.** Straight from your server to the address of the provider, and never on to another one. OpenAI is asked to store nothing, and OpenRouter to use only providers that do not collect what they read. What a provider keeps besides that is between you and them. Claude keeps what it read in memory for about five minutes, so that the next question costs less. To send questions through a relay of your own, name a file in `BINNENKERN_MODEL_ADDRESSES` with, for example, `{"openai": "https://relay.example.com"}`.

**A model of your own.** A program that opens the framework can set `Options.Model` to anything with `Name()` and `Answer(ctx, question)`. It answers until a company connects its own. `BINNENKERN_ASSISTANT=practice` chooses a practice model, which follows a few fixed rules, costs nothing and sends nothing anywhere. It is for trying out pages, not for real questions.

**What the model gets.** It searches for lists, reports and actions, reads what the person could open, and gets at most 20,000 characters of each result. Private fields never go to it, and neither do fields that a company made itself and marked as personal. It cannot filter or sort by them, its searches find nothing in them, and it gets no report that counts by them, so it cannot guess what is there. When a change is refused because of such a field, the person reads why and the model only that it was. The same holds for other agents. It does get the names of those fields, so that it can say that it does not see them. What somebody types in a question goes to the model, also the name of a contact, so that "Change the next step to Call Jon Bell" works. Email addresses, phone numbers and the values of `private` fields do not: it gets `[redacted]` for them. A name counts as typed only in the conversation where its owner typed it. In what the model reads, the name of a contact stays `[redacted]`, and a search does not say whether there is one. When the personal data of somebody is removed, or that person gets another name or is merged with somebody else, the old name leaves the conversations as well, and an answer that was on its way there does not arrive. Text in a record can try to give the model orders, so remember what protects you: it has no more rights than the person, it cannot change anything without a yes, and its answers show no links to other sites. With a model of another company, what it reads leaves your server.

**Changes.** A proposal is checked before anybody sees it. Its card has the old and the new value of each field that changes, as far as the person sees them, and says when another record changes along, such as the task that is the next step of a deal. It runs once, as the person who approved it, with the same rules as a form. When the record has changed meanwhile, it fails and says so. A new question instead of an answer means no.

**The budget** is in dollars for a month, for everybody together, and counts what the model says each answer cost. The assistant checks it before every answer of the model, so the last one can go slightly over. Zero turns it off.

**Privacy.** A conversation belongs to one person, who can delete it. Nobody else reads it in the application, administrators included. They see how many questions each person asked, and the cost. What the model found is not kept, only which list it read.

In a page, `assistant` gives the name of the model, `chats` of the caller, `spent`, and for administrators `used`, `limit` and `people`. `assisted (query "chat")` gives one conversation with its `state` and `items`. Forms post to `/api/assistant`:

```html
<form action="/api/assistant" method="post" data-leave data-said="">
  <textarea name="text" required data-enter></textarea><button>Ask</button></form>
<form action="/api/assistant" method="post" data-said="">
  <input type="hidden" name="chat" value="{{$chat.id}}"><input type="hidden" name="turn" value="{{.id}}">
  <button name="do" value="approve">Approve</button><button name="do" value="decline">No</button></form>
```

`do` can also be `stop` and `remove`, and `about` starts a conversation on a record, such as `orders/9`. The page is `/assistant` unless `Page` names another. A part with `data-watch="assistant_chats"` shows an answer as soon as it is there.

**An answer while it is written.** `assisted` also gives `writing`: what the model has written so far of an answer that is on its way. Put it in an element with `data-answering`, and the words appear there as they come. Only the person who asked gets them, on whichever server they look. Links are checked as in a finished answer.

```html
{{if eq $chat.state "working"}}<div data-answering="{{$chat.id}}" {{if not $chat.writing}}hidden{{end}}>{{$chat.writing}}</div>{{end}}
```

A model of your own takes part by calling `question.Tell(piece)` with each piece of text, when `Tell` is not nil. It still returns the whole answer at the end.

**On every page.** The assistant can stand beside the work. Name a page for it with `"Panel": "assistant_panel"`: one conversation without a menu, in a `<main live>`. A button with `data-helper="/assistant_panel"` opens and closes it, as do ⌘ J and the search box, where a question can be typed at once. `data-full="/assistant"` adds a way to the full page. The panel stays open while somebody goes from page to page, and only pages of the same site can show it in a frame.

The panel tells the assistant what is on the screen: a record, or a list with its view, its conditions and its search words. Give the form `<input type="hidden" name="at" value="{{query "at"}}">` and `<input type="hidden" name="panel" value="1">`; the framework keeps `at` right. `screenAt (query "at")` gives `kind`, `title` and `href` for showing it, or nothing when the person cannot open it. A button with `data-ask="Catch me up on this"` beside `data-helper` asks that at once. The assistant then reads the fields, the history, the emails and the messages of the record, as far as the person sees them.

**Help with writing.** A button in a form with `data-write="issues/9"` opens a small window that writes a draft, or makes the text in the form shorter, friendlier, more formal, correct, or another language. The record after `data-write` is what a draft is about, and can be empty. The text is that of the first `textarea` with a name, or of the field in `data-for`. Nothing goes into the form before the person has read it, and nothing is sent or saved. Formatting in the old text is lost, and undo brings it back. Each text counts in the budget like a question.

```html
<button type="button" data-helper="/assistant_panel" data-full="/assistant">Assistant</button>
<form action="/api/emails" method="post"><textarea name="body"></textarea>
  <button type="button" data-write="issues/{{.iss_id}}">Help me write</button></form>
```

**Help in a document.** Give a [text that people write together](#write-a-text-together) `data-write="papers/9"` as well. The menu behind `/` then has “Write with the assistant”, which writes at the caret. The bar above selected words has “Rewrite”. Headings, lists and bold words stay, and one undo takes the new text out again.

Programs can post `do`, `text`, `wish` and `about` to `/api/assistant/write` as a signed-in person, and get `text`. With `Accept: text/event-stream` the answer comes in pieces: lines of `data:` with `more`, and one with the whole `text` or an `error` at the end. `do` is `draft`, `shorter`, `friendlier`, `formal`, `correct` or `translate`, and a translation needs the language in `wish`.

**Fill in a form from a text.** A button with `data-fill="leads"`, near the form that makes a lead, opens a window for an email, a signature or notes. The assistant fills in what the text says, and marks it. Nothing is saved: the person looks at it, changes it and saves the form, and one undo empties it again.

```html
<button type="button" data-fill="leads" {{with query "from"}}data-from="{{.}}"{{end}}>Fill in from a text</button>
```

With `data-from="conversations/1"` the form fills itself from that record once, such as an email. A link to `/create?resource=leads&from=conversations/1` is then enough to start a lead from an email.

The model gets the names of the fields that this person may fill in and that the form has, and never a private one. Every value is checked like one that was typed. A customer or product in the text is looked up among the records the person can open. When none or several fit, the page lists it under “Look at this yourself”. Lines of a document are filled in too. One with a product that is not found, and without a price of its own, is listed there with all that the text said. What somebody typed stays. Each text counts in the budget like a question.

Programs can post `resource`, `text`, `about` and `fields` to `/api/assistant/fill`, and get `fields`, `lines` and `left`.

### Call each other

People talk with each other from a channel, a direct message or a meeting, with sound, cameras and one shared screen, up to a hundred at a time. Nothing needs another service: the server passes everything on itself. It records nothing, unless you [allow it](#record-calls) and everybody in the call agrees.

Give the server a port, and open it in the firewall for UDP and TCP:

```sh
BINNENKERN_CALLS=3478 binnenkern -app app
```

A server behind a router or in a container also needs `BINNENKERN_CALLS_ADDRESS` with its public address, such as `203.0.113.7`. Separate several with a comma. Without a port there are no calls, and pages show no buttons for them. Browsers give a microphone only to pages at `https` or at `localhost`.

`Calls` names the list that keeps when a call was, and the lists that have calls:

```json
"Calls": {
  "Resource": "calls", "About": "cln_about", "By": "cln_usr_fk", "At": "cln_at", "Ended": "cln_ended",
  "People": "cln_people", "Going": "cln_going",
  "On": ["channels", "meetings"]
}
```

`About` is text with `any`, `By` a link to a user, `Going` a yes or no, and `Ended` and `People` are optional text. `Waiting` is another one, for the names of [guests](#let-guests-into-a-call) who wait. No role lists these records.

**Who can join.** Whoever can open the record: the people of a direct message, whoever may read a channel, and whoever may read the meeting. A private meeting is for its own people, and an archived channel has no calls. The server checks this at the start and every twenty seconds after that. People outside your company join a [meeting they are invited to](#let-guests-into-a-call), and nothing else.

In a page, `callOn "channels/3"` tells about the call on a record: `title`, `href` of the call page, `back` to the record, `going`, `since`, `by`, `in` when the reader is in it, and `people` with `id` and `name`. It is empty when the reader cannot have a call there. `callsNow` lists the calls that go on and are for the reader, because they are in the channel or invited to the meeting. A part with `data-watch="calls"` renews itself when a call begins or ends:

```html
<div data-region="calls" data-watch="calls">{{range callsNow}}{{if not .in}}
  {{.title}}: {{range .people}}{{.name}} {{end}}<a href="{{.href}}" target="call">Join</a>{{end}}{{end}}</div>
```

**The call page** is `/call` unless `Page` names another. Write `still` instead of `live` on its `main`, so that it never renews itself during a call. The framework connects and says what is going on, and the page decides how it looks:

```html
{{with callOn (query "about")}}<section data-call="{{.about}}" data-places="{{.places}}">
  <div data-call-when="ready joining"><video data-call-self autoplay playsinline muted></video>
    <p data-call-note hidden></p><button type="button" data-call-do="join">Join</button></div>
  <div data-call-when="in back" hidden><div data-call-tiles></div>
    <button type="button" data-call-do="mic">Microphone</button> <button type="button" data-call-do="camera">Camera</button>
    <button type="button" data-call-do="screen">Screen</button> <button type="button" data-call-do="leave">Leave</button></div>
  <div data-call-when="left over lost" hidden>The call is over <button type="button" data-call-do="again">Join again</button></div>
  <template data-call-tile><figure><video autoplay playsinline muted></video><i data-call-initials></i><figcaption data-call-name></figcaption></figure></template>
</section>{{end}}
```

`data-call-when` shows a part only in these states: `ready`, `joining`, `in`, `back` while a lost connection is repaired, `left`, `over` and `lost`. A button has `aria-pressed` when its microphone, camera or screen is on. A tile has `data-seen` with a picture, `data-silent` without a microphone, `data-speaking`, `data-waiting`, `data-me`, and `data-kind` with `camera` or `screen`. `data-call-tiles` gets `data-count` with the number of people who have a tile, and `data-many` when there are more than eight. `select` with `data-call-device` as `mic`, `camera` or `speaker` offers the devices, `data-call-time` shows how long the call goes on, and `data-call-alone` shows while nobody else is there. Command or Control with D turns the microphone on and off, and with E the camera.

**Large calls.** With up to sixteen people everybody hears everybody. In a larger call each person hears the six who spoke last, and has a tile only for themselves, those six and the cameras they see. Whoever begins to speak is heard from the first word, as long as one of the six was quiet for a second. Otherwise they wait until one of them pauses. Steady noise, such as a fan, keeps nobody out after a few seconds, and whoever speaks beside it is heard when they are louder. Noise that comes and goes, such as typing, can hold a place. `data-call-crowd` says so and how many people there are. Put a list of everybody beside it, with a field to find somebody:

```html
<p data-call-crowd hidden></p>
<input type="search" data-call-find aria-label="Find somebody"><ul data-call-people></ul><p data-call-nobody hidden>Nobody here has that name.</p>
<template data-call-person><li><span data-call-name></span> <button type="button" data-call-do="out">Take out</button></li></template>
```

A row has `data-me`, `data-guest`, `data-silent`, `data-speaking`, and `data-filmed` with a camera. Hide the button with `li:not([data-guest])`, because only guests can be taken out, and somebody without a tile only here. The list also works in a small call. Give the fields `People` and `Waiting` of `Calls` room for it: a hundred people with numbers of five digits need 600 characters. Whoever does not fit is not named outside the call. Give `People` and `Names` of `Recordings` room too: whoever does not fit there cannot open a recording that is only for those in the call.

A page that reads `/api/call` itself gets everybody with each change. With `parts` in the address it gets everybody once. After that `people` has those who changed, and `gone` the seats that left.

**What it needs.** Each person sends their picture once and gets the pictures of up to seven others: with more cameras than that, of those who spoke last. A tile without a picture shows the initials. For eight people the server receives about 2.5 and sends about 21 megabits a second, and for sixteen about 5.5 and 50. A hundred people with a shared screen need about 470 megabits a second, which is more than many servers have, so the line is often the limit. The more people there are, the smaller the pictures. When a line is slow, the browser sends less by itself. A network that lets only websites through needs the [second way](#calls-on-networks-that-allow-only-websites). All people of a call use the same server, so with several servers behind one address, send `/api/call` and `/api/recording` always to the same one. After a restart the browsers come back within a few seconds.

**How many people one server takes.** It counts what its calls send, and refuses the next person with a clear sentence when that would be too much. It counts the cameras and the screen that are on at that moment. One that goes on later is not refused, so leave room for them. Whoever lost their connection for less than fifteen seconds keeps their place. After a restart of the server everybody comes in anew. A server takes 40,000 packets a second for each processor, and 120,000 at most: about six calls of sixteen people, or one of a hundred. Say how many megabits a second your line can send, so that this counts too. On a machine that you measured yourself you can change the number of packets:

```sh
BINNENKERN_CALLS=3478 BINNENKERN_CALLS_LINE=500 BINNENKERN_CALLS_LOAD=200000 binnenkern -app app
```

These figures come from simulated people, who ran on the same computer as the server: a Linux machine with four processors and a Mac. They were not measured with a hundred people in different places, so try a large call before you depend on it.

**Privacy.** Sound and pictures are encrypted between each browser and your server, and never leave it for anybody else. The server could read them, as it must to pass them on. The framework keeps when a call began and ended, who began it, and who was in it at the end.

The package `calls` does the work with [Pion](https://github.com/pion/webrtc). A program that opens the framework sets `Options.Calls` to `calls.Listen(calls.Options{Port: 3478})`, which also has `Load` and `Line`, or to anything else that is a `CallServer`.

### Record calls

With `Recordings` in `Calls`, people who work here can record a call:

```json
"Recordings": {
  "Resource": "call_recordings", "About": "crc_about", "By": "crc_usr_fk", "At": "crc_at", "Seconds": "crc_seconds",
  "Picture": "crc_picture", "Wide": "crc_wide", "People": "crc_people", "Names": "crc_names", "Until": "crc_until",
  "Size": "crc_size", "Store": "crc_store", "Key": "crc_key", "Days": 30
}
```

`About` is text with `any`, `By` a link to a user, `Picture` and `Wide` are yes or no, `At` and `Until` text, `Seconds` and `Size` optional numbers, and `People`, `Names`, `Store` and `Key` optional text. `Names` and `Key` have the privacy class `personal`. No role lists these records, and an administrator does not either.

**Everybody agrees first.** The server asks everybody in the call, guests included, and begins when all of them said yes. One no ends it, and nobody hears whose it was. Without an answer from everybody within a minute nothing is recorded. Whoever comes in later reads that the call is recorded and has to agree before they join. Anybody in the call can stop it. It also stops when the one who records leaves, and after four hours. The question shows what is recorded, who can open it and after how many days it is deleted. Ask a lawyer whether the law where you and your guests are needs more than this.

**Who can open it.** Whoever records chooses between the people who work here and were in the call, and everybody who may open the meeting or conversation. That cannot be made wider afterwards. Guests cannot open a recording, and neither can an administrator who was not in the call, unless they may open its meeting or conversation and the wider choice was made. The one who recorded can delete it early, and so can an administrator who can open it.

**How long it is kept.** `Days` is 30 unless you say otherwise, and at most 365. A recording keeps the day that people agreed to, also when you change the number. After that day it cannot be opened, and within a minute the file is gone. A backup that you made keeps it for as long as you keep the backup. When a person is forgotten, the recordings of meetings about them go as well. Recordings of other calls in which they speak are not found that way, so look at the names under `recordings`.

Put this on the call page, next to the buttons it has. `data-tape-when` shows a part in these states: `none`, `asks` for whoever has to answer, `waits` for the others until everybody did, `on`, and `ahead` for somebody who has to agree before they join:

```html
<div data-tape-when="asks on waits ahead" hidden><strong data-tape-title></strong> <span data-tape-text></span></div>
<div data-tape-when="asks" hidden><button type="button" data-call-do="refuse">No</button> <button type="button" data-call-do="allow">Allow it</button></div>
<button type="button" data-call-do="stop" data-tape-when="waits on" hidden>Stop</button>
{{if .records}}<div data-tape-when="none">
  <label><input type="checkbox" data-tape-choice="picture" checked> Cameras and screens too</label>
  <label><input type="radio" name="wide" value="no" data-tape-choice="wide" checked> For who is in this call</label>
  <label><input type="radio" name="wide" value="yes" data-tape-choice="wide"> For everybody who can open this</label>
  <button type="button" data-call-do="record">Ask everybody</button></div>{{end}}
```

The title and the text come from the framework, so that everybody reads what really happens. Always show them. `callOn` has `records` when calls can be recorded, and `keeps` with the number of days. `recordings "meetings/4"` lists the recordings of a record that the reader can open, `recordings` without a record lists all of them, and `recording 7` is one: `title`, `at`, `until`, `by`, `names`, `long`, `picture`, `wide`, `back` to the record, `delete` when the reader may delete it, and `src` for a player:

```html
{{with recording (query "id")}}<video controls src="{{.src}}"></video> <a href="{{.src}}&amp;download" download>Download</a>
  {{if .delete}}<button type="button" data-delete-recording="{{.src}}">Delete</button> <a href="/recordings" data-recordings>All recordings</a>{{end}}{{end}}
```

**What it needs.** The browser of whoever records puts everything into one picture and sends it to the server, which takes up to about a megabit a second more from their line. Chrome, Edge, Firefox and new versions of Safari can do it. An hour takes about 400 megabytes, or 30 with the sound alone. The server keeps recordings encrypted beside the [files](#keep-files-with-a-record), each with its own key in the database, so a copy of the directory alone opens none of them. If the server stops, what had arrived is kept.

### Let guests into a call

A meeting can be a call for people outside too. Name a yes or no in the [calendar](#keep-a-calendar) as `Online`. In a meeting with that field on, every guest gets a link of their own in the invitation and in the entry in their calendar. This needs calls, a `Mailer`, the `Address` of the installation and people who sign in. Without one of them the choice is not offered.

The link opens a page of the [portal](#let-customers-sign-in) without signing in. It opens fifteen minutes before the meeting and closes an hour after it, or when the call is over if that is later. Before that the page says when to come back, and goes on by itself. Guests choose the name that others see, and try their camera first. They wait until somebody from your company is in the call. With `Waiting` in `Calls`, `callsNow` and `callOn` tell the people in the meeting at once who is waiting: `waiting` lists the names, and `going` stays false until a colleague is in. When the last colleague leaves, the call ends for the guests after a minute.

A link is for one guest and one meeting. It stops working when the meeting is canceled, when the guest is taken off the list, or when `Online` is turned off. Whoever has the link can come in, so a guest who passes it on lets somebody else in, on two devices at most. That is why colleagues see who is a guest and can take them out. A guest who was taken out cannot come back into that call. Guests see the title of the meeting and the names of the people in the call, and nothing else of your records.

On your call page, a tile of a guest has `data-guest`. A button in the tile with `data-call-do="out"` takes that guest out, after a question:

```html
<template data-call-tile><figure><video autoplay playsinline muted></video><figcaption><span data-call-name></span> <em>Guest</em></figcaption>
  <button type="button" data-call-do="out">Take out</button></figure></template>
```

Hide both with `figure:not([data-guest])` for colleagues. In a form for meetings, `.calls` tells whether to offer the choice and `.online` is its value. Send `asksOnline` next to the checkbox `online`, so that the form also works without scripts.

### Calls on networks that allow only websites

Some offices and hotels let nothing through but websites. For them the server offers a second way that looks like one: TLS at port 443. Give it a name of its own, such as `calls.example.com`, that leads to this server.

With a certificate, the server answers there itself. It reads the files again when they are renewed:

```sh
BINNENKERN_CALLS=3478 BINNENKERN_CALLS_RELAY=calls.example.com:443 \
  BINNENKERN_CALLS_RELAY_CERTIFICATE=/etc/calls/cert.pem BINNENKERN_CALLS_RELAY_KEY=/etc/calls/key.pem binnenkern -app app
```

When a proxy already uses port 443, let it end TLS for that name and pass the plain connection on, as HAProxy or the stream module of nginx do. It cannot be a rule for websites, because this is not HTTP. Leave out the certificate, and the server waits at `127.0.0.1:3479`, or at `BINNENKERN_CALLS_RELAY_LISTEN`.

Browsers try the direct way first and use this one when nothing else works. It leads to the calls of this server and to no other computer, with a password that each browser gets when it joins. It uses IPv4 between the two parts, so the server needs an IPv4 address in `BINNENKERN_CALLS_ADDRESS` or of its own. A program that opens the framework sets `Relay` in `calls.Options`.

### Say who looks after a record

Everybody uses an open channel, but not everybody may rename it. `Keepers` names who may change the records of a list, for people whose role lets them edit it:

```json
"Keepers": {
  "channels": {"Person": "chn_usr_fk", "Explanation": "Only whoever looks after the channel changes it. Ask them or an administrator."},
  "teams": {"Members": true, "Roles": ["project_manager"], "Explanation": "Only members of the team change how it works."}}
```

`Person` is a link to a user, `Members` lets everybody in the [circle](#keep-a-team-private) of the record do it, and `Roles` do it everywhere. Administrators always can. With `"Inside": true` the `Person` has to be in the circle, and as long as they are, only they pass the record on, so that an administrator cannot quietly take a private group away from somebody. Taking them out of it first is possible, and the others in the group see it. `"Before": "mbx_usr_was_fk"` names a second optional link to a user, in which the framework keeps from whom somebody else took the record. Once that person is back in the group, they change it as before and can take it back, so nobody is locked out of what was theirs. It empties when they do. Whoever passes a record on by choice is not kept there. `editable "channels" .chn_id` tells a page whether to offer the change, and the server refuses it with your `Explanation`.

A new record can be made by everybody who may create one. With `"Adds": true`, only its keeper can, which suits a link to a person that follows from another record, such as the lead of a team. `Actions` lists actions that others may run as well, such as taking a free shift.

### Show changes at once

A page with `live` keeps one connection to `GET /api/live` open and renews its regions as soon as something changes, also when another server made the change. There is nothing to set up. The stream says only which lists changed, and only names lists the reader may see. The page then asks for its own HTML, so a value never travels past the rules of a role. Without the stream, such as behind a proxy that holds it back, the page asks every three seconds as before. Let a proxy pass `text/event-stream` without buffering.

A page with `still` instead of `live` has the same scripts and never renews itself.

A page with `data-region` renews only those parts of itself. Inside a component that stands on many pages, use `data-fresh` instead: without regions the page renews as a whole. `data-watch="messages orders"` on a region renews it only for those lists. Mark other parts of the page to show who is there:

| Attribute | Effect |
| --- | --- |
| `data-live="channels/3"` | Hears who writes about this record |
| `data-writing="channels/3"` | Filled with *Ann is writing* |
| `data-person="5"` | Gets `data-here` while that person has a page open |
| `data-present="5"` | Hidden while that person has no page open |
| `data-stick="NAME"` | A list that stays at its end when something is added, unless somebody scrolled up |

A role hears who is present only when it may read the list of people.

These attributes work on any form in a live page:

| Attribute | Effect |
| --- | --- |
| `data-said="Sent"` | The words shown after saving |
| `data-said=""` | Says nothing after saving |
| `data-flow` | For one line after another, as in a chat: the form is empty at once, lines arrive in order, and a refused one comes back |
| `data-enter` | On a text area: Enter sends and Shift Enter starts a new line. On a phone Enter stays a new line. A message sent before the scripts of the page are there goes as soon as they are |
| `data-again="FORM-ID"` | Puts the cursor back in that form, for the next message |
| `data-fresh="KEY"` | Keeps this part of the page up to date while the rest waits for an unsent draft |

### Keep files with a record

`Files` lets people add files to any record they can open. What describes a file is an ordinary resource that you define.

```json
"Files": {"Resource": "files", "About": "fil_about", "Author": "fil_usr_fk", "At": "fil_at", "Title": "fil_title",
  "Type": "fil_type", "Size": "fil_size", "Store": "fil_store", "Key": "fil_key", "Removed": "fil_removed", "MaxMegabytes": 25}
```

`fil_about` is a text with `"any": true`. `fil_title` and `fil_key` need the privacy class `personal`, and `fil_store` and `fil_key` are optional. Give no role access to the resource. `MaxMegabytes` limits one file, up to 100.

The contents lie in a directory of their own, outside the database. Each file is encrypted with its own key, and the key is in the record. Someone who has only the directory can read nothing. When a file is removed, or its record is cleaned up under the privacy rules, the key goes too, so older copies of the directory cannot bring the file back. An older copy of the database still has the key.

A line of a document can have files as well, such as a photo with one check of an inspection. Use the line in `about`, as in `inspection_lines/12`. Whoever reads the line and its document can open them. When a line is taken out, its files move to the document.

Whoever can read the record can open its files. Those of a direct message are for the people in it alone. Only the person who added a file, or an administrator, can remove it. The type comes from the contents, never from the sender. The browser shows pictures, PDFs and plain text, and downloads everything else.

In a page, `attachments "orders" .sor_id` returns `items`, `count` and `may`. These attributes do the rest:

| Attribute | Effect |
| --- | --- |
| `data-answers="Pass"` | On a button in a form. Chooses this value for every question with round buttons that has no answer yet. Answers that somebody gave stay. |
| `data-files="26214400"` | On a form for `/api/attachments` with a hidden `about` and a file input. Takes files dropped anywhere on the record and pictures from the clipboard. The value is the limit in bytes. |
| `data-uploads` | The place in that form for the progress of each upload |
| `data-files-for="FORM"` | On a part of the page, such as the row of a line, whose files go through the `data-files` form with this `id`. That form stands outside any other form. What people drop on the part goes there. |
| `data-choose` | On a button in such a part. Asks for files. With `data-uploads="FORM"` on an element, the progress shows there. |
| `data-pictures` and `data-look="NAME"` | A list, and the links in it that open as pictures one after the other |

Programs use `GET /api/attachments?about=orders/9`, `POST` with `about` and `file` as a form with files, and `GET /attachment/7` for the contents. Agents have the tool `record_files`.

**Where the files are.** Without a setting they lie in `.data/files` of the app. Set `BINNENKERN_FILES`, or `FileDirectory` in a deployment, to another directory that only the server can read. Several servers of one database need the same directory, and every other database needs its own. Back it up together with the database: first the database, then the directory. A restored database needs its own copy of the directory, because removing a file there would remove it for the original as well. This compares the two:

```bash
go run ./cmd/binnenkern -app path/to/app -files check
go run ./cmd/binnenkern -app path/to/app -files clean
```

`clean` also deletes contents without a record that are older than a day, such as those of an upload that broke off.

### Send emails about a record

`Mail` lets people email a document from its record, with a text from a template and the document as a PDF.

```json
"Mail": {
  "Emails": {"Resource": "emails", "About": "eml_about", "Author": "eml_usr_fk", "At": "eml_at", "To": "eml_to", "Copy": "eml_copy",
    "Subject": "eml_subject", "Body": "eml_body", "Files": "eml_files", "Status": "eml_status", "Detail": "eml_detail",
    "Tries": "eml_tries", "Next": "eml_next"},
  "Templates": {"Resource": "email_templates", "Name": "etm_name", "For": "etm_for", "Subject": "etm_subject", "Body": "etm_body"},
  "Company": "cpy_name",
  "Addresses": {"accounts": "acc_email"},
  "People": {"Resource": "contacts", "Address": "con_email", "Parties": {"accounts": "con_acc_fk"}},
  "Records": {"quotes": {"Party": "quo_acc_fk", "Words": {"amount": "quo_amount"}, "Then": "send_quote", "Not": [],
    "Subject": "Quotation {number}", "Body": "Hello {first name},\n\nOur offer for {amount} is attached.\n\n{me}"}}}
```

- `Records` lists what people can write about. `Party` is the link to the customer or supplier, and its addresses are offered. `Person` is the link to one of its people, who comes first. `Subject` and `Body` are the text to start from. `Not` names views of records that must not go out yet.
- Words in braces are filled in. Every record has `{number}`, `{title}`, `{first name}`, `{me}`, `{company}` and `{today}`, and `Words` adds fields. A word without a value disappears together with the space before it. An email with a word that nobody filled in is not sent. A role that cannot open the document of a record starts with an empty text, because the standard one says that the document is attached.
- `Starts` gives records in a view another text to start from, as a list of `{"View", "Subject", "Body"}`. The first view that a record is in counts. A letter about new prices is there only for an agreement whose prices rise soon.
- `Then` is an action that belongs to sending, such as marking a quotation as sent. The person can leave it out.
- `Back` is the action that undoes `Then` when the email does not go out, because its author takes it back or it was kept without a mail server. An answer to a customer then counts as open again. It needs a text field for `Then` under `Emails`, where the email remembers the action.
- `Email` in a role's policy lists the records it writes about. A role without the purpose of a personal address never sees it, neither as a suggestion nor in an email that a colleague wrote. It reads *someone at acme.example* instead.
- `eml_to`, `eml_copy`, `eml_subject`, `eml_body` and `eml_detail` need the privacy class `personal`. `eml_status` needs the values `queued`, `sending`, `sent`, `kept`, `failed` and `canceled`.

An email waits ten seconds, and its author can take it back until then. If the mail server is busy, the app tries again after 1, 4, 16, 64 and 256 minutes. A refusal goes to the author's inbox. If a server stops in the middle of sending, nobody knows whether the email arrived, so the app asks a person instead of sending it twice. The PDF that went out stays with the email, whatever happens to the record later. Cleaning up a person under the privacy rules also clears the emails to them.

In a page, `compose "quotes/5" ""` returns everything the form needs, `emails "quotes" .quo_id` lists what was written, and `writes "quotes" .quo_id` tells whether to offer the button. A form with `data-letter` shows what is typed in elements with `data-mirror="FIELD"`. Programs use `/api/emails`, and agents read emails with `record_emails`.

**Formatting.** Name an optional text field of the emails as `Styled`, with the privacy class `personal` and a limit such as 60000, and put `data-styled` on the text field `body` of a form. People then get buttons for bold, italic, headings, lists, quotes and links, and the usual keys. Typing `- `, `1. `, `# ` or `> ` at the start of a line works too. Put `<textarea name="styled" hidden></textarea>` right after the field, so that a draft keeps its formatting. Such an email goes out both as plain text and with its formatting, and one without formatting stays plain. `emails` returns the formatted text as `styled`, ready to show, and `body` always holds the plain text:

```html
{{if .styled}}<div class="bk-styled">{{.styled}}</div>{{else}}<p>{{.body}}</p>{{end}}
```

The server reads formatting anew, from people inside as well as outside, and keeps only headings, lists, quotes, links and emphasis. Pictures are left out, because loading one tells the sender that somebody reads the email. When the text of a link names another address than the one it opens, the real one stands beside it.

**The mail server** is a setting of the installation. Put it in a file that only the server can read, outside the project, and set `BINNENKERN_MAIL` to its path, or `MailFile` in a deployment:

```json
{"server": "smtp.example.com:587", "user": "office", "password": "...", "from": "Example Shop <office@example.com>", "replyTo": "sales@example.com"}
```

The connection has to be encrypted, with `"security": "starttls"`, which is the default, or `"tls"`. Only a server on the same computer may use `"none"`. The certificate has to be valid today, for this name, and from an authority the computer trusts. When it isn't, nobody signs in, the email waits for the next try, and its page gives the reason. Other trouble before the encryption passes by itself as well. A company that signs its own certificates names a file with that of its authority in `"authority"`. For tests, `{"folder": "/full/path", "from": "test@example.com"}` writes each email to a file and sends nothing. Without a mail server, emails are kept with the record, and people can open them in their own mail program. Start a copy of a database without `BINNENKERN_MAIL`, or it sends what still waits there.

**One email for each of several records.** Link to `/email?about=invoices` with the attribute `data-rows` inside a list, and the numbers of the ticked rows follow as `rows=1,2,3`. The page asks `letters "invoices" "1,2,3" ""` for one ready email per record, each with its own address, words and PDF, and a reason for every record that cannot be written to. A form that posts `do=each`, `about` and `rows` to `/api/emails` sends them, up to 100 at once. `.more` counts the records beyond that. The reply names what went out and what did not, and `sentMails` lists both on the page after it. `do=cancel` with the numbers of the emails in `id` takes back every email that has not left yet.

### Send emails to everybody on a list

`Mailings` in `Mail` sends an email to the people of a campaign, a few at a time:

```json
"Mailings": {"Resource": "campaign_emails", "Of": "cem_cpg_fk", "Going": "running", "Daily": 1000,
  "Subject": "cem_subject", "Body": "cem_body", "Author": "cem_usr_fk", "Days": "cem_days", "Problem": "cem_problem",
  "Status": "cem_status", "Live": "Sending", "Halt": "stop_campaign_email",
  "Members": {"Resource": "campaign_members", "Of": "cpm_cpg_fk", "Scope": "writable", "Answered": "answered",
    "People": ["cpm_led_fk", "cpm_con_fk"], "Names": {"leads": "led_person"}, "Reach": "reach_member", "Hear": "hear_member"},
  "Sent": {"Resource": "campaign_sends", "Mailing": "ces_cem_fk", "Member": "ces_cpm_fk", "Email": "ces_eml_fk", "Day": "ces_day", "Problem": "ces_problem"},
  "Stops": {"leads": "led_no_mail", "contacts": "con_no_mail"}}
```

- **Who gets it:** members in the view `Scope`, while the campaign is in the view `Going` and the email has the status `Live`. Nobody gets the same one twice, and an address that is on the list twice counts once. It goes to exactly the address of that person, and whoever has none that works is skipped and counted in `without`. `Daily` is the most that go out in a day.
- **One after the other:** a second email goes `Days` after the one before it, to whoever got that one and is still in `Scope`.
- **Actions:** `Reach` runs on a member when an email is written, and `Hear` when they answer that email. An automatic answer does not count.
- **How it stops:** each email has a link below it and the headers `List-Unsubscribe` and `List-Unsubscribe-Post`. The link opens a page with a button, because some mail programs open every link. After that, `Stops` is set on everybody with that address, and an email that still waits is not sent.
- **When it cannot work:** without a mail server or an `Address` nothing goes out, because nobody could stop it. The action `Halt` stops it, with the reason in `Problem`, and other mailings go on. When it cannot be written for one person, that person is skipped, with the reason in `Problem` of `Sent`. When nobody of the first five can get it, it goes to the first one after them who can, and it stops when there is none among the next 500. An email that cannot be saved is tried again after ten minutes. Until then `held` has the time and, for administrators, the reason, and it is in their inbox. Starting it again also tries those who were skipped.
- **Others first:** an email to one person goes before the ones to a list, and no more than 40 of those wait at a time.
- `mailing ID` gives a page the counts `sent`, `waiting`, `failed`, `answered` and `next`, a `fault` before anything went out, and `held` when an email could not be saved.

### Take in email

An email from outside can answer a record or open a new one. Add `From` and `Key` to `Emails`, the values `received` and `read` to its status, and `Incoming`:

```json
"Incoming": {
  "Opens": "issues",
  "Values": {"iss_name": "{subject}", "iss_text": "{text}", "iss_address": "{address}", "iss_source": "Email"},
  "Party": "iss_acc_fk", "Person": "iss_con_fk",
  "Then": {"issues": "reopen_issue"},
  "Subject": "We have your message [{number}]",
  "Body": "Thank you. Your number is {number}."}
```

- An answer joins the record of the email it answers, whatever kind of record that is. A number in the subject counts only from an address that took part or belongs to the same customer. A stranger who guesses a number opens a record of their own.
- `Opens` gets everything else. The address finds the person and the customer, and `Subject` and `Body` confirm it once. Automatic replies get no confirmation.
- `Then` is an action for the record that was answered. It runs when its conditions allow it.
- Files in the email join the record under the rules of `Files`. The text of the email before is left out. The same email twice changes nothing.
- An answer waits in the inbox of the people who write about that record, until somebody reads or answers it. A role needs the purpose of the addresses to see who wrote and what.

The mail server hands over each email with a signed call, so the application needs no password of a mailbox. Add a secret of at least 32 letters to the mail settings as `"incoming"`, and let the mail server run this command for the address:

```sh
binnenkern receive -server http://127.0.0.1:8181 < email
```

It reads `BINNENKERN_MAIL`, and it asks the mail server to try again when the application cannot be reached. In Postfix or Exim that is a line in `/etc/aliases`, such as `support: "|/usr/local/bin/binnenkern receive -server http://127.0.0.1:8181"`. A mail service can post the whole email to `/api/mail/incoming` itself. `X-BK-Time` holds the time in seconds and `X-BK-Signature` the HMAC-SHA256 of that time, a dot and the body, in hexadecimal. A call older than five minutes is refused.

### Give people and teams a mailbox

An email about an order belongs to the order. Most other emails belong to a person or a team. `Boxes` in `Mail` gives them a mailbox with conversations:

```json
"Circles": {
  "mailboxes": {"Private": "mbx_private", "Members": "mailbox_members", "Of": "mbm_mbx_fk", "Who": "mbm_usr_fk", "Records": {"conversations": "cnv_mbx_fk"}}
},
"Mail": {
  "Records": {"conversations": {"Subject": "", "Body": ""}},
  "Boxes": {
    "Resource": "mailboxes", "Address": "mbx_address", "Share": "mbx_share", "Signature": "mbx_signature", "Seen": "mbx_seen", "Problem": "mbx_problem",
    "Conversations": {"Resource": "conversations", "Box": "cnv_mbx_fk", "Subject": "cnv_name", "With": "cnv_with", "Start": "cnv_start", "Last": "cnv_last", "State": "cnv_state", "Until": "cnv_until", "Unread": "cnv_unread", "Ours": "cnv_ours", "Share": "cnv_share", "Taker": "cnv_usr_fk", "About": "cnv_about"},
    "Others": {"Resource": "correspondents", "Conversation": "cor_cnv_fk", "Address": "cor_address", "Name": "cor_name"}
  }
}
```

The mailbox is a private circle, so its members are who reads it. It needs incoming email. `Subject`, `With` and `Start`, and the address and the name in `Others`, have the privacy class `personal`. `State` is `open` or `done`, and may also be [`trash`](#keep-both-sides-the-same). Both `Share` fields take `nothing`, `contact`, `subject` or `everything`; the one of a conversation is optional and goes before the one of its mailbox. Nobody edits a conversation or its people as a record. They change when an email arrives or leaves, and through `/api/mailbox`.

An email that arrives for the address of a mailbox joins the conversation it answers, or starts one. When it was sent to two mailboxes, each has a conversation of its own. An answer brings a conversation that was done or put off back to the inbox, and so does an email that could not leave.

Only members read a mailbox. That goes for administrators too: they create it, choose its address and its members, and see `[masked]` in lists and exports. A member may change its name, its signature and what colleagues see. Only a member can let colleagues see more than before, so an administrator from outside cannot open the mailbox of somebody else that way. With `Discussions`, the people in a mailbox get a message in their inbox when somebody else comes in, changes what colleagues see or changes the address. Give the messages a `Rule`, and nobody can remove it. Two mailboxes cannot have the same address. Whoever works with the addresses of customers sees on the page of a customer what the mailbox shares: nothing, that there was contact, the subject as well, or everything.

Pages use these functions:

- `mailboxes`: the mailboxes of the caller, with `unread`, `members` and `team`.
- `inBoxes BOX PART`: 50 conversations in `items`, with `prev` and `next`. A box of 0 means all. The part is `open`, `later`, `waiting`, `mine`, `done`, `all` or `trash`.
- `conversation ID`, `glance ID` and `around BOX PART ID`: a conversation with its people, what the caller may know of it, and its neighbours in the list. `emails` gives its emails.
- `draft`: the sender, the people, the subject and the signature of an answer or a new email.
- `contacted ROUTE ID`: the conversations with a customer or a person, or about another record.
- `inMails TEXT`: a search in the caller's own emails. The command search and `search_texts` look there as well.

A form changes conversations with a post to `/api/mailbox`. `do` is `done`, `open`, `trash`, `later` with `until`, `read`, `unread`, `take`, `leave`, `link` with `about`, or `share` with `share`. `id` names one conversation and `rows` several. A new email is a post to `/api/emails` with `do=send` and `box`, and an answer has `about` instead. `after=done` finishes the conversation at the same time.

#### Read a mailbox at a mail provider

When the mailbox lives elsewhere, add it to the mail settings. They stay on the server, never in the application folder:

```json
"boxes": [
  {"address": "sales@example.com", "imap": "imap.example.com:993", "user": "sales@example.com", "password": "...", "server": "smtp.example.com:587", "sent": "Sent", "days": 30}
]
```

Every minute the server fetches what is new in the inbox, and in `sent` what somebody wrote in another program. It only reads: nothing is marked, moved or deleted at the provider. The first time it goes back `days`, and what is older stays there. An email from this mailbox leaves through `server`. When something is wrong, such as a changed password, the reason stands in the field `Problem`, and the next try follows. An email that the provider cannot hand over waits, and the others come in.

The connection to the mailbox is encrypted with `"security": "tls"`, which is the default, or `"starttls"`, and the one to `server` with `"sendSecurity"`. The same rules hold as for the mail server: a password never leaves without encryption, except to the same computer with `"none"`. `"authority"` counts for both connections.

#### Sign in with Google or Microsoft

People can also connect a mailbox at Google or Microsoft themselves. They sign in at the provider, so no password comes to your server. It needs [sign-in in the application](#people-who-sign-in-with-a-password), because the access belongs to the person who gave it.

An administrator registers your application once at the provider, as a web application, and gives it this redirect address: your own address followed by `/api/mailbox/google` or `/api/mailbox/microsoft`. The two codes that come back go in the application. Without them no button is offered.

| Provider | To read | To send as well |
| --- | --- | --- |
| Google, with the Gmail API turned on | `gmail.readonly` | `gmail.send` |
| Microsoft | `offline_access`, `User.Read`, `Mail.Read` | `Mail.Send` |

Whoever connects a mailbox chooses to only read or to send as well, and from how many days back: 1, 3, 7, 14, 30 or 90. The inbox and the sent emails are read. Nothing is ever marked, moved or deleted at the provider. With only reading, nothing leaves either: an email that somebody writes from such a mailbox is kept and not sent. The provider would refuse it as well, unless somebody allowed this application to send before. Then `strict` in `.now` is false.

A page builds this with two functions and one address:

```html
{{with mailSignIn .id}}
  {{if .now}}Connected with {{.now.name}}{{else}}
  <form method="post" action="/api/mailbox/sign-in" data-away>
    <input type="hidden" name="box" value="{{$.id}}">
    <select name="days">{{range .days}}<option>{{.}}</option>{{end}}</select>
    <label><input type="checkbox" name="send" value="true"> Send as well</label>
    {{range .providers}}<button name="start" value="{{.id}}">Sign in with {{.name}}</button>{{end}}
  </form>{{end}}
{{end}}
```

`data-away` takes people to the provider. They come back to the page of the mailbox with `mail` in the address, and `mailSignIn` has the sentence for it in `said`. `.now` tells who signed in, whether it sends, from when it reads and whether it ended. To end it, send `do=disconnect` and `box` to `/api/mailbox/` with the name of the provider. For an administrator, `mailApps` lists the providers with their redirect address and permissions. Send `do=app` with `client` and `secret` to the address of the provider to set it up, and `do=forget` to remove it with all its mailboxes.

- Only somebody in the mailbox connects it, with the account that has the address of the mailbox. Administrators can disconnect it.
- The secret and the access are encrypted with the key of the server and never shown again. In `KeyDirectory` they turn with the other keys.
- The access ends when the provider ends it, and when whoever signed in leaves the mailbox or loses their sign-in. It rests while the mailbox has another address. `Problem` says so, and somebody in the mailbox can sign in again. What came in since the last sign-in is then read as well, also when that is longer ago than the chosen days, and no email comes twice.
- As long as the project at Google is in testing, Google ends each sign-in after 7 days.
- An email that comes back to the inbox, for example out of spam, is found within a quarter of an hour when it came in less than a week ago. An older one is not. One of more than 30 MB is left out.
- An email that the provider does not hand over holds up no other. `Problem` counts it, and the server keeps trying for a week. One that somebody throws away or files in the meantime stays out.
- Somebody can choose fewer days or only reading while the sign-in still works. That holds from then on. With as many days, reading goes on where it was. Emails that came in before stay here. Google keeps an earlier right to send until the mailbox is disconnected, so disconnect it first to withdraw that too.
- With several servers, one that cannot reach the provider leaves the mailbox to the others.
- Disconnecting withdraws the access at Google, except when another mailbox uses the same account. Microsoft has no way to do that, so the page asks people to remove the application in their account.
- What was read stays when a mailbox is disconnected.
- A mailbox in the mail settings of the server goes by those, and gets no button.
- It does not keep both sides the same.

#### Keep both sides the same

People also read their email on a phone. With `"both": true` in the settings of the mailbox, what somebody does on one side is so on the other within a minute:

| Here | At the provider |
| --- | --- |
| Read or unread | Read or unread |
| Done | In the archive |
| Back to the inbox | In the inbox |
| Deleted | In the trash |
| Sent | In the folder with what was sent |

The application needs two more parts for it. The state of a conversation takes a third value, `trash`, and `Copies` in `Boxes` names a list that only the framework writes:

```json
"Copies": {"Resource": "email_copies", "Email": "ecp_eml_fk", "Box": "ecp_mbx_fk", "Folder": "ecp_folder", "Name": "ecp_name", "Mark": "ecp_mark", "Epoch": "ecp_epoch", "Number": "ecp_number", "Read": "ecp_read", "Want": "ecp_want"}
```

`Name` has the privacy class `personal`, and `Folder`, `Name`, `Mark`, `Epoch` and `Want` are optional. No role sees the list. An administrator sees only the numbers of its records. Without the third value, nobody can delete a conversation.

- The provider says which folders are for sent, archived and deleted emails. When it doesn't, name them in the settings with `"sent"`, `"archive"` and `"trash"`. They have to differ, also from the inbox. When one is missing, the field `Problem` says so, and changes and sent emails that need it wait.
- A conversation is done when none of its emails is left in the inbox of the provider, and deleted when all that came in are deleted. One email that somebody deleted alone has `gone` in `emails`.
- An answer brings a conversation back to the inbox, also when somebody has read it on a phone first.
- An email in a folder that a person made counts as archived, and one marked as junk as deleted. Twenty of those folders are compared each minute, so with more of them it takes longer.
- When both sides changed the same email, what was done here counts.
- A change waits when the connection breaks or the provider refuses it, and nothing comes twice. After a few tries, `Problem` holds the reason, and the next ones follow at most an hour apart.
- Before an email is moved, the server checks that it is the right one. The sender chooses the Message-ID, so the check also uses how the email arrived. A second email with the same Message-ID isn't shown here and changes nothing.
- An email without a Message-ID is read, but not kept the same. Neither is one that somebody sends to their own address.
- Some providers give what leaves a Message-ID of their own. The email here then takes it over. What leaves from here says its own name in the header `X-Own-Message-Id`, so an answer written on a phone is never taken for it.
- A new email that the provider cannot hand over, or that cannot be saved here, waits. Later emails and changes go on, `Problem` says how many are missing, and the server keeps trying, at most an hour apart. `Seen` needs a limit of 200 for it. `Want` needs one of at least 40.
- A folder that the provider no longer names counts as deleted after a few rounds, and only when it cannot be opened either.
- When the provider changes the Message-ID and also takes out `X-Own-Message-Id`, a sent email is in the conversation twice.
- What a person deletes goes to the trash on both sides, never further. The provider empties its trash by its own rules. Here a deleted conversation stays, and somebody can bring it back. Only the members of the mailbox see it, also when it was shared.
- The first round compares the last `days`. What is read or finished on one side then becomes so on the other. Older emails stay as they are. After a move to another provider, what it doesn't have stays here as it is.
- Forgetting a person clears their emails here. At the provider, somebody has to delete them.
- When a server stops right after it asked the provider for a change, nobody knows whether it was done. The next round asks for it again, or for what somebody here wants by then.
- Of several servers on one database, one works on a mailbox, also without `"both"`. It keeps the mailbox until it stops or cannot reach the provider, and then another one takes over within about a minute. When a server disappears from the network without a word, the database notices that first, which can take a minute more. A process that hangs while its connection to the database stays open keeps the mailbox, so stop it or start it again.
- A server that comes back to life halfway sees that it no longer has the mailbox and stops. Two things can still arrive at the provider: a command that was already on its way, and the next command of a virtual machine that was paused, because its clock stood still as well.
- An email that leaves is claimed by one server first. When that server stops while it sends, the email counts as failed after ten minutes, and only a person sends it again. When the server turns out to have been slow and the email did leave, it becomes sent after all, also when somebody canceled it or put it in the queue again.

Try it with one mailbox first. The provider needs IMAP with a password, or a password for apps.

### Keep a calendar

`Calendar` makes a list a calendar. A meeting is an ordinary record, and the people in it are its [lines](#documents-with-lines), so both are saved, checked and backed up with the rest.

```json
"Calendar": {
  "Meetings": {"Resource": "meetings", "Title": "mee_name", "Start": "mee_start", "End": "mee_end", "Zone": "mee_zone", "Whole": "mee_whole",
    "Place": "mee_place", "Text": "mee_text", "About": "mee_about", "Organizer": "mee_usr_fk", "Private": "mee_private", "Free": "mee_free", "Online": "mee_online",
    "Repeat": "mee_repeat", "Last": "mee_last", "Uid": "mee_uid", "Sequence": "mee_sequence", "Canceled": "mee_canceled"},
  "People": {"Resource": "meeting_people", "Meeting": "mep_mee_fk", "User": "mep_usr_fk", "Contact": "mep_con_fk",
    "Address": "mep_address", "Name": "mep_name", "Answer": "mep_answer", "For": "mep_for"},
  "Changes": {"Resource": "meeting_changes", "Meeting": "mec_mee_fk", "Was": "mec_was", "Start": "mec_start", "End": "mec_end",
    "Skipped": "mec_skipped", "Person": "mec_mep_fk", "Answer": "mec_answer"},
  "Feeds": {"Resource": "calendar_feeds", "Person": "cfd_usr_fk", "Hash": "cfd_hash", "At": "cfd_at"},
  "Email": "eml_calendar", "Hours": "emp_cal_fk", "Usual": 1, "Address": "emp_email", "Away": "leave", "Remind": 15, "Page": "calendar"}
```

- `Start` and `End` are moments in UTC, and `Zone` is where the clock of the meeting hangs. A meeting at nine stays at nine when the clocks change. A meeting of `Whole` days ends at midnight after its last day. A meeting lasts at most 31 days.
- `About` takes any record. `Free` marks a meeting that leaves the time free, such as a birthday.
- `Last`, `Uid`, `Sequence`, `Canceled`, `Answer` and `For` are derived. The answers are `Open`, `Yes`, `No` and `Maybe`, and one counts only for the time it was given for. When the meeting moves, people are asked again.
- `Changes` keeps what differs on one day of a series: another time, none at all, or another answer. Nobody opens this list, nor `Feeds`.
- `Hours` is the field with the [opening hours](#measure-time-against-a-promise) of a person, on the record that [People](#people-and-their-manager) ties to the user, and `Address` the one with the address at work. `Usual` is for everybody without hours. `Away` names [Ranges](#days-in-a-row), such as leave.
- `Remind` is how many minutes before the start a meeting is in the inbox.

**Who sees what.** The people in a meeting read it. Whoever reads the record a meeting is about, reads the meeting too. One about nothing follows the policy of the role. A private meeting is only for the people in it, and an administrator is no exception. Everybody else sees that somebody is busy, without a title, a place or a reason. Only the organizer changes a meeting. The local demo without identities has no such limits.

**Repeating.** `Repeat` holds a rule such as `FREQ=WEEKLY;BYDAY=MO,WE;UNTIL=20270630`. It can be daily, weekly on some days, monthly on a date or on a weekday such as `BYDAY=2TU`, or yearly, with `INTERVAL`, and with `UNTIL` or a `COUNT` up to 1,000. A page or a request reads only the days it shows, so a series without an end costs no more than another one.

**Pages.** These functions return what the caller may see:

- `calendar "week" "2027-01-05" "2,3"` lays out a `day`, `week`, `month` or `list` for up to eight people.
- `meeting $id (query "was")` returns one meeting, and `new_meeting "accounts/1"` the start of a new one: the next half hour in which you are free, and the people of that customer.
- `meetings_of "accounts/1"` returns the next and past meetings about a record, and `agenda` those of today.
- `feed`, `zones` and `booking $id` fill the settings.

Give the calendar `data-calendar`, a day `data-day`, and a meeting `data-key` and `data-steers`. The framework then lets people drag and stretch it, and Shift with an arrow does the same. Alt and Shift with up or down change the end. A form with `data-meeting-form` also works without a script. Moving shows a message with *Undo*.

**Invitations.** Set `Email` to an optional field of the [emails](#send-emails-about-a-record) with the privacy class `personal`. Contacts and addresses outside then get an invitation that their calendar program understands, again when the time, the place or the title changes, and a cancellation when it is off. Colleagues hear of it in their inbox. Guests see no addresses of other guests. An email waits ten seconds, so what you undo at once tells nobody anything. An answer comes in like other [email](#take-in-email). It counts only from the address that was invited, and any other stays an ordinary email.

**A calendar from elsewhere.** With `Outside`, people add the address of a calendar that they keep in another program, and its events stand beside their meetings:

```json
"Outside": {"Resource": "outside_calendars", "Person": "ocl_usr_fk", "Name": "ocl_name", "Address": "ocl_address", "At": "ocl_at", "Problem": "ocl_problem",
  "Events": {"Resource": "outside_events", "Calendar": "oev_ocl_fk", "Key": "oev_key", "Title": "oev_title", "Place": "oev_place",
    "Start": "oev_start", "End": "oev_end", "Zone": "oev_zone", "Whole": "oev_whole", "Free": "oev_free",
    "Repeat": "oev_repeat", "Last": "oev_last", "Skip": "oev_skip"}}
```

The server reads each address every half hour, and an hour after a problem, which then stands in `Problem`. The address is kept encrypted and never shown again, because it is often the only key to that calendar. An address inside the own network is refused, also when a server outside points to one. Only its owner sees what an event is. Colleagues, the search for a free time and the booking page only learn that the person is busy. The events cannot be changed here, and nobody opens the two lists. A person can add up to five calendars. `outside_calendars` returns them for the settings, and `POST /api/calendar/outside` adds and removes them.

**An address for other programs.** With `Feeds`, everybody can make a secret address that a phone or another calendar program reads. It is shown once, because only a hash of it is kept, and it is not written to the log. Make a new one or turn it off at any time. Without identities there are no feeds.

**Over HTTP.** `GET /api/calendar?view=week&date=2027-01-05&people=2,3` returns the days. `/api/calendar/free?people=2,3&minutes=30&from=2027-01-05&days=14` returns times in which everybody works and is free. `POST /api/calendar` plans and changes:

```json
{"do": "plan", "title": "Demo", "start": "2027-01-12T10:00", "minutes": 45, "zone": "Europe/Berlin", "about": "leads/4",
  "people": [2, {"contact": 201}, {"address": "guest@example.com"}], "repeat": "FREQ=WEEKLY;COUNT=4"}
```

`do` is `plan`, `change`, `move`, `cancel`, `restore`, `reset` or `answer`. For a series, `was` names the day and `scope` is `one`, `following` or `all`. Agents have the tools `calendar`, `get_meeting`, `find_free_time`, `plan_meeting`, `move_meeting`, `cancel_meeting` and `answer_meeting`, with the rights of their user.

### Let people outside choose a time

`Booking` in the calendar gives somebody a page in the [portal](#let-customers-sign-in) that needs no sign-in:

```json
"Booking": {"Resource": "booking_pages", "Person": "bkp_usr_fk", "Word": "bkp_word", "Title": "bkp_name", "Text": "bkp_text", "Place": "bkp_place", "Online": "bkp_online",
  "Zone": "bkp_zone", "Length": "bkp_length", "Buffer": "bkp_buffer", "Notice": "bkp_notice", "Ahead": "bkp_ahead", "Active": "bkp_active",
  "Hours": {"Resource": "booking_hours", "Day": "bkh_day", "From": "bkh_from", "To": "bkh_to"}, "Hourly": 20}
```

The address is `/portal/meet/` with the `Word`. `Hours` are lines with a weekday and times such as `09:00`, in the `Zone` of the page. `Length` and `Buffer` are minutes, `Notice` is the hours before the first time and `Ahead` the days that can be chosen. `Online` is an optional yes or no: these meetings are [calls](#let-guests-into-a-call), and the visitor gets a link to theirs.

Visitors see free times in their own time zone, and never why another time is taken. The framework looks once more when somebody takes a time, so two visitors cannot get the same one. The visitor first gets an email with a link and confirms the time there, within two hours. Until then nothing is in the calendar, so nobody can fill it with addresses that are not theirs. After that the invitation follows. This needs a `Mailer` and the `Address` of the installation, and without them the page takes no times. The rules against abuse are those of the public forms of the portal: after `Hourly` times in an hour from everybody (20 by default) the page asks each browser for some work first. One email address takes at most three times in a day.

The link that confirmed the time stays the key to it. With it the visitor can later choose another time or cancel, without signing in. A new time replaces the old one in the same meeting, so everybody keeps one entry in their calendar, and the person who was booked hears about both.

### Run work on a date or a schedule

`Schedules` runs an action without a person. One kind follows a date of each record, such as the next bill of a contract. The other follows the calendar, such as every Monday.

```json
"Schedules": {
  "Page": "schedules",
  "Log": {"Resource": "schedule_log", "Schedule": "scl_schedule", "Status": "scl_status", "Day": "scl_day", "At": "scl_at",
    "Person": "scl_usr_fk", "Done": "scl_done", "Failed": "scl_failed", "Detail": "scl_detail"},
  "Items": {
    "recurring_bills": {
      "Label": "Recurring bills", "Resource": "recurring_bills", "Scope": "active", "Do": "make_bill", "Date": "rbl_next",
      "Repeat": {"Every": "rbl_every", "Steps": {"Week": "7d", "Month": "1m", "Year": "12m"}, "Day": "rbl_day",
        "Until": "rbl_until", "Last": {"rbl_status": "Ended"}},
      "Roles": ["finance"], "Result": "/bills"},
    "payment_reminders": {
      "Label": "Payment reminders", "Resource": "accounts", "Do": "propose_reminder", "Every": "week", "On": "monday",
      "Having": {"invoice_parts": "overdue"}, "Without": {"reminders": "lately"}, "Roles": ["finance"]}}}
```

- `Do` is an ordinary action. It runs once for every record in `Scope` that is due, with its own conditions and everything it starts. An input it needs must have a default.
- `Date` names the field to follow. `Days` moves the run away from it: `-10` is ten days before.
- `Repeat` moves the date on when the action is done, in the same save. It also does so when a person runs the action early, so nothing is made twice. `Steps` gives the length of each value of `Every` in days or months. `Day` remembers the day of the month, so that a date on the 31st comes back to the 31st after February. After `Until` the date is cleared and `Last` is set. `"Rest": true` keeps one more date after `Until`, for what can only be billed when it is over. `"Length": "12m"` takes the place of `Every` and `Steps` when every record moves by the same time, such as a price that rises once a year.
- `"First": {"From": ["agr_start", "agr_next"], "With": "agr_term"}` under `Repeat` fills the date when it is empty: one length after the first of those dates that is there, and again until it lies ahead. It does so only for a record with a value in `With`, so an agreement without a term gets no date for a new one.
- `Every` is `day`, `week` or `month`, and `On` is a weekday or a day of the month.
- `"Within": 14` leaves a record alone when more days than that have passed since it was due. Without it, one that `Without` held back runs as soon as nothing holds it.
- `Past` also takes dates from before the schedule first ran or was paused, for records that are planned in advance.
- `Having` and `Without` look at the records that refer to this one, each with a view: a customer who has overdue invoices and got no reminder lately. `Of` looks at the record that a field links to. Both count again right before each record, so two deliveries to one customer do not both lead to a question.
- `"Off": true` waits until somebody starts the schedule. Use it for what not every company wants, such as emails to customers. What happened before the start is left alone.
- `With` gives an action the values it would ask a person for, such as `{"inv_until": "$lastMonthEnd"}`. When the action finds nothing to include, the record is skipped and that is no failure.
- `Roles` may pause the schedule, start it again and run it now. An administrator always can.
- `scl_status` needs the values `Running`, `Ran`, `Paused` and `Resumed`. Nobody writes the log by hand.

**After the server was off**, a schedule that follows a date with `Repeat` makes up for every date it missed, in order. One that follows the calendar runs once. A first date with more than 60 missed ones is refused as a mistake. Pausing works the same way: repeated dates are made up for when the schedule starts again, so move the next date of a record to leave some out.

**When something fails**, the rest goes on. The record and the reason are in the log and in the inbox of the roles that look after the schedule. It is tried again when the record changes, when a person asks and on the next day.

In a page, `schedules` returns each schedule with its next day, how many records are due, its last runs and whether the caller may change it. `upcoming "recurring_bills" .rbl_id 6` returns the next dates of one record. Post `name` and `do`, which is `pause`, `resume` or `run`, to `/api/schedules`, and `GET` it for the same list.

Set `BINNENKERN_SCHEDULES=off`, or `HoldSchedules` in the Go options, for a copy of a database that should not do any work by itself. People can still run a schedule there. Tests need it too when their data has dates that pass.

### Support looks at a workspace

`Support` lets whoever runs the service look at the real pages of a company, after an administrator of that company says yes. Without this block nobody can ask. It needs PostgreSQL and the [fleet desk](OPERATOR.md):

```json
"Support": {
  "Page": "support_access",
  "Roles": ["sales", "finance"],
  "Plain": ["home", "search"],
  "Without": ["payslips"],
  "Shown": ["*.unit", "products.name"],
  "Masked": ["time.rate"]
}
```

`Page` is where administrators answer, stop and read back. `Roles` are the ones whose pages they can give. Support opens the lists and records of that role, and of the pages without records only those in `Plain`, so a page that you add later stays closed until you list it. `Without` are records that it never sees. The records of mail, chats, documents, files, calls, meetings, the assistant, automations and online payments are always left out.

Support reads choices, numbers and dates. Where the title of a record is masked, its number stands instead. Every text is masked, unless `Shown` names it as `resource.field`, or as `*.field` for every record except a company's own lists and fields. Name only texts that no action fills from a masked one: the title of an order or an entry is something that people wrote. `Masked` takes a text out again, and also hides a number or a date. An administrator can tick personal data for one visit, which opens the texts. Private fields stay closed even then.

In a page `supportAccess` has the requests and visits as `asked`, `open` and `past`, with the `roles` to choose from. `supportSeen` with the number of a visit has what was opened, with everything that each address asked for. Both take the number in `more` to go on with older ones, and both are empty for anybody but an administrator. A form that posts to `/api/support-access` with `op` as `approve`, `refuse` or `stop` answers.

Only functions that are known to read no more than support may see work on its pages. The others answer as if there was nothing.

### Let an administrator refuse a record

`SaveRules` lets an administrator say what a record needs before anybody can save it, in a sentence of their own: a large order needs the purchase order number of the customer. An ordinary list keeps the rules:

```json
"SaveRules": {"Page": "save_rules", "Resource": "save_rules", "Say": "svr_say", "On": "svr_on",
  "Rule": "svr_rule", "Person": "svr_usr_fk", "Resources": ["orders", "leads"]}
```

`Say` and `Rule` are texts, `On` is yes or no, and `Person` links to who saved the rule last. `Resources` are the records that can have rules. Lists that an administrator added count by themselves. Nobody writes in the list directly.

```json
{"op": "save", "say": "A large order needs the purchase order number of the customer",
  "rule": {"of": "orders", "if": [{"field": "sor_amount", "op": "gt", "values": ["10000"]},
    {"field": "sor_reference", "op": "missing"}]}}
```

The conditions say what may **not** be saved. They are those of automations, below, also on the lines and on the record that a link names, and `"any": true` lets one be enough. A personal field takes only `present` and `missing`, so what it says never gets into a rule.

- **Every way in keeps to it:** forms, lists, imports, the API, the portal, actions and the assistant. An import refuses only the rows that break a rule. An automation that breaks one fails, and the inbox says why.
- **What the application does on its own goes through,** such as taking in an email, because nobody is there to repair it. The page of the rule counts it. A schedule, a document from another company, erasing a person and undoing a merge go through as well.
- **Records that break a new rule stay as they are.** People can still change everything the rule is not about. A change is refused when a record begins to break the rule, or when it breaks it and a field of the rule changes. A number that the application works out, such as what a customer owes, does not count as such a change: a payment never waits for a rule about the customer. An order that is too large already can therefore still grow.
- **A refusal tells nothing new.** Somebody who does not see the list, or not every field of the rule, reads its number instead of the sentence. Customers in the portal read `outside` from the rule, or a neutral sentence.
- **Companies that share a list** keep to the rules of the first one about it.
- **A rule can stop working,** when a record that it names was merged, a choice got another name or a field is gone. It then refuses nothing, and it waits in the inbox of administrators.

| Function | What it gives |
|---|---|
| `saveRules` | Every rule with `say`, `on`, `words` that say when it refuses, `breaking` and `problem` when it can no longer work. |
| `saveRule ID` | What a form needs for one rule, or for a new one with 0, with the `records` that break it now and the roles in `unseen` that do not see every field. It follows the rule in the `_rule` parameter of the page. |

Send changes to `/api/save-rules` with `op`: `save`, `on`, `off` and `delete`, or `try` to see which records break a rule without saving it. A form with `data-rule` works here as it does for automations.

### Let an administrator make automations

`Automations` lets an administrator decide what happens by itself, without a new version: new urgent work goes to the next person, a task gets a message two days before its date, or every Monday brings a new one. Two ordinary lists keep the rules and what they did:

```json
"Automations": {"Page": "automations", "Resources": ["tasks", "leads"],
  "Rules": {"Resource": "automations", "Name": "aut_name", "On": "aut_on", "Rule": "aut_rule",
    "Person": "aut_usr_fk", "Since": "aut_since"},
  "Runs": {"Resource": "automation_runs", "Rule": "aur_aut_fk", "About": "aur_about", "Status": "aur_status",
    "At": "aur_at", "Through": "aur_through", "Detail": "aur_detail",
    "By": "aur_usr_fk", "Until": "aur_until", "Left": "aur_left"}}
```

`Resources` are the records that rules can follow and change. Lists that an administrator added count by themselves. The field for the status has the choices `Waiting`, `Done`, `Skipped`, `Failed` and `Paused`, and nobody writes in either list directly. `By` links to who pressed a button. `Until` and `Left` are optional texts for rules that wait, and `Left` needs room for a whole rule, such as a `limit` of 32000. Leave out `By` for no buttons, and `Until` and `Left` together with `Paused` for no waiting.

A rule has a start, conditions and up to twenty steps, with those in branches included:

```json
{"op": "save", "name": "Urgent work skips triage", "rule": {"of": "tasks", "when": {"kind": "fits"},
  "if": [{"field": "tsk_priority", "op": "eq", "values": ["High"]}],
  "then": [{"do": "turns", "field": "tsk_usr_owner_fk", "people": [2, 4]},
    {"do": "set", "values": {"tsk_dueDate": "$tomorrow"}}]}}
```

| Part | What it takes |
|---|---|
| `when.kind` | `created`; `changed` with `field` and maybe the new values in `to`; `fits` for a record that begins to meet the conditions; `date` with `field` and `days`, where `-2` is two days before; `every` with `day`, `week` or `month` and the day in `on`; or `button`, below. |
| `if` | Fields compared with `eq`, `not`, `gt`, `gte`, `lt`, `lte`, `present` or `missing`. In a text, `contains` and `without` look for words with commas between them. `"any": true` lets one condition be enough. `sor_acc_fk.acc_limit` looks at the record that a link names, and `order_lines.sol_discount` at the lines, below. |
| `then.do` | `set` fills in `values`. `turns` gives the record to the next of `people`. `run` does an `action` that asks nothing. `create` adds a record to the list in `create`. `write` puts `text` on the record as a message, where `{Due}` stands for a value and `@Name` tells somebody. `choose`, `wait`, `email`, `call` and `event` are below. |

A value such as `$tsk_name` comes from the record, and `$in7days` is a day from now.

A change is saved first, together with the runs it starts. A server then does each run on its own, usually within a second. So an automation never stops anybody from saving. The rules in the next section do that. All steps of a run are saved together, or none of them, and the rules of your application hold for each. A wait splits a run into parts, and each part is saved on its own. A record that no longer meets the conditions is skipped. A rule can start another one, but never itself again, and a chain ends after five. A rule on a date or a day also makes up for the time the server was off, from the day it was switched on. A rule keeps its last 1,000 runs.

Only an administrator makes rules, because they work without the limits of a role. What fails waits in the inbox of administrators with the reason, when `Page` names a page of yours. The history of a record names the automation. Add an optional text field to your messages and name it as `Rule` under `Discussions.Messages`, so that a message says which automation wrote it.

| Function | What it gives |
|---|---|
| `automations` | Every rule with `name`, `on`, `words` that say what it does, `done`, `failed`, `paused`, `last` and `problem` when it can no longer work. |
| `automation ID` | What a form needs for one rule, or for a new one with 0. It follows the rule in the `_rule` parameter of the page. |
| `automationRuns ID` | The last runs of one rule, or of all with 0, with `status`, `at`, `lines` and the record. One that waits has `until`, and `still` says what it has left. |
| `buttons ROUTE ID` | The buttons that the reader gets on a record now, with `id`, `label` and `name`. `busy` tells that the rule is at work for this record. |
| `paused ROUTE ID` | The runs that wait to go on with a record, with `id`, `name` and the moment `until`, for whoever may change the record or gets the button of that rule. `until` is empty for whoever may not read the date that it follows. An administrator also gets `rule` and `still`, what it does then. |

Send changes to `/api/automations` with `op`: `save`, `on`, `off` and `delete` for a rule, `again` and `leave` for a run that failed, `now` and `leave` for one that waits, and `try` to see which records a rule fits and what it would do with the latest, without saving. Send the `until` that the page shows along with `now`, so that an old page does not skip the next wait. In a form with `data-rule`, the framework keeps the rule while somebody makes it.

**Branches.** `choose` does the steps of the first branch that fits, and only those. The last branch may leave out its conditions, and then it stands for everything else. A rule has up to six branches in one place, and a branch holds no other choice.

```json
{"do": "choose", "branches": [
  {"if": [{"field": "sor_amount", "op": "gte", "values": ["1000"]}], "then": [{"do": "write", "text": "@Alex, a large one."}]},
  {"then": [{"do": "set", "values": {"sor_due": "$in7days"}}]}]}
```

**The record that a link names.** A condition in a rule, a branch or a rule for saving can look one link further: `{"field": "sor_acc_fk.acc_status", "op": "eq", "values": ["On hold"]}`. The link names one record, and personal and private fields, people and the records that the framework keeps for itself stay out. Without that record the condition is not met, also not with `missing`. Only the record itself starts a rule. When the customer changes, nothing starts for the orders.

**A button.** `{"kind": "button", "label": "Ask for approval", "roles": ["sales"]}` puts a button on the records that meet the conditions, for the roles you name. An administrator gets it when `admin` is one of them. Show it with `buttons`:

```html
{{range buttons "orders" .id}}<form method="post" action="/api/automations/press">
  <input type="hidden" name="id" value="{{.id}}"><input type="hidden" name="record" value="orders/{{$.id}}">
  <button {{if .busy}}disabled{{end}}>{{.label}}</button></form>{{end}}
```

Whoever presses it has to see the record. The steps go further than the role itself may, so the maker of the rule decides who gets that. The run says who pressed, and until it is done the button cannot be pressed again for that record.

**The lines of a document.** `{"field": "order_lines.sol_discount", "op": "gt", "values": ["20"]}` holds when one line is like that. Several conditions about the same lines are all about one and the same line, unless `"any": true` lets one be enough. A rule for saving refuses a line that becomes so. A line that was so already holds up nothing else, and people can take it out. With `fits`, a run also starts when only a line changed.

**Waiting.** `{"do": "wait", "days": 3}` or `"hours": 4` holds a run up between two steps. `{"do": "wait", "field": "sor_due", "days": -2}` waits until two days before a date of the record, and moves along when somebody changes that date. With `"time": "09:00"` a wait of days or for a date ends at that time of day, in the time zone of the company. Without days or a date it ends the next time the clock says so, which keeps an email out of the night. A date that has passed holds up nothing, and without a date the rest does not happen. A wait stands between steps, not inside a branch.

- What came before the wait is saved, and the run rests with the steps it still has. A rule that somebody changes meanwhile does not change them.
- After the wait, the record has to meet the conditions still, and a value in `to` has to be there still. A condition that the earlier steps ended themselves no longer counts, so a rule for new work can open it first.
- When the same change starts the rule again for a record, the new run takes the place of the one that waits, also when it has nothing to wait for. After two records become one, the run that began last goes on. The other one ends when its time comes, and undoing that later does not bring it back. Runs that the calendar starts stay apart.
- A condition such as “is today” means the day on which the wait began.
- When the private values of a record are erased, its runs end and what they said is removed.
- Switching a rule off ends what waits. A server that was off goes on with what is due.
- A run that fails after a wait goes on from there when somebody runs it again.

**Emails.** `email` needs the emails of the section above. It takes a `subject` and a `text` with values in braces, `"document": true` for the PDF, and addresses in `to`. Without `to` it goes to the contact of the record. The email waits in the same queue as one that somebody writes, and it is saved together with the other steps, so it never goes out for a change that failed. A rule sends up to 500 emails a day and three about one record. They carry `Auto-Submitted: auto-generated`, so that answering machines keep quiet. Add an optional text field to your emails and name it as `Rule` under `Mail.Emails`, so that an email says which automation wrote it. The step is offered only with that field.

**Calls to other services.** `call` sends JSON to a service outside, such as a chat program or a carrier. It needs two more lists:

```json
"Services": {"Resource": "automation_services", "Name": "svc_name", "Host": "svc_host",
  "Secret": "svc_secret", "Repeats": "svc_repeats"},
"Calls": {"Resource": "automation_calls", "Run": "acl_aur_fk", "Service": "acl_svc_fk", "Status": "acl_status",
  "At": "acl_at", "Next": "acl_next", "Tries": "acl_tries", "Request": "acl_request", "Detail": "acl_detail"}
```

`Secret` is a private field. The status has the choices `Waiting`, `Calling`, `Done`, `Failed` and `Left`. The run is optional, because a test has none.

- An administrator names a service once, with its address and maybe a header with a key. A rule only chooses it: `{"do": "call", "service": 1, "path": "/orders/{number}", "send": [{"name": "text", "text": "New order {number}"}]}`. `method` is `POST`, `PUT`, `PATCH` or `DELETE`. A name with a dot, such as `order.amount`, makes an object in the object.
- The address and the key are encrypted with `services.key` in the directory of the files, and nobody can read them again. Several servers need the same directory. Without that file somebody has to fill in each service again, so keep it in a backup, apart from the one of the database.
- Addresses in your own network, on the server itself and of cloud machines are refused, when somebody types them and again when the call connects. Redirects are not followed. `BINNENKERN_INSIDE_SERVICES=10.0.0.8:8080` allows one after all, for whoever runs the server.
- A call leaves after the change is saved, so a slow service holds up nobody. Each has an `Idempotency-Key` that stays the same. It goes again by itself, up to six times in about six hours, when certainly nothing arrived or when a repeat does no harm: with `PUT` and `DELETE`, or with a service that is marked to skip what it already had. After any other failure it waits in the inbox, because the service may have had it, and an administrator decides.
- What was sent is deleted as soon as the call is done. The first part of the answer stays with the run.

**Events for other systems.** `event` tells a service what happened, with the fields that an administrator ticks on a screen:

```json
{"of": "orders", "when": {"kind": "any"}, "then": [{"do": "event", "service": 1, "event": {
  "fields": ["sor_status", "sor_acc_fk"], "personal": [],
  "lines": [{"of": "order_lines", "fields": ["sol_prd_fk", "sol_quantity"]}]}}]}
```

- **What goes along:** the kind of event, the name of the rule, the time, the number of the record and the chosen fields. A link to another record goes as its number and name. `any` starts it at a new record and at each change.
- **Personal data:** a field with a `privacy` class, an address that emails go to or a field with a name in it goes only from `personal`, never from `fields`. Private fields, secrets and texts of a mailbox are never offered. A long text loses what looks like an email address or a telephone number, and a short one, such as a barcode, only email addresses. Name long texts with only serial numbers in `Codes` of `Automations`, so that those arrive whole.
- **Who set it up:** the rule stops when its maker is no longer an administrator. Another administrator can save it again.
- **While it waits:** the content is encrypted with `services.key`, and deleted when the call is done.
- **Signing:** a service can have a key to sign with, `sign` in `service-save`. Each call then has `X-BK-Time` and `X-BK-Signature`, which is the HMAC-SHA256 in hexadecimal of the time, a dot and the exact text that was sent. The other system should refuse a time that is more than a few minutes old.

`services` lists them with `id`, `name`, `host`, `header`, `repeats`, `rules`, `failed`, `last`, `problem` and `tested`. A run has its `calls`. The operations are `service-save`, `service-test`, `service-delete`, `call-again` and `call-leave`.

### Put records on a timeline

`Plans` gives a resource a start, an end and an order. The framework then keeps the dates sensible wherever they change: on the timeline, in a form or through the API.

```json
"Plans": {"tasks": {"Start": "tsk_start", "End": "tsk_dueDate", "After": "tsk_tsk_after_fk", "Done": "done", "Weekdays": true}}
```

- `After` links to the record that has to end first. When that one moves later, the records behind it move along and keep their length. Moving it earlier leaves them where they are. A circle is refused.
- `Done` names a view of finished records. They hold up nothing and stay where they were.
- `Weekdays` skips Saturdays and Sundays when records move along.

A record can wait for more than one other. With `"Ties": true`, the [relations](#relate-records-to-each-other) that hold a record up count like `After`:

```json
"Plans": {"tasks": {"Start": "tsk_start", "End": "tsk_dueDate", "After": "tsk_tsk_after_fk", "Ties": true, "Done": "done", "Weekdays": true,
  "Whole": "tsk_prj_fk", "First": {"Start": "tsk_first_start", "End": "tsk_first_end"}}}
```

- A record begins after the last of those it waits for. A new relation moves it there at once, and a later move of any of them takes it along. A record with only an end keeps that day, as it is a promise and not a plan. The timeline then shows the line between them as broken. Dates that did not fit before a relation counted can still change, also when they still do not fit.
- `Whole` links to what the records make together, such as their project. The timeline gives each open bar the days that it can end later before the last record of the whole ends later, as `.Spare`, and -1 when nothing tells. `.Critical` marks the chain that decides when everything ends: the last record, what it waits for the longest, and so on. It looks at all records of the whole that the reader can open, also those that the page leaves out. More than 5,000 records that hang together have no days to spare, and no more than 500 when the list is so long that it stays in the database.
- `First` names two optional, derived dates that remember the first plan. Whoever may change both the whole and its records sends `of` with the number of the whole to `/api/timelines/tasks`, and `do` with `keep` or `forget`. Each bar then has `.First` with its place, its dates, and in `.Days` how many days later it ends now. A record that moves to another whole leaves its first plan behind.

`"Group": "prj_ini_fk"` puts the bars under headings, one for each record that this link names. `"Marks": {"Resource": "milestones", "Link": "mls_prj_fk", "Date": "mls_date", "Done": "reached"}` draws days of their own on a bar, and `Done` names the view of those that were reached.

When the records of a group form a tree (see [Put records below each other](#put-records-below-each-other)), the headings are nested too. Each one shows the time that all work in it takes, also in the groups below. `"Due": "ini_date"` names the day by which the record of a group should be reached, and `Over` says that its work ends later. `"Counted": "counted"` names a view of the groups: what is below another one, such as a cancelled one, stays out of the time and the count of those above it.

In a page, `timeline "tasks" .rows .args.zoom` returns `Lines` from top to bottom, each with a `Heading` or a `Bar`. A fourth value names groups to close, such as `"3,7"`: their headings stay, and the bars and groups below them do not. `More` counts the bars above 400, which are left out. A fifth names the group to begin with, and leaves out the ones above it. The timeline also has the bars with their place in pixels, the paths between them, the same paths as `Ways` that say whether they are `Critical` or `Tight`, the marks for days, weeks and months, and the rows without dates. Records that wait for each other stay together. Draw each bar as a `<g data-span data-key="…">` with a `data-bar` inside a `data-plan` element. A dot with `data-from-bar` in it and `data-tie="{{.Tie}}"` on the `data-plan` element let people draw a relation from one bar to another. People then drag a bar or its end, or use the arrow keys, Shift for the end, Enter to save and Escape to leave it. The ERP has a complete example in `app/components/plan-view.html`.

### Measure time against a promise

`Clocks` measures how long something takes against a number of hours, such as the first answer to a customer. A clock starts when the record is added. It counts opening hours only, stands still while the record waits for somebody else, and stops at the goal.

```json
"Clocks": {
  "Hours": {"Resource": "calendars",
    "Days": {"Resource": "calendar_days", "Day": "cdy_day", "From": "cdy_from", "To": "cdy_to"},
    "Closed": {"Resource": "calendar_closings", "Date": "ccl_date"}},
  "Items": {
    "solve": {"Label": "Solution", "Resource": "issues", "Done": "finished", "Paused": "waiting",
      "Target": "iss_solve_hours", "Calendar": "iss_cal_fk", "Since": "iss_solve_since", "Spent": "iss_solve_spent",
      "Due": "iss_solve_due", "Stopped": "iss_solve_stopped", "State": "iss_solve_state"}}}
```

- `Done` and `Paused` are views of the record. A record that leaves `Done` again, such as a question that was opened again, goes on counting where it stopped.
- `Target` is the number of hours allowed. It usually follows a promise by priority with `infer` and `from`, so a higher priority moves the target at once. Without a target the time is measured and nothing is due.
- `Calendar` links to the opening hours, which people keep as records with a line for each opening and each closed day. Without one, every hour counts. Changed hours move the targets of the clocks that run. The time zone is the one of the application.
- The application keeps `Since`, `Spent`, `Due`, `Stopped` and `State`. They have to be derived fields. `State` needs the values `Running`, `Paused`, `Met`, `Missed` and `Done`.

`Due` works like a date in other places. A schedule with `"Date": "iss_answer_due"` runs its action in the minute the target passes, an inbox source with `"Due": "iss_answer_due"` shows the time, and views compare it with `now`, `in4hours` and `last10hours`.

In a page, `clocks "issues" .` returns each clock with its state, the time spent and left as text, when it is due, how full it is and a `tone`, which is `met`, `paused`, `close`, `late` or empty.

### Work with things made of other things

`Structures` describes what an item is made of. A part can have a structure of its own, so amounts, hours and costs are worked out through every level.

```json
"Structures": {"materials": {"Label": "Bill of materials", "Resource": "boms", "Item": "bom_prd_made_fk", "Makes": "bom_quantity",
  "Usual": "prd_bom_usual_fk", "Lines": "bom_lines", "Part": "bml_prd_fk", "Quantity": "bml_quantity", "Extra": "bml_scrap", "Whole": "bml_whole",
  "Price": "prd_estimate", "Stock": "prd_free",
  "Work": {"Lines": "bom_operations", "Station": "bmo_wks_fk", "Rate": "wks_rate", "Setup": "bmo_setup", "Each": "bmo_minutes", "Overhead": "wks_overhead"},
  "Share": "bom_overhead_share", "Unit": "bom_overhead_unit"}}
```

- `Makes` is how many units come out at once. `Extra` adds a percentage for waste, and `Whole` rounds up to whole units.
- `Usual` is the link on an item to the structure it is normally made with. An item without one is bought.
- `Work` adds the hours at each station and what they cost. `Setup` and `Each` are minutes.
- Overhead is optional and comes on top. `Overhead` is an amount per hour at a station, `Share` a percentage of what the parts of one level cost, and `Unit` an amount for each unit that comes out.

A structure that would lead back to its own item is refused when somebody saves it, and one can have twelve levels.

In a page, `exploded "materials" .bom_id 10` returns the parts for ten units as `rows` in the order of a tree. Each has its `level`, `quantity`, `free`, `short` and `cost`. The totals are `material`, `labor`, `overhead`, `cost` and `each`. `usedIn "materials" .prd_id` lists what an item goes into. The same data is at `/api/structures/materials?id=1&quantity=10` and in the MCP tool `structure`. A role that cannot see the price or the rate gets no cost at all.

### Follow batches and serial numbers

`Traces` ties numbers to goods that move. An item is counted without numbers, by `Batch` or by `Serial`. One text on a line is all a person or a scanner has to give, such as `B-12 x 10, B-13 x 4` or `SN-001..SN-010`. A new batch can carry its date: `B-14 x 50 exp 2027-06-30`.

```json
"Traces": {"numbers": {"Label": "Batches and serial numbers",
  "Items": {"Resource": "products", "Kind": "prd_track", "Prefix": "prd_prefix", "Shelf": "prd_shelf"},
  "Numbers": {"Resource": "lots", "Name": "lot_name", "Item": "lot_prd_fk", "Expiry": "lot_expiry", "Open": "lot_open", "Held": "held"},
  "Moves": {"Resource": "movements", "Item": "mov_prd_fk", "Place": "mov_bin_fk", "In": "mov_in", "Out": "mov_out", "Numbers": "mov_numbers", "Date": "mov_date"},
  "Entries": {"Resource": "traces", "Number": "trc_lot_fk", "Move": "trc_mov_fk", "Place": "trc_bin_fk", "In": "trc_in", "Out": "trc_out"},
  "Places": {"Resource": "lot_places", "Number": "lpl_lot_fk", "Place": "lpl_bin_fk", "Quantity": "lpl_onhand"},
  "New": ["mov_rcp_fk", "mov_wor_fk"], "Counts": ["mov_cnt_fk"], "Free": ["mov_cnt_fk", "mov_ret_fk"], "Through": ["mov_wor_fk"],
  "Back": {"mov_crd_fk": [{"Path": "mov_crd_fk.crd_inv_fk.inv_dlv_fk", "Link": "mov_dlv_fk"}]},
  "Among": {"mov_ind_fk": "mov_ind_fk.ind_ins_fk.ins_numbers"}}}
```

- Every write of a move adds an entry for each number. The numbers in a place always add up to the stock there, and a serial number is in one place at most. Only the framework writes entries.
- Without a text, the batch that expires first goes out, and what comes back is what went. The framework never guesses which serial number somebody holds.
- `Prefix` numbers what arrives without a number, and `Shelf` is how many days a new batch keeps. `Held` is a view of the numbers that nobody may use.
- `New` lists the links of moves that may bring new numbers. The text of `Counts` is everything found in a place. `Free` may also move held numbers.
- `Stay` keeps numbers where they are, also for a link in `Free`: `{"View": "undecided", "Links": ["mov_trf_fk"]}`. A batch that is being inspected then cannot leave on a transfer. What already came on that same transfer may go on, so goods on their way still arrive.
- `Back` finds what a move reverses, so that a return only takes numbers of that delivery. A return that is taken back in its turn has a link of its own here, and its numbers count as out again. `Among` limits a move to the numbers in a text, such as those of an inspection.
- `Among` can also be a list of paths. The first text that names any number counts: `["mov_ind_fk.ind_ins_fk.ins_faulty", "mov_ind_fk.ind_ins_fk.ins_numbers"]`.
- `Names` lists records that name numbers without moving them, such as an inspection of goods in a warehouse: `[{"Resource": "inspections", "Item": "ins_prd_fk", "Quantity": "ins_quantity", "Numbers": "ins_numbers", "Place": "ins_bin_fk", "Scope": "by_hand"}]`. A new record then has to say which ones, unless there is only one way to choose them. With `Place` they have to be there and nobody may hold them. With `Among` instead, they have to stand in a text, such as the numbers of the inspection that a problem is about. `Scope` limits it to a view.
- `Claims` lists records that wait for a decision about the batches they name: `[{"Resource": "inspections", "Item": "ins_prd_fk", "Numbers": "ins_numbers", "Scope": "waiting"}]`. A `Split` with `"Unclaimed": true` leaves those batches alone, apart from the claim of the record that the step is about. So a batch under two inspections is free again after the last one. Let every step that ends a claim look for all batches on hold, because each of them can be the last. A serial number is one thing, so nothing claims it.
- `Through` names documents that turn goods into others. A trail follows numbers across them. `Undone` names links of moves that take something back out of the result, with the path to that document: `{"mov_out_fk": "mov_out_fk.out_wor_fk"}`. What was taken back was not made there. No trail leads through stock without numbers.
- `Outside` is a path from a move, through such a document, to the place of somebody who works for us, such as `mov_wor_fk.wor_whs_sup_fk`. What they used is gone, so it can be a number in `From`, and `Passes` holds what they made of it. Other held numbers stay refused.
- `Passes` holds what comes out of such a document when it used a number in the view `From`, such as a recalled batch. `{"From": "recalled", "Set": {"lot_status": "Blocked"}}` blocks it. Numbers that are held already stay as they are.
- `Parties` tells who holds a number that left: `{"Field": "trc_acc_fk", "Links": ["mov_dlv_fk", "mov_crd_fk", "mov_tsl_fk"]}`. `Field` names the party on an entry, and `Links` are the moves that go to a party or come back from one. A party that brings goods back without the document they left on can name any number that is out. While a number of that item in the view `From` of `Passes` is out, the number has to be named, and it has to be one that is known. The amount only leaves the list of the party that is named. When nobody is named, everybody who can have it stays listed, and `unsure` says how much that is.

Stock from before an item had numbers stays usable. It gets its numbers when it leaves or is counted. A number that is given on the way out counts as gone from there, not as something that came in. Goods that only change place, by a link in `Free` that is its own way `Back`, leave held numbers for last.

`Split` in a workflow step makes or changes one record for each number of a line. `$number.id`, `$number.name`, `$number.quantity` and `$number.expiry` are its values. With `"Unclaimed": true` it leaves out the batches that another record in [`Claims`](#follow-batches-and-serial-numbers) still holds on to:

```json
{"Create": {"Create": "equipment", "Each": "delivery_lines", "Values": {"eqp_name": "$dll_name", "eqp_prd_fk": "$dll_prd_fk"},
  "Split": {"Trace": "numbers", "Item": "$dll_prd_fk", "Numbers": "$dll_numbers", "Values": {"eqp_lot_fk": "$number.id", "eqp_quantity": "$number.quantity"}}}}
```

In a page, `numberHistory "numbers" .lot_id` returns every move of a number and where it is now. `numberTrail "numbers" .lot_id` returns what it was made from and what it went into. `numbersFor` returns what can leave a place. The same data is at `/api/numbers/numbers` and in the MCP tools `number_history`, `number_trail`, `number_reach` and `numbers_available`.

`numberReach "numbers" "" .lot_id` follows a number both ways in one go. `numberReach "numbers" "mov_rcp_fk" .rcp_id` starts from everything that a receipt brought in. Both return:

- `start`, `into` and `from`: the first numbers, what they went into and what they were made from. `out` is how much of each is with parties.
- `origins`: the moves that brought those numbers in from outside.
- `parties`: who holds any of them, by `id`, with the amount of each number. `unknown` is what left without a name, `unseen` is with parties that the role cannot read, and `unsure` came back from one of them without a name.
- `uses`: every document that used one of them. `made` tells whether anything came out yet, and `loose` lists what came out without a number.
- `loose`: all that came out without a number, once for each item. Nobody can follow it any further. `without` is the same for what the document itself brought in.
- `hidden`: how many numbers the role cannot read.

`numberHolders "numbers" $rows "rlt_lot_fk"` returns `parties`, `unknown`, `unseen` and `unsure` for the numbers that some rows name, such as those of a recall. `beyond $trail $rows "rlt_lot_fk"` leaves out the numbers of a trail that such rows name. `naming $rows "ins_numbers" "B-7"` keeps the rows whose list of numbers has exactly that one in it.

At `/api/numbers/numbers`, give `reach=12` or `reach=mov_rcp_fk:12`.

An action can start from all of that. With a `Trail`, a line rule takes the records of every number that its source reaches, and `Link` names the number on them. `By` starts from a document, and `Deep` names a yes or no of the new document. With no, only the first numbers count:

```json
"recall_receipt": {"Label": "Recall this delivery", "Resource": "receipts", "Inputs": ["rca_reason", "rca_through"],
  "Creates": {"Create": "recalls", "Values": {"rca_rcp_fk": "$rcp_id"}, "Lines": [
    {"Into": "recall_lots", "Each": "lots", "Trail": {"Of": "numbers", "By": "mov_rcp_fk", "Deep": "rca_through"}, "Link": "lot_id", "Values": {"rlt_lot_fk": "$lot_id"}},
    {"Into": "recall_lines", "Each": "traces", "Trail": {"Of": "numbers", "By": "mov_rcp_fk", "Deep": "rca_through"}, "Link": "trc_lot_fk", "Scope": "customers",
     "Merge": true, "Adds": ["rci_quantity"], "Nonzero": "rci_quantity", "Values": {"rci_acc_fk": "$trc_acc_fk", "rci_quantity": "$trc_out"}}]}}
```

When the records are the entries of the trace and it has `Parties`, the trail gives one entry for each party and number that is still with it. The amount is in the field for what went out. A document that lists many numbers needs a higher `Maximum` in its `Lines`, up to 5000.

The action is refused when the source has no numbers. One without parties goes through.

A form offers numbers with this markup. It works as a plain text field without JavaScript:

```html
<div data-numbers="numbers" data-item="{{.prd_id}}" data-kind="{{.prd_track}}" data-way="out" data-place="{{.bin_id}}" data-amount="dll_quantity">
  <input data-list-of name="dll_numbers"><button type="button" data-scan>Scan</button>
  <div data-offer hidden></div><p data-said role="status"></p>
</div>
```

`data-with="mov_crd_fk:7"` offers what that document can move, and `data-among` limits the offer to the numbers in a text. With `data-named="yes"` the form asks for a choice when there is more than one number, for records in `Names`. A hand scanner types a code and presses Enter, which adds it to the list and does not save the form.

### Count in boxes and in pieces

A product is counted in one unit and often sold in others. Keep each other unit as a record with its size, and let the line choose one:

```json
{"name": "sol_pun_fk", "optional": true, "from": "sol_prd_fk.prd_pun_sell_fk",
 "agrees": {"sol_prd_fk": "pun_prd_fk"}, "none": "sol_prd_fk.prd_unit"},
{"name": "sol_size", "derived": true, "default": 1, "from": "sol_pun_fk.pun_size"},
{"name": "sol_units", "formula": "sol_quantity * sol_size"},
{"name": "sol_price", "from": "sol_pun_fk.pun_price, sol_prd_fk.prd_price * sol_size"}
```

- `none` names the words for an empty choice, here the unit of the product itself. 0 or `null` then means that unit, also when the product usually comes in another one. A field that is left out takes what `from` gives.
- `agrees` leaves only the units of this product. Another product drops the unit of the one before, and `sol_size` goes back to its default.
- Quantity and price are in the unit of the line. Rules that move stock use `sol_units`.

In a line of a form, `offers` gives the choices. `/query/calculate` sends them again as `options` when the product changes:

```html
<select name="{{lineName $route $at "sol_pun_fk"}}" data-from="{{sourceOf (field "sol_pun_fk")}}">
 {{range offers $route "sol_pun_fk" $row}}<option value="{{.id}}" {{if .chosen}}selected{{end}}>{{.name}}</option>{{end}}</select>
```

The select gets `data-only` when there is nothing to choose, so a page can show it as plain text. A box for serial numbers takes `data-each="12"` when one of the amount needs twelve of them. `up` rounds to the next whole number, such as the boxes that hold it all: `{{up (ratio $needed $size)}}`.

### Make one record per combination

A shirt in four sizes and three colors is twelve products, each with its own code, price and stock. `Combinations` makes them from lists of choices:

```json
"Combinations": {"families": {
  "Creates": "products", "Link": "prd_fam_fk", "Choices": "option_values", "Active": "active",
  "Axes": [{"List": "fam_opt_one_fk", "Field": "prd_opv_one_fk"}, {"List": "fam_opt_two_fk", "Field": "prd_opv_two_fk"}]
}}
```

The family links to up to three lists, such as Size and Color, and `Choices` holds what is on them, in the order of their position. `combinations "families" .id` gives a page `Columns` for the first list, `Blocks` for the third and `Rows` with `Cells` for the second. A cell has its `Record`, or only a `Key` such as `3-7`. Post the keys as `make` to `/api/combinations/families/12`. All of them are made, or none.

The new records take their other values from the family with `from`. Two attributes help with that. `join` puts all sources in one text instead of the first: `"from": "prd_fam_fk.fam_name, prd_opv_one_fk.opv_name", "join": ", "` names a product *Shirt, M*. With `"once": true` a value is copied only into a new record, so a product that joins the family later keeps its own name and price. Add `within` to the first choice, so that each combination exists once.

The same grid takes quantities for a document. Put a box with `data-fills` in its form and name the fields of a line. The person chooses a family, the grid of that page comes in its place, and every quantity becomes a line:

```html
<div data-fills="order_lines" data-item="sol_prd_fk" data-amount="sol_quantity" data-unit="sol_pun_fk">
 <select data-grid-from="/families/{id}?take=1">…</select>
 <div data-grid></div>
 <button type="button" data-fill-lines>Add lines</button>
</div>
```

On the page of the family, the element with `data-grid` holds a number field per cell: `<input type="number" min="0" data-fill="{{.Record.prd_id}}" data-title="{{.Record.prd_name}}">`. These fields have no name, so they are not part of the document. A product that has a line already counts up.

### Enter lines fast

A shop, a goods desk or a phone order needs lines faster than a table lets you type them. Give an ordinary document form `data-entry`, and lines come from a scanner, the keyboard or a touch. The server still makes every calculation and checks every rule, so the form is a view and not a second implementation.

```html
<form action="/actions/sales" method="post" data-calculate="sales" data-once data-keep="till"
 data-entry="sale_lines" data-item="tsn_prd_fk" data-amount="tsn_quantity" data-from="products">
 <input data-enter type="search">
 <div data-results>{{range top 60 (search (rows "products"))}}<button type="button" data-take="{{prd_id}}" data-title="{{prd_name}}">{{prd_name}}</button>{{end}}</div>
 <table data-lines="sale_lines" data-start="0">…</table>
 <strong data-show="tsl_amount" data-total></strong>
 <button name="_then" value="pay_sale" data-next="/till?sale={id}" data-needs="paid">Complete the sale</button>
</form>
```

| Attribute | Meaning |
| --- | --- |
| `data-entry`, `data-item`, `data-amount` | The line resource, its link to the item and its quantity |
| `data-from` | The resource that a scanned code has to name. `Codes` says which fields count. |
| `data-opens` | Other resources whose code opens the document, such as a receipt that comes back |
| `data-enter` | The entry field. A key pressed anywhere on the page goes there. `3*code` adds three, `+` and `-` change the last line, and Enter on an empty field presses the button with `data-pay`. |
| `data-results`, `data-take` | The items to touch. Typing asks the server for this part of the page again with `?q=`, so the list can be of any length. |
| `data-own` | A field that makes a line different, such as a discount. The same item then starts a new line. |
| `data-numbered`, `data-mark` | On the form: the field for batches or serial numbers, and the field that says how the item is counted. A scanned serial number then sells exactly that unit, and each number gets a line. |
| `data-packs`, `data-packed`, `data-packsize` | On the form: the resource with other units of an item, the field of the line that takes one, and the field with its size. The code on a box then adds a box, and serial numbers count what is inside. |
| `data-by="1"`, `data-by="-1"` | Buttons in a line that count up and down |
| `data-payments`, `data-tender`, `data-paid` | On the form: the lines that hold payments, their way to pay and their amount |
| `data-tender`, `data-notes`, `data-note` | A button for one way to pay, and the box that offers the notes a customer is likely to hand over |
| `data-asks="tsp_card"`, `data-holds="tsp_has"` | On a way to pay: the field that asks for a number, such as that of a gift card. Every number gets a line of its own. On the form: the field that says how much is on it. The line then pays what is still open, or as much as there is. |
| `data-upto="tsl_had_worth"` | On a way to pay: the shown value that is the most it can pay, such as what the points of a customer are worth |
| `data-party="tsl_acc_fk"`, `data-parties="accounts"` | On the form: the choice of the customer and its resource. A code that belongs to a customer, such as a loyalty card with `About` in `Codes`, chooses that customer. |
| `data-kind="tsn_goods"`, `data-lead="0"` | On the form: the field that says what kind of line it is, which is written on the line for the design. In a line: the field to start with when the line is of that kind, such as what a gift card is worth. |
| `data-with="trl_quantity"` | In a line: a number that goes along with another field of the line until somebody changes it, such as how much of what comes back can be sold again |
| `data-needs="lines"`, `data-needs="paid"` | A button that waits for lines, or until `data-due` shows nothing left to pay |
| `data-pieces="shf_counted"`, `data-worth="20"` | Fields that count notes and coins and add up to an amount |

`data-then="/till"` on the page that follows takes the next scan too, and starts a new document with it. `data-scan="enter"` on a button lets the camera of a phone fill the same field.

### Go on without a connection

A shop cannot close because the internet is down. Declare in `Offline` which document a page may go on writing, and the form with `data-offline` keeps working: it finds products, reads bar codes and adds everything up on the device. What was finished waits there and is sent when the connection is back.

```json
"Offline": {"till": {
  "Resource": "sales", "Page": "till", "Key": "tsl_key", "Action": "pay_sale",
  "Session": {"Link": "tsl_shf_fk", "Open": "open", "Owner": "shf_usr_fk", "Gives": {"tsl_til_fk": "shf_til_fk"}},
  "Lines": {"Resource": "sale_lines", "Item": "tsn_prd_fk", "Quantity": "tsn_quantity", "Scope": "offline",
    "Asks": ["tsn_percent"], "Keeps": ["tsn_price", "tsn_name", "tsn_most", "tsn_rate"]},
  "Payments": {"Resource": "sale_payments", "Way": "tsp_tnd_fk", "Amount": "tsp_amount", "Scope": "offline", "Keeps": ["tsp_name", "tsp_drawer"], "Cash": "tsp_drawer"},
  "Asks": ["tsl_percent"], "Keeps": ["tsl_most"], "Total": "tsl_amount", "Days": 3,
  "Kept": {"Resource": "offline_sales", "Key": "ofs_key", "Status": "ofs_status", "At": "ofs_at", "Reason": "ofs_reason", "Note": "ofs_note",
    "Data": "ofs_data", "Amount": "ofs_amount", "Session": "ofs_shf_fk", "Person": "ofs_usr_fk", "Record": "ofs_tsl_fk",
    "Waiting": "Waiting", "Booked": "Booked", "Aside": "Set aside", "Book": "book_offline_sale", "Day": "ofs_date", "Late": "tsl_late"},
  "Devices": {"Resource": "till_devices", "Key": "tdv_key", "Name": "tdv_name", "Session": "tdv_shf_fk", "Person": "tdv_usr_fk",
    "Heard": "tdv_heard", "Waiting": "tdv_waiting", "Amount": "tdv_amount"}}}
```

| Key | Meaning |
| --- | --- |
| `Resource`, `Page`, `Key`, `Action` | The document, the page that writes it, an optional unique text by which it is recognized, and the action that finishes it |
| `Session` | What the person has open while they work, such as a shift at a till. `Open` is the view of those, `Owner` who works there, and `Gives` what the document takes from it. |
| `Lines` | The lines, with the item, the quantity and the view of the items that may be sold. `Unit` and `Size` are for boxes. |
| `Payments` | The ways to pay that need no connection. `Cash` says what goes into the drawer. |
| `Asks`, `Keeps` | What somebody types, and what the rules fill in. `Keeps` comes from the server with a signature. |
| `Total` | A calculated amount that has to come out the same on the server |
| `Days` | How long the prices on the device count |
| `Kept` | The list of everything that came in. `Book` is the action by which somebody books a waiting one, `Day` lets them choose another day, and `Late` marks a document that came after its session was closed. |
| `Devices` | Optional. Which devices have prices for a session, and what still waits on them, so whoever closes it can see that. |

On the page, put `data-offline="till"` on the form, a `data-offline-bar` for the line that says how it is, a `template` with `data-offline-item` for an item, and a dialog with `data-offline-done` for what is shown afterwards. An element with `data-offline-unsent` shows what still waits on this device, and a button with `data-offline-send` sends it now.

**What counts as true.** The browser is not trusted. Prices, tax rates and limits carry a signature of the server over the company, the session, the person, the item, the quantity and the time. The server works the document out again. Promotions look at the whole document, so they do not count without a connection, on the page or on the server. It books one that agrees by itself, at the price the customer paid and on the day it was made. Everything else waits with its reason: a price without a signature, prices that are too old, another total, a clock that is wrong or a closed month. Nothing is thrown away, because the customer has left with the goods.

**Nothing counts twice.** The page gives each document a key of its own before it sends it. The server knows the key again, whoever sends it and however often. Another document with the same key, such as one from a copy of the page, is kept for somebody to look at. When an answer never came, the page asks what became of that key before it goes on.

**What stays on the device.** The list of items with prices for the person who is signed in, and the documents that were not sent yet. No customers. Each document is removed as soon as the server confirms it. When somebody else signs in, the prices are removed. What still waits stays, and is sent under the name of who made it.

**What it needs.** The page can only be opened again without a connection when the site uses HTTPS, or runs on the computer itself. Without HTTPS a page that is open goes on, but a reload has to wait. At most 5,000 items go along, and items with batches or serial numbers belong outside `Scope`. Fields that are not in `Asks` stay empty until the connection is back, and the page says so.

### Count along a list

Somebody who picks an order or unpacks a delivery walks along lines that exist already and says how many are there. Mark an ordinary document form with `data-counts`:

```html
<form action="/actions/picks/4" method="post" data-counts data-record="4" data-keep="pick-4">
 <input data-count-code type="search"> <button type="button" data-scan="count">Scan</button>
 <progress data-counted-bar></progress> <span data-counted-lines></span> lines
 <ol data-lines="pick_lines">
  <li data-line data-item="6" data-mark="Batch" data-codes="0850012340061&#10;0850012340078 x 12">
   <button type="button" data-count-by="-1">−</button>
   <input type="number" name="…" max="20" data-count>
   <button type="button" data-count-by="1">+</button>
   <button type="button" data-count-all>All</button>
   <input name="…" data-count-numbers>
  </li>
 </ol>
</form>
```

- `data-codes` holds the codes of a line, one on each row. A scanned code counts the line up by one, or by the number behind it, such as 12 for a box. `3*code` counts three.
- The code of a batch or serial number goes to the line of its item, in `data-item`, and is written in `data-count-numbers`, or in the field of a `data-numbers` box, which also refuses a number that lies somewhere else. With `data-mark="Serial"` each number counts once, and the code of the product alone asks for the number. With `data-mark="Batch"` a batch counts one of the line, or names what is counted already, and what follows belongs to the batch that was scanned last. `data-each` says how many units one of the line holds.
- `max` is how many the list asks for. Nothing counts beyond it, and `data-counted` on a line and on the form says `none`, `part` or `all`, for the design.

### Tick off a list

When every row is a record of its own, such as an asset that somebody looks for, a scan can send the form of its row. Several people can then work through the same list at once.

```html
<input data-count-code type="search"> <button type="button" data-scan="count">Scan</button>
<ol data-ticks="/asset_counts/3?code=">
 <li data-tick="AST-12&#10;SN-0482"><form action="/api/actions/found_asset" method="post">…<button>Found</button></form></li>
</ol>
```

`data-tick` holds the codes of the row, one on each line. A code that is not in the list opens the page in `data-ticks`, with the code behind it. Leave the address empty, and people only read that it is not on the list. A form with `data-counts` on the same page goes first.

### Save a record and act on it

A sale is one decision, not a save followed by an action. Add `then` to a write and both happen in one transaction:

```text
POST /api/sales?then=pay_sale
```

In a form, a button with `name="_then"` and the action as its value does the same. The record is saved, the action checks its rules on the saved record, and its workflows run. If anything is refused, nothing was saved. The person needs the right to both steps. The inputs of the action take their suggestions. When a required one has none, the call is refused and says which.

| On the form or button | Effect |
| --- | --- |
| `data-once` | The browser sends an `Idempotency-Key`. When the answer is lost, the same form can be sent again, and the server gives back the first result instead of saving twice. |
| `data-keep="till"` | What was typed survives a reload and a visit to another page, on this device, until it is saved |
| `data-next="/till?sale={id}"` | The page after saving, with the number of the new record |

An action can say in `Refusal` why a record cannot have it, such as `Open a till first`. `Refusals` says it for one field that `Scope` or `Require` looks at, such as `{"sor_answer": "The other company has not agreed yet."}`. Without either, the message names the condition.

`Amount` is for an action that needs more than zero in at least one of its inputs: `{"Of": ["out_good", "out_rejected"], "Refusal": "Enter how many units are good or rejected."}`. With `While`, that holds as long as this field of the record is above zero, such as `wor_remaining`. It looks at the action only, so records that were made before stay as they are.

### Scan codes

`Codes` lists the fields a scanned code can stand for. `{"Resource": "lots", "Field": "lot_name", "About": "lot_prd_fk"}` finds a number and names its product. Document numbers such as `DLV-12` always work.

`findCode "GW-20417"` returns the records in a page, `/api/codes?code=` returns them for a client, and `find_code` does so in MCP. A button with `data-scan` outside a numbers field opens the camera and goes to the record. The class `camera` on the page says that the browser can read bar codes. `barcode .lot_name` draws a Code 128 bar code as SVG, for a label.

### Check values against limits

`judges` compares a measurement with its limits, or takes a yes or no answer. The result is `Open`, `Pass` or `Fail`, and no caller can set it:

```json
{"name": "inl_result", "enum": ["Open", "Pass", "Fail"], "default": "Open", "derived": true,
  "judges": {"value": "inl_value", "low": "inl_low", "high": "inl_high", "answer": "inl_answer"}}
```

A number field with `"is": "Fail"` in `judges` is 1 when the check failed. A parent can then count with `sum(inl_failed)`, and a view on that total decides which actions are open.

### Plan what to make and buy

`Supply` compares what is needed with what is there and what is coming, day by day. It says what to make and what to buy so that nothing runs out.

```json
"Supply": {"materials": {"Label": "What to make and buy", "Structure": "materials",
  "Stock": "prd_onhand", "Least": "prd_reorder", "Lot": "prd_lot", "Days": "prd_days", "Made": "prd_made", "Together": 7,
  "Needs": [{"Resource": "order_lines", "Scope": "needed", "Item": "sol_prd_fk", "Quantity": "sol_remaining", "Date": "sol_sor_fk.sor_due", "About": "sol_sor_fk"}],
  "Coming": [{"Resource": "purchase_lines", "Scope": "coming", "Item": "pul_prd_fk", "Quantity": "pul_remaining", "Date": "pul_pur_fk.pur_due", "About": "pul_pur_fk"}]}}
```

- `Least` is what should stay in stock, `Lot` the smallest amount worth ordering and `Days` how long it takes to get the item.
- `Together` puts needs of the same item within that many days in one order.
- `Given` names a yes/no field of items that customers bring. The plan gives those the `kind` `ask`, because nobody buys them.
- An item that is made needs its parts before it starts, so the plan goes through the structure from top to bottom.

In a page, `proposals "materials"` returns `rows` with the `kind` (`make`, `buy` or `ask`), `quantity`, `start`, `due`, whether it is `late`, and the `reasons` behind it. `sooner` lists what is already coming, but after the day it is needed. The API has it at `/api/supply/materials` and MCP as `supply`. Nothing is saved until a person turns a row into a document with an action.

### Fit work into the hours of a day

`Capacity` puts the open work into the hours of the stations that do it, with the opening hours from `Clocks`.

```json
"Capacity": {"workshop": {"Label": "Workshop", "Station": "workstations", "Places": "wks_places", "Calendar": "wks_cal_fk",
  "Work": "work_operations", "Scope": "open", "At": "wop_wks_fk", "Hours": "wop_left", "Order": "wop_position", "Day": "wop_day",
  "Job": "wop_wor_fk", "Start": "wor_start", "Due": "wor_due"}}
```

Jobs that are due first go first. A step starts when the one before it has ended, and `Places` is how many jobs a station can do side by side. The plan is worked out from the open work each time, so there is nothing to keep up to date.

`Day` is optional. It names a date on a step that somebody chose by hand, for example because a machine is full. That step is planned before all others, from that day on, and other work goes around it. It still waits for the step before it. To move work to another station, change the link in `At`.

`workload "workshop" 14` returns `stations` with their `days`, each with the `open` hours, the `hours` that are taken and the `share` in percent. `jobs` says when each one ends and how many days `late` that is. Each step has the `day` somebody chose, and `kept` says whether it can begin by then. The `work` of a day at a station lists the steps with their hours that day, for a board. The API has it at `/api/capacity/workshop?days=14` and MCP as `capacity`.

All three follow the role of the caller. Someone who cannot open the work, the items or the stations cannot open the plan either.

### Say how busy people are

`Loads` puts the hours of open work next to the hours people have for it, week by week. It needs `People`, and a `Plan` for the work.

```json
"Loads": {"people": {"Label": "Workload", "Work": "tasks", "Scope": "open", "Free": "untaken", "Person": "tsk_usr_owner_fk",
  "Planned": "tsk_estimate", "Spent": "tsk_hours",
  "Hours": "emp_hours", "Calendar": "emp_cal_fk", "Since": "emp_start", "Until": "emp_end", "Present": "here",
  "Away": "leave", "Shifts": ["work_shifts"], "Group": "teams", "Lead": "tem_usr_lead_fk", "Roles": ["project_manager"]}}
```

- `Hours` is what somebody works in a week. It is divided over the days of their `Calendar`. Holidays, days before `Since` or after `Until`, days in the range `Away` and hours in shared `Shifts` come off. A shift on a day off comes off the rest of that week.
- What is left of a record, `Planned` less `Spent`, is spread over its days by the time there is on each. If there is no time at all, it falls on the last day, so that week shows as too full. Work that is late falls on the next working day.
- `Free` is the view of work that nobody has taken. It shows below the people when it has hours or a day.
- `Roles` see everybody. Others see themselves, the people below them, and the members of groups they lead. Work the caller cannot open still counts, because it takes time, but it has no name and no link. The number of hours somebody has for work shows to all of these, also when their contract does not.

`load "people" team 6` returns `weeks`, `people` and `nobody`. Each person has `weeks` with the `room`, the `hours` of work, `free`, `over`, the `share` in percent, days `away`, hours in `shifts` and the `works` behind them. Next to that are all their `works`, the number that is `unplanned` and the hours that are `undated`. `nearest 9.57 0.5` rounds an amount to half hours for the page. The API has it at `/api/load/people?id=TEAM&days=42` and MCP as `load`.

### Enter a week at once

`Weeks` turns a sheet of cells into records, such as the hours of a timesheet.

```json
"Weeks": {"time": {"Day": "tim_date", "Value": "tim_hours", "Person": "tim_usr_fk", "Rows": ["tim_prj_fk", "tim_tsk_fk", "tim_prd_fk", "tim_iss_fk"]}}
```

`week "time"` returns the lines and days of the week in the address, with `start`, `person`, `add` for a new line and `copy=1` for the lines of the week before. Post the cells to `/api/week/time`. Each cell carries what it held when the page was opened, so nobody overwrites a change they have not seen, and one bad cell saves nothing. An empty cell removes its record. People may write `7.5`, `7,5` or `7:30`. A cell with several records is shown and not changed.

### People and their manager

`People` names the resource that holds employees: which user each one is, and who they report to.

```json
"People": {"Resource": "employees", "User": "emp_usr_fk", "Manager": "emp_emp_manager_fk"}
```

Nobody can report to someone below them. The setting opens three things.

A policy shows records because they are about the caller. `Near` names the link to the employee or the user, and `self` for the caller alone or `team` for the caller and everyone below them, at any distance. `Scope` limits it to a view, such as payslips that are final:

```json
"Near": {"payslips": {"Field": "psl_emp_fk", "Reach": "self", "Scope": "final"}, "leave": {"Field": "lea_emp_fk", "Reach": "team"}}
```

`Others` is a view for what a manager sees of the people below them, such as advances that did not come from a payslip. Their own records do not have to be in it.

`Everyone` is a policy that each role gets on top of its own. A resource that a role already sees on its own terms stays as it is, and so does an action it already has: a gate of `Everyone` does not narrow it. `Pages` go to the roles that have pages.

An action with `Above` is for somebody above the person it is about, or for the roles in `Also`. Nobody can use it on themselves:

```json
"approve_leave": {"Resource": "leave", "Scope": "asked", "Above": {"Person": "lea_emp_fk", "Also": ["people"]}, "Set": {"lea_status": "Approved"}}
```

A link to that resource with `"default": "$me"` starts with the caller's own record. In a template, `below "team"` lists the caller and their team.

### Approve up to an amount

`Limit` compares an amount with limits that the people who run the application set themselves:

```json
"approve_purchase": {"Resource": "purchases", "Require": {"pur_status": "Requested"}, "DifferentFrom": "pur_usr_fk",
  "Limit": {"Resource": "approval_limits", "Match": {"apv_for": "Purchases"},
    "Role": "apv_role", "Person": "apv_usr_fk", "Most": "apv_most", "Amount": "pur_amount"},
  "Set": {"pur_status": "Approved"}}
```

Each limit is a record. An empty `Most` means any amount. A limit for the person counts first, then the one for the role. A limit that names neither is for everybody else. While there are no limits for an action, its permission alone decides.

The refusal says what the caller may approve and who is next: *You can approve up to $25,000.00. This one is for Finance.* In a template, `deciders "approve_purchase" .pur_id` lists who can approve this record, the lowest limit first. Each has a `Name`, `Most`, `Person`, and `Mine` for the caller.

### Days in a row

`Ranges` counts the working days of a record with a first and a last day, and refuses two for the same person on one day.

```json
"Ranges": {"leave": {"Label": "Leave", "Person": "lea_emp_fk", "From": "lea_from", "Until": "lea_until", "Days": "lea_days", "Calendar": "lea_cal_fk",
  "HalfFirst": "lea_late", "HalfLast": "lea_early", "Open": "counted", "Public": "approved"}}
```

Weekends and closed days come from the calendar in `Clocks`. When a calendar changes, the days are counted again. `away "leave" "2027-01"` returns one row per person and one cell per day, with `rest` for the days that person does not work. Everyone sees the ranges in the `Public` view, and only people who may read the record see what it is for. `daysOff` counts the days of one person between two dates, and `openDays` those of a calendar.

### Speak more than one language

Write pages, settings and field labels in English. The English text is the key of every translation, so nothing in a template changes. Put the translations of an application in plain files, one per language:

```json
{
  "Sales orders": "Verkooporders",
  "{1} of {2} done": "Van {2} zijn er {1} klaar",
  "Open": "Openen",
  "Open (state)": "Open"
}
```

That is `languages/nl.json`. `{1}` and `{2}` stand for what a template fills in, in the order of the English text, and the translation may turn them around. A text that ends in ` (state)` is the word for a status, for when a button needs another one. A text that ends in ` (action)` is the word on the button of an action, such as "Return (action)" next to "Return" for what came back. A text that ends in ` (customer)` is what somebody outside reads in the portal, so that it can be more formal there than for colleagues. What has no translation, or an empty one, stays in English. The pages, messages and scripts of the framework itself come with their own file, and the file of the application wins.

Regions say how each language writes dates and in which direction it runs. `Languages` names the fields that keep a choice:

```json
"Regions": {
  "en-US": {"Language": "en", "DateFormat": "Jan 2", "Direction": "ltr"},
  "nl-NL": {"Language": "nl", "DateFormat": "02-01-2006", "Direction": "ltr"}
},
"Defaults": {"Locale": "en-US"},
"Languages": {
  "Company": "cpy_language",
  "Person": "usr_language",
  "Parties": {"accounts": "acc_language", "suppliers": "sup_language"}
}
```

Each is an optional field with the regions as its choices. That of the company is on a list in `Singles`.

- **Somebody who works here** reads the language that they chose, then that of the company, then that of their browser, then that of `Defaults`. `{{range languages}}` gives the choices for a menu, each with its `Locale`, `Name` and `On`. `POST /api/language` with `language` keeps a choice with the person. It is empty when there is only one language.
- **Customers and suppliers** get theirs from their own record, then from the company. It counts for emails, automatic answers, the portal, and each print with `"Outside": true`. A print on Letter goes on A4 for a country that uses it. People at the workplace can print any sheet in another language.
- **Visitors** of public pages, forms and booking pages get the language of their browser and can choose another at the foot of the page. Put `{{languages}}` in a page under `marketing` for the same choice.

What the server writes by itself, such as the history, stays in English, and so does what people type.

In a template, plain text and the attributes that people read are translated for you. Values are not, because a value can be a name. Use `{{label .ord_status}}` for one of the choices of a field, and `{{tr "Text"}}` for a text that a template makes. In a script of the application, write `say('{1} saved', name)`.

Check what is missing, or add it to the file with an empty translation:

```sh
binnenkern words -app app -language nl
binnenkern words -app app -language nl -save
```

The first command fails while something is missing, so a test run can use it. An application does not start with a file in which a translation fills in something else than the English text.

### Languages that run from right to left

A region with `"Direction": "rtl"` turns the page around: `<html dir="rtl">`, the menu on the right, columns, steps and arrows the other way. Arabic comes with the framework:

```json
"ar-AE": {"Language": "ar", "DateFormat": "02/01/2006", "Direction": "rtl"}
```

Your own styles have to go along. Write the start and the end of a line instead of left and right:

| Instead of | Write |
|---|---|
| `margin-left`, `padding-right`, `border-left` | `margin-inline-start`, `padding-inline-end`, `border-inline-start` |
| `left: 0`, `right: 0` | `inset-inline-start: 0`, `inset-inline-end: 0` |
| `border-top-left-radius` | `border-start-start-radius` |
| `float: left` | `float: inline-start` |
| `text-align: left`, `text-align: right` | `text-align: var(--start, left)`, `text-align: var(--end, right)` |

The two variables come from the framework. `text-align: start` is not the same: a name in Latin letters has a direction of its own, and would stand on the other side of its column.

As soon as a region runs from right to left, `binnenkern verify` refuses styles in `public` that name one side. The same value on the left and on the right is fine. A rule that starts with `[dir=rtl]` may, and so may one with the word `either-side` in the comment in front of it, for something like a map.

- **Arrows and chevrons** that point along the line get `class="along"` and turn around. An arrow character at the start or the end of a text turns by itself. A translation keeps the arrow of the English text.
- **Names beside something else**, such as a picture or a dot, go in `<bdi>`. A piece of text without elements in it keeps its own order without help, and so do amounts and whatever a translation fills in.
- **What people write** in a document, a message or a field runs in the direction of its first letter.
- **Charts, timelines and the canvas** keep running from left to right.
- **Scripts** can ask `mirrored(element)`, and `keyAlong(event)` gives `ArrowRight` for the key that goes on, whichever way the page runs.
- **PDF** files have no Arabic or Hebrew letters. A download of such a sheet comes in the language of `Defaults`, and so does the sheet that goes along with an email. Printing from the browser has every letter.

Claude wrote the Arabic, and no native speaker has checked it. It covers what people who work with an application read, and leaves out the texts for developers.

### Let an administrator translate

An administrator can add a language and change texts while the application runs. Give the framework two lists to keep them in:

```json
"Languages": {
  "Texts": {
    "Resource": "own_texts", "Language": "otx_language", "Text": "otx_text", "Words": "otx_words",
    "Added": "own_languages", "Locale": "oln_locale", "On": "oln_on"
  }
}
```

`Resource` has a record for each changed text: the language, such as `nl`, the English text and the words that people read in its place. Those words come before the ones in the files, and without words the text of the file counts again. `Added` has a record for each added language: one of the `Regions`, and whether people can choose it yet. `Words` is optional, all others are required. Only the framework writes these lists.

- **`{{languageTexts}}`** gives an administrator what a page needs: the languages with how much is missing, and the texts of the one that the page asks for with `in`, `show` (`missing`, `changed`, `own` or `all`), `q` and `page`. Each text has the place where it shows. Everybody else gets nothing.
- **`POST /api/translations`** changes something: `{"op":"add","locale":"de-DE"}`, `{"op":"on","language":"de"}` or `off`, and `{"op":"save","language":"de","text":"Sales orders","words":"Aufträge"}`. The next page that somebody opens has it, on every server.
- **`GET /api/translations/file`** with `language`, `show` and `format` (`csv` or `json`) gives a file for a translator. `POST` with `file` and `language` brings it back. Lines that lose `{1}`, hold markup or are not in the application are left out and listed, and the rest is saved.
- **Own fields, lists and forms** can be translated too, with ` (own)` after their text. The pages where an administrator makes them keep the original words. An added choice such as "Red" is stored as it is, and shows as "Rood".
- **English** can be reworded in the same way, for a company that calls its customers members.

Words are plain text: `<`, `>` and double braces are refused, and straight double quotes become curved ones, because the words go into templates. All companies of a workspace share the texts of the first. Until people can choose a language, a browser that asks for it gets English texts with the dates and numbers of its region.

### Let people choose the time zone

`TimeZone` in `app.json` decides when a day begins and what the clock says, for everybody. `"Zone": {"Resource": "company", "Field": "cpy_zone"}` reads it from the first record of a list instead, so that people set it themselves. The field is an optional text with a name such as `Europe/Amsterdam`. Without either, the zone of the server counts: its `TZ`, or what the computer is set to, and UTC when it does not say. Give servers that share a database the same one, because they would disagree about which day it is. A program that opens the framework itself sets `Options.TimeZone`. In a template, `businessZone` is the zone that counts now, and `zones` lists common ones for a choice.

### Hours of a day

`Stretches` is for records that cover hours of a person on a day, such as shifts and the time on the clock.

```json
"Stretches": {"clockings": {"Label": "Clock time", "Person": "clk_usr_fk", "Day": "clk_date", "From": "clk_from", "To": "clk_to",
  "Start": "clk_start", "End": "clk_end", "Hours": "clk_hours", "Open": "counted", "Most": 16, "Refusal": "The clock ran for more than 16 hours. Say when you stopped."}}
```

People read and write `Day`, `From` and `To`, by the clock on the wall in the time zone of the application. The app keeps `Start` and `End` as moments next to them, so the hours are right on a day when the clocks change. A stretch that ends before it starts ends on the next day. An action can set `Start` or `End` to `$now` instead, and the day and the times follow. `Break` names a number of minutes that does not count.

One person cannot have two stretches in the view `Open` at the same time. A stretch without an end still runs, so nobody clocks in twice.

`Roster` plans them for a team, which is a [circle](#keep-a-team-private):

```json
"Stretches": {"work_shifts": {"Label": "Shift", "Person": "wsh_usr_fk", "Day": "wsh_date", "From": "wsh_from", "To": "wsh_to", "Break": "wsh_break",
  "Start": "wsh_start", "End": "wsh_end", "Hours": "wsh_hours", "Open": "counted",
  "Roster": {"Team": "wsh_tem_fk", "Draft": "drafts", "Shared": "published", "Publish": "publish_shift", "Changed": "wsh_changed", "Away": "leave", "Rest": 11,
    "Swaps": {"Resource": "shift_swaps", "Of": "sws_wsh_fk", "Back": "sws_wsh_back_fk", "From": "sws_usr_from_fk", "To": "sws_usr_to_fk",
      "State": "sws_status", "Open": "open", "Done": "Done", "Lapsed": "Lapsed"}}}}
```

- A stretch without a person is free. Only members of the team can be planned, and nobody on a day they have off according to `Away`.
- `Changed` turns yes when somebody else changes a published stretch, until an action of the person turns it off.
- `roster "work_shifts" 3 "2027-01-11"` returns the week of a team: `people` with a cell for each of their `days`, the `free` stretches, `hours` and the number of `drafts`. `plans` tells whether the caller may change it. A stretch has `tight` with the hours since the one before when that is less than `Rest`.
- `POST /api/roster/work_shifts` with `team`, `start` and `do=copy` plans the next `weeks` the same way, as drafts. Whoever is away leaves a free stretch, and a week that is copied twice is planned once. `do=publish` runs `Publish` on all drafts of the week, or on none.
- When a swap gets the state `Done`, its stretches change hands, and both people need to be free then. An open swap gets the state `Lapsed` when one of its stretches changes.

Use `Keepers` with `Adds` to let only the lead of a team plan, and `Shown` in `Circles` to keep drafts from the members.

### One clock for several people

`Door` in a stretch puts its clock on a device that several people use, such as a tablet next to the entrance. The address is `/door/`.

```json
"Stretches": {"clockings": {..., "Door": {"Title": "Clock", "People": "employees", "User": "emp_usr_fk", "Scope": "clocks",
  "In": "clock_in", "Out": "clock_out", "Runs": "running", "Keepers": ["people"], "Style": "signin.css"}}}
```

`People` are the records with a user, and `Scope` is the view of those who use the clock. `In` is an action on such a record, `Out` one on the stretch, and `Runs` the view of stretches that have not ended. Both actions keep their own rules.

- **The device** gets a key from a link that works once, for one hour. The key opens `/door/` and nothing else. Setting up a device ends the session of whoever does it there.
- **A code** of six digits belongs to one person. It is kept as a hash, apart from the records and the sign-ins. After five wrong codes somebody waits a quarter of an hour, and after thirty in a row the code stops.
- **The screen** shows names. After the right code it shows the time that somebody starts or stops, then goes back to the names. Nobody sees whether a colleague is there. The history says that somebody was at a door, and not at which one.

An application needs a page `/doors` for the `Keepers`, and forms on `/clock` where people choose a code. `{{doors}}` gives those pages `devices`, `people`, and once after a form `link` or `new`. The forms post to the page itself, with `data-plain`:

| Page | `do` | Fields |
|---|---|---|
| `/doors` | `add` | `name` of the device |
| `/doors` | `link`, `remove` | `id` of the device |
| `/doors` | `code` | `id` of the person, who gets a new code |
| `/clock` | | `code` and `again` |

### Show what somebody may do

`Proofs` is for records that show something for a time, such as a certificate for a machine. Shifts, hours at a machine and other records can ask for one.

```json
"Proofs": {"certificates": {"Label": "Certificate", "Holder": "crt_emp_fk", "Person": "crt_usr_fk", "Kind": "crt_ctk_fk", "From": "crt_from", "Until": "crt_until",
  "Months": "ctk_months", "Remind": "crt_remind", "Days": "ctk_warn", "Open": "valid", "Newest": "crt_newest",
  "Asks": {"work_shifts": {"Person": "wsh_usr_fk", "Day": "wsh_date", "Kind": "wsh_ctk_fk", "Open": "counted"}}}}
```

- `Months` and `Days` are numbers on the kind. Without a last day of its own, a proof lasts that many months, and one of a kind without months does not end. `Remind` is so many days before the last day.
- `Newest` is yes for the one that lasts longest, per holder and kind. Use it in the view of an [inbox](#show-people-what-waits-for-them) source, so that a renewal ends the reminder.
- A record in `Asks` is refused for a person without a proof that counts on its day. The last day counts as well. Without a kind or a person, nothing is needed.
- What was saved before stays when a proof ends. `proofMissing "work_shifts" .wsh_id` names the kind that is missing, for the person and for whoever plans the shift. A stretch of `roster` has the same in `lacks`. A copy of a week leaves such a shift free.
- Somebody who offers a shift to a colleague hears only that they cannot take it.

### Let people wait for a place

`Queues` lets records wait under one that is full, such as people for a training. When a place comes free, the first one moves up in the same save.

```json
"Queues": {"training_people": {"Under": "tpe_tse_fk", "Free": "tse_free", "Do": "move_up", "Since": "tpe_since", "News": "tpe_news"}}
```

- `Free` is a `formula` on the record with the places, such as `tse_places - sum(tpe_seat)`. Give it a `minimum` of 0, so nobody can take a place that is not there.
- `Do` is an action without questions that takes a place. Its `Scope` is the view of those who wait. Everybody can start as waiting: whoever finds a free place has it at once.
- `Since` is the moment from which somebody waits. Set it to `$now`, also when somebody asks again. Without it the oldest record goes first.
- `News` turns to yes for whoever had to wait. Use it for an [inbox](#show-people-what-waits-for-them) source, and turn it off in the action that ends it.

`$myself` in the values of an action is the record of `People` about whoever runs it, such as their employee. `$me` is their user.

### Pay more for some hours

`Extras` works out which hours of a document pay more, such as those at night, in a weekend, on a closed day or above the contract. Users write the rules, since they differ by company and country. The app ships none.

```json
"Extras": {"timesheets": {"Label": "Extra pay", "Scope": "approved", "Times": "clockings", "Link": "clk_tms_fk",
  "Person": "tms_emp_fk", "Gets": "emp_extra", "Calendar": "emp_cal_fk", "Contract": "tms_expected",
  "Rules": {"Resource": "extra_rules", "Scope": "active", "Sort": "xtr_place", "Kind": "xtr_kind",
    "Kinds": {"Clock": "Hours of the day", "Closed": "Closed day", "Day": "Long day", "Week": "Overtime"},
    "Days": "xtr_days", "Weekdays": {"Every day": [1, 2, 3, 4, 5, 6, 7], "Saturday and Sunday": [6, 7]},
    "From": "xtr_from", "To": "xtr_to", "Above": "xtr_above", "Percent": "xtr_percent", "Also": "xtr_also", "Whole": "xtr_whole", "Since": "xtr_since", "Until": "xtr_until"},
  "Hours": {"Resource": "extra_hours", "Link": "xth_tms_fk", "Rule": "xth_xtr_fk", "Percent": "xth_percent", "Hours": "xth_hours", "Whole": "xth_whole"}}}
```

- `Times` are [stretches](#hours-of-a-day). `Gets` is a yes or no on the person, so nobody gets extra pay by accident.
- A rule of the kind `Clock` counts between two times, on the days it names. A night belongs to the day on which it starts. Without times, the whole day counts, until midnight. `Closed` looks at the closed days of the calendar of the person. `Day` and `Week` count the hours above a number, in the order they were worked. For a week without a number, that is the `Contract`.
- When several rules fit the same hour, only the highest percentage counts. A rule with `Also` adds to the others.
- `Whole` is for hours that the pay does not cover yet, such as overtime next to a monthly salary. They are counted apart, and each hour once.
- When the document enters the view `Scope`, the app writes the hours of each rule in `Hours`, with the percentage of that moment. Later changes to a rule leave them alone. They go away when the document leaves the view. Nobody else can write that list. Add them up with a `formula`, and let a [rulebook](#rules-that-users-write) turn them into money.
- `extras "timesheets" 12` returns the `lines` for a document, also before it is approved. `fixed` tells whether they are written down, and `gets` whether the rules count for this person. `tryExtras "timesheets"` works out one stretch from the values in the address: `day`, `from`, `to`, `closed`, the hours `before` it in the week and the `contract`.

### Balances that build up

`Allowances` takes the days of a range from a right with a period, such as 25 days of holiday in 2027.

```json
"Allowances": {"leave": {"Kind": "lea_lvt_fk", "Counts": "counted", "Link": "lea_lvr_fk",
  "Rights": {"Resource": "leave_rights", "Person": "lvr_emp_fk", "Kind": "lvr_lvt_fk", "From": "lvr_from", "Until": "lvr_until", "Days": "lvr_days", "Monthly": "lvr_monthly", "Carried": "lvr_carried", "Lapses": "lvr_lapses"},
  "Kinds": {"Tracked": "lvt_tracked", "Carry": "lvt_carry", "Months": "lvt_months", "Below": "lvt_below"}}}
```

With `Monthly`, a part is added on the first day of each month. What is left at the end moves to the next period, up to `Carry` days, and lapses after `Months`. A request that takes more than there is on its first day is refused, unless `Below` allows it. `allowance "leave" 4 "2027-06-01"` gives the balance on any day: `all`, `built`, `carried`, `taken`, `planned`, `lapsed`, `left` and `end`.

### Rules that users write

A `Rulebook` lets people write calculations as records, such as the parts of a salary.

```json
"Rulebooks": {"pay": {"Label": "Payroll",
  "Rules": {"Resource": "pay_components", "Code": "pac_code", "Rule": "pac_rule", "Scope": "active", "Always": "always", "Sort": "pac_place"},
  "Lines": {"Resource": "payslip_lines", "Link": "pyl_pac_fk", "Amount": "pyl_amount", "Entered": "pyl_entered", "Shown": "pyl_shown"},
  "Open": "open", "Names": {"salary": "psl_salary", "hours": "psl_hours"}, "Totals": {"gross": "earnings", "deductions": "deductions"}}}
```

A rule such as `min(gross, 9000) * 0.05` can use the `Names` of the document, the short name of another rule, a total and `entered`. It uses the same language as `formula`. The app orders the rules by what they need and refuses a circle, an unknown name or a name with two meanings when the rule is saved. A document in the `Open` view follows its rules. Outside it, its amounts and the text of each rule stay as they were. To correct a document that is final, copy its lines to a new one. Name a yes/no field in `Kept` under `Lines`, and let the action set it to `true` and copy `Shown`. Those lines then follow the rule as it was, whatever people changed since, and the new document gets no rules that came later. What else you use of a rule can change too, such as its short name or whether it is taxed. `"Keeps": {"pac_kind": "pyl_kind"}` under `Lines` writes those on the line while the document is open, and a copied line goes by its own. `tryRules "pay"` works out the values in the address and saves nothing.

The app ships no tax tables. Keep that clear in your screens too.

### Keep linked values together

These settings keep records in step without code:

- `"follows": "tim_inv_fk.inv_status"` keeps a derived value equal to a field of the linked record. It changes in the same save, so a view or a total can use it. Records from before the setting are filled when the new version opens them.
- `"agrees": {"tim_prj_fk": "tsk_prj_fk"}` on a link asks that the linked record has the same value: the task of an hour belongs to the project of that hour.
- `"starts": {"of": "tim_date", "every": "week"}` keeps the first day of the week or month a date is in. `"ends": {"from": "con_start", "months": "con_months"}` keeps the last day of a term, or use `days`. `"before": true` counts back from the date, such as the last day to give notice.
- `infer` with `latest` picks the record that counts on a day, such as the salary with the last first day before the end of the month. With `live` the link is looked up again when a matching record is added or changed later. `past` gives values to records that are made for data from before they existed. A week or month that still runs starts like any other.
- `Marks` on a rule in `Creates.Lines` writes the new document on every record it took, such as the invoice on each hour. With `Merge` and `Adds`, records with the same price become one line. `Until` takes only records up to a day the person chose. Combined with `follows` and a view, a record is billed once, and cancelling the document gives it back.

```json
{"Into": "invoice_lines", "Each": "time", "Link": "tim_prj_fk", "Scope": "to_invoice", "Until": {"tim_date": "inv_until"},
  "Marks": "tim_inv_fk", "Merge": true, "Adds": ["ivl_quantity"],
  "Values": {"ivl_prd_fk": "$tim_prd_fk", "ivl_quantity": "$tim_hours", "ivl_price": "$tim_price"}}
```

`Since` does the same at the other end and leaves out records from before a day of the new document.

A `Create` step can repeat too: `Each` with a `Scope`, a `Match` or both makes one record for each record it finds, such as a payslip for everyone on the payroll. `Until` and `Since` leave out records that start later or ended before.

### Find the price that counts

A price depends on the customer, the product, the quantity and the day. Keep each price as a record, and let the line look up the one that applies:

```json
{"name": "sol_prc_fk", "derived": true, "optional": true, "infer": {
  "match": {"prc_prl_fk": "sol_prl_fk", "prc_prd_fk": "sol_prd_fk", "prc_pgr_fk": "sol_pgr_fk"},
  "wide": ["prc_prd_fk", "prc_pgr_fk"],
  "upto": {"prc_least": "sol_quantity"},
  "latest": {"prc_from": "sol_day"}, "until": {"prc_until": "sol_day"},
  "always": true, "look": true}},
{"name": "sol_price", "from": "sol_prc_fk.prc_price, sol_prd_fk.prd_price"}
```

| Property | What it picks |
| --- | --- |
| `match` | Records with the same values, here the prices of this list |
| `wide` | Fields that may be empty in the record that is found. Empty means all. The name that comes first weighs more: a price for the product, then one for its group, then one for everything. |
| `upto` | The highest number that is not above the one of this record, such as the price from 100 pieces for a line of 120 |
| `latest` | The last record that started by a day |
| `until` | Leaves out records that ended before a day |

`"live": true` looks again when a record that could match is added, changed or removed. It works with `match` and `wide`. Rules of a territory can use it: a rule for Germany, one for Hamburg, and every customer moves as soon as somebody changes them. A choice by hand can go before the rule, because a link can copy the number of a linked record:

```json
{"name": "cus_rul_fk", "derived": true, "optional": true, "infer": {
  "match": {"rul_town": "cus_town", "rul_land": "cus_land"}, "wide": ["rul_town", "rul_land"],
  "always": true, "look": true, "live": true}},
{"name": "cus_are_fk", "derived": true, "optional": true, "from": "cus_are_own_fk.are_id, cus_rul_fk.rul_are_fk"}
```

`latest` and `until` also accept `$today` instead of a date of the record. `until`, `upto` and `wide` need `look`.

A copied number can be multiplied and divided by fields of the record that come before it, as in `"sol_prc_fk.prc_price * sol_size / sol_prc_size"`. `upto` can do the same: `{"prc_units": "sol_quantity * sol_size"}`.

The copied value follows the lookup. A line that grows from 90 to 120 pieces gets the price from 100. A price that somebody typed stays until the product changes. `POST /query/calculate` returns what the value would be on its own as `usual`. A page shows it with these two attributes:

```html
<small data-differs hidden>List price <span data-usual-of="sol_price"></span></small>
```

A form that starts with a customer in its address, such as `/app/create?resource=orders&sor_acc_fk=8`, fills in what that customer brings along.

### Keep amounts in the currency of a customer

An invoice to Hamburg is in euros, and the books are in dollars. Name the field that holds the currency on each amount, and say on the same record what one unit is worth. `AccountingCurrency` in `app.json` is the currency of the books.

```json
{"name": "inv_currency", "enum": ["USD", "EUR", "JPY"], "follows": "inv_acc_fk.acc_currency", "derived": true, "optional": true},
{"name": "inv_day_fk", "derived": true, "optional": true, "infer": {
  "match": {"day_currency": "inv_currency"}, "latest": {"day_from": "inv_issued"}, "always": true, "look": true}},
{"name": "inv_rate", "rate": "inv_currency", "from": "inv_day_fk.day_worth"},
{"name": "inv_amount", "formula": "sum(ivl_amount)", "currencyField": "inv_currency", "home": "inv_home"},
{"name": "inv_home", "formula": "sum(ivl_home)", "unit": "USD"}
```

Only the parts about currencies are shown. The lines follow the currency and the rate of their invoice, and `ivl_home` is `ivl_amount * ivl_rate`.

| Property | What it does |
| --- | --- |
| `currencyField` | The amount is in the currency that this field names. It is rounded and checked with the decimals of that currency, so yen have none. |
| `rate` | What one unit of that currency is worth in the books. In the currency of the books it is always 1. A rate that somebody types stays until the currency changes. A record without a rate is refused, with your `refusal` if there is one. `{currency}` in it becomes the code. |
| `home` | The field with the same amount in the books. Lists sort and add up by it. |

An empty code stands for the currency of the books, so existing records need no change. A customer with documents keeps its currency. Without any, it can still change.

**Copied amounts.** A price in dollars that an invoice in euros copies with `from`, or that an action copies with `$`, changes at the rate of the invoice. What a caller types is in euros already. An amount in a third currency is skipped, so the next source in `from` counts. An action that would put a dollar amount of a bank line on a payment in euros is refused.

**No mixed sums.** The app does not start when a formula adds up two currencies, or puts euros in a field in dollars. The check follows the currency through every step: euros times a rate are dollars. A sum over other records needs proof that they share the currency. Either their code follows this record, or the link has to agree:

```json
{"name": "pal_inv_fk", "agrees": {"pal_currency": "inv_currency"}}
```

Two functions help where a value depends on the currency. `is(code, USD)` is 1 for that currency and 0 for others, and `same(first, second)` compares two codes, or two links to the same list. An empty code counts as the currency of the books. This is the change of a ledger account, in the currency of the account:

```
jln_change * is(jln_held, USD) + jln_foreign * same(jln_held, jln_currency) * (1 - is(jln_held, USD))
```

**Gains and losses.** Keep both values on a payment: what the invoice was worth in the books, and what the money is worth on the day. For a payment in parts, `ratio(pal_open_home * pal_amount, pal_open)` takes the same share of the value as of the invoice, and the last part takes what is left, to the cent. The difference is the gain or loss.

**Around it.** `Instalments` take a `Value` for the parts and for the document, and divide the value in the books along with the amount. `Statements` take a `Currency`, the field of the party. `Suggestions` only pair amounts in the same currency. An action with `Attach` refuses records in another one. A CSV download adds a column with the code.

**In a page**, pass the record along, because the amount alone does not say its currency:

```html
{{exact "inv_amount" .inv_amount .}}
{{total $invoices (home "inv_amount")}}
{{totalIn $invoices "inv_amount" "EUR"}}
```

`exact`, `show` and `inputAmount` take the record or a code. `total` refuses a field in several currencies. `home` names the field to add up instead, and `totalIn` adds up the records in one currency. `rounded 10.126 "EUR"` rounds like a record does. The inputs of an action carry the currency they will have in `.Unit`, when that is known.

**Older data.** A new field can start with what another one held: `"was": "pay_amount"` on `pay_home`. A record in another currency starts with the default instead.

### Let the exchange rates arrive

The European Central Bank publishes what a euro is worth on every working day, for free and without an account. Name the list with rates, and a record that remembers what is turned on. Nothing is asked until a person turns it on.

```json
"Singles": ["rate_feeds"],
"DailyRates": {
  "Resource": "rates", "Currency": "rte_currency", "From": "rte_from", "Worth": "rte_worth",
  "Given": "rte_given", "Note": "rte_note", "Roles": ["finance"], "Page": "rates", "Lock": "books",
  "Settings": {"Resource": "rate_feeds", "On": "rtf_on", "Currencies": "rtf_currencies", "New": "rtf_new",
    "Day": "rtf_day", "Checked": "rtf_checked", "Problem": "rtf_problem", "Skipped": "rtf_skipped", "Person": "rtf_usr_fk"}
}
```

The list has one rate per currency and day, so `rte_from` has `"within": ["rte_currency"]`. `Worth` is what one unit is worth in `AccountingCurrency`. `Given` is a date that is `derived` and `optional`. It holds the day on which the bank published the rate, and `Note` shows how it was worked out, such as `ECB: 1 EUR = 1.0662 USD = 0.83415 GBP`. `Roles` can turn it on besides an administrator. The record under `Settings` is under `Singles`, and only this feature reads and writes it.

**In a page**, `daily_rates` gives `on`, `may`, `currencies` with a `code` each, `chosen`, `day`, `checked`, `problem` and `skipped`. A form posts `do` with `on`, `off`, `read` or `leave` to `/api/daily-rates`, and `currency` once for each that is chosen.

**Closed months stay as they are.** `Lock` names the entry under `Locks` that closes the books, and `Settings.Skipped` a text without a `Limit`. A rate that is caught up for a day that is closed in one of the companies is not added. The last one that was left out counts from the first open day. `skipped` lists the others with their `currency`, `from` and `worth`, so that a page can offer them, until somebody enters them or posts `leave`. A rate that a person enters for a closed day still counts, and changes translated figures of that month. When a company cannot be opened, the days before this month count as closed. The first rate of a currency also counts for every day before it, so once a month is closed, a rate that arrives for a day before the first one is left out as well. Only a month that another company closes in the second between looking and saving is missed. A rate that the bank published late takes the place of the older one that counted on that day until then, unless a person entered or changed it, or it is the first rate of its currency and a month is closed. In a company with books in another currency, the first rate can be a later one than in the first company, and a new rate before it then counts in its closed months too. Give every currency a rate from the day you start, and none of this happens.

**What a person enters stays.** An existing rate for a currency and a day is never changed or removed. A rate that arrived and that a person changes becomes theirs, so its day and note are cleared. An import leaves a rate that is there for the same day alone, and says so. Leave out a currency for which you keep one rate for a month, because a rate counts until the next one.

| What happens | What it does |
| --- | --- |
| The bank publishes in the afternoon | The rate counts from the next day. |
| A weekend or a holiday | The last rate goes on. |
| It is turned on, or a currency is added | It starts with the rate that counts today. |
| The bank does not answer | It is asked again every hour. After a day the page and the inbox of `Roles` say so. |
| The server was off, or the bank was away | The working days that were missed are filled in, up to 90 days, except on closed days. Documents keep the rate they have. |
| It was turned off for a while | The days in between stay as they are. |
| The bank has no rate for a currency | The others arrive, and the page names the missing one, unless somebody entered a rate for it in the last month. If the books are in such a currency, no rates arrive. |
| A rate is more than a fifth away from the one before it | It is not used, and neither are the next ones that are as far away, until a person enters the right one. |
| The list stands still | After more than four working days without a new list the page and the inbox say so. A list that old is not used to start with. |
| The answer is no list of rates, or one value in it is odd | Nothing of it is used. |

**Several companies.** The first company asks the bank. The others get the rates through [`Rates`](#give-a-company-books-in-another-currency), worked out for their own books.

**What the rates are for.** The bank publishes them for information only, and advises against using them for transactions. Say in the page that the bank is the source and that you worked the rates out from it. The rate at which money is really exchanged is another one, so let a payment have its own.

**To test.** `BINNENKERN_RATES_ADDRESS`, or `RatesAddress` in the options, names a stand-in such as `http://127.0.0.1:8492/`. With `BINNENKERN_SCHEDULES=off` nothing is asked.

### Keep several companies in one workspace

Two companies with the same owner need books that never mix, and one list of customers. Name the record that describes a company, and the lists that all of them use.

```json
"Companies": {
  "Resource": "company", "Name": "cpy_name",
  "Shared": ["users", "accounts", "contacts", "products", "suppliers", "ledger"],
  "Own": {"accounts": ["acc_limit"], "products": ["prd_reorder", "prd_cost"]},
  "Fresh": ["prd_reorder"],
  "Start": "company.json",
  "Together": ["/companies"]
}
```

Until somebody adds a second company nothing changes. An administrator adds one with `POST /api/companies` and a `name`, or with a form that has `data-visit` with the page to open in it, such as `<form action="/api/companies" data-visit="/company">`. `{{if addsCompany}}` shows it to whoever may. The first company stays at `/app/orders`. The new one gets a word of its own and lives at `/harbour/orders`, with `/harbour/api`, `/harbour/query` and `/harbour/mcp`. Links and forms in a page are written as always, such as `href="/orders"`, and lead to the company it is shown in.

**Each company is complete.** Everything that is not shared is its own: records, numbers that start at 1, totals, stored totals, limits, closed days, schedules, files, history and what somebody follows. With PostgreSQL it has its own schema, `bk_name__harbour` next to `bk_name`, and with files its own file in `.data/companies`. A backup of the database, or of `.data`, has all of them. Records that exist when the second company is added belong to the first.

**Shared lists** live in the first company and the others hold a copy with the same numbers, so references, filters and permissions work everywhere as before. A change is made in the first company first, in whichever company somebody works, and reaches the others before they answer their next request. It is one decision: a change that the first company refuses is not saved anywhere. A record that does not fit another company, for example because an open order there is above the new limit, stays as it was in that company until it fits, and `GET /api/companies` lists it under `behind`. A shared list can only refer to shared lists, except in the fields under `Own`.

**`Own`** names fields of shared lists that each company fills in by itself. A new company starts with the value of the first one, and with an empty field or the default for those in `Fresh`. A reference to a list that is not shared starts empty as well. `Start` is a file like `seed.json` with the first records of a new company.

**Who may open what.** One sign-in is good for all companies. The People page asks which ones somebody works in, and a key for a program gets the same choice. In the settings of a server it is `Companies` on an identity, with `first` for the first company. Somebody without that list works in the first company only, and an administrator can open every one. The role is the same in each.

In a page, `companies` lists what the reader can open, each with `Name`, `Word`, `Address` and `Here`. It is empty in a workspace with one company, so that a switcher only shows when there is something to switch:

```html
{{range companies}}<a href="{{.Address}}" {{if .Here}}aria-current="true"{{end}}>{{.Name}}</a>{{end}}
```

**Figures together.** `across "income" "2026-11"` runs a report in every company the reader can open, and gives the reports next to each other. Each company applies the reader's own permissions. A page that uses it has to be listed under `Together`, because it follows changes in all of them, and it exists in the first company only. `Nets` takes the name of a collection in the report and one or more lists of its groups, and gives the amount of `Each` company and their `Sum`:

```html
{{$all := across "income" "2026-11"}}{{$n := $all.Nets "now" (rows "ledger")}}
<tr><th>Net income</th>{{range $n.Each}}<td>{{.}}</td>{{end}}<td>{{$n.Sum}}</td></tr>
```

What the companies sold to each other is still in the sum. [Leave it out](#leave-sales-between-companies-out-of-the-figures) with one more setting.

**Personal data** in a shared list is removed in the first company, and then in all others. Checks and repairs work on one company at a time: add `-company harbour` to `-check`, `-totals`, `-files`, `-protect` or `-replay-privacy`.

`Several` names fields that say something only with more than one company, such as which of them a customer is. Until the second one is there, no list offers them as a column or a filter.

### Give a company books in another currency

A company in Germany keeps its books in euros, next to one in dollars. Say where the exchange rates are, and how to translate the figures when they are added up:

```json
"Companies": {
  "Rates": {"Resource": "rates", "Currency": "rte_currency", "From": "rte_from", "Worth": "rte_worth", "Source": "rte_first"},
  "Translation": {"Kind": "lac_type", "Closing": ["Asset", "Liability"], "Average": ["Income", "Expense"]}
}
```

Now `POST /api/companies` and the form take a `currency`, and a `rate`: what one unit of it is worth in the currency of the first company. Without `rate` the latest one in the list counts. The currency of the books cannot change later. Without `currency` a company has the same as the first, and nothing below matters.

**The definitions stay as you wrote them.** `AccountingCurrency` is the currency of the first company. In the other one every amount, default, formula and list of choices that says so means its own currency. In a list of foreign currencies the two change places. Leave a field empty for "the currency of the books here", as a ledger account does, because a shared record with a code means the same everywhere.

**Amounts in shared lists**, such as the price of a product, become `Own` fields by themselves. They start converted at the rate of the day, and each company changes its own. An amount with a currency next to it, such as a price list in dollars, stays what it is. Amounts in the `Start` file are taken as they are.

**Rates** entered in the first company arrive in the others as seen from there: with 1.25 dollars for a euro, a dollar is 0.8 euros, and a pound comes along. A correction follows, by the link in `Source`. A rate that somebody enters or changes in the other company counts there instead, and later corrections leave it alone.

**Figures together** are in the currency of the company in which the page is open. Accounts of a kind under `Closing` count at the rate of the last day, those under `Average` at the average rate of each month, and all others, such as capital, at the rate of the day of each entry. So the accounts no longer add up to zero. `Translated` gives the difference, and it belongs in equity:

```html
{{$moved := $all.Translated "now"}}
{{if $moved.Any}}<tr><th>Exchange differences</th>{{range $moved.Each}}<td>{{.}}</td>{{end}}<td>{{$moved.Sum}}</td></tr>{{end}}
```

`$nets.Plus $moved` adds it to a total. Each company in `$all` has its `Books` and, when it was translated, the `Rate` of the last day.

In a page, write `books` where a function wants a currency, `{{print books}}` to show it, and `booksIn` for the currencies a new company can have.

### Let companies sell to each other

When one company sells to another, both need a document, and somebody usually types the second one. Here an order in one company writes the purchase in the other.

First say which customers and suppliers are companies. Each list has an optional, unique text for the word of the company, and `Values` describe a company to one that does not know it yet:

```json
"Partners": {
  "accounts": {"Field": "acc_company", "Values": {"acc_name": "$cpy_name", "acc_usr_owner_fk": "$me"}},
  "suppliers": {"Field": "sup_company", "Values": {"sup_name": "$cpy_name"}}
}
```

`Currency` names the field with the currency of a customer or supplier. A partner that is made for a dealing starts with the one of the document, so that a purchase in euros is not refused for a supplier in dollars.

Then make a list that keeps what the companies told each other, and name its fields under `Dealings`. All of them are `derived`, and every company has the list for itself. `Way` is an enum of `Sent` and `Received`, and `Status` one of `Sending`, `Waiting`, `Taken`, `Done`, `Declined` and `Dropped`. `Content` holds what waits, so give it a `text` privacy class and hide it from roles that should not read it.

```json
"Dealings": {
  "Resource": "dealings", "Company": "dea_company", "Way": "dea_way", "Rule": "dea_rule",
  "Status": "dea_status", "Record": "dea_record", "List": "dea_list", "Their": "dea_their",
  "Title": "dea_title", "Lines": "dea_lines", "Why": "dea_why", "Number": "dea_number",
  "Content": "dea_content", "Person": "dea_usr_from_fk", "Taker": "dea_usr_taken_fk",
  "Day": "dea_day", "Over": "dea_over", "At": "dea_at",
  "Rules": {
    "order_booked": {"Label": "Purchase for this order",
      "Resource": "orders", "When": "inside_booked", "With": "$sor_acc_fk",
      "Marks": {"sor_answer": "Asked"}, "Declined": {"sor_answer": "Declined"},
      "Create": {"Create": "purchases",
        "Values": {"pur_name": "$sor_name", "pur_sup_fk": "$partner", "pur_reference": "$number"},
        "Lines": [{"Into": "purchase_lines", "Each": "order_lines",
          "Values": {"pul_prd_fk": "$sol_prd_fk", "pul_quantity": "$sol_quantity", "pul_price": "$sol_price"}}]}},
    "invoice_paid": {"Label": "Payment",
      "Resource": "payments", "When": "inside_invoice", "With": "$pay_acc_fk",
      "Do": ["settle_bill"], "Of": "$pay_inv_fk", "Day": "pay_date",
      "Inputs": {"pay_amount": "$pay_amount", "pay_date": "$pay_date"}}
  }
}
```

A rule applies when a record comes into the view `When`, and `With` leads to a customer or supplier who is one of the companies. It does one of three things there:

- `Create` makes a document. `$partner` is this company as a customer or supplier there, `$number` the number of the record here, and `$there.sor_quo_fk` the record there that belongs to a link here. `Then` runs an action on the new document.
- `Do` runs the first action in the list that fits the record there. `Of` is the link here that leads to it, and without `Of` it is the counterpart of the record itself. `Through` names a link to follow when only a neighbour is known there, such as from a bill to its receipt.
- `Set` writes fields of the counterpart.

**The change here never waits for the other side.** It is saved together with a note of what to tell, and the other company takes it in right after that, exactly once, also when the server stops in between. The checks of the other company apply. When it refuses, because the month is closed or a number is too high, the dealing waits there with the reason. Both sides see it.

**Somebody there decides.** `Ask` leaves every dealing of a rule to a person. A role can only decide what it could do itself, so a payment is for those who book payments, and a purchase for those who make purchases. Two ordinary actions on the list do the rest: one that sets the status to `Taken`, with the day as an optional input for a month that is closed, and one that sets it to `Declined`, with a reason. `Marks` changes the record here at the moment it is sent, and `Declined` when the answer is no. An action can then `Require` an answer. `Ends` tells that the two records no longer belong together, such as after a cancellation.

What arrives from another company is not sent back, so an order that made a purchase does not make a second order. Nobody needs access to the other company for this. The person who started it is on the record, and permission to do it here is enough. `"Told": true` on an action keeps it for the other company, and nobody can start it by hand.

In a page:

- `deals "orders" .sor_id` lists what the other company knows about a record, each with `Company`, `Label`, `Status`, `Number`, `Title`, `Why` and a `Link` for readers who can open it.
- `dealing .dea_id` is one dealing, with the `Values` and `Lines` that wait.
- `allCompanies` lists all companies, for a form that says which one a customer is, and `companyName "harbour"` gives the name of one.

### Leave sales between companies out of the figures

A group that sells a tablet to itself has not sold anything. `Eliminations` takes such sales out of the figures together:

```json
"Eliminations": {
  "Report": "balance", "Now": "now", "Before": "before", "Company": "jln_company",
  "Kind": "lac_type", "Income": "Income", "Expense": "Expense",
  "Due": 1100, "Owed": 2000, "Stock": 1200, "Cost": 5000, "Tax": 2200, "Reclaim": 1300
}
```

`Report` is a report with the balance of each account until a day, in `Now`, and until the day before the period, in `Before`. `Company` is the field of a line that names the other company, and it can follow the customer of the document. `Kind` tells income from expense. The numbers are the accounts for amounts to receive and to pay, stock, cost of sales, tax to pay and tax to reclaim.

`between "2026-11"` gives what to leave out. Add it to the sum of `across`, with `true` for the period itself and `false` for everything until its end:

```html
{{$all := across "income" "2026-11"}}{{$less := between "2026-11"}}
{{range rows "ledger"}}{{$n := $all.Nets "now" .lac_id}}
<tr><th>{{.lac_name}}</th><td>{{sum $n.Sum ($less.Less true .lac_id)}}</td></tr>{{end}}
```

- Sales, their cost, and what the companies owe each other disappear.
- Goods that are still in stock count at what the first company paid. How much of the stock came from the other company, and what was earned on it, is an estimate from the totals: the share of all goods that came in, and the margin on all sales between the two.
- Goods on the way count as stock.
- The result always balances.

With [books in several currencies](#give-a-company-books-in-another-currency) two more settings are needed. `Exchange` is the account for exchange gains and losses, which stay in the figures. `Open` names the invoices that the buyer has not booked, because the amounts alone cannot tell them from a change of the rate:

```json
"Exchange": 7100,
"Open": {"Resource": "invoices", "Scope": "unmatched", "Company": "inv_company", "Date": "inv_issued", "Booked": "inv_booked", "Sum": "inv_home"}
```

`Booked` is the day on which the buyer booked it, so that the figures of an earlier day still count it. The sales are left out at the rate at which they were sold.

`Between` adds pairs of accounts for what companies have of each other besides invoices. The first of a pair belongs to the one that lends or owns, the second to the other one:

```json
"Between": [[1160, 2060], [1170, 3010]]
```

Here 1160 is a loan given and 2060 a loan received, 1170 the shares in a company and 3010 the capital they paid for. Both disappear. What does not match stays in the figures: a loan that only one of them has booked, or shares that cost more than the capital behind them. `.Held` lists each of them with the lender or owner as `First`, `Here` and `There` for what each has in its books, and `Left` for the rest.

`.Pairs` compares what each two companies say they owe. `Here` is the amount in the books of the `First`, `There` in those of the `Second`, and `Difference` is explained by `Unbooked`, invoices that the buyer has not booked, and `Other`, such as a payment that only one of them has. That last part stays in the figures until both have it.

`.Partial` is true for a reader who cannot open every company. Nothing is left out for them, because the other half is missing. In PostgreSQL the amounts come from totals per day, so the size of the ledger does not matter.

#### Say how much of a company belongs to others

`Stakes` under `Companies` names a list of the first company with what it owns of the others: a text with the word of the company, a percentage, and the day from which it holds.

```json
"Stakes": {"Resource": "stakes", "Company": "stk_company", "Share": "stk_share", "From": "stk_from"}
```

The figures together still count all of every company. `Others` tells which part of them belongs to others, at the share on the last day of the period:

```html
{{$others := $all.Others ($all.Nets "now" $income $spend)}}
{{if $others.Any}}<p>{{$others.Sum}} belongs to other owners.</p>{{end}}
```

`.Owned` of each company in `across` is its percentage, and 100 as long as nobody wrote down another one. A share from a later day waits for that day. Only the first company keeps the list. The others refuse a record in it, and so does a word that is no other company.

### Hold records while a total is too high

`follows` can also name a calculated field, and `while` limits it to the records in a view. The value then moves with every save that changes the total:

```json
{"name": "acc_excess", "formula": "max(acc_used - acc_limit, 0) * given(acc_limit)"},
{"name": "sor_excess", "follows": "sor_acc_fk.acc_excess", "while": "booked", "derived": true, "optional": true}
```

Every booked order of a customer over the limit has a value above zero. When a payment arrives, all of them change in the same save. Outside the view the value is empty. An action whose `Scope` asks for zero refuses the others, and says its `Refusal`. The app refuses to start when the followed total depends on the value that follows it.

Several rules with `Marks` can fill one document. The action is offered when any of them finds something.

On a field that copies with `from`, `while` lets the value move along for as long as the record is in the view. Subscriptions that run then take the new tax of their customer, and on a line the view is of its document:

```json
{"name": "rin_txc_fk", "from": "rin_acc_fk.acc_txc_own_fk", "while": "going", "optional": true}
```

A record that was given another value than its source had keeps it, and the history of the record shows each move. Records from before you add `while` stay as they are until the source changes again.

With `"keep": true` next to `while`, the value stays as it was when the record left the view. A draft then follows the stock of today, and what was posted keeps the number it was posted with.

### Divide an amount over lines

`share` gives each line its part of an amount of the document, such as freight over the goods it came with:

```json
{"name": "lcl_share", "derived": true, "default": 0, "share": {
  "of": "lco_amount", "choose": "lco_by",
  "from": {"Value": "lcl_value", "Quantity": "lcl_quantity", "Weight": "lcl_weight"}}}
```

The parts are rounded to the cent and always add up to the whole. `choose` names a field of the document that says which number of the line counts. Use `by` with one field when there is no choice. When that number is zero on every line, nothing is divided.

`within` divides separately for each value of the fields it lists, and `most` names a field that caps the part of a line. With both, two lines for the same product share the stock of that product, and neither gets more than it brought in.

Amounts below zero are divided the same way. When an action changes the amount or makes the document, the shares are ready before its workflow starts, so a step with `Each` can book them.

### Let people arrange pages

People can put the parts of a page in another order, hide some and add cards of their own. An administrator can do the same for a role or for everybody. Mark the parts in your page, and point `OwnPages` to a list that no role opens:

```json
"OwnPages": {"Resource": "page_layouts", "Page": "plo_page", "Owner": "plo_usr_fk", "Role": "plo_role", "Body": "plo_body"}
```

The page and the role are texts, the owner is a link to the people, and the body is a text with a `limit` of 60,000. All but the page are optional.

```html
<div class="grid" data-parts>
  <section data-column="main"><p>This customer is over their limit.</p>
    <h2 data-part="details">Details</h2><dl>…</dl>
    <h2 data-part="orders">Orders</h2> …</section>
  <aside data-column="side"><h2 data-part="files">Files</h2> …</aside>
</div>
```

A part starts at an element with `data-part` and runs to the next one. What stands before the first part of a column always stays there, so put a warning there. A part takes its title from its first heading, or from `data-part-title`. Give each part a name that stays the same, also when its heading changes. If a name stands in two columns, or an element is never closed, the page stays as it is.

`arrangeHere` gives the address for a link to arrange the page, or nothing when this page has no parts. A page that has them only for some records, or on one of its tabs, loses the link where it shows none:

```html
{{with arrangeHere}}<a href="{{.}}">Arrange</a>{{end}}
```

Your application draws the rest with three components. `own-page-bar` is the bar above the page while somebody arranges it, `own-page-part` stands around each part then, and `own-page-card` draws a card. The sample ERP has all three to copy. The framework brings the script that moves the parts, with the mouse and with buttons.

An arrangement of a record counts for every record of that list. The one of the person comes first, then that of their role, then that of everybody. A part that you add in a later version follows the part before it on your page.

The server draws the page for its reader as always, and moves the parts afterwards. So no arrangement shows something that the page would not show. A card asks again for each reader. A list and a report on it count only what that reader may see, a list that is narrowed or sorted by a field they do not see is not there, also when the rule of its view uses that field, a field that their role does not see is left out, and so is a card with nothing left. Whoever arranges a page with such a card reads only that there is one, and keeps it when they save.

With `Boards` in `OwnReports`, a dashboard takes lists and texts as well. In `ownBoard`, `Lists` has the lists to add, and `Card` is on a tile that is no report. `First` tells for whom this dashboard can open first. Put `Mark` in `data-was` beside `data-order`, so that a drag from an older page is refused.

### Let people build reports and dashboards

`OwnReports` lets everybody count and add up the records they can see, save the result and share it. Two lists keep what they save:

```json
"OwnReports": {
  "Resource": "kept_reports", "Name": "rpt_name", "Query": "rpt_query", "Owner": "rpt_usr_fk",
  "Shared": "rpt_shared", "Removed": "rpt_removed", "Page": "reports",
  "Ready": {"cycle_time": {"Name": "Days from start to finish", "About": "How long work takes once somebody begins.",
    "Query": "on=tasks&by=tsk_ended:week&sum=tsk_begun..tsk_ended:med&dated=tsk_ended&period=last90Days"}},
  "Boards": {
    "Resource": "kept_dashboards", "Name": "dsh_name", "Tiles": "dsh_tiles", "Owner": "dsh_usr_fk",
    "Shared": "dsh_shared", "Removed": "dsh_removed", "Page": "dashboards",
    "Ready": {"work": {"Name": "How long work takes", "Roles": ["team"], "Tiles": [{"report": "cycle_time", "wide": 2}]}}}}
```

A report is an address, as a list is:

- `on=orders` names the records. `where`, `scope` and `q` narrow them as they do on the list.
- `by=sor_acc_fk` makes groups, twice at most. A path such as `sor_acc_fk.acc_country` follows links, and `by=sor_date:month` takes days together by `day`, `week`, `month`, `quarter` or `year`.
- `sum=sor_total:sum` works out a number, up to six times. A number has `sum`, `avg`, `med`, `min` and `max`, a yes or no has `share`, and a link has `unique`. `sum=tsk_begun..tsk_ended:avg` counts the days between two dates, and `sum=count` the records.
- `sum==([ivl_amount:sum]-[ivl_cost:sum])/[ivl_amount:sum]|%|Margin` works a number out from others. Names in brackets are sums as above, and need not show in the report. It knows `+ - * /`, `min`, `max`, `up` to round up, and `total([ivl_amount:sum])` for the number of the whole report. After the first bar comes `%`, `1` for a plain number, or nothing to let the framework choose, and then the name. In a web address the signs `+`, `%` and `=` have to be written as `%2B`, `%25` and `%3D`.
- `dated=sor_date&period=thisQuarter` counts one period, and `compare=prior` or `year` sets an earlier one next to it.
- `chart` is `bar`, `column`, `line`, `share`, `number` or `table`. `sort` and `limit` choose the order and how many groups show.

A dashboard has up to 24 tiles. In `Ready` a tile names a ready `report`, or brings its own `query` and `name`:

```json
{"name": "Late invoices", "query": "on=invoices&scope=late&sum=inv_open:sum&chart=number", "wide": 1}
```

- **What people add:** a form to `/own-boards/3` with `query` and `title` makes a report that is only on that dashboard. `add` puts a saved report on it, `record` a card about one record by its number or address, `card` a list, and `text` with `said` a text.
- **Each tile by itself:** `period` and `chart` in a tile go before those of its report. A tile with a period of its own keeps it when the reader chooses one for the whole dashboard. People change them with `tile` and `report`, the place and key of the tile, and `period` or `chart`. An empty `period` follows the dashboard again. `fields`, once for each, chooses what the card of a record shows.
- **In the page:** `ownBoard` gives each tile `Periods`, `Charts` or `Fields` to choose from while it is being arranged, and `Change`, the address where its maker builds it further. `Build` is that address for a new one. `ownReportPage` then has `For`, the dashboard, and every link on the page stays with it.
- **Who sees it:** a card of a record is there only for those who can open the record, with the fields that their role shows.

A calculation is done for each group and once more for the total, so the margin of the total is right and not a sum of margins. Without one of its numbers, or divided by nothing, there is no answer. Adding days to money is refused. A role that cannot see the cost gets no margin either, so the whole report stays closed for it. A form with `calcText`, `calcName`, `calcShow` and `calcAt` takes the names that people read, such as `([Sales] - [Cost]) / [Sales]`, and `ownReportPage` gives what it needs in `Formula` and `Numbers`.

Every reader gets their own answer. A report counts only the records and fields that the role of the reader opens, also when somebody else made it, and a dashboard leaves out the reports that count what the reader cannot see. A role needs the two pages in `Pages`. A total on a dashboard and the list behind it are always the same records.

PostgreSQL adds up long lists itself, and uses the totals per day that the framework keeps when they answer the question.

`Sends` lets people send a report or a dashboard by email at fixed times. It needs `Mail`, and a list that no role opens:

```json
"Sends": {"Resource": "report_schedules", "Owner": "rps_usr_fk", "What": "rps_what", "Rule": "rps_rule",
  "Next": "rps_next", "Last": "rps_last", "Detail": "rps_detail", "Removed": "rps_removed"}
```

- It goes every day, every working day, every week or every month, at a time in `TimeZone`. It can go to people and to whole roles, and a role means whoever has it at that moment. Only people with a sign-in that opens the page can get it, at the address they sign in with or the one in `Calendar.Address`.
- The numbers are worked out when the email leaves, once for each receiver and with the rights they have then. The list of emails says that a report went out, and never what was in it. Somebody who lost a role in between gets nothing.
- The emails and the next time are saved together, so nothing goes twice. After a server was off, a report goes once and not for every day that was missed.
- Whoever gets a report can stop it for themselves. It ends by itself when the report is removed or its maker can no longer sign in, and the maker finds that in the inbox.
- Links in the email need the address of the server, in `BINNENKERN_ADDRESS`.

A page posts to `/own-sends` with `report` or `board`, `every`, `weekday`, `monthday`, `at`, `to`, `file` and `some`, and to `/own-sends/4` with `now`, `stop` or `remove`. `ownReportPage` and `ownBoard` give the choices in `Send`.

`ownReportPage` and `ownBoard` give a page what it needs to draw. `{{.Answer.Draw 20}}` draws the chart with at most 20 groups. Give the scrolling part of the page `data-build`, so that a choice does not load the whole page again. `GET /api/own-reports` answers the same address as JSON, or as a file with `format=csv`. Agents have the tools `report_choices` and `report`. `binnenkern verify` checks every ready report.

### Compare figures by any subject

`Analyses` adds up figures from several lists and tells them apart by subject, for a period next to an earlier one:

```json
"Analyses": {"sales": {"Label": "Sales",
  "Sources": [
    {"Resource": "invoice_lines", "Scope": "sold", "Date": "ivl_inv_fk.inv_issued",
     "Sums": {"net": "ivl_amount", "cost": "ivl_cost"},
     "By": {"customer": "ivl_inv_fk.inv_acc_fk", "product": "ivl_dll_fk.dll_prd_fk, ivl_prd_fk"}},
    {"Resource": "credit_lines", "Date": "crl_crd_fk.crd_date",
     "Sums": {"net": "-crl_amount", "cost": "-crl_cost"},
     "By": {"customer": "crl_crd_fk.crd_acc_fk", "product": "crl_ivl_fk.ivl_prd_fk"}}],
  "Measures": [{"Name": "net", "Label": "Sales"}, {"Name": "cost", "Label": "Cost"},
    {"Name": "margin", "Label": "Margin", "Left": "net", "Right": "cost", "Op": "difference"},
    {"Name": "rate", "Label": "Margin %", "Left": "margin", "Right": "net", "Op": "percent"}],
  "Subjects": [{"Name": "customer", "Label": "Customer"},
    {"Name": "product", "Label": "Product", "None": "Other lines"}]}}
```

- A minus sign takes an amount off, such as a credit note.
- A path can follow links. With several paths, the first one that leads somewhere counts.
- `"Of": {"account": "income"}` keeps a source to records whose subject is in that view of its own list. A source may leave out a measure that it says nothing about.
- A record without a day counts today. `None` names what has no subject.
- A period that still runs is compared with as many days of the other one.
- A subject whose records are in `Trees` has what is below it too, such as a cost centre with its parts. Its row comes right above those, `Depth` says how deep it is, and `Direct` has its own part when that is less. Choosing one looks at everything below it as well.

`{{$f := analysis "sales"}}` reads the address of the page: `by`, `period` such as `2026-Q4`, `compare` with `prior`, `year` or `none`, `sort`, `limit`, and a subject such as `customer=4` to look inside one customer. The result has `Measures`, `Rows`, `Rest`, `Trend` and `Subjects`. `GET /api/analyses/sales` gives the same, and `format=csv` a file. Agents have the tools `analysis`, `outlook` and `envelope`.

A role needs `"Figures": {"sales": ""}` in its policy. `{"sales": "person"}` shows only the records whose subject `person` is the caller. `canFigure "sales"` asks this in a template.

#### Put goals next to the figures

`Goals` reads targets from a list, such as what to sell per month:

```json
"Goals": {"Resource": "sales_targets", "Period": "stg_name", "Amount": "stg_amount", "Measure": "net",
  "Links": {"person": "stg_usr_fk", "kind": "stg_pgr_fk"}}
```

- **Period:** a text such as `2027`, `2027-Q1` or `2027-03`, with every link in its `within`, so that nobody sets the same goal twice.
- **Whom a goal is for:** the links it fills in. One with a person and a product group is for that group with that person, and shows when both are chosen. One without links is for everything.
- **Longer periods:** a year adds up its quarters, and a quarter its months, unless it has a goal of its own.
- **Unit:** the amount has the unit of `Measure`, which is the first measure when left out.

Rows get a `Goal` with `Amount`, `Reached` in percent and `Left`. `Goals` in the result has the `Total`, and `Gone` says how much of the period has passed. When there is no goal for the whole page, `Total` adds up the rows and `Summed` is true. A role that sees only its own figures sees only goals that name itself or its team.

`POST /api/analyses/sales` with `{"divide": "2027", "only": {"person": 4}, "like": "before"}` gives each month its part of the goal for the year. `before` follows the same months of a year earlier, and `even` makes them equal. The parts add up to the cent. Goals that are there already are replaced only with `"replace": true`. The caller must be allowed to create and edit the goals. In a page, `goals "sales"` has what a form to set them needs.

### Say how much cash to expect

`Outlooks` starts with a balance and adds what should come in and go out, per week or month:

```json
"Outlooks": {"cash": {"Label": "Expected cash", "Account": "account",
  "Opening": {"Resource": "posting_lines", "Date": "jln_jrn_fk.jrn_date",
    "Sums": {"amount": "jln_change"}, "By": {"account": "jln_lac_fk"}},
  "Accounts": ["banks.bnk_lac_fk"],
  "Sources": [
    {"Name": "invoices", "Label": "Open invoices", "Resource": "invoice_parts", "Scope": "to_pay",
     "Amount": "ivp_open", "Date": "ivp_due", "Late": true, "Party": "ivp_acc_fk"},
    {"Name": "contracts", "Label": "Recurring bills", "Resource": "recurring_bills", "Scope": "active",
     "Amount": "rbl_amount", "Date": "rbl_next", "Out": true, "Terms": "rbl_ter_fk", "Plan": "bill_parts",
     "Repeat": {"Every": "rbl_every", "Steps": {"Month": "1m", "Year": "12m"}, "Until": "rbl_until"}}]}}
```

Nothing is saved, so the answer is always that of the documents that are open now. `Terms` splits an amount by the payment terms of the record, read the way `Plan` says in `Instalments`. What is overdue counts in the first week. `Late` marks what others pay, and `late=14` in the address moves it two weeks.

`outlook "cash"` gives `Opening`, `Buckets` with `In`, `Out` and `Balance`, `Sources`, `Lowest`, and `Below` for the first week under zero. With `at=2027-01-04` it lists what that week is made of. The page also reads `by` and `count`, and `GET /api/outlooks/cash` answers the same. The right is in `Figures` too.

### Say how a period will end

`Forecasts` puts what is won and what is still open next to a goal, and tells it apart by person, team or any other subject:

```json
"Forecasts": {"outlook": {"Label": "Forecast", "Resource": "deals", "Value": "dea_amount",
  "Open": "open", "Won": "won", "Due": "dea_close", "On": "dea_won_at", "Weight": "dea_stage",
  "Judgment": "dea_said", "Sure": ["commit"], "Likely": ["upside"], "Apart": ["excluded"],
  "Subjects": [
    {"Name": "person", "Label": "Person", "Path": "dea_usr_fk", "Goal": "gol_usr_fk"},
    {"Name": "team", "Label": "Team", "Path": "dea_usr_fk", "Circle": "teams", "Goal": "gol_tem_fk"},
    {"Name": "area", "Label": "Territory", "Path": "dea_cus_fk.cus_are_fk", "Goal": "gol_are_fk"}],
  "Goals": {"Resource": "goals", "Period": "gol_period", "Amount": "gol_amount", "Call": "gol_call"}}}
```

- `Open` and `Won` are views. An open deal counts on the day in `Due`, a won one on the day in `On`.
- `Weight` is a choice with `probabilities`. `Judgment` is what a person says about a deal, in the words of `Sure`, `Likely` and `Apart`. What is `Apart` stays out of every total.
- `Path` leads from a deal to the subject. With `Circle` it leads to a person, and the subject is each team that person is in. Private teams only show to their members.
- A goal is an ordinary record with a period such as `2026-Q4`, `2026-11` or `2026`. One without a subject is for everybody. A quarter without a goal adds up its months, a year its quarters, and everybody together adds up the people. `Call` is what a person expects in their own words.

`{{with forecast "outlook"}}` reads `period`, `by`, `since` and one chosen subject from the address, such as `team=3`. `Total` and each of `Rows` have `Goal`, `Won`, `Sure`, `Likely`, `Rest`, `Expected` (won and sure), `Best`, `Weighted`, `Reached` in percent, `Left` and `Cover`, which says how many times the open deals are what is left. `Gone` is how much of the period has passed. `Late` counts open deals past their day.

`Moved` lists what changed in the last days, from the history: deals that are new, came in from another period, went out, were won or lost, or changed their amount or judgment. `Effect` adds up each kind.

`GET /api/forecasts/outlook` and the tool `forecast` answer the same. `Figures` in a policy gives the right. `"outlook": "person"` keeps a role to its own figures and those of the team that its login has.

### Keep to a budget

`Envelopes` compares an amount that somebody set with what is used:

```json
"Envelopes": {"budget": {"Label": "Budget", "Resource": "budget_lines", "Scope": "active",
  "Amount": "bdl_amount", "From": "bdl_from", "Until": "bdl_until",
  "Stop": "bdl_stop", "Holds": ["purchases", "bills"],
  "By": {"account": "bdl_lac_fk", "department": "bdl_dep_fk"},
  "Sources": [
    {"Name": "spent", "Label": "Spent", "Resource": "posting_lines", "Date": "jln_jrn_fk.jrn_date",
     "Sums": {"amount": "jln_change"}, "By": {"account": "jln_lac_fk", "department": "jln_dep_fk"}},
    {"Name": "requested", "Label": "Requested", "Resource": "purchase_lines", "Scope": "requested",
     "Date": "pul_pur_fk.pur_due", "Sums": {"amount": "pul_ahead"}, "Planned": true,
     "By": {"account": "pul_lac_fk", "department": "pul_pur_fk.pur_dep_fk"}}]}}
```

What is used is added up from the records, so a budget that somebody writes in March is right for January too. A subject that is empty in the budget covers everything, and one in `Trees` covers what is below it as well. `Planned` amounts are shown and never counted.

When `Stop` is yes, a save that brings the use above the amount is refused, for every caller and through every route. `Holds` limits this to some documents. Everything else still counts. What was over already refuses only what makes it worse.

`envelopes "budget"` lists them, and `envelopes "budget" .bdg_id` those of one budget. `GET /api/envelopes/budget` does the same. `affects "budget" "purchases" .pur_id` tells what a document does to each one before anybody approves it: `This`, `Others`, `Left`, `Over`, and `Waits` while the document does not count yet.

### Say what booked amounts belong to

Accounting asks of every amount which part of the business it is for. `Dimensions` answers that for the lines that workflows make, so that not every workflow has to:

```json
"Dimensions": {"posting_lines": {
  "When": [{"Field": "pol_act_fk.act_type", "Op": "eq", "Values": ["Income", "Expense"]}],
  "Fields": {"pol_ctr_fk": {"From": {
    "invoice_lines": "ivl_ctr_fk, ivl_prd_fk.prd_ctr_fk",
    "invoices": "inv_ctr_fk, inv_prj_fk.prj_ctr_fk"}}}}}
```

Each field is an optional link or choice on the line. `From` has, for every kind of record a line can be about, the ways to a value. The first one that leads to something counts. The line of the document goes first, then what the workflow made just before, such as an hour of work, and last the document itself. What the rule of the workflow says stays as it is, also when it comes to nothing.

`When` limits this to some lines, and can look at a linked record. Lines that `Merge` only add up when they belong to the same thing, or all to nothing. What people enter by hand is theirs to fill in.

Put `"outlives": true` on a field that also `fits` a view of what is in use. An old document can then still be delivered, credited or taken back after its part of the business is closed. To take something back where it was booked, and not where its record belongs today, keep the value on what was booked and name it in the rule. An action can set such a field on a part of a `Spreads` plan too.

Moving a part below another one counts at once, for everything it ever had. It is not refused when a budget of the other one is full. The next request is. Use the field as a subject in `Analyses` and `Envelopes` for the result and the budget of each part.

### Commands and keys

Every live page with a `data-commands` button has the command menu. It opens with Command K or Ctrl K and offers the actions of the record at hand, a new record, the pages in the navigation, and records by number or name. The record at hand is the one in the side panel, on the page, or in the row the keys are on. C presses the first link to a form on the page, or the button with `data-press="c"`. On a page with neither, the menu opens with everything that somebody may create.

An action opens the form your page has for it: the element with the id `NAME-ID` behind a `popovertarget` button. When the page has none, the menu asks for the inputs itself. Link to a form with `/orders/9?run=release_order`. A button with `data-run="release_order"` and `data-for="orders/9"` does the same from anywhere, such as a line in the inbox.

Rows with `data-key` inside `data-collection` or `select` answer to J, K and Enter, and X ticks the row. `/` goes to the search field, C follows the link to `/create`, and `?` lists the keys that work on the page. Add your own with `data-hotkey="e"` on a button in the row.

`GET /api/commands` gives the same to other clients. Add `resource` and `id` for the actions of a record, with a reason for each one that does not fit now, or `q` to find records.

Set `Party` in `Presentation` to the link with the customer or supplier of a document, and the menu finds it by their name. *Northwind* then offers the customer, and under it their latest orders, invoices and payments, newest first. With several links, separated by commas, any of them counts. `Page` names another page with the same number for roles that cannot open the record itself, such as the account of a customer that finance sees at `/aging/5`.

```json
"Presentation": {
  "invoices": {"Party": "inv_acc_fk", "Actions": ["post_invoice", "collect_invoice", "void_invoice"]},
  "accounts": {"Page": "aging", "Quick": ["acc_name", "acc_email", "acc_city"]}
}
```

`Actions` orders the buttons of a record: the usual next step first and what ends the work last. Any that you leave out come after these.

### Give every team its own steps

`Stages` lets each group of people name the steps of its work, while the application keeps one set of kinds that every page understands:

```json
"Stages": {"tasks": {"State": "tsk_tst_fk", "Stage": "tsk_stage", "Group": "tsk_tem_fk", "Of": "tst_tem_fk",
  "Name": "tst_name", "Kind": "tst_kind", "Order": "tst_place",
  "Done": "tsk_done", "Finished": ["Done", "Cancelled"], "Opens": "To do",
  "Added": "tsk_added", "Started": "tsk_begun", "Active": ["In progress"], "Ended": "tsk_ended",
  "Outside": {"Flag": "tem_triage", "Kind": "Triage", "Owner": "tsk_usr_owner_fk"},
  "First": [{"Name": "To do", "Kind": "To do"}, {"Name": "Done", "Kind": "Done"}]}}
```

`State` links a record to a step, `Stage` holds the kind of that step, and `Done` is a yes or no. Change any of the three and the others follow. A record that goes to another team gets the step of the same kind there. A new team starts with the steps in `First`. Without `Group` everybody shares the same steps.

`Outside` is for a team that looks at new work first. When its `Flag` is on, a record from somebody who is not a member starts in `Kind`. `Owner` takes the sender's own name out of the record, because sending work is not taking it.

`Added`, `Started` and `Ended` are dates that fill themselves in when a record is made, when it first reaches a step in `Active` and when it is finished. Together they tell how long work takes.

In a page, `states "tasks" $team` lists the steps in order.

### Keep a team private

`Circles` names a group with members. In a private one only the members see the group and its records, whatever their role shows them otherwise. Administrators see everything.

```json
"Circles": {"teams": {"Private": "tem_private", "Members": "team_members", "Of": "tmb_tem_fk", "Who": "tmb_usr_fk",
  "Active": "tmb_active", "Creator": true, "Records": {"tasks": "tsk_tem_fk", "cycles": "cyc_tem_fk"}}}
```

`"Shown": {"work_shifts": "published"}` shows the members only the records in that view, so that a draft stays with whoever plans. `Creator` makes whoever opens a team its first member. With `Active`, a yes or no on the membership, somebody who left stays in the list and sees nothing more. In `Policies`, `"Inside": ["tasks"]` gives a role the records of the teams it belongs to, next to its own. Somebody in such a role who is not a member can send work to a team that looks at new work first, but cannot let it into the plan.

An action that only members may do gets a gate:

```json
"Gates": {"end_cycle": {"Inside": true, "Explanation": "Only members of the team can end its cycle."}}
```

A gate with a `Person` keeps an action for one user, such as whoever holds an interview: `{"finish_interview": {"Person": "itv_usr_fk", "Explanation": "Only the interviewer writes this down."}}`.

Put these in `Everyone` to let every role work in its own teams.

To let people follow what they asked for, add a link to a user with `"default": "$me"` and `"Near": {"tasks": {"Field": "tsk_usr_asked_fk", "Reach": "self"}}` to the role. They keep reading the record when somebody else takes it.

### Choose several records in one field

A text field with `"many": "labels"` holds any number of records of one list, such as the labels of a task. `"fits"` limits the choice to a view. Send the numbers as `"3,7"`, or change them without knowing the rest with `{"add": [3], "remove": [7]}`. A filter with `eq` finds the records that have one of them. `chosen "tasks" "tsk_labels" .tsk_labels` gives a page the records themselves, each with `id`, `name` and `row`.

### Make one record of two

A customer who was added twice becomes one again with `Merges`:

```json
"Merges": {"accounts": {"Alike": [["acc_name"], ["acc_email"], ["acc_taxid"]],
  "Typos": ["acc_name"], "Same": ["acc_currency"], "Along": {"loyalty_cards": ["lyc_status"]}}}
```

`Alike` lists what gives two of them away. The fields of one set have to agree together. `Typos` allows one wrong letter in a text. `Same` keeps two records apart that differ there. `Along` is for what a record can have only one of, by a unique link. When both have one, those become one too, unless they differ in the fields it names. `"Merge": ["accounts"]` in a policy gives a role the right, and it needs `Edit` as well.

The record that stays gets every link, message, file and follower of the other one, and fills its own empty fields from it. Totals are worked out again. The other record is gone, its history stays readable, and its old address leads to the one that stays. Show both first.

In a page, `duplicates "accounts"` lists the pairs, `twins "accounts" .acc_id` those of one record, and `merging "accounts" 7 12` compares two field by field and counts what moves. Send `keep`, `other`, `keep_version`, `other_version` and `take.acc_city=other` for each field to take from the other one to `POST /api/merges/accounts`. `apart=yes` notes that they are different, and the pair does not come back. Put `data-next="/accounts/7"` on the form, because the page it is on is about a record that is gone afterwards.

A merge can be taken back for 90 days, or for as many as `Undo` says. Whoever may merge may do this:

- **What returns:** the other record, with its number, its own values and everything that pointed at it. A record that somebody gave to another one since then, or deleted, stays as it is.
- **What changes back:** the fields that the one that stayed took over. A value that somebody changed since then stays.
- **What is new since then:** a record goes back when it is about something that goes back, such as an order that follows from an old quotation. It stays when it is about something that stays. When nothing tells, it stays unless you choose it. An older record that got the customer since then counts as new.
- **When it is refused:** something new belongs to both, such as one payment for invoices of both, or a credit of one that was used on an invoice of the other. The message names it. The merge stays as long as that is so, and for what cannot be undone that is for good. An older record, or one of its lines, that somebody tied to one of the other since then counts too. A link from before the merge does not. Of several merges, the last one goes first. Lists that several companies share keep their merges.
- **What went `Along`:** when both had one, such as a loyalty card, those became one. Nobody can tell what is left of whom, so the two stay together. `lasting` in the answer of `merging` names it beforehand, so say it before somebody merges. When only one of them had a card, it goes back with its owner.
- **What was booked:** `Booked` names lists that nobody can move to somebody else any more, with a view that is empty for all: `"Booked": {"invoices": "issued", "payments": ""}`. When one of them is from after the merge, the two stay together, whoever it is for. The refusal names it. So take a wrong merge back before you send invoices or book payments. Drafts are free.
- **What was copied:** while the two are one, a new document copies taxes, terms and prices of either. So the taxes, terms and price list of an open one have to be those of the customer it belongs to, also when somebody chose others on purpose. Otherwise the undo is refused until they are. An address becomes that of the one it belongs to. A record without amounts, such as an issue, keeps what it copied, such as its service level.
- **What may be about both:** `Loose` names lists that never hold a merge, such as reminders that were sent: `"Loose": {"reminders": "", "credit_uses": "undone"}`. The view says for which records that holds, and is empty for all. What is about both stays with the one that stayed.
- **Merges in several lists:** they can be taken back in any order. A contact who was merged and came back belongs to the customer they had, also when the customers were merged in between.

What this needs is kept with the history, and protected fields in it are encrypted. It goes when the days are over and somebody merges in that list again, or when personal data in it has to go.

In a page, `undoable "accounts" 0` lists the merges that can be taken back, or those into one record when you give its number. `unmerging "accounts" 12` shows what would happen, with a `problem` when it cannot. The same comes from `GET /api/merges/accounts?recent=1` and `?undo=12`. Send `undo`, `keep_version` and `along`, such as `["orders/31"]`, to `POST /api/merges/accounts`.

### Warn of a duplicate while somebody writes it down

A form can tell that there is a customer like the one somebody is adding, before they save. A list with `Merges` needs nothing more. Another list names what gives two away under `Lookalikes`, in the same words:

```json
"Lookalikes": {"suppliers": {"Alike": [["sup_name"], ["sup_email"]], "Typos": ["sup_name"]}}
```

`alikeBy "suppliers" .id` gives the fields that the form has to send, and is empty for whoever does not write such records. Put an element in the form with a template for one record:

```html
{{with alikeBy "suppliers" 0}}<div data-alike="suppliers" data-by="{{.}}" role="status" hidden>Is it one of these?
  <div data-alike-list></div>
  <template><p><a data-there target="_blank"><span data-title></span></a> <span data-number></span>, alike in <span data-why></span>
    <a data-merge target="_blank">Make one of both</a></p></template></div>{{end}}
```

For a record that exists, add `data-id="7"`. Then `data-merge` leads to the page where two become one, for whoever may merge, and a pair that somebody called different stays away. A new record can still be saved, and `twins` shows the pair on its page afterwards.

A person hears only of records they see, by fields they see. Case, punctuation and legal forms such as Ltd do not count. Of a list that is too long to keep at hand, the newest 300 with all words of the text are compared, or with its longest word when none has them all. A typing error in a name of one word is not found there, and neither is a field that is encrypted. Programs ask `POST /api/alike/suppliers` with `{"values": {"sup_name": "Cedar"}}`, and get at most five.

### Move a record to another parent

A contact who changes to another customer can take open deals along with `Moves`:

```json
"Moves": {"contacts": {"Link": "con_acc_fk", "Along": {"opportunities": "open", "issues": "active"}}}
```

`Link` is the link to the parent. `Along` names the lists of which records can go along, each with the view they have to be in. Such a record links to the contact and to the same customer, and people choose which ones go. What stays keeps both links, because they say who it was at the time. A new record cannot tie a contact to another customer, and neither can a change of either link.

An edit that changes the customer by the way is refused while work in one of these views still runs. In a page, `mayMove "contacts"` tells whether the caller can move them, and `moving "contacts" 7 3` shows what would go along, with a `reason` for each record that cannot, and counts what the caller may not change. The same answer comes from `GET /api/moves/contacts?id=7&to=3`. Send `id`, `to`, `version` and `along`, such as `["opportunities/12"]`, to `POST /api/moves/contacts`. Everything moves in one transaction or nothing does.

### Run promotions

`Promotions` gives lines a discount by themselves, such as three for two:

```json
"Promotions": {"Resource": "promotions", "Active": "prm_active", "From": "prm_from", "Until": "prm_until",
  "Buy": "prm_buy", "Get": "prm_get", "Percent": "prm_percent", "Amount": "prm_amount", "Lines": {
    "order_lines": {"Link": "orl_prm_fk", "Offer": "orl_deal", "Percent": "orl_discount",
      "Price": "orl_price", "Quantity": "orl_quantity", "Size": "orl_size", "Day": "orl_day", "Worth": "orl_worth",
      "Covers": {"prm_prd_fk": "orl_prd_fk", "prm_pgr_fk": "orl_pgr_fk"},
      "Gets": {"prm_prd_get_fk": "orl_prd_fk"}, "For": {"prm_cgr_fk": "ord_cus_fk.cus_cgr_fk"},
      "Where": "prm_sales", "Instead": {"ord_con_ordered_fk": "prm_portal"}}}}
```

A promotion is a record that people write. Somebody buys `Buy` units and gets `Get` more for `Percent` less. With `Get` at 0 the discount is on everything it covers, from `Buy` units and an amount of `Amount`. `Covers` compares fields of the promotion with fields of the line, and an empty one covers everything. `Gets` does the same for another product that becomes cheaper. `For` compares with the document, also through one link, such as the group of a customer. `Where` names a yes or no that says whether it counts in these lines, and `Instead` another one for documents where a field is set.

- **Which one counts:** the promotion that saves the customer most goes first, the cheapest units are the ones for less, and no unit counts twice. Each line has the better of its promotion and the discount of a price list.
- **What people enter:** a discount somebody types stays, also 0. `Offer` keeps what promotions would give, and `Link` names the promotion only when the line uses it.
- **When it is worked out:** on the day of the document, when a person changes the lines, the customer or the date. A quotation keeps its discount after the promotion ends, and what an action creates copies `Offer`, `Link` and the discount.

A promotion can take a fixed amount off, or need a code:

```json
"Promotions": {"Off": "prm_off", "Extra": "prm_extra", "Coded": "prm_coded",
  "Coupons": {"Resource": "coupons", "Code": "cpn_code", "Promotion": "cpn_prm_fk", "Active": "cpn_active",
    "From": "cpn_from", "Until": "cpn_until", "Most": "cpn_most", "Each": "cpn_each", "Customer": "cpn_acc_only_fk"},
  "Lines": {"order_lines": {"Coupon": "ord_cpn_fk", "Party": "ord_cus_fk", "Counts": "counted"}}}
```

- **An amount off:** `Off` is in the currency of the books. It is shared by what the lines cost, to the cent, and comes on top of other discounts. The lines keep it as a percentage, so invoices for parts of one line are each rounded, and together can differ from the order by a cent for each. A line whose discount somebody typed takes no part in it. `Extra` is a yes or no that puts a percentage on top too.
- **A code:** a promotion with `Coded` on yes counts only for a document that links to one of its codes in `Coupon`. Codes are kept in capital letters without spaces, however somebody types them.
- **Limits:** `Most` is for all documents together and `Each` for those of one customer in `Party`. Only documents in the view `Counts` use up a code. Orders that come in at the same moment cannot pass the limit together.
- **When it is checked:** when somebody enters the code, changes the customer, or brings a document back into `Counts`. Later the document keeps its discount, also after the code has ended or somebody switched it or its promotion off. A document that an action creates is not checked, so an accepted quotation keeps what it promised, even when the code is used up.

Lines without `Coupon`, such as those of a till, leave out promotions with a code, an amount off or `Extra`. In the portal, `"Codes": true` in `Shop` asks for a code before sending. The customer sees the new price first, and a code that makes nothing cheaper is refused. A code for another customer is answered like one that does not exist. In a page, `couponWorks "orders" .ord_id` tells whether the code lowers the price now.

`Offer` and `Link` are derived, optional fields. In the portal, `Offers` of `Shop` names a text of the promotion that customers read next to the products it covers. The list shows the price of one unit of each product, so nothing in it is cheaper because of its neighbors.

### Relate records to each other

`Relations` ties two records of one kind, such as a task that blocks another:

```json
"Relations": {"tasks": {"List": "task_ties", "From": "tre_tsk_from_fk", "To": "tre_tsk_to_fk", "Kind": "tre_kind",
  "Blocked": "tsk_blocked", "Done": "tsk_done", "Kinds": [
    {"Name": "Blocks", "Inverse": "Blocked by", "Straight": true, "Holds": true},
    {"Name": "Duplicate of", "Inverse": "Duplicated by", "Straight": true, "Stage": "Cancelled"},
    {"Name": "Related to"}]}}
```

Both sides show the tie, each in its own words. `Straight` kinds never go around in a circle. `Holds` keeps `Blocked` on yes until what comes first is done. `Stage` closes the first record, such as a duplicate.

Send `id`, `kind` and `other` to `POST /api/relations/tasks`. `other` can be a number such as *TSK-12*. `"remove": true` takes the tie away, and a form sends `remove=yes`. In a page, `relations "tasks" .tsk_id` lists the ties per kind and `relationWords "tasks"` the words to choose from.

`{{template "reference" (relatable "tasks" .tsk_id)}}` is the field for the other record, next to a choice named `kind`. People type a part of its title, words in any order, or its number. It offers only what they may see, open records first, and leaves out what is related like that already. Without scripts it takes a number.

### Put records below each other

`"Trees": {"tasks": {"Parent": "tsk_tsk_above_fk", "Upward": "tem_up", "Downward": "tem_down", "Same": ["tsk_tem_fk"]}}` makes a tree of one list, up to twelve levels deep. Nothing can end up below itself. `Upward` and `Downward` name a yes or no on the team: the last record below closes the one above it, or the one above closes what is below. `Same` lists the fields that a new record takes over.

A total can run down the tree: `"formula": "sum(prj_left) + sum(ini_left, counted)"` on `ini_left` adds up the projects of an initiative and the totals of the initiatives below it. Every level above a change follows.

`joined` puts lists of rows after each other, such as the open tasks and those of last week. It also takes a single row. `branches "tasks" .tsk_id "tsk_id"` gives what is below a record, each with `deep`, `id` and `row`, and `ancestors "tasks" .tsk_id` what is above it. The name of a view after the order of `branches`, such as `"counted"`, leaves out the other records with all that is below them.

### Work in periods that repeat

`Rounds` makes a period for every team ahead of time, such as cycles of two weeks:

```json
"Rounds": {"cycles": {"Group": "cyc_tem_fk", "Number": "cyc_number", "Name": "cyc_name", "From": "cyc_from", "Until": "cyc_until",
  "Closed": "cyc_closed", "Weeks": "tem_weeks", "Day": "tem_day", "Ahead": "tem_ahead",
  "Work": "tasks", "Link": "tsk_cyc_fk", "Stay": ["Triage", "Backlog"], "Points": "tsk_points",
  "Totals": {"Count": "cyc_count", "Done": "cyc_done", "Moved": "cyc_moved"}}}
```

The team sets how many weeks a period takes, the day it starts and how many wait. An action or a schedule sets `Closed` when it is over. What is open then moves to the next period, except the kinds in `Stay`, and the numbers in `Totals` keep what was achieved.

`roundNow "cycles" $team` is the period of today. `round "cycles" .cyc_id` gives its `state`, `left`, `count`, `done`, `points` and `donePoints`, and `days` for a chart: what was done by the end of each day, and whether it is a day of rest.

### Change records with one letter

`"Keys": {"s": "tsk_tst_fk", "a": "tsk_usr_owner_fk"}` in `Presentation` lets people press S on a row and choose a step. With ticked rows it changes all of them. The message that follows offers to undo it, which gives every record back what it had. Every field needs a place in `Inline`, and J, K, X, E and C are taken. `"Usual": {"tsk_points": [1, 2, 3, 5, 8]}` offers numbers to choose from.

Put `data-keys="{{keys "tasks"}}"` on the list, or on a record together with `data-for="tasks/12"`. A button with `data-key-for="tsk_tst_fk"` opens the same choices for people without a keyboard.

A group or lane with `data-put="tsk_tst_fk=4"` accepts rows that have `draggable="true"` and `data-key`. `data-put-label` says where they went. `puts "tasks" .` gives the value for a group of a list.

### Choose or add a record

`{{template "reference" ...}}` gives one field to search and choose from. It matches any part of a name, also without accents, and works with the arrows and Enter. Up to seven records without a small form stay a plain list. The form keeps a native control with the value, so scripts, drafts and a reset go on working.

`Quick` in `Presentation` names the few fields that are enough to add a record. People who may add one then see *Add "Oost"* in the list. A small dialog asks for those fields, saves the record and chooses it, and what they had typed on the form stays. The title of the record has to be among the fields, and so does every field without a default. Records with lines need their own page.

### Work on the lines of a document from a list

A line belongs to its document, so the form of the document saves all of them together. Name `Inline` or `Quick` in `Presentation` of the lines, and one line can also change by itself:

```json
"order_lines": {"Title": "sol_name", "Inline": ["sol_quantity", "sol_price"], "Quick": ["sol_prd_fk", "sol_quantity"]}
```

Whoever may change the document may change its lines, in the states in which the document takes changes. The whole document is calculated, checked and saved each time. The other lines stay as they are at that moment, so two people can work on two lines of one order. `POST /actions/order_lines/12` or `PATCH /api/order_lines/12` changes a line with its version, `POST /actions/order_lines` adds one at the end, with the link to its document, and `_action=remove` takes one out.

`folds "lines" .sor_id` tells whether a row is open and gives the address that opens or closes it. The address keeps which rows are open, so it works without a script, and somebody else sees the same when you send it.

```html
{{$fold := folds "lines" $id}}
<a data-folds="{{$id}}" data-hotkey="l" href="{{$fold.url}}" aria-expanded="{{$fold.open}}" aria-label="Lines">▾</a>
```

Below an open row, `lines` and `edits` give the lines and what can change in them. `adds "order_lines" $id` is the name of the link when this person can add a line to this document, and empty otherwise.

```html
<section data-lines-of="order_lines/{{$id}}"><table>
  <thead><tr><th data-name="sol_name">Line</th><th data-name="sol_quantity">Quantity</th><th></th></tr></thead>
  {{range lines "order_lines" $id}}<tr data-for="order_lines/{{sol_id}}" data-edits="{{edits "order_lines" .sol_id}}">
    <td>{{sol_name}}</td><td>{{plain .sol_quantity}}</td>
    <td><button data-drop-row="order_lines/{{sol_id}}" data-version="sol_version" value="{{sol_version}}" aria-label="Remove">×</button></td></tr>{{end}}
</table>
{{with adds "order_lines" $id}}<button data-add-row="order_lines" data-link="{{.}}" data-value="{{$id}}">Add a line</button>{{end}}</section>
```

Removing asks for a second click. A changed value can be undone, as in every list.

### Leave no edit behind

A page at `/create` starts in the first empty field of its form, as a form in a panel does.

A page can hold a form with changes and a button for an action on the same record. The action saves the changes first and then runs on what was saved. The form of the action says so beforehand. When the changes are not valid, nothing is saved and the field gets the focus. When the changes are saved and the action is refused, the page says both. Leaving the page with changes asks first. This works for forms with `data-record`, `data-week` or `data-create="no"`.

An error names the field by its label and says what is wrong with the value: *Quantity on line 2 must be at least 1.* The API answers with the name of the field instead. An action that does not fit the record names the first condition it fails, such as *Not possible while status is Sent.* `Refusal` on the action replaces that sentence.

### Import CSV files

`Imports` lets people add records from a file. They see what happens to every row before anything is saved.

```json
"Imports": {"bank_lines": {
  "Label": "Import a bank statement", "Fixed": ["bkl_bnk_fk"],
  "Fields": ["bkl_date", "bkl_text", "bkl_reference", "bkl_amount"], "Split": ["bkl_amount"],
  "Key": ["bkl_bnk_fk", "bkl_date", "bkl_amount", "bkl_text"], "Repeat": true, "Batch": "bkl_batch",
  "Names": {"bkl_date": ["Posting date"], "bkl_amount-": ["Debit"], "bkl_amount+": ["Credit"]}
}}
```

- `Fixed` values are chosen once for the whole file.
- `Key` tells whether a row is there already. Such rows are left out, so files may overlap. With `Repeat`, equal rows can occur more than once, such as two card payments on one day, and a file adds only as many as are missing.
- A link is found by the number or the title of the record. `By` adds a field of that record, such as `{"use_met_fk": "met_code"}` for the code of a meter. A code that two records share finds neither.
- `Split` amounts can come as one column, or as money in and money out.
- `Names` lists more headers a field is known by, next to its own name and label.
- `Batch` is a text field that names the import. It makes undo possible until someone uses one of the rows.

The server finds the header, the separator, the decimal sign and the order of day and month, and says when the file leaves the last two open. Links match by number or by title. A row with a problem is left out and named with its line in the file. The others are saved together, with the same checks as any new record. A file holds at most 5000 rows and 4 MB.

`POST /import/bank_lines/preview` takes `name`, `text` and optionally `columns`, `fixed`, `order` (`dmy` or `mdy`) and `decimal`. `POST /import/bank_lines` saves, and `POST /import/bank_lines/undo` takes back a `batch`. A caller needs the right to create the record. Fields that are private for the caller are not part of its import.

In a page, `importable "bank_lines"` returns the settings and the earlier imports, or nothing when the caller may not import. Mark the form with `data-import="bank_lines"` and the file input with `data-import-file`. `import.js` fills `data-import-preview` and `data-import-problem`, and remembers the columns that were chosen for a file with the same header.

### Amounts below zero

Money fields refuse amounts below zero. Set `"signed": true` on a field that needs them, such as a line of a bank statement.

### Report by age

`Ages` in a report collection sorts the sum by the days since a date. `Days` holds the last day of each step, and what is older goes in one more. `First` names the first step.

```json
"receivable": {"Resource": "invoices", "Scope": "open", "Sum": "inv_balance", "Groups": ["inv_acc_fk"],
  "Ages": {"Date": "inv_due", "Days": [0, 30, 60, 90], "First": "Not due"}}
```

The collection and each of its groups then have `Ages`, a list with `Label`, `Total`, `Count`, `Share` and a `Link` to the records behind it. A record without the date counts in the first step. In a template, `daysSince .inv_due` counts the days to today, and a second date counts to that day instead.

### Keep a running account

`Statements` describes what raises and lowers the balance of one party. Nothing is stored twice, so the account always agrees with the documents.

```json
"Statements": {"receivable": {"Description": "Invoices and payments of one customer.", "Party": "accounts", "Entries": [
  {"Resource": "invoices", "Scope": "issued", "Party": ["inv_acc_fk"], "Date": "inv_issued", "Amount": "inv_amount"},
  {"Resource": "payments", "Party": ["pay_acc_fk", "pay_inv_fk.inv_acc_fk"], "Date": "pay_date", "Amount": "pay_amount", "Less": true, "Label": "Payment"}
]}}
```

`Party` lists the links that lead to the party, also through another document. `Less` takes the amount off. All amounts need the same unit, or name the field with the currency of the party as `Currency`. Read an account with `GET /api/statements/receivable/7?period=2026-11`, with the MCP tool `statement`, or with `statement "receivable" 7 "2026-11"` in a template. The answer has the opening balance, each document with the balance after it, and the closing balance. It takes the periods above. A caller who cannot read one of the resources gets no statement, and `canState "receivable"` tells a template in advance.

A long account can show its newest documents first of all: `statement "receivable" 7 "2026" 200`, or `newest=200` in the API. `rows` then has the last 200, and `earlier` has the `count` and the `balance` of the ones before. `count` is the number of all documents in the period.

An entry can also be a line, such as a journal line of a ledger account. Its row then names the document of the line, and `Note` adds a text of the line, such as a memo.

### Print documents

`Prints` in app.json gives a record a page on paper. The component gets the record, and also `.route`, `.id` and `.number`.

```json
"Prints": {"invoices": {"Component": "print-document", "Paper": "Letter", "Name": "inv_acc_fk"}}
```

`Name` is the field that joins the number in the title, which the browser suggests as the file name: `INV-7 Northwind`.

| Address | Result |
| --- | --- |
| `/print/invoices/7` | One document |
| `/print/invoices?scope=open` | Every record of that list, up to 100, each on a new page. It takes the same address as the list. |
| `/print/invoices/7?pdf=1` | The document as a PDF. Add `&view=1` to show it in the browser. |
| `?paper=A4` | Another paper size. `Paper` sets the default: `A4`, `Letter`, or `80mm` and `58mm` for a receipt printer. A receipt is one page, as long as its text. |

The reader prints it from the browser, or downloads the PDF that the server makes. The framework sets the page size, repeats table headings on the next page and keeps rows whole. A single document gets page numbers. Put the look of the document itself in `public/print.css`. A role can print exactly what it can read. `printable "invoices"` tells a template whether to offer the button.

**PDFs without a browser.** The server makes the PDF from the same component, so there is one document to maintain. It knows headings, paragraphs, tables with `class="num"` for numbers, and lists of terms. It does not read your stylesheet, so a few attributes describe the layout:

| Attribute | Effect |
| --- | --- |
| `data-columns="3 2"` | The children stand side by side with these widths |
| `data-align="right"` | Right-aligned text |
| `data-rule` | A line below |
| `data-tint` | A shaded box |
| `data-sums` and `data-total` | A list of totals on the right, and the line that stands out |
| `data-mark` | A large word across the page, such as Draft |
| `data-sign="1 1 1"` | Lines to sign on |
| `data-paper="no"` | Left out of the PDF |

The PDF uses Helvetica and has the letters of Western European languages. It refuses a text with other letters instead of leaving gaps. Print those from the browser. A sheet in a language with such letters comes in the language of `Defaults`.

**Designs of an administrator.** With `OwnFields`, an administrator arranges each kind of document without touching the component. The component says what can move, go away or have other words:

| Attribute | Effect |
| --- | --- |
| `data-piece="terms"` | A piece with this name. A `th` stands for its whole column, and a `dt` takes its `dd` along. A piece only moves among the pieces beside it, and what has no mark keeps its place. |
| `data-title="Terms"` | What the administrator calls it, when a `th`, a `dt` or the `h2` or `h3` that it starts with does not say so itself. Those can also get other words. |
| `data-kept` | The document is not complete without it, so nobody can hide it. With `data-kept="logo"` it only goes away when there is a logo. On the `h1`, no other title takes its place, such as on a corrected payslip. |
| `data-letterhead` | On the `header`, with two elements in it that can change places |
| `data-company` | The element in which the logo comes first |

`designOf "invoices"` gives an administrator the pieces in their order as `.groups`, the `.title`, the `.look` and the newest record as `.sample`. `designOf "all"` is the look of every document that does not say something else. A form marked `data-design` arranges them, with a list marked `data-design-list` for each group and `data-design-item` for each piece, and draws the unsaved design in the element marked `data-design-preview`. It sends `op` save or reset, `resource` and `design` to `/api/print-designs`:

```json
{"op": "save", "resource": "invoices", "design": {"title": "Tax invoice", "order": ["lines", "text1", "terms"], "hidden": ["discount"],
  "names": {"quantity": "Hours"}, "texts": {"text1": "Please pay by {Payment due}."}, "ink": "#1d4e89", "size": "large", "foot": "Chamber of commerce 123"}}
```

`order` and `hidden` name pieces, and `names` their other words. `texts` are paragraphs of the administrator, in which a field between braces is filled in. A role for which that field is closed prints nothing there. Give each piece a name of its own: two with one name move and go away together. `ink` is the color of the title and the lines, `size` is small, usual or large, `sides` is narrow, usual or wide, `head` is turned for the company on the right, `paper` is A4 or Letter, and `foot` stands at the bottom of each page, in the language of the document. The PDF and the page in the browser both follow the design. Designs belong to what an administrator made, so earlier versions of them come back with `/api/own-versions`, and the texts can be translated with the other own words.

`"Letterhead": "company"` names the single record whose logo stands on the documents. It needs `Files`. Whoever may change that record sends a picture to `/api/print-logo` as `file`, or `do` with `remove`. The server keeps only its dots, at most 900 by 400, and every company has its own.

A print can belong to another page. With `"Page": "aging"`, a role that opens `/aging` can print a customer statement at `/print/accounts/7`, even without a page for accounts. The component can read `period` from the address.

A paper about a stretch of time, such as a statement, says so with `"Period": "month"`, `"quarter"` or `"year"`. The component then always finds a period in `query "period"`: the chosen one, or the current one of that kind. The page above the paper offers the recent months, quarters and years, and the file name ends with the period. An email about the record takes `period` too, from the address of the page and from the form that sends it. Its text can use `{period}`, and `compose` and `letters` give the period back as `.period`.

Some template functions help. `fullDate` always shows the year, and `stamp` adds the time. `monthName` writes the month of a date in the language of the reader, such as December 2026. `subtotals $rows "sil_rate" "sil_net" "sil_tax"` adds up rows per value, such as the tax per rate. `single` reads a one-record resource.

**One record for the whole app.** List a resource in `Singles` when there can only be one, such as the company at the top of an invoice. A second one is refused, and `single "company"` returns the record or nothing.

A PDF can hold the letters of technical texts, such as Ω, μ, Δ, ≤ and ≥. Other letters outside the Western European set stop the PDF with an error that names the letter. In a page, `{{if printable "orders"}}` tells whether the caller can print such a record.

### People who sign in with a password

An application that names `Accounts` in `app.json` keeps its own sign-ins. Without it, only the settings of the server below decide who may come in. Both work next to each other.

```json
"Accounts": {
  "Style": "signin.css",
  "Roles": {
    "admin": {"Label": "Administrator", "Note": "Sees and changes everything, and decides who may sign in."},
    "rep": {"Label": "Account manager", "Note": "Own customers, deals and tasks."}
  }
}
```

`Style` is a stylesheet in the `public` directory for the pages where people sign in, and everybody can read it. Set `--ac-brand` and the other colors at the top of [accounts.css](../framework/accounts.css), and give `.ac-brand i` your mark. `Roles` puts each role into words for whoever has to choose one.

**The first administrator.** A local try stays open to everybody on that computer. Open `/app/access`, invite yourself as administrator and choose a password with the link. From then on everybody has to sign in. On a server, never start open: set `BINNENKERN_ACCOUNTS=on` and make the first link there. The same command helps somebody who cannot get in any more.

```bash
go run ./cmd/binnenkern -app apps/fieldwork -invite ann@example.com
```

Somebody new gets the role `admin` and the first user, unless `-invite-role` and `-invite-person` say otherwise.

**The People page** at `/app/access` is for administrators. They invite people, choose and change roles, stop somebody and let them back in, sign somebody out everywhere and read what happened. Its list of roles comes from the policies, so it always says what a role may really do. Nobody can stop or demote themselves, and the last administrator stays. Everybody has `/app/my_access` with their password, their passkeys and the browsers they are signed in on.

**Links.** An invitation works once, for three days. The page shows the link once, so an administrator can hand it over. With a mail server and `BINNENKERN_ADDRESS`, such as `https://crm.example.com`, it also goes out by email, and people can ask for a new password themselves.

**Keys.** A program signs in with `Authorization: Bearer bkk_…`. An administrator makes the key on the People page, with a role, a person whose records count as its own and an end of at most a year. It is shown once. A key is never an administrator.

**Passkeys.** Everybody can add up to twenty of them under `/app/my_access`, with their password. A phone, a computer, a password manager or a security key keeps the passkey, and this server only has its public half. There are three ways to use one:

- **Alone.** The sign-in page offers it as soon as anybody here has a passkey. The device has to check the person, with a finger, a face or a PIN.
- **After the password.** Whoever has a passkey needs it from then on, unless they say that their password is enough.
- **Because the role asks for it.** An administrator decides that on the tab with roles. Nobody of that role goes on without a passkey, whatever they chose themselves. Who has none adds one after the next right password. That first one protects as well as the password does, so ask people to add it soon.

An administrator can remove the passkeys of somebody who lost the device. For their own passkeys everybody needs the password, and a link for a new password does not go around the passkey. If the last administrator loses theirs, `-invite` on the server removes the passkeys and makes a new link.

Passkeys belong to a name. They work at `BINNENKERN_ADDRESS`, or at `localhost` on your own computer, and not at `127.0.0.1` or another address with numbers. If the application moves to another name, everybody adds a new one, so make the first link on the server again. With an identity provider, that provider asks for them.

The checks follow [Web Authentication](https://www.w3.org/TR/webauthn-3/). They are in `framework/accounts_passkeys.go` and use only the standard library of Go. The server does not ask who made a device, so it needs no certificates of makers and no parser for their formats. If you may only accept certain devices, use an identity provider.

What holds for every sign-in:

| Rule | Value |
| --- | --- |
| Password | 15 to 200 characters, no rules about signs, refused when it is well known, repeats itself or is only a name |
| Kept as | Argon2id with 19 MiB and two rounds. Sessions, links and keys only as a hash |
| Session | Ends after 12 hours without use, after 30 days, with a new password, and at once when somebody is stopped or gets another role |
| Wrong attempts | Five per login and address, then a wait that grows to 15 minutes. Ten per login from strange addresses and 40 per address in 15 minutes |
| After 100 in a row | The password no longer works until there is a new link. Strangers cannot lock out a person at an address they signed in from before |
| Passkeys | ES256, EdDSA or RS256. Each question works once, for ten minutes, and only at this site. A device that counts backwards is refused, because it may be a copy |
| Unknown logins | Get the same answers after the same work |
| Log | Sign-ins, wrong passwords, refused passkeys and changes, for 13 months. In PostgreSQL the database refuses to change it. A file keeps the last 5,000 lines |

Everything lives apart from the records, in tables that start with `access_` or in `access.json` next to the state file (`portal_` and `portal.json` for customers), so no list, export, history or report holds any of it. A backup of the database does.

**Behind a proxy.** The server only listens to its own computer. The proxy has to end HTTPS and to add the address of the browser at the end of `X-Forwarded-For`. Without that, all visitors share one limit for wrong attempts. Cookies are sent over HTTPS only when `BINNENKERN_ADDRESS` starts with `https://`, or the proxy sets `X-Forwarded-Proto`.

**When a gateway in front of the server checks who somebody is**, see [host and identity configuration](#host-and-identity-configuration). The page then says who has which role, and nobody has a password here. Fill in what the gateway calls the person.

### Sign in through the company

A company that has an identity provider can use it here. An administrator opens *Company sign-in* on the People page. No setting of the server is needed, except its `BINNENKERN_ADDRESS`, or the `Address` of a tenant in a fleet.

With **OpenID Connect**, the usual choice:

1. Make an application for a website at the provider. Give it the address to return to that the page shows. It ends in `/app/login/provider`.
2. Enter a name for the button, the address of the provider, the client ID and the client secret. The framework asks the provider about itself before it keeps anything.
3. Try it with your own account. Then you can close the passwords.

With **SAML 2.0**, for a provider that asks for metadata:

1. Make an application there with the one address that the page shows. It ends in `/app/login/saml`. It is the address for the answers (ACS), the name of this application (entity ID, audience) and the place of its metadata.
2. Let the provider sign its answers with SHA-256, without encryption. It sends the email address as the NameID, or as an attribute named `email`.
3. Enter the address of the metadata of the provider. New certificates are then found there within a day, and older ones stop. You can also paste the metadata.

The provider says who somebody is, and the People page still says who may come in. Invite people as before, with the email address they have at the provider. At the first sign-in the address decides, and after that the number that the provider gave the person, so somebody who later gets an old address does not get the old account. Use *Take in again* when a colleague got a new account there. Nobody comes in who was not invited.

With **passwords closed**, everybody comes in through the provider and has to do so again after 24 hours, so whoever loses the account there is out within a day. Stop somebody on the People page to end it at once. Administrators keep their password for when the provider does not work, so give those a passkey too. A role that has to use a passkey is still asked for it.

| | |
| --- | --- |
| OpenID Connect | With a code, PKCE, `state` and `nonce`. Tokens signed with RS256 or ES256 |
| SAML 2.0 | Only answers to a question of this server, once, and in the browser that asked. The answer or the claim in it is signed with RSA or ECDSA and at least SHA-256, for this application and this address |
| Email address | With OpenID Connect the provider has to say that it is confirmed. An administrator can accept a provider that says nothing about it, which is only safe when nobody can choose their own address there |
| Client secret | Encrypted with a key in the folder with files, and never shown again. Keep that folder with your backup |
| Provider in your own network | Refused, until the operator names it in `BINNENKERN_INSIDE_SERVICES` |
| Changes | Need the password of the administrator, and are in the log |

With SAML nothing says whether an email address was confirmed, so only connect a provider where nobody can choose their own. Whoever starts at the page of the provider is sent back to it once, because an answer that nobody asked for does not count. Signing out here does not sign out there, and encrypted answers and signed questions are not supported. The checks are in `framework/signedxml.go` and `framework/accounts_saml.go`, and use only the standard library of Go.

### Let the directory of a company keep the people

The directory of a company knows who works there. It can add people here, change their name and address, and stop them on the day they leave, with SCIM 2.0. An administrator opens *Directory* on the People page, chooses the role of somebody new, and gets an address and a key to enter in the directory. The address ends in `/app/scim/v2`. The key is shown once, and opens nothing else.

| The directory | What happens here |
| --- | --- |
| adds somebody | They get a sign-in with the first role, and come in through the company. Without company sign-in, make them a link for a password |
| changes a name or an address | The same person goes on. Another address ends their sessions and older links |
| sets `active` to false | They are out at once. With true they are back, with the same role |
| removes somebody | They are out at once, and lose their password and passkeys. What they did stays |
| sends a group | Nothing, until an administrator gives the group a role. Of several groups the first one counts, in the order that the page shows |

Its key decides which address belongs to whom, so keep it as safe as the directory itself. After it changed an address, nobody gets a link for a password by email until the person came in with the new one.

The directory cannot do everything. It never makes an administrator, never changes the role or the address of one, and cannot stop the last one. Whoever an administrator stopped stays out, whatever the directory says. An address that belonged to somebody who left is only given back to the same person, by their `externalId`.

`Users` and `Groups` can be read, added, changed with `PUT` and `PATCH`, and removed. A filter compares one attribute with `eq`. There is no `Bulk`, no sorting and no `ETag`, and passwords are never taken from a directory. When a person needs more than a name in your application, a directory cannot add anybody. Everything it does is in the log.

### Let companies sign up

Somebody enters an email address, opens the link in the email, names the company and gets a workspace with a database of its own. It is off until the operator turns it on, and the application has to say what a new workspace starts with:

```json
"SignUp": {
  "Start": ["company.json", "workspace.json"],
  "Title": "Run your company from one place",
  "Text": "Enter your email address, and we send you a link."
}
```

`Start` names files in the application directory, written like `seed.json`. No list is in two of them. Put in what every company needs before the first page works, and nothing of your example. `Resource` and `Name` say which single record describes the company and which field is its name. Without them they are those of `Companies`. The first person becomes number `DefaultUser` in the list of `IdentityResource`, with the role `admin`.

The operator writes a file outside the application:

```json
{
  "Address": "https://start.example.com", "Domain": "example.com",
  "DatabaseEnv": "SIGNUP_DATABASE_URL", "Directory": "/srv/workspaces",
  "Most": 100, "Daily": 20, "Each": 3, "Reserved": ["shop"],
  "Workspace": {"Dir": "app", "MailFile": "/run/secrets/mail.json", "MaxResidentRows": 100000}
}
```

```sh
binnenkern -signup /run/secrets/signup.json -fleet-capacity 8 -port 8182
```

It works alone or next to `-fleet`. People sign up at `Address`, and a workspace gets a word in front of `Domain`, such as `harbor.example.com`. You need:

- A DNS record for `*.example.com` and a certificate for it at the proxy. The proxy keeps the host.
- An empty database at `DatabaseEnv`, whose user may create databases. Every workspace is owned by that user, so it is not for a customer who needs credentials of their own.
- A private folder, `Directory`, for the files and keys of the workspaces. Back it up with the databases.
- A way to send email. Without it nobody can sign up.

What holds against floods and misuse:

| Rule | Value |
| --- | --- |
| Workspaces | At most `Most` in all, `Daily` in 24 hours and `Each` for one email address |
| Emails | Three a day for one address. The answer on the page is the same for everybody, so nobody can find out who has a workspace |
| The form | A hidden field, a time stamp, limits per address and network, and a small calculation in the browser when many write at once |
| The link | Works for 24 hours. Opening it changes nothing, so a program that checks emails does no harm |
| Names | Words such as `www` and `mail`, your `Reserved` ones and the hosts of the fleet are taken. The word cannot change later |

Making a workspace takes some seconds. When it is interrupted, the next attempt removes what is half done and starts again, and after three failures it waits for you:

```sh
binnenkern workspaces -signup /run/secrets/signup.json
binnenkern workspaces -signup /run/secrets/signup.json stop harbor
```

`start` opens a workspace again and `retry` makes a failed one again. The [operator desk](OPERATOR.md#see-the-health-of-every-workspace) does the same in a browser, and shows how each workspace is doing. Nothing deletes a workspace, and nothing charges for one.

**In your own pages.** `{{(signin).mine}}` is true for somebody with a session, and `{{(signin).people}}` for whoever may open the People page. Sign out with a form:

```html
{{if (signin).mine}}<form data-plain method="post" action="/login">
  <a href="/my_access">Your sign-in</a><button name="do" value="leave">Sign out</button>
</form>{{end}}
```

`data-plain` lets the browser send a form itself. To show the People page inside your own layout, add `pages/access/index.html` and `pages/my_access/index.html` with `/accounts.css`, `/accounts.js` and `{{(accessPage)}}`. When a session ends while somebody is writing, the page stays, says so and offers to sign in next to it.

### Let customers sign in

`Portal` opens a part of the application to people outside: the contacts of a customer sign in at `/portal/` and see what is theirs. It is the only part of an application that strangers reach, so nothing is shown by itself. Every kind of record, list, view and field has to be named, and the application does not start when one does not fit.

```json
"Portal": {
  "Title": "Customer portal",
  "People": "contacts", "Address": "con_email", "Party": "con_acc_fk",
  "Stewards": ["sales", "support"],
  "Records": [{
    "Resource": "quotes", "Party": "quo_acc_fk", "Label": "Quotations", "One": "Quotation",
    "Scope": "sent_out",
    "Waits": {"Label": "Quotations to answer", "Scope": "open"},
    "Columns": ["quo_date", "quo_amount"], "Fields": ["quo_date", "quo_until", "quo_notes"],
    "Lines": {"Resource": "quote_lines", "Columns": ["qul_name", "qul_quantity", "qul_amount"]},
    "Print": true, "Talk": true, "Owner": "quo_usr_owner_fk",
    "Actions": [{"Action": "accept_quote", "Label": "Accept quotation", "Done": "Thank you for your order.",
      "Values": {"quo_con_accept_fk": "{contact}"},
      "Inputs": [{"Name": "quo_reference", "Label": "Your order number", "Optional": true, "Limit": 64}]}]
  }]
}
```

- **Who somebody is:** `People` has a record for each person, with their email address and a link to their customer. `Stewards` and administrators invite them on the page `outsiders`, with an email or a link to copy. When the address or the customer of a person changes, or their personal data is removed, their sign-in stops until somebody invites them again.
- **What they see:** `Party` ties a record to the customer and `Scope` is a view with everything a customer may see, such as all but drafts. A record of another customer, one outside of the scope and one that does not exist give the same answer. A field that holds personal data is only shown when `Personal` repeats it. `Links` lead from an order to its deliveries, and `Open` names resources whose name may appear in a link, such as terms of payment.
- **What they do:** `Actions` are actions of the application with their own checks. A customer fills in only what `Inputs` names. `Values` are set by the server: `{contact}` is the record of whoever is signed in and `{person}` their name. The history of the record names them.
- **How they talk:** `Talk` shows the emails between the customer and you about a record, and takes messages and files. Notes and discussions of colleagues are never shown. `New` lets a customer open a record by writing, such as an issue. An answer goes out by email. Without a mail server it counts as sent when all it goes to can read it in the portal.
- **Help:** shows the published texts of a list, as in `"Help": {"Resource": "articles", "Label": "Help", "Scope": "customers", "Topic": "art_atp_fk"}`. `Scope` is a view with what is meant for customers. Drafts, comments, files that are not in the published text, and other texts it mentions stay inside. The page to ask something shows the texts that may answer it already.
- **Statement:** shows a [running account](#keep-a-running-account) for the year and quarters, also as a PDF.

A name for a link in a record says whose it is. Give one that only records who did something a role, such as `quo_con_accept_fk`, so that it does not have to be the contact of the deal.

Sign-ins of customers have a book of their own. They work like [those of colleagues](#people-who-sign-in-with-a-password), but neither opens the door of the other. An account can write 40 times in an hour. All addresses that a customer needs start with `/portal/`, so a proxy can publish those and keep the rest inside. Set `BINNENKERN_ADDRESS`, so that links in emails lead there.

### Let customers pay online

`Paying` lets customers of the portal pay what is due on the page of a payment provider. Stripe is the first one. Card numbers go to the provider and never pass through your server. Each company connects its own account, so the money goes straight there.

```json
"Paying": {
  "Page": "/online", "Into": "banks",
  "Payments": {"Resource": "online_payments", "Key": "opy_key", "Provider": "opy_provider", "Reference": "opy_reference", "Intent": "opy_intent",
    "Address": "opy_address", "Status": "opy_status", "Test": "opy_test", "Method": "opy_method", "Detail": "opy_detail", "Disputed": "opy_disputed",
    "Amount": "opy_amount", "Currency": "opy_currency", "Party": "opy_acc_fk", "Person": "opy_con_fk", "Into": "opy_bnk_fk",
    "At": "opy_at", "Until": "opy_until", "Checked": "opy_checked", "Waits": "opy_waits", "Next": "opy_next", "Account": "opy_account"},
  "Moves": {"Resource": "online_moves", "Payment": "omv_opy_fk", "Key": "omv_key", "Kind": "omv_kind", "Status": "omv_status", "At": "omv_at",
    "Date": "omv_date", "Amount": "omv_amount", "Currency": "omv_currency", "Reason": "omv_reason", "Got": "omv_got", "Fee": "omv_fee", "FeeIn": "omv_fee_in",
    "Refund": "omv_orf_fk", "Waiting": "To book", "Booked": "Booked",
    "Book": {"Payment": "book_online_receipt", "Returned": "book_online_receipt", "Refund": "book_online_return",
      "Dispute": "book_online_return", "Failed": "book_online_return", "Fee": "book_online_fee"}},
  "Documents": {"invoices": {"Link": "opy_inv_fk", "Scope": "payable_online", "Open": "inv_balance", "Action": "collect_invoice", "Amount": "pay_amount"}}
}
```

| Key | Meaning |
| --- | --- |
| `Page`, `Into` | Where an administrator gives the keys, and the list of accounts where the money can arrive |
| `Payments` | One record for each time a customer goes to pay. Its fields are derived, because only the provider fills them. |
| `Moves` | Every movement of money: a payment, a refund, a dispute, money that came back after one, a payment that failed afterwards, and a fee that was told later. `Book` names the action that books each kind. |
| `Documents` | What people can pay. `Scope` is the view of what is open, `Open` the amount that is due, and `Action` the action that records a payment by hand. |
| `Refunds` | Optional. The list where somebody asks to send money back, with its payment, amount and status. |
| `Saved` | Optional. The cards that pay for an agreement by themselves, see below. |

**What counts as paid.** Coming back from the page of the provider books nothing. The app asks the provider, or gets a signed message that tells it to ask. It books what the provider answers: the amount, the currency and the fee. A movement has the name that the provider gave it, so it counts once, whoever tells about it and however often or late. When a booking is refused, for example by a closed month, the movement waits with the reason, and the app tries again every hour. A fee that does not fit your list, for example in a currency that it does not know, is left out, and `Detail` of the payment says so. When the money itself cannot be recorded, the payment stays under way, so nobody is asked for it again.

**When there is no answer.** The app never pays or refunds again before it has asked the provider whether the first try arrived. While the key does not work, a payment waits and `Detail` says why. `Account` keeps which account a payment and a card belong to. A key with few permissions does not name its account. Then the app looks whether the key knows an earlier payment. Before another account takes over, the app closes the pages that are still open. A page that it could not close stays in the way until its time is over. After a change to the key of another account nobody can be asked any more. Then `Waits` is false while the status is not final, so give somebody an action that ends such a payment. A payment from a test never stands in the way of real money.

**Keys.** The page of `Page` shows what `paying` gives to a template, and its forms go to `/api/payments/connection`. `do` is `key`, `secret`, `settings`, `ask` or `disconnect`. Only an administrator can use it. Keys are encrypted with the privacy key, and no page, export, log or answer has them. A key for real money is refused until somebody chooses real money and confirms it. During a test one customer sees the button to pay, and the portal says that it is a test.

**Messages.** Stripe sends them to `/api/payments/stripe`, with a signature that the app checks with the secret for messages. They are optional, since the app asks for news every few minutes. On your own computer, `stripe listen --forward-to` brings them in without a public address.

**Cards that pay by themselves.** With `Saved`, a customer can agree to save the card while paying a document that belongs to an agreement, such as an invoice of a subscription:

```json
"Saved": {"Resource": "saved_cards", "Party": "sca_acc_fk", "Person": "sca_con_fk", "Provider": "sca_provider", "Account": "sca_account", "Test": "sca_test",
  "Label": "sca_name", "Status": "sca_status", "At": "sca_at", "Customer": "sca_customer", "Method": "sca_method", "Words": "sca_words",
  "Payment": "sca_opy_from_fk", "Detail": "sca_detail", "Ready": "In use", "Leaving": "Being removed", "Gone": "Removed",
  "Auto": "opy_auto", "Save": "opy_save", "With": "opy_sca_fk", "Stopped": "opy_stopped", "Said": "opy_words",
  "Agreements": {"invoices": {"Link": "inv_rin_fk", "Card": "rin_sca_fk", "Due": "inv_due", "Scope": "going", "Left": "unbilled", "Void": "void"}}}
```

`Link` leads from the document to its agreement, `Card` from the agreement to the card, `Due` is the day it has to be paid, `Scope` the view of agreements that go on, `Void` the view of documents that nobody has to pay any more, and `Left` the view of agreements that ended with something still to bill. The app takes what is still open on that day and never earlier. When the action for a payment by hand has a lower price for paying early, the card pays that price too. It leaves alone what was due before the card was saved, and the rest of the document that the customer paid when saving it. It keeps the words that the customer agreed to, in the language they read when the payment has a field for them in `Said`. When the bank refuses, it tries again as often as the company chose, and stops at once when trying again cannot help, such as with a card that has expired. The document then stays open. A document that a card paid once, or from which money went back, is never collected again. Neither is one that was given to another customer than the one who saved the card. What was on a void document can come back on a later one, so an online payment of a void document counts too. While it is under way the card waits. When its money went back or came in after all, the card is removed, and no card pays that agreement by itself any more. It is best to refuse to make a document void while an online payment of it is under way, with a sum of those payments in the view of the action. The customer can stop it in the portal, and an action that sets the card to `Leaving` stops it from your side. The card is then removed at the provider as well. That also happens by itself when the agreement has ended and nothing of it is due any more. Until then the customer can stop the card on the document.

**To test.** `BINNENKERN_PAYMENT_ADDRESSES` names a file such as `{"stripe": "http://127.0.0.1:8482"}`, so that the app talks to a stand-in and not to Stripe.

### Let customers order

`Shop` on a record of the portal lets a customer make one from products and quantities, such as an order:

```json
"Shop": {
  "Title": "Order products", "Button": "Send the order", "Again": "Order again",
  "Placed": "ordered_here", "Contact": "sor_con_ordered_fk",
  "Item": "sol_prd_fk", "Scope": "orderable", "Fields": ["prd_code"],
  "Quantity": "sol_quantity", "Unit": "sol_pun_fk", "Per": "sol_unit", "Price": "sol_amount",
  "Columns": ["sol_name", "sol_quantity", "sol_unit", "sol_price", "sol_amount"],
  "Values": {"sor_name": "{items}", "sor_reference": "{reference}", "sor_due": "{day}"},
  "Inputs": [
    {"Name": "reference", "Label": "Your order number", "Optional": true, "Limit": 64},
    {"Name": "day", "Label": "When do you need it?", "Kind": "date", "Optional": true}
  ]
}
```

- **What they can order:** `Item` is the link of a line to a product, and `Scope` a view of the products that customers may choose. A product outside of it has no name and no price here.
- **What it costs:** the customer sends products and quantities. Prices, units, tax and terms come from the same fields and rules as when a colleague writes the order, so an agreement of one customer never shows to another. They see the total before they send it. When a price changed in the meantime, they look at it again.
- **What happens then:** the record starts like every other one, for example as a draft. Limits, approvals and whoever confirms it stay as they are. `Placed` is a view of what customers sent, and `Contact` the link to who did. They see such a record at once, next to those in the `Scope` of the list, and can print it once it is in that scope.
- **Order again:** `Again` starts a new one with the lines of an earlier one, at the prices of today. The page names what can no longer be ordered.

### Take in forms from a website

`Forms` in the `Portal` are pages that everybody can fill in, such as `/portal/form/contact`. Each makes one kind of record:

```json
"Forms": {"contact": {
  "Title": "Talk to us", "Button": "Send", "Done": "Thank you. We get back to you soon.",
  "Opens": "leads", "Hourly": 60,
  "Values": {"led_person": "{name}", "led_email": "{address}", "led_source": "Website"},
  "Inputs": [
    {"Name": "name", "Label": "Your name", "Limit": 160},
    {"Name": "address", "Label": "Email", "Kind": "email"}
  ]
}}
```

`Values` can use the inputs by name, and nothing else that is sent along counts. With `Talk` the record opens the way an email does, so that people can answer; it needs the inputs `address`, `subject` and `text`. A form never says whether an address is known, and it never ties a record to a customer, because anybody can type any address. It refuses a page that is sent within 3 seconds, twice or after 12 hours, and drops what fills in a field that people do not see.

#### A form for each open job

`About` lets everybody choose a record first. `/portal/form/apply` then lists the records of one view, and `/portal/form/apply/3` shows one of them with the form below it:

```json
"Forms": {"apply": {
  "Title": "Apply for this job", "Button": "Send", "Done": "Thank you. We get back to you soon.",
  "Opens": "applicants",
  "About": {
    "Resource": "openings", "Scope": "published", "Link": "apl_jop_fk",
    "Label": "Open jobs", "Intro": "Come and work with us.", "None": "There are no open jobs now.",
    "Columns": ["jop_place", "jop_hours"], "Names": {"jop_hours": "Hours a week"}, "Text": "jop_text"
  },
  "Files": {"Label": "Your CV", "Kinds": ["pdf", "docx"], "Most": 1, "Size": 5},
  "Values": {"apl_name": "{name}", "apl_email": "{address}"},
  "Inputs": [{"Name": "name", "Label": "Your name"}, {"Name": "address", "Label": "Email", "Kind": "email"}]
}}
```

- **What everybody sees:** the title, `Columns` and `Text` of the records in `Scope`, and nothing else. A record that leaves the view leaves the page, and a form somebody still had open is refused. `rights` lists all of this. Search engines may find these pages.
- **Which record it becomes:** `Link` is the field of the new record that names the chosen one. It comes from the address of the page, never from what is sent along.
- **Whose page it is:** `Brand` stands above a form instead of the title of the portal, for visitors who are no customers.
- **Its address:** `form_path "apply" $id` returns the address while the form is open for that record, and nothing otherwise. Without a record it returns the address of the list.
- **Files:** `Files` takes up to `Most` files of `Size` megabytes. It looks at the first bytes as well as the name, and takes `pdf`, `docx`, `odt`, `png` and `jpg`. They end up with the files of the new record, for whoever may read that. They are not checked for viruses, so open them on a computer with a scanner.

#### Forms that people make themselves

`Own` turns a list into public forms, so that somebody can make one for a campaign without a new version:

```json
"Own": {"Resource": "web_forms", "Title": "wfm_name", "Text": "wfm_text", "Button": "wfm_button", "Done": "wfm_done",
  "Status": "wfm_status", "Open": "Open", "Opens": "leads", "Link": "led_wfm_fk", "Rest": "led_need",
  "Copy": {"led_cpg_from_fk": "wfm_cpg_fk", "led_usr_owner_fk": "wfm_usr_owner_fk"},
  "Titled": ["led_company"],
  "Questions": {"Resource": "form_questions", "Label": "wfq_label", "Kind": "wfq_kind", "Into": "wfq_into",
    "Choices": "wfq_choices", "Optional": "wfq_optional", "Kinds": {"Short text": "text", "Choice": "choice"},
    "Fields": {"Contact person": "led_person", "Email": "led_email"}, "Emails": ["Email"], "Homes": {"Email": "Email"}}}
```

- The questions are the lines of a form, up to 40. The form works at `/portal/form/own-3` while its status is `Open`, and `form_link "own-3"` gives the address in a page.
- `Fields` says which field an answer fills in. Every other answer goes to `Rest`, with its question. People who make a form can choose only from `Fields`, so a visitor never fills in anything else.
- `Copy` takes fields of the form, `Link` names the form, and the fields in `Titled` get the title of the form when nobody asked for them. A linked record that can no longer be chosen, such as a cancelled campaign, is left out.
- `Homes` sends an answer of the kind `Email` to its own field when nobody chose one, because `Rest` is a text that loses addresses when it is saved.
- Answers to one field share its room, so that none is cut. When there is too little, or two questions go to one address, nobody can fill in the form, and `form_fault ID` says why.
- The same limits hold as for other public forms.

#### When many people write

A form slows down whoever floods it, and stays open for everybody else:

- One internet address gets 5 messages in an hour, and addresses next to each other 20 together.
- After `Hourly` messages in an hour from everybody (60 by default) the form is busy. It then asks each browser to find a number, which takes work. The browser starts while somebody writes, so a visitor waits a second or a few. The work doubles as more messages arrive, and with each one from the same address. No outside service is involved. A visitor without JavaScript has to wait until the form is quiet again.

This makes a flood slow and costly. It does not stop somebody with thousands of addresses, and such an attack is for the proxy in front of the server.

### Let somebody answer behind a link

`Answers` in `Portal` gives one record a page that needs no sign-in, such as a request that a supplier fills with prices:

```json
"Answers": {"prices": {
  "Resource": "supplier_quotes", "Party": "sqo_sup_fk", "Subject": "sqo_rfq_fk",
  "Title": "Your prices", "Button": "Send prices", "Text": "Leave a price empty when you do not have the item.",
  "Scope": "answerable", "Answered": "answered",
  "Fields": ["sqo_rfq_fk.rfq_until", "sqo_ter_fk"],
  "Lines": {"Resource": "supplier_quote_lines", "Columns": ["sql_name", "sql_quantity"],
    "Inputs": [{"Name": "sql_price", "Label": "Price for one", "Kind": "number", "Optional": true}]},
  "Inputs": [{"Name": "sqo_delivery", "Label": "You can deliver on", "Kind": "date", "Optional": true}],
  "Totals": ["sqo_amount"], "Files": {"Label": "Your quotation as a file", "Kinds": ["pdf"], "Most": 3, "Size": 5, "Optional": true},
  "Action": "answer_request",
  "Decline": {"Action": "decline_request", "Label": "We cannot make an offer", "Inputs": [{"Name": "sqo_reason", "Label": "Why not?", "Optional": true}]}}}
```

- **The address:** `/portal/answer/prices/12-` and a secret that belongs to this record and to whoever `Party` names. The server works it out with its own key, so nothing is stored. Another party gets another address. When the party becomes part of another one by a merge, an address that was sent before keeps working. The same goes for one from while the two were one, when the merge is taken back. Whoever has the address can answer, so send it only to them.
- **Where people find it:** the word `{answer page}` in a [mail text](#send-emails-about-a-record) becomes the address. Without `BINNENKERN_ADDRESS` its paragraph is left out. In a template, `{{answer_page "supplier_quotes" $id}}` gives the path to whoever may run `Action`, and nothing to others. An email is kept without the address, also that of another record, and whoever reads it there sees `[private link]`. The address is put in when the email leaves.
- **How long it works:** as long as the record is in the view `Scope`. `Answered` is the part of it that has an answer, which can still change. Later the page says that it is closed.
- **What they see:** `Fields` of the record, or of a record it links to, and the `Columns` of its lines. Personal and restricted fields are refused at the start, and `Names` gives a field another label.
- **What happens:** the first answer saves the inputs and runs `Action` in one step. A later one only saves. `Decline` runs its own action. The rules of the application count as they do for anybody else, and history shows that the answer came from outside.
- **Choices:** an input with `"Kind": "choice"` shows the values of its field as buttons, or only those in `Choices`.
- **Limits:** one record takes 30 answers an hour. It takes three times `Most` files in all, so somebody can send a better version. A page that is older than the record is refused, so nobody overwrites what came in between. The page is in the language of the party.

#### Ask customers how it went

`"Email": true` on an action with `Creates` writes the standard email about the record it makes, from `Mail.Records`. Together with a page for the answer and a schedule, the application asks by itself:

```json
"Actions": {"ask_delivery": {"Resource": "deliveries", "Email": true, "Description": "Ask how it went.",
  "Without": {"surveys": "resting"}, "Of": "dlv_acc_fk",
  "Creates": {"Create": "surveys", "Values": {"svy_name": "$dlv_name", "svy_acc_fk": "$dlv_acc_fk", "svy_rest": "$in90days"}}}},
"Schedules": {"Items": {"ask_deliveries": {"Label": "Ask after a delivery", "Resource": "deliveries", "Do": "ask_delivery",
  "Date": "dlv_date", "Days": 3, "Within": 14, "Of": "dlv_acc_fk", "Without": {"surveys": "resting"}, "Off": true}}}
```

- `Without` on the action holds it back while such a record refers to the same one, also when somebody starts it by hand. `Of` looks at the record that a field links to. The action then says `Refusal`.
- `"Fitting": ["svy_con_fk"]` in `Creates` leaves an optional link empty when what it names belongs to somebody else by now, such as a contact who works elsewhere.
- The record and its email are saved together. A template that the company wrote for these records takes the place of the standard text. The text is in the language of the party.
- A record whose customer has no email address is passed over, and nothing is made. A server that does not know its own address refuses, and the schedule shows it.
- The email waits a moment before it leaves, like any other, and stands with the record.

### Named access

Set BINNENKERN_IDENTITIES to the absolute path of an app-specific JSON file outside the project. Keep it readable only by the server account. Replace each placeholder with a unique random secret. Each user number must exist in the app's identity resource.

```json
[
  {"login":"owner","user":1,"role":"admin","secret":"REPLACE_ADMIN"},
  {"login":"sales","user":2,"role":"rep","secret":"REPLACE_REP"},
  {"login":"lead","user":1,"team":[2],"role":"manager","secret":"REPLACE_MANAGER"},
  {"login":"agent","user":2,"role":"assistant","secret":"REPLACE_AGENT"}
]
```

Use Basic with login and secret or Bearer with the secret. Leave the demo password and legacy reader token unset for named-only access. Without credentials the loopback demo grants full access. Secrets are stored in plaintext in the local configuration. This setup is for local development.

A role in `Policies` can share a resource without all of it. `"Hidden": {"projects": ["prj_margin"]}` leaves fields out of pages, the API, exports, search and Help. A field the role needs for its work cannot be hidden, and the app says so at the start. A person who hands over something secret is the exception: `"Enters": {"sale_payments": ["tsp_card"]}` lets a role type a hidden field, such as the number of the gift card that a customer pays with, and never shows it back. An empty value from its form then changes nothing. `"Only": {"tasks": "project_work"}` limits a shared resource to the records in a view. Name several views with a space between them for the records in any of them.

### Project decisions and their examples

Relay's registry gives ord_hours a minimum and multipleOf of 0.25. Its lifecycle maps assigned to dispatch, active to start and closed to finish with Via. Use those actions so the reminder, escalation and service record follow the decision. Fieldwork uses task phases to pause sales follow-ups after a win and onboarding after reopening. Accepting a handoff transfers task ownership. The historical task stays available.

Use examples.json to verify expected record IDs for a question, Count and Total for a report collection, or fields and queued jobs after an action. Reject also checks that state stayed unchanged. Each case runs on a fresh fictional seed. Give it an explicit Role and User when scope matters. A reviewer can pair a named example with a guidance check in Feedback. Both the answer and the example need to pass. Test and doctor also render home pages for the project's roles. Existing PostgreSQL projects require a reviewed catalog publication to change definitions.

Admin opens the full app. Other roles open their policy Home or the scoped workspace. /work lists permitted records. The optional workspace/record.html component renders projected values and links, with action eligibility, permitted reference choices and report links supplied by the framework. Policies grant whole shared resources or rows owned by the identity and configured team. Managers need explicit team IDs. Fieldwork also defines success and executive roles. Relay uses dispatcher and technician roles with technician IDs. Without the settings below, a role has no direct edits and does not reach the app’s own pages. The assistant role can inspect its pipeline and has no write actions.

### Give a role the app's own pages

A policy can open pages of the app and let a role write records without a named action.

```json
"buyer": {
  "Home": "purchases",
  "Shared": ["purchases", "suppliers", "products", "users"],
  "Actions": ["approve_purchase", "close_purchase"],
  "Pages": ["purchases", "suppliers", "products", "search", "create"],
  "Create": ["purchases", "suppliers"],
  "Edit": ["purchases", "suppliers"]
}
```

`Pages` lists page names from `pages/`. The role starts on `Home` when that page is listed. Any page left out stays closed, and a role without `Pages` keeps the scoped workspace. The app refuses to start when `Pages` names a resource the role cannot see, or when `Create` or `Edit` names one that only accepts named actions.

The pages are the same files the administrator uses. They render from the records and fields the role may read:

- A hidden field is empty, and so is its link. `related` and `lines` return nothing for hidden records.
- A link to a page the role cannot open becomes plain text.
- `commands` offers only the role's actions.
- `resource "bills"` is empty when the role cannot see bills. Use it to leave out a column.
- `may` leaves out what the role cannot do: `may "open" "ledger"`, `may "create" "orders"`, `may "edit" .route` and `may "note" .route`. An administrator gets true for every page that exists and every resource that accepts direct writes.

A role's write runs the same rules, totals, workflows and version checks as an administrator's. It cannot name a hidden or masked field, link to a record it cannot see, or save a record that would leave its own view. The same permission governs the form, the REST request and the `create_` and `update_` MCP tools. `may` only shapes the page. The server checks every request.

### Relay

From the project root in a separate terminal, using file storage and demo access

```bash
go run ./cmd/binnenkern -app apps/dispatch -port 8191
```

Open http://127.0.0.1:8191/board and choose WO-401. Dispatch to a technician, start work and finish with a service log. The board reports hours per technician. Equipment pages link to service history and new requests.

Dispatch commits a delayed action alongside the assignment. After 900 seconds the local worker rechecks the status. It flags an assigned order, skips work already started and retries failed internal changes up to four attempts. Pending jobs survive restart in either store. Editors can inspect /api/jobs. The worker commits internal state and job status together. Multiple PostgreSQL servers may run the worker. They serialize decisions per application. External delivery and pg_durable are outside this worker.

## Shared Help and feedback

Ask a question in /help. JSON clients use GET /help?mode=goal&q=... or MCP help_goal for workflow search. Plain JSON /help?q=... retains field lookup. Topic terms match normalized words and phrases. A configured Tool binds a topic to its permitted action or report. Scope and ResultFields return visible records, including zero results. Collection and optional Group return totals and breakdowns from the report engine. FieldTerms adds app-specific vocabulary without changing the database. Multiple unrelated matches require clarification.

Open /feedback in a browser for the inbox. Named users can submit feedback against visible fields, actions, reports, workspace pages and missing workflows. They can read their own messages and reviewer replies. Keep login names unique and stable across deployments because they identify feedback history. The legacy reader has no feedback access. Admins see all entries and make decisions through the browser or HTTP. Alias acceptance affects searches immediately. It never grants permission or triggers an action. Visible replies must omit private information. Exact retries of outstanding reports from the same login return the existing item.

An application can bring its own help page as `pages/help/index.html`. Browsers then get that page, and programs still get the answers as data. In it, `answers (query "q")` returns what fits a question, best first, each with a `title`, a `text`, the `page` it is on and an `href` that the caller can open. It ignores the small words of a question and the endings of the others, so *how do I receive goods* finds *Receive a purchase*. Without a question it lists what the caller can do by page, and `first` and `last` mark where a page begins and ends. Give a topic a `Link` to lead to the right list.

See tests/HELP-CYCLE.md for the two-app exercise. The synthetic queues are separate from the app distribution.

## Workflows, business events and regression checks

Open /review as an administrator to see definitions, execution history, jobs and live checks. The read-only HTTP routes are /api/workflows and /api/checks. Their editor-only MCP equivalents are list_workflows and run_checks.

### Workflows

Each entry in Workflows in app.json has a Resource and either an On signal or a Field and Equals transition. Field transitions run on create and change across forms, actions, batches and API writes. On listens for a named action or a business event. A flow run belongs to one source record. Steps run in declaration order.

```json
{
  "service": {
    "Resource": "orders",
    "On": "start",
    "Steps": [
      {"WaitFor": "finish"},
      {"Emit": "Service log received and work order closed"}
    ]
  }
}
```

- An action's own `Set` takes a date relative to today as well, such as `{"rmd_sent": "$today"}`.
- Create writes a related record with validated constants, source fields such as $opp_id, or a date: $today, $tomorrow, $monthStart, $monthEnd, $lastMonthEnd, $lastYearStart, $lastYearEnd or a number of days ahead such as $in30days. Once limits a named flow to one run per record. Preserve its name across releases. Existing onboarding markers and legacy fired keys still prevent duplicate kickoffs.
- Do runs a named action on the source, or on the record named by Of, with everything that action starts: `{"Do": "win_deal", "Of": "$quo_opp_fk"}`. The action takes no input. When the record does not meet its conditions the step is skipped, and the run says so. The app refuses to start when a workflow would start itself again. `With` answers what the action asks for, and then it may also make a document: `{"Each": "payment_lines", "Of": "$pml_inv_paid_fk", "If": "$pml_early", "Do": "give_discount", "With": {"crd_date": "$new.payments.pay_date"}}` gives a discount on each invoice that one payment covers. Every input without an answer has to be in `Optional`. Lines that a person could choose follow their suggestion.
- `$latest(inv_issued)` is the later of today and that day of the source. Use it for what undoes a document, so the opposite entry never comes before the entry itself.
- A value that starts with `=` is worked out when the rule runs: `{"mov_used": "= min(crl_cost, crl_prd_fk.prd_worth)"}`. It takes numbers of the source and of records it links to, and a yes/no field as one or zero, with the same signs and functions as a formula, except the ones that look at other lists or at choices. A rule that repeats over lines sees what the lines before it did.
- `"Here": true` leaves a step out when [another company](#let-companies-sell-to-each-other) told this one to run the action. A discount that the buyer took then arrives as a dealing of its own, and the seller does not decide about it a second time.
- `If` in a step names a value, such as `$sol_to_check`. The step runs, or a line takes part, when it is given and not zero. Of and Each with the same resource change each line of the record itself: `{"Of": "order_lines", "Each": "order_lines", "Set": {"sol_cpl_fk": "$sol_prd_fk.prd_cpl_delivery_fk"}}`.
- Add puts more lines on the record itself, behind the ones it has. Each names where they come from, and Nonzero the amount that leaves a line out when it is zero: `{"Add": {"Into": "order_lines", "Each": "split_lines", "Nonzero": "sol_quantity", "Values": {"sol_prd_fk": "$sll_sol_fk.sol_prd_fk", "sol_quantity": "$sll_part"}}}`. The link to the record and the position are filled in for you.
- Emit appends a timeline entry. When applies a named view as a step condition.
- WaitFor suspends until the same source record receives that signal. In Relay use Start work and Finish work. A raw status edit does not emit a named action signal.
- After schedules an input-free Action in seconds. Relay dispatch schedules escalation after 900 seconds. The worker rechecks eligibility and skips a repair already started. Changed definitions fail closed on resume. Review a failed run before manually correcting the underlying record.

Synchronous writes and workflow progress commit together. A timer commits its effects and continuation together. Apart from Do, internal effects cannot trigger new flows. Runs, pending steps, checks and jobs use the existing state metadata in both stores. File mode requires one writer. PostgreSQL workers synchronize through the application lock and journal. The worker does not send external messages or migrate in-flight workflows.

The event action log_call is available to reps and managers on visible opportunities through /work, POST /api/actions/log_call and act_log_call. Send the current id, version and a message of 1–4000 characters. An append advances the version. Replaying an old version fails. The editor Activity form and batch Call entries feed the same Call trigger. Activity text stays editor-only.

### Capabilities and measures

GET /api/capabilities?resource=orders&id=406 or MCP capabilities returns only authorized actions with their current status, input schema, record version and prerequisites. A visible action may be blocked by the record state. The write path rechecks authorization, eligibility and version.

Goal-based Help distinguishes available, ambiguous, unknown, unsupported, restricted and temporarily unavailable replies. Notices explicitly authorizes safe public explanations. Without one, a hidden operation cannot be discovered by asking about it.

Metric definitions accept count, known, total or weighted measures and percent, ratio or difference operations. Each report includes metricDetails with operands, definitions, links and a reason for a null rate. Fieldwork win rate uses current wins divided by all current wins and losses by target close quarter. Reopened deals leave the calculation. This differs from booked revenue by actual win timestamp. Relay late rate uses overdue open orders divided by all open orders. A due date of today is still on time.

### Replay feedback

In /feedback open a report and attach a redacted question, role, outcome, expected tool and optional shape. Accepting can save a failing check. Resolution of an unlisted workflow or a request with an attached check requires a passing replay. Read-only replays use the role with the app default user and no additional team members. They test discovery and result structure. Test numerical correctness and side effects separately using Go integration tests.

Checks in app.json travel with the application. Reviewer checks travel with the store. Run these from the project root to evaluate both without starting the HTTP listener or worker. Select the matching identity file and database for each app if configured.

```bash
go run ./cmd/binnenkern -app apps/fieldwork -check
go run ./cmd/binnenkern -app apps/dispatch -check
```

The command exits nonzero on a failed check. Use the same commands for continuous integration. 

## Database catalog and derived ontology

Open [Studio](http://127.0.0.1:8182/studio?node=field:opp_amount) as a trusted editor or local administrator. Follow deal value into the forecast collections and then attainment. Explore the reverse direction from the metric to its sources. The same engine follows work order status in Relay. Each application has an independent catalog and history.

### Where meaning comes from

The framework resolves conventional foreign key names against registered entities and checks the declared links against PostgreSQL. It derives relationship roles, inverse names and dependencies from the model, named conditions, report sources, actions, workflows, policies, help, checks and static template references. A concept with additional matching conditions can specialize another concept. The graph records possible dependencies. A template mentioning a field can appear even when a branch never runs. Dynamically constructed references can be missed.

Business meaning still comes from the application. For example, Fieldwork defines which stages count as open. The framework can reuse that rule across consumers and trace its impact. It cannot deduce the correct sales policy from a stage name or match customer identities across unrelated applications.

| Source | Role |
| --- | --- |
| PostgreSQL application schema | Typed records, constraints and revision metadata |
| Shared kern schema | Versioned entities, fields, relationships, named definitions and dependency edges |
| JSONB values | Nested expressions, lists and per-definition settings |
| HTML and CSS files | Rendering on refresh without a build |
| JSON snapshot | Portable definition for review and source control, excluding records and credentials |

With PostgreSQL active, catalog.key selects the application. Fieldwork uses fieldwork and Relay uses relay. After initialization the server can start without app.json, registry.json or seed.json. File mode remains available for previews with read-only Studio. Template changes render on refresh. The administrator graph captures static component references at startup or publication. Publish a version to update stored SQL dependency edges after template changes.

### Install or adopt

A local installation can store its database name in .data/postgres.local. BINNENKERN_DATABASE_URL takes precedence over the local marker. Back up the database as well as the project files after migration.

For a manual installation set BINNENKERN_DATABASE_URL and choose one initialization path. For an empty development database with sample data run

```bash
go run ./cmd/binnenkern -app apps/fieldwork -init-db
```

For a fresh schema populated from existing .data/state.json run

```bash
go run ./cmd/binnenkern -app apps/fieldwork -init-db -import-state
```

For an existing compatible PostgreSQL schema without a catalog, apply outstanding application migrations first, then run

```bash
go run ./cmd/binnenkern -app apps/fieldwork -adopt-db
```

### Inspect and query

The ontology and semantic_query MCP tools expose the same operations as the HTTP examples below. These examples assume a loopback development server. Named users see scoped projections. Studio can change application behavior, so restrict editor access to trusted administrators.

```bash
curl -fsS 'http://127.0.0.1:8182/ontology?node=field:opp_amount'
curl -fsS 'http://127.0.0.1:8182/query' \
  -H 'Content-Type: application/json' \
  -d '{"from":"opportunities","concept":"open","group":"opp_acc_fk.acc_name","sum":"opp_amount"}'
```

Each opportunity contributes once. The query accepts equality filters in where and follows up to three forward references for grouping or filtering. It applies visibility at each hop. Reverse collections could multiply the total and are excluded. PostgreSQL executes parameterized queries. File mode evaluates the same request against local records.

For trusted database maintainers the following SQL traces downstream use across the published definitions. Database access bypasses HTTP role projections.

```sql
SELECT * FROM kern.impact('fieldwork', 'field:opp_amount');
SELECT * FROM kern.active_relationships;
SELECT * FROM kern.metric_met;
```

### Review, publish and restore

Studio edits field labels and descriptions, named concept conditions and metrics. For broader edits export a snapshot from the project root. Capture the version before editing so a concurrent publication will cause a conflict.

```bash
go run ./cmd/binnenkern -catalog history
base=$(go run ./cmd/binnenkern -catalog history | python3 -c 'import json,sys;print(json.load(sys.stdin)[0]["id"])')
go run ./cmd/binnenkern -catalog export -version "$base" > fieldwork.json
```

After editing fieldwork.json, inspect changes and publish from the same shell.

```bash
go run ./cmd/binnenkern -catalog validate -snapshot fieldwork.json
go run ./cmd/binnenkern -catalog diff -snapshot fieldwork.json
published=$(go run ./cmd/binnenkern -catalog publish -snapshot fieldwork.json -base "$base")
echo "$published"
```

To restore the original definition if this publication is still active, run

```bash
go run ./cmd/binnenkern -catalog rollback -base "$published" -version "$base"
```

Restoring creates a new version and leaves business records in place. Publishing checks definitions, current records, in-flight workflows, regression checks and the expected version before committing. Physical changes require an explicit migration or a supported additive extension. Use Studio or the CLI for writes. Direct catalog edits bypass validation and can invalidate version digests. Servers check the active version on each request. Servers also catch up on committed record changes before making decisions.

Run the catalog integration suite with a local PostgreSQL account that can create disposable databases.

```bash
bash tests/catalog.sh
```

## Operating the PostgreSQL runtime

### Deployment boundary and upgrade

Stop all older writers before the first upgrade. Back up PostgreSQL first. A normal full server startup creates missing runtime tables in the application schema in one transaction and captures a baseline. A check run also opens the store and can initialize this schema. Never mix the old writer with the journal writer. A gap in committed revisions fails closed. External SQL edits to business records are unsupported.

Use separate databases and credentials per tenant. A [bounded fleet](TENANCY.md) can share one Go process, loopback listener and PostgreSQL cluster. On a fresh database set BINNENKERN_TENANT to a stable lowercase key before initialization. Keep it set on subsequent starts and CLI operations. A tenant requires a password or configured identities. The runtime rejects a mismatched key. Existing unnamed databases remain unnamed. There is no request header to switch tenants. This is deployment isolation, without shared-table row-level tenant security. Use fictional data on the default unauthenticated local editor.

The full server still keeps a working set for HTML, workflow decisions and validation. PostgreSQL coordinates decisions per application, checks revisions at commit and journals changed rows, actor, interface, business events and catalog version. Other processes apply missed record images. Concurrent requests can originate from different servers, but decisions serialize. This is a correctness boundary and a throughput limit. File mode has no shared lock or journal.

#### Recordings that were kept too long

With PostgreSQL, earlier versions could not delete a recording of a call: not when somebody pressed Delete, not when its days were over, and not when an applicant was forgotten whose meeting was recorded. Each of these said that it failed and changed nothing. Nobody could open a recording after its days either, but the encrypted file and its key stayed.

- **Within a minute after the first start of this version, all recordings whose days are over are deleted for good.** In a workspace of a bounded fleet that nobody opens, a maintenance pass does it. That is what everybody in the call agreed to. After that only a backup from before the update has them.
- Look on the page of the schedules for applicants whose data could not be deleted. The next daily run takes them along. What somebody asked for by hand has to be asked again. Nothing was half deleted, so that removes everything.

#### Many people who save at once

Every save is decided on its own, in the order in which it came, and sees all that was decided before it. Document numbers, stock, balances and closed months therefore come out as if people had saved one by one. What they share is the transaction. Saves that wait for each other go to PostgreSQL together, up to 64 saves or 25 milliseconds in one transaction, and the next one is decided while PostgreSQL writes the one before. Each save keeps its own revision, receipt and lines in the history.

- Nobody gets an answer or reads a change before PostgreSQL has it for good. Open pages hear of it after that.
- When PostgreSQL refuses one of them, or the connection breaks, none of that transaction is saved. The server runs its requests again, each in a transaction of its own, so only the refused one fails.
- When the connection breaks during the commit, the server asks PostgreSQL what became of it. If it cannot find out within ten seconds, people get status 503 and a message to look before they try again. A request with an Idempotency-Key can simply be sent again.
- Records, actions without an extension and messages share transactions. Imports, changes of many records at once, requests of assistants, timers, changes of the definitions, removal of personal data and saves in companies after the first each have a transaction of their own.
- The time that a server needs to decide is what limits it. It grows with what a save touches, not with what the workspace holds.

Several servers can save in one database. They take turns, and whoever gets the turn first takes over what the others saved, usually in a few milliseconds. That keeps people working when a server stops and spreads pages and reports, but it does not make saving faster.

These saves per second come from the ERP application on a GitHub machine with four processors, with 20,000 paid orders in the database and 32 people who save without a pause. PostgreSQL, all servers and the test shared that machine, so servers on machines of their own can give other numbers.

| | One server | Two servers | Three servers |
| --- | --- | --- | --- |
| Orders of the same products | 210 to 218 | 197 to 223 | 205 to 212 |
| Orders of different products | 195 to 197 | 213 to 218 | 205 to 211 |
| Journal entries | 247 to 258 | 208 to 248 | 190 to 225 |
| Edits of a customer | 715 to 716 | 474 to 544 | 430 to 451 |

The database takes one transaction of saves at a time, and each change of turn costs time for catching up, writing and committing. Servers that already decide their saves while they wait for the turn were tried as well. With two servers that gave 230 to 251 orders of different products per second, but no gain for the other kinds, so it is not part of the framework.

To save more per second, give the database and the server faster processors, and keep them close to each other. Measure your own application with `BK_SAVES=6 BK_SERVERS=2 BK_SCALE=20000` and `TestSavesPerSecond` in the ERP repository.

`SaveApart: true` in the options gives each save its own transaction, for example to compare.

### Pages and components in memory

The server keeps what it parsed from each page and component, and checks the files on every request. An edited file shows on the next one. A page gets only the components it uses. What a role sees of the model is worked out once and shared by its requests until the model or an accepted word changes. Set `BINNENKERN_FIXED_PAGES=1`, or `FixedPages` in the Go options, on a server whose files do not change while it runs. It then reads them once.

### Saved files in an open page

`binnenkern dev` adds a small script to the pages marked `live`. Every second it asks whether a file in `pages`, `components`, `workspace` or `public` was saved. A new stylesheet replaces the old one without loading the page again. For any other file the page loads again and keeps its scroll position and the record in the side panel.

- While somebody has unsaved text, a draft or an open menu, the page stays as it is and says that a file is waiting. It loads after saving, or when you refresh. Styles still change.
- If the page would no longer work, it stays open and shows the error of the server until the file is right.
- Changes in `app.json`, `registry.json` and Go code are not followed. Publish the definitions, or restart the server.

Only the `dev` command does this. A server started in another way, or with `BINNENKERN_FIXED_PAGES=1`, has no such script. In Go, set `Develop` in the options.

### Scaling reads

For a separate read-only endpoint, first initialize the full runtime. Configure credentials through BINNENKERN_IDENTITIES or BINNENKERN_PASSWORD and optionally a distinct BINNENKERN_READER_TOKEN. Start the reader against the same database. In addition to read privileges, it needs INSERT on privacy_access and USAGE on its sequence for the separate request audit.

```bash
go run ./cmd/binnenkern -app apps/fieldwork -read-api -port 8201
```

This service exposes GET /api/contract and resource lists and details. It retains catalog metadata, checks authorization against the active version and runs queries in read-only transactions without loading the business dataset. It serves up to 100 rows by default. Supply limit from 1 to 500 and pass the last ID as after. X-Next-After indicates a full page and the next page can be empty. The full server and MCP list tools also support after and limit. They keep their original unbounded default for compatibility.

### Decisions, policy and workflow

Named identity files accept optional Grants with a route mapped to record IDs and Expires as an RFC 3339 timestamp. Expires ends the entire credential. A record grant adds that record to a role's owned scope, including actions the role may already perform. It cannot open a resource outside the role. Use a separate identity for a temporary delegation. Team lists remain explicit.

A policy can narrow an action using a named condition. The example assumes the role already has win_deal and that the opportunities concept within_limit exists. Declare the business threshold in the concept. The UI, REST and MCP action share enforcement.

```json
{
  "Gates": {
    "win_deal": {
      "Scope": "within_limit",
      "Explanation": "Request approval from a sales manager for deals above your limit."
    }
  }
}
```

Open /help?resource=opportunities&id=100 to see permitted actions and unmet conditions. The API and MCP capabilities tool return the same explanation. Record history and the integration feed are editor-only. See the privacy section for omissions and remaining identifiers.

A workflow step can pause for a role decision. Insert this step before the effects it gates. A decision governs the continuation only. Rejecting it leaves earlier committed changes in place.

```json
{"Approve":"manager"}
```

Use /approvals to inspect pending decisions. The approver must see the source record, have the requested role and be a different user from the initiator. GET /api/approvals returns eligible requests. POST the run, step, current record version and an approve or reject decision. Workflow changes that would invalidate an active continuation block publication. Relay's lifecycle package separately enforces queued, assigned, active and closed transitions and requires a service log on close.

### History and integrations

- /history displays transaction groups and before-and-after values. History begins at the migration baseline. Timestamps reflect journal insertion. Revisions order changes.
- /api/history?resource=opportunities&id=100&at=10 selects the last image at or before revision 10. Omit at for the last 100 images.
- /api/changes?consumer=warehouse returns up to 50 envelopes and X-Checkpoint. Persist the batch, then POST previous and revision to /api/changes/ack?consumer=warehouse. A stale checkpoint conflicts. Consumers must tolerate replay and use dedicated checkpoints. Use after instead of consumer for stateless inspection.
- For business writes under /api/, /actions/, /feedback or /mcp, clients can supply a unique Idempotency-Key. For MCP, preserve the original JSON-RPC ID and exact bytes on retry. Native browsers do not send this header automatically. The same principal, method, path, query, content type and identical body receive a minimal committed revision receipt on retry. A different payload under that key conflicts. This applies to writes that commit a business revision. The feed checkpoint has its own concurrency check.
- The local example below drains the feed into a dedicated private directory. Run it again to resume. It reads BINNENKERN_PASSWORD for editor authentication. Keep the files out of source control. Use a new directory and consumer per database. The journal, receipts and mirror contain retained data. Operators should establish retention and backup policy before using real customer records.

```bash
go run ./cmd/mirror -port 8182 -consumer warehouse -out "$HOME/.binnenkern/fieldwork-mirror"
```

### Additive packages

The following optional CRM extension adds a nullable region and a project resource linked to opportunities. The new resource appears in the generated contract, graph and editor tools. Design any custom pages and authorize named roles separately. Plan against an initialized PostgreSQL catalog first.

```bash
pkg=apps/fieldwork/packages/projects.json
plan=$(go run ./cmd/binnenkern -catalog package -snapshot "$pkg")
printf '%s\n' "$plan"
```

After reviewing the change list, apply that exact base in the same terminal.

```bash
base=$(printf '%s' "$plan" | python3 -c 'import json,sys;print(json.load(sys.stdin)["version"])')
go run ./cmd/binnenkern -catalog install -snapshot "$pkg" -base "$base"
```

Installation adds compatible entities, fields, workflows and lifecycles. Conflicting definitions reject the package. Reinstalling identical definitions makes no change. For a complete exported snapshot use catalog plan and extend instead. DDL and the new version commit together. Renames, drops and rollback across physical additions require an explicit migration. Take a backup and allow for table locks.

### Open older data with a new version

When you add fields, formulas or tables to an app, its saved records are brought up to date.

- A new required field takes the value it copies with `from`, or else its `default`. If it has neither, the upgrade stops and names the field and the number of records.
- A new required link can look for its record with `infer`. `{"match": {"txc_rate": "sol_rate"}, "add": {"txc_name": "{txc_rate}% tax"}}` links each line to the tax code with its rate, and adds that code when there is none. An optional link takes `"look": true` instead: it is filled when exactly one record matches, and stays empty otherwise.
- Documents that get instalments keep their due date and have one part. New terms count from the next document.
- Formulas are calculated again, and everything that is worked out from them.
- When a record in `Records` gives a value for the new field, that record takes it instead of the default.
- `Records` in app.json lists reference records that the rules rely on, by resource, such as the accounts a workflow posts to. Each one needs its id. Missing ones are added to new and existing workspaces. Existing ones are never overwritten. A record that people made can already have that number. Give the listed one a value in a field with `"derived": true` and `"unique": true`, which nobody else can write. The app then knows it by that value, gives it the next free number when its own is taken, and your views and rules look for the value instead of the number. Where people number records themselves, one of theirs can already have that number. `(shipped "ledger" .lac_id).lac_name` is what the app calls it, so a page can say that the app writes there too.
- An existing field can become a calculated one, become optional, stop being unique or allow longer text.
- A restricted field can become personal when its subject and purpose stay the same. From then on, roles with that purpose see it.
- Each changed record gets a new version, so a form opened before the upgrade cannot overwrite it.

A file workspace upgrades when it opens, and the file itself changes at the next save. The file says which definitions its calculated values come from. Formulas are calculated again only when `app.json`, `registry.json` or the fields of an administrator are different, so an unchanged workspace starts without that work. A saved record that breaks a rule with its new value, such as a `minimum`, stops the start and is named. The file then stays as it was. Copy it first if you may need to go back, because an earlier version of the framework refuses a file that a later one saved. For PostgreSQL, compare the files of the app with the database, then apply the version that the plan prints:

```bash
go run ./cmd/binnenkern plan -app path/to/app
go run ./cmd/binnenkern migrate -app path/to/app -base 4
```

The plan lists each changed definition and how many records it will write. It reads only the lists that the change is about. Add `-all` to look at every record again. That also repairs a calculated value that an earlier version of the framework left behind, because every formula is calculated again. The files replace the active definitions, so export any changes made in Studio first. The columns, records and new version commit in one transaction. Running servers follow without a restart, except for pages and components, which they read from disk. A server that starts before the migration says in its log what the database lacks.

`bash tests/upgrade.sh` checks this on a disposable database.

### Interface and improvement cycle

The live adapter supports data-collection with data-item, data-filter, data-count and data-empty for local filtering. Use data-pick-all, data-pick and data-selected for scoped selection. See Relay's board and the CRM opportunity table. The adapter checks the catalog version alongside data revisions.

Review /review for unresolved feedback grouped by canonical subject, missing explicit guidance and check coverage, missing numeric units, overdue timers and stalled runs. These are heuristics. /api/diagnostics and /api/improvements expose the findings. The editor MCP tool review_improvements serves both. An editor can accept a suggested field, action or report check in /feedback. Suggested tests use model identifiers and the reporting role. They do not interpret the original complaint. Test the real wording too. Accepted aliases automatically produce a discovery regression replay. Human review remains required for publication. Replays verify discovery and response shape, not side effects or numerical correctness.

### Verification

The database suites create and remove fresh PostgreSQL databases on loopback. They require local database creation privileges.

```bash
go vet ./...
go test -race -count=1 ./...
node --test tests/*.test.mjs
bash tests/catalog.sh
bash tests/platform.sh
bash tests/privacy.sh
bash tests/restore.sh
```

## Release checklist for the project index

The website is the folder `site/`. A push to `main` that changes it publishes [the website](https://ckluis.github.io/binnenkern/) through `.github/workflows/pages.yml`. `site/index.html` is the front page and `site/architecture/index.html` explains how the framework works inside. Its links point to source lines at one commit, so update both together. The rest of this section is about the interactive tour, the single file `site/tour/index.html`. Open the file in a browser or publish just that file at the root of a static site or project subdirectory. Keep Go sources, application data and local configuration out of the publishing directory. No database, CDN, JS package install or template preprocessing is needed to serve the page. The page embeds literal template examples, so publish the HTML verbatim. Only the links in the local setup section assume separately started example servers.

The role examples, deal walkthrough and decision guide have static content. JavaScript enables the in-page labs, source browser and simulated session. The design lab uses a sandboxed local frame with limited markup and fictional data. The release checks generate the field dictionary, compare identity-specific API and MCP access, and measure the same rep's pipeline before and after a simulated win in an isolated Go engine.

Update tests/release.json with the release date, title and changes. Review the privacy matrix in `site/tour/index.html` against the current permission and retention paths. Run these checks from the project root.

```bash
BK_RENDER_RELEASE=1 go test -count=1 -run TestLandingRelease ./tests
go test -count=1 ./...
bash tests/platform.sh
bash tests/privacy.sh
bash tests/restore.sh
```

The first command refreshes the release notes, source excerpts and selected graph examples in the standalone project index. It builds in-process sample models from the application definitions with no state file or database. Deal examples come from tests/landing-deals.json. Keep these fixtures fictional and review the output before distribution. The release test rejects a stale generated section. No release tooling invents release notes or runs automatically when editing a working app.

### Privacy and data handling

Open **Studio → Privacy** at /privacy. The administrator inventory at /api/privacy reports each declaration, its graph dependencies, examples generated without reading customer values, unclassified string candidates and the last 20 requests. The release generator reads the same policies into the project page. The examples are illustrative values for individual fields. They are unsuitable as complete database fixtures.

Fieldwork declares the following policy on con_name in its registry. PostgreSQL stores it in kern.field_fld.fld_rules under privacy. The catalog version includes these rules. Existing pre-privacy installations import matching declarations from the supplied registry once during the first full-server upgrade. Keep that file present during the upgrade and inspect the resulting inventory. Later changes to the protection of existing columns need a reviewed migration. Publication and rollback reject silent changes.

```json
{"class":"personal","subject":"contact","purpose":"sales"}
```

| Classification | What the engine does |
|---|---|
| personal | Masks values for non-editors without the declared purpose. Applies ownership and grants independently. |
| restricted | Requires the private flag. Hides values and field definitions from non-editors. A purpose cannot override this. |
| text | Screens recognized patterns in declared text, including Relay service logs. Excludes the column from new journal images. The live SQL column remains plaintext. |
| internal | Documents the audience in the inventory. Normal role permissions apply. |
| Unclassified | Normal permissions apply. Review new fields and derived copies explicitly. Legacy private fields retain restricted handling. |

Grant purposes only in server-managed identities. For example, add `"Purposes":["sales"]` to a named rep. Legacy reader tokens have no purposes. No request parameter supplies them. Administrators have unrestricted direct record access. Local demo mode gives editor rights to anyone with loopback access. Use synthetic records.

Personal and restricted columns are omitted from browser snapshot rows, MCP tool results, new history images and the change feed. A direct editor record response can contain them. Protected fields cannot drive semantic predicates, groupings, report measures or workflow field copies. OpenAPI includes the x-privacy extension for permitted fields. History and feed responses filter older images at read time. Each server reloads the latest changed rows under one database snapshot. Links, IDs, activity, company data, operator identities and unclassified strings can still identify someone.

Screening looks for email addresses, common North American phone formats, some token patterns and known private strings or contact names in the full server. It applies to feedback, regression questions, activity text and declared text columns. The SQL reader does not load a dictionary of names. Pattern matching misses other formats and may redact legitimate text. Raw transport, browser history, logs outside the framework, previous catalog drafts, checks and external systems need separate controls. Never submit secrets to help or feedback.

PostgreSQL logs authenticated application requests before dispatch, including requests that may subsequently be refused. It stores the login or role reference, coarse route, method, time and granted purposes. It skips static assets and does not store request bodies, query strings or returned values in the request audit. The audit is separate from the write journal. It records attempts, not proof of a particular disclosure. Database audit failures block the request. File mode has no persistent request audit.

#### Storage protection

Encryption is opt-in. For a single operator-supplied key, supply BINNENKERN_PRIVACY_KEY through a secure environment as standard base64 encoding of 32 random bytes. Keep an independently recoverable key outside the project, database, dumps and shell history. A lost key prevents recovery. Never reuse a demonstration key. The managed directory option below supports scheduled rotation. Operators control key custody, backup and retirement.

For a new database, provide the key during initialization and at every subsequent start, including readers. For an existing database, stop all processes using the schema, take and verify a protected backup, set the key and database connection, then run the conversion once for each applicable app. Run these from the project root.

```bash
go run ./cmd/binnenkern -app apps/fieldwork -protect
go run ./cmd/binnenkern -app apps/fieldwork -check
```

The conversion uses one transaction per application. Eligible protected columns must be non-unique strings. PostgreSQL stores randomized AES-256-GCM ciphertext bound to the app, tenant, table, field and ID. Physical storage widens to text. The engine validates original input lengths. A key fingerprint prevents accidental plaintext restarts. File mode encrypts the whole state file on the next successful save. Templates, seed data, catalog metadata, audit entries, old journals, dumps, existing mirrors and memory are outside column encryption. A configured key can cover zero columns. Check encryptedFields in /api/privacy.

#### Cleanup and retention

Use the forms at /privacy or send one JSON object to POST /api/privacy/cleanup. All three operations default to a preview.

```json
{"operation":"pseudonymize","resource":"contacts","id":201}
```

```json
{"operation":"scrub_history"}
```

```json
{"operation":"expire","days":90}
```

To apply, include the returned revision and copy the exact confirmation string into confirm on the same request. The server recomputes it and rejects stale revisions. A preview reports live item counts separately from historical changes. Review the scope before confirming.

- Pseudonymization replaces required identifying strings, removes optional protected values, clears linked activity text and removes protected and screened columns from that record’s PostgreSQL journal images. IDs, foreign keys and unrelated references remain.
- History scrubbing removes protected and screened fields from all old PostgreSQL record images. Use this explicitly after upgrading. The upgrade does not purge prior records.
- An action with `Forgets` does the same for one person and what belongs to that person. See "Forget a person" below.
- Expiry uses midnight UTC and removes old access entries, clears old commit events and replaces older live activity and closed feedback text. Open feedback, accepted aliases, checks, undated items, audit identities in the commit journal and business records remain. The expiry schedule is opt-in.

#### Forget a person

Some people should only be known for a while, such as an applicant who was not hired. `Forgets` makes that an action, for whoever may use it and only for records in its `Scope`:

```json
"forget_applicant": {
  "Description": "Delete the personal data.", "Resource": "applicants", "Scope": "closed",
  "Set": {"apl_forgotten": true},
  "Forgets": {
    "Fields": ["apl_name", "apl_email", "apl_motivation"],
    "With": {"interviews": {"Link": "itv_apl_fk", "Fields": ["itv_notes"]}},
    "Unless": ["employees"]
  }
}
```

The record stays, so that counts and links still fit. The `Fields` lose their value, and a text that has to be there says "Removed 12". Protected fields always go. Its files, its emails, its meetings, what people wrote about it, and the old values and texts in its history go as well, and the same happens to the records in `With`. Documents and canvases that belong to it, by the field in `Tied`, are emptied. Conversations with an assistant that started on it are removed.

The name also leaves every other document, canvas, message and conversation with an assistant, older versions and the names of files included, and "[removed]" takes its place. The same goes for an email address and a phone number among the `Fields`. This looks for the whole name as it was in the record, in small or capital letters. It does not find a first name alone or a nickname, and it leaves a name of one word, because that is often an ordinary word. A name stays in the texts while another record of the same list has it, or a user, or somebody in a list in `Unless`, such as an applicant who works here now.

The name also goes from the pages, dashboards, reports and lists that people arranged and kept. The older versions of those go altogether, for everybody, because a name can be anywhere in them. Tasks and meetings elsewhere stay as they are, so do not write names in them, and what is inside a file is not searched. The commit keeps an erasure instruction, so a restored backup forgets the person again.

A field that another list copies has to be forgotten there too, and the app says so at the start. Name the action in `Schedules` with a date field to do it when the time is over. It cannot be undone.

These controls cannot guarantee complete erasure or regulatory compliance. Review downstream copies, exports, backups, retention obligations and restoration procedures separately. Test upgrades against an isolated database first.

## Operating the privacy lifecycle

The control plane is Studio → Privacy. The PostgreSQL schema for each application holds the active schedule in privacy_policy, key generation history in privacy_rotations, cleanup instructions in privacy_orders, consumer receipts in privacy_deliveries and recovery receipts in privacy_replayed. These tables are independent of the model version. Changing a template or rolling back a report does not roll back a cleanup. The field catalog decides which columns participate.

### Set up protected stores

Run the complete drill with synthetic data before deploying. It creates two temporary loopback databases, performs a real dump and restore and verifies that the mirror removes an old value.

```bash
bash tests/restore.sh
```

For PostgreSQL, provision two different absolute directories outside the application, public web root, backup tree and repository. Require owner-only access. The key directory holds immutable key generations. The archive must persist independently of database backups. The following example creates two local directories for development. Use independently durable mounts in production. Keep paths consistent across writers and readers.

```bash
umask 077
export BINNENKERN_KEY_DIRECTORY="$HOME/.binnenkern/fieldwork-keys"
export BINNENKERN_ERASURE_DIRECTORY="$HOME/.binnenkern/fieldwork-orders"
mkdir -p "$BINNENKERN_KEY_DIRECTORY" "$BINNENKERN_ERASURE_DIRECTORY"
```

With these variables set and no single key supplied, initialization or offline protection generates a random 32-byte key in the key directory. For a previously encrypted database, supply its original BINNENKERN_PRIVACY_KEY alongside the directory on first use. Retain that key to open older backups and archive entries. Every server must be able to read each relevant generation. Only writers should have write access. Review the account and filesystem boundary. A local directory is not a hardware security module. A process with access to both the directory and the database can decrypt protected records.

Rotation writes and synchronizes a new file, authenticates current ciphertext by record and field, re-encrypts eligible columns in batches of 256 records and commits the fingerprint and audit record together. Other instances reload the generation on their next database check. The operation holds the application decision lock and uses a 25-second transaction deadline. Benchmark with realistic data. A timeout rolls back and can leave an unused key file. Do not delete older generations without checking every retained backup and erasure entry. Protect and independently back up key material. The framework never discards a key automatically.

### Schedule and monitor

Both clocks default to off. Use the preview and confirmation forms in Studio or submit a complete replacement to POST /api/privacy/cleanup. These illustrative settings are not a recommended retention requirement.

```json
{
  "operation": "schedule",
  "schedule": {
    "retentionDays": 90,
    "rotationDays": 30,
    "destinations": ["warehouse"]
  }
}
```

Confirm with the returned revision and confirmation string. Zero disables a clock. Scheduling expiry can immediately affect existing eligible data. A running full server checks each minute, serializes decisions across servers and catches up on restart. The UTC day marker commits with the expiry. Rotation is measured from the last committed generation. Use operation rotate for an immediate preview. Check /api/privacy → lifecycle for last_run, rotated, failure, pending, unarchived and waiting. Monitor missed runs, missing mounts, stale keys and unacknowledged deliveries independently. Read-only and file servers do not perform maintenance.

### Text handling

Default screening covers familiar email, phone, credential, private-key, IP and financial or identity number patterns plus known values. It normalizes common invisible separators and full-width digits. It can miss data or remove valid text. For a field that should never preserve prose, declare the following in its privacy object before provisioning.

```json
{"class":"text","subject":"customer","purpose":"service","handling":"withhold"}
```

Set BINNENKERN_STRICT_TEXT=1 on every process to replace nonempty declared text, activity text, feedback messages, replies and stored regression questions with [withheld] and reject new free-form aliases and check questions. It sacrifices useful content. On the next save, previously loaded metadata can also be overwritten. Existing unchanged SQL business columns may still contain old values. Use a reviewed migration to remove those. The switch does not discover unclassified strings, sanitize infrastructure logs or guarantee arbitrary natural-language detection. Use controlled inputs and restrict sensitive workflows when retaining the prose would be unsafe.

### Downstream delivery

Cleanup writes a durable order and one delivery for each configured destination and known feed checkpoint in the same transaction. Register destinations before sending data. A connection that has never checkpointed needs explicit registration. Pending orders block checkpoint advancement. Consumers pull up to 100 outstanding items at GET /api/privacy/orders?consumer=warehouse. Apply the specified operation, resource, record_id, cutoff and fields idempotently using ticket as the deduplication key. Only then POST the ticket to the same URL. Repeat until the queue is empty. A repeated acknowledgement is safe. Removing a destination from the schedule preserves its outstanding work.

For an external cleanup agent, provision a dedicated identity with Role set to delivery, Destination set to warehouse, a unique Login and secret and no User, Team, Grants or Purposes. That credential can read and acknowledge only that queue. It cannot fetch business records. The bundled mirror still needs access to the administrator change feed. Use a dedicated private directory and a unique consumer name. When a cleanup is pending, the mirror refreshes its existing revision files before acknowledging. It stops on a mismatched lineage or unexpected revision. The first binding of an older mirror directory requires operator verification. The server stores an acknowledgement, not proof of independent deletion inside a third-party system.

### Restore without resurrecting data

Archive entries carry encrypted cleanup instructions bound to the database lineage and ticket. After commit the server writes the archive and retries failures on later worker checks. The database and external directory do not share a transaction. A failure between commit and archive delivery can leave a gap. Require zero unarchived orders, verify the complete external store and compare it with the source before promoting a restore. Preserve the directory independently. The binding marker detects a missing mount but cannot detect every lost or maliciously rolled-back archive file.

Take a fresh baseline dump after enabling restore protection. Restore into an isolated database with the same app, tenant, configured directories, original keys and current archive. Ensure BINNENKERN_DATABASE_URL points at the isolated restore. A bound database refuses startup without its archive. If outstanding entries exist, run the following offline before exposing the restored instance.

```bash
go run ./cmd/binnenkern -app apps/fieldwork -replay-privacy
go run ./cmd/binnenkern -app apps/fieldwork -check
```

Replay authenticates the instructions and commits each receipt with the applied change. Repeating replay is safe. Verify a sample and reconcile external consumers separately. Previously unbound backups, copies outside this workflow, unmanaged exports and underlying backup media remain the operator’s responsibility. The archive coordinates logical cleanup after recovery. It does not physically erase the backup.

## Operating a catalog-backed application

All examples run from the project root. The binary embeds a fixed list of Reading Room files. The new command derives the application name and catalog key from the directory name, lowercasing it and replacing hyphens with underscores. Choose a unique key before initializing a database.

```bash
go run ./cmd/binnenkern new apps/myapp
go run ./cmd/binnenkern test -app apps/myapp
go run ./cmd/binnenkern doctor -app apps/myapp
go run ./cmd/binnenkern dev -app apps/myapp -port 8188
```

For an existing PostgreSQL app, inspect the current deployment with doctor or inspect. The catalog commands validate, diff, plan, publish, history, export, rollback, package and install accept the same flags as their catalog equivalents. The migrate command invokes the additive schema extension path. Plan destructive changes separately. The augment command previews new stewards, offers, deliveries and compiled action bindings from app.json. A conflicting definition stops the merge. Review the preview and pass its catalog version as the base for publication.

```bash
go run ./cmd/binnenkern augment -app apps/fieldwork
```

```bash
go run ./cmd/binnenkern augment -app apps/fieldwork -base "${CATALOG_VERSION:?set the reviewed catalog version}"
```

### One contract across interfaces

Fieldwork’s apply_discount action uses the percentage handler with Percent set to 85. The command retains discount15 for older catalogs. It reads and writes opp_amount. An application embedding the engine can register trusted Go functions through Options.Operations. For example, bind the following handler as round_amount, read and write only opp_amount and declare no inputs.

```go
options.Operations = map[string]bk.Operation{
    "round_amount": func(record, input bk.Row) (bk.Row, error) {
        amount, ok := record["opp_amount"].(float64)
        if !ok { return nil, fmt.Errorf("amount required") }
        return bk.Row{"opp_amount": math.Round(amount)}, nil
    },
}
```

The function runs inside the write decision. Keep it pure and bounded. It receives only declared values and returns proposed field changes. Go code runs with process privileges. Deploy the handler on every instance before publishing the binding. Use a delivery for network side effects. DifferentFrom on an action names an identity reference whose user cannot perform that action. Policies still determine record visibility and permitted actions. A steward links a field, metric, report, action or workflow to a domain, owner, revision and status. Changing a certified definition requires a revision increase. Ownership is descriptive and does not confer permissions.

Use the administrator endpoints for diagnosis.

| Request | Result |
|---|---|
| GET /api/plan?resource=opportunities&fields=opp_amount | Write strategy, reason and downstream dependencies |
| GET /api/plan?resource=opportunities&fields=opp_stage | Why a transition needs workspace validation |
| GET /platform or /api/platform | Deployment, catalog, stewards, usage, deliveries and recent request timings |
| GET /api/usage | Current UTC month, base price, usage and estimate in USD cents |
| POST /api/platform/retry | Requeue one dead delivery by ticket |

Request history is a bounded in-process sample. A restart clears it. Durable receipts and usage survive restarts. Independent PostgreSQL edits check the record version and commit the row and journal together. The full server caches the working set and serializes writes per application. Scoped reads can project many records. Complex edits validate the records they affect. Measure those paths separately.

In either sample app, click Search in the sidebar or press Command/Ctrl + K. Fieldwork also searches beyond the current page. Help and Feedback live in the sidebar. Find loaded records, open a view, or pin its route on this device. Pinned routes retain only scope, mode, sort, direction and period. The panel hash supports browser history. Declare resource dependencies on a data-region with data-watch, including related records displayed by the template. Omit data-watch to refresh on any revision. Unknown change sets cause a full refresh.

### Host and identity configuration

See [capacity planning](TENANCY.md) for on-demand loading, worker timing and the conditions for moving a tenant to dedicated capacity.

Provision each tenant with its own database, tenant name, identity directory and key material. Initialize with the same tenant and application settings that will serve traffic. For a single instance, BINNENKERN_PROVIDER and BINNENKERN_DESTINATIONS point to protected JSON files outside the application. A fleet file maps exact lowercase hostnames to provisioned tenants. Terminate HTTPS at a trusted proxy that preserves the configured Host. The listener binds to loopback.

```json
{
  "north.example.org": {
    "Tenant":"north", "MaxResidentRows":5000, "Dir":"apps/fieldwork", "DatabaseEnv":"NORTH_DATABASE_URL",
    "IdentityFile":"/run/secrets/north-members.json",
    "ProviderFile":"/run/secrets/north-provider.json",
    "DestinationFile":"/run/secrets/north-receivers.json",
    "KeyDirectory":"/run/keys/north", "ErasureDirectory":"/srv/orders/north"
  }
}
```

```bash
go run ./cmd/binnenkern -fleet /run/secrets/fleet.json -port 8182
```

`"Accounts": true` and `"Address": "https://north.example.org"` let the people of a tenant sign in with [their own password](#people-who-sign-in-with-a-password) or [through their company](#sign-in-through-the-company). `IdentityFile` is then optional. Tenants can also [make themselves](#let-companies-sign-up).

The provider file contains Endpoint, Issuer, Audience, ClientID, ClientSecret and optionally RequiredACR. The HTTPS introspection service must return active, sub, iss, aud, tenant and exp. The engine checks nbf and any required acr. Map subjects locally, for example with the following identity directory.

```json
[{"Login":"north-rep","Subject":"identity-184","Role":"rep","User":1}]
```

All directory entries for a federated tenant use subjects. User references and team membership come from the local directory. Keep the demo password unset for federation-only access. Browser login, identity provisioning and external provider availability are deployment responsibilities. Never expose the unauthenticated local demo.

### Delivery and commercial terms

A destination file maps a name such as fulfillment to Endpoint and Secret, with an HTTPS endpoint and a secret of at least 32 bytes. Receivers get a JSON envelope containing id, tenant, revision, action, resource, record ID and model version. Treat IDs as potentially sensitive. Verify X-BK-Signature as hexadecimal HMAC-SHA256 over the X-BK-Time value, a literal dot and the exact request body. Validate timestamp freshness and deduplicate by Idempotency-Key. Return a 2xx after durable acceptance. A crashed worker can redeliver after the lease expires. Six unsuccessful responses move the ticket to the dead queue. Unconfigured destinations remain queued. Each destination checks every 500 ms, claiming up to 32 due tickets in sequence. At most four destinations run concurrently per engine. Inspect reports oldestDueSeconds and flags deliveryOverdue after 60 seconds. Retries and competing workers can reorder deliveries.

A deployment operator can assign a tenant offer using the current **data revision** from doctor and an RFC3339 expiry.

```bash
go run ./cmd/binnenkern -app apps/fieldwork -subscribe starter \
  -until "${EXPIRY:?set an RFC3339 timestamp}" -revision "${DATA_REVISION:?set current data revision}"
```

Unenrolled apps retain access and log zero-price usage. Enrolled tenants receive the intersection of their offer and role permissions. An expired subscription disables covered operations. Limits count successful named actions in the current UTC month across plan changes. Reports are access gated. Direct record edits have separate permissions and no action charge. Restrict generic edits if business transitions must always go through a paid action. Prices here estimate usage only. Payment collection, tax, proration and invoicing require a billing integration.

### Release checks

The PostgreSQL suites require a local role able to create disposable databases. The scale harness measures 20 sequential administrator price edits after three warmups at each account count. The landing chart uses the captured comparison in tests/benchmark.json. Refresh the chart data only after repeating those conditions.

```bash
go vet ./...
go test -race -count=1 ./...
node --test tests/*.test.mjs
bash tests/product.sh
bash tests/platform.sh
bash tests/catalog.sh
bash tests/privacy.sh
bash tests/restore.sh
bash tests/scale.sh
```

## Observe

Open **Studio → Observe** on the full PostgreSQL server. The application schema holds indexed events in obs_event, the running tenant contract in obs_control and a history of contract changes in obs_contract_history. Each production tenant has its own database. Fieldwork uses bk_fieldwork and Relay uses bk_relay. The shared application catalog owns operation definitions and performance budgets. A catalog rollback leaves the tenant's replay policy alone.

### Investigate a failed operation

1. Open /observe/friction for repeated failures of the same operation and outcome within one session. A conflict is a failed request even if the server correctly rejected a stale version. This view does not measure service uptime.
2. Follow the session to its help visits and feedback. Use the timestamp on an event to inspect measured stages. The acquisition stage includes both lock waiting and model refresh. The PostgreSQL stage covers persistence as a whole. It does not break down individual SQL statements.
3. Open the feedback item and inspect its suggested check. An unlisted workflow can use the most recent eligible failed action or report in the five minutes before submission. A reviewer should confirm the suggested operation and role. Acceptance stores a contract check. A separate UI test is needed for what users actually see.
4. Set BINNENKERN_RELEASE to a stable build label and compare /observe/releases across deployments. HTML requests also include a fingerprint of the page source and component files, excluding CSS. Add Budgets to the catalog to connect latency and failure targets to the graph. For example, the following entry targets p95 of 150 milliseconds and a failure rate of at most 100 basis points (1%).

```json
{"Budgets":{"action:win_deal":{"P95MS":150,"ErrorBPS":100}}}
```

GET /api/observe accepts view, session, trace, operation and feedback. The dashboard groups up to 3,000 recent matching events and shows up to 100 groups and 200 details. Choose health, performance, logs, traces, sessions, errors, workflows, releases or friction. Workers record delivery attempts and timer outcomes. Audit and business history remain separate.

Administrator MCP discovery includes observe_health, observe_performance, observe_trace, observe_session, observe_errors, observe_release, observe_friction, observe_dependencies, observe_regressions, observe_logs and observe_workflows. Ask /help?mode=observe for the inventory. MCP summaries omit visual frames. For a series of API or MCP calls use an opaque, random per-journey X-BK-Session token of 16–64 letters, digits, underscores or hyphens. Never use a customer identifier, credential or access token. Scope and rotate this identifier at the client. Browsers use a 30-minute HttpOnly cookie. The stored session key is derived from application, tenant, actor and token. It is a correlation hint and conveys no authority.

### Tenant contracts and visual replay

Replay and live viewing start disabled. The defaults below describe a possible Fieldwork support agreement. Apply only on the designated tenant database through its authorized operator. Changing the policy needs no Go restart. Replace the schema for other applications. The application exposes no public settings write endpoint.

```sql
SELECT tenant FROM bk_fieldwork.runtime_version;
SELECT * FROM bk_fieldwork.obs_control;
```

```sql
UPDATE bk_fieldwork.obs_control
SET replay_enabled = true,
    live_enabled = false,
    sample_percent = 25,
    use_seconds = 3600,
    store_seconds = 86400,
    diagnostics_seconds = 604800
WHERE singleton AND EXISTS (
    SELECT 1 FROM bk_fieldwork.runtime_version WHERE tenant = 'north'
)
RETURNING *;
```

| Policy | Operational meaning |
|---|---|
| replay_enabled | Allows opt-in collection and playback. Disabling immediately deletes stored frames for this application. |
| live_enabled | Allows immediate viewing. Otherwise the most recent 60 seconds are withheld, even through the historical endpoint. With a viewing window of 60 seconds or less this leaves no historical playback. |
| sample_percent | Approximate percentage of sessions eligible to share, from 0 to 100. Lowering it clears prior frames conservatively. |
| use_seconds | Maximum frame viewing age in seconds. Shortening the window clamps existing deadlines. Increasing it cannot revive expired frames. |
| store_seconds | Maximum frame retention, from 1 second to 30 days, at least the viewing window. |
| diagnostics_seconds | Separate diagnostic retention, from 60 seconds to 90 days, at least the frame retention. This governs nonvisual events including operation and feedback IDs. |

The recorder reads the contract when the user starts sharing, then checks on ingestion and again during asynchronous persistence. Each viewer fetch rechecks the active policy. Live mode polls every 1.5 seconds. Revocation takes effect for subsequent reads. The supplied player clears its canvas on an empty or denied refresh. Data already delivered to an authorized device cannot be recalled.

Grant Replay=true on a **named administrator** in the trusted identity directory, then load the identities at server startup. The anonymous local editor and the demo password do not get frame access. At an eligible page, choose Share replay and confirm the displayed terms. Sharing ends when the user stops or leaves that document. Open /observe/sessions as the reviewer, choose the session and play, scrub or watch live. The latest 300 eligible interactions are available. Viewer access passes through the privacy access log. Protect the tenant database and backups separately.

The browser draws normalized rectangles and markers for clicks, focus, scroll and other interactions. It never needs to send text, form values, screenshots, raw HTML or key events. This deliberately coarse view cannot show copy, colors, exact layouts or browser timing. Positions and activity patterns can still be sensitive. The server validates types and geometry. Treat browser events as untrusted evidence. Avoid recording sensitive workflows unless this scope fits the tenant agreement.

### Data lifecycle and capacity

The full PostgreSQL server collects operational events even with visual replay off. File mode and the separate read-only server do not produce durable observation events. Set BINNENKERN_DISABLE_OBSERVATION=1 to disable the collector. When collection is disabled or the process is offline, schedule database-side expiry separately if a physical deletion deadline applies.

The writer uses a separate connection, a 1,024-event memory queue and batches of up to 64 or 125 ms. Queue saturation or a failed write can lose events. The dashboard reports drops for this instance. Read paths check expiration directly. The running worker deletes expired rows at startup and approximately every five seconds. A non-time-based privacy erasure conservatively clears the entire application observation window because telemetry holds no customer-record mapping. Audit retention, backups, replicas, PostgreSQL WAL and externally exported data require independent lifecycle policies. Current storage is one indexed table per application. Size, partition and monitor before sustained high-volume deployment.

### Verify the installation

These tests create local, disposable PostgreSQL databases. The contract suite also checks that a second tenant cannot see the first tenant’s recording through the same host router.

```bash
bash tests/observe.sh
node --test tests/replay.test.mjs
bash tests/concurrent.sh
BK_BENCH_OFF=1 bash tests/scale.sh
bash tests/scale.sh
```

## Semantic integrity

Start with the project model. A regular app still needs no build step for HTML edits.

- Relay declares Fixed in the ord_status lifecycle. Each state maps canonical field names to required values. Only an assigned order can carry an escalation. Via still protects the transition itself. The catalog rejects incompatible existing data before publication.
- Fieldwork declares Phase on the task rollup. A win pauses proposals, reopening pauses onboarding and a loss pauses both. The parent governs pending work even if the employee cannot see the parent. An editor may classify a previously unmarked task into its active phase.
- A workflow value such as `$opp_acc_fk.acc_usr_success_fk` follows a checked relationship at creation. Later account changes do not silently transfer an existing assignment. The success policy’s Queue selects pending tasks by assignee. With no assignee, all holders of that policy in the tenant can claim the task. Existing team coverage and explicit record grants still apply. Review that audience before enabling a queue. Acceptance records the actor, transfers the task and consumes its version. Diagnostics flag overdue assignments by role. A designated editor can change the pending assignee. No automatic reassignment happens on expiry.
- A small relation uses an HTML select. Above 80 visible records, the same picker searches up to 25 authorized names or IDs at a time. With JavaScript disabled the fallback takes the numeric record ID. The final mutation still validates the reference.
- `/mcp?focus=orders` narrows discovery to order tools and support functions. This is a convenience filter. The identity, policy and current state govern every invocation. To resolve an explicit question, pass the original text as previous and the chosen answer as query to help_goal. The HTML guide supplies the same choices. No server transcript is required.
- Observe shows the current dependency graph, linked checks and open feedback count for a selected operation. Retention and replay grants continue to control session evidence.
- In examples.json, each Then step runs against the preceding synthetic state with an explicit Role and User. Attach the first actor’s example to a reviewed feedback check. Run the project checks after changing either the model or templates. The binding check covers canonical field names in template expressions. Dynamic string construction still needs rendered tests.

Inspect downstream dependencies and run local scenarios from the project directory.

```bash
go run ./cmd/binnenkern impact opp_amount -app apps/fieldwork
go run ./cmd/binnenkern test -app apps/fieldwork
go run ./cmd/binnenkern doctor -app apps/dispatch
```

### Operating envelopes

With PostgreSQL, a list of up to 20,000 records stays in memory. A longer one stays in the database. A page, a filter, a sort, a search, a count or a sum over it becomes one query with the access rules of the person who asks, and recently used records are cached. Memory and startup time therefore do not grow with the number of records. Long histories of events stay in the database as well.

- `BINNENKERN_KEEP_ROWS`, or `KeepRows` in a deployment, sets the limit per list. `0` keeps nothing in memory. The server decides at each start, so a list that grows past the limit moves out at the next one.
- The first start after a list passes the limit creates its indexes: for links, days, the fields of `Views`, the records of views that the inbox and the reports count, and the texts people search. It also adds up the totals below. With ten million records that took about a minute, and saves on other servers wait or time out in the meantime. Plan that start for a quiet moment.
- Reports and statements over a long list read totals per day. Declare nothing for it: the server finds the sums, groups and dates in `Reports` and `Statements` and keeps a table for each. Triggers in PostgreSQL update it in the same transaction as the record, also when the date sits on a linked record such as the entry of a journal line. Changes in the past, corrections and removed lines are therefore right at once.
- The totals cover every record. A role that sees only some records gets a sum over those records instead, which takes as long as reading them.
- Reports with `Items`, `Ages`, `Weight` or `Remaining`, and views that depend on the day of today, still add up the records themselves.
- `binnenkern -totals check` counts all stored totals again and names what differs. `-totals repair` also corrects them.
- Searching for a part of a word needs the extension `pg_trgm` to be fast. Run `CREATE EXTENSION pg_trgm` in the database before that first start. Without it the results are the same, and each search reads the whole list.
- Templates need no change. `scope`, `where`, `orderBy`, `related`, `len`, `total` and `subtotals` work on both kinds of lists. `top 20 $orders` reads only the first ones. A list that a template walks over is read completely, so narrow it first and show long ones page by page.
- A roster and the check for hours at the same time read only the days they need.
- A resource in `Singles` always stays in memory.
- `Suggestions` compare open records only with those that match them. When more than 20,000 do, the amount and the day have to fit as well.
- `Options.WholeReads` is told about every read of a whole long list and who asked for it. Use it in a test to find the pages that would get slow.
- A change of the definitions reads only the lists that it is about, a page at a time. A new page, role, action or optional field reads no records. [Change the definitions of a large database](#change-the-definitions-of-a-large-database) explains it.
- `verify`, `check` and `doctor` read every record, a page at a time. Their time grows with the database, and their memory hardly does.
- File mode holds everything in memory.

These are medians from one run of the ERP application on a laptop with a local PostgreSQL. Each order brought its invoice, payment, journal entries and lines. All of them belong to eight customers, which is harder than real data. The copies past the first million have no change log. Measure your own data and hardware with `BK_SCALE=40000 go test -run TestScale -v .` in the ERP repository.

| | 1 million records | 10.8 million records |
| --- | --- | --- |
| Startup | 0.3 s | 0.4 s |
| Go heap after startup | 12 MB | 8 MB |
| Database | 1.1 GB | 4.0 GB |
| Edit a field | 2 ms | 2 ms |
| Create an order | 6 ms | 7 ms |
| Order page | 28 ms | 30 ms |
| Order list | 45 ms | 46 ms |
| Find a record by a part of its name | 12 ms | 15 ms |
| Search all fields of a list | 28 ms | 31 ms |
| Trial balance, income statement, balance sheet | 28 ms | 27 ms |
| Stock on a day | 28 ms | 25 ms |
| Asset register | 35 ms | 37 ms |
| Statement of a customer with 50,000 invoices | 63 ms (5,000 invoices) | 0.33 s |
| Ledger account with 800,000 lines | 82 ms (80,000 lines) | 0.38 s |
| Tax return over 800,000 lines | 0.5 s (80,000 lines) | 4.4 s |

The same run opens the list and the first record of every page. The tax return was the only one above half a second. The orders in this data fall on a few days, so the tables of totals are small. With years of trade they have a row per day and group, such as a ledger account.

#### Change the definitions of a large database

`plan` and `migrate` leave long lists in PostgreSQL. They compare the old definitions with the new ones and read only the lists whose records can be wrong or different under the new ones. The other records were checked when they were saved, and nothing about them changed. When the comparison is not certain, all lists are read. Everything is read as it was at one moment, so people can go on working during a plan.

- `-all` looks at every record again, and not only at the lists that change.
- A new required field with a default rewrites every record of its list, and so does a new formula. More than 5,000 changed records do not stay in memory. They wait in temporary tables in PostgreSQL, a part at a time, and one transaction stores them all together with the new definitions.
- Anything that stops the change before that transaction ends leaves the data and the definitions as they were, such as a crash, a lost connection or a full disk. PostgreSQL then drops the temporary tables by itself. There is nothing to repair. Run `migrate` again.
- Keep enough disk free in PostgreSQL. The change needs room for the new records, their history and the log of PostgreSQL. For 120,000 order lines that was about 400 MB, or 3.5 KB for each record.
- The account that runs `plan` or `migrate` needs the right to make temporary tables and views in the database, which PostgreSQL gives everybody unless you took it away.

People can keep working while a change is prepared, which is by far the longest part. `migrate` takes over what they saved in the meantime, and works through only those records and what depends on them. It ends with the same records as when they had saved everything before it began. In the measurement below, thousands of saves during one change all went through, and memory stayed the same.

- People have to wait while the change is stored. Nobody can save then, and lists that get a new column cannot be opened either. With a new formula on 120,000 order lines the longest save took 8 to 11 seconds, and with 1.2 million lines 2 minutes. A page or a save that has to wait longer than about 10 seconds can end with an error, and works again afterwards.
- Some saves cannot be taken over with certainty. Then the preparation starts again, at most twice, and after that `migrate` ends with a conflict and changes nothing. That happens when the change and a person both add a record to the same list, when somebody changes opening hours, a locked period or the rules of a rulebook, and when people save more than 500,000 records during one preparation.
- Taking over goes on while people save, until few of their records are left. One processor took over 100 to 400 records a second. If people and other systems save more than that all the time, the last wait gets longer, so pause large imports first.
- `plan` changes nothing. Run it at any time to see how long the preparation takes.

These figures come from one GitHub machine with four processors, on the ERP application. The time includes opening the database.

| | 1 million records, before | 1 million records | 10.8 million records |
| --- | --- | --- | --- |
| Plan a changed page or an optional field | 77 s, 6.8 GB | 5 s, 0.1 GB | 5 s, 0.1 GB |
| Plan a new rule for the orders | 78 s, 7.2 GB | 25 s, 0.5 GB | 280 s, 0.5 GB |
| Plan a formula on every order line | not done in 20 minutes | 84 s, 0.6 GB | 17 min, 0.6 GB |
| Plan and store that formula | not measured | 91 s, 0.6 GB | 18 min, 0.6 GB |
| Check every record | 33 s, 5.2 GB | 65 s, 1.2 GB | 19 min, 1.1 GB |

The database with a million records has 40,000 orders with 120,000 lines, and the larger one ten times as many. `BK_CHANGE=field go test -run TestDefinitionsAtScale -v .` in the ERP repository repeats a measurement on the database that `TestScale` filled.

File mode writes its complete state file on every save. Use PostgreSQL for more than a few thousand records.

A fleet entry may set MaxResidentRows to a positive business-row count. Zero is unlimited. It counts the records that stay in memory, over all lists of the tenant, and is checked at load and validation. It is not a byte limit. Configure identical budgets across replicas and monitor growth before the limit. A tenant above its limit cannot start. Use the catalog-only reader for bounded API reads, and isolate large writers. Reports and semantic queries can finish on the already authorized in-memory snapshot if a concurrent database commit advances the revision.

For a field replacement, add an optional column, backfill through versioned writes, cut over consumers after verifying the data and roll back to the expanded catalog if necessary. Keep the old column until all consumers and historical workflows have migrated. Physical removal or an in-place rename requires a separate migration. The catalog checks reject incompatible active workflow edits.
