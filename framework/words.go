package binnenkern

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Words lists every text of the application that people read, in English: those
// of its pages and scripts, its settings and its fields.
func (a *Engine) Words() []string {
	seen := map[string]bool{}
	a.eachText(func(s, _ string) { seen[s] = true })
	return slices.Sorted(maps.Keys(seen))
}

// eachText finds them, with the list or the page that each one belongs to.
func (a *Engine) eachText(use func(text, where string)) {
	where := ""
	found := func(s string) {
		if s = strings.TrimSpace(s); s != "" && hasWords(s) {
			use(s, where)
		}
	}
	each := func(s string) string { found(s); return s }
	filepath.WalkDir(a.opt.Dir, func(path string, d os.DirEntry, e error) error {
		if e != nil || d.IsDir() {
			return nil
		}
		raw, e := os.ReadFile(path)
		where = placeOf(a.opt.Dir, path)
		switch {
		case e != nil:
		case strings.HasSuffix(path, ".html"):
			translateSource(string(raw), each)
		case strings.HasSuffix(path, ".js"):
			scriptTexts(string(raw), found)
		}
		return nil
	})
	where = ""
	eachWord(a.config, found)
	if w := a.config.Writing; w != nil {
		for _, on := range w.On {
			for word := range on.Fill {
				found(label(word))
			}
		}
	}
	if c := a.config.Portal; c != nil {
		asked := []PortalInput{}
		for _, f := range c.Forms {
			asked = append(asked, f.Inputs...)
		}
		for _, x := range c.Answers {
			if x.Decline != nil {
				asked = append(asked, x.Decline.Inputs...)
			}
		}
		for _, x := range c.Records {
			if x.New != nil {
				asked = append(asked, x.New.Inputs...)
			}
			for _, way := range x.Actions {
				asked = append(asked, way.Inputs...)
			}
		}
		for _, in := range asked {
			for _, one := range in.Choices {
				found(label(one))
			}
		}
	}
	for name, x := range a.config.Actions {
		if x.Label == "" {
			found(label(name))
		}
		if x.Creates != nil {
			found(x.Creates.Nothing)
		}
	}
	for _, w := range a.config.Workflows {
		for _, step := range w.Steps {
			if step.Create != nil {
				found(step.Create.Nothing)
			}
		}
	}
	for _, x := range a.config.Imports {
		found(x.Label)
	}
	for role := range a.config.Policies {
		found(label(role))
	}
	for _, all := range a.config.Relations {
		for _, k := range all.Kinds {
			found(k.Name)
			found(k.Inverse)
		}
	}
	for _, r := range a.model {
		if r.Own != nil {
			// What an administrator made has texts of its own.
			continue
		}
		where = r.Route
		if a.isLine(r.Route) || r.Own == nil {
			found(label(r.Route))
		}
		for scope := range a.config.Views[r.Route] {
			if a.publicScope(r.Route, scope) {
				found(label(strings.ReplaceAll(scope, "_", " ")))
			}
		}
		for _, f := range r.Fields {
			if f.Private || f.Own != nil {
				continue
			}
			if one, ok := strings.CutSuffix(f.Label, " ID"); ok {
				found(one)
			} else {
				found(f.Label)
			}
			found(f.Description)
			found(f.Refusal)
			for _, one := range f.Enum {
				if isMoney(one) || a.config.Regions[one].Language != "" {
					continue
				}
				found(label(one))
			}
		}
	}
}

func scriptTexts(src string, found func(string)) {
	for _, call := range scriptText.FindAllString(src, -1) {
		if text, ok := scriptWords(call); ok {
			found(text)
		}
	}
}

// withoutUse is a text without the word that tells where a translation is for.
func withoutUse(s string) string {
	for _, use := range []string{" (state)", " (action)", " (customer)", ownWord} {
		s = strings.TrimSuffix(s, use)
	}
	return s
}

// Untranslated lists the texts that a language lacks, those of the framework
// included, and the translations of
// texts that are not there any more.
func (a *Engine) Untranslated(lang string) (missing, unused []string) {
	words, common := a.Words(), []string{}
	raw, _ := ownLanguages.ReadFile("languages/texts.json")
	json.Unmarshal(raw, &common)
	p := a.phrases(lang)
	for _, s := range slices.Compact(slices.Sorted(slices.Values(slices.Concat(words, common)))) {
		if _, ok := p.text(s); !ok {
			missing = append(missing, s)
		}
	}
	var own map[string]string
	if raw, e := os.ReadFile(filepath.Join(a.opt.Dir, "languages", lang+".json")); e == nil {
		json.Unmarshal(raw, &own)
	}
	for _, s := range slices.Sorted(maps.Keys(own)) {
		plain := withoutUse(s)
		if _, ok := slices.BinarySearch(words, plain); !ok && !slices.Contains(common, plain) {
			unused = append(unused, s)
		}
	}
	return missing, unused
}

// AddUntranslated writes the texts that a language lacks into its file, with
// an empty translation. Somebody can fill them in there.
func (a *Engine) AddUntranslated(lang string) error {
	path := filepath.Join(a.opt.Dir, "languages", lang+".json")
	own := map[string]string{}
	if raw, e := os.ReadFile(path); e == nil {
		if e = json.Unmarshal(raw, &own); e != nil {
			return e
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	missing, _ := a.Untranslated(lang)
	for _, s := range missing {
		own[s] = ""
	}
	if e := os.MkdirAll(filepath.Dir(path), 0755); e != nil {
		return e
	}
	return os.WriteFile(path, languageFile(own), 0644)
}

// languageFile writes one text on a line, in the order of the English.
func languageFile(texts map[string]string) []byte {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	enc.Encode(texts)
	return []byte(b.String())
}

// wordFile writes a list of texts, one on a line.
func wordFile(words []string) []byte {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	enc.Encode(words)
	return []byte(b.String())
}
