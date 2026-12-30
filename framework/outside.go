package binnenkern

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

// AutomationServices are the outside services that rules can call. An
// administrator adds them while the application runs. The address and the key
// are encrypted, because the address alone is often enough to get in.
type AutomationServices struct {
	Resource, Name, Host, Secret string
	// Repeats says that the service ignores a call it already had.
	Repeats string
}

// AutomationCalls is what goes to a service. A call is saved together with the
// rest of its run, and a worker makes it afterwards. So nothing leaves for a
// change that was not saved, and nobody waits for a slow service.
type AutomationCalls struct {
	Resource, Run, Service, Status, At, Next, Tries, Request, Detail string
}

const (
	callCalling = "Calling"
	callLeft    = "Left"

	mostServices  = 50
	mostSent      = 30
	callTries     = 6
	callsAtOnce   = 8
	callFor       = 20 * time.Second
	callLease     = 2 * time.Minute
	mostCallBytes = 16000
	erasedCall    = "[removed]"
)

var (
	callStates  = []string{runWaiting, callCalling, runDone, runFailed, callLeft}
	callMethods = []string{"POST", "PUT", "PATCH", "DELETE"}
	partName    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,60}(\.[A-Za-z0-9_-]{1,60}){0,3}$`)
	headerName  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]{0,60}$`)
	// The client writes these itself.
	ownHeaders = []string{"host", "content-length", "content-type", "connection", "transfer-encoding", "te", "trailer", "upgrade", "idempotency-key", "user-agent", "expect", "proxy-authorization"}
)

func (a *Engine) checkServices() error {
	c := a.config.Automations
	if c.Services == nil && c.Calls == nil {
		return nil
	}
	if c.Services == nil || c.Calls == nil {
		return fmt.Errorf("automations need both Services and Calls to reach outside")
	}
	v, k := c.Services, c.Calls
	if e := a.checkKept("automations", v.Resource, []wantedField{{v.Name, "string", "", false, false, ""}, {v.Host, "string", "", false, false, ""}, {v.Repeats, "boolean", "", false, false, ""}}); e != nil {
		return e
	}
	if f := a.resource(v.Resource).field(v.Secret); f == nil || f.Type != "string" || !f.Private || f.Privacy == nil || f.Privacy.Class != "restricted" {
		return fmt.Errorf("%s needs to be private, with the privacy class restricted", v.Secret)
	}
	if e := a.checkKept("automations", k.Resource, []wantedField{
		{k.Run, "integer", c.Runs.Resource, false, true, ""}, {k.Service, "integer", v.Resource, false, false, ""}, {k.Status, "string", "", false, false, ""}, {k.At, "string", "", false, false, ""},
		{k.Next, "string", "", false, true, ""}, {k.Tries, "integer", "", false, false, ""}, {k.Request, "string", "", false, true, "text"}, {k.Detail, "string", "", false, true, "text"},
	}); e != nil {
		return e
	}
	if states := a.resource(k.Resource).field(k.Status).Enum; !slices.Equal(states, callStates) {
		return fmt.Errorf("%s needs the values %v", k.Status, callStates)
	}
	return nil
}

// dialing reads and writes the services and the calls.
type dialing struct {
	*automating
	services, calls                               *Resource
	title, host, secret, repeats                  string
	run, service, status, at, next, tries, detail string
	request                                       string
}

func (c *automating) dialing() *dialing {
	if c == nil || c.Services == nil || c.Calls == nil {
		return nil
	}
	v, k := c.full.resource(c.Services.Resource), c.full.resource(c.Calls.Resource)
	key := func(r *Resource, name string) string { return r.field(name).Key }
	return &dialing{automating: c, services: v, calls: k,
		title: key(v, c.Services.Name), host: key(v, c.Services.Host), secret: key(v, c.Services.Secret), repeats: key(v, c.Services.Repeats),
		run: key(k, c.Calls.Run), service: key(k, c.Calls.Service), status: key(k, c.Calls.Status), at: key(k, c.Calls.At), next: key(k, c.Calls.Next), tries: key(k, c.Calls.Tries), detail: key(k, c.Calls.Detail), request: key(k, c.Calls.Request)}
}

func (d *dialing) nameOf(s *State, call Row) string {
	return cmp.Or(argString(s.find(d.services.Route, num(call[d.service])), d.title), "A service")
}

// access is how to reach a service. It is only ever stored encrypted.
type access struct {
	Address string `json:"address"`
	Header  string `json:"header,omitempty"`
	Value   string `json:"value,omitempty"`
	// Sign is a key that both sides know, to prove who a call comes from.
	Sign string `json:"sign,omitempty"`
}

// without takes the address and the key out of what a service says. It may
// repeat only the last word of a key, or only the path of the address.
func (x access) without(text string) string {
	list := append(strings.Fields(x.Value), x.Value, x.Address, x.Sign)
	if u, e := url.Parse(x.Address); e == nil {
		list = append(list, u.RequestURI(), u.EscapedPath(), u.Path, u.RawQuery)
	}
	slices.SortFunc(list, func(x, y string) int { return len(y) - len(x) })
	for _, secret := range list {
		if len(secret) > 3 && !strings.EqualFold(secret, "bearer") && !strings.EqualFold(secret, "basic") {
			text = strings.ReplaceAll(text, secret, "…")
		}
	}
	return text
}

// callRequest is a call as it waits. Key stays the same for every try.
type callRequest struct {
	Method string `json:"method"`
	Path   string `json:"path,omitempty"`
	Key    string `json:"key"`
	Body   string `json:"body,omitempty"`
	// Sealed is the body of an event, encrypted until it goes out.
	Sealed string `json:"sealed,omitempty"`
}

// serviceKey is a file next to the files that people add. It is never in the
// database, so a copy of the database alone gives no access to a service.
func (a *Engine) serviceKey(create bool) (string, error) {
	path := filepath.Join(a.fileDir(), "services.key")
	raw, e := os.ReadFile(path)
	if !os.IsNotExist(e) || !create {
		return string(raw), e
	}
	if e = os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return "", e
	}
	secret := make([]byte, 32)
	rand.Read(secret)
	draft := path + "." + hex.EncodeToString(secret[:4])
	defer os.Remove(draft)
	if e = writePrivate(draft, []byte(base64.StdEncoding.EncodeToString(secret))); e != nil {
		return "", e
	}
	// Another server may have made one meanwhile. The first one counts.
	if e = os.Link(draft, path); e != nil && !os.IsExist(e) {
		return "", e
	}
	raw, e = os.ReadFile(path)
	return string(raw), e
}

// sealAccess binds what it encrypts to the host, so that nobody can send a key
// to another place by changing a word in the database.
func (a *Engine) sealAccess(host string, x access) (string, error) {
	return a.seal(a.accessContext(host), x)
}

// seal encrypts something with the key for services. It can only be read again
// in the same context.
func (a *Engine) seal(context []byte, x any) (string, error) {
	key, e := a.serviceKey(true)
	if e != nil {
		return "", fmt.Errorf("the key for services cannot be written")
	}
	box, e := sealer(strings.TrimSpace(key))
	if e != nil {
		return "", e
	}
	return base64.StdEncoding.EncodeToString(box.Seal(nil, nil, encode(x), context)), nil
}
func (a *Engine) unseal(context []byte, sealed string, x any) error {
	key, e := a.serviceKey(false)
	if e != nil {
		return e
	}
	box, e := sealer(strings.TrimSpace(key))
	if e != nil {
		return e
	}
	raw, e := base64.StdEncoding.DecodeString(sealed)
	if e != nil {
		return e
	}
	if raw, e = box.Open(nil, nil, raw, context); e != nil {
		return e
	}
	return json.Unmarshal(raw, x)
}

func (a *Engine) accessContext(host string) []byte {
	return encode([]string{a.config.Name, a.opt.Tenant, a.opt.Company, "service", host})
}

func (a *Engine) openAccess(host, sealed string) (access, error) {
	var x access
	if a.unseal(a.accessContext(host), sealed, &x) != nil {
		return access{}, fmt.Errorf("the address of this service cannot be read any more. An administrator can enter it again")
	}
	return x, nil
}

// Addresses

// The parts of the internet that belong to one network, or to none.
var closedNets = func() []netip.Prefix {
	var out []netip.Prefix
	for _, text := range []string{"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "192.168.0.0/16", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/3",
		// These carry an old address inside a new one, or are for examples.
		"2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20"} {
		out = append(out, netip.MustParsePrefix(text))
	}
	return out
}()

// outsideAddress tells whether an address is on the open internet.
func outsideAddress(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || ip.Zone() != "" || ip.Is6() && !netip.MustParsePrefix("2000::/3").Contains(ip) {
		return false
	}
	return !slices.ContainsFunc(closedNets, func(p netip.Prefix) bool { return p.Contains(ip) })
}

func hostPort(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80"}[u.Scheme]
	}
	return net.JoinHostPort(strings.ToLower(u.Hostname()), cmp.Or(port, "443"))
}

func (a *Engine) insideService(u *url.URL) bool {
	return slices.ContainsFunc(a.main().opt.InsideServices, func(x string) bool { return strings.EqualFold(x, hostPort(u)) })
}

// serviceAddress reads the address of a service. The worker checks once more
// where the name leads to, at the moment it connects.
func (a *Engine) serviceAddress(text string) (*url.URL, error) {
	u, e := url.Parse(strings.TrimSpace(text))
	if e != nil || u.Hostname() == "" || u.Opaque != "" || len(text) > 2000 {
		return nil, fmt.Errorf("write the whole address, such as https://hooks.example.com/orders")
	}
	if u.User != nil || u.Fragment != "" {
		return nil, fmt.Errorf("leave the name, the password and the part after # out of the address")
	}
	if a.insideService(u) && (u.Scheme == "http" || u.Scheme == "https") {
		return u, nil
	}
	if u.Scheme != "https" {
		return nil, fmt.Errorf("the address has to start with https://")
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	ip, e := netip.ParseAddr(host)
	if e == nil && !outsideAddress(ip) || e != nil && (!strings.Contains(host, ".") || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal")) {
		return nil, errInside
	}
	return u, nil
}

var errInside = fmt.Errorf("this address is inside the network of the server, so automations cannot call it")

// serviceClient makes one call and nothing else. It follows no redirect, uses
// no proxy, and looks at the address it really connects to, so that a name
// cannot lead inside after it was checked.
func (a *Engine) serviceClient(u *url.URL) *http.Client {
	d := net.Dialer{Timeout: 8 * time.Second}
	if !a.insideService(u) {
		d.Control = func(_, address string, _ syscall.RawConn) error {
			at, e := netip.ParseAddrPort(address)
			if e != nil || !outsideAddress(at.Addr()) {
				return errInside
			}
			return nil
		}
	}
	return &http.Client{Timeout: callFor, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		// A connection of its own for each call: Go repeats a call by itself when
		// an older connection breaks, and here only the rules below decide that.
		Transport: &http.Transport{DialContext: d.DialContext, DisableKeepAlives: true, TLSHandshakeTimeout: 8 * time.Second, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, MaxResponseHeaderBytes: 64 << 10}}
}

// callFault says why a call failed, whether another try can help, and whether
// it is certain that the service did nothing yet.
type callFault struct {
	text           string
	again, certain bool
	after          time.Duration
}

func (f *callFault) Error() string { return f.text }

// ring makes a call. It holds no lock and no part of the state.
func (a *Engine) ring(ctx context.Context, x access, q callRequest) (string, error) {
	base, e := a.serviceAddress(x.Address)
	if e != nil {
		return "", &callFault{text: e.Error()}
	}
	u, e := joinPath(base, q.Path)
	if e != nil {
		return "", &callFault{text: e.Error()}
	}
	arrived := false
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { arrived = true }})
	req, e := http.NewRequestWithContext(ctx, q.Method, u.String(), strings.NewReader(q.Body))
	if e != nil {
		return "", &callFault{text: "the address of this service is not right"}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Binnenkern")
	req.Header.Set("Idempotency-Key", q.Key)
	if x.Header != "" {
		req.Header.Set(x.Header, x.Value)
	}
	if x.Sign != "" {
		stamp := strconv.FormatInt(time.Now().Unix(), 10)
		req.Header.Set("X-BK-Time", stamp)
		req.Header.Set("X-BK-Signature", signature(x.Sign, stamp, q.Body))
	}
	client := a.serviceClient(base)
	res, e := client.Do(req)
	if e != nil {
		// The error of the client holds the address, which is secret.
		if at := (*url.Error)(nil); errors.As(e, &at) {
			e = at.Err
		}
		var name *net.DNSError
		var wrong *tls.CertificateVerificationError
		switch {
		case errors.Is(e, errInside):
			return "", &callFault{text: errInside.Error()}
		case errors.As(e, &wrong):
			return "", &callFault{text: "the certificate of the service is not right"}
		case errors.As(e, &name):
			return "", &callFault{text: "the address of the service was not found", again: true, certain: true}
		case arrived:
			return "", &callFault{text: "the service did not answer in time, or broke off", again: true}
		}
		return "", &callFault{text: "the service could not be reached", again: true, certain: true}
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 4<<10))
	said := x.without(strings.ToValidUTF8(string(raw), ""))
	said = strings.TrimSpace(strconv.Itoa(res.StatusCode) + " " + http.StatusText(res.StatusCode) + " " + excerpt(strings.Join(strings.Fields(said), " "), 200))
	switch code := res.StatusCode; {
	case code < 300:
		return said, nil
	case code < 400:
		return "", &callFault{text: "the service has moved: " + said}
	case code == http.StatusTooManyRequests:
		return "", &callFault{text: "the service was too busy: " + said, again: true, certain: true, after: waitFor(res.Header.Get("Retry-After"))}
	case code >= 500 || code == http.StatusRequestTimeout:
		return "", &callFault{text: "the service failed: " + said, again: true, after: waitFor(res.Header.Get("Retry-After"))}
	}
	return "", &callFault{text: "the service refused: " + said}
}

// waitFor reads for how long a service wants to be left alone, up to a day.
func waitFor(text string) time.Duration {
	n, e := strconv.Atoi(text)
	if e != nil {
		if at, e := http.ParseTime(text); e == nil {
			n = int(time.Until(at) / time.Second)
		}
	}
	return min(max(0, time.Duration(min(n, 1<<20))*time.Second), 24*time.Hour)
}

// joinPath puts the path of a step behind the address, and stays on it.
func joinPath(base *url.URL, path string) (*url.URL, error) {
	u := *base
	if path == "" {
		return &u, nil
	}
	path, query, _ := strings.Cut(strings.TrimPrefix(path, "/"), "?")
	for part := range strings.SplitSeq(path, "/") {
		plain, e := url.PathUnescape(part)
		if e != nil || plain == "." || plain == ".." || strings.ContainsAny(plain, "\\#") {
			return nil, fmt.Errorf("the path of the call is not right")
		}
	}
	text := strings.TrimSuffix(base.EscapedPath(), "/") + "/" + path
	plain, e := url.PathUnescape(text)
	if e != nil {
		return nil, fmt.Errorf("the path of the call is not right")
	}
	u.Path, u.RawPath = plain, text
	if query != "" {
		u.RawQuery = strings.Trim(base.RawQuery+"&"+query, "&")
	}
	return &u, nil
}

// The step

func (a *Engine) proveService(id int) error {
	d := a.main().automating().dialing()
	if d == nil {
		return fmt.Errorf("this application calls no services")
	}
	if d.full.state.find(d.services.Route, id) == nil {
		return fmt.Errorf("choose the service to call")
	}
	return nil
}

func (a *Engine) proveCall(r *Resource, step automationStep) error {
	if e := a.proveService(step.Service); e != nil {
		return e
	}
	if step.Method != "" && !slices.Contains(callMethods, step.Method) {
		return fmt.Errorf("a call is one of %s", strings.Join(callMethods, ", "))
	}
	texts := []string{step.Path}
	if len(step.Send) == 0 && step.Method != "DELETE" || len(step.Send) > mostSent {
		return fmt.Errorf("add 1 to %d things to send", mostSent)
	}
	if len(step.Path) > 500 || strings.ContainsAny(step.Path, " \\#\r\n\t") && !inBraces.MatchString(step.Path) {
		return fmt.Errorf("the path of the call is not right")
	}
	names := map[string]bool{}
	for _, p := range step.Send {
		if !partName.MatchString(p.Name) {
			return fmt.Errorf("name what to send with letters and digits, such as text or customer.name")
		}
		if names[p.Name] {
			return fmt.Errorf("send %s only once", p.Name)
		}
		names[p.Name] = true
		if utf8.RuneCountInString(p.Text) > 2000 {
			return fmt.Errorf("send up to 2000 characters as %s", p.Name)
		}
		texts = append(texts, p.Text)
	}
	for name := range names {
		for at := strings.LastIndex(name, "."); at > 0; at = strings.LastIndex(name[:at], ".") {
			if names[name[:at]] {
				return fmt.Errorf("%s cannot be a value and hold %s", name[:at], name)
			}
		}
	}
	for _, text := range texts {
		for _, m := range inBraces.FindAllString(text, -1) {
			if !a.sayable(r, m) {
				return fmt.Errorf("the call names %s, which is not on the record", m)
			}
		}
	}
	return nil
}

// callFor puts the call of a step in the queue.
func (a *Engine) callFor(s *State, c *automating, r *Resource, row, run, rule Row, step automationStep) (string, error) {
	d, now, person := c.dialing(), a.amid(s), num(rule[c.person])
	service := s.find(d.services.Route, step.Service)
	if service == nil {
		return "", fmt.Errorf("the service is not there any more")
	}
	body := map[string]any{}
	for _, p := range step.Send {
		at, names := body, strings.Split(p.Name, ".")
		for _, name := range names[:len(names)-1] {
			next, ok := at[name].(map[string]any)
			if !ok {
				next = map[string]any{}
				at[name] = next
			}
			at = next
		}
		at[names[len(names)-1]] = now.sent(r, row, person, p.Text)
	}
	path := inBraces.ReplaceAllStringFunc(step.Path, func(m string) string {
		return strings.ReplaceAll(url.QueryEscape(plain(now.sent(r, row, person, m))), "+", "%20")
	})
	if _, e := joinPath(&url.URL{Scheme: "https", Host: "service"}, path); e != nil {
		return "", e
	}
	q := callRequest{Method: cmp.Or(step.Method, "POST"), Path: path, Body: string(encode(body))}
	line := "Called " + argString(service, d.title)
	if run == nil {
		// A trial shows what would go out.
		return line + " with " + excerpt(q.Body, 300), nil
	}
	return a.queueCall(s, d, run, step.Service, q)
}

// callKey tells one call from another. It has letters only, because the text it
// is kept in loses what looks like a telephone number, and no "a", with which
// the key of a cloud account starts.
func callKey() string {
	key := make([]byte, 32)
	rand.Read(key)
	for i, b := range key {
		key[i] = 'b' + b%16
	}
	return string(key)
}

var errTooMuch = fmt.Errorf("this is too much for one call")

// fits tells whether a call has room to wait.
func (d *dialing) fits(q callRequest) bool {
	q.Key = cmp.Or(q.Key, callKey())
	return len(encode(q)) <= min(mostCallBytes, cmp.Or(d.calls.field(d.Calls.Request).Limit, mostCallBytes))
}

func (a *Engine) queueCall(s *State, d *dialing, run Row, service int, q callRequest) (string, error) {
	q.Key = callKey()
	raw := string(encode(q))
	if !d.fits(q) {
		return "", errTooMuch
	}
	at := a.now().UTC().Format(time.RFC3339Nano)
	in := Row{d.Calls.Service: float64(service), d.Calls.Status: runWaiting, d.Calls.At: at, d.Calls.Next: at, d.Calls.Tries: 0.0, d.Calls.Request: raw}
	if run != nil {
		in[d.Calls.Run] = run["id"]
	}
	_, e := d.full.applyOperation(s, *d.calls, 0, in, false, keptAction)
	return "Called " + argString(s.find(d.services.Route, service), d.title), e
}

// sent is a value of a call. A field alone keeps its kind, such as a number.
func (a *Engine) sent(r *Resource, row Row, person int, text string) any {
	if m := inBraces.FindString(text); m != "" && m == strings.TrimSpace(text) && r != nil && a.sayable(r, m) {
		word := strings.Trim(m, "{}")
		if a.config.Mail != nil {
			word = cmpOr(a.config.Mail.Records[r.Route].Words[word], word)
		}
		if f := r.spoken(word); !slices.Contains(ownWords, word) && f != nil && f.Ref == "" && f.Many == "" {
			return row[f.Key]
		}
	}
	return a.saying(r, row, person, "", text)
}

// The queue

func (a *Engine) startOutside() {
	if c := a.config.Automations; c == nil || c.Calls == nil || a.opt.ReadAPI || a.opt.HoldSchedules {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.stopOutside, a.outsideDone = cancel, make(chan struct{})
	go func() {
		defer close(a.outsideDone)
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			for ctx.Err() == nil {
				var more bool
				if e := steady(func() (e error) { more, e = a.makeCalls(ctx); return }); !more || e != nil {
					break
				}
			}
		}
	}()
}

type claimedCall struct {
	id      int
	x       access
	q       callRequest
	repeats bool
	fault   error
}

// makeCalls makes the calls that are due, one for each service at a time, and
// tells whether there were any. A slow service so holds up only itself, and
// each gets its calls in the order in which they were saved.
func (a *Engine) makeCalls(ctx context.Context) (bool, error) {
	release, e := a.acquire(!a.distant())
	if e != nil {
		return false, e
	}
	d := a.automating().dialing()
	idle := d == nil || len(d.due(&a.state, a.now())) == 0
	release()
	if idle {
		return false, nil
	}
	list, e := a.claimCalls()
	if e != nil {
		return false, e
	}
	said, wrong := make([]string, len(list)), make([]error, len(list))
	var all sync.WaitGroup
	for i, x := range list {
		all.Go(func() {
			if wrong[i] = x.fault; x.fault == nil {
				said[i], wrong[i] = a.ring(ctx, x.x, x.q)
			}
		})
	}
	all.Wait()
	for i, x := range list {
		// What became of the others is saved also when one of them cannot be.
		e = errors.Join(e, a.settleCall(x, said[i], wrong[i]))
	}
	return len(list) > 0, e
}

// due lists the first call for each service, when its time has come.
func (d *dialing) due(s *State, now time.Time) []Row {
	var out []Row
	taken := map[int]bool{}
	open := slices.Concat(s.where(d.calls.Route, d.status, callCalling), s.where(d.calls.Route, d.status, runWaiting))
	slices.SortFunc(open, func(x, y Row) int { return num(x["id"]) - num(y["id"]) })
	for _, x := range open {
		of := num(x[d.service])
		if taken[of] {
			continue
		}
		at, e := time.Parse(time.RFC3339Nano, argString(x, d.next))
		if ready := e != nil || !now.Before(at); ready {
			out = append(out, x)
		} else if x[d.status] == runWaiting && num(x[d.tries]) > 0 {
			// One call that has to wait does not hold up the others.
			continue
		}
		if taken[of] = true; len(out) == callsAtOnce {
			break
		}
	}
	return out
}

func (a *Engine) changeCall(s *State, d *dialing, id int, change func(Row)) error {
	y := s.edit(d.calls.Route, id)
	if y == nil {
		return missing
	}
	change(y)
	y[d.at], y["version"] = a.now().UTC().Format(time.RFC3339Nano), float64(num(y["version"])+1)
	return nil
}

func (a *Engine) claimCalls() ([]claimedCall, error) {
	done, e := a.beginDecision()
	if e != nil {
		return nil, e
	}
	defer done()
	a.principal, a.origin = "worker", "calls"
	d, now := a.automating().dialing(), a.now()
	if d == nil {
		return nil, nil
	}
	s := a.state.clone()
	var out []claimedCall
	changed := false
	for _, x := range d.due(&a.state, now) {
		service := a.state.find(d.services.Route, num(x[d.service]))
		c := claimedCall{id: num(x["id"]), repeats: service[d.repeats] == true}
		if e := json.Unmarshal([]byte(argString(x, d.request)), &c.q); e != nil {
			c.fault = &callFault{text: "what to send is not there any more"}
		} else if x[d.status] == callCalling && !c.safe() {
			// The server stopped in between, so nobody knows whether it arrived.
			changed = true
			if e := a.changeCall(&s, d, c.id, func(y Row) {
				y[d.status], y[d.detail] = runFailed, "The call was interrupted. The service may have had it, so check there before you call again."
				delete(y, d.next)
			}); e != nil {
				return nil, e
			}
			continue
		} else if c.x, e = a.openAccess(argString(service, d.host), argString(service, d.secret)); e != nil {
			c.fault = &callFault{text: e.Error()}
		} else if e = a.main().unsealBody(&c.q, num(x[d.service])); e != nil {
			c.fault = &callFault{text: e.Error()}
		}
		changed = true
		if e := a.changeCall(&s, d, c.id, func(y Row) {
			y[d.status], y[d.tries], y[d.next] = callCalling, float64(num(y[d.tries])+1), now.UTC().Add(callLease).Format(time.RFC3339Nano)
		}); e != nil {
			return nil, e
		}
		out = append(out, c)
	}
	if !changed {
		return nil, nil
	}
	return out, a.commit(s)
}

// safe tells whether the same call twice does no harm: because the service
// skips one it already had, or because of what the call asks for.
func (c claimedCall) safe() bool {
	return c.repeats || c.q.Method == "PUT" || c.q.Method == "DELETE"
}

func (a *Engine) settleCall(c claimedCall, said string, wrong error) error {
	done, e := a.beginDecision()
	if e != nil {
		return e
	}
	defer done()
	a.principal, a.origin = "worker", "calls"
	d := a.automating().dialing()
	if x := a.state.find(d.calls.Route, c.id); x == nil || x[d.status] != callCalling {
		// Somebody forgot the record or removed the rule meanwhile.
		return nil
	}
	s := a.state.clone()
	limit := cmp.Or(d.calls.field(d.Calls.Detail).Limit, 400)
	if e := a.changeCall(&s, d, c.id, func(y Row) {
		delete(y, d.next)
		if wrong == nil {
			// What was sent is not needed any more, so it does not stay.
			y[d.status], y[d.detail] = runDone, cut(said, limit)
			delete(y, d.request)
			return
		}
		fault, tries := &callFault{text: wrong.Error()}, num(y[d.tries])
		errors.As(wrong, &fault)
		text := strings.ToUpper(fault.text[:1]) + fault.text[1:]
		if fault.again && (fault.certain || c.safe()) && tries < callTries {
			// After 1, 4, 16, 64 and 256 minutes, or when the service says so.
			wait := max(time.Minute<<(2*max(0, tries-1)), fault.after)
			y[d.status], y[d.next], y[d.detail] = runWaiting, a.now().UTC().Add(wait).Format(time.RFC3339Nano), cut(text, limit)
			return
		}
		if fault.again && !fault.certain && !c.safe() {
			text += ". It may have had the call, so check there before you call again."
		}
		y[d.status], y[d.detail] = runFailed, cut(text, limit)
	}); e != nil {
		return e
	}
	return a.commit(s)
}

// dropCalls removes the calls of a run, unless one still has to go out. With
// all, it removes those as well.
func (c *automating) dropCalls(s *State, run int, all bool) bool {
	d := c.dialing()
	if d == nil {
		return true
	}
	list := slices.Clone(s.where(d.calls.Route, d.run, float64(run)))
	if !all && slices.ContainsFunc(list, func(x Row) bool { return x[d.status] != runDone && x[d.status] != callLeft }) {
		return false
	}
	for _, x := range list {
		s.remove(d.calls.Route, num(x["id"]))
	}
	return true
}

// forgetCalls clears what waits to go out about a record whose private values
// are erased.
func (a *Engine) forgetCalls(s *State, about string) {
	c := a.automating()
	if c == nil {
		return
	}
	defer c.forgetWaits(s, about)
	d := c.dialing()
	if d == nil {
		return
	}
	for _, run := range slices.Clone(s.where(c.runs.Route, c.about, about)) {
		for _, x := range slices.Clone(s.where(d.calls.Route, d.run, run["id"])) {
			a.changeCall(s, d, num(x["id"]), func(y Row) {
				if y[d.status] != runDone {
					y[d.status] = callLeft
				}
				y[d.detail] = erasedCall
				delete(y, d.request)
				delete(y, d.next)
			})
		}
	}
}

// What an administrator does

// callRows lists the calls of a run for the page with its history.
func (a *Engine) callRows(d *dialing, run int) []Row {
	out := []Row{}
	if d == nil {
		return out
	}
	for _, x := range a.state.where(d.calls.Route, d.run, float64(run)) {
		out = append(out, Row{"id": num(x["id"]), "service": d.nameOf(&a.state, x), "status": argString(x, d.status), "at": argString(x, d.at), "next": argString(x, d.next), "tries": num(x[d.tries]), "detail": argString(x, d.detail), "again": x[d.status] == runFailed && argString(x, d.request) != ""})
	}
	return out
}

// services lists the services for administrators, without what is secret.
func (a *Engine) services() []Row {
	out := []Row{}
	if !a.mayAutomate() {
		return out
	}
	a = a.full()
	c := a.automating()
	d := c.dialing()
	if d == nil {
		return out
	}
	for _, x := range a.state.all(d.services.Route) {
		id, problem, header, signs := num(x["id"]), "", "", false
		if y, e := a.openAccess(argString(x, d.host), argString(x, d.secret)); e != nil {
			problem = sentence(e.Error())
		} else {
			header, signs = y.Header, y.Sign != ""
		}
		failed, last, tested := 0, "", Row(nil)
		for _, y := range a.state.where(d.calls.Route, d.service, float64(id)) {
			if y[d.run] == nil {
				tested = Row{"status": argString(y, d.status), "detail": argString(y, d.detail), "at": argString(y, d.at)}
			} else if last = argString(y, d.at); y[d.status] == runFailed {
				failed++
			}
		}
		out = append(out, Row{"id": id, "name": argString(x, d.title), "host": argString(x, d.host), "header": header, "signs": signs, "repeats": x[d.repeats] == true, "rules": a.rulesOf(c, id), "failed": failed, "last": last, "problem": problem, "tested": tested})
	}
	slices.SortStableFunc(out, func(x, y Row) int {
		return strings.Compare(strings.ToLower(x["name"].(string)), strings.ToLower(y["name"].(string)))
	})
	return out
}

// rulesOf names the rules that call a service.
func (a *Engine) rulesOf(c *automating, service int) []string {
	out := []string{}
	var uses func([]automationStep) bool
	uses = func(list []automationStep) bool {
		return slices.ContainsFunc(list, func(x automationStep) bool {
			return (x.Do == "call" || x.Do == "event") && x.Service == service || slices.ContainsFunc(x.Branches, func(b automationBranch) bool { return uses(b.Then) })
		})
	}
	for _, rule := range a.state.all(c.rules.Route) {
		if x, e := c.read(rule); e == nil && uses(x.Then) {
			out = append(out, argString(rule, c.name))
		}
	}
	return out
}

// changeService saves, removes or repeats what belongs to a service. The caller
// is an administrator, and holds the engine.
func (a *Engine) changeService(in Row) (Row, error) {
	c := a.automating()
	d := c.dialing()
	if d == nil {
		return nil, missing
	}
	id := num(in["id"])
	if text, ok := in["id"].(string); ok {
		id = parseID(text)
	}
	s := a.state.clone()
	switch argString(in, "op") {
	case "call-again", "call-leave":
		x := s.find(d.calls.Route, id)
		if x == nil {
			return nil, missing
		}
		if x[d.status] != runFailed {
			return nil, fmt.Errorf("only a call that failed can go again")
		}
		again := argString(in, "op") == "call-again"
		if again && argString(x, d.request) == "" {
			return nil, fmt.Errorf("what to send is not there any more")
		}
		if e := a.changeCall(&s, d, id, func(y Row) {
			if y[d.status] = callLeft; again {
				// The key stays, so a service that had the call can tell.
				y[d.status], y[d.tries], y[d.next] = runWaiting, 0.0, a.now().UTC().Format(time.RFC3339Nano)
				return
			}
			delete(y, d.request)
		}); e != nil {
			return nil, e
		}
		return Row{"id": id}, a.commit(s)
	case "service-test":
		// It goes through the queue as well, because a request that waits for a
		// slow service holds up everybody. A new test replaces the last one.
		service := s.find(d.services.Route, id)
		if service == nil {
			return nil, missing
		}
		for _, x := range slices.Clone(s.where(d.calls.Route, d.service, float64(id))) {
			if x[d.run] == nil {
				s.remove(d.calls.Route, num(x["id"]))
			}
		}
		_, e := a.queueCall(&s, d, nil, id, callRequest{Method: "POST", Body: string(encode(Row{"test": true, "text": "A test from " + cmp.Or(a.companyName(), a.config.Name)}))})
		if e == nil {
			e = a.commit(s)
		}
		return Row{"id": id}, e
	case "service-delete":
		if s.find(d.services.Route, id) == nil {
			return nil, missing
		}
		if names := a.rulesOf(c, id); len(names) > 0 {
			return nil, fmt.Errorf("%s still calls this service. Change that first", strings.Join(names, ", "))
		}
		for _, x := range slices.Clone(s.where(d.calls.Route, d.service, float64(id))) {
			s.remove(d.calls.Route, num(x["id"]))
		}
		s.remove(d.services.Route, id)
		return Row{"id": id}, a.commit(s)
	}
	old := s.find(d.services.Route, id)
	if id > 0 && old == nil {
		return nil, missing
	}
	name := strings.Join(strings.Fields(argString(in, "name")), " ")
	if n := utf8.RuneCountInString(name); n == 0 || n > 80 {
		return nil, fmt.Errorf("give the service a name of up to 80 characters")
	}
	if id == 0 && s.size(d.services.Route) >= mostServices {
		return nil, fmt.Errorf("there is room for %d services", mostServices)
	}
	x := access{Header: strings.TrimSpace(argString(in, "header")), Value: strings.TrimSpace(argString(in, "value"))}
	was, host := access{}, ""
	if old != nil {
		host = argString(old, d.host)
		was, _ = a.openAccess(host, argString(old, d.secret))
	}
	if x.Address = strings.TrimSpace(argString(in, "address")); x.Address == "" {
		if x.Address = was.Address; x.Address == "" {
			return nil, fmt.Errorf("write the address of the service")
		}
	}
	u, e := a.serviceAddress(x.Address)
	if e != nil {
		return nil, e
	}
	if x.Header != "" {
		if !headerName.MatchString(x.Header) || slices.Contains(ownHeaders, strings.ToLower(x.Header)) {
			return nil, fmt.Errorf("%s cannot be the header for the key", x.Header)
		}
		if x.Value == "" && strings.EqualFold(x.Header, was.Header) {
			if x.Value = was.Value; hostPort(u) != host {
				// A key that nobody can read must not travel to another host.
				return nil, fmt.Errorf("this is another host, so enter the key again")
			}
		}
		if x.Value == "" || len(x.Value) > 4000 || strings.ContainsFunc(x.Value, func(r rune) bool { return r < ' ' || r > '~' }) {
			return nil, fmt.Errorf("enter the key that goes in %s", x.Header)
		}
	} else if x.Value != "" {
		return nil, fmt.Errorf("choose the header that the key goes in")
	}
	switch x.Sign = strings.TrimSpace(argString(in, "sign")); {
	case x.Sign == "" && argString(in, "unsigned") != "true" && was.Sign != "":
		if x.Sign = was.Sign; hostPort(u) != host {
			return nil, fmt.Errorf("this is another host, so enter the key again")
		}
	case x.Sign != "" && (len(x.Sign) < 16 || len(x.Sign) > 200):
		return nil, fmt.Errorf("a key to sign with has 16 to 200 characters")
	}
	sealed, e := a.sealAccess(hostPort(u), x)
	if e != nil {
		return nil, e
	}
	values := Row{d.Services.Name: name, d.Services.Host: hostPort(u), d.Services.Secret: sealed, d.Services.Repeats: in["repeats"] == true || in["repeats"] == "true" || in["repeats"] == "on"}
	if id > 0 {
		values[d.services.prefix()+"_version"] = old["version"]
	}
	made, e := d.full.applyOperation(&s, *d.services, id, values, false, keptAction)
	if e == nil {
		e = a.commit(s)
	}
	return Row{"id": num(made["id"])}, e
}
