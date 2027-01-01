package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	bk "github.com/ckluis/binnenkern/framework"
)

const marketUsage = `Usage:
  binnenkern market key FILE
      makes the key of a maker. Keep the file to yourself: whoever has it can
      renew your add-ons. The line that it prints is for others.
  binnenkern market sign -key FILE [-name NAME] FOLDER
      signs the add-ons in a folder and writes index.json, the list that an
      application reads. BINNENKERN_MARKET names the settings with its place.`

const makerKeyMark = "binnenkern maker key "

// marketCommand makes the key of a maker and signs add-ons for others.
func marketCommand(args []string, out, problems io.Writer) int {
	usage := func() int { fmt.Fprintln(problems, marketUsage); return 2 }
	failed := func(e error) int { fmt.Fprintln(problems, e); return 1 }
	if len(args) == 0 {
		return usage()
	}
	public := func(key ed25519.PrivateKey) string {
		return "ed25519:" + base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey))
	}
	switch args[0] {
	case "key":
		if len(args) != 2 || strings.HasPrefix(args[1], "-") {
			return usage()
		}
		_, key, e := ed25519.GenerateKey(rand.Reader)
		if e != nil {
			return failed(e)
		}
		// Never over an older key, because nobody could renew with that again.
		f, e := os.OpenFile(args[1], os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if e != nil {
			return failed(e)
		}
		_, e = fmt.Fprintf(f, "%s%s\n", makerKeyMark, base64.StdEncoding.EncodeToString(key.Seed()))
		if shut := f.Close(); e == nil {
			e = shut
		}
		if e != nil {
			return failed(e)
		}
		fmt.Fprintf(out, "%s\n%s\n", public(key), bk.MarketKeyMark(public(key)))
		return 0
	case "sign":
		f := flag.NewFlagSet("market sign", flag.ContinueOnError)
		f.SetOutput(problems)
		f.Usage = func() { usage() }
		file := f.String("key", "", "the key of the maker")
		name := f.String("name", "", "what the list is called")
		if f.Parse(args[1:]) != nil {
			return 2
		}
		if *file == "" || f.NArg() != 1 {
			return usage()
		}
		raw, e := os.ReadFile(*file)
		if e != nil {
			return failed(e)
		}
		text, ok := strings.CutPrefix(strings.TrimSpace(string(raw)), makerKeyMark)
		seed, e := base64.StdEncoding.DecodeString(text)
		if !ok || e != nil || len(seed) != ed25519.SeedSize {
			return failed(fmt.Errorf("%s is not the key of a maker", *file))
		}
		list, e := bk.WriteMarket(f.Arg(0), *name, ed25519.NewKeyFromSeed(seed))
		if e != nil {
			return failed(e)
		}
		for _, x := range list {
			how := "signed"
			if !x.Signed {
				how = "by " + bk.MarketKeyMark(x.Key)
			}
			fmt.Fprintf(out, "%s %d %s (%s)\n", x.Addon, x.Version, how, x.File)
		}
		return 0
	}
	return usage()
}

var markets = struct {
	sync.Mutex
	of map[string]*bk.Market
}{of: map[string]*bk.Market{}}

// marketOf reads the settings of a list. Workspaces with the same settings share
// what was read.
func marketOf(file string) (*bk.Market, error) {
	if file == "" {
		return nil, nil
	}
	markets.Lock()
	defer markets.Unlock()
	if m := markets.of[file]; m != nil {
		return m, nil
	}
	m := &bk.Market{}
	if e := configError(file, m); e != nil {
		return nil, e
	}
	markets.of[file] = m
	return m, nil
}
