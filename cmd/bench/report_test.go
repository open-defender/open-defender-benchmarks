package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPairedReport(t *testing.T) {
	dir := t.TempDir()
	m := manifest{Suite: "smoke", Trials: []trial{
		{Profile: "off", Load: "medium", Repetition: 1},
		{Profile: "ssh", Mode: "logger", Load: "medium", Repetition: 1},
		{Profile: "ssh", Mode: "blocker", Load: "medium", Repetition: 1},
	}}
	if err := writeJSON(filepath.Join(dir, "manifest.json"), m); err != nil {
		t.Fatal(err)
	}
	for i, run := range []struct{ folder, last string }{
		{"001", "1,20,100,1024,,"},
		{"002", "1,40,100,3072,10000,2097152"},
		{"003", "1,30,100,2048,5000,1048576"},
	} {
		path := filepath.Join(dir, "runs", run.folder, "attempt-001")
		if err := os.MkdirAll(path, 0755); err != nil {
			t.Fatal(err)
		}
		if err := writeJSON(filepath.Join(path, "status.json"), status{"valid", ""}); err != nil {
			t.Fatal(err)
		}
		first := "0,0,0,0,0,0"
		if i == 0 {
			first = "0,0,0,0,,"
		}
		csv := "elapsed_s,busy_ticks,total_ticks,ram_kib,usage_usec,memory_bytes\n" + first + "\n" + run.last
		if err := os.WriteFile(filepath.Join(path, "target-metrics.csv"), []byte(csv), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := report(dir); err != nil {
		t.Fatal(err)
	}
	output, err := os.ReadFile(filepath.Join(dir, "summary.csv"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(output), ",10.000,0.500,-10.000,-0.500,") {
		t.Fatalf("missing paired measurements:\n%s", output)
	}
}
