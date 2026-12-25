package main

import (
	"flag"
	"fmt"
	"io"

	bk "github.com/ckluis/binnenkern/framework"
)

// wordsCommand checks the translations of an application.
func wordsCommand(args []string, out, problems io.Writer) int {
	f := flag.NewFlagSet("words", flag.ContinueOnError)
	f.SetOutput(problems)
	dir := f.String("app", "", "application directory")
	lang := f.String("language", "", "a language such as nl. Without it, every text of the application is listed in English")
	save := f.Bool("save", false, "add the missing texts to languages/LANGUAGE.json with an empty translation")
	if e := f.Parse(args); e != nil {
		return 2
	}
	if *dir == "" || f.NArg() > 0 || *save && *lang == "" {
		fmt.Fprintln(problems, "usage: binnenkern words -app DIRECTORY [-language LANGUAGE [-save]]")
		return 2
	}
	app, e := bk.Open(bk.Options{Dir: *dir, CheckOnly: true, Operations: sampleOperations()})
	if e != nil {
		fmt.Fprintln(problems, e)
		return 2
	}
	defer app.Close()
	if *lang == "" {
		for _, s := range app.Words() {
			fmt.Fprintf(out, "%q\n", s)
		}
		return 0
	}
	missing, unused := app.Untranslated(*lang)
	if *save {
		if e := app.AddUntranslated(*lang); e != nil {
			fmt.Fprintln(problems, e)
			return 2
		}
	}
	for _, s := range missing {
		fmt.Fprintf(out, "missing %q\n", s)
	}
	for _, s := range unused {
		fmt.Fprintf(out, "unused %q\n", s)
	}
	fmt.Fprintf(problems, "%d texts, %d without a translation, %d unused\n", len(app.Words()), len(missing), len(unused))
	if len(missing) > 0 {
		return 1
	}
	return 0
}
