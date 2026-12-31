package binnenkern_test

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	bk "github.com/ckluis/binnenkern/framework"
)

// ear reads the stream of one page.
type ear struct {
	t     *testing.T
	lines chan string
	stop  func()
	code  int
}

func hear(t *testing.T, site, token string, about ...string) *ear {
	t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	r, _ := http.NewRequestWithContext(ctx, "GET", site+"/api/live?"+url.Values{"about": about}.Encode(), nil)
	r.Header.Set("Authorization", "Bearer "+token)
	w, e := http.DefaultClient.Do(r)
	if e != nil {
		stop()
		t.Fatal(e)
	}
	x := &ear{t, make(chan string, 200), stop, w.StatusCode}
	t.Cleanup(stop)
	go func() {
		defer close(x.lines)
		defer w.Body.Close()
		name := ""
		for s := bufio.NewScanner(w.Body); s.Scan(); {
			if v, ok := strings.CutPrefix(s.Text(), "event: "); ok {
				name = v + " "
			}
			if v, ok := strings.CutPrefix(s.Text(), "data: "); ok {
				x.lines <- name + v
				name = ""
			}
		}
	}()
	return x
}

// until waits for a line with a text and gives everything heard so far.
func (x *ear) until(want string) string {
	x.t.Helper()
	all, late := "", time.After(8*time.Second)
	for {
		select {
		case line, ok := <-x.lines:
			if all += line + "\n"; strings.Contains(line, want) {
				return all
			}
			if !ok {
				x.t.Fatalf("the stream ended without %s:\n%s", want, all)
			}
		case <-late:
			x.t.Fatalf("never heard %s:\n%s", want, all)
		}
	}
}

// calm gives what is heard in half a second.
func (x *ear) calm() string {
	all, late := "", time.After(500*time.Millisecond)
	for {
		select {
		case line, ok := <-x.lines:
			if !ok {
				return all
			}
			all += line + "\n"
		case <-late:
			return all
		}
	}
}

// Set BK_TALK_TEST_DATABASE to repeat the same steps on PostgreSQL, where a
// second server hears of the changes of the first.
func TestLiveStream(t *testing.T) {
	o := bk.Options{Dir: talking(t), DatabaseURL: os.Getenv("BK_TALK_TEST_DATABASE")}
	if o.DatabaseURL != "" {
		o.InitDatabase = true
		x, e := bk.Open(o)
		if e != nil {
			t.Fatal(e)
		}
		x.Close()
		o.InitDatabase = false
	}
	o.Identities = []bk.Identity{{Login: "ben", User: 2, Role: "seller", Secret: "ben"}, {Login: "ada", User: 1, Role: "seller", Secret: "ada"}, {Login: "admin", User: 1, Role: "admin", Secret: "admin"}}
	for _, keep := range []int{0, -1} {
		if keep < 0 && o.DatabaseURL == "" {
			break
		}
		o.KeepRows = keep
		streams(t, o)
	}
}

func streams(t *testing.T, o bk.Options) {
	t.Helper()
	first, e := bk.Open(o)
	if e != nil {
		t.Fatal(e)
	}
	defer first.Close()
	one := httptest.NewServer(first.Handler())
	defer one.Close()
	defer first.Quiet()
	two := one
	if o.DatabaseURL != "" {
		second, e := bk.Open(o)
		if e != nil {
			t.Fatal(e)
		}
		defer second.Close()
		two = httptest.NewServer(second.Handler())
		defer two.Close()
		defer second.Quiet()
	}
	send := func(token, path, kind, body string, want int) string {
		t.Helper()
		r, _ := http.NewRequest("POST", one.URL+path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", kind)
		r.Header.Set("Accept", "application/json")
		w, e := http.DefaultClient.Do(r)
		if e != nil {
			t.Fatal(e)
		}
		defer w.Body.Close()
		b := new(strings.Builder)
		bufio.NewReader(w.Body).WriteTo(b)
		if w.StatusCode != want {
			t.Fatalf("%s %s: %d %s", path, body, w.StatusCode, b)
		}
		return b.String()
	}
	form := "application/x-www-form-urlencoded"
	order := func(owner string) string {
		t.Helper()
		s := send("admin", "/api/orders", "application/json", `{"sor_name":"Desks","sor_date":"2026-01-09","sor_usr_fk":`+owner+`,"order_lines":[{"sol_prd_fk":2,"sol_quantity":1,"sol_price":70}]}`, 200)
		_, s, _ = strings.Cut(s, `"sor_id":`)
		return "orders/" + s[:strings.IndexAny(s, ",}")]
	}
	hers, his := order("1"), order("2")
	if x := hear(t, two.URL, "wrong"); x.code != 401 {
		t.Fatalf("a stranger listens: %d", x.code)
	}
	admin, ben, ada := hear(t, two.URL, "admin", his), hear(t, two.URL, "ben", his, hers), hear(t, two.URL, "ada", his)
	for _, x := range []*ear{admin, ben, ada} {
		x.until(`"start":true`)
	}
	admin.until("people [1,2]")
	ben.calm()
	ada.calm()
	admin.calm()

	// A list that changed is named to those who have it.
	order("2")
	has(t, admin.until("orders"), `order_lines,orders"`, `"more":false`)
	has(t, ben.until("orders"), `"lists":"orders"`, `"more":false`)
	ben.calm()
	ada.calm()
	admin.calm()

	// A message reaches those who look at the record and may read it. The stream
	// holds nothing that was written.
	send("ben", "/api/discussions", form, url.Values{"about": {his}, "text": {"Secret plans"}}.Encode(), 200)
	heard := ben.until("messages")
	without(t, heard, "Secret", `"more":true`)
	has(t, admin.until("messages"), "messages")
	if s := ada.calm(); strings.Contains(s, "messages") || strings.Contains(s, `"lists":"`) && !strings.Contains(s, `"lists":""`) {
		t.Fatalf("somebody without the record hears of a message:\n%s", s)
	}

	// Who writes is told to the others at the same record, and only about a
	// record that the writer can open.
	send("admin", "/api/live", form, url.Values{"about": {his}}.Encode(), 204)
	has(t, ben.until("writing"), `"about":"`+his+`"`, `"name":"Ada`)
	send("admin", "/api/live", form, url.Values{"about": {his}, "done": {"1"}}.Encode(), 204)
	has(t, ben.until("writing"), `"done":true`)
	// Where somebody points on a canvas goes the same way, without a mark that
	// they write. Anything that is no place is not passed on as one.
	send("admin", "/api/live", form, url.Values{"about": {his}, "spot": {"-120,40"}}.Encode(), 204)
	pointed := ben.until("writing")
	has(t, pointed, `"spot":"-120,40"`, `"name":"Ada`)
	without(t, pointed, `"done"`)
	send("admin", "/api/live", form, url.Values{"about": {his}, "spot": {"<b>"}}.Encode(), 204)
	without(t, ben.until("writing"), "spot", "<b>")
	send("ada", "/api/live", form, url.Values{"about": {his}, "spot": {"1,1"}}.Encode(), 404)
	send("ada", "/api/live", form, url.Values{"about": {his}}.Encode(), 404)
	if s := ada.calm() + ben.calm(); strings.Contains(s, "writing") {
		t.Fatalf("somebody hears of writing they cannot see:\n%s", s)
	}
	if first.Quiet(); o.DatabaseURL == "" {
		for range admin.lines {
		}
	}
}

// A person who leaves is gone after a while, and nobody opens streams without end.
func TestStreamLimits(t *testing.T) {
	t.Parallel()
	a, e := bk.Open(bk.Options{Dir: talking(t), Identities: []bk.Identity{{Login: "ben", User: 2, Role: "seller", Secret: "ben"}, {Login: "admin", User: 1, Role: "admin", Secret: "admin"}}})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	site := httptest.NewServer(a.Handler())
	defer site.Close()
	defer a.Quiet()
	r, _ := http.NewRequest("PUT", site.URL+"/api/live", nil)
	w, e := http.DefaultClient.Do(r)
	if e != nil || w.StatusCode != 405 || w.Header.Get("Allow") != "GET, POST" {
		t.Fatal(e, w)
	}
	w.Body.Close()
	admin := hear(t, site.URL, "admin")
	admin.until("people [1]")
	var open []*ear
	for i := 0; i < 20; i++ {
		x := hear(t, site.URL, "ben")
		if x.code != 200 {
			t.Fatalf("page %d: %d", i+1, x.code)
		}
		open = append(open, x)
	}
	if x := hear(t, site.URL, "ben"); x.code != 204 {
		t.Fatalf("one page too many: %d", x.code)
	}
	admin.until("people [1,2]")
	for _, x := range open[1:] {
		x.stop()
	}
	// One page is enough to stay, also after the time to come back.
	time.Sleep(7 * time.Second)
	open[0].stop()
	time.Sleep(6 * time.Second)
	if s := admin.calm(); strings.Contains(s, "people [1]") {
		t.Fatalf("gone too early:\n%s", s)
	}
	admin.until("people [1]")
	if x := hear(t, site.URL, "ben"); x.code != 200 {
		t.Fatalf("no room again: %d", x.code)
	}
	admin.until("people [1,2]")
}
