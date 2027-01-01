# What stays the same

An application that works with one version of Binnenkern works with the next one, without a change. The same goes for a program that calls it. This page says what that covers, how it is checked and what happens when something does have to change.

This is a promise about formats and interfaces. Binnenkern is still a preview: there is no paid support, no security certification and no fixed date for fixes.

## What the promise covers

Everything here is **format 1**, which holds from December 31, 2026.

| What you build on | What stays |
| --- | --- |
| `app.json`, `registry.json`, `examples.json`, packages, [add-ons](GUIDE.md#offer-add-ons) and exported definitions | Every name in them, and the kind of value it takes |
| Pages and components | The functions they can call with their arguments, and the `data-` attributes in the [guide](GUIDE.md) that scripts of the framework look for |
| [Drawn pages](GUIDE.md#let-the-framework-draw-the-pages-of-a-list) | The names of the parts and colors that an application can replace, `/drawn.css`, and the files in `pages/_drawn` with `:list` in them |
| The HTTP API of an application | Every address, input and answer that `/openapi.json` describes, conditions in `where`, status codes 403, 404, 409 and 422, and `Idempotency-Key` |
| The tools of `/mcp` | Their names and inputs |
| What the application sends | The names in an event, and the headers and signature that prove where it comes from, see [services](GUIDE.md#let-an-administrator-make-automations) |
| The Go packages `framework` and `calls` | Exported names, their fields, parameters and results |
| The command line | Commands, flags, `BINNENKERN_` variables and the settings files they name |
| Saved data | Records of an earlier version [open in a newer one](GUIDE.md#open-older-data-with-a-new-version) |

New things can appear at any time: a name in a definition, an address, an optional input, a field in an answer, a choice in a list, a method on a type. So write programs that skip what they do not know, name the fields when you fill in a Go struct, and do not count on the order of names in JSON.

These can change in any version:

- The words, looks and HTML of pages that the framework makes itself, and the names of classes in them.
- The text of an error. The status code stays.
- Addresses that `/openapi.json` does not describe, also when the guide mentions them. Only `/openapi.json` itself, `/mcp`, `/client.ts`, `/api/contract`, `/api/fields`, `/api/operations`, `/api/snapshot`, `/api/revision` and `/drawn.css` stay.
- The [list with add-ons of others](GUIDE.md#let-an-administrator-choose-add-ons-of-others): its shape and signatures, its settings with `BINNENKERN_MARKET` and `MarketFile`, the command `market`, `addOnsOfOthers`, and in Go `Market`, `MarketMaker`, `MarketFile`, `MarketKeyMark`, `WriteMarket` and `AddonOrigin`. It is on trial. What a workspace took from a list stays as it is.
- Tables in PostgreSQL that the framework keeps for itself, and anything unexported in Go.
- What the framework does wrong. A fault in what an application may do or who may see something is repaired at once, also when a program relied on it. The release notes then say so.

Going back is not covered. An earlier version can refuse data and definitions that a later one saved.

## The number of the format

`app.json` and a package can say which format they are written in:

```json
{
  "Format": 1,
  "Name": "My books"
}
```

Without the number they are in format 1. A version that does not know a format says so and asks for an update, and does not start with half of the definitions. `x-format` in `/openapi.json` is the newest format that the running version reads.

## When something has to change

1. The new way comes next to the old one. Both work, and nothing has to be done.
2. If the old way really has to go, that is a new format. The release notes say what to change, and a version that reads format 2 also reads format 1 for at least a year after format 2 came out.
3. After that a version can stop reading format 1. It names the format it found and does not guess.

## Check your own application

The API of your application follows from its definitions, so you can break it yourself: take out a field, shorten a text, or ask for one more value. Save what programs can rely on, next to the application:

```sh
go run ./cmd/binnenkern api -app my-app -save my-app/api.txt
```

After a change of the definitions or a new version of Binnenkern, compare:

```sh
go run ./cmd/binnenkern api -app my-app -compare my-app/api.txt
```

| Line starts with | Meaning |
| --- | --- |
| `breaks` | A program written for the saved list can fail. The command exits with 1 |
| `retired` | It went after you announced it, see below |
| `fine` | It is new, or a rule asks for less than before |

`breaks` covers what went or became another kind of value, an input that is needed now, a choice that is no longer taken, a limit that is new or tighter, and a value in an answer that can be empty now. Save the list again after each release, so that what is new counts from then on. In Go, use `Engine.API` and `Engine.CompareAPI`.

The list is made of descriptions. It does not notice that an action does something else under the same name, that a default is another one, or that a role lost a right. For those, write [examples](GUIDE.md#project-decisions-and-their-examples) and save [what every role may do](GUIDE.md#save-what-every-role-may-do). The command reads the files of the application. A workspace has more: fields and lists that an administrator added, and with PostgreSQL the addresses for history and changes. For a report it lists the parts, and not what the numbers mean.

### Announce that something will go

Give the field, action or report a steward with the status `deprecated`:

```json
{
  "Stewards": {
    "field:ord_fax": {"Domain": "sales", "Owner": "Sales team", "Status": "deprecated", "Revision": 1}
  }
}
```

It keeps working. `/openapi.json` and the tools of `/mcp` mark the field as `deprecated`, also where an action asks for it. The first marks actions and reports too, and `/client.ts` warns whoever writes a program. Save the list of the API with that release. When the field goes later, `-compare` calls it `retired`. What you did not announce still breaks, and so does a change to an announced field that is still there.

## How the framework keeps to it

The tests in `framework/stable_test.go` run with all others, before every release.

- `framework/testdata/stable` lists the names in definitions, Go packages, commands, settings files, pages and standard answers, one per line. A line that goes or changes fails the tests. A new one fails them too, until somebody promises it with `BK_SAVE_STABLE=1 go test -run TestStable ./framework`, which takes no line away that still counts.
- Two applications are kept there as they were on the first day: the CRM example with a package and saved records, and the definitions and pages of the [ERP](https://github.com/ckluis/binnenkern-erp). Every version has to open them, give programs the same API and read all their pages, and it shows a selection of those. Nobody updates them. What came into their API since then is in `erp-since.txt`, and stays too. When a rule that asked for less since then goes back to what it was on the first day, the tests do not notice.
- A set of requests to the old CRM checks the names in the answers, the status codes, conditions and the tools.
- Other tests cover events and their signature, `Idempotency-Key` and databases of earlier versions.

A list shows that a name is still there, not that it still means the same. That rests on the old applications, the other tests and review.
