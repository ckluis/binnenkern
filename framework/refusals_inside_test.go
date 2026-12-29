package binnenkern

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// started opens an application the way a server does. With a database it is made
// first.
func started(t *testing.T, o Options) desk {
	t.Helper()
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
	t.Cleanup(func() { a.Close() })
	return desk{t, a}
}

// Nobody bills use that comes too late, and nobody pays back what was billed
// because somebody takes use away.
func TestUseThatNobodyBills(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	d := started(t, Options{Dir: leases(t, `"name":"use_count","label":"Count","type":"number","description":"A field.","minimum":0`, `"name":"use_count","label":"Count","type":"number","description":"A field."`),
		DatabaseURL: os.Getenv("BK_BILLINGS_TEST_DATABASE"), HoldSchedules: true, Now: func() time.Time { return now }, Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}}})
	until := func(day string) {
		t.Helper()
		now, _ = time.Parse(time.DateOnly, day)
		now = now.Add(12 * time.Hour)
		for n := 0; ; n++ {
			if more, e := d.a.runSchedules(); e != nil || n > 100 {
				t.Fatal(n, e)
			} else if !more {
				return
			}
		}
	}
	use := func(count int, day string, status int) string {
		t.Helper()
		return d.post("boss", "/api/uses", fmt.Sprintf(`{"use_lsl_fk":1,"use_count":%d,"use_date":%q}`, count, day), status)
	}
	change := func(body string, status int) string {
		t.Helper()
		out, _ := d.send("boss", "PATCH", "/api/leases/1", "application/json", strings.NewReader(fmt.Sprintf(`{"lse_version":%v,%s}`, d.a.state.find("leases", 1)["version"], body)), status)
		return out
	}
	d.post("boss", "/api/leases", `{"lse_name":"Calls","lse_start":"2026-12-15","lse_next":"2027-01-01","lease_lines":[{"lsl_name":"Call","lsl_kind":"Used","lsl_free":10,"lsl_price":2}]}`, 200)
	change(`"lse_name":"Calls by phone"`, 200)
	use(30, "2026-12-16", 200)
	// With use on it, the agreement is under way before the first bill.
	holds(t, change(`"lse_name":"Letters"`, 422), "is under way")
	use(-5, "2026-12-17", 200)
	until("2027-01-01")
	if x := d.a.state.find("bills", 1); x == nil || x["amount"] != 30.0 {
		t.Fatal(x)
	}
	holds(t, use(-5, "2026-12-18", 422), "is billed already. Credit that document")
	holds(t, change(`"lse_name":"Letters"`, 422), "is under way")
	use(-5, "2027-01-01", 200)
	change(`"lse_until":"2027-01-20"`, 200)
	holds(t, use(1, "2027-01-21", 422), "is not billed")
	until("2027-02-01")
	if x := d.a.state.find("leases", 1); x["status"] != "Ended" {
		t.Fatal(x)
	}
	// What somebody writes down late stays an open charge.
	use(1, "2027-01-19", 200)
	if n := d.a.state.size("uses"); n != 4 {
		t.Fatal(n, "uses")
	}
}

// Without a last day an agreement ends the moment somebody ends it.
func TestUseOfAnAgreementThatEnded(t *testing.T) {
	d := started(t, Options{Dir: leases(t, `"pause":{`, `"end":{"Description":"End it.","Resource":"leases","Scope":"going","Set":{"lse_status":"Ended"}},"pause":{`),
		DatabaseURL: os.Getenv("BK_BILLINGS_TEST_DATABASE"), HoldSchedules: true, Now: func() time.Time { return time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC) }, Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}}})
	d.post("boss", "/api/leases", `{"lse_name":"Calls","lse_start":"2026-12-15","lse_next":"2027-01-01","lease_lines":[{"lsl_name":"Call","lsl_kind":"Used","lsl_price":2}]}`, 200)
	d.post("boss", "/api/uses", `{"use_lsl_fk":1,"use_count":1,"use_date":"2026-12-19"}`, 200)
	d.post("boss", "/api/actions/end", fmt.Sprintf(`{"id":1,"version":%v}`, d.a.state.find("leases", 1)["version"]), 200)
	holds(t, d.post("boss", "/api/uses", `{"use_lsl_fk":1,"use_count":1,"use_date":"2026-12-19"}`, 422), "has ended, so its use is not billed")
}

// amend changes words in the files of an application. Changes come in pairs.
func amend(t *testing.T, dir string, change ...string) string {
	t.Helper()
	for i := 0; i < len(change); i += 2 {
		found := false
		for _, name := range []string{"app.json", "registry.json"} {
			at := filepath.Join(dir, name)
			raw, e := os.ReadFile(at)
			if e != nil {
				t.Fatal(e)
			}
			if text := string(raw); strings.Contains(text, change[i]) {
				found = true
				if e = os.WriteFile(at, []byte(strings.Replace(text, change[i], change[i+1], 1)), 0o600); e != nil {
					t.Fatal(e)
				}
			}
		}
		if !found {
			t.Fatal("nothing to change:", change[i])
		}
	}
	return dir
}

// What somebody does in their own name, nobody does in the name of another.
func TestActionInOnesOwnName(t *testing.T) {
	d := started(t, Options{Dir: amend(t, bureau(t), `"Actions":{`, `"Actions":{"take":{"Description":"Take a job.","Resource":"jobs","Inputs":["job_usr_fk"],"Self":"job_usr_fk"},`,
		`"Policies":{"clerk":{`, `"Policies":{"clerk":{"Actions":["take"],`), HoldSchedules: true,
		Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}, {Login: "clerk", User: 2, Role: "clerk", Secret: "clerk"}}})
	d.post("boss", "/api/jobs", `{"job_name":"Paint"}`, 200)
	take := func(who string, person, version, status int) {
		t.Helper()
		d.post(who, "/api/actions/take", fmt.Sprintf(`{"id":1,"version":%d,"job_usr_fk":%d}`, version, person), status)
	}
	take("clerk", 1, 1, 403)
	take("clerk", 3, 1, 403)
	if x := d.a.state.find("jobs", 1); x["usr_fk"] != nil {
		t.Fatal(x)
	}
	take("clerk", 2, 1, 200)
	take("boss", 3, 2, 200)
	if x := d.a.state.find("jobs", 1); x["usr_fk"] != 3.0 {
		t.Fatal(x)
	}
}

// A service is saved only with an address and a key that can be sent, and a call
// only when its names and texts are clear.
func TestServicesTakeNoNonsense(t *testing.T) {
	d := started(t, Options{Dir: bureau(t), HoldSchedules: true, FileDirectory: t.TempDir(), InsideServices: []string{"127.0.0.1:9"},
		Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}}})
	ask := func(body, says string, status int) {
		t.Helper()
		holds(t, d.post("boss", "/api/automations", body, status), says)
	}
	const at = `"address":"http://127.0.0.1:9/"`
	ask(`{"op":"service-save","name":" ",`+at+`}`, "name of up to 80", 422)
	ask(`{"op":"service-save","name":"`+strings.Repeat("n", 81)+`",`+at+`}`, "name of up to 80", 422)
	ask(`{"op":"service-save","name":"Plant"}`, "write the address", 422)
	ask(`{"op":"service-save","id":9,"name":"Plant",`+at+`}`, "", 404)
	ask(`{"op":"service-save","name":"Plant",`+at+`,"header":"X-Token"}`, "enter the key", 422)
	ask(`{"op":"service-save","name":"Plant",`+at+`,"header":"X-Token","value":"a\nHost: evil.example"}`, "enter the key", 422)
	ask(`{"op":"service-save","name":"Plant",`+at+`,"header":"X-Token","value":"`+strings.Repeat("v", 4001)+`"}`, "enter the key", 422)
	ask(`{"op":"service-save","name":"Plant",`+at+`,"value":"key"}`, "choose the header", 422)
	ask(`{"op":"service-test","id":1}`, "", 404)
	ask(`{"op":"service-delete","id":1}`, "", 404)
	ask(`{"op":"call-again","id":1}`, "", 404)
	if n := d.a.state.size("services"); n != 0 {
		t.Fatal(n, "services")
	}
	ask(`{"op":"service-save","name":"Plant",`+at+`,"header":"X-Token","value":"key"}`, "", 200)
	ask(`{"op":"service-test","id":1}`, "", 200)
	// A call that waits goes by itself.
	call := num(d.a.automating().dialing().full.state.all("calls")[0]["id"])
	ask(fmt.Sprintf(`{"op":"call-again","id":%d}`, call), "only a call that failed", 422)
	ask(fmt.Sprintf(`{"op":"call-leave","id":%d}`, call), "only a call that failed", 422)
	for _, x := range [][2]string{
		{`"send":[{"name":"a b","text":"X"}]`, "letters and digits"},
		{`"send":[{"name":"a","text":"X"},{"name":"a","text":"Y"}]`, "only once"},
		{`"send":[{"name":"a","text":"` + strings.Repeat("x", 2001) + `"}]`, "up to 2000"},
		{`"path":"` + strings.Repeat("x", 501) + `","send":[{"name":"a","text":"X"}]`, "path of the call"},
		{`"path":"a#b","send":[{"name":"a","text":"X"}]`, "path of the call"},
		{`"method":"TRACE","send":[{"name":"a","text":"X"}]`, "a call is one of"},
	} {
		ask(`{"op":"save","name":"Bad","rule":{"of":"jobs","when":{"kind":"created"},"then":[{"do":"call","service":1,`+x[0]+`}]}}`, x[1], 422)
	}
}

// A key of a provider signs only with the method it is meant for, and only when
// it is strong enough.
func TestKeysOfAProvider(t *testing.T) {
	sum := sha256.Sum256([]byte("text"))
	big64 := func(n *big.Int) string { return base64.RawURLEncoding.EncodeToString(n.Bytes()) }
	key, e := rsa.GenerateKey(rand.Reader, 2048)
	if e != nil {
		t.Fatal(e)
	}
	sign, e := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if e != nil {
		t.Fatal(e)
	}
	good := issuerKey{Kind: "RSA", N: big64(key.N), E: "AQAB"}
	curve, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	r, s, e := ecdsa.Sign(rand.Reader, curve, sum[:])
	if e != nil {
		t.Fatal(e)
	}
	short := append(r.FillBytes(make([]byte, 32)), s.FillBytes(make([]byte, 32))...)
	point := issuerKey{Kind: "EC", Curve: "P-256", X: big64(curve.X), Y: big64(curve.Y)}
	for name, x := range map[string]struct {
		k    issuerKey
		alg  string
		sign []byte
		want bool
	}{
		"RSA":               {good, "RS256", sign, true},
		"RSA to encrypt":    {issuerKey{Kind: "RSA", N: good.N, E: good.E, Use: "enc"}, "RS256", sign, false},
		"RSA to sign":       {issuerKey{Kind: "RSA", N: good.N, E: good.E, Use: "sig", Alg: "RS256"}, "RS256", sign, true},
		"RSA of another":    {issuerKey{Kind: "RSA", N: good.N, E: good.E, Alg: "RS512"}, "RS256", sign, false},
		"RSA of one":        {issuerKey{Kind: "RSA", N: good.N, E: "AQ"}, "RS256", sign, false},
		"RSA with a digit":  {good, "RS256", append([]byte{sign[0] ^ 1}, sign[1:]...), false},
		"RSA without kind":  {issuerKey{N: good.N, E: good.E}, "RS256", sign, false},
		"RSA too long":      {issuerKey{Kind: "RSA", N: big64(new(big.Int).Lsh(big.NewInt(1), 8192)), E: good.E}, "RS256", sign, false},
		"curve":             {point, "ES256", short, true},
		"curve of another":  {issuerKey{Kind: "EC", Curve: "P-384", X: point.X, Y: point.Y}, "ES256", short, false},
		"curve cut short":   {point, "ES256", short[:63], false},
		"curve with more":   {point, "ES256", append(slices.Clone(short), 0), false},
		"curve outside":     {issuerKey{Kind: "EC", Curve: "P-256", X: big64(new(big.Int).Lsh(big.NewInt(1), 256)), Y: point.Y}, "ES256", short, false},
		"another method":    {good, "RS512", sign, false},
		"curve for the RSA": {point, "RS256", sign, false},
	} {
		if got := x.k.signed(x.alg, sum[:], x.sign); got != x.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	// A weak key of the right form does not count either.
	weak := issuerKey{Kind: "RSA", N: big64(new(big.Int).Rsh(key.N, 1024)), E: "AQAB"}
	if weak.signed("RS256", sum[:], sign[:128]) {
		t.Error("1024 bits are enough")
	}
}

// Only the role that is asked decides, not on its own work, on what it saw, and
// once.
func TestApprovalsAreRefused(t *testing.T) {
	dir := amend(t, altogether(t, "../apps/fieldwork"), `"Workflows": {`, `"Workflows": {"review_call":{"Resource":"opportunities","On":"Call","Steps":[{"Approve":"rep"},{"Emit":"A second rep reviewed the call"}]},`)
	d := started(t, Options{Dir: dir, Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}, {Login: "own", User: 1, Role: "rep", Secret: "own"}, {Login: "rep", User: 2, Role: "rep", Secret: "rep"}, {Login: "manager", User: 3, Role: "manager", Secret: "manager"}}})
	r := d.a.resource("opportunities")
	owner := num(d.a.state.find("opportunities", 100)[r.field("opp_usr_owner_fk").Key])
	if owner != 2 {
		s := d.a.state.clone()
		s.edit("opportunities", 100)[r.field("opp_usr_owner_fk").Key] = 2.0
		if e := d.a.commit(s); e != nil {
			t.Fatal(e)
		}
	}
	version := num(d.a.state.find("opportunities", 100)["version"])
	call := func() {
		t.Helper()
		d.post("boss", "/api/actions/log_call", fmt.Sprintf(`{"id":100,"version":%v,"message":"Called"}`, d.a.state.find("opportunities", 100)["version"]), 200)
	}
	call()
	version = num(d.a.state.find("opportunities", 100)["version"])
	run := len(d.a.state.Runs)
	step := d.a.state.Runs[run-1].Next
	ask := func(who string, run any, step, version int, decision string, status int) {
		t.Helper()
		d.post(who, "/api/approvals", fmt.Sprintf(`{"run":%v,"step":%d,"version":%d,"decision":%q}`, run, step, version, decision), status)
	}
	ask("boss", run, step, version, "approve", 403)
	ask("own", run, step, version, "approve", 403)
	ask("manager", run, step, version, "approve", 403)
	ask("rep", 0, step, version, "approve", 404)
	ask("rep", run+1, step, version, "approve", 404)
	ask("rep", float64(run)+.5, step, version, "approve", 404)
	ask("rep", run, step+1, version, "approve", 409)
	ask("rep", run, step, version+1, "approve", 409)
	ask("rep", run, step, version, "maybe", 422)
	d.send("rep", "PUT", "/api/approvals", "application/json", strings.NewReader(`{}`), 405)
	if x := d.a.state.Runs[run-1]; x.Status != "approval" || x.Waiting != "rep" {
		t.Fatal(x)
	}
	ask("rep", run, step, version, "reject", 200)
	if x := d.a.state.Runs[run-1]; x.Status != "rejected" {
		t.Fatal(x)
	}
	ask("rep", run, step, version, "approve", 403)
	for _, x := range d.a.state.Events {
		if strings.Contains(argString(x, "text"), "second rep") {
			t.Fatal("it went on")
		}
	}
	// The page sends a form.
	call()
	run = len(d.a.state.Runs)
	version = num(d.a.state.find("opportunities", 100)["version"])
	d.form("rep", "/approvals", 409, "run", fmt.Sprint(run), "step", fmt.Sprint(step), "version", "1", "decision", "approve")
	d.form("rep", "/approvals", 303, "run", fmt.Sprint(run), "step", fmt.Sprint(step), "version", fmt.Sprint(version), "decision", "approve")
	if x := d.a.state.Runs[run-1]; x.Status != "done" {
		t.Fatal(x.Status)
	}
}

// altogether copies an application, so that a test can change it.
func altogether(t *testing.T, from string) string {
	t.Helper()
	dir := t.TempDir()
	if e := os.CopyFS(dir, os.DirFS(from)); e != nil {
		t.Fatal(e)
	}
	return dir
}

// A colleague reads an email about their record. Taking it back or sending it
// again is up to whoever wrote it.
func TestEmailOfAColleague(t *testing.T) {
	d := startCorrespondence(t, Options{Dir: corresponding(t, nil), File: filepath.Join(t.TempDir(), "state.json"), Mailer: &Mailer{Server: "127.0.0.1:9", Security: "none", From: "desk@shop.example"}})
	d.a.stopMail()
	<-d.a.mailDone
	d.form("admin", "/api/emails", 200, "about", "orders/2", "to", "office@acme.example", "subject", "Order", "body", "Hello")
	status := func(want string) {
		t.Helper()
		if x := d.a.state.find("emails", 1); x["status"] != want {
			t.Fatal(x)
		}
	}
	for _, do := range []string{"cancel", "retry"} {
		d.form("sam", "/api/emails", 403, "do", do, "id", "1")
		d.form("ada", "/api/emails", 404, "do", do, "id", "1")
		d.form("sam", "/api/emails", 404, "do", do, "id", "2")
	}
	status("queued")
	d.form("admin", "/api/emails", 200, "do", "cancel", "id", "1")
	status("canceled")
	d.form("sam", "/api/emails", 403, "do", "retry", "id", "1")
	status("canceled")
}

// Data that is taken away does not come back, so a cleanup asks for exactly one
// thing, in the right words, about what is there now.
func TestCleanupAsksExactly(t *testing.T) {
	d := startCorrespondence(t, Options{Dir: corresponding(t, nil), File: filepath.Join(t.TempDir(), "state.json")})
	before := d.a.state.Revision
	ask := func(who, body string, status int) string {
		t.Helper()
		return d.post(who, "/api/privacy/cleanup", body, status)
	}
	for _, x := range []struct {
		body   string
		status int
	}{
		{`{"operation":"expire"}`, 422},
		{`{"operation":"expire","days":0}`, 422},
		{`{"operation":"expire","days":-1}`, 422},
		{`{"operation":"expire","days":36501}`, 422},
		{`{"operation":"expire","days":1.5}`, 422},
		{`{"operation":"expire","days":"30"}`, 422},
		{`{"operation":"pseudonymize","resource":"persons"}`, 404},
		{`{"operation":"pseudonymize","resource":"persons","id":0}`, 404},
		{`{"operation":"pseudonymize","resource":"persons","id":99}`, 404},
		{`{"operation":"pseudonymize","resource":"persons","id":1.5}`, 404},
		{`{"operation":"pseudonymize","resource":"nothing","id":1}`, 404},
		{`{"operation":"pseudonymize","resource":"clients","id":1}`, 404},
		{`{"operation":"forget","resource":"orders","id":1}`, 404},
		{`{"operation":"schedule"}`, 404},
		{`{"operation":"rotate"}`, 422},
		{`{"operation":"scrub_history"}`, 404},
	} {
		if d.a.state.find("persons", 1) == nil || d.a.state.find("clients", 1) == nil {
			t.Fatal("no people")
		}
		ask("admin", x.body, x.status)
	}
	const one = `{"operation":"pseudonymize","resource":"persons","id":1`
	ask("ben", one+`}`, 403)
	var plan struct {
		Confirmation string
		Revision     int
	}
	if e := json.Unmarshal([]byte(ask("admin", one+`}`, 200)), &plan); e != nil {
		t.Fatal(e)
	}
	for _, more := range []string{
		fmt.Sprintf(`,"revision":%d,"confirm":"yes"}`, plan.Revision),
		fmt.Sprintf(`,"revision":%d,"confirm":%q}`, plan.Revision+1, plan.Confirmation),
		fmt.Sprintf(`,"confirm":%q}`, plan.Confirmation),
	} {
		r := httptest.NewRequest("POST", "http://localhost/api/privacy/cleanup", strings.NewReader(one+more))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer admin")
		w := httptest.NewRecorder()
		if d.a.Handler().ServeHTTP(w, r); w.Code < 400 {
			t.Error(more, w.Code, w.Body)
		}
	}
	if d.a.state.Revision != before {
		t.Fatal("something was taken away")
	}
	ask("admin", fmt.Sprintf(`%s,"revision":%d,"confirm":%q}`, one, plan.Revision, plan.Confirmation), 200)
	if x := d.a.state.find("persons", 1); x["name"] != "Removed 1" {
		t.Fatal(x)
	}
}

// A state is only as good as each rule about it. Every rule here refuses alone.
func TestStatesOfADocument(t *testing.T) {
	a := started(t, Options{Dir: "../apps/dispatch"}).a
	a.actor = Identity{User: 1}
	r := *a.resource("orders")
	name, state := "ord_status", r.field("ord_status").Key
	note, owner := r.field("ord_note").Key, r.field("ord_tec_owner_fk").Key
	a.config.Actions = map[string]Action{"annotate": {Resource: "orders", Inputs: []string{"ord_note"}}}
	usual := Lifecycle{Resource: "orders", Allowed: map[string][]string{"": {"queued"}, "queued": {"active"}, "active": {"closed"}}}
	row := func(at string, more ...any) Row {
		x := Row{state: at, note: "As agreed", owner: 1.0}
		for i := 0; i < len(more); i += 2 {
			x[more[i].(string)] = more[i+1]
		}
		return x
	}
	for _, c := range []struct {
		about    string
		change   func(*Lifecycle)
		old, now Row
		action   string
		refusal  string
	}{
		{"an allowed step", nil, row("queued"), row("active"), "", ""},
		{"a step too far", nil, row("queued"), row("closed"), "", "cannot move"},
		{"a step back", nil, row("active"), row("queued"), "", "cannot move"},
		{"a wrong start", nil, nil, row("active"), "", "cannot move"},
		{"started by hand", func(l *Lifecycle) { l.WorkflowOnly = true }, nil, row("queued"), "", "created by a workflow"},
		{"started by a workflow", func(l *Lifecycle) { l.WorkflowOnly = true }, nil, row("queued"), "@workflow", ""},
		{"changed by hand", func(l *Lifecycle) { l.ActionOnly = true }, row("queued"), row("queued", note, "Other"), "", "use a named action"},
		{"changed by an action", func(l *Lifecycle) { l.ActionOnly = true }, row("queued"), row("queued", note, "Other"), "annotate", ""},
		{"a draft changed by hand", func(l *Lifecycle) { l.ActionOnly, l.Editable = true, []string{"queued"} }, row("queued"), row("queued", note, "Other"), "", ""},
		{"a draft moved by hand", func(l *Lifecycle) { l.ActionOnly, l.Editable = true, []string{"queued"} }, row("queued"), row("active"), "", "use a named action"},
		{"a draft of somebody else", func(l *Lifecycle) { l.ActionOnly, l.Editable, l.Creator = true, []string{"queued"}, "ord_tec_owner_fk" }, row("queued", owner, 2.0), row("queued", owner, 2.0, note, "Other"), "", "only the person who created"},
		{"a draft of one's own", func(l *Lifecycle) { l.ActionOnly, l.Editable, l.Creator = true, []string{"queued"}, "ord_tec_owner_fk" }, row("queued"), row("queued", note, "Other"), "", ""},
		{"a fixed field", func(l *Lifecycle) { l.Frozen = []string{"ord_note"} }, row("queued"), row("queued", note, "Other"), "", "fixed after creation"},
		{"a fixed field in a draft", func(l *Lifecycle) { l.Frozen, l.Editable = []string{"ord_note"}, []string{"queued"} }, row("queued"), row("queued", note, "Other"), "", ""},
		{"a fixed field that an action asks for", func(l *Lifecycle) { l.Frozen = []string{"ord_note"} }, row("queued"), row("queued", note, "Other"), "annotate", ""},
		{"a fixed field that no action asks for", func(l *Lifecycle) { l.Frozen = []string{"ord_tec_owner_fk"} }, row("queued"), row("queued", owner, 2.0), "annotate", "fixed after creation"},
		{"a fixed field when partly open", func(l *Lifecycle) { l.Frozen, l.Partly = []string{"ord_note"}, []string{"queued"} }, row("queued"), row("queued", note, "Other"), "", "fixed after creation"},
		{"around the action", func(l *Lifecycle) { l.Via = map[string]Names{"active": {"start"}} }, row("queued"), row("active"), "annotate", "use action start"},
		{"with the action", func(l *Lifecycle) { l.Via = map[string]Names{"active": {"start"}} }, row("queued"), row("active"), "start", ""},
		{"a value that has to be so", func(l *Lifecycle) { l.Fixed = map[string]Row{"active": {"ord_note": "Checked"}} }, row("queued"), row("active"), "", "must be Checked"},
		{"a value that is so", func(l *Lifecycle) { l.Fixed = map[string]Row{"active": {"ord_note": "Checked"}} }, row("queued"), row("active", note, "Checked"), "", ""},
		{"nothing where something is needed", func(l *Lifecycle) { l.Required = map[string][]string{"active": {"ord_tec_owner_fk"}} }, row("queued"), row("active", owner, nil), "", "requires ord_tec_owner_fk"},
		{"blanks where something is needed", func(l *Lifecycle) { l.Required = map[string][]string{"active": {"ord_note"}} }, row("queued"), row("active", note, "  "), "", "requires ord_note"},
		{"another list", func(l *Lifecycle) { l.Resource = "technicians" }, row("queued"), row("closed"), "", ""},
	} {
		l := usual
		if c.change != nil {
			c.change(&l)
		}
		a.config.Lifecycles = map[string]Lifecycle{name: l}
		e := a.enforceState(r, c.old, c.now, true, c.action)
		if c.refusal == "" && e != nil || c.refusal != "" && (e == nil || !strings.Contains(e.Error(), c.refusal)) {
			t.Errorf("%s: %v, wanted %q", c.about, e, c.refusal)
		}
	}
}

// A form is only open to whoever can save it.
func TestWhoEditsADocument(t *testing.T) {
	a := started(t, Options{Dir: "../apps/dispatch"}).a
	a.actor = Identity{User: 1}
	r := *a.resource("orders")
	x := func(state string, owner float64) Row {
		return Row{"id": 401.0, r.field("ord_status").Key: state, r.field("ord_tec_owner_fk").Key: owner}
	}
	for _, c := range []struct {
		about string
		l     Lifecycle
		x     Row
		want  bool
	}{
		{"open to all", Lifecycle{}, x("queued", 2), true},
		{"only by actions", Lifecycle{ActionOnly: true}, x("queued", 1), false},
		{"a draft", Lifecycle{ActionOnly: true, Editable: []string{"queued"}}, x("queued", 2), true},
		{"no longer a draft", Lifecycle{ActionOnly: true, Editable: []string{"queued"}}, x("active", 1), false},
		{"partly open", Lifecycle{Frozen: []string{"ord_note"}, Partly: []string{"active"}}, x("active", 2), true},
		{"fixed", Lifecycle{Frozen: []string{"ord_note"}, Partly: []string{"active"}}, x("closed", 2), false},
		{"a draft of one's own", Lifecycle{ActionOnly: true, Editable: []string{"queued"}, Creator: "ord_tec_owner_fk"}, x("queued", 1), true},
		{"a draft of somebody else", Lifecycle{ActionOnly: true, Editable: []string{"queued"}, Creator: "ord_tec_owner_fk"}, x("queued", 2), false},
	} {
		c.l.Resource = "orders"
		a.config.Lifecycles = map[string]Lifecycle{"ord_status": c.l}
		if got := a.editable(r, c.x); got != c.want {
			t.Errorf("%s: %v", c.about, got)
		}
	}
}

// What comes with a package never replaces what is there.
func TestPackageKeepsWhatIsThere(t *testing.T) {
	a := started(t, Options{Dir: "../apps/dispatch"}).a
	orders := *a.resource("orders")
	key := appKey(a.config.Name)
	status := a.config.Lifecycles["ord_status"]
	other := status
	other.Allowed = map[string][]string{"": {"queued"}, "queued": {"closed"}}
	field := Field{Name: "ord_gate", Type: "string", Optional: true, Label: "Gate", Description: "Where to report."}
	changed := *orders.field("ord_note")
	changed.Limit = 7
	for _, c := range []struct {
		about   string
		pkg     Package
		refusal string
	}{
		{"a new field", Package{Entities: []Resource{{Route: "orders", Table: orders.Table, Fields: []Field{field}}}}, ""},
		{"the same states", Package{Lifecycles: map[string]Lifecycle{"ord_status": status}}, ""},
		{"other states", Package{Lifecycles: map[string]Lifecycle{"ord_status": other}}, "package conflicts with ord_status"},
		{"another table", Package{Entities: []Resource{{Route: "orders", Table: "order_two", Fields: []Field{field}}}}, "table conflict"},
		{"another name", Package{Entities: []Resource{{Route: "orders", Table: orders.Table, Alias: "zzz", Fields: []Field{field}}}}, "table conflict"},
		{"another field", Package{Entities: []Resource{{Route: "orders", Table: orders.Table, Fields: []Field{changed}}}}, "package conflicts with ord_note"},
		{"no table", Package{Entities: []Resource{{Route: "orders"}}}, "explicit route and table"},
		{"no list", Package{Entities: []Resource{{Table: orders.Table}}}, "explicit route and table"},
		{"another application", Package{Application: "fieldwork"}, "invalid package identity"},
		{"no name", Package{Name: "Not a name"}, "invalid package identity"},
	} {
		c.pkg.Application, c.pkg.Name = cmpOr(c.pkg.Application, key), cmpOr(c.pkg.Name, "gates")
		_, e := a.packageCandidate(c.pkg, 0, false)
		if c.refusal == "" && e != nil || c.refusal != "" && (e == nil || !strings.Contains(e.Error(), c.refusal)) {
			t.Errorf("%s: %v, wanted %q", c.about, e, c.refusal)
		}
	}
	// It goes in on top of what somebody looked at, and nothing else.
	pkg := Package{Application: key, Name: "gates", Entities: []Resource{{Route: "orders", Table: orders.Table, Fields: []Field{field}}}}
	for _, base := range []int64{0, a.version + 1} {
		if _, e := a.packageCandidate(pkg, base, true); e != conflict {
			t.Error(base, e)
		}
	}
	if a.resource("orders").field("ord_gate") != nil {
		t.Error("a refused package is in")
	}
}

// A sign-in that ended opens nothing for its person, and neither does a program
// that works under the name of that person.
func TestWhoCouldOpenARecord(t *testing.T) {
	past, later := time.Now().Add(-time.Minute), time.Now().Add(time.Hour)
	for _, c := range []struct {
		about       string
		who         Identity
		read, write bool
	}{
		{"an administrator", Identity{Role: "admin"}, true, true},
		{"until later", Identity{Role: "admin", Expires: &later}, true, true},
		{"until a minute ago", Identity{Role: "admin", Expires: &past}, false, false},
		{"a colleague", Identity{Role: "admin", User: 1}, false, false},
	} {
		c.who.Login, c.who.Secret = "one", "one"
		if c.who.User == 0 {
			c.who.User = 2
		}
		a := started(t, Options{Dir: "../apps/fieldwork", Identities: []Identity{c.who, {Login: "boss", User: 1, Role: "admin", Secret: "boss"}}}).a
		if got := a.canRead(2, "opportunities", 100); got != c.read {
			t.Errorf("%s reads: %v", c.about, got)
		}
		if got := a.canWrite(2, "opportunities", 100); got != c.write {
			t.Errorf("%s writes: %v", c.about, got)
		}
	}
}

// A record of a list that keeps everything never leaves the database, whatever
// asks for it.
func TestRecordsStay(t *testing.T) {
	a := started(t, Options{Dir: "../apps/fieldwork"}).a
	w := &writes{}
	if e := a.removeLine(w, a.state, *a.resource("opportunities"), 100); e == nil || !strings.Contains(e.Error(), "cannot be removed") {
		t.Fatal(e)
	}
}

// A text loses what is private before it is stored, and not only before it is
// shown. Texts of others stay as they are.
func TestTextsAreCleanedWhenStored(t *testing.T) {
	d := started(t, Options{Dir: "../apps/dispatch", Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}}})
	patch := func(id int, note string) {
		t.Helper()
		x := d.a.state.find("orders", id)
		d.send("boss", "PATCH", fmt.Sprintf("/api/orders/%d", id), "application/json", strings.NewReader(fmt.Sprintf(`{"ord_version":%d,"ord_note":%q}`, num(x["version"]), note)), 200)
	}
	patch(402, "Ring the bell twice")
	patch(401, "Write to kim@shop.example or 415-555-0134, ring twice")
	if got := d.a.state.find("orders", 401)["note"]; got != "Write to [redacted] or [redacted], ring twice" {
		t.Error(got)
	}
	if got := d.a.state.find("orders", 402)["note"]; got != "Ring the bell twice" {
		t.Error(got)
	}
}

// The lines of a document belong to it alone, and there is an end to them.
func TestLinesAreItsOwn(t *testing.T) {
	d := started(t, Options{Dir: pantry(t), Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}}})
	sale := func(id, want int, lines string) string {
		t.Helper()
		if id == 0 {
			return d.post("boss", "/api/sales", `{"sal_name":"Fair","sale_lines":`+lines+`}`, want)
		}
		out, _ := d.send("boss", "PATCH", fmt.Sprintf("/api/sales/%d", id), "application/json", strings.NewReader(fmt.Sprintf(`{"sal_version":%d,"sale_lines":%s}`, num(d.a.state.find("sales", id)["version"]), lines)), want)
		return out
	}
	sale(0, 200, `[{"sli_goo_fk":3,"sli_quantity":1}]`)
	sale(0, 200, `[{"sli_goo_fk":3,"sli_quantity":2}]`)
	before := string(encode(d.a.state.Rows))
	sale(1, 422, `"none"`)
	sale(1, 422, `[1]`)
	sale(1, 422, `{"sli_goo_fk":3}`)
	sale(1, 422, `[null]`)
	holds(t, sale(1, 422, `[{"sli_goo_fk":3,"sli_quantity":1,"sli_sal_fk":2}]`), "belongs to another document")
	sale(1, 422, `[{"sli_id":2,"sli_goo_fk":3,"sli_quantity":1}]`)
	sale(1, 422, `[{"sli_id":1,"sli_goo_fk":3,"sli_quantity":1},{"sli_id":1,"sli_goo_fk":3,"sli_quantity":1}]`)
	holds(t, sale(1, 422, `[{"sli_goo_fk":3,"sli_quantity":1},{"sli_goo_fk":3,"sli_quantity":"two"}]`), "line 2")
	most := d.a.config.Lines["sale_lines"].limit()
	holds(t, sale(1, 422, "["+strings.TrimSuffix(strings.Repeat(`{"sli_goo_fk":3,"sli_quantity":1},`, most+1), ",")+"]"), fmt.Sprintf("at most %d lines", most))
	if string(encode(d.a.state.Rows)) != before {
		t.Fatal("a refused document changed something")
	}
}

// An action runs on one record, named by a whole number.
func TestActionNamesItsRecord(t *testing.T) {
	d := started(t, Options{Dir: "../apps/dispatch", Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}}})
	before := string(encode(d.a.state.Rows))
	for _, id := range []string{"0", "-1", "401.5", `"401"`, "null", "99999", "[401]"} {
		d.post("boss", "/api/actions/dispatch", `{"id":`+id+`,"version":1,"ord_tec_owner_fk":2}`, 404)
	}
	d.post("boss", "/api/actions/dispatch", `{"id":401,"version":1,"ord_tec_owner_fk":2,"ord_note":"More"}`, 422)
	d.post("boss", "/api/actions/dispatch", `{"id":401,"version":1}`, 422)
	d.post("boss", "/api/actions/dispatch", `{"id":401,"version":1,"ord_tec_owner_fk":99}`, 403)
	d.post("boss", "/api/actions/dispatch", `{"id":401,"version":1,"ord_tec_owner_fk":2} {}`, 422)
	d.post("boss", "/api/actions/dispatch", `{"id":401,"version":2,"ord_tec_owner_fk":2}`, 409)
	d.post("boss", "/api/actions/nothing", `{"id":401,"version":1}`, 403)
	if string(encode(d.a.state.Rows)) != before {
		t.Fatal("a refused action changed something")
	}
}

// What is kept under a key opens with that key, for the place where it was.
func TestProtectedValues(t *testing.T) {
	a := &Engine{config: Config{Name: "One"}, opt: Options{PrivacyKey: []byte(strings.Repeat("k", 32))}}
	kept, e := a.crypt("kim@shop.example", "contact/con_email/1", true)
	if e != nil || strings.Contains(kept, "kim") {
		t.Fatal(kept, e)
	}
	if got, e := a.crypt(kept, "contact/con_email/1", false); e != nil || got != "kim@shop.example" {
		t.Fatal(got, e)
	}
	last := kept[:len(kept)-6] + "AAAAAA"
	if last == kept {
		last = kept[:len(kept)-6] + "BBBBBB"
	}
	for _, x := range []string{"kim@shop.example", strings.TrimPrefix(kept, "bk1:"), "bk1:", "bk1:?", "bk2:" + strings.TrimPrefix(kept, "bk1:"), last} {
		if got, e := a.crypt(x, "contact/con_email/1", false); e == nil {
			t.Errorf("%q opened as %q", x, got)
		}
	}
	if _, e := a.crypt(kept, "contact/con_email/2", false); e == nil {
		t.Error("it opens for another record")
	}
	b := &Engine{config: Config{Name: "One"}, opt: Options{PrivacyKey: []byte(strings.Repeat("l", 32))}}
	if _, e := b.crypt(kept, "contact/con_email/1", false); e == nil {
		t.Error("another key opens it")
	}
	// A file is only read by the name that it was given.
	for _, name := range []string{"", "../state.json", strings.Repeat("a", 31), strings.Repeat("A", 32), strings.Repeat("a", 32) + "/..", strings.Repeat("a", 33)} {
		if path, e := a.blobPath(name); e == nil {
			t.Errorf("%q is a file: %s", name, path)
		}
	}
	for _, key := range []string{"", "?", "c2hvcnQ="} {
		if _, e := sealer(key); e == nil {
			t.Errorf("%q is a key", key)
		}
	}
}

// Who is invited, and when, is asked once.
func TestMeetingsKeepTheirRules(t *testing.T) {
	c := newAgenda(t)
	plan := func(want int, more string) Row {
		t.Helper()
		return c.do("ben", want, `{"do":"plan","title":"x","start":"2026-12-21T10:00","minutes":30`+more+`}`)
	}
	id := num(plan(200, "")["id"])
	a := c.d.a.as(Identity{User: 2, Role: "admin"}).main()
	who := a.planner()
	person := func(want int, values string) string {
		t.Helper()
		in := Row{who.People.Meeting: float64(id), "mep_position": float64(len(a.state.all(who.people.Route)) + 1)}
		if e := json.Unmarshal([]byte("{"+values+"}"), &in); e != nil {
			t.Fatal(e)
		}
		s := a.state.clone()
		_, e := a.applyOperation(&s, *who.people, 0, in, false, "@lines")
		if (e == nil) != (want == 200) {
			t.Fatalf("%s: %v, wanted %d", values, e, want)
		}
		if e != nil {
			return e.Error()
		}
		if e = a.commit(s); e != nil {
			t.Fatal(e)
		}
		return ""
	}
	p := who.People
	user, address := fmt.Sprintf("%q", p.User), fmt.Sprintf("%q", p.Address)
	holds(t, person(422, user+`:3,`+address+`:"kim@shop.example"`), "choose a colleague, a contact or an email address")
	holds(t, person(422, address+`:"  "`), "choose a colleague, a contact or an email address")
	holds(t, person(422, user+`:2`), "is in this meeting already")
	holds(t, person(422, address+`:"kim@shop.example, max@shop.example"`), "one email address")
	person(200, user+`:3`)
	holds(t, person(422, user+`:3`), "in this meeting twice")
	person(200, address+`:"kim@shop.example"`)
	holds(t, person(422, address+`:"KIM@shop.example"`), "in this meeting twice")
	c.d.post("ben", "/api/meetings", `{"mee_name":"Days","mee_start":"2027-05-03T08:00:00Z","mee_end":"2027-05-04T00:00:00Z","mee_whole":true}`, 422)
	c.d.post("ben", "/api/meetings", `{"mee_name":"Long","mee_start":"2027-05-03T08:00:00Z","mee_end":"2027-06-03T08:01:00Z"}`, 422)
	c.d.post("ben", "/api/meetings", `{"mee_name":"None","mee_start":"2027-05-03T08:00:00Z","mee_end":"2027-05-03T08:00:00Z"}`, 422)
}

// Forgetting somebody empties the meetings about them: the title, the place, the
// text and the guests go. Colleagues and other meetings stay.
func TestForgottenMeetings(t *testing.T) {
	c := newAgenda(t)
	ids := []int{}
	for range 2 {
		ids = append(ids, num(c.do("ben", 200, `{"do":"plan","title":"Talk with Quill","start":"2026-12-21T10:00","minutes":30}`)["id"]))
	}
	a := c.d.a.as(Identity{User: 2, Role: "admin"}).main()
	p, s := a.planner(), a.state.clone()
	for i, id := range ids {
		x := s.edit(p.meetings.Route, id)
		x[p.about], x[p.place], x[p.text] = fmt.Sprintf("customers/%d", i+1), "Quill street", "Ring Quill"
		s.Events = append(s.Events, Row{"kind": p.meetings.Alias, "id": float64(id), "text": "Talk with Quill was planned"})
		n := float64(900 + i)
		s.put(p.people.Route, Row{"id": n, "version": 1.0, p.of: float64(id), p.address: "quill@shop.example"})
		s.put(p.people.Route, Row{"id": n + 10, "version": 1.0, p.of: float64(id), p.user: 3.0})
	}
	guests := func(id int) (n, colleagues int) {
		for _, y := range s.where(p.people.Route, p.of, float64(id)) {
			if n++; num(y[p.user]) > 0 {
				colleagues++
			}
		}
		return
	}
	n, colleagues := guests(ids[0])
	gone := a.eraseMeetings(&s, "customers/1")
	if len(gone) != 2 || colleagues == 0 || n != colleagues+1 {
		t.Fatal(gone, n, colleagues)
	}
	x := s.find(p.meetings.Route, ids[0])
	if x[p.title] != fmt.Sprintf("Removed %d", ids[0]) || x[p.place] != nil || x[p.text] != nil || x[p.canceled] != true {
		t.Error(x)
	}
	if left, same := guests(ids[0]); left != colleagues || same != colleagues {
		t.Error("people left:", left, same)
	}
	if told := s.Events[len(s.Events)-2:]; told[0]["text"] != removedText || told[1]["text"] != "Talk with Quill was planned" {
		t.Error("the history:", told)
	}
	x = s.find(p.meetings.Route, ids[1])
	if left, _ := guests(ids[1]); left != n || x[p.title] != "Talk with Quill" || x[p.place] != "Quill street" || x[p.text] != "Ring Quill" {
		t.Error("the other meeting:", x, left)
	}
}

// A schedule runs for records that have one kind of record and not another.
func TestWhomAScheduleConcerns(t *testing.T) {
	field := func(name, kind, ref string) Field { return Field{Name: name, Key: name[4:], Type: kind, Ref: ref} }
	a := &Engine{model: []Resource{
		{Route: "customers", Table: "customer_cus", Fields: []Field{field("cus_id", "integer", "")}},
		{Route: "deals", Table: "deal_dea", Fields: []Field{field("dea_id", "integer", ""), field("dea_customer", "integer", "customers")}},
		{Route: "bills", Table: "bill_bil", Fields: []Field{field("bil_id", "integer", ""), field("bil_customer", "integer", "customers")}},
		{Route: "letters", Table: "letter_let", Fields: []Field{field("let_id", "integer", ""), field("let_customer", "integer", "customers")}},
	}}
	of := func(customers ...float64) (out []Row) {
		for i, id := range customers {
			out = append(out, Row{"id": float64(i + 1), "customer": id})
		}
		return
	}
	a.state = State{Rows: map[string][]Row{"customers": {{"id": 1.0}, {"id": 2.0}, {"id": 3.0}, {"id": 4.0}}, "bills": of(2, 3, 3), "letters": of(3, 4), "deals": of(4, 3, 2, 1)}}
	having, without := map[string]string{"bills": ""}, map[string]string{"letters": ""}
	for _, x := range []struct {
		about string
		of    Routine
		want  string
	}{
		{"all", Routine{Resource: "customers"}, "1 2 3 4"},
		{"having", Routine{Resource: "customers", Having: having}, "2 3"},
		{"without", Routine{Resource: "customers", Without: without}, "1 2"},
		{"both", Routine{Resource: "customers", Having: having, Without: without}, "2"},
		{"through a link", Routine{Resource: "deals", Of: "dea_customer", Having: having, Without: without}, "3"},
	} {
		var ids []string
		for _, y := range a.chosenBy(x.of) {
			ids = append(ids, fmt.Sprint(y["id"]))
		}
		if got := strings.Join(ids, " "); got != x.want {
			t.Errorf("%s: %s, wanted %s", x.about, got, x.want)
		}
	}
}

// A line that something else names stays, unless that link may be emptied.
func TestLinesInUseStay(t *testing.T) {
	d := started(t, Options{Dir: leases(t, `{"name":"use_count"`, `{"name":"use_lsl_also_fk","label":"Also","type":"integer","description":"A field.","optional":true},{"name":"use_count"`), HoldSchedules: true,
		Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}}})
	d.post("boss", "/api/leases", `{"lse_name":"A","lse_start":"2027-01-01","lse_next":"2027-01-01","lease_lines":[{"lsl_name":"Seat","lsl_price":10},{"lsl_name":"Desk","lsl_price":20},{"lsl_name":"Call","lsl_kind":"Used","lsl_price":1}]}`, 200)
	d.post("boss", "/api/uses", `{"use_lsl_fk":3,"use_lsl_also_fk":2,"use_count":1,"use_date":"2027-01-01"}`, 200)
	keep := func(ids string, want int) {
		t.Helper()
		d.send("boss", "PATCH", "/api/leases/1", "application/json", strings.NewReader(fmt.Sprintf(`{"lse_version":%v,"lease_lines":[%s]}`, d.a.state.find("leases", 1)["version"], ids)), want)
	}
	keep(`{"lsl_id":1},{"lsl_id":3}`, 422)
	if x := d.a.state.find("uses", 1); num(x["lsl_also_fk"]) != 2 || d.a.state.find("lease_lines", 2) == nil {
		t.Fatal(x)
	}
	keep(`{"lsl_id":2},{"lsl_id":3}`, 200)
}

// A name goes out of whatever holds it, also deep in a list.
func TestForgottenNameInsideLists(t *testing.T) {
	names := []alias{{regexp.MustCompile("(?i)Zoe Lamb"), "lamb"}}
	in := map[string]any{"people": []any{"Zoe Lamb", map[string]any{"who": []any{1.0, "with Zoe Lamb"}}}, "city": "Oslo"}
	out, changed := namelessIn(in, names)
	if text := fmt.Sprint(out); !changed || strings.Contains(text, "Zoe") || !strings.Contains(text, "Oslo") {
		t.Fatal(text, changed)
	}
	if _, changed = namelessIn([]any{"Oslo", 1.0, nil}, names); changed {
		t.Fatal("changed what names nobody")
	}
}

// What a merge keeps to take it back is as private as the records were.
func TestMergeNotesAreSealed(t *testing.T) {
	a := started(t, Options{Dir: "../apps/fieldwork", PrivacyKey: bytes.Repeat([]byte{7}, 32)}).a
	r := *a.resource("contacts")
	j := joining{Row: Row{"con_name": "Zoe Lamb", "con_acc_fk": 1.0}, Given: map[string]given{"con_email": {"old@acme.example", "new@acme.example"}, "con_phone": {nil, "555-0100"}}}
	was := string(encode(j))
	if e := a.sealJoining(r, &j, true); e != nil {
		t.Fatal(e)
	}
	for _, s := range []string{"Zoe", "old@acme", "new@acme", "555-0100"} {
		if strings.Contains(string(encode(j)), s) {
			t.Errorf("%s can be read in %s", s, encode(j))
		}
	}
	if e := a.sealJoining(r, &j, false); e != nil || string(encode(j)) != was {
		t.Fatal(string(encode(j)), e)
	}
}

// A record is not called by a field that only a few may read, not even where the
// names of people may be shown.
func TestTitlesKeepPrivateFields(t *testing.T) {
	personal := &DataPolicy{Class: "personal", Subject: "contact", Purpose: "sales"}
	r := Resource{Route: "people", Table: "person_per", Fields: []Field{{Name: "per_id", Key: "id", Type: "integer"}, {Name: "per_name", Key: "name", Type: "string", Privacy: personal}}}
	a := &Engine{model: []Resource{r}}
	x := Row{"id": 7.0, "name": "Ann Bee"}
	if got := a.readTitle(r, x); got != "Ann Bee" {
		t.Error(got)
	}
	if got := a.recordTitle(r, x); got != "Ann Bee" && !strings.Contains(got, "#7") {
		t.Error(got)
	}
	r.Fields = slices.Clone(r.Fields)
	r.Fields[1].Private = true
	a.model = []Resource{r}
	if got := a.readTitle(r, x); strings.Contains(got, "Ann") {
		t.Error("the title tells a private name:", got)
	}
}

// The small form for a new record asks for a field that a company requires, but
// only from those who may fill it in.
func TestSmallFormAsksWhomItMay(t *testing.T) {
	r := Resource{Route: "customers", Table: "customer_cus", Fields: []Field{{Name: "cus_id", Key: "id", Type: "integer"}, {Name: "cus_name", Key: "name", Type: "string"},
		{Name: "cus_x_margin", Key: "x_margin", Type: "number", Optional: true, Own: &OwnField{Required: true, Guarded: true, Changed: []string{"boss"}}}}}
	a := &Engine{model: []Resource{r}}
	a.config.Presentation = map[string]Presentation{"customers": {Quick: []string{"cus_name"}}}
	for role, want := range map[string]int{"": 2, "boss": 2, "seller": 1} {
		a.policy, a.actor = nil, Identity{User: 1, Role: role}
		if role != "" {
			a.policy = &Policy{Create: []string{"customers"}}
		}
		if got := a.quickFields("customers"); len(got) != want {
			t.Errorf("%q is asked for %d fields, and not %d", role, len(got), want)
		}
	}
}

// The log of one person has no lines about another, a link that waits says until
// when, and a step that waited too long is gone.
func TestAccountsInAFile(t *testing.T) {
	now := time.Now()
	p := &accountPage{}
	for i, who := range []int{1, 2, 1, 3} {
		p.note(accountNote{Account: who, What: fmt.Sprint("step ", i+1)})
	}
	told := func(id, before, limit int) (out string) {
		list, e := p.notes(id, before, limit)
		if e != nil {
			t.Fatal(e)
		}
		for _, x := range list {
			out += x.What + ";"
		}
		return
	}
	for _, c := range []struct {
		id, before, limit int
		want              string
	}{{1, 0, 9, "step 3;step 1;"}, {2, 0, 9, "step 2;"}, {0, 0, 9, "step 4;step 3;step 2;step 1;"}, {0, 3, 9, "step 2;step 1;"}, {1, 3, 9, "step 1;"}, {0, 0, 2, "step 4;step 3;"}} {
		if got := told(c.id, c.before, c.limit); got != c.want {
			t.Errorf("%d before %d, %d at most: %s", c.id, c.before, c.limit, got)
		}
	}
	p.link(invitation{Hash: "a", Account: 2, Expires: now})
	if out, e := p.links(); e != nil || len(out) != 1 || !out[2].Equal(now) {
		t.Error(out, e)
	}
	p.pend(pending{Hash: "h", Kind: "second", Expires: now.Add(time.Minute)})
	for hash, at := range map[string]time.Time{"h": now.Add(2 * time.Minute), "x": now} {
		if x, e := p.pending(hash, at); x != nil || e != nil {
			t.Error(hash, x, e)
		}
	}
	if x, _ := p.pending("h", now); x == nil || x.Kind != "second" {
		t.Error("the step is gone too early")
	}
}

// Only the list that has it forgets people with an action.
func TestWhichListForgets(t *testing.T) {
	a := &Engine{config: Config{Actions: map[string]Action{"erase": {Resource: "applicants", Forgets: &Forgets{}}, "close": {Resource: "jobs"}}}}
	if a.forgetter("applicants") == nil || a.forgetter("jobs") != nil || a.forgetter("customers") != nil {
		t.Error("the wrong list forgets people")
	}
}

// An action that needs some amount refuses without one, while there is something
// left to give it for.
func TestActionNeedsAnAmount(t *testing.T) {
	r := Resource{Route: "bills", Table: "bill_bil", Fields: []Field{{Name: "bil_id", Key: "id", Type: "integer"}, {Name: "bil_open", Key: "open", Type: "number"}, {Name: "bil_cash", Key: "cash", Type: "number"}, {Name: "bil_card", Key: "card", Type: "number"}}}
	a := &Engine{model: []Resource{r}}
	d := Action{Resource: "bills", Inputs: []string{"bil_cash", "bil_card"}, Amount: &SomeAmount{Of: []string{"bil_cash", "bil_card"}, While: "bil_open", Refusal: "Fill in what was paid."}}
	for _, c := range []struct {
		open, cash, card float64
		refused          bool
	}{{10, 0, 0, true}, {10, 4, 0, false}, {10, 0, 4, false}, {0, 0, 0, false}} {
		_, e := a.actionValues(d, Row{"id": 1.0, "open": c.open}, Row{"id": 1.0, "bil_version": 1.0, "bil_cash": c.cash, "bil_card": c.card})
		if (e != nil) != c.refused || e != nil && e.Error() != d.Amount.Refusal {
			t.Error(c, e)
		}
	}
}

// A page that is printed has every name with its amount, also in the list of
// sums below it.
func TestPaperHasTheAmounts(t *testing.T) {
	root, e := readMarkup([]byte(`<main><h1>Invoice</h1><table><thead><tr><th>Item</th><th data-number>Price</th></tr></thead><tbody><tr><td>Lamp</td><td data-number>10.25</td></tr></tbody></table><dl data-sums><div><dt>Tax</dt><dd>2.15</dd></div><div data-total><dt>To pay</dt><dd>12.40</dd></div></dl></main>`))
	if e != nil {
		t.Fatal(e)
	}
	l, text := &pdfLayout{}, ""
	for _, b := range l.blocks(root, pdfStyle{size: 9, ink: pdfBlack}, 40, 500) {
		for _, op := range b.ops {
			text += op.text + " "
		}
	}
	if l.err != nil {
		t.Fatal(l.err)
	}
	for _, want := range []string{"Invoice", "Item", "Price", "Lamp", "10.25", "Tax", "2.15", "pay", "12.40"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q on paper: %s", want, text)
		}
	}
}

// The number of a record that was dropped is not given to another one.
func TestDroppedNumbersStayAway(t *testing.T) {
	d := started(t, Options{Dir: "../apps/fieldwork", File: filepath.Join(t.TempDir(), "state.json"), Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}}})
	s := d.a.state.clone()
	r := *d.a.resource("contacts")
	made, e := d.a.applyOperation(&s, r, 0, Row{"con_name": "Ann", "con_title": "Buyer", "con_role": "Champion", "con_acc_fk": 1.0, "con_email": "ann@example.com", "con_phone": "", "con_usr_owner_fk": 1.0}, true, "")
	if e != nil {
		t.Fatal(e)
	}
	id := num(made["id"])
	if e = d.a.drop(&s, r, id); e != nil || s.find("contacts", id) != nil || s.Sequences["contacts"] < id {
		t.Error(e, s.find("contacts", id), s.Sequences["contacts"], "after", id)
	}
}

// Whoever is forgotten by address is gone from the conversations of a mailbox:
// from the subject, and from the people in it.
func TestForgottenConversation(t *testing.T) {
	p := openPost(t)
	p.comes("Zoe Lamb <zoe.lamb@shop.example>", "ada@us.example", "About Zoe Lamb", "Text")
	p.comes("Kim <kim@shop.example>", "ada@us.example", "Something else", "Text")
	k := p.a.post()
	s := p.a.state.clone()
	find := func(word string) (n int) {
		for _, x := range s.all(k.talks.Route) {
			if strings.Contains(string(encode(x)), word) {
				n++
			}
		}
		return
	}
	if find("Zoe Lamb") != 1 || find("Something else") != 1 {
		t.Fatal(s.all(k.talks.Route))
	}
	k.forget(&s, "", "zoe.lamb@shop.example")
	if find("Zoe") != 0 || find(erasedMail) != 1 || find("Something else") != 1 {
		t.Error(s.all(k.talks.Route))
	}
}

// What texts call somebody: a whole name, an address and a telephone number. A
// name of one word could be anybody.
func TestWhatSomebodyIsCalled(t *testing.T) {
	a := started(t, Options{Dir: "../apps/fieldwork"}).a
	s := a.state.clone()
	x := s.edit("contacts", 201)
	x["name"], x["phone"], x["email"], x["title"] = "Elena Brooks", "202-555-0110", "elena@north.example", "Manager"
	known := func() (out []string) {
		text := "Elena Brooks, 202-555-0110, elena@north.example, Manager"
		for _, n := range a.aliases(&s, "contacts", []int{201}, &Forgets{Fields: []string{"con_name", "con_phone", "con_email", "con_title"}}) {
			out = append(out, n.pattern.FindString(text))
		}
		slices.Sort(out)
		return
	}
	if got := strings.Join(known(), "|"); !strings.Contains(got, "Elena Brooks") || !strings.Contains(got, "202-555-0110") || !strings.Contains(got, "elena@north.example") || strings.Contains(got, "Manager") {
		t.Error(got)
	}
	x["name"] = "Elena"
	if got := strings.Join(known(), "|"); strings.Contains(got, "Elena") {
		t.Error("a name of one word:", got)
	}
}

// A month that did not begin yet has the last rate that is known, and a month
// that goes has the average of the days so far.
func TestRateOfAMonth(t *testing.T) {
	c := &translator{today: "2026-03-02", months: map[string]*big.Rat{}, rates: []aRate{{"2026-01-01", big.NewRat(1, 1)}, {"2026-03-02", big.NewRat(2, 1)}}}
	for when, want := range map[string]*big.Rat{"2026-02": big.NewRat(1, 1), "2026-03": big.NewRat(3, 2), "2026-09": big.NewRat(2, 1), "2026-03-01": big.NewRat(1, 1)} {
		if got := c.worth(when, ""); got.Cmp(want) != 0 {
			t.Errorf("%s: %v, and not %v", when, got, want)
		}
	}
}

// What is made or bought for one day covers that day. The next one asks only for
// what it needs itself.
func TestSupplyAsksOnce(t *testing.T) {
	d := started(t, Options{Dir: bakery(t), File: filepath.Join(t.TempDir(), "state.json"), HoldSchedules: true, Now: func() time.Time { return time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC) },
		Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}}})
	d.post("boss", "/api/sales", `{"sal_name":"Party","sal_goo_fk":1,"sal_quantity":10,"sal_due":"2026-12-28"}`, 200)
	d.post("boss", "/api/sales", `{"sal_name":"Fair","sal_goo_fk":1,"sal_quantity":6,"sal_due":"2027-01-11"}`, 200)
	var out struct{ Rows []Row }
	if e := json.Unmarshal([]byte(d.get("boss", "/api/supply/week", 200)), &out); e != nil {
		t.Fatal(e)
	}
	got := []string{}
	for _, x := range out.Rows {
		if x["title"] == "Cake" {
			got = append(got, fmt.Sprint(x["due"], " ", x["quantity"]))
		}
	}
	slices.Sort(got)
	if want := []string{"2026-12-28 10", "2027-01-11 6"}; !slices.Equal(got, want) {
		t.Errorf("cakes: %v, and not %v", got, want)
	}
}

// The styled text of an email goes with the plain one when somebody is erased.
func TestForgottenStyledText(t *testing.T) {
	p := openPost(t)
	p.comes("Zoe Lamb <zoe@shop.example>", "ada@us.example", "Hello", "Text")
	m, s := p.a.mailing(), p.a.state.clone()
	id := num(s.all(m.r.Route)[0]["id"])
	x := s.edit(m.r.Route, id)
	x[m.about], x[m.styled] = "shops/1", "<p>Regards, <b>Zoe Lamb</b></p>"
	m.forget(p.a, &s, "shops", 1)
	if x = s.find(m.r.Route, id); strings.Contains(string(encode(x)), "Zoe") || x[m.body] != erasedMail {
		t.Error(x)
	}
}

// Who writes to a mailbox is told only to those who may see its conversations,
// whichever number the line about that person has.
func TestPeopleOfAClosedMailbox(t *testing.T) {
	p := openPost(t)
	p.comes("Zoe <zoe@shop.example>", "ada@us.example, kim@shop.example, lin@shop.example", "One", "Text")
	p.comes("Ann <ann@shop.example>", "sales@us.example", "Two", "Text")
	p.comes("Bob <bob@shop.example>", "ada@us.example", "Three", "Text")
	k, a := p.a.post(), p.as(3, "helper")
	of, open, closed := k.others.field(p.a.config.Mail.Boxes.Others.Conversation), 0, 0
	for _, x := range p.a.state.all(k.others.Route) {
		long := Row{}
		for _, f := range k.others.Fields {
			long[f.Name] = x[f.Key]
		}
		want := k.level(p.talk(num(x[of.Key]))) != shareAll
		if want {
			closed++
		} else {
			open++
		}
		for short, y := range map[bool]Row{true: x, false: long} {
			if got := a.sealedMail(*k.others, y, short); got != want {
				t.Errorf("%v closed: %v, and not %v", y, got, want)
			}
		}
	}
	if open == 0 || closed < 3 {
		t.Error("open", open, "closed", closed)
	}
}
