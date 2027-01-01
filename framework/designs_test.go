package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

const designedOrder = `<header data-letterhead data-rule><div data-company><strong data-piece="firm" data-title="Firm">Fine &amp; Co</strong></div><div data-align="right"><h1>Order</h1><p>{{.number}}</p></div></header>
<p data-piece="note" data-title="Note">First<br>second</p>
<h3>Goods</h3><table data-piece="lines" data-title="Lines" data-kept><thead><tr><th data-piece="what" data-kept>What</th><th data-piece="many" class="num">Many</th><th data-piece="price" class="num">Price</th></tr></thead><tbody>{{range lines "order_lines" .id}}<tr><td>{{.sol_name}}</td><td class="num">{{plain .sol_quantity}}</td><td class="num">{{plain .sol_price}}</td></tr>{{end}}</tbody></table>
{{if eq .route "orders"}}<dl><dt data-piece="date">Date</dt><dd>day</dd> <dt data-piece="by">{{label "Made by"}}</dt><dd>person</dd></dl>{{else}}<p data-piece="other">Other</p>{{end}}
<section data-piece="thanks"><h2>Thanks</h2><p>Until next time</p></section><footer>For {{.sor_name}}</footer>`

// An administrator decides what stands on paper, in a browser and in a PDF.
// Set BK_LINES_TEST_DATABASE to repeat it on PostgreSQL.
func TestPrintDesigns(t *testing.T) {
	db := os.Getenv("BK_LINES_TEST_DATABASE")
	o := bk.Options{Dir: quoting(t, func(app map[string]any) {
		app["OwnFields"] = map[string]any{"Resources": []string{"orders"}, "Links": []string{}}
		app["Policies"].(map[string]any)["seller"].(map[string]any)["Hidden"] = map[string]any{"orders": []string{"sor_date"}}
	}), DatabaseURL: db, InitDatabase: db != ""}
	if db == "" {
		o.File = filepath.Join(t.TempDir(), "store.json")
	}
	if e := os.WriteFile(filepath.Join(o.Dir, "components", "order-print.html"), []byte(designedOrder), 0o600); e != nil {
		t.Fatal(e)
	}
	o.Identities = []bk.Identity{{Login: "ben", User: 2, Role: "seller", Secret: "ben"}, {Login: "admin", User: 1, Role: "admin", Secret: "admin"}}
	a := open(t, o)
	a.token = "admin"
	a.do("POST", "/api/orders", `{"sor_name":"<b>Desk</b>","sor_date":"2026-02-01","sor_usr_fk":2,"order_lines":[{"sol_prd_fk":2,"sol_quantity":3,"sol_price":50}]}`, 200)
	space := regexp.MustCompile(`\s+`)
	paper := func(path string) string {
		t.Helper()
		return space.ReplaceAllString(a.get(path), " ")
	}
	inOrder := func(text string, parts ...string) {
		t.Helper()
		at := 0
		for _, p := range parts {
			i := strings.Index(text[at:], p)
			if i < 0 {
				t.Fatalf("%q is not there, or not in this order, in %s", p, text)
			}
			at += i + len(p)
		}
	}
	plain := paper("/print/orders/1")
	save := func(route, design string, status int) string {
		t.Helper()
		return a.do("POST", "/api/print-designs", fmt.Sprintf(`{"op":"save","resource":%q,"design":%s}`, route, design), status)
	}

	// The page of an administrator knows the pieces without a record.
	var is struct {
		Changed bool
		Groups  []struct {
			Kind, About string
			Items       []struct {
				Name, Title string
				Named, Kept bool
				Shown, Own  bool
				Words, Text string
			}
		}
	}
	read := func() string {
		t.Helper()
		is.Groups = nil
		if e := json.Unmarshal([]byte(a.get("/api/print-designs?resource=orders")), &is); e != nil {
			t.Fatal(e)
		}
		out := ""
		for _, g := range is.Groups {
			out += g.Kind + g.About + ":"
			for _, x := range g.Items {
				out += " " + x.Title + x.Words
				if x.Named {
					out += "*"
				}
				if x.Kept {
					out += "!"
				}
			}
			out += "; "
		}
		return out
	}
	if got, want := read(), "part: Note Lines! Thanks*; head: Firm; columnGoods: What*! Many* Price*; fact: Date* Made by*; "; got != want || is.Changed {
		t.Fatalf("the pieces are %s", got)
	}

	// What is wrong stays out, and nothing changes.
	for design, want := range map[string]string{
		`{"hidden":["lines"]}`:                        "not complete without Lines",
		`{"ink":"red"}`:                               "choose a color",
		`{"ink":"#ffff00"}`:                           "hard to read",
		`{"size":"huge"}`:                             "choose one of the looks",
		`{"texts":{"note":"x"}}`:                      "text1, text2",
		`{"texts":{"text1":"{nothing}"}}`:             "there is no field nothing",
		`{"title":"Заказ"}`:                           "",
		`{"title":"a\u0000b"}`:                        "letters, numbers and signs",
		`{"foot":"` + strings.Repeat("a", 201) + `"}`: "at most 200",
		`{"color":"#000000"}`:                         "a design has a title",
	} {
		has(t, save("orders", design, 422), want)
	}
	save("nothing", `{}`, 422)
	has(t, save("orders", `{"names":{"what":"What"},"order":["firm","note","lines","what","many","price"]}`, 200), `"changed":false`)
	if paper("/print/orders/1") != plain {
		t.Fatal("a design that says nothing changes the paper")
	}

	// Pieces go elsewhere, away, or get other words. What is typed is text.
	save("orders", `{"title":"Order <form>","order":["thanks","text1","lines","note","price","what","by","date"],"hidden":["many"],"names":{"what":"Goods & work","thanks":"Bye","by":"Seller","text1":"Hello"},"texts":{"text1":"<i>{number}</i> of {date}\nby {sor_usr_fk}","text2":" "},"foot":"Foot \"} text","ink":"#1D4E89","head":"turned","size":"large"}`, 200)
	page := paper("/print/orders/1")
	inOrder(page, `/print.css?paper=Letter&amp;for=orders`, "<header", "<h1>Order &lt;form&gt;</h1>", `data-align="right"><strong`, "Fine &amp; Co", "</header>",
		"<h2>Bye</h2>", "<h3>Goods</h3>", "<h2>Hello</h2>", "&lt;i&gt;SOR-1&lt;/i&gt; of Jan 5, 2026 by Ben", "Price", "Goods &amp; work", "<td class=\"num\">150</td><td>", "Seller", "person", "Date", "day", "First<br>second")
	without(t, page, "Many", "<form>", "Thanks<")
	has(t, a.get("/print.css?paper=Letter&for=orders"), "--ink:#1d4e89", "font-size:11pt", `content:"Foot \22 \7d  text"`)
	without(t, a.get("/print.css?paper=Letter&for=nothing"), "--ink:")
	pdf := a.get("/print/orders/1?pdf=1")
	has(t, pdf, "%PDF-1.4")

	// A role prints the same paper, and a field that is closed to it is empty.
	a.token = "ben"
	has(t, paper("/print/orders/1"), "&lt;i&gt;SOR-1&lt;/i&gt; of by Ben", "Goods &amp; work")
	for _, body := range []string{`{"op":"save","resource":"orders","design":{}}`, `{"op":"preview","resource":"orders","design":{}}`} {
		a.do("POST", "/api/print-designs", body, 403)
	}
	a.do("GET", "/api/print-designs?resource=orders", "", 403)
	a.token = "admin"

	// The page shows it with the words that people know.
	if got, want := read(), "part: ThanksBye* Hello* Lines! Note; head: Firm; columnGoods: Price* WhatGoods & work*! Many*; fact: Made bySeller* Date*; "; got != want || !is.Changed {
		t.Fatalf("the pieces are %s", got)
	}
	has(t, a.get("/api/print-designs?resource=orders"), `\u003ci\u003e{Number}\u003c/i\u003e of {Date}`)

	// A look before saving changes nothing.
	seen := a.do("POST", "/api/print-designs", `{"op":"preview","resource":"orders","design":{"title":"Trial","paper":"A4"}}`, 200)
	has(t, seen, "Trial", `:host{--paper:210mm}`, `"number":"SOR-2"`)
	has(t, a.do("POST", "/api/print-designs", `{"op":"preview","resource":"all","on":"orders","design":{"ink":"#333333"}}`, 200), "#1d4e89", "Bye")
	has(t, paper("/print/orders/1"), "Order &lt;form&gt;")

	// The look of all documents is behind that of one.
	save("all", `{"paper":"A4","size":"small","ink":"#333333","title":"Never"}`, 200)
	has(t, a.get("/print/orders/1"), "paper=A4", "Order &lt;form&gt;")
	has(t, a.get("/print.css?paper=A4&for=orders"), "--ink:#1d4e89", "font-size:11pt")

	// What no document can hold becomes a space, and a long foot breaks.
	a.do("POST", "/api/orders", `{"sor_name":"Left\u000bright\u0001\ufffe","sor_date":"2026-02-01","sor_usr_fk":2,"order_lines":[{"sol_prd_fk":2,"sol_quantity":3,"sol_price":50}]}`, 200)
	has(t, paper("/print/orders/3"), "Left right")
	// A text behind the last piece stands behind everything.
	inOrder(a.do("POST", "/api/print-designs", `{"op":"preview","resource":"orders","design":{"texts":{"text1":"At the end"}}}`, 200), "Until next time", "For Left", "At the end")
	has(t, a.get("/print/orders/3?pdf=1"), "%PDF-1.4")
	foot := strings.Repeat("Chamber 123 ", 16) + "end"
	save("all", fmt.Sprintf(`{"foot":%q}`, foot), 200)
	if got := bk.FootLines(foot, 430); len(got) != 2 || strings.Join(got, " ") != foot {
		t.Fatal(got)
	}
	if got := bk.FootLines(strings.Repeat("W", 200), 430); len(got) != 1 {
		t.Fatal(got)
	}

	// It is still there after a start, and an earlier version comes back.
	if db == "" {
		a = open(t, o)
		a.token = "admin"
		has(t, paper("/print/orders/1"), "Order &lt;form&gt;")
	}
	var versions []struct {
		ID      int
		Message string
	}
	if e := json.Unmarshal([]byte(a.get("/api/own-versions")), &versions); e != nil || len(versions) < 2 {
		t.Fatal(e, versions)
	}
	if versions[0].Message != "Change how all documents print" || !strings.HasPrefix(versions[1].Message, "Change how ") {
		t.Errorf("the versions are %v", versions)
	}
	a.do("POST", "/api/print-designs", `{"op":"reset","resource":"all"}`, 200)
	a.do("POST", "/api/print-designs", `{"op":"reset","resource":"orders"}`, 200)
	if paper("/print/orders/1") != plain {
		t.Fatal("the usual paper is different")
	}
	a.do("POST", "/api/own-versions", fmt.Sprintf(`{"version":%d}`, versions[1].ID), 200)
	has(t, paper("/print/orders/1"), "Order &lt;form&gt;", "paper=Letter")
}
