package main

import (
	"flag"
	"fmt"
	bk "github.com/ckluis/binnenkern/framework"
	"io"
	"os"
	"strings"
)

// apiCommand prints what programs can ask of an application, or tells what a
// change does to those that were written for a saved list.
func apiCommand(args []string, out, problems io.Writer) int {
	f := flag.NewFlagSet("api", flag.ContinueOnError)
	f.SetOutput(problems)
	dir := f.String("app", "", "application directory")
	compare := f.String("compare", "", "a saved list to compare with, exit 1 when a program written for it can break")
	save := f.String("save", "", "write the list to this file")
	if e := f.Parse(args); e != nil {
		return 2
	}
	if *dir == "" || f.NArg() > 0 || *compare != "" && *save != "" {
		fmt.Fprintln(problems, "usage: binnenkern api -app DIRECTORY [-compare FILE | -save FILE]")
		return 2
	}
	fail := func(e error) int { fmt.Fprintln(problems, e); return 2 }
	app, e := bk.Open(bk.Options{Dir: *dir, CheckOnly: true, Operations: sampleOperations()})
	if e != nil {
		return fail(e)
	}
	defer app.Close()
	if *compare == "" {
		text := strings.Join(app.API(), "\n") + "\n"
		if *save != "" {
			if e := os.WriteFile(*save, []byte(text), 0644); e != nil {
				return fail(e)
			}
			return 0
		}
		io.WriteString(out, text)
		return 0
	}
	file, e := os.Open(*compare)
	if e != nil {
		return fail(e)
	}
	defer file.Close()
	x, e := app.CompareAPI(file)
	if e != nil {
		return fail(e)
	}
	for _, line := range x.Breaks {
		fmt.Fprintln(out, "breaks  "+line)
	}
	for _, line := range x.Retired {
		fmt.Fprintln(out, "retired "+line)
	}
	for _, line := range x.Added {
		fmt.Fprintln(out, "fine    "+line)
	}
	if len(x.Breaks) > 0 {
		return 1
	}
	if len(x.Retired)+len(x.Added) > 0 {
		fmt.Fprintln(problems, "Nothing breaks. Save the list again, so that what is new counts from now on.")
	}
	return 0
}
