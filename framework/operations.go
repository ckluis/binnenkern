package binnenkern

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

var conflict = errors.New("revision conflict, reload before retrying")
var missing = errors.New("record not found")
var forbidden = errors.New("access denied")

// refused is one of these with the reason in words, so that a person or a
// program reads why an action is not for them, or not now.
type refused struct {
	kind error
	why  string
}

func (r refused) Error() string { return r.why }
func (r refused) Unwrap() error { return r.kind }

func (r Resource) project(row Row, editor bool) Row {
	result := Row{}
	for _, f := range r.Fields {
		if editor || !f.Private {
			result[f.Name] = row[f.Key]
		}
	}
	return result
}
func (a *Engine) catalog(editor bool) []Resource {
	out := make([]Resource, 0, len(a.model))
	for _, r := range a.model {
		out = append(out, a.public(r, editor))
	}
	return out
}

// public is a resource with the words that people and programs know its fields
// by. Without editor it leaves out private fields.
func (a *Engine) public(r Resource, editor bool) Resource {
	fields := make([]Field, 0, len(r.Fields))
	for _, f := range r.Fields {
		if f.Private && !editor {
			continue
		}
		if a.policy == nil {
			f.Synonyms = append(slices.Clone(f.Synonyms), a.config.FieldTerms[f.Name]...)
		}
		for _, p := range a.state.Feedback {
			if p.Field == f.Name && p.Status == "accepted" && p.Alias != "" && !slices.Contains(f.Synonyms, p.Alias) {
				f.Synonyms = append(f.Synonyms, p.Alias)
			}
		}
		fields = append(fields, a.localized(f))
	}
	r.Fields = fields
	return r
}
func (a *Engine) fields(editor bool, query string) []Field {
	result := []Field{}
	query = strings.ToLower(strings.TrimSpace(query))
	// Strip question framing without matching arbitrary words inside unrelated goals.
	if stripped, ok := strings.CutPrefix(normalize(query), "what is "); ok && stripped != "" {
		query = stripped
	}
	if stripped, ok := strings.CutPrefix(normalize(query), "what does "); ok {
		if key, ok := strings.CutSuffix(stripped, " mean"); ok && key != "" {
			query = key
		}
	}
	for _, r := range a.catalog(editor) {
		for _, f := range r.Fields {
			text := strings.ToLower(f.Label + " " + f.Name + " " + f.Description + " " + strings.Join(f.Synonyms, " "))
			if strings.Contains(text, query) || termMatch(text, query) {
				result = append(result, f)
			}
		}
	}
	return result
}
func (s *State) event(r Resource, id int, text, kind string) {
	s.Events = append(s.Events, Row{"kind": r.Alias, "id": float64(id), "text": text, "type": kind, "at": time.Now().UTC().Format(time.RFC3339Nano), "owner": 0})
}
func (a *Engine) apply(s *State, r Resource, id int, input Row, runRule bool) (Row, error) {
	before := maps.Clone(s.find(r.Route, id))
	x, e := a.applyOperation(s, r, id, input, runRule, "")
	if e == nil {
		e = a.needsOwn(s, r, before, x, input)
	}
	return x, e
}

// highestChosen leaves room for the numbers that follow by themselves.
const highestChosen = 999999999

func (a *Engine) applyOperation(s *State, r Resource, id int, input Row, runRule bool, action string) (Row, error) {
	pk, rev := r.prefix()+"_id", r.prefix()+"_version"
	create := id == 0
	input = a.evenCode(r, input)
	if a.isLine(r.Route) && action != "@lines" && action != madeLines {
		return nil, fmt.Errorf("save %s together with their %s", r.Route, a.config.Lines[r.Route].Parent)
	}
	if action != keptAction && r.Own != nil && r.Own.Archived != "" {
		return nil, fmt.Errorf("%s is in the archive. An administrator can take it back into use", r.Own.Name)
	}
	if action != keptAction && action != relationAction && slices.Contains(a.guarded(), r.Route) {
		return nil, fmt.Errorf("%s are written on the record they belong to", r.Route)
	}
	if action != keptAction {
		if e := a.guardRooms(s, r, id, input); e != nil {
			return nil, e
		}
		if a.isTalk(r.Route) {
			return nil, fmt.Errorf("conversations change in their mailbox")
		}
		if e := a.setsBox(s, r, id, input); e != nil {
			return nil, e
		}
		for _, name := range a.ofText(r.Route) {
			if input[name] != nil {
				return nil, fmt.Errorf("%s follows from the text", r.field(name).Label)
			}
		}
	}
	if action != extraAction && action != keptAction && a.extraHours(r.Route) {
		return nil, fmt.Errorf("%s follow from the rules", r.Route)
	}
	if _, kept := a.config.Instalments[r.Route]; kept {
		return nil, fmt.Errorf("%s follow from their document", r.Route)
	}
	if _, kept := a.config.Billings[r.Route]; kept && action == "" {
		return nil, fmt.Errorf("%s follow from their agreement", r.Route)
	}
	if e := a.billedUsage(s, r, id, input); e != nil {
		return nil, e
	}
	if p, kept := a.config.Spreads[r.Route]; kept {
		if err := a.booksPart(s, r, p, id, input, action); err != nil {
			return nil, err
		}
	}
	if action == "" && !create && lateOwn(r, input) {
		action = lateAction
	}
	if action == "" {
		if err := a.guardAttached(s, r, id, input); err != nil {
			return nil, err
		}
		if err := givenByRules(r, input); err != nil {
			return nil, err
		}
	}
	var x Row
	if create {
		id = max(s.Sequences[r.Route], s.last(r.Route)) + 1
		if f := r.field(pk); f.Chosen && input[pk] != nil {
			n := num(input[pk])
			if input[pk] != float64(n) || n < 1 || n > highestChosen {
				return nil, fmt.Errorf("%s is a whole number from 1 to %d", f.Label, highestChosen)
			}
			if y := s.find(r.Route, n); y != nil {
				return nil, fmt.Errorf("%d is already %s", n, a.recordTitle(r, y))
			}
			id = n
		}
		if r.field(pk).Chosen {
			input = maps.Clone(input)
			delete(input, pk)
		}
		x = Row{"id": float64(id), "version": float64(1)}
	} else {
		x = s.edit(r.Route, id)
		if x == nil {
			return nil, missing
		}
		if input[rev] != x["version"] {
			return nil, conflict
		}
	}
	if create && slices.Contains(a.config.Singles, r.Route) && s.last(r.Route) > 0 {
		return nil, fmt.Errorf("there is one %s already. Change that one", strings.ToLower(r.noun()))
	}
	if create {
		for _, l := range a.config.Lifecycles {
			if l.Resource == r.Route && l.Creator != "" {
				if a.actor.User < 1 {
					return nil, forbidden
				}
				x[r.field(l.Creator).Key] = float64(a.actor.User)
			}
		}
	}
	if action == "" && !create {
		if err := a.guardMove(s, r, x, input); err != nil {
			return nil, err
		}
	}
	before := maps.Clone(x)
	input, amounts := exchanged(input)
	var changed []string
	for k, v := range input {
		if k == rev && !create {
			continue
		}
		f := r.field(k)
		if f == nil || f.Managed || k == pk || k == rev {
			return nil, fmt.Errorf("unknown or reserved field %s", k)
		}
		if f.Any {
			v = a.recordLink(v)
		}
		if f.Own != nil && f.Unique {
			v = tidied(v)
		}
		if f.Bare {
			v = bared(v)
		}
		if f.Many != "" {
			var err error
			if v, err = severalIn(v); err != nil {
				return nil, fmt.Errorf("invalid %s: %w", k, err)
			}
			if f.Fits != "" {
				for _, id := range several(v) {
					if y := s.find(f.Many, id); y != nil && !slices.Contains(several(x[f.Key]), id) && !a.eligible(Action{Resource: f.Many, Scope: f.Fits}, y) {
						return nil, fmt.Errorf("%s: %s cannot be chosen", f.Label, a.recordTitle(*a.resource(f.Many), y))
					}
				}
			}
		}
		if !f.check(v) && !(s.trial && v == unanswered) {
			return nil, fmt.Errorf("invalid %s%s", k, f.because(v))
		}
		if f.isCode() && f.Optional && v == a.config.AccountingCurrency {
			// Empty stands for the currency of the company, so that it has one spelling.
			v = nil
		}
		if f.None != "" && v == 0.0 {
			// It keeps the choice empty when another value would be copied.
			v = nil
		}
		if x[f.Key] == v {
			continue
		}
		changed = append(changed, f.Label)
		x[f.Key] = v
	}
	if action != keptAction {
		if err := a.byKeeper(s, r, before, x, create, action); err != nil {
			return nil, err
		}
	}
	if action != keptAction {
		a.ownRate(r, before, x, input, create)
	}
	a.readClock(r, before, x)
	a.fill(s, r, before, x, input, create)
	if action != keptAction {
		if err := a.addsAsKeeper(s, r, before, x, create, action); err != nil {
			return nil, err
		}
	}
	if err := a.grows(s, r, before, x, input, create); err != nil {
		return nil, err
	}
	if err := a.keepsStage(s, r, before, x, input, create); err != nil {
		return nil, err
	}
	if !create {
		if err := a.keepsKind(s, r, before, x); err != nil {
			return nil, err
		}
	}
	if action == "" || action == lateAction {
		if err := a.refuseOwn(r, before, x, input); err != nil {
			return nil, err
		}
	}
	if err := a.ratesKnown(r, x); err != nil {
		return nil, err
	}
	if err := a.exchange(r, x, amounts); err != nil {
		return nil, err
	}
	if !create {
		if err := a.keepsCurrency(s, r, before, x); err != nil {
			return nil, err
		}
	}
	for _, f := range r.Fields {
		if n, ok := x[f.Key].(float64); ok && f.Lasts != nil {
			// A clock that ran this long was probably forgotten.
			if most := f.Lasts.Most; most > 0 && n > most && input[f.Name] == nil && before[f.Key] != n {
				return nil, errors.New(cmp.Or(f.Lasts.Refusal, fmt.Sprintf("The clock ran for %s hours. Enter %s yourself", plain(n), strings.ToLower(f.Label))))
			}
			if err := f.bounds(n); err != nil {
				return nil, err
			}
		}
	}
	if err := a.fitting(s, r, before, x, input, action); err != nil {
		return nil, err
	}
	if err := a.countDays(s, r, before, x); err != nil {
		return nil, err
	}
	if err := a.knownZone(r, x); err != nil {
		return nil, err
	}
	if err := a.countHours(s, r, before, x); err != nil {
		return nil, err
	}
	if err := a.proofDays(s, r, before, x, create); err != nil {
		return nil, err
	}
	if err := a.fairExtra(s, r, x); err != nil {
		return nil, err
	}
	if err := a.keepsCalendar(s, r, before, x, create, action); err != nil {
		return nil, err
	}
	if create || len(changed) > 0 {
		a.retime(s, r, before, x)
	}
	if _, err := a.calculate(s, r, x); err != nil {
		return nil, err
	}
	if err := a.apart(s, r, before, x, create); err != nil {
		return nil, err
	}
	if err := a.apartHours(s, r, before, x, create, action); err != nil {
		return nil, err
	}
	if err := a.proves(s, r, before, x, create); err != nil {
		return nil, err
	}
	if c := a.config.Rollup; c != nil && c.Child == r.Route && c.Phase != nil && !create && len(changed) > 0 {
		// An editor may classify an existing child into the active phase. Never combine
		// that correction with completion or move a held record to another parent.
		if c.held(s, x) || c.held(s, before) && (before[c.Foreign] != x[c.Foreign] || before[c.Done] != x[c.Done] || action != "" || before[c.Phase.Marker] != nil) {
			return nil, fmt.Errorf("on hold until the parent returns to the matching phase")
		}
	}
	if c := a.config.Rollup; c != nil && c.Child == r.Route && c.Phase != nil && c.Phase.Pending != "" && x[c.Phase.Marker] == c.Phase.Pending && x[c.Done] == true {
		return nil, fmt.Errorf("accept the assignment before completing it")
	}
	if err := a.keepsPlan(s, r, before, x, input); err != nil {
		return nil, err
	}
	if err := a.enforceState(r, before, x, true, action); err != nil {
		return nil, err
	}
	if !create && (action == "" || action == lateAction) {
		for _, f := range r.Fields {
			if f.Fixed != "" && before[r.field(f.Fixed).Key] != nil && before[f.Key] != x[f.Key] {
				return nil, fmt.Errorf("%s is fixed after creation", f.Label)
			}
		}
	}
	if create {
		if err := a.namesNumbers(s, r, x); err != nil {
			return nil, err
		}
	}
	was := before
	if create {
		was = nil
	}
	if err := a.enforceLocks(s, r, was, x); err != nil {
		return nil, err
	}
	if err := a.transitions(s, r, before, x); err != nil {
		return nil, err
	}
	if create {
		s.put(r.Route, x)
		if !a.isLine(r.Route) {
			a.happened(s, r, id, "Created "+numberOf(&r, id), nil)
		}
	} else if len(changed) > 0 {
		x["version"] = float64(num(x["version"]) + 1)
		slices.Sort(changed)
		if written := a.ofText(r.Route); action == keptAction && written != nil {
			a.happened(s, r, id, a.textActivity(r, before, x), nil)
		} else if !a.isLine(r.Route) {
			a.happened(s, r, id, "Updated "+strings.Join(changed, ", "), differences(r, before, x, written...))
		}
	} else {
		return x, nil
	}
	if err := a.settlesRate(s, r, was, x, action); err != nil {
		return nil, err
	}
	if err := a.tellsBox(s, r, before, x, create); err != nil {
		return nil, err
	}
	if err := a.carry(s, r, before, x); err != nil {
		return nil, err
	}
	if err := a.keepUp(s, r, before, x); err != nil {
		return nil, err
	}
	if create {
		if err := a.numbersMove(s, r, x); err != nil {
			return nil, err
		}
	} else if len(a.config.Traces) > 0 {
		if err := a.fixedMove(s, r, before, x); err != nil {
			return nil, err
		}
		if err := a.numbersItem(s, r, before, x); err != nil {
			return nil, err
		}
	}
	for _, t := range a.config.Structures {
		// Another usual structure can close a loop as well.
		if f := r.field(t.Usual); f != nil && f.Ref == t.Resource && x[f.Key] != before[f.Key] {
			if err := a.unlooped(s, r, x); err != nil {
				return nil, err
			}
		}
	}
	if err := a.follows(r, x); err != nil {
		return nil, err
	}
	if create {
		if err := a.joins(s, r, x); err != nil {
			return nil, err
		}
		if err := a.copies(s, r, x); err != nil {
			return nil, err
		}
		if err := a.copiesCanvas(s, r, x); err != nil {
			return nil, err
		}
		if err := a.opensStages(s, r, x); err != nil {
			return nil, err
		}
	}
	if err := a.pushPlan(s, r, before, x, action); err != nil {
		return nil, err
	}
	if err := a.rounds(s, r, before, x, create); err != nil {
		return nil, err
	}
	if err := a.swaps(s, r, before, x, create, action); err != nil {
		return nil, err
	}
	if err := a.extras(s, r, before, x); err != nil {
		return nil, err
	}
	a.frees(s, r, before, x)
	a.renewed(s, r, before, x)
	a.restarts(s, r, before, x)
	if err := a.closesTree(s, r, before, x); err != nil {
		return nil, err
	}
	// Lines follow a value that an action or a sequence sets on the document.
	if !create && action != "" && action != "@lines" && action != madeLines {
		if _, err := a.passOn(s, r, before, x); err != nil {
			return nil, err
		}
	}
	if runRule {
		if err := a.trigger(s, r, before, x, ""); err != nil {
			return nil, err
		}
	}
	return x, nil
}

// write saves a record with its lines. An action can follow in the same
// transaction.
func (a *Engine) write(r Resource, id int, in Row, then string) (Row, error) {
	if p := a.config.Presentation[r.Route]; a.isLine(r.Route) && len(p.Inline)+len(p.Quick) > 0 {
		if then != "" {
			return nil, fmt.Errorf("an action follows on the document, not on one of its lines")
		}
		return a.writeLine(r, id, in, false)
	}
	if a.policy != nil {
		return a.roleWrite(r, id, in, then)
	}
	if id > 0 && then == "" && a.planEdit(r, in).Mode == "row" {
		return a.patchOne(r, id, in)
	}
	s := a.state.clone()
	x, e := a.applyDocument(&s, r, id, in, true, "")
	if e != nil {
		return nil, e
	}
	id = num(x["id"])
	if e = a.thenRun(&s, r, id, then); e != nil {
		return nil, e
	}
	if e = a.commit(s); e != nil {
		return nil, e
	}
	return a.embed(r, id, r.project(a.state.find(r.Route, id), true), true), nil
}
func (a *Engine) snapshot() Row {
	rows := map[string][]Row{}
	for _, r := range a.model {
		for _, x := range a.state.all(r.Route) {
			y := maps.Clone(x)
			for _, f := range r.Fields {
				if f.protected() {
					delete(y, f.Key)
				}
			}
			rows[r.Route] = append(rows[r.Route], y)
		}
	}
	return Row{"revision": a.state.Revision, "model": a.catalog(true), "rows": rows, "events": plainEvents(a.everyEvent())}
}

// Browser batches use the short property names in the application manifest.
// Every mutation still goes through the same canonical validator as HTTP and MCP.
func (a *Engine) batch(in Row) error {
	if in["revision"] != float64(a.state.Revision) {
		return conflict
	}
	s := a.state.clone()
	changes, _ := in["changes"].([]any)
	if len(changes) == 0 || len(changes) > 500 {
		return fmt.Errorf("expected 1 to 500 changes")
	}
	own := map[string]bool{}
	for _, raw := range a.planOrder(changes) {
		item, _ := raw.(map[string]any)
		name, _ := item["route"].(string)
		r := a.resource(name)
		if r == nil {
			return missing
		}
		id := num(item["id"])
		if val, ok := item["id"]; ok && (id < 0 || val != float64(id)) {
			return fmt.Errorf("expected integer id")
		}
		if note, _ := item["note"].(string); note != "" {
			if s.find(name, id) == nil || len(note) > 16000 {
				return fmt.Errorf("invalid note")
			}
			kind := "Note"
			if item["type"] == "Call" {
				kind = "Call"
			}
			s.event(*r, id, note, kind)
			s.Events[len(s.Events)-1]["actor"] = a.actor.User
			if err := a.trigger(&s, *r, nil, s.find(name, id), kind); err != nil {
				return err
			}
			continue
		}
		props, _ := item["values"].(map[string]any)
		if props == nil {
			return fmt.Errorf("missing values")
		}
		// An earlier change of this batch may have moved this one along on a
		// timeline. That is no change by somebody else.
		key, version := fmt.Sprint(name, " ", id), r.prefix()+"_version"
		if _, planned := a.config.Plans[name]; planned && id > 0 && !own[key] {
			if was, now := a.state.find(name, id), s.find(name, id); was != nil && now != nil && props[version] == was["version"] {
				props = maps.Clone(props)
				props[version] = now["version"]
			}
		}
		own[key] = true
		if _, e := a.applyDocument(&s, *r, id, props, true, ""); e != nil {
			return e
		}
	}
	return a.commit(s)
}
