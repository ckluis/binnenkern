package binnenkern

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"

	"io"
	"net/http"

	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func reply(w http.ResponseWriter, x any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(x)
}
func result(w http.ResponseWriter, x any, e error) {
	if e == nil {
		reply(w, x)
		return
	}
	code := 422
	switch {
	case e == missing:
		code = 404
	case errors.Is(e, forbidden):
		code = 403
	case errors.Is(e, conflict):
		code = 409
	}
	http.Error(w, e.Error(), code)
}
func parse(r *http.Request) (Row, error) {
	var v Row
	dec := json.NewDecoder(r.Body)
	if dec.Decode(&v) != nil || v == nil || dec.Decode(&struct{}{}) != io.EOF {
		return nil, errors.New("expected one JSON object")
	}
	return v, nil
}

// rightPlace refuses a request for another host, and one that a page of another
// site sends.
func rightPlace(w http.ResponseWriter, r *http.Request) bool {
	if !rightHost(w, r) {
		return false
	}
	if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host && origin != "https://"+r.Host {
		http.Error(w, "Invalid origin", 403)
		return false
	}
	return true
}

func (root *Engine) Handler() http.Handler {
	if root.announced.Load() == nil {
		root.announce()
	}
	files := http.StripPrefix("/static/", http.FileServer(http.Dir(filepath.Join(root.opt.Dir, "public"))))
	serve := func(w http.ResponseWriter, r *http.Request, alone bool) {
		started := time.Now()
		w = &spokenWriter{ResponseWriter: w, texts: root.guest(r), others: root.spokenHere()}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; object-src 'none'; base-uri 'none'; form-action 'self'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		// Support gets nothing else than its own pages from here on.
		if root.supportGate(w, r, files, alone) {
			return
		}
		if root.picksLanguage(w, r) {
			return
		}
		// People outside get nothing else from here on, whatever they ask for.
		if root.portalHTTP(w, r, alone) || root.doorHTTP(w, r, alone) {
			return
		}
		dead := &deadEnd{ResponseWriter: w, solved: root.opt.ReadAPI || !navigates(r)}
		if !dead.solved {
			w = dead
			defer func() {
				if v := recover(); v != nil {
					panic(v)
				}
				dead.finish(root, r)
			}()
		}
		if !rightPlace(w, r) {
			return
		}
		if root.developHTTP(w, r) {
			return
		}
		inside := false
		if !root.opt.ReadAPI {
			var served bool
			r, inside, served = root.routePage(w, r)
			if served {
				return
			}
			if root.liveHTTP(w, r) || root.callHTTP(w, r) || root.recordingHTTP(w, r) {
				return
			}
			output := &mountedWriter{ResponseWriter: w, base: "/" + root.opt.AppPrefix, own: root.opt.Company != "", others: cmp.Or(root.opt.group, root.group), theme: themeOf(r)}
			defer func() {
				// Half a page is not an answer.
				if v := recover(); v != nil {
					panic(v)
				}
				output.flush()
			}()
			w = output
		}
		if root.receiveHTTP(w, r) || root.payHeardHTTP(w, r) || root.feedHTTP(w, r, alone) {
			return
		}
		if root.directoryHTTP(w, r, inside) {
			return
		}
		var served bool
		if r, served = root.enter(w, r); served {
			return
		}
		var authErr error
		if v := visitOf(r); v == nil || v.person == nil {
			r, authErr = root.federate(r)
		}
		if authErr != nil {
			http.Error(w, "Invalid access token", 401)
			return
		}
		if root.opt.ReadAPI {
			root.readRequest(w, r)
			return
		}
		if r, served = root.marketHTTP(w, r); served {
			return
		}
		if root.connectHTTP(w, r) || root.mailSignHTTP(w, r) || root.payingHTTP(w, r) || root.writeHTTP(w, r) || root.fillHTTP(w, r) {
			return
		}
		// Bound request size and receive write payloads before taking a database
		// decision lock, so a slow upload cannot stall other application writers.
		limit := int64(1024 * 1024)
		if strings.HasPrefix(r.URL.Path, "/import/") {
			limit = maxImportBytes
		} else if r.URL.Path == "/api/translations/file" {
			limit = mostTextFile + formRoom
		} else if f := root.announced.Load().Files; f != nil && (r.URL.Path == "/api/attachments" || r.URL.Path == "/api/discussions" && f.Message != "" && holdsForm(r)) {
			limit = f.limit() + formRoom
		} else if r.URL.Path == "/api/print-logo" {
			limit = mostLogo + formRoom
		} else if root.announced.Load().Mail != nil && r.URL.Path == "/api/emails" {
			limit = maxMailBytes + formRoom
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		readOnly := r.Method == "GET" || r.Method == "HEAD" || r.Method == "POST" && (r.URL.Path == "/query" || r.URL.Path == "/query/calculate" || r.URL.Path == "/query/references" || r.URL.Path == "/query/quick" || r.URL.Path == "/query/rules" || r.URL.Path == "/query/field" || r.URL.Path == "/query/choices" || r.URL.Path == "/observe/capture" || strings.HasPrefix(r.URL.Path, "/api/alike/") || isPreview(r.URL.Path) || isImportPreview(r.URL.Path))
		if !readOnly {
			payload, e := io.ReadAll(r.Body)
			if e != nil {
				http.Error(w, "invalid or oversized body", 413)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(payload))
			if r.Method == "POST" && r.URL.Path == "/mcp" && r.Header.Get("Idempotency-Key") == "" {
				readOnly = readRPC(payload)
			}
		}
		meter := &meterWriter{ResponseWriter: w, status: 200, tick: started}
		meter.mark("ingress")
		if g := cmp.Or(root.group, root.opt.group); g != nil && r.Method == "GET" {
			// Whoever changed something finds it in the other company as well.
			g.catchUp()
		}
		var release func()
		var err error
		if readOnly && r.Method == "GET" && root.readsTogether(r.URL.Path) {
			release, err = root.allTogether(alone)
		} else if readOnly {
			release, err = root.acquire(!alone)
		} else {
			var finish func() error
			var shared bool
			finish, shared, err = root.takeTurn(r.Context(), func() bool { return !alone && root.sharesSave(r) })
			release = func() { finish() }
			if shared {
				kept := keepAnswer(meter.ResponseWriter)
				meter.ResponseWriter = kept
				release = func() {
					v := recover()
					e := finish()
					if e == error(overtaken{}) {
						panic(e)
					}
					if v != nil {
						panic(v)
					}
					kept.give(e)
				}
			}
		}
		if err != nil {
			http.Error(w, "Model refresh failed", 503)
			return
		}
		defer release()
		meter.mark("acquire")
		w = meter
		if !readOnly {
			root.activeObservation = meter
			defer func() { root.activeObservation = nil }()
			root.lastMode = ""
			root.lastOperation = ""
		}
		defer root.observe(meter, r, started, !readOnly)
		a := root
		id, reader, ok := a.authenticate(r)
		if v := visitOf(r); !ok && v != nil && v.person != nil {
			http.Error(w, "Your sign-in has no role here any more. Ask an administrator.", 403)
			return
		}
		if !ok {
			w.Header().Set("WWW-Authenticate", `Basic realm="Binnenkern"`)
			http.Error(w, "Sign in required", 401)
			return
		}
		if !root.works(id) && !strings.HasPrefix(r.URL.Path, "/static/") && !strings.HasSuffix(r.URL.Path, ".css") && !strings.HasSuffix(r.URL.Path, ".js") {
			root.noEntry(w, r, id, inside && (r.URL.Path == "/" || r.URL.Path == root.config.Home))
			return
		}
		w.Header().Set("X-Catalog-Version", fmt.Sprint(root.version))
		if !readOnly {
			root.principal = id.Login
			if root.principal == "" {
				root.principal = fmt.Sprintf("%s/%d", id.Role, id.User)
			}
			root.origin = r.Method + " " + r.URL.Path
			root.acting, root.caller = id.User, id
		}
		path := r.URL.Path
		if inside && path == "/" && !reader && r.Method == "GET" {
			path = a.config.Home
			r.URL.Path = path
		}
		if r.Method == "GET" && !reader {
			if target := a.config.Aliases[path]; target != "" {
				path = target
				r.URL.Path = target
			}
		}
		if !reader && r.Method == "GET" {
			if rest, ok := strings.CutPrefix(path, "/"); ok {
				head, tail, found := strings.Cut(rest, "/")
				if found && tail != "" && a.config.Aliases["/"+head+"/:id"] != "" && !strings.Contains(tail, "/") {
					path = strings.Replace(a.config.Aliases["/"+head+"/:id"], ":id", tail, 1)
					r.URL.Path = path
				}
			}
		}
		if strings.HasPrefix(path, "/static/") && (!reader || id.Role != "" && (path == "/static/guide.css" || len(root.config.Policies[id.Role].Pages) > 0)) {
			if strings.HasSuffix(path, ".js") && root.spokenScript(w, r, id, strings.TrimPrefix(path, "/static/")) {
				return
			}
			// Buffered copies also work on hosts that restrict sendfile.
			files.ServeHTTP(struct{ http.ResponseWriter }{w}, r)
			return
		}
		meter.mark("identity")
		if path == "/observe/capture" && (!reader || id.Role != "") {
			root.beginObservation(meter, r, id)
			root.capture(meter, r)
			return
		}
		if root.access(r, id) != nil {
			http.Error(w, "audit unavailable", 503)
			return
		}
		if id.Automation != nil && path != "/mcp" {
			result(w, nil, forbidden)
			return
		}
		if path == "/platform/access" {
			root.supportPage(w, r, id)
			return
		}
		if path == "/api/operator" {
			root.supportHTTP(w, r, id)
			return
		}
		if path == "/api/evaluations" {
			if reader {
				result(w, nil, forbidden)
				return
			}
			root.evaluationHTTP(w, r, id)
			return
		}
		if id.Role == "delivery" {
			if path != "/api/privacy/orders" || r.URL.Query().Get("consumer") != id.Destination {
				result(w, nil, forbidden)
				return
			}
			root.as(id).ordersHTTP(w, r)
			return
		}
		meter.mark("audit")
		if path == "/observe" || strings.HasPrefix(path, "/observe/") || path == "/api/observe" {
			root.observeHTTP(meter, r, id, !reader)
			return
		}
		if path != "/api/revision" && path != "/live.js" && path != "/early.js" && path != "/commands.css" && path != "/drawn.css" && path != "/print.css" && path != "/print.js" && path != "/studio.css" && path != "/access" && path != "/my_access" {
			root.beginObservation(meter, r, id)
		}
		if !readOnly && root.replayCommand(w, r) {
			return
		}
		if id.Role != "" {
			id.Preferences = root.preferences(id, asks(r))
			a = root.as(id)
			speakTo(w, a.words())
			w.Header().Set("Content-Language", a.execution().Language)
			w.Header().Add("Vary", "Accept-Language")
			if a.regionalHTTP(w, r) {
				return
			}
			if a.accessHTTP(w, r, !reader) || a.offlineHTTP(w, r) || a.doorsHTTP(w, r) || a.outsidersHTTP(w, r, !reader) {
				return
			}
		}
		meter.mark("projection")
		if !dead.solved && !strings.HasPrefix(path, "/api/") {
			below := meter.ResponseWriter
			defer func() { a.explainEnd(below, dead, r) }()
		}
		if path == "/api/quality" && r.Method == "GET" && (!reader || a.policy != nil) {
			reply(w, a.qualityReport())
			return
		}
		if path == "/guide.css" && r.Method == "GET" {
			w.Header().Set("Content-Type", "text/css; charset=utf-8")
			w.Write([]byte(guideStyle))
			return
		}
		if path == "/query/references" && r.Method == "POST" && (!reader || a.policy != nil) {
			a.referenceOptions(w, r)
			return
		}
		if path == "/query/quick" && r.Method == "POST" && (!reader || a.policy != nil) {
			a.quickForm(w, r)
			return
		}
		if path == "/query/rules" && r.Method == "POST" && (!reader || a.policy != nil) {
			a.rulesHTTP(w, r)
			return
		}
		if path == "/query/choices" && r.Method == "POST" && (!reader || a.policy != nil) {
			a.choicesHTTP(w, r)
			return
		}
		if path == "/query/field" && r.Method == "POST" && (!reader || a.policy != nil) {
			a.inlineForm(w, r)
			return
		}
		if path == "/query/calculate" && r.Method == "POST" && (!reader || a.policy != nil) {
			a.calculateHTTP(w, r)
			return
		}
		if a.exportHTTP(w, r, !reader) || a.importHTTP(w, r, !reader) || a.printHTTP(w, r, !reader) || a.viewsHTTP(w, r, !reader) || a.ownReportsHTTP(w, r, !reader) || a.ownPagesHTTP(w, r, !reader) || a.inboxHTTP(w, r, !reader) || a.discussionsHTTP(w, r, !reader) || a.writingHTTP(w, r, !reader) || a.canvasHTTP(w, r, !reader) || a.assistantHTTP(w, r, !reader) || a.calendarHTTP(w, r, !reader) || a.dailyRatesHTTP(w, r, !reader) || a.filesHTTP(w, r, !reader) || a.logoHTTP(w, r, !reader) || a.mailHTTP(w, r, !reader) || a.languageHTTP(w, r) || a.textsHTTP(w, r, !reader) || a.schedulesHTTP(w, r, !reader) || a.automationsHTTP(w, r, !reader) || a.saveRulesHTTP(w, r, !reader) || a.supportAccessHTTP(w, r, !reader) || a.weekHTTP(w, r, !reader) || a.rosterHTTP(w, r, !reader) || a.combinationsHTTP(w, r, !reader) || a.companiesHTTP(w, r, !reader) || a.ownHTTP(w, r, !reader) || a.ownListsHTTP(w, r, !reader) || a.addonsHTTP(w, r, !reader) || a.changesHTTP(w, r, !reader) || a.commandsHTTP(w, r, !reader) || a.relationsHTTP(w, r, !reader) || a.timelinesHTTP(w, r, !reader) || a.mergesHTTP(w, r, !reader) || a.alikeHTTP(w, r, !reader) || a.movesHTTP(w, r, !reader) || a.movedOn(w, r) {
			return
		}
		if a.policy != nil && r.Method == "GET" && a.rolePage(w, r) {
			return
		}
		if a.policy != nil && r.Method == "GET" && a.shutPage(path) {
			http.NotFound(w, r)
			return
		}
		if a.policy != nil && r.Method == "GET" && a.workspace(w, r) {
			return
		}
		if root.platformHTTP(w, r, !reader) {
			return
		}
		if a.approvalHTTP(w, r, !reader) {
			return
		}
		if a.privacyHTTP(w, r, !reader) {
			return
		}
		if a.auditHTTP(w, r, !reader) {
			return
		}
		if a.studioHTTP(w, r, !reader) {
			return
		}
		if a.handleOperations(w, r, !reader) {
			return
		}
		if path == "/mcp" {
			if r.Method != "POST" {
				w.Header().Set("Allow", "POST")
				w.WriteHeader(405)
				return
			}
			a.mcp(w, r, !reader)
			return
		}
		if a.policy != nil && path == "/api/revision" && r.Method == "GET" {
			reply(w, a.state.Revision)
			return
		}
		if (!reader || a.policy != nil) && a.feedbackHTTP(w, r) {
			return
		}
		if reader && r.Method != "GET" && !a.roleWritePath(r) {
			result(w, nil, forbidden)
			return
		}
		if r.Method == "GET" {
			switch path {
			case "/":
				http.Redirect(w, r, a.config.Home, 302)
				return
			case "/help":
				a.help(w, r, !reader)
				return
			case "/api/fields":
				reply(w, a.fields(!reader, r.URL.Query().Get("q")))
				return
			case "/api/contract":
				reply(w, a.catalog(!reader))
				return
			case "/openapi.json":
				reply(w, a.openapi(!reader))
				return
			case "/client.ts":
				w.Header().Set("Content-Type", "text/plain")
				fmt.Fprint(w, a.client(!reader))
				return
			case "/print.css":
				w.Header().Set("Content-Type", "text/css; charset=utf-8")
				fmt.Fprint(w, printStyle(r.URL.Query().Get("paper"), r.URL.Query().Has("several"), a.lookOf(r.URL.Query().Get("for"), r.URL.Query().Get("in"))))
				return
			case "/print.js":
				w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
				fmt.Fprint(w, printScript)
				return
			case "/commands.css":
				w.Header().Set("Content-Type", "text/css")
				fmt.Fprint(w, commandsCSS, "\n", chartsCSS, "\n", calendarCSS, "\n", canvasCSS, "\n", mirrorCSS, "\n", cardsCSS)
				return
			case "/drawn.css":
				w.Header().Set("Content-Type", "text/css; charset=utf-8")
				fmt.Fprint(w, drawnCSS)
				return
			case "/early.js":
				w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
				if r.URL.RawQuery != "" {
					w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
				}
				fmt.Fprint(w, earlyJS)
				return
			case "/live.js":
				w.Header().Set("Content-Type", "application/javascript")
				fmt.Fprint(w, sayJS, live, "\n", pushJS, "\n", linesJS, "\n", referencesJS, "\n", inlineJS, "\n", keysJS, "\n", importJS, "\n", talkJS, "\n", mergeJS, "\n", textsJS, "\n", tablesJS, "\n", canvasJS, "\n", callJS, "\n", filesJS, "\n", lettersJS, "\n", plansJS, "\n", calendarJS, "\n", tracesJS, "\n", entryJS, "\n", offlineMathJS, "\n", offlineJS, "\n", countsJS, "\n", layoutsJS, "\n", designsJS, "\n", automationsJS, "\n", ownrulesJS, "\n", listsJS, "\n", cardsJS, "\n", reportsJS, "\n", ownpagesJS, "\n", helperJS, "\n", lookalikesJS, "\n", fillJS)
				return
			}
		}
		if !reader {
			switch r.Method + " " + path {
			case "GET /api/revision":
				if since := parseID(r.URL.Query().Get("since")); a.db != nil && since > 0 && since < a.state.Revision {
					var touched string
					if e := a.db.QueryRowContext(r.Context(), "SELECT coalesce(string_agg(DISTINCT resource,','),'*') FROM "+a.db.schema+"record_changes WHERE revision>$1 AND revision<=$2 HAVING count(distinct revision)=$3", since, a.state.Revision, a.state.Revision-since).Scan(&touched); e == nil {
						w.Header().Set("X-Changed-Resources", touched)
					}
				}
				reply(w, a.state.Revision)
				return
			case "GET /api/snapshot":
				reply(w, a.snapshot())
				return
			case "POST /api/batch":
				input, e := parse(r)
				if e == nil {
					e = a.batch(input)
				}
				result(w, a.snapshot(), e)
				return
			case "GET /activity":
				id, _ := strconv.Atoi(r.URL.Query().Get("id"))
				items, e := a.timeline(r.URL.Query().Get("resource"), id)
				result(w, items, e)
				return

			}
		}
		parts := strings.Split(strings.Trim(path, "/"), "/")
		if len(parts) >= 2 && len(parts) <= 3 && (parts[0] == "api" || parts[0] == "actions") {
			res := a.resource(parts[1])
			if res == nil {
				http.NotFound(w, r)
				return
			}
			if len(parts) == 3 && parts[2] == "each" {
				a.changeHTTP(w, r, res, !reader)
				return
			}
			id := 0
			if len(parts) == 3 {
				var e error
				id, e = strconv.Atoi(parts[2])
				if e != nil || id <= 0 {
					http.NotFound(w, r)
					return
				}
			}
			if parts[0] == "actions" {
				if r.Method != "POST" {
					w.WriteHeader(405)
					return
				}
				a.form(w, r, res, id)
				return
			}
			if r.Method == "GET" {
				a.collectionHTTP(w, r, *res, id, !reader)
				return
			}
			if (r.Method == "POST" && id == 0) || (r.Method == "PATCH" && id > 0) {
				input, e := parse(r)
				if e != nil {
					result(w, nil, e)
					return
				}
				then := r.URL.Query().Get("then")
				v, e := a.write(*res, id, input, then)
				result(w, v, e)
				return
			}
			w.WriteHeader(405)
			return
		}
		if !reader && r.Method == "GET" {
			a.page(w, r, parts)
			return
		}
		http.NotFound(w, r)
	}
	one := http.NewCrossOriginProtection().Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !root.distant() && (root.db == nil || r.Method != "POST" && r.Method != "PATCH") || root.opt.ReadAPI {
			serve(w, r, false)
			return
		}
		root.attempt(w, r, serve)
	}))
	first := one
	if root.group != nil {
		one = root.group.handler(one)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if root.takesAnswers(r) {
			root.samlHTTP(&spokenWriter{ResponseWriter: w, texts: root.guest(r), others: root.spokenHere()}, r)
			return
		}
		if root.takesSupportKey(r) {
			root.supportEnters(w, r)
			return
		}
		if root.supportToken(r) != "" {
			// Support never gets to another company of the same workspace.
			first.ServeHTTP(w, r)
			return
		}
		one.ServeHTTP(w, r)
	})
}

func (a *Engine) help(w http.ResponseWriter, r *http.Request, editor bool) {
	if (editor || a.policy != nil) && r.URL.Query().Get("mode") == "context" {
		reply(w, a.execution())
		return
	}
	if editor && r.URL.Query().Get("mode") == "evaluations" {
		reply(w, evaluationHelp())
		return
	}
	if editor && r.URL.Query().Get("mode") == "observe" {
		reply(w, Row{"views": views, "tools": observationTools, "budgets": a.config.Budgets, "session": "Open /observe/sessions?feedback=ID for the linked request history. Visual frames require an explicit replay grant.", "friction": "Two or more failures of the same operation and outcome in a session. Review evidence before attaching a check."})
		return
	}
	query := a.scrub(strings.TrimSpace(r.URL.Query().Get("q")))
	if (editor || a.policy != nil) && r.URL.Query().Has("resource") {
		c, err := a.capabilities(r.URL.Query().Get("resource"), parseID(r.URL.Query().Get("id")), editor)
		if err != nil {
			result(w, nil, err)
			return
		}
		if strings.Contains(r.Header.Get("Accept"), "application/json") {
			reply(w, c)
			return
		}
		renderGuide(w, "recordHelp", Row{"Name": a.config.Name, "Record": c})
		return
	}
	mode := r.URL.Query().Get("mode")
	enabled := editor || a.policy != nil
	jsonRequest := strings.Contains(r.Header.Get("Accept"), "application/json")
	// An application can show help in its own style, with a page of that name.
	if enabled && !jsonRequest && mode == "" && !r.URL.Query().Has("retry") && a.hasPage("help", "index.html") {
		a.page(w, r, []string{"help"})
		return
	}
	if enabled && r.URL.Query().Has("retry") {
		id := parseID(r.URL.Query().Get("retry"))
		query = a.retryQuestion(id)
		if query == "" {
			result(w, nil, missing)
			return
		}
	}
	if mode == "fields" || !enabled && jsonRequest {
		reply(w, a.fields(editor, query))
		return
	}
	data := Row{"Name": a.config.Name, "Query": query}
	if !enabled || query == "" && !jsonRequest && mode == "" {
		data["Fields"] = a.fields(editor, query)
	}
	if enabled {
		var goal Row
		switch mode {
		case "framework":
			if !editor {
				result(w, nil, forbidden)
				return
			}
			goal = Row{"build": buildHelp}
		case "explore", "explain":
			in := Row{"query": query}
			if query != "" {
				in["resource"] = query
			}
			v, e := a.guidedCall(editor, mode, in)
			result(w, v, e)
			return
		case "guide":
			goal = a.guide(editor)
		default:
			goal = a.ask(editor, r.URL.Query().Get("previous"), query)
		}
		if mode == "goal" || mode == "ask" || mode == "guide" || jsonRequest {
			reply(w, goal)
			return
		}
		data["CanSuggest"] = true
		data["Goal"] = goal
		if fields, ok := goal["fields"].([]Field); ok {
			data["Fields"] = fields
		}
		if query == "" && mode != "framework" {
			data["Home"] = true
		}
		if record, ok := goal["record"].(Row); ok {
			data["Record"] = record
			renderGuide(w, "recordHelp", data)
			return
		}
	}
	renderGuide(w, "help", data)
}
