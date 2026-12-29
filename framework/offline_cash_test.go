package binnenkern

import "testing"

// What stays in the drawer is the cash less the change, whatever else was paid.
func TestOfflineCash(t *testing.T) {
	o := Offline{Payments: &OfflinePayments{Cash: "way_cash"}}
	paid := func(cash bool, amount float64) offlinePaid {
		return offlinePaid{offlineWay{Keeps: Row{"way_cash": cash}}, amount}
	}
	for _, x := range []struct {
		total float64
		paid  []offlinePaid
		want  float64
	}{
		{40, []offlinePaid{paid(true, 50)}, 40},
		{40, []offlinePaid{paid(false, 40)}, 0},
		{40, []offlinePaid{paid(false, 25.5), paid(true, 20)}, 14.5},
		{40, []offlinePaid{paid(true, 10), paid(false, 30)}, 10},
	} {
		if got := (offlineSold{Total: x.total, Payments: x.paid}).cash(o); got != x.want {
			t.Errorf("%v of %v leaves %v in the drawer, not %v", x.paid, x.total, got, x.want)
		}
	}
}
