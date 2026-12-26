package binnenkern

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"strings"
)

// daily is a table of totals per day over a list that stays in PostgreSQL. It
// comes from the reports and statements of the definition. Triggers keep it up
// to date in the same save, whoever writes, so it never has to be trusted to a
// certain version of the server. Its columns are k, the group, d, the day, n,
// the number of records, and for each sum its number of values and its total.
type daily struct {
	Route, Scope string
	Rules        []Condition
	// Group and Date are paths, such as jln_lac_fk or jln_jrn_fk.jrn_date. Two
	// fields with a comma make one group, which leaves out records without them.
	Group, Date string
	// Apart leaves out the records that an earlier path already counts.
	Apart []string
	// Sums are fields. A sign in front takes only the amounts on that side.
	Sums []string
	name string
}

func (d *daily) at(sum string) int { return slices.Index(d.Sums, sum) }

// dailies lists the totals that the reports and statements can use.
func (a *Engine) dailies() []*daily {
	a = a.main()
	var out []*daily
	add := func(route, scope, group, date string, apart, sums []string) {
		r := a.resource(route)
		if r == nil {
			return
		}
		rules := a.config.Views[route][scope]
		for _, rule := range rules {
			// A view that moves with the clock would need new totals every day.
			for _, v := range rule.Values {
				if f := r.field(rule.Field); f == nil || a.sealedField(*f) || a.resolveDay(v) != v {
					return
				}
			}
		}
		if !a.canAdd(r, group, date, apart, sums) {
			return
		}
		for _, d := range out {
			if d.Route == route && string(encode(d.Rules)) == string(encode(rules)) && d.Group == group && slices.Equal(d.Apart, apart) && (date == "" || d.Date == date) {
				d.Sums = append(d.Sums, sums...)
				return
			}
		}
		out = append(out, &daily{Route: route, Scope: scope, Rules: rules, Group: group, Date: date, Apart: apart, Sums: slices.Clone(sums)})
	}
	// What has a day comes first, because it also answers for all days.
	for _, dated := range []bool{true, false} {
		for _, name := range sortedKeys(a.config.Reports) {
			report := a.config.Reports[name]
			for _, key := range sortedKeys(report.Collections) {
				c := report.Collections[key]
				if !c.daily() || dated != (c.Date != "") {
					continue
				}
				for _, group := range c.groups() {
					add(c.Resource, c.Scope, group, c.Date, nil, c.sums())
				}
			}
		}
	}
	for _, src := range a.addedUp() {
		var sums []string
		for _, key := range src.Sums {
			sums = append(sums, strings.TrimPrefix(key, "-"))
		}
		for _, name := range sortedKeys(src.By) {
			if strings.Contains(src.By[name], ",") {
				continue
			}
			add(src.Resource, src.Scope, src.By[name], src.Date, nil, sums)
		}
	}
	if c := a.config.Companies; c != nil && c.Eliminations != nil {
		now := a.config.Reports[c.Eliminations.Report].Collections[c.Eliminations.Now]
		add(now.Resource, now.Scope, c.Eliminations.crossed(now), now.Date, nil, now.sums())
	}
	for _, name := range sortedKeys(a.config.Statements) {
		for _, e := range a.config.Statements[name].Entries {
			for i, path := range e.Party {
				add(e.Resource, e.Scope, path, e.Date, e.Party[:i], []string{"+" + e.Amount, "-" + e.Amount})
			}
		}
	}
	for _, d := range out {
		slices.Sort(d.Sums)
		d.Sums = slices.Compact(d.Sums)
		raw, _ := json.Marshal(d)
		d.name = fmt.Sprintf("daily_%.36s_%x", a.resource(d.Route).Table, sha256.Sum256(raw))[:min(6+len(a.resource(d.Route).Table), 42)+13]
	}
	return out
}
func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
func (a *Engine) sealedField(f Field) bool { return f.protected() && len(a.opt.PrivacyKey) > 0 }

// daily tells whether totals per day can answer a collection.
func (c Collection) daily() bool {
	return !c.Items && c.Ages == nil && c.Weight == "" && c.PeriodKey == "" && !c.Remaining
}
func (c Collection) groups() []string {
	if len(c.Groups) == 0 {
		return []string{""}
	}
	return c.Groups
}
func (c Collection) sums() []string {
	var out []string
	for _, key := range []string{c.Sum, c.Less} {
		if key != "" {
			out = append(out, key)
		}
	}
	return out
}

// canAdd leaves out what a trigger could not keep right, such as two links to
// one list, where a change of one record would move the amount twice.
func (a *Engine) canAdd(r *Resource, group, date string, apart, sums []string) bool {
	through := map[string]string{}
	for _, path := range slices.Concat(strings.Split(group, ","), []string{date}, apart) {
		if path == "" {
			continue
		}
		f, to := a.path(r, path)
		if f == nil || a.sealedField(*f) || path == date && f.Type != "date" || path != date && f.Type != "string" && f.Type != "integer" {
			return false
		}
		own, _, linked := strings.Cut(path, ".")
		if !linked {
			continue
		}
		link := r.field(own)
		if link.Any || a.sealedField(*link) || to.Route == r.Route || through[to.Route] != "" && through[to.Route] != own {
			return false
		}
		through[to.Route] = own
	}
	for _, key := range sums {
		if f := r.field(strings.TrimLeft(key, "+-")); f == nil || !numeric(f) || a.sealedField(*f) {
			return false
		}
	}
	return true
}

// find gives the stored totals that answer a question.
func (a *Engine) stored(route, scope, group, date string, apart []string, sums ...string) *daily {
	m := a.main()
	rules := string(encode(m.config.Views[route][scope]))
	for _, d := range m.adds {
		if d.Route == route && string(encode(d.Rules)) == rules && d.Group == group && slices.Equal(d.Apart, apart) && (date == "" || d.Date == date) && !slices.ContainsFunc(sums, func(s string) bool { return d.at(s) < 0 }) {
			return d
		}
	}
	return nil
}

// adding is the SQL behind the totals.
type adding struct {
	a     *Engine
	d     *daily
	r     *Resource
	links []string
	keys  map[string][]string
	used  []string
	where []string
	group string
	day   string
	cols  string
	list  string
	up    string
}

func literal(v any) string { return "'" + strings.ReplaceAll(fmt.Sprint(v), "'", "''") + "'" }

func (a *Engine) adding(d *daily) *adding {
	s := &adding{a: a, d: d, r: a.resource(d.Route), keys: map[string][]string{}, group: "NULL::text", day: "NULL::date"}
	use := func(name string) string {
		if !slices.Contains(s.used, name) {
			s.used = append(s.used, name)
		}
		return "x." + q(name)
	}
	use(s.r.prefix() + "_id")
	expr := func(path string) string {
		own, next, linked := strings.Cut(path, ".")
		col := use(own)
		if !linked {
			return col
		}
		if !slices.Contains(s.links, own) {
			s.links = append(s.links, own)
			s.keys[own] = []string{a.resource(s.r.field(own).Ref).prefix() + "_id"}
		}
		if !slices.Contains(s.keys[own], next) {
			s.keys[own] = append(s.keys[own], next)
		}
		return s.alias(own) + "." + q(next)
	}
	for _, rule := range d.Rules {
		values := make([]any, len(rule.Values))
		for i, v := range rule.Values {
			values[i] = v
		}
		text, ok := testSQL(*s.r.field(rule.Field), use(rule.Field), rule.Op, values, func(v any) string { return literal(v) })
		if !ok {
			text = "false"
		}
		s.where = append(s.where, text)
	}
	if one, two, both := strings.Cut(d.Group, ","); both {
		s.group = "(" + expr(one) + "::text||':'||" + expr(two) + "::text)"
		s.where = append(s.where, s.group+" IS NOT NULL")
	} else if d.Group != "" {
		s.group = expr(d.Group)
	}
	if d.Date != "" {
		s.day = expr(d.Date)
	}
	for _, path := range d.Apart {
		s.where = append(s.where, expr(path)+" IS DISTINCT FROM "+s.group)
	}
	if len(d.Apart) > 0 {
		s.where = append(s.where, s.group+" IS NOT NULL")
	}
	s.cols, s.list = "n bigint NOT NULL", "k,d,n"
	s.up = "n=t.n+excluded.n"
	for i, key := range d.Sums {
		use(strings.TrimLeft(key, "+-"))
		s.cols += fmt.Sprintf(",c%d bigint NOT NULL,s%d numeric NOT NULL", i, i)
		s.list += fmt.Sprintf(",c%d,s%d", i, i)
		s.up += fmt.Sprintf(",c%d=t.c%d+excluded.c%d,s%d=t.s%d+excluded.s%d", i, i, i, i, i, i)
	}
	return s
}
func (s *adding) alias(link string) string { return "l" + strconv.Itoa(slices.Index(s.links, link)) }
func (s *adding) table(route string) string {
	return s.a.db.schema + q(s.a.resource(route).Table)
}

// joined links the other records, except one that the caller gives itself.
func (s *adding) joined(except string) string {
	out := ""
	for _, link := range s.links {
		if link != except {
			to := s.a.resource(s.r.field(link).Ref)
			out += " LEFT JOIN " + s.a.db.schema + q(to.Table) + " " + s.alias(link) + " ON " + s.alias(link) + "." + q(to.prefix()+"_id") + "=x." + q(link)
		}
	}
	return out
}

// rows adds up a source. A minus takes the same amounts away.
func (s *adding) rows(from, sign string, more ...string) string {
	out := "SELECT " + s.group + "," + s.day + "," + sign + "count(*)"
	for _, key := range s.d.Sums {
		col := "x." + q(strings.TrimLeft(key, "+-"))
		switch key[0] {
		case '+':
			col = "CASE WHEN " + col + ">0 THEN " + col + " END"
		case '-':
			col = "CASE WHEN " + col + "<0 THEN " + col + " END"
		}
		out += "," + sign + "count(" + col + ")," + sign + "coalesce(sum((" + col + ")::numeric),0)"
	}
	out += " FROM " + from
	if where := slices.Concat(s.where, more); len(where) > 0 {
		out += " WHERE " + strings.Join(where, " AND ")
	}
	return out + " GROUP BY 1,2"
}
func (s *adding) all() string { return s.rows(s.table(s.d.Route)+" x"+s.joined(""), "") }

func (s *adding) add(rows string) string {
	return "INSERT INTO " + s.a.db.schema + q(s.d.name) + " AS t (" + s.list + ") " + rows + " ON CONFLICT (k,d) DO UPDATE SET " + s.up + ";"
}
func image(which string, names []string) string {
	out := make([]string, len(names))
	for i, name := range names {
		out[i] = which + "." + q(name) + " AS " + q(name)
	}
	return "(SELECT " + strings.Join(out, ",") + ")"
}

// trigger writes a function that takes the old amounts away and adds the new.
func (s *adding) trigger(suffix, table string, names []string, before, after string) []string {
	fields := func(which string) string {
		out := make([]string, len(names))
		for i, name := range names {
			out[i] = which + "." + q(name)
		}
		return "ROW(" + strings.Join(out, ",") + ")"
	}
	fn := s.a.db.schema + q(s.d.name+suffix)
	body := "BEGIN IF TG_OP='UPDATE' THEN IF " + fields("OLD") + " IS NOT DISTINCT FROM " + fields("NEW") + " THEN RETURN NULL; END IF; END IF; " + before + after + " RETURN NULL; END"
	return []string{
		"CREATE FUNCTION " + fn + "() RETURNS trigger LANGUAGE plpgsql AS " + literalText(body),
		"CREATE TRIGGER " + q(s.d.name+suffix) + " AFTER INSERT OR UPDATE OR DELETE ON " + table + " FOR EACH ROW EXECUTE FUNCTION " + fn + "()",
	}
}
func literalText(v string) string {
	if strings.Contains(v, `\`) {
		return "E'" + strings.ReplaceAll(strings.ReplaceAll(v, `\`, `\\`), "'", "''") + "'"
	}
	return literal(v)
}

// build creates the table, fills it and starts to keep it.
func (s *adding) build() []string {
	kind := "text"
	if f, _ := s.a.path(s.r, s.d.Group); f != nil && f.Type == "integer" {
		kind = "bigint"
	}
	name := s.a.db.schema + q(s.d.name)
	out := []string{
		"CREATE TABLE " + name + " (k " + kind + ",d date," + s.cols + ",UNIQUE NULLS NOT DISTINCT (k,d))",
		"INSERT INTO " + name + " (" + s.list + ") " + s.all(),
		"ANALYZE " + name,
	}
	own := func(which, sign string) string {
		return s.add(s.rows(image(which, s.used)+" x"+s.joined(""), sign))
	}
	out = append(out, s.trigger("", s.table(s.d.Route), s.used,
		"IF TG_OP<>'INSERT' THEN "+own("OLD", "-")+" END IF; ",
		"IF TG_OP<>'DELETE' THEN "+own("NEW", "")+" END IF;")...)
	for _, link := range s.links {
		to := s.a.resource(s.r.field(link).Ref)
		id, names, alias := q(to.prefix()+"_id"), s.keys[link], s.alias(link)
		// A linked record that is not there yet, or no more, counts as empty.
		part := func(which, sign, on string) string {
			from := s.table(s.d.Route) + " x LEFT JOIN " + image(which, names) + " " + alias + " ON " + on + s.joined(link)
			return s.add(s.rows(from, sign, "x."+q(link)+"="+which+"."+id))
		}
		out = append(out, s.trigger("_"+alias, s.table(to.Route), names,
			"IF TG_OP='INSERT' THEN "+part("NEW", "-", "false")+" ELSE "+part("OLD", "-", "true")+" END IF; ",
			"IF TG_OP='DELETE' THEN "+part("OLD", "", "false")+" ELSE "+part("NEW", "", "true")+" END IF;")...)
	}
	return out
}

// keepDaily makes the totals of the lists that stay in PostgreSQL, and drops
// those that the definition no longer needs.
func (a *Engine) keepDaily(ctx context.Context, tx *sql.Tx, distant map[string]*far) error {
	if a.opt.CheckOnly {
		return nil
	}
	a.adds = nil
	var version int
	if e := tx.QueryRowContext(ctx, "SELECT current_setting('server_version_num')::int").Scan(&version); e != nil || version < 150000 {
		return e
	}
	there, e := a.dailyTables(ctx, tx)
	if e != nil || len(there) == 0 && len(distant) == 0 {
		return e
	}
	adds, locked := []*daily(nil), false
	run := func(text string) error {
		if !locked {
			// Nobody saves while the totals are counted.
			if _, e := tx.ExecContext(ctx, "SELECT FROM "+a.db.schema+"registry WHERE id=1 FOR UPDATE"); e != nil {
				return e
			}
			locked = true
		}
		_, e := tx.ExecContext(ctx, text)
		return e
	}
	for _, d := range a.dailies() {
		if there[d.name] {
			adds = append(adds, d)
			delete(there, d.name)
			continue
		}
		if distant[d.Route] == nil {
			continue
		}
		for _, text := range a.adding(d).build() {
			if e := run(text); e != nil {
				return fmt.Errorf("totals of %s: %w", d.Route, e)
			}
		}
		adds = append(adds, d)
	}
	for name := range there {
		if e := a.dropDaily(name, run); e != nil {
			return e
		}
	}
	a.adds = adds
	return nil
}
func (a *Engine) dailyTables(ctx context.Context, tx *sql.Tx) (map[string]bool, error) {
	rows, e := tx.QueryContext(ctx, `SELECT c.relname FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE '"'||n.nspname||'".'=$1 AND c.relkind='r' AND c.relname ~ '^daily_.*_[0-9a-f]{12}$'`, a.db.schema)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var name string
		if e = rows.Scan(&name); e != nil {
			return nil, e
		}
		out[name] = true
	}
	return out, rows.Err()
}

// trimDaily drops the totals that a new definition does not have, before the
// columns below them change.
func (a *Engine) trimDaily(ctx context.Context, tx *sql.Tx) error {
	there, e := a.dailyTables(ctx, tx)
	if e != nil || len(there) == 0 {
		return e
	}
	for _, d := range a.dailies() {
		delete(there, d.name)
	}
	for name := range there {
		if e = a.dropDaily(name, func(text string) error { _, e := tx.ExecContext(ctx, text); return e }); e != nil {
			return e
		}
	}
	return nil
}
func (a *Engine) dropDaily(name string, run func(string) error) error {
	for _, suffix := range []string{"", "_l0", "_l1", "_l2", "_l3"} {
		if e := run("DROP FUNCTION IF EXISTS " + a.db.schema + q(name+suffix) + "() CASCADE"); e != nil {
			return e
		}
	}
	return run("DROP TABLE " + a.db.schema + q(name))
}

// CheckTotals counts the stored totals again. It names those that differ from
// the records, and makes them anew when asked.
func (a *Engine) CheckTotals(ctx context.Context, repair bool) (checked int, wrong []string, e error) {
	if a.db == nil {
		return 0, nil, fmt.Errorf("stored totals need PostgreSQL")
	}
	// Another version of the configuration waits until this is done.
	a.mu.RLock()
	defer a.mu.RUnlock()
	tx, e := a.db.BeginTx(ctx, nil)
	if e != nil {
		return 0, nil, e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, "SELECT FROM "+a.db.schema+"registry WHERE id=1 FOR UPDATE"); e != nil {
		return 0, nil, e
	}
	there, e := a.dailyTables(ctx, tx)
	if e != nil {
		return 0, nil, e
	}
	for _, d := range a.dailies() {
		if !there[d.name] {
			continue
		}
		checked++
		s := a.adding(d)
		kept := "SELECT " + s.list + " FROM " + a.db.schema + q(d.name) + " WHERE n<>0"
		var n int
		if e = tx.QueryRowContext(ctx, "WITH kept AS ("+kept+"), fresh AS ("+s.all()+") SELECT (SELECT count(*) FROM (TABLE kept EXCEPT TABLE fresh) x)+(SELECT count(*) FROM (TABLE fresh EXCEPT TABLE kept) x)").Scan(&n); e != nil {
			return checked, wrong, e
		}
		if n == 0 {
			continue
		}
		wrong = append(wrong, fmt.Sprintf("%s by %s: %d days differ", d.Route, d.Group, n))
		if repair {
			name := a.db.schema + q(d.name)
			for _, text := range []string{"DELETE FROM " + name, "INSERT INTO " + name + " (" + s.list + ") " + s.all()} {
				if _, e = tx.ExecContext(ctx, text); e != nil {
					return checked, wrong, e
				}
			}
		}
	}
	return checked, wrong, tx.Commit()
}

// dailySQL answers a collection from stored totals, or tells that it cannot.
func (a *Engine) dailySQL(tx *sql.Tx, c Collection, period string, out *collectionResult, groups map[string]map[string]*bucket) (bool, error) {
	r := a.resource(c.Resource)
	// The totals do not know changes that wait to be stored.
	if !c.daily() || a.main().aside != nil || a.ownerSQL(r, "x", func(any) string { return "" }) != "" {
		return false, nil
	}
	var kept []*daily
	for _, group := range c.groups() {
		d := a.stored(c.Resource, c.Scope, group, c.Date, nil, c.sums()...)
		if d == nil {
			return false, nil
		}
		kept = append(kept, d)
	}
	var params []any
	bind := func(v any) string { params = append(params, v); return fmt.Sprintf("$%d::text::date", len(params)) }
	where := " WHERE x.n<>0"
	if period == "unknown" {
		where += " AND x.d IS NULL"
	} else if period != "" {
		from, until, ok := a.span(period)
		if !ok {
			return false, nil
		}
		if from != "" {
			where += " AND x.d>=" + bind(from)
		}
		if until != "" {
			where += " AND x.d<=" + bind(until)
		}
	}
	measures := func(d *daily) string {
		if c.Sum == "" {
			return "coalesce(sum(x.n),0)::bigint,0::bigint,0::numeric::text,'0'"
		}
		i := d.at(c.Sum)
		return fmt.Sprintf("coalesce(sum(x.n),0)::bigint,coalesce(sum(x.c%d),0)::bigint,coalesce(sum(x.s%d),0)::text,'0'", i, i)
	}
	from := " FROM " + a.db.schema + q(kept[0].name) + " x" + where
	if e := tx.QueryRow("SELECT "+measures(kept[0])+from, params...).Scan(&out.Count, &out.Known, &out.rawTotal, &out.rawWeighted); e != nil {
		return false, e
	}
	for i, key := range c.Groups {
		f, join, title := r.field(key), "", "''::text"
		if f.Ref != "" {
			target := a.resource(f.Ref)
			join = " LEFT JOIN " + a.db.schema + q(target.Table) + " y ON y." + q(target.prefix()+"_id") + "=x.k"
			for _, field := range target.Fields {
				if field.Key == "name" && !field.protected() {
					title = "coalesce(max(y." + q(field.Name) + "),'')"
				}
			}
		}
		rows, e := tx.Query("SELECT coalesce(x.k::text,'missing'),"+title+","+measures(kept[i])+" FROM "+a.db.schema+q(kept[i].name)+" x"+join+where+" GROUP BY x.k HAVING sum(x.n)<>0", params...)
		if e != nil {
			return false, e
		}
		for rows.Next() {
			b, k := &bucket{}, ""
			if e = rows.Scan(&k, &b.Label, &b.Count, &b.Known, &b.rawTotal, &b.rawWeighted); e == nil && !isMoney(out.Unit) {
				e = b.parseNumbers()
			}
			if e != nil {
				rows.Close()
				return false, e
			}
			groups[key][k] = b
		}
		rows.Close()
		if e = rows.Err(); e != nil {
			return false, e
		}
	}
	if !isMoney(out.Unit) {
		return true, out.parseNumbers()
	}
	return true, nil
}

// side is one part of the totals of a group.
type side struct {
	count int
	sum   *big.Rat
}

// parts gives for each sum what comes before the first day, a missing day
// included, and what falls in the period.
func (a *Engine) dailyParts(d *daily, group any, from, until string, sums ...string) (before, in []side) {
	args := []any{group}
	early, during := "false", "true"
	if from != "" {
		args = append(args, from)
		early, during = "(d IS NULL OR d<$2::text::date)", "d>=$2::text::date"
	} else {
		early, during = "d IS NULL", "d IS NOT NULL"
	}
	if until != "" {
		args = append(args, until)
		during += fmt.Sprintf(" AND d<=$%d::text::date", len(args))
	}
	var fields []string
	for _, key := range sums {
		i := d.at(key)
		for _, when := range []string{early, during} {
			fields = append(fields, fmt.Sprintf("coalesce(sum(c%d) FILTER (WHERE %s),0)::text,coalesce(sum(s%d) FILTER (WHERE %s),0)::text", i, when, i, when))
		}
	}
	a.main().query("SELECT json_build_array("+strings.Join(fields, ",")+")::text AS body FROM "+a.main().db.schema+q(d.name)+" WHERE k=$1", args, func(raw []byte) error {
		var got []string
		if e := json.Unmarshal(raw, &got); e != nil {
			return e
		}
		for i := 0; i+1 < len(got); i += 2 {
			n, _ := strconv.Atoi(got[i])
			sum, _ := new(big.Rat).SetString(got[i+1])
			if i%4 == 0 {
				before = append(before, side{n, sum})
			} else {
				in = append(in, side{n, sum})
			}
		}
		return nil
	})
	return before, in
}

// dailyCounts adds how many amounts the newest days of one group have.
func (a *Engine) dailyCounts(d *daily, group any, from, until string, newest int, days map[string]int, sums ...string) {
	count, args := "", []any{group}
	for _, key := range sums {
		count += fmt.Sprintf("+c%d", d.at(key))
	}
	where := "k=$1 AND d IS NOT NULL AND 0" + count + ">0"
	for _, x := range []struct{ sign, day string }{{">=", from}, {"<=", until}} {
		if x.day != "" {
			args = append(args, x.day)
			where += fmt.Sprintf(" AND d%s$%d::text::date", x.sign, len(args))
		}
	}
	m := a.main()
	m.query("SELECT json_build_array(d::text,0"+count+")::text AS body FROM "+m.db.schema+q(d.name)+" WHERE "+where+" ORDER BY d DESC LIMIT "+strconv.Itoa(newest), args, func(raw []byte) error {
		var got [2]any
		if e := json.Unmarshal(raw, &got); e != nil {
			return e
		}
		days[fmt.Sprint(got[0])] += num(got[1])
		return nil
	})
}
