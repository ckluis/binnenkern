# International applications

Fieldwork and Relay include catalog entries for en-US, en-GB, nl-NL, fr-FR and de-DE. The translated examples cover selected navigation, labels, choices and workflow questions. English remains the fallback for untranslated text. Text entered by a customer is preserved.

## Resolve a viewer

A configured identity preference wins over a supported Accept-Language match, followed by the tenant catalog Defaults and the built-in English fallback. Set Preferences on a named identity, for example

```json
{"Preferences":{"Locale":"nl-NL","Zone":"Europe/Amsterdam","Measures":"metric"}}
```

The same keys can appear in Defaults in the application catalog. Use US or metric for Measures. The business TimeZone and FiscalStart remain independent. Viewer zones change the displayed day for timestamps. Date-only values keep their calendar day. Use a valid IANA location. Business time defaults to UTC. Inspect the result using GET /api/context, /help?mode=context, the MCP tool execution_context or the guide response on the application server.

The CLI uses the same MCP tools. BINNENKERN_LOCALE supplies the preferred language, subject to the configured identity.

```sh
BINNENKERN_LOCALE=nl-NL go run ./cmd/binnenkern context -app apps/fieldwork
BINNENKERN_LOCALE=nl-NL go run ./cmd/binnenkern ask "Hoe sluit ik een deal af?" -app apps/fieldwork
go run ./cmd/binnenkern convert 1 lb kg -app apps/dispatch
```

On an unauthenticated local demo using fictional records, try

```sh
curl -fsS -H 'Accept-Language: nl-NL' http://127.0.0.1:8182/api/context
curl -fsSG -H 'Accept-Language: nl-NL' --data-urlencode 'mode=goal' --data-urlencode 'q=Hoe sluit ik een deal af?' http://127.0.0.1:8182/help
```

Regions define Language, Direction and a supported date format. With Direction `rtl` the whole layout mirrors, see "Languages that run from right to left" in GUIDE.md. Translations are keyed first by language and then by field, tool, choice or authored phrase. Labels, descriptions, terms, administrator answers and scoped answers are separate. A translated topic still passes the original permission checks.

```html
<h2>{{tr "Opportunities" "Opportunities"}}</h2>
<data>{{opp_amount}}</data>
<time datetime="{{opp_closeDate}}">{{date .opp_closeDate}}</time>
<strong>{{show "opp_amount" .Total}}</strong>
```

Changing a viewer locale affects presentation only. Numbers and dates on the wire use canonical formats. Store translated copy in the active catalog. Use app.json for bootstrap and the normal versioned catalog process for deployments. Query kern.translation_trn, kern.calendar_cal and kern.exchange_rate_xrt in PostgreSQL.

## Money and measurements

Declare one unit per numeric field. Currency codes use the ISO currency precision supported by Go's x/text library. Currency amounts on record fields are nonnegative, constrained to the supported minor-unit range. Record APIs still use JSON numbers and float64. Collection reports accumulate integer minor units in memory or PostgreSQL numeric values and provide exactTotal and exactWeighted for currencies. Derived metrics reject incompatible operand units. For a variable transaction currency, use a required enum of currency codes on the same resource and bind the amount to it. A minimal pair of field declarations follows.

```json
[
  {"name":"bok_currency","type":"string","enum":["EUR","JPY"],"label":"Currency","description":"Transaction currency."},
  {"name":"bok_price","type":"number","currencyField":"bok_currency","label":"Price","description":"Transaction price."}
]
```

The generated data tag uses the row currency. Static report sums and generic HTML totals are refused for this field. Use POST /query or semantic_query with the paired code as the grouping key.

```json
{"from":"books","sum":"bok_price","group":"bok_currency"}
```

To copy, convert and compare such amounts, and to keep their value in the books, see [Keep amounts in the currency of a customer](GUIDE.md#keep-amounts-in-the-currency-of-a-customer). Platform subscription billing remains USD.

POST /api/measure and the MCP tool convert_measure take decimal strings. Supported units include kg, g, lb, oz, m, km, mi, ft, C, F, K, L, galUS, galUK, hours, min and s. US presentation converts selected metric fields. An explicit conversion works independently of viewer defaults. The calculation uses rational arithmetic. Quantity results round to nine fractional digits and currency results round to the target minor unit, with ties away from zero.

```sh
curl -fsS -H 'Content-Type: application/json' -d '{"value":"1","from":"lb","to":"kg"}' http://127.0.0.1:8182/api/measure
```

To enable FX, publish a rate with an approved source and the exact direction and day. The sample below is fictional. These rates in the catalog arrive by hand. An application that keeps rates as records can get them from the European Central Bank every working day, see [Let the exchange rates arrive](GUIDE.md#let-the-exchange-rates-arrive). Conversion returns the rate key, source, date, factor and catalog version. Save this evidence with any downstream financial decision. No rate is inferred when the pair or date is missing.

```json
{
  "AccountingCurrency":"USD",
  "ExchangeRates":{
    "example":{"From":"EUR","To":"USD","Date":"2026-12-01","Factor":"1.025","Source":"fictional"}
  },
  "Calendars":{
    "support":{"Zone":"America/New_York","Open":9,"Close":17,"Days":[1,2,3,4,5],"Holidays":["2026-03-09"]}
  }
}
```

## Working time

Add Calendar to a workflow delay step, for example

```json
{"Action":"escalate","After":14400,"Calendar":"support"}
```

After counts elapsed seconds within local opening windows. The calendar supports one whole-hour interval per working day, Sunday 0 through Saturday 6 and explicit holiday dates. Endpoints use Go time zone rules. Avoid a shift boundary in a repeated or skipped local hour. The search horizon is ten years. Without Calendar the delay uses elapsed seconds continuously. Due instants persist in UTC. Changing a referenced calendar changes the workflow definition digest.

Test the examples and the generated website data with

```sh
go test -count=1 -run 'TestRegionalContext|TestLandingRelease' ./framework ./tests
```
