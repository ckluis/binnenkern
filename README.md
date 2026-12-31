# Binnenkern

**Consistency is a form of automation.**

A Go framework for business applications. Describe what a record means, who owns it and which actions change it. The server uses those definitions for HTTP, Help, MCP, workflows and operational diagnostics. The optional web interface uses HTML components and CSS files.

**Preview release** · [Website](https://ckluis.github.io/binnenkern/) · [MIT](LICENSE) · [ERP example](https://github.com/ckluis/binnenkern-erp)

Use fictional data for evaluation. Formats, APIs and the Go interface [stay compatible between versions](docs/STABILITY.md), and tests check that. There is no long-term support. See [security boundaries](SECURITY.md) and [deployment choices](docs/TENANCY.md).

## Operate across customers and countries

[Run a portfolio](docs/FOUNDRY.md) walks through generating resources, reviewing deployments, reporting across products and rolling out catalog actions.

[Operator access](docs/OPERATOR.md) covers the optional fleet desk, temporary support grants, aggregate outcome reporting and automation pauses. [International applications](docs/INTERNATIONAL.md) covers the multilingual catalog, viewer time zones, currency precision, measurement conversion and working calendars.

## Test an outcome

Closing a deal can succeed while the kickoff task has no owner. [Business evaluations](docs/EVALUATIONS.md) show how to catch that gap, compare releases and decide what an agent may do.

```sh
go run ./cmd/binnenkern evals replay -app apps/fieldwork
go run ./cmd/binnenkern evals replay -app apps/dispatch
```

## Run a CRM

From a source checkout with Go 1.25 or later and no Binnenkern environment overrides, run

```sh
go run ./cmd/binnenkern dev -app apps/fieldwork -port 8182
```

Open [the sales pipeline](http://127.0.0.1:8182/app/opportunities). The local demo gives callers editor access. Keep it on loopback. The first Go build may download modules. This preview needs neither PostgreSQL nor a frontend build.

1. Look at [deal 100](http://127.0.0.1:8182/api/opportunities/100) and its stage.
2. Ask [how to close a deal](http://127.0.0.1:8182/help?q=How+do+I+close+a+deal). Compare the win and loss instructions.
3. Move Route optimization to Closed won on the board. Inspect the new onboarding task and the deal version.
4. Edit [company-name.html](apps/fieldwork/components/company-name.html) and save. The change appears in every view that uses it, also in the page you have open.

## Build your own app

Build once in the source checkout. The resulting binary carries the starter and works outside the checkout. Choose a fresh directory name.

```sh
go build -o binnenkern ./cmd/binnenkern
./binnenkern new my-books
./binnenkern test -app my-books
./binnenkern dev -app my-books -port 8188
```

Open [Books](http://127.0.0.1:8188/app/books). Change the markup in `my-books/components/book-card.html` and reload. For a model change, edit `registry.json`, restart file mode and compare the field guide with the API. The PostgreSQL version publishes definitions from a versioned catalog. Local preview data lives under the app’s ignored `.data` directory.

## Decide whether it fits

| Question | Start here |
| --- | --- |
| Which behavior comes from naming? | [Field conventions](docs/GUIDE.md#what-drives-what) and [minimal registry](apps/reading/registry.json) |
| Can an agent preview changes? | [Guided discovery](docs/GUIDE.md#discover-a-running-application) |
| How do I model an order with lines? | [Documents with lines](docs/GUIDE.md#documents-with-lines) |
| Where do I write Go? | [Extension example and boundaries](docs/ARCHITECTURE.md) |
| Can tenants share infrastructure? | [Capacity, timing and measurements](docs/TENANCY.md) |
| How do I migrate or leave? | [Portability](docs/ARCHITECTURE.md#leaving-binnenkern) |
| How do I plan depreciation or a cost over several months? | [Amounts over time](docs/GUIDE.md#lay-an-amount-out-over-time) |
| How do I look up a price by customer, quantity and day? | [Find the price that counts](docs/GUIDE.md#find-the-price-that-counts) |
| How do I invoice in euros and keep books in dollars? | [Amounts in the currency of a customer](docs/GUIDE.md#keep-amounts-in-the-currency-of-a-customer) |
| How do I keep the books of two companies apart, and their customers together? | [Several companies](docs/GUIDE.md#keep-several-companies-in-one-workspace) |
| How do exchange rates arrive by themselves? | [Daily exchange rates](docs/GUIDE.md#let-the-exchange-rates-arrive) |
| How does a company keep its books in euros next to one in dollars? | [Books in another currency](docs/GUIDE.md#give-a-company-books-in-another-currency) |
| How does an order in one company become the purchase in another? | [Companies that sell to each other](docs/GUIDE.md#let-companies-sell-to-each-other) |
| How can a customer add fields of their own? | [Let an administrator add fields](docs/GUIDE.md#let-an-administrator-add-fields) |
| How can a customer add whole lists, or arrange a form? | [Let an administrator add lists](docs/GUIDE.md#let-an-administrator-add-lists) |
| How can an administrator automate work? | [Let an administrator make automations](docs/GUIDE.md#let-an-administrator-make-automations) |
| How do people group a list, with a total per group? | [Let people shape their lists](docs/GUIDE.md#let-people-shape-their-lists) |
| How does a supplier answer without signing in? | [Let somebody answer behind a link](docs/GUIDE.md#let-somebody-answer-behind-a-link) |
| What does somebody see at a wrong or closed address? | [Answer a dead end](docs/GUIDE.md#answer-a-dead-end) |
| How do the pages follow light and dark? | [Follow light and dark](docs/GUIDE.md#follow-light-and-dark) |
| How do I hold orders of a customer over the credit limit? | [Hold records while a total is too high](docs/GUIDE.md#hold-records-while-a-total-is-too-high) |
| How do I compare sales by customer, product or person? | [Compare figures by any subject](docs/GUIDE.md#compare-figures-by-any-subject) |
| How much cash should come in and go out? | [Say how much cash to expect](docs/GUIDE.md#say-how-much-cash-to-expect) |
| Will we reach the goal of this quarter, per person and team? | [Say how a period will end](docs/GUIDE.md#say-how-a-period-will-end) |
| How do I merge a customer who was added twice? | [Make one record of two](docs/GUIDE.md#make-one-record-of-two) |
| How do I take a merge back? | [Make one record of two](docs/GUIDE.md#make-one-record-of-two) |
| How do I give a discount by code? | [Run promotions](docs/GUIDE.md#run-promotions) |
| How do I set targets for sales, next to what was sold? | [Put goals next to the figures](docs/GUIDE.md#put-goals-next-to-the-figures) |
| How do I ask customers how it went? | [Ask customers how it went](docs/GUIDE.md#ask-customers-how-it-went) |
| How do I warn about a budget, or stop at it? | [Keep to a budget](docs/GUIDE.md#keep-to-a-budget) |
| How do I divide freight over goods to the cent? | [Divide an amount over lines](docs/GUIDE.md#divide-an-amount-over-lines) |
| How do people sign in, and who decides that? | [People who sign in](docs/GUIDE.md#people-who-sign-in-with-a-password) |
| Can people sign in with the account of their company? | [Sign in through the company](docs/GUIDE.md#sign-in-through-the-company) |
| Can the directory of a company add and stop people? | [Let the directory of a company keep the people](docs/GUIDE.md#let-the-directory-of-a-company-keep-the-people) |
| Can a company sign up and start without us? | [Let companies sign up](docs/GUIDE.md#let-companies-sign-up) |
| Can customers see their own documents and write to us? | [Let customers sign in](docs/GUIDE.md#let-customers-sign-in) |
| Who may approve which amount? | [Approve up to an amount](docs/GUIDE.md#approve-up-to-an-amount) |
| How do people see only their own records and those of their team? | [People and their manager](docs/GUIDE.md#people-and-their-manager) |
| How does each team get its own steps, and new work a place to wait? | [Steps per team](docs/GUIDE.md#give-every-team-its-own-steps) and [private teams](docs/GUIDE.md#keep-a-team-private) |
| How do people talk in channels and direct messages, and share records there? | [Channels and direct messages](docs/GUIDE.md#channels-and-direct-messages) |
| How do several people write one text, comment on it and publish it? | [Write a text together](docs/GUIDE.md#write-a-text-together) |
| How do people draw together on a canvas? | [Draw together on a canvas](docs/GUIDE.md#draw-together-on-a-canvas) |
| How do people call each other and show their screens? | [Call each other](docs/GUIDE.md#call-each-other) |
| How do I add an assistant that asks before it changes anything? | [Add an assistant](docs/GUIDE.md#add-an-assistant) |
| How do I give people and teams a mailbox? | [Give people and teams a mailbox](docs/GUIDE.md#give-people-and-teams-a-mailbox) |
| How do people connect their mailbox at Google or Microsoft? | [Sign in with Google or Microsoft](docs/GUIDE.md#sign-in-with-google-or-microsoft) |
| How do I keep a mailbox the same as the one at a mail provider? | [Keep both sides the same](docs/GUIDE.md#keep-both-sides-the-same) |
| How do I add a calendar with invitations and free times? | [Keep a calendar](docs/GUIDE.md#keep-a-calendar) |
| How can people outside choose a time with us? | [Let people outside choose a time](docs/GUIDE.md#let-people-outside-choose-a-time) |
| Who may rename a channel or change a team? | [Say who looks after a record](docs/GUIDE.md#say-who-looks-after-a-record) |
| How does an open page show changes at once? | [Show changes at once](docs/GUIDE.md#show-changes-at-once) |
| How do records block each other, or hang below each other? | [Relations](docs/GUIDE.md#relate-records-to-each-other) and [trees](docs/GUIDE.md#put-records-below-each-other) |
| How do I plan work in cycles of two weeks? | [Periods that repeat](docs/GUIDE.md#work-in-periods-that-repeat) |
| How do people change many records with one key? | [One letter](docs/GUIDE.md#change-records-with-one-letter) |
| How do I count days off and balances that build up? | [Days in a row](docs/GUIDE.md#days-in-a-row) and [balances](docs/GUIDE.md#balances-that-build-up) |
| Can users write their own calculation rules? | [Rules that users write](docs/GUIDE.md#rules-that-users-write) |
| How do I follow batches and serial numbers? | [Numbers, scanning and checks](docs/GUIDE.md#follow-batches-and-serial-numbers) |
| How do I build a till or another fast entry screen? | [Enter lines fast](docs/GUIDE.md#enter-lines-fast) |
| How does a page go on when the connection is down? | [Go on without a connection](docs/GUIDE.md#go-on-without-a-connection) |
| Will my app and its API work with the next version? | [What stays the same](docs/STABILITY.md) |
| How do I notice that a change breaks programs of others? | [Check your own application](docs/STABILITY.md#check-your-own-application) |
| How do I notice when a role gains a permission? | [Save what every role may do](docs/GUIDE.md#save-what-every-role-may-do) |
| Do my tests notice a wrong rule? | [Make deliberate mistakes](docs/GUIDE.md#make-deliberate-mistakes) |
| How do I print an invoice? | [Print documents](docs/GUIDE.md#print-documents) |
| How do I import a CSV file? | [Import CSV files](docs/GUIDE.md#import-csv-files) |
| What does the server record? | [Observe](docs/GUIDE.md#observe) |
| How do I contribute or reproduce tests? | [Contributing](CONTRIBUTING.md) and [test map](tests/VERIFICATION.md) |

[Full developer and operations guide](docs/GUIDE.md) · [Website](https://ckluis.github.io/binnenkern/) · [Architecture](https://ckluis.github.io/binnenkern/architecture/) · [Release refresh](docs/GUIDE.md#release-checklist-for-the-project-index)

## What is in this repository

| Folder | Contents |
| --- | --- |
| `framework/` | The Go package: catalog, HTTP, HTML, Help, MCP, workflows, reports and PostgreSQL storage |
| `cmd/` | The `binnenkern` command and the change-feed `mirror` |
| `apps/` | Three example apps: Fieldwork (CRM), Relay in `dispatch` (field service) and Reading Room, the starter |
| `docs/` | Guides for developers and operators |
| `tests/` | Release checks and PostgreSQL suites |
| `site/` | The website: the front page, the architecture page and the interactive tour |

A larger example lives in [binnenkern-erp](https://github.com/ckluis/binnenkern-erp). It exists to find what the framework still lacks.
