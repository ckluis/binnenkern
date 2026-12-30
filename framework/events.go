package binnenkern

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"
)

// An outgoing event tells another system what happened to a record, with the
// fields that an administrator ticked. A field with personal data goes along
// only when somebody ticked it as such, and what is secret never does.

// eventStep is what a step of a rule sends as an event.
type eventStep struct {
	Fields []string `json:"fields,omitempty"`
	// Personal lists the fields with personal data that somebody chose on
	// purpose. They are not in Fields.
	Personal []string `json:"personal,omitempty"`
	// Lines are the lists that belong to the record, such as the lines of an
	// order, with the fields of each.
	Lines []eventLines `json:"lines,omitempty"`
}
type eventLines struct {
	Of       string   `json:"of"`
	Fields   []string `json:"fields,omitempty"`
	Personal []string `json:"personal,omitempty"`
}

const (
	mostEventFields = 80
	mostEventLines  = 200
	mostEventBytes  = 1 << 20
)

// sendable tells whether a field can be in an event, and whether it needs a
// choice of its own.
func (a *Engine) sendable(f *Field) (can, personal bool) {
	if f == nil || f.Private || f.Key == "id" || f.Privacy != nil && f.Privacy.Class == "restricted" || a.closed(*f) || isCode(*f, f.Default) {
		return false, false
	}
	// An address to write to can be somebody's own, and so can what somebody
	// wrote in their own words.
	return true, f.withheld() || f.Privacy != nil || a.mailsTo(f)
}

// mailsTo tells whether emails go to the address in a field.
func (a *Engine) mailsTo(f *Field) bool {
	m := a.config.Mail
	return m != nil && (slices.Contains(slices.Collect(maps.Values(m.Addresses)), f.Name) || m.People != nil && m.People.Address == f.Name)
}

// parts lists what goes along, with the record itself first.
func (x eventStep) parts(route string) []eventLines {
	return append([]eventLines{{route, x.Fields, x.Personal}}, x.Lines...)
}

func (a *Engine) proveEvent(r *Resource, step automationStep) error {
	if e := a.proveService(step.Service); e != nil {
		return e
	}
	x := step.Event
	if x == nil {
		return fmt.Errorf("choose what goes along with the event")
	}
	n, seen := 0, map[string]bool{}
	for i, part := range x.parts(r.Route) {
		if i > 0 && !slices.Contains(a.linesOf(r.Route), part.Of) || seen[part.Of] {
			return fmt.Errorf("%s has no such lines", inside(r.noun()))
		}
		seen[part.Of] = true
		of := a.resource(part.Of)
		for k, list := range [][]string{part.Fields, part.Personal} {
			for _, name := range list {
				f := of.fieldOrNil(name)
				can, personal := a.sendable(f)
				if !can {
					return fmt.Errorf("an event cannot hold %s", name)
				}
				if personal && k == 0 {
					return fmt.Errorf("%s is personal data. Choose it under personal data if the other system needs it", f.Label)
				}
				if seen[name] {
					return fmt.Errorf("send %s only once", f.Label)
				}
				seen[name] = true
				n++
			}
		}
	}
	if n > mostEventFields {
		return fmt.Errorf("an event holds up to %d fields", mostEventFields)
	}
	return nil
}

// stillAdministers tells whether somebody can still see what a rule of theirs
// sends away. Only an administrator could make it.
func (a *Engine) stillAdministers(person int) bool {
	if a.state.find(a.config.IdentityResource, person) == nil {
		return false
	}
	return a.main().open() || slices.ContainsFunc(a.signins(), func(x Identity) bool { return x.User == person && x.Role == "admin" })
}

// eventValue is a value as another system gets it. A link has the id and, when
// that is no personal data, the name.
func (a *Engine) eventValue(f *Field, v any, chosen bool, scrub, codes func(string) string) any {
	if v == nil {
		return nil
	}
	if to := a.resource(f.Ref); f.Ref != "" && to != nil {
		out := Row{"id": v, "number": numberOf(to, num(v))}
		if y := a.state.find(f.Ref, num(v)); y != nil {
			if name := a.recordTitle(*to, y); name != fmt.Sprintf("%s #%d", to.noun(), num(v)) {
				out["name"] = scrub(name)
			}
		}
		return out
	}
	if text, ok := v.(string); ok && len(f.Enum) == 0 && f.Type == "string" && !chosen {
		// Somebody may have typed an address in their own words. A short text can
		// be a barcode or an order number, which only looks like a telephone number.
		if (f.Limit == 0 || f.Limit >= 400) && !slices.Contains(a.config.Automations.Codes, f.Name) {
			return scrub(text)
		}
		return codes(text)
	}
	return v
}

// eventBody is what another system gets.
func (a *Engine) eventBody(r *Resource, row, rule Row, name, kind string, x eventStep) (Row, error) {
	scrub, names := a.main().scrubber(&a.state), a.main().redacter(&a.state)
	codes := func(text string) string { return emailPattern.ReplaceAllString(names(text), "[redacted]") }
	fields := func(part eventLines, y Row) Row {
		of, out := a.resource(part.Of), Row{"id": y["id"], "number": numberOf(a.resource(part.Of), num(y["id"]))}
		for chosen, list := range [][]string{part.Fields, part.Personal} {
			for _, name := range list {
				f := of.field(name)
				out[name] = a.eventValue(f, y[f.Key], chosen == 1, scrub, codes)
			}
		}
		return out
	}
	parts := x.parts(r.Route)
	record := fields(parts[0], row)
	for _, part := range parts[1:] {
		list, parent := []Row{}, a.resource(part.Of).field(a.config.Lines[part.Of].Link)
		rows := a.state.where(part.Of, parent.Key, row["id"])
		if len(rows) > mostEventLines {
			return nil, errTooMuch
		}
		for _, y := range rows {
			list = append(list, fields(part, y))
		}
		record[part.Of] = list
	}
	return Row{"event": kind, "name": name, "at": a.now().UTC().Format(time.RFC3339), "type": r.Route, "record": record}, nil
}

// sendEvent puts an event in the queue.
func (a *Engine) sendEvent(s *State, c *automating, r *Resource, row, run, rule Row, step automationStep) (string, error) {
	d, now := c.dialing(), a.amid(s)
	service := s.find(d.services.Route, step.Service)
	if service == nil {
		return "", fmt.Errorf("the service is not there any more")
	}
	if num(rule["id"]) > 0 && !a.stillAdministers(num(rule[c.person])) {
		return "", fmt.Errorf("whoever made this automation is no longer an administrator. An administrator can save it again")
	}
	kind := "changed"
	if x, e := c.read(rule); e == nil && x.When.Kind != "" {
		kind = x.When.Kind
	}
	body, e := now.eventBody(r, row, rule, argString(rule, c.name), kind, *step.Event)
	if e != nil {
		return "", e
	}
	text := string(encode(body))
	if len(text) > mostEventBytes {
		return "", errTooMuch
	}
	// What waits is encrypted. The text of a call loses what looks like personal
	// data when it is saved, and here somebody chose to send it.
	sealed, e := a.main().seal(a.main().eventContext(step.Service), packed(text))
	if e != nil {
		return "", e
	}
	line, q := "Sent an event to "+argString(service, d.title), callRequest{Method: "POST", Sealed: inLetters(sealed)}
	if run == nil {
		// A trial tells as well when it does not fit.
		if !d.fits(q) {
			return "", errTooMuch
		}
		return line + ": " + text, nil
	}
	_, e = a.queueCall(s, d, run, step.Service, q)
	return line, e
}

// packed makes a text shorter, because letters take twice the room.
func packed(text string) []byte {
	var out bytes.Buffer
	z := gzip.NewWriter(&out)
	z.Write([]byte(text))
	z.Close()
	return out.Bytes()
}
func unpacked(raw []byte) (string, error) {
	z, e := gzip.NewReader(bytes.NewReader(raw))
	if e != nil {
		return "", e
	}
	text, e := io.ReadAll(io.LimitReader(z, mostEventBytes+1))
	if e == nil && len(text) > mostEventBytes {
		e = errTooMuch
	}
	return string(text), e
}

func (a *Engine) eventContext(service int) []byte {
	return encode([]any{a.config.Name, a.opt.Tenant, a.opt.Company, "event", service})
}

// inLetters writes a text without digits, which could look like a telephone
// number, and without an "a", for the same reason as callKey.
func inLetters(text string) string {
	out := []byte(hex.EncodeToString([]byte(text)))
	for i, c := range out {
		if c <= '9' {
			out[i] = c - '0' + 'b'
		} else {
			out[i] = c - 'a' + 'l'
		}
	}
	return string(out)
}
func fromLetters(text string) string {
	out := []byte(text)
	for i, c := range out {
		if c < 'l' {
			out[i] = c - 'b' + '0'
		} else {
			out[i] = c - 'l' + 'a'
		}
	}
	raw, _ := hex.DecodeString(string(out))
	return string(raw)
}

// unsealBody gives a call the body that waited encrypted.
func (a *Engine) unsealBody(q *callRequest, service int) error {
	if q.Sealed == "" {
		return nil
	}
	var raw []byte
	e := a.unseal(a.eventContext(service), fromLetters(q.Sealed), &raw)
	if e == nil {
		q.Body, e = unpacked(raw)
	}
	if e != nil {
		return fmt.Errorf("what to send cannot be read any more")
	}
	return nil
}

// signature lets a service check that a call comes from here and is not old.
func signature(key, stamp, body string) string {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(stamp + "." + body))
	return hex.EncodeToString(mac.Sum(nil))
}

// eventRows is how a form shows what can go along, for the record and for each
// list that belongs to it.
func (a *Engine) eventRows(r *Resource, x *eventStep) []Row {
	out := []Row{}
	if r == nil {
		return out
	}
	x = cmp.Or(x, &eventStep{})
	for i, route := range append([]string{r.Route}, a.linesOf(r.Route)...) {
		var part eventLines
		for _, y := range x.parts(r.Route) {
			if y.Of == route {
				part = y
			}
		}
		plain, personal := []Row{}, []Row{}
		of := a.resource(route)
		for n := range of.Fields {
			f := &of.Fields[n]
			can, own := a.sendable(f)
			if !can || f.Key == "version" || i > 0 && f.Name == a.config.Lines[route].Link {
				continue
			}
			row := Row{"name": f.Name, "label": f.Label, "on": slices.Contains(slices.Concat(part.Fields, part.Personal), f.Name)}
			if own {
				personal = append(personal, row)
			} else {
				plain = append(plain, row)
			}
		}
		out = append(out, Row{"of": route, "label": of.plural(), "lines": i > 0, "fields": plain, "personal": personal, "count": len(part.Fields) + len(part.Personal), "told": len(part.Personal)})
	}
	return out
}

// eventWords says what an event holds, with the personal data by name.
func (a *Engine) eventWords(r *Resource, step automationStep, service string) string {
	n, personal := 0, []string{}
	if step.Event != nil && r != nil {
		for _, part := range step.Event.parts(r.Route) {
			n += len(part.Fields) + len(part.Personal)
			if of := a.resource(part.Of); of != nil {
				for _, name := range part.Personal {
					if f := of.fieldOrNil(name); f != nil {
						personal = append(personal, f.Label)
					}
				}
			}
		}
	}
	text := a.sayWith("tell {1} with {2} fields", service, fmt.Sprint(n))
	if n == 1 {
		text = a.sayWith("tell {1} with 1 field", service)
	}
	if len(personal) > 0 {
		return a.sayWith("{1}, also personal data: {2}", text, strings.Join(personal, ", "))
	}
	return text
}

// tells reports whether some step sends an event.
func tells(list []automationStep) bool {
	return slices.ContainsFunc(list, func(x automationStep) bool {
		return x.Do == "event" || slices.ContainsFunc(x.Branches, func(b automationBranch) bool { return tells(b.Then) })
	})
}
