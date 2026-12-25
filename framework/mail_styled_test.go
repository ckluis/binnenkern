package binnenkern

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLetterText(t *testing.T) {
	for _, x := range []struct{ name, in, html, plain string }{
		{"paragraphs", "<p>Hello <b>Ben</b>,</p><p>One<br>two</p>", "<p>Hello <strong>Ben</strong>,</p><p>One<br>two</p>", "Hello Ben,\n\nOne\ntwo"},
		{"lines of another program", "<div>One</div><div>two</div><div><br></div><div>three</div>", "<p>One<br>two</p><p>three</p>", "One\ntwo\n\nthree"},
		{"office", `<p class=MsoNormal>One</p><p class=MsoNormal>two</p><p class=MsoNormal><o:p>&nbsp;</o:p></p><p class="MsoNormal">three</p>`, "<p>One<br>two</p><p>three</p>", "One\ntwo\n\nthree"},
		{"lists", "<h1>Plan</h1>\n<ul>\n <li>One\n <li>Two<ol><li>a</li><li>b</li></ol></li><li>Three<br>more</li></ul><p>End</p>", "<h1>Plan</h1><ul><li>One</li><li>Two<ol><li>a</li><li>b</li></ol></li><li>Three<br>more</li></ul><p>End</p>", "Plan\n\n- One\n- Two\n  1. a\n  2. b\n- Three\n  more\n\nEnd"},
		{"links", `See <a href="https://shop.example/a?b=1&amp;c=2">our <i>shop</i></a> or <a href="mailto:x@y.example">x@y.example</a>.`, `<p>See <a href="https://shop.example/a?b=1&amp;c=2">our <em>shop</em></a> or <a href="mailto:x@y.example">x@y.example</a>.</p>`, "See our shop (https://shop.example/a?b=1&c=2) or x@y.example."},
		{"danger", `<script>alert(1)</script><style>x</style><p onclick="x()" style="color:red">Hi<img src="https://spy.example/1.gif" onerror=x><iframe src=x>no</iframe></p><a href="javascript:alert(1)">go</a> <a href="data:text/html,x">data</a> <form action="https://e.example"><input name=password><button>Sign in</button></form><svg><a xlink:href="javascript:x">s</a></svg>`, "<p>Hi</p><p>go data</p>", "Hi\n\ngo data"},
		{"broken", `a &lt;script&gt; <b>b<p>c</b>d</p><"><a href='https://x.example/"onmouseover="x'>z</a>`, "", ""},
		{"hidden", `<div style="display:none">Preheader</div><span style="font-weight:700">Bold</span> <span style="mso-hide:all">x</span>text&#8203;`, "<p><strong>Bold</strong> text</p>", "Bold text"},
		{"quote", "<p>Yes</p><blockquote><p>One</p><p>two</p></blockquote><p>No</p>", "<p>Yes</p><blockquote><p>One</p><p>two</p></blockquote><p>No</p>", "Yes\n\n> One\n\n> two\n\nNo"},
		{"table", "<table><tr><td>Chair</td><td>5</td></tr><tr><td>Desk</td><td><b>1</b></td></tr></table>", "<p>Chair 5<br>Desk <strong>1</strong></p>", "Chair 5\nDesk 1"},
		{"code", "<pre>a  b\n c</pre>", "<p><code>a\u00a0\u00a0b</code><br><code>\u00a0c</code></p>", "a  b\n c"},
		{"item without a list", "<li>One</li><li>Two</li>", "<p>One<br>Two</p>", "One\nTwo"},
	} {
		d := readStyled(x.in)
		got := d.html(styledKept)
		if x.html != "" && got != x.html {
			t.Errorf("%s:\n%s", x.name, got)
		}
		if x.plain != "" && d.plain() != x.plain {
			t.Errorf("%s: %q", x.name, d.plain())
		}
		// What is kept reads back the same, so it can be edited and shown.
		if again := readStyled(got).html(styledKept); again != got {
			t.Errorf("%s changed:\n%s\n%s", x.name, got, again)
		}
		for _, bad := range []string{"<script", "javascript:", "onclick", "<img", "<p on", `" on`} {
			if strings.Contains(d.html(styledShown), bad) {
				t.Errorf("%s holds %s: %s", x.name, bad, d.html(styledShown))
			}
		}
	}
	shown := readStyled(`<a href="https://evil.example/x">www.bank.example/login</a> <a href="https://www.bank.example/x">bank.example</a>`).html(styledShown)
	holds(t, shown, "(evil.example)", "noopener noreferrer")
	lacks(t, shown, "(www.bank.example)")
	if readStyled("<div>Hello</div><div>there</div>").shaped() || !readStyled("<b>x</b>").shaped() {
		t.Error("what has formatting")
	}
	// Deep and endless input ends.
	for _, s := range []string{strings.Repeat("<blockquote>", 100000) + "x", strings.Repeat("<ul><li>", 100000) + "x", strings.Repeat("<b><p>x", 200000), strings.Repeat("<", 1<<20)} {
		if n := len(readStyled(s).html(styledKept)); n > 5<<20 {
			t.Error("too long", n)
		}
	}
	d := readStyled(`<div><b>Yes</b>, fine</div><div class="gmail_quote"><div>On Mon, 1 Dec 2026 at 09:00, Ben wrote:<br></div><blockquote><div>Is it?</div></blockquote></div>`).answer()
	if d.html(styledKept) != "<p><strong>Yes</strong>, fine</p>" {
		t.Error(d.html(styledKept))
	}
}

// TestStyledMail sends formatted emails, and takes them from outside.
func TestStyledMail(t *testing.T) {
	hold := mailHold
	mailHold = 0
	defer func() { mailHold = hold }()
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	box := t.TempDir()
	o := Options{Dir: helpdesk(t), DatabaseURL: os.Getenv("BK_STYLED_TEST_DATABASE"), HoldSchedules: true, FileDirectory: t.TempDir(), Now: func() time.Time { return now }, Mailer: &Mailer{Folder: box, From: "help@shop.example", Incoming: helpSecret},
		Identities: []Identity{{Login: "ben", User: 2, Role: "helper", Secret: "ben", Purposes: []string{"help"}}, {Login: "ada", User: 1, Role: "helper", Secret: "ada"}}}
	if o.DatabaseURL == "" {
		o.File = filepath.Join(t.TempDir(), "state.json")
	} else {
		first := o
		first.InitDatabase = true
		x, e := Open(first)
		if e != nil {
			t.Fatal(e)
		}
		x.Close()
	}
	a, e := Open(o)
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	d := desk{t, a}
	d.post("ben", "/api/tickets", `{"tic_name":"Broken lamp","tic_shp_fk":1}`, 200)
	send := func(styled string, code int) string {
		t.Helper()
		return d.form("ben", "/api/emails", code, "about", "tickets/1", "to", "zoe@acme.example", "subject", "Lamp", "body", "What the page said", "styled", styled)
	}
	send(`<div>Hello <b>Zoe</b>,</div><div><br></div><ul><li onclick="x()">One</li><li>Two <a href="https://shop.example/x">here</a></li></ul><script>x</script>`, 200)
	x := a.state.last("emails")
	row := a.state.find("emails", x)
	if row["body"] != "Hello Zoe,\n\n- One\n- Two here (https://shop.example/x)" || row["styled"] != `<p>Hello <strong>Zoe</strong>,</p><ul><li>One</li><li>Two <a href="https://shop.example/x">here</a></li></ul>` {
		t.Fatal(row)
	}
	raw := d.get("ben", fmt.Sprintf("/api/emails/%d", x), 200)
	holds(t, raw, "multipart/alternative", "text/plain", "text/html", "- One", "<strong>Zoe</strong>")
	lacks(t, raw, "onclick", "script")
	// It reads back the same, also by the reader of this application.
	back, e := takeApart([]byte(raw))
	if e != nil || back.text != row["body"] || back.styled == nil || back.styled.html(styledKept) != row["styled"] {
		t.Fatal(e, back.text, back.styled)
	}
	// Without formatting an email stays plain, with what the page said.
	send("<div>Just</div><div>words</div>", 200)
	row = a.state.find("emails", a.state.last("emails"))
	if row["body"] != "What the page said" || row["styled"] != nil {
		t.Fatal(row)
	}
	lacks(t, d.get("ben", fmt.Sprintf("/api/emails/%v", row["id"]), 200), "text/html")
	holds(t, send("<b>"+strings.Repeat("x", 1500)+"</b>"+strings.Repeat("<div><i>y</i></div>", 200), 422), "too much formatting")

	incoming := func(html string) Row {
		t.Helper()
		if _, e := a.receive([]byte("From: Zoe <zoe@acme.example>\nTo: help@shop.example\nSubject: Re: [TIC-1]\nMessage-ID: <" + tokenHash(html)[:9] + "@acme.example>\nMIME-Version: 1.0\nContent-Type: text/html; charset=utf-8\n\n" + html)); e != nil {
			t.Fatal(e)
		}
		return a.state.find("emails", a.state.last("emails"))
	}
	row = incoming(`<div>The <b>red</b> one<img src="https://spy.example/open.gif"></div><div class="gmail_quote"><div>On Mon, Ben wrote:</div><blockquote>Which?</blockquote></div>`)
	if row["styled"] != "<p>The <strong>red</strong> one</p>" || row["body"] != "The red one" && !strings.HasPrefix(argString(row, "body"), "The red one") {
		t.Fatal(row)
	}
	shown := fmt.Sprint(a.as(Identity{User: 2, Role: "helper", Purposes: []string{"help"}}).emails("tickets", 1)["items"])
	holds(t, shown, "The <strong>red</strong> one")
	lacks(t, shown, "spy.example")
	// Who may not read what customers write sees no formatted text either.
	lacks(t, fmt.Sprint(a.as(Identity{User: 1, Role: "helper"}).emails("tickets", 1)["items"]), "red")
	if row = incoming("<div>Only words</div>"); row["styled"] != nil {
		t.Fatal(row)
	}
}
