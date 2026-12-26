package binnenkern

import (
	"cmp"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The directory of a company can keep the people here up to date with SCIM 2.0,
// see RFC 7643 and RFC 7644. It adds people, changes their name and address, and
// stops them on the day they leave. It has a key of its own, that opens nothing
// else.
//
// It decides which address belongs to whom, so the people in it are as safe as
// its key. An address that it changed gets no link for a password by email until
// the person came in with it, so the key alone does not open their work.
//
// What a directory cannot do, whoever holds its key: make an administrator, give
// one another address, stop the last one, or let somebody back in whom an
// administrator stopped here. It sees no records, passwords or passkeys.

// directory is what an administrator set up for it.
type directory struct {
	// Hash is of its key, and End are the last letters, to recognize it.
	Hash string `json:"hash"`
	End  string `json:"end"`
	// Role and Companies are for somebody new, when no group says otherwise.
	Role      string     `json:"role"`
	Companies []string   `json:"companies,omitempty"`
	Since     time.Time  `json:"since"`
	Seen      *time.Time `json:"seen,omitempty"`
	// Groups are those of the directory, in the order in which they count.
	Groups []dirGroup `json:"groups,omitempty"`
}
type dirGroup struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	External string `json:"external,omitempty"`
	Role     string `json:"role,omitempty"`
	Members  []int  `json:"members,omitempty"`
}

// listing is what a directory says about somebody.
type listing struct {
	User     string `json:"user"`
	External string `json:"external,omitempty"`
	Email    string `json:"email,omitempty"`
	Display  string `json:"display,omitempty"`
	Given    string `json:"given,omitempty"`
	Family   string `json:"family,omitempty"`
	// Left tells that the directory stopped this person, and Gone that it
	// removed them. Only then may it let them back in.
	Left bool `json:"left,omitempty"`
	Gone bool `json:"gone,omitempty"`
	// Moved tells that it changed the login, and nobody came in since then.
	Moved bool `json:"moved,omitempty"`
	// Grouped tells that a group decides the role.
	Grouped bool      `json:"grouped,omitempty"`
	Changed time.Time `json:"changed"`
}

// letIn is for an administrator who lets somebody back in. From then on the
// directory may stop them again.
func (x *account) letIn() {
	x.Stopped = false
	if x.Listed != nil {
		l := *x.Listed
		l.Left, l.Gone = false, false
		x.Listed = &l
	}
}

func (l *listing) name() string {
	return cmp.Or(l.Display, strings.TrimSpace(l.Given+" "+l.Family), l.User)
}

const (
	directoryKey  = "bks_"
	directoryPath = "/scim/v2"
	directoryName = "the directory"
	scimSchema    = "urn:ietf:params:scim:schemas:core:2.0:"
	scimMessage   = "urn:ietf:params:scim:api:messages:2.0:"
	mostListed    = 200
	mostTeams     = 500
	mostMembers   = 20000
)

// scimFault is a refusal in the words of SCIM.
type scimFault struct {
	code       int
	kind, text string
}

func (e *scimFault) Error() string { return e.text }
func scimBad(kind, format string, args ...any) error {
	return &scimFault{400, kind, fmt.Sprintf(format, args...)}
}

func (b *book) listed() *directory {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.directory
}

// roles are those that the groups give. The first group with one counts.
func (d *directory) roles() map[int]string {
	out := map[int]string{}
	for _, g := range d.Groups {
		for _, id := range g.Members {
			if g.Role != "" && out[id] == "" {
				out[id] = g.Role
			}
		}
	}
	return out
}
func (d *directory) group(id string) int {
	return slices.IndexFunc(d.Groups, func(g dirGroup) bool { return g.ID == id })
}

// directoryHTTP answers the directory. Every request has its key.
func (a *Engine) directoryHTTP(w http.ResponseWriter, r *http.Request, inside bool) bool {
	path, ok := strings.CutPrefix(r.URL.Path, directoryPath)
	if !ok || !inside || path != "" && path[0] != '/' {
		return false
	}
	b := a.door
	if b == nil || a.external || a.opt.Federation != nil || a.opt.Company != "" || a.opt.ReadAPI {
		http.NotFound(w, r)
		return true
	}
	ctx := r.Context()
	if _, e := b.look(ctx, ""); e != nil {
		scimSays(w, 0, nil, e)
		return true
	}
	d, now := b.listed(), b.time()
	key, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if d == nil || !strings.HasPrefix(key, directoryKey) || subtle.ConstantTimeCompare([]byte(tokenHash(key)), []byte(d.Hash)) != 1 {
		w.Header().Set("WWW-Authenticate", `Bearer realm="Binnenkern"`)
		scimSays(w, 0, nil, &scimFault{http.StatusUnauthorized, "", "This key is not valid, or no longer."})
		return true
	}
	if d.Seen == nil || now.Sub(*d.Seen) >= seenEvery {
		if e := b.store.change(ctx, func(t accountTx) error {
			d, e := t.directory()
			if e != nil || d == nil {
				return e
			}
			d.Seen = &now
			return t.setDirectory(d)
		}); e != nil {
			log.Print("accounts: ", e)
		}
	}
	in := Row{}
	if r.Method == "POST" || r.Method == "PUT" || r.Method == "PATCH" {
		raw, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<20))
		if e != nil {
			scimSays(w, 0, nil, &scimFault{http.StatusRequestEntityTooLarge, "tooMany", "This is too much at once."})
			return true
		}
		if json.Unmarshal(raw, &in) != nil || in == nil {
			scimSays(w, 0, nil, scimBad("invalidSyntax", "Send one JSON object."))
			return true
		}
	}
	kind, id, _ := strings.Cut(strings.Trim(path, "/"), "/")
	if r.Method != "GET" {
		// Names are on records too, so this waits its turn like every change.
		done, e := a.commandDecision(ctx)
		if e != nil {
			scimSays(w, 0, nil, e)
			return true
		}
		defer done()
		a.principal, a.origin = directoryName, "scim"
		if _, e = b.look(ctx, ""); e != nil {
			scimSays(w, 0, nil, e)
			return true
		}
		// An administrator may have ended the key while this was on its way.
		if now := b.listed(); now == nil || now.Hash != d.Hash {
			scimSays(w, 0, nil, &scimFault{http.StatusUnauthorized, "", "This key is not valid, or no longer."})
			return true
		}
	}
	s := &scim{a: a, b: b, ctx: ctx, base: a.publicBase(r) + "/" + a.opt.AppPrefix + directoryPath, by: caller(r), q: r.URL.Query()}
	s.by.login, s.by.device = directoryName, ""
	code, out, e := s.answer(r.Method, kind, id, in)
	if e == nil && code == http.StatusCreated {
		if meta, ok := out["meta"].(Row); ok {
			w.Header().Set("Location", fmt.Sprint(meta["location"]))
		}
	}
	scimSays(w, code, out, e)
	return true
}

func scimSays(w http.ResponseWriter, code int, out Row, e error) {
	if e != nil {
		no := &scimFault{}
		wait := waiting{}
		switch {
		case errors.As(e, &no):
		case errors.Is(e, missing):
			no = &scimFault{http.StatusNotFound, "", "This is not here."}
		case errors.Is(e, errAccount):
			no = &scimFault{http.StatusForbidden, "", e.Error()}
		case errors.As(e, &wait):
			no = &scimFault{http.StatusTooManyRequests, "", e.Error()}
		default:
			log.Print("accounts: ", e)
			no = &scimFault{http.StatusInternalServerError, "", "That did not work. Try again in a moment."}
		}
		code, out = no.code, Row{"schemas": []string{scimMessage + "Error"}, "status": strconv.Itoa(no.code), "detail": no.text}
		if no.kind != "" {
			out["scimType"] = no.kind
		}
	}
	if code == http.StatusNoContent {
		w.WriteHeader(code)
		return
	}
	w.Header().Set("Content-Type", "application/scim+json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(out)
}

// groups are those of the directory, also when it was just disconnected.
func (s *scim) groups() *directory {
	if d := s.b.listed(); d != nil {
		return d
	}
	return &directory{}
}

// scim is one request of the directory.
type scim struct {
	a    *Engine
	b    *book
	ctx  context.Context
	base string
	by   visitor
	q    url.Values
}

func (s *scim) answer(method, kind, id string, in Row) (int, Row, error) {
	no := &scimFault{http.StatusMethodNotAllowed, "", "This cannot be done here."}
	if kind != "Users" && kind != "Groups" {
		if method != "GET" {
			return 0, nil, no
		}
		out, e := s.about(kind, id)
		return http.StatusOK, out, e
	}
	if (id == "") != (method == "GET" && id == "" || method == "POST") {
		return 0, nil, no
	}
	users := kind == "Users"
	switch method {
	case "GET":
		if id == "" {
			out, e := s.list(users)
			return http.StatusOK, out, e
		}
	case "POST":
		if users {
			out, e := s.join(in)
			return http.StatusCreated, out, e
		}
		out, e := s.gather(in)
		return http.StatusCreated, out, e
	}
	if !users {
		switch method {
		case "GET":
		case "PUT", "PATCH":
			if e := s.regroup(id, in, method == "PATCH"); e != nil {
				return 0, nil, e
			}
		case "DELETE":
			return http.StatusNoContent, nil, s.scatter(id)
		default:
			return 0, nil, no
		}
		d := s.groups()
		i := d.group(id)
		if i < 0 {
			return 0, nil, missing
		}
		return http.StatusOK, s.group(d.Groups[i]), nil
	}
	n := parseID(id)
	x := s.b.find(func(x *account) bool { return x.ID == n && !x.Program && (x.Listed == nil || !x.Listed.Gone) })
	if x == nil {
		return 0, nil, missing
	}
	switch method {
	case "GET":
	case "PUT", "PATCH":
		want, e := wishesIn(in, method == "PATCH")
		if e == nil {
			e = s.change(x, want)
		}
		if e != nil {
			return 0, nil, e
		}
		x = s.b.find(func(x *account) bool { return x.ID == n })
	case "DELETE":
		return http.StatusNoContent, nil, s.leave(x)
	default:
		return 0, nil, no
	}
	return http.StatusOK, s.user(x), nil
}

// user is a person in the words of SCIM.
func (s *scim) user(x *account) Row {
	l := x.Listed
	if l == nil {
		l = &listing{User: x.Login, Display: x.Name}
	}
	out := Row{"schemas": []string{scimSchema + "User"}, "id": strconv.Itoa(x.ID), "userName": l.User, "displayName": cmp.Or(l.name(), x.Name), "active": !x.Stopped,
		"meta": Row{"resourceType": "User", "created": x.Created.Format(time.RFC3339), "location": s.base + "/Users/" + strconv.Itoa(x.ID)}}
	name := Row{"formatted": cmp.Or(l.name(), x.Name)}
	if l.Given != "" {
		name["givenName"] = l.Given
	}
	if l.Family != "" {
		name["familyName"] = l.Family
	}
	out["name"] = name
	if l.External != "" {
		out["externalId"] = l.External
	}
	if email := cmp.Or(l.Email, x.Login); strings.Contains(email, "@") {
		out["emails"] = []Row{{"value": email, "type": "work", "primary": true}}
	}
	groups := []Row{}
	for _, g := range s.groups().Groups {
		if slices.Contains(g.Members, x.ID) {
			groups = append(groups, Row{"value": g.ID, "display": g.Name})
		}
	}
	out["groups"] = groups
	return out
}
func (s *scim) group(g dirGroup) Row {
	out := Row{"schemas": []string{scimSchema + "Group"}, "id": g.ID, "displayName": g.Name, "meta": Row{"resourceType": "Group", "location": s.base + "/Groups/" + g.ID}}
	if g.External != "" {
		out["externalId"] = g.External
	}
	if !strings.Contains(strings.ToLower(s.q.Get("excludedAttributes")), "members") {
		members := []Row{}
		for _, id := range g.Members {
			members = append(members, Row{"value": strconv.Itoa(id)})
		}
		out["members"] = members
	}
	return out
}

var scimFilter = regexp.MustCompile(`(?i)^\s*([a-z0-9:.]+(?:\[type eq "[a-z]+"\])?(?:\.value)?)\s+eq\s+("(?:[^"\\]|\\.)*")\s*$`)

func (s *scim) list(users bool) (Row, error) {
	key, value := "", ""
	if text := s.q.Get("filter"); text != "" {
		m := scimFilter.FindStringSubmatch(text)
		if m == nil || json.Unmarshal([]byte(m[2]), &value) != nil {
			return nil, scimBad("invalidFilter", "Only a filter of one attribute with eq is known here.")
		}
		key = plainKey(m[1])
	}
	var people []*account
	var groups []dirGroup
	if users {
		for _, x := range s.b.list() {
			if x.Program || x.Listed != nil && x.Listed.Gone {
				continue
			}
			l := x.Listed
			if l == nil {
				l = &listing{User: x.Login}
			}
			fits := false
			switch {
			case key == "":
				fits = true
			case key == "username":
				fits = strings.EqualFold(l.User, value) || x.Login == tidyLogin(value)
			case key == "externalid":
				fits = value != "" && l.External == value
			case key == "id":
				fits = strconv.Itoa(x.ID) == value
			case strings.HasPrefix(key, "emails"):
				fits = value != "" && (strings.EqualFold(l.Email, value) || x.Login == tidyLogin(value))
			default:
				return nil, scimBad("invalidFilter", "Find people by userName, externalId, id or emails.")
			}
			if fits {
				people = append(people, x)
			}
		}
	} else {
		for _, g := range s.groups().Groups {
			switch key {
			case "":
			case "displayname":
				if !strings.EqualFold(g.Name, value) {
					continue
				}
			case "externalid":
				if g.External != value {
					continue
				}
			case "id":
				if g.ID != value {
					continue
				}
			default:
				return nil, scimBad("invalidFilter", "Find groups by displayName, externalId or id.")
			}
			groups = append(groups, g)
		}
	}
	from, most := 1, mostListed
	if n, e := strconv.Atoi(s.q.Get("startIndex")); e == nil {
		from = max(1, n)
	}
	if n, e := strconv.Atoi(s.q.Get("count")); e == nil {
		most = min(max(0, n), mostListed)
	}
	part, all := []Row{}, len(people)+len(groups)
	for i := from - 1; i < all && len(part) < most; i++ {
		if users {
			part = append(part, s.user(people[i]))
		} else {
			part = append(part, s.group(groups[i]))
		}
	}
	return Row{"schemas": []string{scimMessage + "ListResponse"}, "totalResults": all, "startIndex": from, "itemsPerPage": len(part), "Resources": part}, nil
}

// plainKey takes the long name of an attribute apart.
func plainKey(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	for _, kind := range []string{"user:", "group:"} {
		s = strings.TrimPrefix(s, strings.ToLower(scimSchema)+kind)
	}
	return s
}

// wishes are what the directory wants to change about somebody.
type wishes struct {
	user, external, display, formatted, given, family, email *string
	active                                                   *bool
}

// take reads one attribute. What is not kept here is left alone, because every
// directory sends more than anybody asked for.
func (q *wishes) take(key string, v any) error {
	text := func(to **string) error {
		s, ok := v.(string)
		if !ok && v != nil {
			return scimBad("invalidValue", "The value of %s has to be a text.", cut(cleanLine(key), 60))
		}
		if s = cleanLine(s); len([]rune(s)) > 200 {
			return scimBad("invalidValue", "The value of %s is too long.", cut(cleanLine(key), 60))
		}
		*to = &s
		return nil
	}
	switch key = plainKey(key); key {
	case "username":
		return text(&q.user)
	case "externalid":
		return text(&q.external)
	case "displayname":
		return text(&q.display)
	case "name.formatted":
		return text(&q.formatted)
	case "name.givenname":
		return text(&q.given)
	case "name.familyname":
		return text(&q.family)
	case "name":
		parts, _ := v.(map[string]any)
		return q.takeAll("name.", parts)
	case "active":
		on, ok := v.(bool)
		if s, is := v.(string); is {
			on, ok = strings.EqualFold(s, "true"), strings.EqualFold(s, "true") || strings.EqualFold(s, "false")
		}
		if !ok {
			return scimBad("invalidValue", "The value of active is true or false.")
		}
		q.active = &on
	case "emails", `emails[type eq "work"]`, `emails[primary eq true]`:
		list, ok := v.([]any)
		if !ok && v != nil {
			list = []any{v}
		}
		var best any
		for _, x := range list {
			one, _ := x.(map[string]any)
			if one == nil {
				continue
			}
			if best == nil || one["primary"] == true {
				best = one["value"]
			}
		}
		v = best
		return text(&q.email)
	case "emails.value", `emails[type eq "work"].value`, `emails[primary eq true].value`:
		return text(&q.email)
	default:
		// A change of these that is not understood must not look as if it worked.
		if strings.HasSuffix(key, "active") || strings.HasSuffix(key, "username") {
			return scimPath(key)
		}
	}
	return nil
}
func scimPath(key string) error {
	return scimBad("invalidPath", "The path %s is not known here.", cut(cleanLine(key), 60))
}

// parts gives the attributes of an object in one order. The same one twice in
// other letters would be a choice.
func parts(in map[string]any) (out []operation, e error) {
	for _, k := range slices.Sorted(maps.Keys(in)) {
		if slices.ContainsFunc(out, func(x operation) bool { return plainKey(x.path) == plainKey(k) }) {
			return nil, scimBad("invalidSyntax", "The attribute %s is there twice.", cut(cleanLine(k), 60))
		}
		out = append(out, operation{path: k, value: in[k]})
	}
	return out, nil
}
func (q *wishes) takeAll(before string, in map[string]any) error {
	all, e := parts(in)
	for _, x := range all {
		if e == nil {
			e = q.take(before+x.path, x.value)
		}
	}
	return e
}

// wishesIn reads a person as a whole, or the changes to one.
func wishesIn(in Row, some bool) (*wishes, error) {
	q := &wishes{}
	if !some {
		if e := q.takeAll("", in); e != nil {
			return nil, e
		}
		if q.user == nil || *q.user == "" {
			return nil, scimBad("invalidValue", "A person needs a userName.")
		}
		return q, nil
	}
	ops, e := operations(in)
	if e != nil {
		return nil, e
	}
	for _, op := range ops {
		if op.do == "remove" {
			if key := plainKey(op.path); key == "username" || key == "active" || key == "" {
				return nil, scimBad("mutability", "This cannot be taken away.")
			}
			if e := q.take(op.path, nil); e != nil {
				return nil, e
			}
			continue
		}
		if op.path != "" {
			if e := q.take(op.path, op.value); e != nil {
				return nil, e
			}
			continue
		}
		parts, ok := op.value.(map[string]any)
		if !ok {
			return nil, scimBad("invalidValue", "Without a path the value has to be an object.")
		}
		if e := q.takeAll("", parts); e != nil {
			return nil, e
		}
	}
	if q.user != nil && *q.user == "" {
		return nil, scimBad("invalidValue", "A person needs a userName.")
	}
	return q, nil
}

type operation struct {
	do, path string
	value    any
}

func operations(in Row) (out []operation, e error) {
	for k, v := range in {
		if !strings.EqualFold(k, "Operations") {
			continue
		}
		list, _ := v.([]any)
		if len(list) > 1000 {
			return nil, &scimFault{http.StatusRequestEntityTooLarge, "tooMany", "This is too much at once."}
		}
		for _, x := range list {
			one, _ := x.(map[string]any)
			op := operation{value: one["value"]}
			op.do, _ = one["op"].(string)
			op.path, _ = one["path"].(string)
			if op.do = strings.ToLower(op.do); !slices.Contains([]string{"add", "replace", "remove"}, op.do) {
				return nil, scimBad("invalidSyntax", "An operation is add, replace or remove.")
			}
			out = append(out, op)
		}
	}
	if len(out) == 0 {
		return nil, scimBad("invalidSyntax", "There are no operations.")
	}
	return out, nil
}

// onto lays what the directory wants over what it said before, and says which
// login comes out of it.
func (q *wishes) onto(was *listing, now time.Time) (*listing, string) {
	l := *was
	set := func(to *string, v *string) {
		if v != nil {
			*to = *v
		}
	}
	set(&l.User, q.user)
	set(&l.External, q.external)
	set(&l.Email, q.email)
	set(&l.Given, q.given)
	set(&l.Family, q.family)
	switch {
	case q.display != nil && *q.display != "":
		l.Display = *q.display
	case q.formatted != nil && *q.formatted != "":
		l.Display = *q.formatted
	case q.given != nil || q.family != nil || q.display != nil:
		l.Display = ""
	}
	l.Changed = now
	login := tidyLogin(l.User)
	if !strings.Contains(login, "@") && strings.Contains(l.Email, "@") {
		login = tidyLogin(l.Email)
	}
	return &l, login
}

func (s *scim) taken(login string, but int) bool {
	return s.b.find(func(x *account) bool { return x.Login == login && x.ID != but }) != nil
}
func scimTaken() error {
	return &scimFault{http.StatusConflict, "uniqueness", "Somebody here has this userName already."}
}

// fresh reads the accounts again after a change.
func (s *scim) fresh(e error) error {
	if e != nil {
		return e
	}
	_, e = s.b.look(s.ctx, "")
	return e
}

// join adds somebody.
func (s *scim) join(in Row) (Row, error) {
	q, e := wishesIn(in, false)
	if e != nil {
		return nil, e
	}
	a, b, d, now := s.a, s.b, s.groups(), s.b.time()
	l, login := q.onto(&listing{}, now)
	off := q.active != nil && !*q.active
	if x := b.find(func(x *account) bool { return x.Login == login }); x != nil {
		if x.Program || x.Listed == nil || !x.Listed.Gone {
			return nil, scimTaken()
		}
		// Somebody who was removed comes back. An address can also go to somebody
		// else after a while, and that person must not get what this one had.
		if l.External == "" || x.Listed.External != l.External {
			return nil, &scimFault{http.StatusConflict, "uniqueness", "This userName belonged to somebody who left. If it is the same person, an administrator can let them back in here."}
		}
		if e := s.fresh(b.alter(s.ctx, x.ID, s.by, "Came back from the directory", func(_ accountTx, y *account) (string, error) {
			if y.Role == "admin" {
				return "", refuse("An administrator has to do this here.")
			}
			y.Name = l.name()
			y.Role, y.Team, y.Companies = d.Role, nil, slices.Clone(d.Companies)
			if y.Stopped && !y.Listed.Left {
				// An administrator stopped them, and only an administrator ends that.
				l.Left = false
			} else {
				y.Stopped, l.Left = off, off
			}
			l.Moved = y.Listed.Moved
			y.Listed = l
			return "", nil
		})); e != nil {
			return nil, e
		}
		s.rename(x.User, l.name())
		return s.user(b.find(func(y *account) bool { return y.ID == x.ID })), nil
	}
	x := &account{Login: login, Name: l.name(), Role: d.Role, User: a.config.DefaultUser, Companies: slices.Clone(d.Companies), Listed: l, Stopped: off}
	l.Left = off
	// Everything is checked before there is a person without a sign-in.
	if x.Role == "admin" {
		return nil, refuse("The directory cannot make an administrator.")
	}
	if e = a.checkAccount(x); e != nil {
		return nil, scimBad("invalidValue", "%s", e)
	}
	if a.nameField() == "" {
		return nil, refuse("A person needs more than a name here. An administrator has to add them.")
	}
	if x.User, e = a.newUser(l.name()); e != nil {
		return nil, scimBad("invalidValue", "%s", e)
	}
	if e = s.fresh(b.add(s.ctx, x, s.by, "Added by the directory as "+a.roleLabel(x.Role))); e != nil {
		return nil, e
	}
	return s.user(b.find(func(y *account) bool { return y.ID == x.ID })), nil
}

// rename gives the record of a person the name that the directory has.
func (s *scim) rename(user int, name string) {
	a := s.a
	field, r := a.nameField(), a.resource(a.config.IdentityResource)
	if field == "" || r == nil || name == "" {
		return
	}
	was := a.state.find(r.Route, user)
	if was == nil || was[r.field(field).Key] == name {
		return
	}
	in := Row{field: name}
	for _, f := range r.Fields {
		if f.Key == "version" {
			in[f.Name] = was["version"]
		}
	}
	if _, e := a.write(*r, user, in, ""); e != nil {
		// The sign-in is right. Only the record keeps its older name.
		log.Print("accounts: the name of a person: ", e)
	}
}

// change brings somebody up to date.
func (s *scim) change(x *account, q *wishes) error {
	now, name := s.b.time(), ""
	was := func(x *account) *listing {
		if x.Listed != nil {
			return x.Listed
		}
		return &listing{User: x.Login, Display: x.Name}
	}
	l, login := q.onto(was(x), now)
	if x.Role == "admin" {
		// Whoever has another address there still has to be stopped here.
		login = x.Login
	}
	if login != x.Login {
		trial := *x
		trial.Login = login
		if s.taken(login, x.ID) {
			return scimTaken()
		}
		if e := s.a.checkAccount(&trial); e != nil {
			return scimBad("invalidValue", "%s", e)
		}
	}
	same := x.Listed != nil && login == x.Login && *q.unchanged(l, x.Listed) == *x.Listed && (q.active == nil || *q.active == !x.Stopped)
	if same {
		return nil
	}
	e := s.fresh(s.b.alter(s.ctx, x.ID, s.by, "", func(t accountTx, y *account) (string, error) {
		l, login := q.onto(was(y), now)
		var more []string
		if y.Role == "admin" && y.Login != login {
			login = y.Login
			more = append(more, "The directory has another address. An administrator keeps the one from here")
		}
		if y.Login != login {
			// A link that is on its way went to the older address.
			if e := t.unlink(y.ID); e != nil {
				return "", e
			}
			if e := t.end(y.ID, "", ""); e != nil {
				return "", e
			}
			more = append(more, "Address changed by the directory, was "+y.Login)
			y.Login, l.Moved = login, true
		}
		if q.active != nil {
			switch {
			case !*q.active && !y.Stopped:
				y.Stopped, l.Left = true, true
				more = append(more, "Access stopped by the directory")
			case *q.active && y.Stopped && l.Left:
				y.Stopped, l.Left = false, false
				more = append(more, "Let back in by the directory")
			}
		}
		y.Listed = l
		if name = l.name(); y.Name != name {
			more = append(more, "Name changed by the directory, was "+y.Name)
			y.Name = name
		}
		for _, what := range more {
			if e := t.note(accountNote{At: now, Account: y.ID, Who: y.Login, By: s.by.login, What: what, Address: s.by.address}); e != nil {
				return "", e
			}
		}
		return "", nil
	}))
	if e == nil && name != "" {
		s.rename(x.User, name)
	}
	return e
}

// unchanged compares without the moment.
func (q *wishes) unchanged(l, was *listing) *listing {
	y := *l
	y.Changed = was.Changed
	return &y
}

// leave takes somebody out. What they did stays, and so does the sign-in, but
// nothing they had opens it any more.
func (s *scim) leave(x *account) error {
	return s.fresh(s.b.alter(s.ctx, x.ID, s.by, "Removed by the directory, access stopped", func(t accountTx, y *account) (string, error) {
		l := listing{User: y.Login}
		if y.Listed != nil {
			l = *y.Listed
		}
		// Whoever was stopped here before stays that way when they come back.
		l.Left = l.Left || !y.Stopped
		l.Gone, l.Grouped, l.Changed = true, false, s.b.time()
		y.Listed, y.Stopped = &l, true
		y.Secret, y.Passkeys, y.Single = "", nil, false
		d, e := t.directory()
		if e != nil || d == nil {
			return "", e
		}
		for i := range d.Groups {
			d.Groups[i].Members = slices.DeleteFunc(slices.Clone(d.Groups[i].Members), func(id int) bool { return id == y.ID })
		}
		return "", t.setDirectory(d)
	}))
}

// members reads who is in a group. Whoever is not here is left out.
func (s *scim) members(v any) (out []int) {
	list, ok := v.([]any)
	if !ok {
		list = []any{v}
	}
	for _, x := range list {
		one, _ := x.(map[string]any)
		text, _ := one["value"].(string)
		if id := parseID(text); id > 0 && s.b.find(func(y *account) bool {
			return y.ID == id && !y.Program && (y.Listed == nil || !y.Listed.Gone)
		}) != nil {
			out = append(out, id)
		}
	}
	return out
}

func groupName(v any) (string, error) {
	name, _ := v.(string)
	if name = cleanLine(name); name == "" || len([]rune(name)) > 200 {
		return "", scimBad("invalidValue", "A group needs a displayName.")
	}
	return name, nil
}

// gather adds a group.
func (s *scim) gather(in Row) (Row, error) {
	token, _ := newToken()
	g := dirGroup{ID: tokenHash(token)[:20]}
	all, e := parts(in)
	if e != nil {
		return nil, e
	}
	for _, x := range all {
		v := x.value
		switch plainKey(x.path) {
		case "displayname":
			g.Name, e = groupName(v)
		case "externalid":
			text, _ := v.(string)
			g.External = cut(cleanLine(text), 200)
		case "members":
			if v != nil {
				g.Members = s.members(v)
			}
		}
		if e != nil {
			return nil, e
		}
	}
	if g.Name == "" {
		return nil, scimBad("invalidValue", "A group needs a displayName.")
	}
	e = s.b.regroup(s.ctx, s.a, s.by, "", func(d *directory) error {
		if slices.ContainsFunc(d.Groups, func(x dirGroup) bool { return strings.EqualFold(x.Name, g.Name) }) {
			return &scimFault{http.StatusConflict, "uniqueness", "There is a group with this name already."}
		}
		if len(d.Groups) >= mostTeams {
			return refuse("There are too many groups. Send only those that decide a role here.")
		}
		d.Groups = append(d.Groups, g)
		return nil
	})
	return s.group(g), s.fresh(e)
}

var oneMember = regexp.MustCompile(`(?i)^members\[value eq "([0-9]+)"\]$`)

// regroup changes a group.
func (s *scim) regroup(id string, in Row, some bool) error {
	var ops []operation
	if some {
		var e error
		if ops, e = operations(in); e != nil {
			return e
		}
	} else {
		ops = []operation{{"replace", "", map[string]any(in)}, {"replace", "members", in["members"]}}
		if in["members"] == nil {
			ops[1].value = []any{}
		}
	}
	return s.fresh(s.b.regroup(s.ctx, s.a, s.by, "", func(d *directory) error {
		i := d.group(id)
		if i < 0 {
			return missing
		}
		g := &d.Groups[i]
		var apply func(op operation, inside bool) error
		apply = func(op operation, inside bool) error {
			key := plainKey(op.path)
			if m := oneMember.FindStringSubmatch(strings.TrimSpace(op.path)); m != nil && op.do == "remove" {
				key, op.value = "members", []any{map[string]any{"value": m[1]}}
			}
			switch key {
			case "":
				value, ok := op.value.(map[string]any)
				if !ok || op.do == "remove" || inside {
					return scimBad("noTarget", "Without a path the value has to be an object.")
				}
				all, e := parts(value)
				if e != nil {
					return e
				}
				for _, x := range all {
					if e := apply(operation{op.do, x.path, x.value}, true); e != nil {
						return e
					}
				}
			case "displayname":
				name, e := groupName(op.value)
				if e != nil {
					return e
				}
				g.Name = name
			case "externalid":
				text, _ := op.value.(string)
				g.External = cut(cleanLine(text), 200)
			case "members":
				who := s.members(op.value)
				switch {
				case op.do == "remove" && op.value == nil:
					g.Members = nil
				case op.do == "remove":
					g.Members = slices.DeleteFunc(slices.Clone(g.Members), func(id int) bool { return slices.Contains(who, id) })
				case op.do == "replace":
					g.Members = who
				default:
					g.Members = append(slices.Clone(g.Members), who...)
				}
				slices.Sort(g.Members)
				if g.Members = slices.Compact(g.Members); len(g.Members) > mostMembers {
					return refuse("There are too many people in this group.")
				}
			default:
				if !inside || strings.HasPrefix(key, "members") {
					return scimPath(op.path)
				}
			}
			return nil
		}
		for _, op := range ops {
			if e := apply(op, false); e != nil {
				return e
			}
		}
		return nil
	}))
}
func (s *scim) scatter(id string) error {
	return s.fresh(s.b.regroup(s.ctx, s.a, s.by, "", func(d *directory) error {
		i := d.group(id)
		if i < 0 {
			return missing
		}
		d.Groups = slices.Delete(slices.Clone(d.Groups), i, i+1)
		return nil
	}))
}

// regroup changes the groups or what they are good for, and gives everybody the
// role that follows from it. Administrators are left alone.
func (b *book) regroup(ctx context.Context, a *Engine, by visitor, what string, change func(*directory) error) error {
	return b.store.change(ctx, func(t accountTx) error {
		d, e := t.directory()
		if e != nil {
			return e
		}
		if d == nil {
			return refuse("The directory is no longer connected.")
		}
		d.Groups = slices.Clone(d.Groups)
		if e = change(d); e != nil {
			return e
		}
		if e = t.setDirectory(d); e != nil {
			return e
		}
		if what != "" {
			if e = t.note(accountNote{At: b.time(), Account: by.account, Who: by.login, By: by.login, What: what, Address: by.address, Device: by.device}); e != nil {
				return e
			}
		}
		all, e := t.accounts()
		if e != nil {
			return e
		}
		roles := d.roles()
		for _, x := range all {
			if x.Program || x.Role == "admin" || x.Listed != nil && x.Listed.Gone {
				continue
			}
			role := roles[x.ID]
			grouped := role != ""
			if x.Listed == nil && !grouped {
				continue
			}
			if !grouped && x.Listed.Grouped {
				role = d.Role
			}
			l := listing{User: x.Login, Display: x.Name, Changed: b.time()}
			if x.Listed != nil {
				l = *x.Listed
			}
			if (role == "" || role == x.Role) && x.Listed != nil && l.Grouped == grouped {
				continue
			}
			l.Grouped, x.Listed = grouped, &l
			was := x.Role
			if role != "" && role != was {
				x.Role, x.Team = role, nil
				if e = t.end(x.ID, "", ""); e != nil {
					return e
				}
				if e = t.note(accountNote{At: b.time(), Account: x.ID, Who: x.Login, By: directoryName, What: "Role is now " + a.roleLabel(role) + ", was " + a.roleLabel(was) + ", by a group of the directory"}); e != nil {
					return e
				}
			}
			if e = t.save(x); e != nil {
				return e
			}
		}
		return nil
	})
}

// about says what this server can do. Directories ask before they start.
func (s *scim) about(kind, id string) (Row, error) {
	can := func(on bool) Row { return Row{"supported": on} }
	list := func(all []Row) (Row, error) {
		if id != "" {
			for _, x := range all {
				if x["id"] == id {
					return x, nil
				}
			}
			return nil, missing
		}
		return Row{"schemas": []string{scimMessage + "ListResponse"}, "totalResults": len(all), "startIndex": 1, "itemsPerPage": len(all), "Resources": all}, nil
	}
	switch kind {
	case "ServiceProviderConfig":
		return Row{"schemas": []string{scimSchema + "ServiceProviderConfig"}, "patch": can(true), "bulk": Row{"supported": false, "maxOperations": 0, "maxPayloadSize": 0}, "filter": Row{"supported": true, "maxResults": mostListed},
			"changePassword": can(false), "sort": can(false), "etag": can(false), "authenticationSchemes": []Row{{"type": "oauthbearertoken", "name": "Bearer", "description": "A key that an administrator makes on the People page", "primary": true}},
			"meta": Row{"resourceType": "ServiceProviderConfig", "location": s.base + "/ServiceProviderConfig"}}, nil
	case "ResourceTypes":
		var all []Row
		for _, x := range []string{"User", "Group"} {
			all = append(all, Row{"schemas": []string{scimSchema + "ResourceType"}, "id": x, "name": x, "endpoint": "/" + x + "s", "schema": scimSchema + x, "meta": Row{"resourceType": "ResourceType", "location": s.base + "/ResourceTypes/" + x}})
		}
		return list(all)
	case "Schemas":
		field := func(name, kind string, more ...any) Row {
			out := Row{"name": name, "type": kind, "multiValued": false, "required": false, "caseExact": false, "mutability": "readWrite", "returned": "default", "uniqueness": "none"}
			for i := 0; i < len(more); i += 2 {
				out[more[i].(string)] = more[i+1]
			}
			return out
		}
		return list([]Row{
			{"schemas": []string{scimSchema + "Schema"}, "id": scimSchema + "User", "name": "User", "attributes": []Row{
				field("userName", "string", "required", true, "uniqueness", "server"), field("externalId", "string", "caseExact", true), field("displayName", "string"), field("active", "boolean"),
				field("name", "complex", "subAttributes", []Row{field("formatted", "string"), field("givenName", "string"), field("familyName", "string")}),
				field("emails", "complex", "multiValued", true, "subAttributes", []Row{field("value", "string"), field("type", "string"), field("primary", "boolean")}),
				field("groups", "complex", "multiValued", true, "mutability", "readOnly", "subAttributes", []Row{field("value", "string", "mutability", "readOnly"), field("display", "string", "mutability", "readOnly")})}},
			{"schemas": []string{scimSchema + "Schema"}, "id": scimSchema + "Group", "name": "Group", "attributes": []Row{
				field("displayName", "string", "required", true), field("externalId", "string", "caseExact", true),
				field("members", "complex", "multiValued", true, "subAttributes", []Row{field("value", "string")})}},
		})
	}
	return nil, missing
}

// changeDirectory is for the administrator who connects the directory. It asks
// for the password, like every change of who can come in.
func (a *Engine) changeDirectory(w http.ResponseWriter, r *http.Request, v *visit) (*http.Request, bool) {
	form, ok := formOf(w, r)
	if !ok {
		return r, true
	}
	b, ctx, done := a.door, r.Context(), form.Get("do")
	e := error(nil)
	if v.person.Secret == "" {
		e = refuse("You have no password here. Another administrator can make you a link to choose one. Whoever changes this needs a way in without the provider.")
	} else {
		_, e = b.ownPassword(ctx, v.account, form.Get("old"), v.visitor)
	}
	if e == nil {
		// The companies and what a person needs are part of the application.
		var free func()
		if free, e = a.commandDecision(ctx); e == nil {
			e = a.turnDirectory(ctx, done, form, v)
			free()
		}
	}
	if e == nil && v.key == "" {
		http.Redirect(w, r, "/"+a.opt.AppPrefix+"/access?tab=directory&done="+done, http.StatusSeeOther)
		return r, true
	}
	if e != nil {
		v.wrong = complain(e)
	}
	form.Del("old")
	v.form = form
	r = r.Clone(ctx)
	r.Method, r.Body = "GET", http.NoBody
	r.URL.Path, r.URL.RawQuery = "/access", "tab=directory"
	if v.key != "" {
		r.URL.RawQuery += "&done=" + done
	}
	return r, false
}
func (a *Engine) turnDirectory(ctx context.Context, do string, form url.Values, v *visit) error {
	b := a.door
	fits := func(role string) error {
		if _, ok := a.config.Policies[role]; !ok {
			return refuse("Choose a role.")
		}
		return nil
	}
	// The companies where somebody new works, when there is a choice.
	var offices []string
	if list := a.places(Identity{Role: "admin"}); do == "start" || do == "save" {
		if e := fits(form.Get("role")); e != nil {
			return e
		}
		for _, p := range list {
			if slices.Contains(form["company"], p.Word) {
				offices = append(offices, p.Word)
			}
		}
		if len(list) > 0 && len(offices) == 0 {
			return refuse("Choose at least one company.")
		}
		if slices.Equal(offices, []string{"first"}) {
			offices = nil
		}
	}
	token, _ := newToken()
	token = directoryKey + token
	keep := func(what string, change func(d *directory) (*directory, error)) error {
		return b.store.change(ctx, func(t accountTx) error {
			d, e := t.directory()
			if e != nil {
				return e
			}
			if d == nil && do != "start" {
				return refuse("The directory is no longer connected.")
			}
			if d, e = change(d); e != nil {
				return e
			}
			if e = t.setDirectory(d); e != nil {
				return e
			}
			return t.note(accountNote{At: b.time(), Account: v.account, Who: v.login, By: v.login, What: what, Address: v.address, Device: v.device})
		})
	}
	switch do {
	case "start":
		if a.nameField() == "" {
			return refuse("A person needs more than a name here, so a directory cannot add anybody.")
		}
		e := keep("Connected the directory of the company", func(d *directory) (*directory, error) {
			if d != nil {
				return nil, refuse("There is a directory already.")
			}
			return &directory{Hash: tokenHash(token), End: token[len(token)-4:], Since: b.time(), Role: form.Get("role"), Companies: offices}, nil
		})
		if e == nil {
			v.key = token
		}
		return e
	case "renew":
		e := keep("Made a new key for the directory", func(d *directory) (*directory, error) {
			d.Hash, d.End, d.Since, d.Seen = tokenHash(token), token[len(token)-4:], b.time(), nil
			return d, nil
		})
		if e == nil {
			v.key = token
		}
		return e
	case "end":
		return keep("Disconnected the directory of the company", func(*directory) (*directory, error) { return nil, nil })
	case "save":
		return b.regroup(ctx, a, v.visitor, "Changed which roles come from the directory", func(d *directory) error {
			d.Role, d.Companies = form.Get("role"), offices
			at := map[string]int{}
			for i := range d.Groups {
				g := &d.Groups[i]
				at[g.ID] = i + 1
				if !form.Has("role_" + g.ID) {
					// It came while the administrator was looking at the page.
					continue
				}
				if g.Role = form.Get("role_" + g.ID); g.Role != "" {
					if e := fits(g.Role); e != nil {
						return e
					}
				}
				if n := parseID(form.Get("order_" + g.ID)); n > 0 {
					at[g.ID] = n
				}
			}
			slices.SortStableFunc(d.Groups, func(x, y dirGroup) int { return cmp.Compare(at[x.ID], at[y.ID]) })
			return nil
		})
	}
	return refuse("Choose what to do.")
}
