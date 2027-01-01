package binnenkern

import (
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// rough makes a list for a test: "name", "amount:integer", "due:date", "firm>firms"
// for a link, "state=New,Done" for choices and "note?" for a field that can be empty.
func rough(route, prefix string, fields ...string) Resource {
	r := Resource{Route: route, Alias: prefix, Fields: []Field{{Name: prefix + "_id", Key: "id", Type: "integer"}, {Name: prefix + "_version", Key: "version", Type: "integer"}}}
	for _, text := range fields {
		f := Field{Type: "string"}
		if name, ok := strings.CutSuffix(text, "?"); ok {
			text, f.Optional = name, true
		}
		if name, list, ok := strings.Cut(text, "="); ok {
			text, f.Enum = name, strings.Split(list, ",")
		}
		if name, ref, ok := strings.Cut(text, ">"); ok {
			text, f.Type, f.Ref = name, "integer", ref
		}
		if name, kind, ok := strings.Cut(text, ":"); ok {
			text, f.Type = name, kind
		}
		f.Key, f.Name, f.Label = text, prefix+"_"+text, label(text)
		r.Fields = append(r.Fields, f)
	}
	return r
}

// mailingApp sends emails to the members of a campaign, who are leads or
// contacts.
func mailingApp() *Engine {
	return &Engine{opt: Options{Now: func() time.Time { return time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC) }}, model: []Resource{
		rough("users", "usr", "name"), rough("leads", "lea", "name", "email?", "no:boolean", "age:integer"), rough("contacts", "con", "name", "email?", "no:boolean"), rough("campaigns", "cam", "name", "state=On,Off"),
		rough("members", "mem", "cam_fk>campaigns", "lea_fk>leads?", "con_fk>contacts?", "state=New,Answered,Gone"), rough("emails", "eml", "subject"),
		rough("mailings", "mai", "cam_fk>campaigns", "subject", "body", "usr_fk>users", "state=Draft,Going,Halted", "days:integer", "problem?"), rough("sent", "snt", "mai_fk>mailings", "mem_fk>members", "eml_fk>emails?", "day:date", "problem?"),
	}, config: Config{IdentityResource: "users",
		Views:   map[string]map[string][]Condition{"campaigns": {"on": {{Field: "cam_state", Op: "eq", Values: []string{"On"}}}}, "members": {"waiting": {{Field: "mem_state", Op: "eq", Values: []string{"New"}}}}},
		Actions: map[string]Action{"halt": {Resource: "mailings"}, "reach": {Resource: "members"}, "hear": {Resource: "members"}, "asks": {Resource: "members", Inputs: []string{"mem_state"}}, "halt_asks": {Resource: "mailings", Inputs: []string{"mai_problem"}}},
		Mail: &Mail{Emails: EmailFields{Resource: "emails"}, Records: map[string]MailRecord{"leads": {}, "contacts": {}, "users": {}}, Addresses: map[string]string{"leads": "lea_email"}, People: &MailPeople{Resource: "contacts", Address: "con_email"},
			Mailings: &Mailings{Resource: "mailings", Of: "mai_cam_fk", Subject: "mai_subject", Body: "mai_body", Author: "mai_usr_fk", Status: "mai_state", Live: "Going", Halt: "halt", Days: "mai_days", Problem: "mai_problem", Going: "on", Daily: 100,
				Stops: map[string]string{"leads": "lea_no", "contacts": "con_no"}, Sent: MailingSent{Resource: "sent", Mailing: "snt_mai_fk", Member: "snt_mem_fk", Email: "snt_eml_fk", Day: "snt_day", Problem: "snt_problem"},
				Members: MailingMembers{Resource: "members", Of: "mem_cam_fk", Scope: "waiting", People: []string{"mem_lea_fk", "mem_con_fk"}, Names: map[string]string{"leads": "lea_name"}, Reach: "reach", Hear: "hear", Answered: "waiting"}}}}}
}

// Whatever a mailing needs and cannot have is found before the server starts.
func TestMailingsAreChecked(t *testing.T) {
	if e := mailingApp().checkMailings(); e != nil {
		t.Fatal(e)
	}
	a := mailingApp()
	if a.config.Mail.Mailings = nil; a.checkMailings() != nil {
		t.Fatal("an application needs no mailings")
	}
	field := func(a *Engine, route, name string) *Field { return a.resource(route).field(name) }
	for name, x := range map[string]struct {
		spoil func(a *Engine, c *Mailings)
		want  string
	}{
		"no list":                    {func(_ *Engine, c *Mailings) { c.Resource = "gone" }, "need their lists"},
		"no members":                 {func(_ *Engine, c *Mailings) { c.Members.Resource = "gone" }, "need their lists"},
		"no record of what was sent": {func(_ *Engine, c *Mailings) { c.Sent.Resource = "gone" }, "need their lists"},
		"none a day":                 {func(_ *Engine, c *Mailings) { c.Daily = 0 }, "need their lists"},
		"too many a day":             {func(_ *Engine, c *Mailings) { c.Daily = mostMailed + 1 }, "need their lists"},
		"nobody":                     {func(_ *Engine, c *Mailings) { c.Members.People = nil }, "need their lists"},
		"no way to stop":             {func(_ *Engine, c *Mailings) { c.Stops = nil }, "need their lists"},
		"no campaign":                {func(_ *Engine, c *Mailings) { c.Of = "mai_gone" }, "need the views"},
		"a campaign that is a text":  {func(_ *Engine, c *Mailings) { c.Of = "mai_subject" }, "need the views"},
		"no view of campaigns":       {func(_ *Engine, c *Mailings) { c.Going = "off" }, "need the views"},
		"no view of members":         {func(_ *Engine, c *Mailings) { c.Members.Scope = "off" }, "need the views"},
		"no subject":                 {func(_ *Engine, c *Mailings) { c.Subject = "mai_gone" }, `cannot use "mai_gone"`},
		"a subject that is a number": {func(_ *Engine, c *Mailings) { c.Subject = "mai_days" }, `cannot use "mai_days"`},
		"an author of another list":  {func(_ *Engine, c *Mailings) { c.Author = "mai_cam_fk" }, `cannot use "mai_cam_fk"`},
		"days that are a link":       {func(_ *Engine, c *Mailings) { c.Days = "mai_usr_fk" }, `cannot use "mai_usr_fk"`},
		"a private text":             {func(a *Engine, _ *Mailings) { field(a, "mailings", "mai_body").Private = true }, `cannot use "mai_body"`},
		"a status it has not":        {func(_ *Engine, c *Mailings) { c.Live = "Flying" }, "need a status"},
		"a person it has not":        {func(_ *Engine, c *Mailings) { c.Members.People = []string{"mem_gone"} }, `cannot use "mem_gone"`},
		"a person that is a text":    {func(_ *Engine, c *Mailings) { c.Members.People = []string{"mem_state"} }, `cannot use "mem_state"`},
		"a person without emails":    {func(a *Engine, _ *Mailings) { delete(a.config.Mail.Records, "leads") }, "cannot write to leads"},
		"a person who cannot stop":   {func(_ *Engine, c *Mailings) { delete(c.Stops, "contacts") }, "cannot write to contacts"},
		"a stop of no list":          {func(_ *Engine, c *Mailings) { c.Stops["gone"] = "lea_no" }, `cannot stop with "lea_no"`},
		"a stop it has not":          {func(_ *Engine, c *Mailings) { c.Stops["leads"] = "lea_gone" }, `cannot stop with "lea_gone"`},
		"a stop that is a text":      {func(_ *Engine, c *Mailings) { c.Stops["leads"] = "lea_name" }, `cannot stop with "lea_name"`},
		"a stop without an address":  {func(a *Engine, _ *Mailings) { a.config.Mail.People = nil }, `cannot stop with "con_no"`},
		"no way to halt":             {func(_ *Engine, c *Mailings) { c.Halt = "gone" }, `invalid action "gone"`},
		"a halt of another list":     {func(_ *Engine, c *Mailings) { c.Halt = "reach" }, `invalid action "reach"`},
		"a halt that asks":           {func(_ *Engine, c *Mailings) { c.Halt = "halt_asks" }, `invalid action "halt_asks"`},
		"an email it always has":     {func(a *Engine, _ *Mailings) { field(a, "sent", "snt_eml_fk").Optional = false }, `cannot use "snt_eml_fk"`},
		"a name of no list":          {func(_ *Engine, c *Mailings) { c.Members.Names["gone"] = "lea_name" }, `cannot use the name "lea_name"`},
		"a name it has not":          {func(_ *Engine, c *Mailings) { c.Members.Names["leads"] = "lea_gone" }, `cannot use the name "lea_gone"`},
		"a name that is a number":    {func(_ *Engine, c *Mailings) { c.Members.Names["leads"] = "lea_age" }, `cannot use the name "lea_age"`},
		"an action it has not":       {func(_ *Engine, c *Mailings) { c.Members.Reach = "gone" }, `invalid action "gone"`},
		"an action of another list":  {func(_ *Engine, c *Mailings) { c.Members.Hear = "halt" }, `invalid action "halt"`},
		"an action that asks":        {func(_ *Engine, c *Mailings) { c.Members.Hear = "asks" }, `invalid action "asks"`},
	} {
		a := mailingApp()
		x.spoil(a, a.config.Mail.Mailings)
		if e := a.checkMailings(); e == nil || !strings.Contains(e.Error(), x.want) {
			t.Errorf("%s: %v", name, e)
		}
	}
	a = mailingApp()
	c := a.config.Mail.Mailings
	if c.Daily, c.Members.Reach, c.Members.Hear = mostMailed, "", ""; a.checkMailings() != nil {
		t.Error(a.checkMailings())
	}
	if c.Daily = 1; a.checkMailings() != nil {
		t.Error(a.checkMailings())
	}
}

// Everybody on a list gets a mailing once, at one address, and nobody who asked
// for no emails gets it at all.
func TestWhoGetsAMailing(t *testing.T) {
	a := mailingApp()
	c := a.config.Mail.Mailings
	row := func(id int, pairs ...any) Row {
		x := Row{"id": float64(id), "version": 1.0}
		for i := 0; i < len(pairs); i += 2 {
			x[pairs[i].(string)] = pairs[i+1]
		}
		return x
	}
	a.state = State{Rows: map[string][]Row{
		"users": {row(1, "name", "Ada")}, "campaigns": {row(1, "state", "On"), row(2, "state", "Off")},
		"leads":    {row(1, "name", "Lin", "email", "Lin@firm.example", "no", false), row(2, "name", "Mo", "email", "mo@firm.example", "no", true), row(3, "name", "Nia", "no", false), row(4, "name", "Oz", "email", "two@firm.example, other@firm.example", "no", false), row(5, "name", "Pi", "email", erasedMail, "no", false), row(6, "name", "Quin", "email", "quin@firm.example", "no", false)},
		"contacts": {row(1, "name", "Lin again", "email", "lin@firm.example", "no", false), row(2, "name", "Mo again", "email", "MO@firm.example", "no", false), row(3, "name", "Rae", "email", "rae@firm.example", "no", false)},
		"members": {row(1, "cam_fk", 1.0, "lea_fk", 1.0, "state", "New"), row(2, "cam_fk", 1.0, "lea_fk", 2.0, "state", "New"), row(3, "cam_fk", 1.0, "lea_fk", 3.0, "state", "New"), row(4, "cam_fk", 1.0, "lea_fk", 4.0, "state", "New"), row(5, "cam_fk", 1.0, "lea_fk", 5.0, "state", "New"), row(6, "cam_fk", 1.0, "lea_fk", 6.0, "state", "Answered"),
			row(7, "cam_fk", 1.0, "con_fk", 1.0, "state", "New"), row(8, "cam_fk", 1.0, "con_fk", 2.0, "state", "New"), row(9, "cam_fk", 1.0, "con_fk", 3.0, "state", "New"), row(10, "cam_fk", 1.0, "con_fk", 99.0, "state", "New"), row(11, "cam_fk", 2.0, "con_fk", 3.0, "state", "New")},
		"mailings": {row(1, "cam_fk", 1.0, "state", "Going", "days", 0.0), row(2, "cam_fk", 1.0, "state", "Going", "days", 3.0), row(3, "cam_fk", 2.0, "state", "Going", "days", 0.0), row(4, "cam_fk", 1.0, "state", "Draft", "days", 0.0), row(5, "cam_fk", 1.0, "state", "Going", "days", 2.0)},
		"sent":     {}, "emails": {},
	}}
	who := func(mailing, most int) string {
		t.Helper()
		var out []string
		for _, y := range c.next(a, &a.state, a.state.find("mailings", mailing), most) {
			out = append(out, fmt.Sprint(num(y["id"])))
		}
		return strings.Join(out, " ")
	}
	sent := func(mailing, member int, email any, day string) {
		a.state = a.state.clone()
		a.state.Rows["sent"] = append(a.state.Rows["sent"], row(len(a.state.Rows["sent"])+1, "mai_fk", float64(mailing), "mem_fk", float64(member), "eml_fk", email, "day", day))
		a.state.index = nil
	}
	var on []string
	for _, x := range c.going(a, &a.state) {
		on = append(on, fmt.Sprint(num(x["id"])))
	}
	if strings.Join(on, " ") != "1 2 5" {
		t.Fatal(on)
	}
	if got := who(1, 9); got != "1 9" {
		t.Fatal(got)
	}
	if got := who(1, 1); got != "1" {
		t.Fatal(got)
	}
	// Only the three whose address is no good are without one, whom nobody can find is no person.
	if got := c.without(a, a.state.find("mailings", 1)); got != 3 {
		t.Fatal(got)
	}
	// One that was skipped keeps nobody with that address from it.
	sent(1, 1, nil, "2026-07-10")
	if got := who(1, 9); got != "7 9" {
		t.Fatal(got)
	}
	sent(1, 7, 1.0, "2026-07-12")
	if got := who(1, 9); got != "9" {
		t.Fatal(got)
	}
	// The next one waits for its days after the one before it, and goes only to
	// who had that. One that nobody had comes before nothing.
	if got := who(2, 9); got != "7" {
		t.Fatal(got)
	}
	a.state.Rows["mailings"][1]["days"] = 4.0
	if got := who(2, 9); got != "" {
		t.Fatal(got)
	}
	a.state.Rows["mailings"][1]["days"] = 3.0
	sent(1, 9, 2.0, "2026-07-13")
	if got := who(2, 9); got != "7" {
		t.Fatal(got)
	}
	if got := who(5, 9); got != "7 9" {
		t.Fatal(got)
	}
	sent(2, 9, nil, "2026-07-13")
	if got := who(5, 9); got != "7 9" {
		t.Fatal("a skipped one counts as written:", got)
	}
	sent(2, 7, 3.0, "2026-07-14")
	if got := who(5, 9); got != "" {
		t.Fatal(got)
	}
	if got := c.written(a, &a.state, 1.0); got != 2 {
		t.Fatal(got)
	}

	// Starting again tries those that were skipped, and only then.
	r := *a.resource("mailings")
	rows := func() int { return len(a.state.Rows["sent"]) }
	going, halted := row(1, "state", "Going"), row(1, "state", "Halted")
	a.mailingsHeld = map[int]heldMailing{1: {at: a.now()}}
	a.restarts(&a.state, r, going, going)
	a.restarts(&a.state, r, nil, going)
	a.restarts(&a.state, r, going, halted)
	a.restarts(&a.state, *a.resource("sent"), halted, going)
	if _, held := a.heldMail(1); rows() != 5 || !held {
		t.Fatal(a.state.Rows["sent"], held)
	}
	a.restarts(&a.state, r, halted, going)
	if _, held := a.heldMail(1); rows() != 4 || held || a.state.find("sent", 1) != nil || a.state.find("sent", 4) == nil {
		t.Fatal(a.state.Rows["sent"], held)
	}
	a.mailingsHeld[2] = heldMailing{at: a.now().Add(-mailingRest)}
	if _, held := a.heldMail(2); held {
		t.Fatal("it rests too long")
	}
}

// formsApp lets people make a form for visitors, which opens a request.
func formsApp() (*Engine, *PortalOwnForms) {
	a := &Engine{model: []Resource{
		rough("campaigns", "cam", "name", "state=On,Off"), rough("forms", "frm", "title", "button", "state=Draft,Open", "text?", "done?", "cam_fk>campaigns?"), rough("requests", "req", "subject", "who?", "email?", "phone?", "notes", "cam_fk>campaigns?", "frm_fk>forms?", "kind=Web,Phone", "count:integer"),
		rough("questions", "qst", "frm_fk>forms", "position:integer", "label", "kind=Line,Lines,Email,Phone,Day,Pick", "into=Who,Email,Phone,Notes", "choices?", "optional:boolean"),
	}, config: Config{Lines: map[string]Lines{"questions": {Parent: "forms", Link: "qst_frm_fk", Position: "qst_position"}},
		Views: map[string]map[string][]Condition{"campaigns": {"on": {{Field: "cam_state", Op: "eq", Values: []string{"On"}}}}}}}
	a.resource("requests").field("req_notes").Limit = 200
	a.resource("requests").field("req_who").Limit = 50
	c := &PortalOwnForms{Resource: "forms", Title: "frm_title", Button: "frm_button", Status: "frm_state", Open: "Open", Text: "frm_text", Done: "frm_done", Opens: "requests", Values: Row{"req_kind": "Web"}, Copy: map[string]string{"req_cam_fk": "frm_cam_fk"}, Link: "req_frm_fk", Rest: "req_notes", Titled: []string{"req_subject"},
		Questions: OwnQuestions{Resource: "questions", Label: "qst_label", Kind: "qst_kind", Into: "qst_into", Choices: "qst_choices", Optional: "qst_optional", Kinds: map[string]string{"Line": "text", "Lines": "long", "Email": "email", "Phone": "phone", "Day": "date", "Pick": "choice"},
			Fields: map[string]string{"Who": "req_who", "Email": "req_email", "Phone": "req_phone"}, Homes: map[string]string{"Email": "Email", "Phone": "Phone"}, Emails: []string{"Email"}}}
	a.config.Portal = &Portal{Own: c}
	return a, c
}

func TestOwnFormsAreChecked(t *testing.T) {
	if a, c := formsApp(); a.checkOwnForms(c) != nil {
		t.Fatal(a.checkOwnForms(c))
	}
	for name, x := range map[string]struct {
		spoil func(a *Engine, c *PortalOwnForms)
		want  string
	}{
		"no list":                      {func(_ *Engine, c *PortalOwnForms) { c.Resource = "gone" }, "need a list"},
		"nothing to open":              {func(_ *Engine, c *PortalOwnForms) { c.Opens = "gone" }, "need a list"},
		"no questions":                 {func(_ *Engine, c *PortalOwnForms) { c.Questions.Resource = "gone" }, "need a list"},
		"questions that are no lines":  {func(a *Engine, _ *PortalOwnForms) { a.config.Lines = nil }, "need a list"},
		"something of the application": {func(a *Engine, _ *PortalOwnForms) { a.config.SavedViews = &SavedViews{Resource: "requests"} }, "need a list"},
		"no title":                     {func(_ *Engine, c *PortalOwnForms) { c.Title = "" }, `cannot use ""`},
		"a text it has not":            {func(_ *Engine, c *PortalOwnForms) { c.Text = "frm_gone" }, `cannot use "frm_gone"`},
		"a title that is a link":       {func(_ *Engine, c *PortalOwnForms) { c.Title = "frm_cam_fk" }, `cannot use "frm_cam_fk"`},
		"a private text":               {func(a *Engine, _ *PortalOwnForms) { a.resource("forms").field("frm_done").Private = true }, `cannot use "frm_done"`},
		"no such status":               {func(_ *Engine, c *PortalOwnForms) { c.Open = "Ajar" }, "needs a status"},
		"a link to something else":     {func(_ *Engine, c *PortalOwnForms) { c.Link = "req_cam_fk" }, "is no link to the form"},
		"a copy of nothing":            {func(_ *Engine, c *PortalOwnForms) { c.Copy = map[string]string{"req_cam_fk": "frm_gone"} }, "cannot copy"},
		"a copy to nothing":            {func(_ *Engine, c *PortalOwnForms) { c.Copy = map[string]string{"req_gone": "frm_cam_fk"} }, "cannot copy"},
		"a copy of another kind":       {func(_ *Engine, c *PortalOwnForms) { c.Copy = map[string]string{"req_subject": "frm_cam_fk"} }, "cannot copy"},
		"a copy to another list":       {func(_ *Engine, c *PortalOwnForms) { c.Copy = map[string]string{"req_frm_fk": "frm_cam_fk"} }, "cannot copy"},
		"a value for nothing":          {func(_ *Engine, c *PortalOwnForms) { c.Values["req_gone"] = "x" }, `cannot fill in "req_gone"`},
		"a kind that asks nothing":     {func(_ *Engine, c *PortalOwnForms) { delete(c.Questions.Kinds, "Day") }, "asks for nothing"},
		"an answer for nothing":        {func(_ *Engine, c *PortalOwnForms) { c.Questions.Fields["Who"] = "req_gone" }, `cannot fill in "req_gone"`},
		"an answer that is a number":   {func(_ *Engine, c *PortalOwnForms) { c.Questions.Fields["Who"] = "req_count" }, `cannot fill in "req_count"`},
		"an answer to a private field": {func(a *Engine, _ *PortalOwnForms) { a.resource("requests").field("req_who").Private = true }, `cannot fill in "req_who"`},
		"an answer nobody can choose":  {func(_ *Engine, c *PortalOwnForms) { c.Questions.Fields["Shoe"] = "req_who" }, `cannot fill in "req_who"`},
		"a title it has not":           {func(_ *Engine, c *PortalOwnForms) { c.Titled = []string{"req_gone"} }, `cannot be "req_gone"`},
		"a title that is a number":     {func(_ *Engine, c *PortalOwnForms) { c.Titled = []string{"req_count"} }, `cannot be "req_count"`},
		"a home for no kind":           {func(_ *Engine, c *PortalOwnForms) { c.Questions.Homes["Shoe"] = "Email" }, "cannot go to"},
		"a home that is none":          {func(_ *Engine, c *PortalOwnForms) { c.Questions.Homes["Email"] = "Notes" }, "cannot go to"},
	} {
		a, c := formsApp()
		x.spoil(a, c)
		if e := a.checkOwnForms(c); e == nil || !strings.Contains(e.Error(), x.want) {
			t.Errorf("%s: %v", name, e)
		}
	}
	// What is not there has not to be right.
	a, c := formsApp()
	if c.Text, c.Done, c.Link, c.Titled, c.Copy = "", "", "", nil, nil; a.checkOwnForms(c) != nil {
		t.Fatal(a.checkOwnForms(c))
	}
}

func TestOwnFormsAreBuilt(t *testing.T) {
	a, c := formsApp()
	type question struct {
		label, kind, into, choices string
		optional                   bool
	}
	ask := func(list ...question) (PortalForm, error) {
		rows := []Row{}
		for i, q := range list {
			x := Row{"id": float64(i + 1), "frm_fk": 1.0, "position": float64(len(list) - i), "label": q.label, "kind": q.kind, "into": q.into, "choices": q.choices, "optional": q.optional}
			rows = append(rows, x)
		}
		a.state = State{Rows: map[string][]Row{"campaigns": {{"id": 1.0, "state": "On"}, {"id": 2.0, "state": "Off"}}, "forms": {{"id": 1.0, "title": " Ask us ", "state": "Open", "cam_fk": 1.0}, {"id": 2.0, "title": "Later", "state": "Draft"}}, "questions": rows}}
		return a.builtForm(c, a.state.find("forms", 1))
	}
	f, e := ask(question{"Your name", "Line", "Who", "", false}, question{"Which", "Pick", "Notes", "Red, Blue ;Red\n Light  green,", true}, question{"When", "Day", "Notes", "", false}, question{"Mail", "Email", "Notes", "", false}, question{"More", "Lines", "Notes", "", true}, question{"Other", "Pick", "Notes", " , ", true})
	if e != nil || f.Title != "Ask us" || f.Button != "Send" || f.Text != "" || f.Opens != "requests" {
		t.Fatal(f, e)
	}
	got := ""
	for _, in := range f.Inputs {
		got += fmt.Sprintf("%s %s %s %v %d %s; ", in.Name, in.Label, in.Kind, in.Optional, in.Limit, strings.Join(in.Choices, "/"))
	}
	// The notes have 200 letters. The questions take 8, 7, 7 and 8 of them with
	// their labels, and the answers that are known 11 and 10. Two share the rest.
	if want := "q6 Other  true 74 ; q5 More long true 74 ; q4 Mail email false 200 ; q3 When date false 0 ; q2 Which choice true 11 Red/Blue/Light green; q1 Your name  false 48 ; "; got != want {
		t.Fatalf("\n%s\nnot\n%s", got, want)
	}
	// Two answers for one address, no question, too many, or no room at all.
	if _, e = ask(question{"A", "Email", "Email", "", false}, question{"B", "Line", "Email", "", false}); e == nil || !strings.Contains(e.Error(), "only one question") {
		t.Fatal(e)
	}
	if _, e = ask(); e == nil || !strings.Contains(e.Error(), "no questions") {
		t.Fatal(e)
	}
	a.resource("requests").field("req_notes").Limit = 5000
	many := make([]question, mostQuestions)
	for i := range many {
		many[i] = question{"Q", "Line", "Notes", "", false}
	}
	if f, e = ask(many...); e != nil || len(f.Inputs) != mostQuestions {
		t.Fatal(e)
	}
	if _, e = ask(append(many, many[0])...); e == nil || !strings.Contains(e.Error(), "up to 40") {
		t.Fatal(e)
	}
	a.resource("requests").field("req_notes").Limit = 46
	if _, e = ask(many[:1]...); e != nil {
		t.Fatal(e)
	}
	a.resource("requests").field("req_notes").Limit = 48
	if _, e = ask(many[:2]...); e != nil {
		t.Fatal(e)
	}
	a.resource("requests").field("req_notes").Limit = 47
	if _, e = ask(many[:2]...); e == nil || !strings.Contains(e.Error(), "too much goes to Notes") {
		t.Fatal(e)
	}
	a.resource("requests").field("req_who").Limit = 9
	if _, e = ask(question{"A", "Pick", "Who", "123456789,1", false}); e != nil {
		t.Fatal(e)
	}
	if _, e = ask(question{"A", "Pick", "Who", "1234567890,1", false}); e == nil {
		t.Fatal("the longest answer does not fit")
	}
	a.resource("requests").field("req_notes").Limit = 9
	if _, e = ask(question{"Size", "Pick", "Notes", "Big,M", false}); e != nil {
		t.Fatal(e)
	}
	if _, e = ask(question{"Size", "Pick", "Notes", "Huge,M", false}); e == nil {
		t.Fatal("an answer with its question does not fit")
	}
	if _, e = ask(question{"Size", "Line", "Phone", "", false}); e != nil {
		t.Fatal(e)
	}

	for name, want := range map[string]bool{"own-1": true, "own-2": false, "own-9": false, "own-01": false, "own-": false, "1": false, "contact": false} {
		if _, _, ok := a.ownForm(name); ok != want {
			t.Errorf("%s: %v", name, ok)
		}
	}
	a.config.Portal.Own = nil
	if _, _, ok := a.ownForm("own-1"); ok {
		t.Error("nobody makes forms here")
	}
	a.config.Portal = nil
	if _, _, ok := a.ownForm("own-1"); ok {
		t.Error("there is no portal")
	}
}

func TestAnswersOfOwnForms(t *testing.T) {
	a, c := formsApp()
	a.state = State{Rows: map[string][]Row{"campaigns": {{"id": 1.0, "state": "On"}, {"id": 2.0, "state": "Off"}}, "questions": {{"id": 1.0, "into": "Who", "kind": "Line"}, {"id": 2.0, "into": "Notes", "kind": "Line"}, {"id": 3.0, "into": "Who", "kind": "Line"}, {"id": 4.0, "into": "Notes", "kind": "Phone"}, {"id": 5.0, "into": "Notes", "kind": "Line"}}}}
	inputs := []PortalInput{{Name: "q1", Label: "First"}, {Name: "q2", Label: "Size"}, {Name: "q3", Label: "Last"}, {Name: "q4", Label: "Phone"}, {Name: "q5", Label: "Colour"}}
	form := Row{"id": 1.0, "title": "Ask us", "cam_fk": 1.0}
	x := a.ownFormValues(form, inputs, Row{"q1": "Lin", "q2": "Big", "q3": "Moss", "q4": "555", "q5": ""})
	if got, want := string(encode(x)), string(encode(Row{"req_kind": "Web", "req_cam_fk": 1.0, "req_frm_fk": 1.0, "req_who": "Lin, Moss", "req_phone": "555", "req_notes": "Size: Big", "req_subject": "Ask us"})); got != want {
		t.Fatalf("%s\nnot\n%s", got, want)
	}
	x = a.ownFormValues(form, inputs, Row{"q2": "Big", "q5": "Red"})
	if x["req_notes"] != "Size: Big\nColour: Red" || x["req_who"] != nil {
		t.Fatal(x)
	}
	// What a form was made for may be over. The answers still arrive.
	a.resource("requests").field("req_cam_fk").Fits = "on"
	if x = a.ownFormValues(form, inputs, Row{}); x["req_cam_fk"] != 1.0 || x["req_notes"] != nil {
		t.Fatal(x)
	}
	form["cam_fk"] = 2.0
	if x = a.ownFormValues(form, inputs, Row{}); x["req_cam_fk"] != nil || x["req_frm_fk"] != 1.0 {
		t.Fatal(x)
	}
	c.Link, c.Questions.Fields["Notes"] = "", "req_subject"
	if x = a.ownFormValues(form, inputs, Row{"q2": strings.Repeat("é", 600)}); x["req_frm_fk"] != nil || utf8.RuneCountInString(x["req_subject"].(string)) != 500 {
		t.Fatal(x)
	}
}

func TestChoicesInAText(t *testing.T) {
	many := ""
	for i := range mostFormChoice + 5 {
		many += fmt.Sprintf("c%d,", i)
	}
	if got := splitChoices(many); len(got) != mostFormChoice || got[39] != "c39" {
		t.Fatal(got)
	}
	if got := splitChoices("a;b , a\n\n c  d ;;"); strings.Join(got, "|") != "a|b|c d" {
		t.Fatal(got)
	}
}
