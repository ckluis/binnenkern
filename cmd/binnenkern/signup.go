package main

import (
	"context"
	"flag"
	"fmt"
	bk "github.com/ckluis/binnenkern/framework"
	"io"
	"log"
	"net/http"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
	"time"
)

// signUpFile holds what the operator decides about signing up without help.
type signUpFile struct {
	// Address is where people sign up. A workspace gets a word in front of
	// Domain.
	Address, Domain string
	// DatabaseEnv names the variable with the address of a database whose user
	// can make other databases.
	DatabaseEnv, Prefix, Directory string
	Most, Daily, Each              int
	Reserved                       []string
	// MarketFile names the list of add-ons that every workspace can choose from.
	MarketFile string
	// Workspace is what every new workspace has in common.
	Workspace struct {
		Dir, AppPrefix, MailFile  string
		MaxResidentRows, KeepRows int
		StrictText                bool
	}
}

func openHall(file string, taken map[string]deployment, idle bool) (*bk.Hall, error) {
	f := signUpFile{Prefix: "workspace_", Most: 100, Daily: 20, Each: 3}
	if e := configError(file, &f); e != nil {
		return nil, e
	}
	d := deployment{Accounts: true, DatabaseEnv: f.DatabaseEnv, Dir: f.Workspace.Dir, AppPrefix: f.Workspace.AppPrefix, MailFile: f.Workspace.MailFile, MarketFile: f.MarketFile, MaxResidentRows: f.Workspace.MaxResidentRows, KeepRows: f.Workspace.KeepRows, StrictText: f.Workspace.StrictText}
	o, e := d.options(false)
	if e != nil {
		return nil, fmt.Errorf("signing up needs a directory, a database and a way to send email: %w", e)
	}
	words := f.Reserved
	for host, d := range taken {
		if word, ok := strings.CutSuffix(host, "."+f.Domain); ok {
			words = append(words, word)
		}
		if strings.HasPrefix(d.Tenant, "signup_") {
			return nil, fmt.Errorf("the tenant %s has a name that belongs to workspaces from the sign-up", d.Tenant)
		}
	}
	h, e := bk.OpenHall(bk.HallOptions{Workspace: o, DatabaseURL: o.DatabaseURL, Prefix: f.Prefix, Directory: f.Directory, Address: f.Address, Domain: f.Domain, Most: f.Most, Daily: f.Daily, Each: f.Each, Reserved: words, Idle: idle})
	if e != nil {
		return nil, e
	}
	if _, ok := taken[h.Host()]; ok {
		h.Close()
		return nil, fmt.Errorf("%s belongs to a tenant already", h.Host())
	}
	return h, nil
}

// workspacesCommand lists the workspaces that people made, and turns one off
// and on.
func workspacesCommand(args []string, out, wrong io.Writer) int {
	set := flag.NewFlagSet("workspaces", flag.ContinueOnError)
	set.SetOutput(wrong)
	file := set.String("signup", os.Getenv("BINNENKERN_SIGNUP"), "settings of the sign-up")
	set.Usage = func() {
		fmt.Fprintln(wrong, "Usage: binnenkern workspaces -signup FILE [stop WORD | start WORD | retry WORD]")
	}
	if set.Parse(args) != nil {
		return 2
	}
	rest := set.Args()
	if *file == "" || len(rest) != 0 && len(rest) != 2 {
		set.Usage()
		return 2
	}
	h, e := openHall(*file, nil, true)
	if e != nil {
		fmt.Fprintln(wrong, e)
		return 1
	}
	defer h.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if len(rest) == 2 {
		if e = h.Turn(ctx, rest[1], rest[0], "command"); e != nil {
			fmt.Fprintln(wrong, e)
			return 1
		}
	}
	list := []bk.Workspace{}
	for _, w := range h.List(ctx) {
		list = append(list, w)
	}
	slices.SortFunc(list, func(x, y bk.Workspace) int { return x.Created.Compare(y.Created) })
	t := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(t, "WORD\tSTATUS\tMADE\tCOMPANY\tPERSON\tDATABASE\tPROBLEM")
	for _, w := range list {
		fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", w.Word, w.Status, w.Created.Format(time.DateOnly), w.Company, w.Login, w.Database, w.Problem)
	}
	t.Flush()
	return 0
}

// besideHall sends whoever wants to sign up to the hall, and everybody else to
// the workspaces.
func besideHall(h *bk.Hall, next http.Handler) http.Handler {
	door := h.Handler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.ToLower(strings.Split(r.Host, ":")[0]) == h.Host() {
			door.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func stoppedPage(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusForbidden)
	fmt.Fprint(w, `<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>This workspace is stopped</title><main><h1>This workspace is stopped</h1><p>Everything in it is kept. Ask whoever runs this service.</p></main></html>`)
}

func mustHall(file string, taken map[string]deployment) *bk.Hall {
	h, e := openHall(file, taken, false)
	if e != nil {
		log.Fatal(e)
	}
	return h
}
