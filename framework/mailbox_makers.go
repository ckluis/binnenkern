package binnenkern

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// mailMaker is a provider of mailboxes where people sign in instead of giving
// a password. Each right it asks for is the smallest one that does the work:
// one to read, and only when somebody wants it one more to send. With only the
// first, this application asks for nothing else.
type mailMaker struct {
	id, name string
	// Where people sign in, where a code becomes a pass, where a sign-in is
	// taken back, and where the emails are.
	asks, tokens, revoke, api string
	// console is where a company registers its application, and leave where
	// somebody sees and removes what they gave access to.
	console, leave string
	read, sends    []string
	more           url.Values
	address        func(ctx context.Context, p *mailMaker, a *Engine, pass string) ([]string, error)
	lists          func(ctx context.Context, p *mailMaker, a *Engine, pass string, sent bool, since time.Time) ([]mailItem, error)
	reads          func(ctx context.Context, p *mailMaker, a *Engine, pass string, y mailItem) (*mailWhole, error)
	leaves         func(ctx context.Context, p *mailMaker, a *Engine, pass string, raw []byte) error
}

// mailItem is an email in a list, the oldest first.
type mailItem struct {
	id   string
	at   time.Time
	read bool
}
type mailWhole struct {
	raw  []byte
	read bool
	at   time.Time
	in   []string // the folders, when the provider tells them along
}

var mailMakers = []*mailMaker{
	{
		id: "google", name: "Google",
		asks: "https://accounts.google.com/o/oauth2/v2/auth", tokens: "https://oauth2.googleapis.com/token", revoke: "https://oauth2.googleapis.com/revoke", api: "https://gmail.googleapis.com",
		console: "https://console.cloud.google.com/auth/clients", leave: "https://myaccount.google.com/connections",
		read: []string{"https://www.googleapis.com/auth/gmail.readonly"}, sends: []string{"https://www.googleapis.com/auth/gmail.send"},
		// Without asking again, a second sign-in gives nothing that lasts.
		more:    url.Values{"access_type": {"offline"}, "prompt": {"consent select_account"}},
		address: googleAddress, lists: googleLists, reads: googleReads, leaves: googleLeaves,
	},
	{
		id: "microsoft", name: "Microsoft",
		asks: "https://login.microsoftonline.com/{tenant}/oauth2/v2.0/authorize", tokens: "https://login.microsoftonline.com/{tenant}/oauth2/v2.0/token", api: "https://graph.microsoft.com",
		console: "https://entra.microsoft.com", leave: "https://account.live.com/consent/Manage",
		read: []string{"offline_access", "https://graph.microsoft.com/User.Read", "https://graph.microsoft.com/Mail.Read"}, sends: []string{"https://graph.microsoft.com/Mail.Send"},
		more:    url.Values{"prompt": {"select_account"}, "response_mode": {"query"}},
		address: microsoftAddress, lists: microsoftLists, reads: microsoftReads, leaves: microsoftLeaves,
	},
}

func mailMakerOf(id string) *mailMaker {
	if i := slices.IndexFunc(mailMakers, func(p *mailMaker) bool { return p.id == id }); i >= 0 {
		return mailMakers[i]
	}
	return nil
}

func (p *mailMaker) scopes(send bool) []string {
	if send {
		return slices.Concat(p.read, p.sends)
	}
	return p.read
}

// at is an address of the provider. A stand-in has them all at one place.
func (p *mailMaker) at(a *Engine, which, tenant string) string {
	base := strings.TrimSuffix(a.main().opt.MailAddresses[p.id], "/")
	switch which {
	case "asks", "tokens", "revoke":
		if base != "" {
			return base + "/" + which
		}
		text := map[string]string{"asks": p.asks, "tokens": p.tokens, "revoke": p.revoke}[which]
		return strings.ReplaceAll(text, "{tenant}", cmp.Or(tenant, "common"))
	}
	return cmp.Or(base, p.api)
}

func (p *mailMaker) list(ctx context.Context, a *Engine, pass string, sent bool, since time.Time) ([]mailItem, error) {
	return p.lists(ctx, p, a, pass, sent, since)
}
func (p *mailMaker) whole(ctx context.Context, a *Engine, pass string, y mailItem) (*mailWhole, error) {
	ctx, cancel := context.WithTimeout(ctx, mostPerEmail)
	defer cancel()
	return p.reads(ctx, p, a, pass, y)
}

// moved tells whether an email that was seen before has left its folder.
func (p *mailMaker) moved(ctx context.Context, a *Engine, pass string, sent bool, y mailItem, got *mailWhole) (bool, error) {
	if p.id == "google" {
		return !slices.Contains(got.in, map[bool]string{false: "INBOX", true: "SENT"}[sent]), nil
	}
	var x struct {
		In string `json:"parentFolderId"`
	}
	var folder struct {
		ID string `json:"id"`
	}
	raw, e := askMail(ctx, p, "GET", p.at(a, "", "")+"/v1.0/me/messages/"+url.PathEscape(y.id)+"?$select=parentFolderId", pass, "", nil, mostMailWords, "Prefer", sameName)
	if e = readMail(raw, e, p, &x); e != nil {
		return false, e
	}
	raw, e = askMail(ctx, p, "GET", p.at(a, "", "")+"/v1.0/me/mailFolders/"+map[bool]string{false: "inbox", true: "sentitems"}[sent]+"?$select=id", pass, "", nil, mostMailWords, "Prefer", sameName)
	if no := (&mailRefusal{}); errors.As(e, &no) && no.code == 404 {
		return false, fmt.Errorf("%s does not answer in a way that can be read.", p.name) // It is not about the email.
	}
	if e = readMail(raw, e, p, &folder); e != nil {
		return false, e
	}
	return x.In != "" && folder.ID != "" && x.In != folder.ID, nil
}
func (p *mailMaker) send(ctx context.Context, a *Engine, pass string, raw []byte) error {
	return p.leaves(ctx, p, a, pass, raw)
}

// mailRefusal is what a provider says no to. Its own words stay out of it,
// because they can hold an address or a part of an email.
type mailRefusal struct {
	code int
	word string // one of its fixed words
	wait bool   // it asks for patience
	// after is how long, when it says so.
	after time.Duration
}

func (e *mailRefusal) Error() string { return fmt.Sprintf("the provider answered %d", e.code) }

// whole tells whether it counts for the mailbox and not for one email.
func (e *mailRefusal) whole() bool {
	return e.code == 401 || e.word == "off" || e.code == 429 || e.wait
}

func (e *mailRefusal) text(p *mailMaker) string {
	switch {
	case e.wait || e.code == 429:
		return fmt.Errorf("%s asks to wait. The next round goes on.", p.name).Error()
	case e.word == "off":
		return fmt.Errorf("%s says that its mail service is not turned on for this application. Whoever registered it can do that.", p.name).Error()
	case e.code == 403:
		return fmt.Errorf("%s does not give access to this mailbox. Sign in again, and allow everything that is asked.", p.name).Error()
	}
	return fmt.Errorf("%s answered %d. The next round tries again.", p.name, e.code).Error()
}

// sending says it about an email that was to leave.
func (e *mailRefusal) sending(p *mailMaker) string {
	switch {
	case e.wait || e.code == 429:
		return fmt.Errorf("%s asks to wait. The next try follows.", p.name).Error()
	case e.word == "off" || e.code == 403:
		return e.text(p)
	case e.code/100 == 4:
		return fmt.Errorf("%s refused the email (%d), so it did not leave.", p.name, e.code).Error()
	}
	return fmt.Errorf("%s answered %d. The email may have left, so ask before you send it again.", p.name, e.code).Error()
}

var errTooLarge = errors.New("too large")

const (
	mostMailPages = 60 // pages of a list
	mostMailWords = 4 << 20
	mostGraphMail = 2900 << 10 // of an email that leaves through Microsoft
)

var mailClient = &http.Client{
	// A redirect would take the pass along.
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	Transport:     &http.Transport{TLSHandshakeTimeout: 10 * time.Second, IdleConnTimeout: 30 * time.Second, MaxIdleConnsPerHost: 4, ResponseHeaderTimeout: time.Minute, MaxResponseHeaderBytes: 64 << 10, ForceAttemptHTTP2: true},
}

// askMail makes one call to a provider. Whatever goes wrong, the words of it
// hold no address, no pass and no part of an email.
func askMail(ctx context.Context, p *mailMaker, method, address, pass, kind string, body []byte, limit int, headers ...string) ([]byte, error) {
	var arrived atomic.Bool
	if method != "GET" {
		ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { arrived.Store(true) }})
	}
	r, e := http.NewRequestWithContext(ctx, method, address, bytes.NewReader(body))
	if e != nil {
		return nil, fmt.Errorf("%s cannot be reached.", p.name)
	}
	r.Header.Set("User-Agent", "Binnenkern")
	r.Header.Set("Accept", "application/json")
	if pass != "" {
		r.Header.Set("Authorization", "Bearer "+pass)
	}
	if kind != "" {
		r.Header.Set("Content-Type", kind)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	began := time.Now()
	w, e := mailClient.Do(r)
	noteAnswer(ctx, "mail "+p.name, began, e)
	if e != nil {
		if arrived.Load() {
			return nil, &mailFault{fmt.Errorf("%s did not confirm the email. It may have arrived, so ask before you send it again.", p.name).Error(), false}
		}
		return nil, fmt.Errorf("%s cannot be reached.", p.name)
	}
	defer w.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(w.Body, int64(limit)+1))
	if w.StatusCode/100 != 2 {
		no := refusedMail(w.StatusCode, raw)
		if n, e := strconv.Atoi(w.Header.Get("Retry-After")); e == nil && n > 0 && method == "GET" {
			no.after, no.wait = time.Duration(min(n, 3600))*time.Second, true
		}
		return nil, no
	}
	if e != nil && method != "GET" {
		return nil, nil // It said yes, and only its words were lost.
	}
	if e != nil {
		return nil, fmt.Errorf("The connection to %s broke off.", p.name)
	}
	if len(raw) > limit {
		return nil, errTooLarge
	}
	return raw, nil
}

func refusedMail(code int, raw []byte) *mailRefusal {
	var said struct {
		Error struct {
			Code   any    `json:"code"`
			Status string `json:"status"`
			Errors []struct {
				Reason string `json:"reason"`
			} `json:"errors"`
			Details []struct {
				Reason string `json:"reason"`
			} `json:"details"`
		} `json:"error"`
	}
	json.Unmarshal(raw, &said)
	out := &mailRefusal{code: code}
	words := []string{said.Error.Status}
	for _, x := range said.Error.Errors {
		words = append(words, x.Reason)
	}
	for _, x := range said.Error.Details {
		words = append(words, x.Reason)
	}
	for _, x := range words {
		switch x {
		case "accessNotConfigured", "SERVICE_DISABLED":
			out.word = "off"
		case "rateLimitExceeded", "userRateLimitExceeded", "dailyLimitExceeded", "RATE_LIMIT_EXCEEDED", "RESOURCE_EXHAUSTED":
			out.wait = true
		}
	}
	return out
}

func readMail(raw []byte, e error, p *mailMaker, out any) error {
	if e != nil {
		return e
	}
	if json.Unmarshal(raw, out) != nil {
		return fmt.Errorf("%s does not answer in a way that can be read.", p.name)
	}
	return nil
}

// mailTokens is what a provider gives for a code or for an older sign-in.
type mailTokens struct {
	Access  string      `json:"access_token"`
	Refresh string      `json:"refresh_token"`
	Lasts   json.Number `json:"expires_in"`
	Scope   string      `json:"scope"`
}

// lasts leaves a minute, so that no pass ends on its way.
func (t *mailTokens) lasts() time.Duration {
	n, _ := t.Lasts.Int64()
	return time.Duration(min(max(n, 120), 24*3600)-60) * time.Second
}

// askToken trades a code or an older sign-in for a pass.
func (a *Engine) askToken(ctx context.Context, p *mailMaker, app *mailApp, secret string, form url.Values) (*mailTokens, error) {
	form.Set("client_id", app.Client)
	form.Set("client_secret", secret)
	if ctx.Err() != nil {
		return nil, fmt.Errorf("%s cannot be reached.", p.name)
	}
	// The answer can replace the old sign-in, and nobody can ask for it again.
	// So it gets a moment more when the time of whoever asks is up.
	outer := ctx
	ctx, cancel := context.WithTimeout(context.WithoutCancel(outer), 20*time.Second)
	defer cancel()
	defer context.AfterFunc(outer, func() { time.AfterFunc(8*time.Second, cancel) })()
	r, e := http.NewRequestWithContext(ctx, "POST", p.at(a, "tokens", app.Tenant), strings.NewReader(form.Encode()))
	if e != nil {
		return nil, fmt.Errorf("%s cannot be reached.", p.name)
	}
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Accept", "application/json")
	r.Header.Set("User-Agent", "Binnenkern")
	began := time.Now()
	w, e := mailClient.Do(r)
	noteAnswer(outer, "mail "+p.name, began, e)
	if e != nil {
		return nil, fmt.Errorf("%s cannot be reached.", p.name)
	}
	defer w.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(w.Body, 256<<10))
	if e != nil {
		return nil, fmt.Errorf("The connection to %s broke off.", p.name)
	}
	if w.StatusCode != http.StatusOK {
		var said struct {
			Error string `json:"error"`
		}
		json.Unmarshal(raw, &said)
		switch said.Error {
		case "invalid_grant", "interaction_required", "consent_required", "login_required":
			return nil, errSignedOut
		case "invalid_client", "unauthorized_client", "deleted_client", "redirect_uri_mismatch":
			return nil, fmt.Errorf("%s does not accept the codes of this application. An administrator can give them again.", p.name)
		}
		return nil, &mailRefusal{code: w.StatusCode, wait: w.StatusCode == 429}
	}
	out := &mailTokens{}
	if json.Unmarshal(raw, out) != nil || out.Access == "" || strings.ContainsAny(out.Access, "\r\n") {
		return nil, fmt.Errorf("%s does not answer in a way that can be read.", p.name)
	}
	return out, nil
}

// allowed tells whether somebody gave every right that was asked. On the page
// of a provider they can leave one out.
func (t *mailTokens) allowed(p *mailMaker, send bool) bool { return t.has(p, p.scopes(send)) }
func (t *mailTokens) has(p *mailMaker, wants []string) bool {
	have := strings.Fields(strings.ToLower(t.Scope))
	return !slices.ContainsFunc(wants, func(want string) bool {
		want = strings.ToLower(want)
		short := want[strings.LastIndex(want, "/")+1:]
		return want != "offline_access" && !slices.Contains(have, want) && !(p.id == "microsoft" && slices.Contains(have, short))
	})
}

// withdraw ends a sign-in at the provider, when it has a way for that.
func (a *Engine) withdraw(ctx context.Context, p *mailMaker, token string) bool {
	if p.revoke == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	_, e := askMail(ctx, p, "POST", p.at(a, "revoke", ""), "", "application/x-www-form-urlencoded", []byte(url.Values{"token": {token}}.Encode()), 64<<10)
	no := &mailRefusal{}
	// It answers 400 when the sign-in was over already.
	return e == nil || errors.As(e, &no) && no.code == 400
}

func googleAddress(ctx context.Context, p *mailMaker, a *Engine, pass string) ([]string, error) {
	var x struct {
		Address string `json:"emailAddress"`
	}
	raw, e := askMail(ctx, p, "GET", p.at(a, "", "")+"/gmail/v1/users/me/profile", pass, "", nil, mostMailWords)
	if e = readMail(raw, e, p, &x); e != nil {
		return nil, e
	}
	return []string{x.Address}, nil
}

// googleLists gives the emails since a moment. The provider tells the time of
// one only together with the email, but it lists the newest first.
func googleLists(ctx context.Context, p *mailMaker, a *Engine, pass string, sent bool, since time.Time) ([]mailItem, error) {
	where := "in:inbox"
	if sent {
		where = "in:sent"
	}
	q := url.Values{"q": {fmt.Sprintf("%s after:%d", where, since.Unix())}, "maxResults": {"500"}}
	var out []mailItem
	for range mostMailPages {
		var x struct {
			Messages []struct {
				ID string `json:"id"`
			} `json:"messages"`
			Next string `json:"nextPageToken"`
		}
		raw, e := askMail(ctx, p, "GET", p.at(a, "", "")+"/gmail/v1/users/me/messages?"+q.Encode(), pass, "", nil, mostMailWords)
		if e = readMail(raw, e, p, &x); e != nil {
			return nil, e
		}
		for _, y := range x.Messages {
			out = append(out, mailItem{id: y.ID})
		}
		if x.Next == "" {
			slices.Reverse(out)
			return out, nil
		}
		q.Set("pageToken", x.Next)
	}
	return nil, errTooMany
}

var errTooMany = errors.New("There are more emails in these days than can be read here. Sign in again and choose fewer days.")

func googleReads(ctx context.Context, p *mailMaker, a *Engine, pass string, y mailItem) (*mailWhole, error) {
	var x struct {
		Raw    string   `json:"raw"`
		Labels []string `json:"labelIds"`
		At     string   `json:"internalDate"`
	}
	raw, e := askMail(ctx, p, "GET", p.at(a, "", "")+"/gmail/v1/users/me/messages/"+url.PathEscape(y.id)+"?format=raw", pass, "", nil, maxIncoming/3*4+mostMailWords)
	if e = readMail(raw, e, p, &x); e != nil {
		return nil, e
	}
	body, e := base64.RawURLEncoding.DecodeString(strings.TrimRight(x.Raw, "="))
	if e != nil {
		return nil, fmt.Errorf("%s does not answer in a way that can be read.", p.name)
	}
	if len(body) > maxIncoming {
		return nil, errTooLarge
	}
	out := &mailWhole{raw: body, read: !slices.Contains(x.Labels, "UNREAD"), in: x.Labels}
	if n, e := strconv.ParseInt(x.At, 10, 64); e == nil {
		out.at = time.UnixMilli(n)
	}
	return out, nil
}

// googleLeaves sends an email. The provider reads from it who it is for.
func googleLeaves(ctx context.Context, p *mailMaker, a *Engine, pass string, raw []byte) error {
	_, e := askMail(ctx, p, "POST", p.at(a, "", "")+"/upload/gmail/v1/users/me/messages/send?uploadType=media", pass, "message/rfc822", raw, mostMailWords)
	return e
}

const sameName = `IdType="ImmutableId"`

func microsoftAddress(ctx context.Context, p *mailMaker, a *Engine, pass string) ([]string, error) {
	var x struct {
		Mail string `json:"mail"`
		Name string `json:"userPrincipalName"`
	}
	raw, e := askMail(ctx, p, "GET", p.at(a, "", "")+"/v1.0/me?$select=mail,userPrincipalName", pass, "", nil, mostMailWords)
	if e = readMail(raw, e, p, &x); e != nil {
		return nil, e
	}
	return []string{cmp.Or(x.Mail, x.Name)}, nil
}

func microsoftLists(ctx context.Context, p *mailMaker, a *Engine, pass string, sent bool, since time.Time) ([]mailItem, error) {
	where := "inbox"
	if sent {
		where = "sentitems"
	}
	base := p.at(a, "", "")
	q := url.Values{"$filter": {"receivedDateTime ge " + since.UTC().Format("2006-01-02T15:04:05Z")}, "$orderby": {"receivedDateTime asc"}, "$select": {"id,receivedDateTime,isRead"}, "$top": {"500"}}
	next := base + "/v1.0/me/mailFolders/" + where + "/messages?" + strings.ReplaceAll(q.Encode(), "+", "%20")
	var out []mailItem
	for range mostMailPages {
		var x struct {
			Value []struct {
				ID   string    `json:"id"`
				At   time.Time `json:"receivedDateTime"`
				Read bool      `json:"isRead"`
			} `json:"value"`
			Next string `json:"@odata.nextLink"`
		}
		raw, e := askMail(ctx, p, "GET", next, pass, "", nil, mostMailWords, "Prefer", sameName)
		if e = readMail(raw, e, p, &x); e != nil {
			return nil, e
		}
		for _, y := range x.Value {
			out = append(out, mailItem{id: y.ID, at: y.At, read: y.Read})
		}
		if x.Next == "" {
			return out, nil
		}
		// The pass goes to the provider itself and to nobody else.
		if next = x.Next; !strings.HasPrefix(next, base+"/") {
			return nil, fmt.Errorf("%s does not answer in a way that can be read.", p.name)
		}
	}
	return nil, errTooMany
}

func microsoftReads(ctx context.Context, p *mailMaker, a *Engine, pass string, y mailItem) (*mailWhole, error) {
	raw, e := askMail(ctx, p, "GET", p.at(a, "", "")+"/v1.0/me/messages/"+url.PathEscape(y.id)+"/$value", pass, "", nil, maxIncoming, "Prefer", sameName, "Accept", "*/*")
	if e != nil {
		return nil, e
	}
	return &mailWhole{raw: raw, read: y.read, at: y.at}, nil
}

func microsoftLeaves(ctx context.Context, p *mailMaker, a *Engine, pass string, raw []byte) error {
	if len(raw) > mostGraphMail {
		return &mailFault{"This email is too large to leave through Microsoft. Leave out a file, or send a link.", false}
	}
	_, e := askMail(ctx, p, "POST", p.at(a, "", "")+"/v1.0/me/sendMail", pass, "text/plain", []byte(base64.StdEncoding.EncodeToString(raw)), mostMailWords)
	return e
}
