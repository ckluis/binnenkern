package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	bk "github.com/ckluis/binnenkern/framework"
	"io"
	"io/fs"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// rightsCommand prints what each role may do, or compares it with a saved list.
func rightsCommand(args []string, out, problems io.Writer) int {
	f := flag.NewFlagSet("rights", flag.ContinueOnError)
	f.SetOutput(problems)
	dir := f.String("app", "", "application directory")
	compare := f.String("compare", "", "a saved list to compare with, exit 1 when it differs")
	save := f.String("save", "", "write the list to this file")
	if e := f.Parse(args); e != nil {
		return 2
	}
	if *dir == "" || f.NArg() > 0 || *compare != "" && *save != "" {
		fmt.Fprintln(problems, "usage: binnenkern rights -app DIRECTORY [-compare FILE | -save FILE]")
		return 2
	}
	app, e := bk.Open(bk.Options{Dir: *dir, CheckOnly: true, Operations: sampleOperations()})
	if e != nil {
		fmt.Fprintln(problems, e)
		return 2
	}
	defer app.Close()
	if *compare != "" {
		file, e := os.Open(*compare)
		if e != nil {
			fmt.Fprintln(problems, e)
			return 2
		}
		defer file.Close()
		changes, e := app.CompareRights(file)
		if e != nil {
			fmt.Fprintln(problems, e)
			return 2
		}
		for _, line := range changes {
			fmt.Fprintln(out, line)
		}
		if len(changes) > 0 {
			return 1
		}
		return 0
	}
	text := strings.Join(app.Rights(), "\n") + "\n"
	if *save != "" {
		if e := os.WriteFile(*save, []byte(text), 0644); e != nil {
			fmt.Fprintln(problems, e)
			return 2
		}
		return 0
	}
	io.WriteString(out, text)
	return 0
}

// mistakesCommand makes one deliberate mistake at a time in a copy of the rules
// and reports which ones neither the framework, nor the saved list of rights,
// nor the given command notices.
func mistakesCommand(args []string, out, problems io.Writer) int {
	f := flag.NewFlagSet("mistakes", flag.ContinueOnError)
	f.SetOutput(problems)
	dir := f.String("app", "", "application directory, inside the project the command runs in")
	since := f.String("since", "", "an earlier app.json, to try only the rules that changed since")
	rights := f.String("rights", "", "the saved list of rights, which counts as a check")
	only := f.String("only", "", "only the mistakes whose kind or name matches this regular expression")
	sample := f.Int("sample", 0, "try this many, picked in the same way every time")
	workers := f.Int("workers", 2, "how many to try at the same time")
	limit := f.Duration("limit", 10*time.Minute, "how long one run of the command may take")
	list := f.Bool("list", false, "name the mistakes and try none")
	if e := f.Parse(args); e != nil {
		return 2
	}
	fail := func(e error) int { fmt.Fprintln(problems, e); return 2 }
	if *dir == "" || *workers < 1 || *sample < 0 || *limit <= 0 {
		return fail(errors.New("usage: binnenkern mistakes -app DIRECTORY [-since FILE] [-rights FILE] [-only PATTERN] [-sample N] [-- COMMAND]"))
	}
	var before []byte
	if *since != "" {
		var e error
		if before, e = os.ReadFile(*since); e != nil {
			return fail(e)
		}
	}
	all, e := bk.Mistakes(*dir, before)
	if e != nil {
		return fail(e)
	}
	wanted, e := regexp.Compile(*only)
	if e != nil {
		return fail(e)
	}
	all = slices.DeleteFunc(all, func(m bk.Mistake) bool { return !wanted.MatchString(m.Kind + ": " + m.Name) })
	if *sample > 0 && len(all) > *sample {
		picked := rand.New(rand.NewSource(1)).Perm(len(all))[:*sample]
		slices.Sort(picked)
		var some []bk.Mistake
		for _, i := range picked {
			some = append(some, all[i])
		}
		all = some
	}
	if *list {
		for _, m := range all {
			fmt.Fprintf(out, "%s: %s\n", m.Kind, m.Name)
		}
		return 0
	}
	project, e := filepath.Abs(filepath.Dir(filepath.Clean(*dir)))
	if e != nil {
		return fail(e)
	}
	full, e := filepath.Abs(*dir)
	if e != nil {
		return fail(e)
	}
	try := trial{app: filepath.Base(full), command: f.Args(), limit: *limit}
	if *rights != "" {
		if try.rights, e = os.ReadFile(*rights); e != nil {
			return fail(e)
		}
	}
	// A command that is a file is found from here, and runs in the copy.
	if len(try.command) > 0 {
		if try.command[0], e = exec.LookPath(try.command[0]); e != nil {
			return fail(e)
		}
		if try.command[0], e = filepath.Abs(try.command[0]); e != nil {
			return fail(e)
		}
	}
	root, e := os.MkdirTemp("", "binnenkern-mistakes-")
	if e != nil {
		return fail(e)
	}
	defer os.RemoveAll(root)
	noticed := make([]string, len(all))
	queue := make(chan int)
	var group sync.WaitGroup
	var mu sync.Mutex
	var broken error
	for n := range min(*workers, max(1, len(all))) {
		copied := filepath.Join(root, fmt.Sprint(n))
		if e = copyProject(copied, project); e != nil {
			return fail(e)
		}
		if n == 0 {
			// Without a mistake everything has to pass, or the result says nothing.
			if by, e := try.run(copied, nil); e != nil || by != "" {
				return fail(fmt.Errorf("without a mistake this is noticed already: %s %v", by, e))
			}
		}
		group.Add(1)
		go func() {
			defer group.Done()
			for i := range queue {
				text, e := all[i].Rules()
				by := ""
				if e == nil {
					by, e = try.run(copied, text)
				}
				mu.Lock()
				noticed[i] = by
				if e != nil {
					broken = e
				}
				if by == "" {
					fmt.Fprintf(out, "missed  %s: %s\n", all[i].Kind, all[i].Name)
				}
				mu.Unlock()
			}
		}()
	}
	for i := range all {
		queue <- i
	}
	close(queue)
	group.Wait()
	if broken != nil {
		return fail(broken)
	}
	kinds := map[string]map[string]int{}
	missed := 0
	for i, by := range noticed {
		if by == "" {
			by = "missed"
			missed++
		}
		if kinds[all[i].Kind] == nil {
			kinds[all[i].Kind] = map[string]int{}
		}
		kinds[all[i].Kind][by]++
	}
	json.NewEncoder(out).Encode(map[string]any{"tried": len(all), "missed": missed, "noticed": kinds})
	if missed > 0 {
		return 1
	}
	return 0
}

type trial struct {
	app     string
	rights  []byte
	command []string
	limit   time.Duration
}

// run tells what notices the rules, if anything does.
func (t trial) run(project string, rules []byte) (string, error) {
	dir := filepath.Join(project, t.app)
	if rules != nil {
		if e := os.WriteFile(filepath.Join(dir, "app.json"), rules, 0600); e != nil {
			return "", e
		}
	}
	app, e := bk.Open(bk.Options{Dir: dir, CheckOnly: true, Operations: sampleOperations()})
	if e != nil {
		return "refused at the start", nil
	}
	changes := []string{}
	if t.rights != nil {
		changes, e = app.CompareRights(strings.NewReader(string(t.rights)))
	}
	app.Close()
	if e != nil {
		return "", e
	}
	if len(changes) > 0 {
		return "seen in the list of rights", nil
	}
	if len(t.command) == 0 {
		return "", nil
	}
	ctx, stop := context.WithTimeout(context.Background(), t.limit)
	defer stop()
	run := exec.CommandContext(ctx, t.command[0], t.command[1:]...)
	run.Dir = project
	run.WaitDelay = 5 * time.Second
	// Wrong rules must never meet real records.
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "BINNENKERN_") {
			run.Env = append(run.Env, v)
		}
	}
	e = run.Run()
	var failed *exec.ExitError
	if ctx.Err() != nil {
		return "ran out of time", nil
	}
	if errors.As(e, &failed) {
		return "failed the command", nil
	}
	return "", e
}

// copyProject copies the files of a project without its hidden ones, such as
// local data and history.
func copyProject(to, from string) error {
	return filepath.WalkDir(from, func(path string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		name, e := filepath.Rel(from, path)
		if e != nil {
			return e
		}
		if name != "." && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(to, name), 0700)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		data, e := os.ReadFile(path)
		if e != nil {
			return e
		}
		info, e := d.Info()
		if e != nil {
			return e
		}
		return os.WriteFile(filepath.Join(to, name), data, info.Mode().Perm()|0600)
	})
}
