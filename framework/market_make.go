package binnenkern

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// MarketFile is an add-on in a folder that WriteMarket made into a list.
type MarketFile struct {
	File, Addon string
	Version     int
	Key         string
	// Signed tells that it was signed now. Another maker signed the others.
	Signed bool
}

const marketIndex = "index.json"

// WriteMarket signs the add-ons in a folder and writes index.json, the list that
// Market reads. What another maker signed before stays theirs. It is refused
// when it changed since, so that nobody signs the work of others by accident.
func WriteMarket(dir, name string, key ed25519.PrivateKey) ([]MarketFile, error) {
	bad := func(why string, more ...any) error { return fmt.Errorf(why, more...) }
	if len(key) != ed25519.PrivateKeySize {
		return nil, bad("the key of the maker is not complete")
	}
	if !honestText(name, 80) {
		return nil, bad("the name of the list can have 80 characters at most, on one line")
	}
	mine := marketKeyMark + base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey))
	before := map[string]marketEntry{}
	var signed []marketEntry
	old, e := os.ReadFile(filepath.Join(dir, marketIndex))
	if e != nil && !os.IsNotExist(e) {
		return nil, e
	}
	if e == nil {
		var x marketList
		if json.Unmarshal(old, &x) != nil {
			return nil, bad("%s is not a list of add-ons", marketIndex)
		}
		if name == "" {
			name = x.Name
		}
		signed = x.Addons
		for _, y := range x.Addons {
			before[y.File] = y
		}
	}
	files, e := filepath.Glob(filepath.Join(dir, "*.json"))
	if e != nil {
		return nil, e
	}
	slices.Sort(files)
	list, out := marketList{Name: name, Addons: []marketEntry{}}, []MarketFile{}
	seen := map[string]string{}
	for _, path := range files {
		file := filepath.Base(path)
		if file == marketIndex {
			continue
		}
		if !marketFile.MatchString(file) {
			return nil, bad("give %s a name with letters, digits, dots and hyphens only", file)
		}
		raw, e := os.ReadFile(path)
		if e != nil {
			return nil, e
		}
		x, e := readAddon(raw)
		if e != nil {
			return nil, bad("%s: %w", file, e)
		}
		y := marketEntry{Addon: x.Addon, Name: x.Name, Version: x.Version, Author: x.Author, About: x.About, File: file, Key: mine,
			Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(key, append([]byte(signedAddon), raw...)))}
		if was, there := before[file]; there && was.Key != mine {
			y = was
		} else if i := slices.IndexFunc(signed, func(was marketEntry) bool {
			if was.Key == mine || was.Addon != x.Addon || was.Version != x.Version {
				return false
			}
			_, e := was.opened(raw, "")
			return e == nil
		}); i >= 0 {
			// Somebody gave the file of another maker a new name.
			y = signed[i]
			y.File = file
		}
		// A list that the application would refuse is no use to anybody.
		if _, e = y.opened(raw, name); e != nil {
			return nil, bad("%s by %s: %w", file, MarketKeyMark(y.Key), e)
		}
		if !honestText(y.Name, 60) || !honestText(y.Author, 80) || !honestText(y.About, 400) {
			return nil, bad("%s has signs in its name or description that nobody can see", file)
		}
		at := fmt.Sprint(y.Addon, " ", y.Version, " ", y.Key)
		if seen[at] != "" {
			return nil, bad("%s and %s are the same version of %s", seen[at], file, y.Addon)
		}
		seen[at] = file
		list.Addons = append(list.Addons, y)
		out = append(out, MarketFile{file, y.Addon, y.Version, y.Key, y.Key == mine})
	}
	if len(list.Addons) == 0 || len(list.Addons) > mostMarketEntries {
		return nil, bad("put between 1 and %d files of add-ons in the folder", mostMarketEntries)
	}
	raw, e := json.MarshalIndent(list, "", "  ")
	if e != nil {
		return nil, e
	}
	if len(raw) > mostMarketBytes {
		return nil, bad("the list is too long")
	}
	draft, e := os.CreateTemp(dir, ".index-*")
	if e != nil {
		return nil, e
	}
	defer os.Remove(draft.Name())
	_, e = draft.WriteString(strings.TrimSpace(string(raw)) + "\n")
	if e == nil {
		e = draft.Chmod(0o644)
	}
	if f := draft.Close(); e == nil {
		e = f
	}
	if e != nil {
		return nil, e
	}
	return out, os.Rename(draft.Name(), filepath.Join(dir, marketIndex))
}
