package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	bk "github.com/ckluis/binnenkern/framework"
)

const (
	// Mail servers know these codes. They return a refused email to its sender
	// and try again later with one that could not be handed over.
	mailRefused = 65
	mailLater   = 75

	largestMail = 30 << 20
)

const receiveUsage = `Usage: binnenkern receive [-server URL] < email

Hands an email from the mail server to a running application. Use it as the
command of an address, such as this line in /etc/aliases:

  support: "|/usr/local/bin/binnenkern receive -server http://127.0.0.1:8181"

BINNENKERN_MAIL names the mail settings with the "incoming" secret.`

// receiveCommand passes one email on. It returns the exit code.
func receiveCommand(args []string, in io.Reader, out io.Writer) int {
	set := flag.NewFlagSet("receive", flag.ContinueOnError)
	set.SetOutput(out)
	set.Usage = func() { fmt.Fprintln(out, receiveUsage) }
	server := set.String("server", cmp.Or(os.Getenv("BINNENKERN_URL"), "http://127.0.0.1:8181"), "running application URL")
	settings := set.String("mail", os.Getenv("BINNENKERN_MAIL"), "mail settings")
	if e := set.Parse(args); errors.Is(e, flag.ErrHelp) {
		return 0
	} else if e != nil {
		return mailLater
	}
	code, e := passOn(*server, *settings, in)
	if e != nil {
		fmt.Fprintln(out, e)
	}
	return code
}

func passOn(server, settings string, in io.Reader) (int, error) {
	var mailer bk.Mailer
	raw, e := os.ReadFile(settings)
	if e == nil {
		e = json.Unmarshal(raw, &mailer)
	}
	if e != nil || mailer.Incoming == "" {
		return mailLater, fmt.Errorf("the mail settings %q have no incoming secret", settings)
	}
	u, e := url.Parse(server)
	if e != nil || u.Host == "" || u.Scheme != "https" && !(u.Scheme == "http" && nearby(u.Hostname())) {
		return mailLater, fmt.Errorf("%q is no address of an application. It needs https, except on this computer", server)
	}
	body, e := io.ReadAll(io.LimitReader(in, largestMail+1))
	if e != nil {
		return mailLater, e
	}
	if len(body) > largestMail {
		return mailRefused, errors.New("the email is too large")
	}
	r, e := http.NewRequest("POST", strings.TrimSuffix(u.String(), "/")+"/api/mail/incoming", bytes.NewReader(body))
	if e != nil {
		return mailLater, e
	}
	stamp, signature := bk.Sign(mailer.Incoming, body, time.Now())
	r.Header.Set("Content-Type", "message/rfc822")
	r.Header.Set("X-BK-Time", stamp)
	r.Header.Set("X-BK-Signature", signature)
	client := http.Client{Timeout: time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	w, e := client.Do(r)
	if e != nil {
		return mailLater, e
	}
	defer w.Body.Close()
	text, _ := io.ReadAll(io.LimitReader(w.Body, 1<<10))
	switch w.StatusCode {
	case 200:
		return 0, nil
	case 413, 422:
		return mailRefused, errors.New(strings.TrimSpace(string(text)))
	}
	return mailLater, fmt.Errorf("the application answered %d: %s", w.StatusCode, strings.TrimSpace(string(text)))
}

func nearby(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}
