package binnenkern

import (
	"errors"
	"runtime"
	"testing"
	"time"
)

// Companies with the same pages share what was parsed of them, and nothing
// stays behind when they close.
func TestSharedTexts(t *testing.T) {
	times := 0
	parse := func() (*parsedTrees, error) { times++; return &parsedTrees{}, nil }
	const key = "a page of TestSharedTexts"
	count := func() int {
		sharedTrees.mu.Lock()
		defer sharedTrees.mu.Unlock()
		return len(sharedTrees.known)
	}
	if _, e := sharedText(key, func() (*parsedTrees, error) { return nil, errors.New("wrong") }); e == nil {
		t.Fatal("a mistake is not told")
	}
	first, _ := sharedText(key, parse)
	second, _ := sharedText(key, parse)
	if first != second || times != 1 {
		t.Fatal("parsed again", times)
	}
	before := count()
	runtime.KeepAlive(first)
	runtime.KeepAlive(second)
	first, second = nil, nil
	for range 200 {
		runtime.GC()
		if count() < before {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Error("it stays for good")
}

// Every role uses one copy of the words of the fields.
func TestRolesShareTheFields(t *testing.T) {
	a, e := Open(Options{Dir: helpdesk(t, `"Policies":{`, `"Policies":{"other":{"Shared":["users","tickets"],"Pages":["tickets"]},`), CheckOnly: true})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	one, _ := a.roleModel(a, "helper", a.config.Policies["helper"])
	two, trims := a.roleModel(a, "other", a.config.Policies["other"])
	if &one[0] != &two[0] {
		t.Error("two copies")
	}
	if len(trims) >= len(two) {
		t.Error("a role sees every list")
	}
}
