package main

import (
	"bytes"
	"encoding/json"
	"flag"
	bk "github.com/ckluis/binnenkern/framework"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestGuideCLI(t *testing.T) {
	if os.Getenv("BK_TEST_GUIDE_CHILD") == "1" {
		flag.CommandLine = flag.NewFlagSet("binnenkern", flag.ExitOnError)
		os.Args = append([]string{"binnenkern"}, os.Args[3:]...)
		main()
		os.Exit(0)
	}
	app, err := bk.Open(bk.Options{Dir: "../../apps/fieldwork", CheckOnly: true, Identities: []bk.Identity{{Login: "rep", Secret: "rep-key", Role: "rep", User: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	srv := httptest.NewServer(app.Handler())
	defer srv.Close()
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"guide", "-json"}, `"role": "rep"`},
		{[]string{"ask", "How do I close a deal?"}, "won or lost"},
		{[]string{"ask", "won", "-previous", "How do I close a deal?"}, "win_deal"},
		{[]string{"why", "Why can't I complete task 301?"}, "complete_task"},
		{[]string{"inspect", "opportunities", "100"}, "preview win_deal 100"},
		{[]string{"preview", "win_deal", "100", "-json"}, `"receipt"`},
		{[]string{"feedback", "How do I merge duplicate accounts?"}, "unlisted"},
		{[]string{"inbox"}, "merge duplicate accounts"},
		{[]string{"retry", "1"}, "Feedback draft"},
		{[]string{"quality"}, "Open deals past target"},
		{[]string{"preview", "win_deal", "100"}, "Proposal → Closed won"},
	} {
		cmd := exec.Command(os.Args[0], append([]string{"-test.run=^TestGuideCLI$", "--"}, c.args...)...)
		cmd.Env = append(os.Environ(), "BK_TEST_GUIDE_CHILD=1", "BINNENKERN_URL="+srv.URL, "BINNENKERN_TOKEN=rep-key", "GORACE=atexit_sleep_ms=0")
		got, e := cmd.CombinedOutput()
		if e != nil || !bytes.Contains(got, []byte(c.want)) || strings.Contains(string(got), "rep-key") {
			t.Fatalf("%v %v %.240s", c.args, e, got)
		}
		if c.args[len(c.args)-1] == "-json" && !json.Valid(got) {
			t.Fatal("invalid output")
		}
	}
}
