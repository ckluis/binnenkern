package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A maker signs the add-ons in a folder. Another one can add to the list and
// never takes over what somebody else made.
func TestMarketCommand(t *testing.T) {
	dir, keys := t.TempDir(), t.TempDir()
	run := func(code int, args ...string) string {
		t.Helper()
		var out bytes.Buffer
		if got := marketCommand(args, &out, &out); got != code {
			t.Fatalf("%v: %d %s", args, got, out.String())
		}
		return out.String()
	}
	write := func(name, text string) {
		t.Helper()
		if e := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	ada, bob := filepath.Join(keys, "ada"), filepath.Join(keys, "bob")
	said := run(0, "key", ada)
	if !strings.HasPrefix(said, "ed25519:") {
		t.Fatal(said)
	}
	private, _ := os.ReadFile(ada)
	if info, _ := os.Stat(ada); info.Mode().Perm() != 0o600 || strings.Contains(said, strings.Fields(string(private))[3]) {
		t.Fatal(info.Mode(), said)
	}
	run(1, "key", ada)
	run(0, "key", bob)
	run(1, "sign", "-key", ada, dir)
	addon := `{"addon":"%","name":"Vans","version":1,"lists":[{"key":"vans","name":"Vans"}]}`
	write("vans.json", strings.Replace(addon, "%", "vans", 1))
	if said = run(0, "sign", "-key", ada, "-name", "Friends", dir); said != "vans 1 signed (vans.json)\n" {
		t.Fatal(said)
	}
	write("cars.json", strings.Replace(addon, "%", "cars", 1))
	if said = run(0, "sign", "-key", bob, dir); !strings.Contains(said, "cars 1 signed") || !strings.Contains(said, "vans 1 by ") {
		t.Fatal(said)
	}
	index, _ := os.ReadFile(filepath.Join(dir, "index.json"))
	if !strings.Contains(string(index), `"name": "Friends"`) || strings.Contains(string(index), strings.Fields(string(private))[3]) {
		t.Fatal(string(index))
	}
	write("vans.json", strings.Replace(addon, "%", "vans", 1)+" ")
	if said = run(1, "sign", "-key", bob, dir); !strings.Contains(said, "not what its maker signed") {
		t.Fatal(said)
	}
	run(0, "sign", "-key", ada, dir)
	write("bad.json", "{}")
	run(1, "sign", "-key", ada, dir)
	run(2)
	run(2, "sign", dir)

	file := filepath.Join(keys, "market.json")
	os.WriteFile(file, []byte(`{"From":"`+filepath.Join(dir, "index.json")+`","Only":false}`), 0o600)
	x, e := marketOf(file)
	if y, _ := marketOf(file); e != nil || x != y || x.From == "" {
		t.Fatal(x, y, e)
	}
	os.WriteFile(file+"2", []byte(`{"Form":"x"}`), 0o600)
	if _, e = marketOf(file + "2"); e == nil {
		t.Fatal("a wrong word passed")
	}
}
