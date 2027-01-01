package binnenkern

import (
	"bytes"
	"cmp"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

// Market is a list of add-ons that others made. The operator says where it is,
// and nothing is read from it before an administrator asks for that.
//
// Every file is signed by its maker. So whoever keeps the list, or sits on the
// way to it, can leave one out and cannot change it. An administrator sees all
// that an add-on does before any of it happens, the same as with a file from
// their own computer.
type Market struct {
	// From is the path of the list, or an address that starts with https://. The
	// files of the add-ons are next to it. An address inside the network of the
	// server has to be one of the InsideServices.
	From string
	// Makers are those that the operator knows. Of all others an administrator
	// sees that nobody checked who they are.
	Makers []MarketMaker
	// Only leaves out the add-ons of everybody else.
	Only bool

	asking sync.Mutex
	// bringing counts those who read a file.
	bringing atomic.Int32
	mu       sync.Mutex
	list     *marketList
}

// MarketMaker is somebody whose keys the operator got in a way that they trust.
// Somebody with two keys can renew with one what they signed with the other.
type MarketMaker struct {
	Name string
	Keys []string
}

// AddonOrigin says which key signed a file that came from a list of others.
type AddonOrigin struct {
	Key string `json:"key"`
	// List is what the list called itself.
	List string `json:"list,omitempty"`
}

// marketEntry is an add-on in a list. What it says counts only when the signed
// file says the same.
type marketEntry struct {
	Addon     string `json:"addon"`
	Name      string `json:"name"`
	Version   int    `json:"version"`
	Author    string `json:"author,omitempty"`
	About     string `json:"about,omitempty"`
	File      string `json:"file"`
	Key       string `json:"key"`
	Signature string `json:"signature"`
}

type marketList struct {
	Name   string        `json:"name"`
	Addons []marketEntry `json:"addons"`
	at     time.Time
	// left is how many entries make no sense.
	left int
}

const (
	mostMarketBytes   = 2 * 1024 * 1024
	mostMarketEntries = 2000
	mostMarketFields  = 200
	// mostBringing is how many read a file of the list at the same time.
	mostBringing  = 8
	shownOfMarket = 50
	marketKeyMark = "ed25519:"
	// signedAddon starts what a maker signs, so that a signature for something
	// else never counts here.
	signedAddon = "binnenkern add-on 1\n"
)

var (
	marketFile = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,119}\.json$`)

	errMarketAway  = errors.New("the list of add-ons cannot be read now. Try again later, or ask who looks after this installation")
	errMarketWrong = errors.New("what is at the address of the list is not a list of add-ons")
	errAddonAway   = errors.New("the file of this add-on cannot be read now. Look at the list again, or try later")
	errAddonForged = errors.New("this file is not what its maker signed, so it stays out")
	errMarketBusy  = errors.New("somebody is reading the list right now. Try again in a moment")
)

// readMarketKey gives the one way to write a key.
func readMarketKey(text string) (ed25519.PublicKey, string, bool) {
	raw, e := base64.StdEncoding.Strict().DecodeString(strings.TrimPrefix(text, marketKeyMark))
	if e != nil || len(raw) != ed25519.PublicKeySize || !strings.HasPrefix(text, marketKeyMark) {
		return nil, "", false
	}
	return raw, marketKeyMark + base64.StdEncoding.EncodeToString(raw), true
}

// MarketKeyMark is a short form of a key that two people can compare by phone.
func MarketKeyMark(key string) string {
	raw, _, ok := readMarketKey(key)
	if !ok {
		return ""
	}
	sum := sha256.Sum256(raw)
	text := strings.ToUpper(fmt.Sprintf("%x", sum[:10]))
	parts := []string{}
	for part := range slices.Chunk([]byte(text), 4) {
		parts = append(parts, string(part))
	}
	return strings.Join(parts, " ")
}

// maker is the name that the operator gave to a key.
func (m *Market) maker(key string) string {
	if m != nil {
		for _, x := range m.Makers {
			if slices.Contains(x.Keys, key) {
				return x.Name
			}
		}
	}
	return ""
}

// same tells whether two keys belong to one maker.
func (m *Market) same(x, y string) bool {
	return x == y || m.maker(x) != "" && m.maker(x) == m.maker(y)
}

func (m *Market) distant() bool { return strings.Contains(m.From, "://") }

// place is what an administrator sees of where the list is.
func (m *Market) place() string {
	if u, e := url.Parse(m.From); m.distant() && e == nil {
		return u.Hostname()
	}
	return ""
}

func (a *Engine) checkMarket() error {
	m := a.opt.Market
	if m == nil {
		return nil
	}
	bad := func(why string, more ...any) error { return fmt.Errorf("Market: "+why, more...) }
	if strings.TrimSpace(m.From) == "" {
		return bad("the list of add-ons needs From, a path or an address")
	}
	if m.distant() {
		u, e := a.serviceAddress(m.From)
		if e == errInside {
			return bad("the list of add-ons is inside the network of the server. Name its host and port in the inside services")
		} else if e != nil {
			return bad("the list of add-ons: %w", e)
		}
		if u.RawQuery != "" || strings.HasSuffix(u.Path, "/") || u.Path == "" {
			return bad("the address of the list of add-ons ends in the name of its file, such as https://example.com/add-ons/index.json")
		}
	}
	names, keys := map[string]bool{}, map[string]bool{}
	for i, x := range m.Makers {
		if !honestText(x.Name, 80) || strings.TrimSpace(x.Name) == "" || names[x.Name] || len(x.Keys) == 0 {
			return bad("every maker of add-ons needs a name of its own and a key")
		}
		names[x.Name] = true
		for j, key := range x.Keys {
			_, clean, ok := readMarketKey(key)
			if !ok || keys[clean] {
				return bad("a key of %s is not complete, or is there twice", x.Name)
			}
			keys[clean] = true
			if clean != key {
				return bad("write key %d of maker %d as %s", j+1, i+1, clean)
			}
		}
	}
	if m.Only && len(m.Makers) == 0 {
		return bad("with Only, the list of add-ons needs the makers that count")
	}
	return nil
}

// honestText refuses what a person does not see, or sees in another order than
// it is, because others wrote it.
func honestText(text string, most int) bool {
	letters := []rune(text)
	for i, r := range letters {
		// These two belong between letters of scripts that join them, such as in
		// Persian and Hindi, and nowhere else.
		if (r == '\u200c' || r == '\u200d') && !joins(letters[:i], letters[i+1:]) {
			return false
		}
	}
	return utf8.ValidString(text) && utf8.RuneCountInString(text) <= most && !strings.ContainsFunc(text, func(r rune) bool {
		switch r {
		case '\u200c', '\u200d':
			return false
		case '\u034f', '\u115f', '\u1160', '\u17b4', '\u17b5', '\u2800', '\u3164', '\uffa0', utf8.RuneError:
			return true
		}
		return unicode.IsControl(r) || unicode.In(r, unicode.Variation_Selector, unicode.Cf, unicode.Zl, unicode.Zp, unicode.Co)
	})
}

func joins(before, after []rune) bool {
	// An accent goes with the letter before it.
	for len(before) > 0 && unicode.Is(unicode.M, before[len(before)-1]) {
		before = before[:len(before)-1]
	}
	return len(before) > 0 && len(after) > 0 && joinedScript(before[len(before)-1]) && joinedScript(after[0])
}
func joinedScript(r rune) bool {
	return unicode.IsLetter(r) && unicode.In(r, unicode.Arabic, unicode.Syriac, unicode.Mongolian, unicode.Devanagari, unicode.Bengali,
		unicode.Gurmukhi, unicode.Gujarati, unicode.Oriya, unicode.Tamil, unicode.Telugu, unicode.Kannada, unicode.Malayalam, unicode.Sinhala)
}

// honest looks at every text in a part of an add-on.
func honest(v any) bool {
	switch x := v.(type) {
	case string:
		return honestText(x, mostAddonBytes)
	case []any:
		return !slices.ContainsFunc(x, func(v any) bool { return !honest(v) })
	case Row:
		for key, v := range x {
			if !honestText(key, 200) || !honest(v) {
				return false
			}
		}
	case map[string]any:
		return honest(Row(x))
	}
	return true
}

// readBeside reads the list, or a file next to it. It holds no lock.
func (a *Engine) readBeside(ctx context.Context, name string, most int64) ([]byte, error) {
	m := a.main().opt.Market
	if !m.distant() {
		dir, e := os.OpenRoot(filepath.Dir(m.From))
		if e != nil {
			return nil, e
		}
		defer dir.Close()
		// A file that waits for a writer does not hold this up, and a link does not
		// lead out of the folder.
		f, e := dir.OpenFile(cmp.Or(name, filepath.Base(m.From)), os.O_RDONLY|syscall.O_NONBLOCK, 0)
		if e != nil {
			return nil, e
		}
		defer f.Close()
		if info, e := f.Stat(); e != nil || !info.Mode().IsRegular() {
			return nil, errMarketAway
		}
		return readUpTo(f, most)
	}
	u, e := a.serviceAddress(m.From)
	if e != nil {
		return nil, e
	}
	if name != "" {
		u = u.ResolveReference(&url.URL{Path: "./" + name})
	}
	req, e := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if e != nil {
		return nil, e
	}
	req.Header.Set("User-Agent", "Binnenkern")
	req.Header.Set("Accept", "application/json")
	// Nothing small becomes large on arrival.
	req.Header.Set("Accept-Encoding", "identity")
	res, e := a.serviceClient(u).Do(req)
	if e != nil {
		return nil, e
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Encoding") != "" {
		return nil, errMarketAway
	}
	return readUpTo(res.Body, most)
}

func readUpTo(from io.Reader, most int64) ([]byte, error) {
	raw, e := io.ReadAll(io.LimitReader(from, most+1))
	if e == nil && int64(len(raw)) > most {
		e = errMarketWrong
	}
	return raw, e
}

// readMarketList takes what makes sense of a list. Names that it does not know
// can come from a newer version.
func readMarketList(raw []byte) (*marketList, error) {
	var x struct {
		Name   string            `json:"name"`
		Addons []json.RawMessage `json:"addons"`
	}
	if json.Unmarshal(raw, &x) != nil || x.Addons == nil || len(x.Addons) > mostMarketEntries || !honestText(x.Name, 80) {
		return nil, errMarketWrong
	}
	out := &marketList{Name: strings.TrimSpace(x.Name)}
	at := map[string]int{}
	for _, raw := range x.Addons {
		var y marketEntry
		if json.Unmarshal(raw, &y) != nil {
			out.left++
			continue
		}
		_, key, ok := readMarketKey(y.Key)
		if !ok || !addonName.MatchString(y.Addon) || !marketFile.MatchString(y.File) || y.Version < 1 || y.Version > 1000000 || len(y.Signature) > 200 ||
			!honestText(y.Name, 60) || !strings.ContainsFunc(y.Name, unicode.IsLetter) || !honestText(y.Author, 80) || !honestText(y.About, 400) {
			out.left++
			continue
		}
		y.Key = key
		// A list can keep older versions. Only the newest one counts.
		if i, there := at[y.Addon+" "+key]; !there {
			at[y.Addon+" "+key] = len(out.Addons)
			out.Addons = append(out.Addons, y)
		} else if y.Version > out.Addons[i].Version {
			out.Addons[i] = y
		}
	}
	slices.SortStableFunc(out.Addons, func(x, y marketEntry) int {
		return cmp.Or(strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name)), strings.Compare(x.Addon, y.Addon), strings.Compare(x.Key, y.Key))
	})
	return out, nil
}

// lookAtOthers reads the list again. All workspaces of this server share it.
func (a *Engine) lookAtOthers(ctx context.Context) (*marketList, error) {
	m := a.main().opt.Market
	if !m.asking.TryLock() {
		return nil, errMarketBusy
	}
	defer m.asking.Unlock()
	raw, e := a.readBeside(ctx, "", mostMarketBytes)
	if e != nil {
		if e != errMarketWrong {
			e = errMarketAway
		}
		return nil, e
	}
	x, e := readMarketList(raw)
	if e != nil {
		return nil, e
	}
	if m.Only {
		x.Addons = slices.DeleteFunc(x.Addons, func(y marketEntry) bool { return m.maker(y.Key) == "" })
	}
	x.at = time.Now()
	m.mu.Lock()
	m.list = x
	m.mu.Unlock()
	return x, nil
}

func (m *Market) seen() *marketList {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.list
}

func (x *marketList) entry(addon, key string) *marketEntry {
	if x != nil {
		for i := range x.Addons {
			if y := &x.Addons[i]; y.Addon == addon && y.Key == key {
				return y
			}
		}
	}
	return nil
}

// bring reads one add-on of the list and checks that it is what its maker
// signed. It holds no lock.
func (a *Engine) bring(ctx context.Context, addon, key, version string) (*AddonFile, error) {
	m := a.main().opt.Market
	list := m.seen()
	if list == nil {
		var e error
		if list, e = a.lookAtOthers(ctx); e != nil {
			return nil, e
		}
	}
	y := list.entry(addon, key)
	if y == nil {
		return nil, missing
	}
	if version != "" && version != fmt.Sprint(y.Version) {
		return nil, fmt.Errorf("the list has another version of %s by now. Look at it again", y.Name)
	}
	defer m.bringing.Add(-1)
	if m.bringing.Add(1) > mostBringing {
		return nil, errMarketBusy
	}
	raw, e := a.readBeside(ctx, y.File, mostAddonBytes)
	if e != nil {
		return nil, errAddonAway
	}
	return y.opened(raw, list.Name)
}

// opened reads the file of an entry.
func (y *marketEntry) opened(raw []byte, list string) (*AddonFile, error) {
	pub, key, _ := readMarketKey(y.Key)
	sign, e := base64.StdEncoding.DecodeString(y.Signature)
	if e != nil || pub == nil || !ed25519.Verify(pub, append([]byte(signedAddon), raw...), sign) {
		return nil, errAddonForged
	}
	x, e := readAddon(raw)
	if e != nil {
		return nil, e
	}
	if x.Addon != y.Addon || x.Version != y.Version || x.Name != y.Name || x.Author != y.Author || x.About != y.About {
		return nil, fmt.Errorf("the list says something else about %s than its maker did, so it stays out", y.Name)
	}
	if len(x.Fields) > mostMarketFields {
		// Everybody in the workspace waits while an administrator looks at it.
		return nil, fmt.Errorf("an add-on of a list has room for %d fields", mostMarketFields)
	}
	parts := append(slices.Clone(x.Lists), x.Fields...)
	if slices.ContainsFunc(parts, func(in Row) bool { return !honest(in) }) {
		return nil, fmt.Errorf("%s has texts with signs that nobody can see, so it stays out", y.Name)
	}
	x.From = &AddonOrigin{Key: key, List: list}
	return x, nil
}

// takes tells whether an add-on of a list can come in. One name belongs to one
// maker: otherwise a stranger could renew what somebody else made.
func (a *Engine) takes(own map[string]Addon, files map[string]*AddonFile, addon, key string) error {
	m := a.main().opt.Market
	if files[addon] != nil {
		return fmt.Errorf("this application brings an add-on with that name itself")
	}
	x := own[addon]
	if x.Used != nil && x.Used.From == nil {
		return fmt.Errorf("the one you know by that name came from a file, so only a file can renew it")
	}
	if x.Used != nil && !m.same(x.Used.From.Key, key) {
		return fmt.Errorf("the one you know by that name is from another maker")
	}
	if x.Offer != nil && (x.Offer.From == nil || !m.same(x.Offer.From.Key, key)) {
		return fmt.Errorf("your catalogue has another one with that name. Take that out first")
	}
	return nil
}

// fromOthers describes the list for a page, as it was read last.
func (a *Engine) fromOthers(search ...string) Row {
	top := a.main()
	m := top.opt.Market
	if m == nil || a.policy != nil || top.config.OwnFields == nil || top.follower() {
		return nil
	}
	out := Row{"place": m.place(), "name": "", "read": "", "total": 0, "found": 0, "left": 0, "only": m.Only, "addons": []Row{}}
	list := m.seen()
	if list == nil {
		return out
	}
	files, _ := top.addonFiles()
	have := top.config.Addons
	words := strings.Fields(strings.ToLower(strings.Join(search, " ")))
	shown, found := []Row{}, 0
	for _, y := range list.Addons {
		text := strings.ToLower(strings.Join([]string{y.Name, y.Author, y.About, m.maker(y.Key)}, " "))
		if slices.ContainsFunc(words, func(word string) bool { return !strings.Contains(text, word) }) {
			continue
		}
		if found++; len(shown) == shownOfMarket {
			continue
		}
		row := Row{"addon": y.Addon, "name": y.Name, "about": y.About, "author": y.Author, "version": y.Version, "key": y.Key, "mark": MarketKeyMark(y.Key), "maker": m.maker(y.Key), "state": "", "why": ""}
		x := have[y.Addon]
		if e := top.takes(have, files, y.Addon, y.Key); e != nil {
			row["state"], row["why"] = "no", a.say(e.Error())
		} else if x.Offer != nil && x.Offer.Version >= y.Version {
			row["state"] = "here"
		} else if x.active() && x.Used.Version >= y.Version {
			row["state"] = "used"
		} else if x.active() {
			row["state"] = "newer"
		}
		shown = append(shown, row)
	}
	out["name"], out["read"], out["total"], out["found"], out["left"], out["addons"] = list.Name, list.at.UTC().Format(time.RFC3339), len(list.Addons), found, list.left, shown
	return out
}

type broughtMark struct{}

// brought is the file that was read for a request, or why there is none.
type brought struct {
	file  *AddonFile
	wrong error
}

// marketHTTP asks for the list or for one of its add-ons, before the request
// takes the engine. So nobody waits for a slow server but who asked. A file that
// was checked goes along to the change itself.
func (root *Engine) marketHTTP(w http.ResponseWriter, r *http.Request) (*http.Request, bool) {
	if r.URL.Path != "/api/add-ons" || r.Method != "POST" || root.main().opt.Market == nil {
		return r, false
	}
	raw, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 4*mostAddonBytes))
	if e != nil {
		http.Error(w, "invalid or oversized body", 413)
		return r, true
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	var in Row
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		json.Unmarshal(raw, &in)
	} else if form, e := url.ParseQuery(string(raw)); e == nil {
		in = Row{}
		for key := range form {
			in[key] = form.Get(key)
		}
	}
	op := argString(in, "op")
	if op != "look" && op != "bring" {
		return r, false
	}
	may, back, e := root.mayLook(r)
	if e != nil {
		http.Error(w, "Model refresh failed", 503)
		return r, true
	}
	if !may {
		result(w, nil, forbidden)
		return r, true
	}
	ctx, cancel := context.WithTimeout(r.Context(), callFor)
	defer cancel()
	if op == "look" {
		list, e := root.lookAtOthers(ctx)
		if e != nil {
			result(w, nil, e)
		} else if strings.Contains(r.Header.Get("Accept"), "text/html") {
			http.Redirect(w, r, back, http.StatusSeeOther)
		} else {
			result(w, Row{"total": len(list.Addons)}, nil)
		}
		return r, true
	}
	file, e := root.bring(ctx, argString(in, "addon"), argString(in, "key"), plain(in["version"]))
	// The change itself answers, also when this went wrong. A request that came
	// before gets the answer from then.
	return r.WithContext(context.WithValue(r.Context(), broughtMark{}, brought{file, e})), false
}

// mayLook tells whether this request is of an administrator who can change the
// add-ons, and where a page goes after it.
func (root *Engine) mayLook(r *http.Request) (may bool, back string, e error) {
	release, e := root.acquire(!root.distant())
	if e != nil {
		return false, "", e
	}
	defer release()
	id, reader, ok := root.authenticate(r)
	if !ok || reader || id.Automation != nil || !root.works(id) || root.access(r, id) != nil {
		return false, "", nil
	}
	a := root
	if id.Role != "" {
		a = root.as(id)
	}
	top := a.main()
	return a.policy == nil && top.config.OwnFields != nil && !top.follower(), a.formReturn(r), nil
}
