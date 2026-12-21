package binnenkern

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestPublicDeliveryStatus(t *testing.T) {
	keys := []string{"north", "south", "east", "west", "central"}
	reports := map[string]*TenantReport{}
	directory := map[string]string{}
	for _, k := range keys {
		reports[k] = &TenantReport{}
		directory[k] = k + ".test"
	}
	if deliveryStatus(keys, reports, nil) != "No delivery issues reported" {
		t.Fatal("fresh cohort")
	}
	reports["north"].Dead = 1
	if deliveryStatus(keys, reports, nil) != "Delivery issues reported" {
		t.Fatal("failed delivery")
	}
	reports["central"].Stale = true
	if deliveryStatus(keys, reports, nil) != "Status unavailable" {
		t.Fatal("stale")
	}
	d := OperatorDirectory{Portfolio: &Portfolio{}, PublicStatus: map[string][]string{"orders": keys[:4]}}
	if _, err := d.statusPages(directory); err == nil {
		t.Fatal("small cohort")
	}
	d.PublicStatus["orders"] = keys
	d.PublicStatus["orders"][4] = "north"
	if _, err := d.statusPages(directory); err == nil {
		t.Fatal("duplicate")
	}
}
func TestCaseTemplate(t *testing.T) {
	var b strings.Builder
	if err := operatorPageTemplate.Execute(&b, operatorPage{Record: &SupportRecord{Until: time.Now(), Frames: []CaseFrame{{Frame: Frame{Kind: "click", Boxes: [][]int{{2, 10, 20, 30, 40}}}}}}}); err != nil || !strings.Contains(b.String(), `width="30"`) {
		t.Fatal(err, b.String())
	}
}

func TestPublicPortfolioProjection(t *testing.T) {
	dsn := os.Getenv("BK_HUB")
	if dsn == "" {
		t.Skip("use tests/foundry.sh")
	}
	hub, e := OpenPortfolio(t.Context(), dsn, time.Minute)
	if e != nil {
		t.Fatal(e)
	}
	defer hub.Close()
	keys := []string{"sample1", "sample2", "sample3", "sample4", "sample5"}
	hosts := map[string]string{}
	for _, key := range keys {
		hosts[key+".test"] = key
		if err := hub.publish(t.Context(), &TenantReport{Tenant: key, Application: "confidential", At: time.Now(), MRR: 198765}); err != nil {
			t.Fatal(err)
		}
	}
	dir := OperatorDirectory{Host: "desk.test", Portfolio: hub, PublicStatus: map[string][]string{"delivery": keys}, Users: []Operator{{Login: "ops", Secret: strings.Repeat("x", 32), Role: "operations", Tenants: keys}}}
	run := func(want string) {
		handler, e := OperatorFleet(http.NotFoundHandler(), hosts, dir)
		if e != nil {
			t.Fatal(e)
		}
		for n := 0; n <= 120; n++ {
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, httptest.NewRequest("GET", "https://desk.test/status/delivery", nil))
			s := w.Body.String()
			if n == 120 {
				if w.Code != 429 {
					t.Fatal("rate cap")
				}
				continue
			}
			if w.Code != 200 || !strings.Contains(s, want) || strings.Contains(s, "sample1") || strings.Contains(s, "198765") || strings.Contains(s, "confidential") {
				t.Fatal(w.Code, s)
			}
		}
	}
	run("No delivery issues reported")
	if _, e = hub.db.Exec("UPDATE bk_hub.tenant_tnt SET observed=now()-interval '1 hour' WHERE tenant='sample5'"); e != nil {
		t.Fatal(e)
	}
	run("Status unavailable")
}
