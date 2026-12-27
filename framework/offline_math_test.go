package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// The browser and the server have to agree to the last cent, also where a
// result lies exactly between two. The same random documents go to both.
func TestOfflineSums(t *testing.T) {
	node, e := exec.LookPath("node")
	if e != nil {
		t.Skip("node is not installed")
	}
	// A total with every kind of arithmetic there is.
	x := opensStall(t,
		`"formula":"sln_amount * sln_rate / 100"`, `"formula":"max(min(sln_amount * sln_rate / 100, sln_amount), ratio(sln_rate, sln_off) - 100) + up(sln_units / 7) * 0.005 - up(sln_units / 7) * 0.005"`,
		`"formula":"sum(sln_amount) + sum(sln_tax)"`, `"formula":"sum(sln_amount) + sum(sln_tax) + highest(sln_price) - highest(sln_price)"`)
	list := x.list("bo")
	random := rand.New(rand.NewSource(7))
	type doc struct {
		Values map[string]any              `json:"values"`
		Lines  map[string][]map[string]any `json:"lines"`
	}
	var docs []doc
	var asked []string
	tea := list["items"].([]any)[0].(map[string]any)["prices"].([]any)
	for i := 0; i < 400; i++ {
		d := doc{map[string]any{}, map[string][]map[string]any{"sale_lines": {}, "sale_pays": {}}}
		in := map[string]any{"_resource": "sales", "sal_dsk_fk": 1}
		if off := random.Intn(900); off%3 == 0 {
			d.Values["sal_off"] = float64(off) / 100
			in["sal_off"] = d.Values["sal_off"]
		}
		var lines []any
		for n := 1 + random.Intn(4); n > 0; n-- {
			many := float64(1+random.Intn(3000)) / []float64{1, 10, 100, 1000}[random.Intn(4)]
			// A price for one piece counts below twelve.
			var price map[string]any
			for _, p := range tea {
				if y := p.(map[string]any); y["unit"] == 0.0 && y["from"].(float64) <= many {
					price = y["keeps"].(map[string]any)
				}
			}
			row, line := map[string]any{"sln_count": many}, map[string]any{"sln_god_fk": 1, "sln_count": many}
			for k, v := range price {
				row[k] = v
			}
			if random.Intn(2) == 0 {
				off := float64(random.Intn(1000)) / 100
				row["sln_off"], line["sln_off"] = off, off
			}
			d.Lines["sale_lines"], lines = append(d.Lines["sale_lines"], row), append(lines, line)
		}
		in["sale_lines"] = lines
		docs = append(docs, d)
		raw, _ := json.Marshal(in)
		asked = append(asked, string(raw))
	}
	dir := t.TempDir()
	raw, _ := json.Marshal(map[string]any{"form": list["form"], "docs": docs})
	if e := os.WriteFile(filepath.Join(dir, "in.json"), raw, 0600); e != nil {
		t.Fatal(e)
	}
	script, e := os.ReadFile("offline_math.js")
	if e != nil {
		t.Fatal(e)
	}
	run := string(script) + `
const {form,docs}=JSON.parse(require('fs').readFileSync(process.argv[2]))
console.log(JSON.stringify(docs.map(d=>workOut(form,d))))`
	if e := os.WriteFile(filepath.Join(dir, "run.js"), []byte(run), 0600); e != nil {
		t.Fatal(e)
	}
	out, e := exec.Command(node, filepath.Join(dir, "run.js"), filepath.Join(dir, "in.json")).CombinedOutput()
	if e != nil {
		t.Fatal(e, string(out))
	}
	var got []struct {
		Values  map[string]any              `json:"values"`
		Lines   map[string][]map[string]any `json:"lines"`
		Problem any                         `json:"problem"`
	}
	if e := json.Unmarshal(out, &got); e != nil || len(got) != len(docs) {
		t.Fatal(e, string(out[:min(len(out), 300)]))
	}
	x.token = "ada"
	for i, body := range asked {
		var in map[string]any
		json.Unmarshal([]byte(body), &in)
		delete(in, "_resource")
		raw, _ := json.Marshal(in)
		var saved map[string]any
		// The desk only allows ten percent, and there are a hundred bags.
		if i == 0 {
			x.change("goods/1", "god", `"god_had":100000000`)
		}
		if e := json.Unmarshal([]byte(x.do("POST", "/api/sales", string(raw), 200)), &saved); e != nil {
			t.Fatal(e)
		}
		if got[i].Problem != "" {
			t.Fatal(body, got[i].Problem)
		}
		if fmt.Sprint(saved["sal_amount"]) != fmt.Sprint(got[i].Values["sal_amount"]) {
			t.Fatalf("%s: the server says %v and the browser %v", body, saved["sal_amount"], got[i].Values["sal_amount"])
		}
	}
}
