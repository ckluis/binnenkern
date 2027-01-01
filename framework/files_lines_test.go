package binnenkern

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A line of a document has files of its own, such as a photo with one check.
// They are as private as the document, and stay with it when the line goes.
func TestFilesOfALine(t *testing.T) {
	o := Options{Dir: corresponding(t, nil), DatabaseURL: os.Getenv("BK_FILES_TEST_DATABASE")}
	if o.DatabaseURL == "" {
		o.File = filepath.Join(t.TempDir(), "state.json")
	}
	d := startCorrespondence(t, o)
	line := func(order int) int {
		t.Helper()
		rows := d.a.lineRows(d.a.state, "order_lines", order)
		if len(rows) != 1 {
			t.Fatal(rows)
		}
		return num(rows[0]["id"])
	}
	about := fmt.Sprintf("order_lines/%d", line(2))
	holds(t, d.upload("ben", about, 200, "crack.png", smallPicture), `"about":"`+about+`"`, `"shown":"image"`)
	holds(t, d.get("ben", "/api/attachments?about="+about, 200), "crack.png")
	lacks(t, d.get("ben", "/api/attachments?about=orders/2", 200), "crack.png")
	d.get("ben", "/attachment/1", 200)

	// Ada sells too, and this is an order of Ben. The bookkeeper has no orders.
	for _, who := range []string{"ada", "books"} {
		d.get(who, "/attachment/1", 404)
		d.get(who, "/api/attachments?about="+about, 404)
		d.upload(who, about, 404, "a.txt", "a")
		d.form(who, "/api/attachments", 404, "do", "remove", "id", "1")
	}
	d.upload("ben", "order_lines/99", 404, "a.txt", "a")

	// The line is replaced by another. Its photo moves to the order.
	change := func(lines string) {
		t.Helper()
		d.send("admin", "PATCH", "/api/orders/2", "application/json", strings.NewReader(fmt.Sprintf(`{"sor_version":%d,"order_lines":[%s]}`, num(d.a.state.find("orders", 2)["version"]), lines)), 200)
	}
	change(fmt.Sprintf(`{"sol_id":%d,"sol_quantity":2}`, line(2)))
	holds(t, d.get("ben", "/api/attachments?about="+about, 200), "crack.png")
	change(`{"sol_prd_fk":2,"sol_quantity":1,"sol_price":60}`)
	d.get("ben", "/api/attachments?about="+about, 404)
	holds(t, d.get("ben", "/api/attachments?about=orders/2", 200), "crack.png")
	d.get("ben", "/attachment/1", 200)
	d.get("ada", "/attachment/1", 404)

	// When an order is forgotten, so is what was with its lines.
	about = fmt.Sprintf("order_lines/%d", line(2))
	d.upload("ben", about, 200, "dent.png", smallPicture)
	s := d.a.state.clone()
	d.a.forget(&s, "orders", 2)
	if e := d.a.commit(s); e != nil {
		t.Fatal(e)
	}
	for _, path := range []string{"/attachment/1", "/attachment/2"} {
		d.get("ben", path, 404)
	}
	if stored, _ := filepath.Glob(filepath.Join(d.a.fileDir(), "??", "*")); len(stored) != 0 {
		t.Fatal(stored)
	}
}
