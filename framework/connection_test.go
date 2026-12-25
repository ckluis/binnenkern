package binnenkern

import (
	"os"
	"testing"
)

func TestConnectionSettings(t *testing.T) {
	url := os.Getenv("BK_TALK_TEST_DATABASE")
	if url == "" {
		t.Skip("needs BK_TALK_TEST_DATABASE")
	}
	db, e := openPostgres(url)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	for name, want := range map[string]string{"plan_cache_mode": "force_custom_plan", "jit": "off"} {
		var got string
		if e = db.QueryRow("SELECT current_setting($1)", name).Scan(&got); e != nil || got != want {
			t.Error(name, got, e)
		}
	}
}
