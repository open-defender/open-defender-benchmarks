package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChartsFromSummaryOnly(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "summary.csv")
	data := "status,mode,profile,load,target_cpu_pct,service_ram_mib\nvalid,,off,medium,0,\ninvalid,logger,ignore,high,99,77\nvalid,blocker,</script>,medium,21.5,50\n"
	rows, err := readResults(strings.NewReader(data))
	if err != nil || len(rows) != 2 || rows[0].Values[1] != nil || *rows[0].Values[2] != 0 || *rows[1].Values[1] != 50 {
		t.Fatal(rows, err)
	}
	if err := os.WriteFile(input, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	for _, src := range []string{input, dir} {
		if err := dashboard(src); err != nil {
			t.Fatal(err)
		}
		page, err := os.ReadFile(filepath.Join(dir, "load.html"))
		if err != nil || strings.Count(string(page), "</script>") != 1 || !strings.Contains(string(page), "21.5") {
			t.Fatal("unexpected dashboard", err)
		}
	}
	if _, err := readResults(strings.NewReader(strings.Replace(data, "21.5", "NaN", 1))); err == nil {
		t.Fatal("invalid CPU accepted")
	}
}
