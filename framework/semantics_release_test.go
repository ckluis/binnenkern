package binnenkern

import "testing"

func TestReleaseSemantics(t *testing.T) {
	a, e := Open(Options{Dir: "../apps/fieldwork", CheckOnly: true})
	if e != nil {
		t.Fatal(e)
	}
	if a.replay("negative", Check{Question: "win a deal", Role: "rep", Expect: "available", Forbid: "act_win_deal"}).Pass {
		t.Fatal("accepted forbidden tool")
	}
	if a.replay("negative", Check{Question: "inspect deal 100", Role: "rep", Expect: "available", Forbid: "act_win_deal"}).Pass {
		t.Fatal("ignored record operations")
	}
	a.config.FiscalStart = 4
	a.config.TimeZone = "America/New_York"
	for timestamp, want := range map[string]string{"2026-04-01T01:00:00Z": "2025-Q4", "2026-04-01": "2026-Q1", "2026-04-01T04:00:00Z": "2026-Q1", "2026-07-01": "2026-Q2"} {
		if got := a.periodOf(timestamp); got != want {
			t.Errorf("%s got %s expected %s", timestamp, got, want)
		}
	}
	if e := a.validateSemantics(); e != nil {
		t.Fatal(e)
	}
	a.config.Presentation["contacts"] = Presentation{Title: "con_name"}
	if a.validateSemantics() == nil {
		t.Fatal("protected title")
	}
	delete(a.config.Presentation, "contacts")
	a.config.Quality["invalid"] = Quality{Resource: "opportunities", Scope: "risk", Severity: "critical", Remedy: "fix", Owner: "absent", Label: "invalid"}
	if a.validateSemantics() == nil {
		t.Fatal("missing owner")
	}
}
func TestDecimalReporting(t *testing.T) {
	var a, b bucket
	a.cents.SetInt64(301)
	a.hundredths.SetInt64(15050)
	b.rawTotal = "3.010000"
	b.rawWeighted = "1.50500"
	a.finalizeMoney(false, "USD")
	b.finalizeMoney(true, "USD")
	if a.ExactTotal != "3.01" || a.ExactWeighted != "1.5050" || a.ExactTotal != b.ExactTotal || a.ExactWeighted != b.ExactWeighted {
		t.Fatal(a, b)
	}
}

func TestAdvertisedTopics(t *testing.T) {
	for _, app := range []string{"fieldwork", "dispatch", "reading"} {
		a, e := Open(Options{Dir: "../apps/" + app, CheckOnly: true})
		if e != nil {
			t.Fatal(e)
		}
		roles := []string{"admin"}
		for role := range a.config.Policies {
			roles = append(roles, role)
		}
		for _, role := range roles {
			who := a.as(Identity{Role: role, User: a.config.DefaultUser})
			for _, topic := range who.topics("") {
				for _, term := range topic.Terms {
					res := who.ask(role == "admin", "", term)
					got, _ := res["topics"].([]Topic)
					if len(got) != 1 || got[0].Title != topic.Title || topic.Clarify != (res["status"] == "ambiguous") {
						t.Errorf("%s %s %q -> %v (%d), expected %s", app, role, term, res["status"], len(got), topic.Title)
					}
				}
			}
		}
	}
}
