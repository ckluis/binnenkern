package binnenkern

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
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
