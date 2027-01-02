# Binnenkern

**Consistency is a form of automation.**

A Go framework for business applications. Describe what a record means, who owns it and which actions change it. The server uses those definitions for HTTP, Help, MCP, workflows and operational diagnostics. The optional web interface uses HTML components and CSS files.

Roles, approvals, an inbox, history, help and an API come along. The framework also has sign-in, chat and calls, mailboxes, a calendar, a customer portal, automations, reports, an assistant and a database for every customer. You turn on what your app needs.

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

Every line leads to the page that answers it.

### Start

| Question | Start here |
| --- | --- |
| Which behavior comes from naming? | [Field conventions](docs/GUIDE.md#what-drives-what) and [minimal registry](apps/reading/registry.json) |
| Can an agent preview changes? | [Guided discovery](docs/GUIDE.md#discover-a-running-application) |
| Where do I write Go? | [Extension example and boundaries](docs/ARCHITECTURE.md) |
| How do I migrate or leave? | [Portability](docs/ARCHITECTURE.md#leaving-binnenkern) |
| How do I contribute or reproduce tests? | [Contributing](CONTRIBUTING.md) and [test map](tests/VERIFICATION.md) |

### Model the business

| Question | Start here |
| --- | --- |
| How do I model an order with lines? | [Documents with lines](docs/GUIDE.md#documents-with-lines) |
| How do I merge a customer who was added twice, or take that back? | [Make one record of two](docs/GUIDE.md#make-one-record-of-two) |
| How do I warn of a duplicate while somebody types? | [Warn of a duplicate](docs/GUIDE.md#warn-of-a-duplicate-while-somebody-writes-it-down) |
| How do records block each other, or hang below each other? | [Relations](docs/GUIDE.md#relate-records-to-each-other) and [trees](docs/GUIDE.md#put-records-below-each-other) |
| How do I count days off and balances that build up? | [Days in a row](docs/GUIDE.md#days-in-a-row) and [balances](docs/GUIDE.md#balances-that-build-up) |
| How do I follow batches and serial numbers? | [Numbers, scanning and checks](docs/GUIDE.md#follow-batches-and-serial-numbers) |
| How do I stop a deal or an order until something is filled in? | [Ask why before a record changes state](docs/GUIDE.md#ask-why-before-a-record-changes-state) |
| How do I bill by the month, or by what somebody uses? | [Bill an agreement](docs/GUIDE.md#bill-an-agreement-by-the-period-and-by-use) |
| How do I give sizes and colors, and boxes and pieces? | [One record per combination](docs/GUIDE.md#make-one-record-per-combination) and [units](docs/GUIDE.md#count-in-boxes-and-in-pieces) |
| How do I list the parts of a product, and the parts of those? | [Things made of other things](docs/GUIDE.md#work-with-things-made-of-other-things) |
| How do I plan shifts, courses and the hours of people? | [How busy people are](docs/GUIDE.md#say-how-busy-people-are) and [a place in a course](docs/GUIDE.md#let-people-wait-for-a-place) |
| How do people write or clock their hours? | [A week at once](docs/GUIDE.md#enter-a-week-at-once) and [one clock for several people](docs/GUIDE.md#one-clock-for-several-people) |
| How do I recall a batch with everything made from it? | [Batches and serial numbers](docs/GUIDE.md#follow-batches-and-serial-numbers) |
| How do I plan what to make, and when? | [Plan what to make and buy](docs/GUIDE.md#plan-what-to-make-and-buy) and [hours of a day](docs/GUIDE.md#fit-work-into-the-hours-of-a-day) |
| How do I answer customers within the promised time? | [Measure time against a promise](docs/GUIDE.md#measure-time-against-a-promise) |

### Money

| Question | Start here |
| --- | --- |
| How do I plan depreciation or a cost over several months? | [Amounts over time](docs/GUIDE.md#lay-an-amount-out-over-time) |
| How do I look up a price by customer, quantity and day? | [Find the price that counts](docs/GUIDE.md#find-the-price-that-counts) |
| How do I invoice in euros and keep books in dollars? | [Amounts in the currency of a customer](docs/GUIDE.md#keep-amounts-in-the-currency-of-a-customer) |
| How do I keep the books of two companies apart, and their customers together? | [Several companies](docs/GUIDE.md#keep-several-companies-in-one-workspace) |
| How do exchange rates arrive by themselves? | [Daily exchange rates](docs/GUIDE.md#let-the-exchange-rates-arrive) |
| How does a company keep its books in euros next to one in dollars? | [Books in another currency](docs/GUIDE.md#give-a-company-books-in-another-currency) |
| How does an order in one company become the purchase in another? | [Companies that sell to each other](docs/GUIDE.md#let-companies-sell-to-each-other) |
| How do I hold orders of a customer over the credit limit? | [Hold records while a total is too high](docs/GUIDE.md#hold-records-while-a-total-is-too-high) |
| How do I compare sales by customer, product or person? | [Compare figures by any subject](docs/GUIDE.md#compare-figures-by-any-subject) |
| How much cash should come in and go out? | [Say how much cash to expect](docs/GUIDE.md#say-how-much-cash-to-expect) |
| Will we reach the goal of this quarter, per person and team? | [Say how a period will end](docs/GUIDE.md#say-how-a-period-will-end) |
| How do I give more discount to who buys more? | [Run promotions](docs/GUIDE.md#run-promotions) |
| How do I sell products together for one price? | [Sell bundles](docs/GUIDE.md#sell-bundles) |
| How do I give a discount by code? | [Run promotions](docs/GUIDE.md#run-promotions) |
| How do I set targets for sales, next to what was sold? | [Put goals next to the figures](docs/GUIDE.md#put-goals-next-to-the-figures) |
| How do I warn about a budget, or stop at it? | [Keep to a budget](docs/GUIDE.md#keep-to-a-budget) |
| What does each part of the business earn and cost? | [Say what booked amounts belong to](docs/GUIDE.md#say-what-booked-amounts-belong-to) |
| How do I close a month? | [Close a period](docs/GUIDE.md#close-a-period) |
| What does a customer owe, and since when? | [A running account](docs/GUIDE.md#keep-a-running-account) and [report by age](docs/GUIDE.md#report-by-age) |
| How do I divide freight over goods to the cent? | [Divide an amount over lines](docs/GUIDE.md#divide-an-amount-over-lines) |

### Customers and people outside

| Question | Start here |
| --- | --- |
| How does a supplier answer without signing in? | [Let somebody answer behind a link](docs/GUIDE.md#let-somebody-answer-behind-a-link) |
| How do I ask customers how it went? | [Ask customers how it went](docs/GUIDE.md#ask-customers-how-it-went) |
| Can customers see their own documents and write to us? | [Let customers sign in](docs/GUIDE.md#let-customers-sign-in) |
| How can people outside choose a time with us? | [Let people outside choose a time](docs/GUIDE.md#let-people-outside-choose-a-time) |
| Can customers pay an invoice online? | [Let customers pay online](docs/GUIDE.md#let-customers-pay-online) |
| Can customers order by themselves? | [Let customers order](docs/GUIDE.md#let-customers-order) |
| How do I take in a form from a website? | [Take in forms](docs/GUIDE.md#take-in-forms-from-a-website) |
| How does an email from a customer become a record? | [Take in email](docs/GUIDE.md#take-in-email) |
| How do I email everybody on a list, with a link to stop? | [Emails to a list](docs/GUIDE.md#send-emails-to-everybody-on-a-list) |

### People working together

| Question | Start here |
| --- | --- |
| How do people talk in channels and direct messages, and share records there? | [Channels and direct messages](docs/GUIDE.md#channels-and-direct-messages) |
| How do several people write one text, comment on it and publish it? | [Write a text together](docs/GUIDE.md#write-a-text-together) |
| How do people draw together on a canvas? | [Draw together on a canvas](docs/GUIDE.md#draw-together-on-a-canvas) |
| How do people call each other and show their screens? | [Call each other](docs/GUIDE.md#call-each-other) |
| How do I add an assistant that asks before it changes anything? | [Add an assistant](docs/GUIDE.md#add-an-assistant) |
| How do I give people and teams a mailbox? | [Give people and teams a mailbox](docs/GUIDE.md#give-people-and-teams-a-mailbox) |
| How do people connect their mailbox at Google or Microsoft? | [Sign in with Google or Microsoft](docs/GUIDE.md#sign-in-with-google-or-microsoft) |
| How do I keep a mailbox the same as the one at a mail provider? | [Keep both sides the same](docs/GUIDE.md#keep-both-sides-the-same) |
| How do I add a calendar with invitations and free times? | [Keep a calendar](docs/GUIDE.md#keep-a-calendar) |
| How do I plan work in cycles of two weeks? | [Periods that repeat](docs/GUIDE.md#work-in-periods-that-repeat) |
| How do guests join a call, and who may record it? | [Guests](docs/GUIDE.md#let-guests-into-a-call) and [recordings](docs/GUIDE.md#record-calls) |
| How do people talk about a record and mention each other? | [Let people talk about a record](docs/GUIDE.md#let-people-talk-about-a-record) |
| How do files and emails stay with a record? | [Files](docs/GUIDE.md#keep-files-with-a-record) and [emails](docs/GUIDE.md#send-emails-about-a-record) |
| What waits for somebody today? | [Show people what waits for them](docs/GUIDE.md#show-people-what-waits-for-them) |

### Screens

| Question | Start here |
| --- | --- |
| How do people group a list, with a total per group? | [Let people shape their lists](docs/GUIDE.md#let-people-shape-their-lists) |
| What does somebody see at a wrong or closed address? | [Answer a dead end](docs/GUIDE.md#answer-a-dead-end) |
| How do the pages follow light and dark? | [Follow light and dark](docs/GUIDE.md#follow-light-and-dark) |
| How does an open page show changes at once? | [Show changes at once](docs/GUIDE.md#show-changes-at-once) |
| How do people change many records with one key? | [One letter](docs/GUIDE.md#change-records-with-one-letter) |
| How do I build a till or another fast entry screen? | [Enter lines fast](docs/GUIDE.md#enter-lines-fast) |
| How does a page go on when the connection is down? | [Go on without a connection](docs/GUIDE.md#go-on-without-a-connection) |
| How do I print an invoice, and who arranges what is on it? | [Print documents](docs/GUIDE.md#print-documents) |
| How do I import a CSV file? | [Import CSV files](docs/GUIDE.md#import-csv-files) |
| Can the framework draw the pages of a list? | [Pages with every button](docs/GUIDE.md#let-the-framework-draw-the-pages-of-a-list) |
| How do people arrange their own pages? | [Let people arrange pages](docs/GUIDE.md#let-people-arrange-pages) |
| How do people build reports and dashboards? | [Reports and dashboards](docs/GUIDE.md#let-people-build-reports-and-dashboards) |
| How do I draw a plan over time, and see what decides the end? | [Put records on a timeline](docs/GUIDE.md#put-records-on-a-timeline) |
| How does the app speak more than one language, also from right to left? | [Languages](docs/GUIDE.md#speak-more-than-one-language) and [right to left](docs/GUIDE.md#languages-that-run-from-right-to-left) |
| Whose clock counts? | [Let people choose the time zone](docs/GUIDE.md#let-people-choose-the-time-zone) |
| Who changed what, across all records? | [Look through the changes](docs/GUIDE.md#look-through-the-changes-of-all-records) |
| How does somebody take back a change? | [Take a change back](docs/GUIDE.md#take-a-change-back) |
| How do people change a value without a form? | [Let people edit where they read](docs/GUIDE.md#let-people-edit-where-they-read) |
| How do people work with the keyboard? | [Commands and keys](docs/GUIDE.md#commands-and-keys) |
| How do people scan a code with a phone? | [Scan codes](docs/GUIDE.md#scan-codes) |

### What an administrator can change

| Question | Start here |
| --- | --- |
| How can a customer add fields of their own? | [Let an administrator add fields](docs/GUIDE.md#let-an-administrator-add-fields) |
| How can a customer add whole lists, or arrange a form? | [Let an administrator add lists](docs/GUIDE.md#let-an-administrator-add-lists) |
| How can an administrator automate work? | [Let an administrator make automations](docs/GUIDE.md#let-an-administrator-make-automations) |
| Can users write their own calculation rules? | [Rules that users write](docs/GUIDE.md#rules-that-users-write) |
| How can an administrator refuse a record that misses something? | [Rules for saving](docs/GUIDE.md#let-an-administrator-refuse-a-record) |
| How do I offer lists and fields that are ready to use? | [Offer add-ons](docs/GUIDE.md#offer-add-ons) and [add-ons of others](docs/GUIDE.md#let-an-administrator-choose-add-ons-of-others) |
| Can an administrator correct a translation? | [Let an administrator translate](docs/GUIDE.md#let-an-administrator-translate) |

### Who gets in, and what they see

| Question | Start here |
| --- | --- |
| How do people sign in, and who lets them in? | [People who sign in](docs/GUIDE.md#people-who-sign-in-with-a-password) |
| Can people sign in with the account of their company? | [Sign in through the company](docs/GUIDE.md#sign-in-through-the-company) |
| Can the directory of a company add and stop people? | [Let the directory of a company keep the people](docs/GUIDE.md#let-the-directory-of-a-company-keep-the-people) |
| Who may approve which amount? | [Approve up to an amount](docs/GUIDE.md#approve-up-to-an-amount) |
| How do people see only their own records and those of their team? | [People and their manager](docs/GUIDE.md#people-and-their-manager) |
| How does each team get its own steps, and a list of new work? | [Steps per team](docs/GUIDE.md#give-every-team-its-own-steps) and [private teams](docs/GUIDE.md#keep-a-team-private) |
| Who may rename a channel or change a team? | [Say who looks after a record](docs/GUIDE.md#say-who-looks-after-a-record) |
| How do I forget a person? | [Forget a person](docs/GUIDE.md#forget-a-person) |

### Run it for many companies

| Question | Start here |
| --- | --- |
| Can tenants share infrastructure? | [Capacity, timing and measurements](docs/TENANCY.md) |
| Can a company sign up and start without us? | [Let companies sign up](docs/GUIDE.md#let-companies-sign-up) |
| How do I see whether every workspace is doing well? | [Health of workspaces](docs/OPERATOR.md#see-the-health-of-every-workspace) |
| How does support look along, with permission? | [Support looks at a workspace](docs/GUIDE.md#support-looks-at-a-workspace) |
| What happens when many people save at once? | [Many people who save at once](docs/GUIDE.md#many-people-who-save-at-once) |

### Check and operate

| Question | Start here |
| --- | --- |
| Will my app and its API work with the next version? | [What stays the same](docs/STABILITY.md) |
| How do I notice that a change breaks programs of others? | [Check your own application](docs/STABILITY.md#check-your-own-application) |
| How do I notice a change in the API of my own app? | [Keep the API the same](docs/GUIDE.md#keep-the-api-of-your-application-the-same) |
| How do I open data of an older version? | [Open older data](docs/GUIDE.md#open-older-data-with-a-new-version) |
| How do I notice when a role gains a permission? | [Save what every role may do](docs/GUIDE.md#save-what-every-role-may-do) |
| Do my tests notice a wrong rule? | [Make deliberate mistakes](docs/GUIDE.md#make-deliberate-mistakes) |
| What does the server record? | [Observe](docs/GUIDE.md#observe) |
| How do I run work on a date or a schedule? | [Dates and schedules](docs/GUIDE.md#run-work-on-a-date-or-a-schedule) |

[Full developer and operations guide](docs/GUIDE.md) · [Website](https://ckluis.github.io/binnenkern/) · [Architecture](https://ckluis.github.io/binnenkern/architecture/) · [Release refresh](docs/GUIDE.md#release-checklist-for-the-project-index)

## What is in this repository

| Folder | Contents |
| --- | --- |
| `framework/` | The Go package: catalog, HTTP, HTML, Help, MCP, workflows, reports and PostgreSQL storage |
| `calls/` | Sound, cameras and shared screens, passed on by your own server |
| `cmd/` | The `binnenkern` command and the change-feed `mirror` |
| `apps/` | Three example apps: Fieldwork (CRM), Relay in `dispatch` (field service) and Reading Room, the starter |
| `docs/` | Guides for developers and operators |
| `tests/` | Release checks and PostgreSQL suites |
| `site/` | The website: the front page, the architecture page and the interactive tour |

A larger example lives in [binnenkern-erp](https://github.com/ckluis/binnenkern-erp). It exists to find what the framework still lacks.
