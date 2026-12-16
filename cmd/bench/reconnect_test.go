package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReconnectRequiresMatchingFirewallEvidence(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "firewall.txt")
	trial := trial{Mode: "blocker", Monitors: []string{"ebpf_monitors.network_antirecon"}}
	result := &reconnect{Source: "172.30.1.20", ControlConnected: true}
	for _, line := range []struct{ rule, want string }{
		{"1 60 DROP 0 -- * * 172.30.1.20 0.0.0.0/0", "valid"},
		{"1 60 REJECT 0 -- * * 172.30.1.20/32 0.0.0.0/0", "valid"},
		{"0 0 DROP 0 -- * * 172.30.1.20 0.0.0.0/0", "invalid"},
		{"1 60 DROP 0 -- * * 172.30.1.21 0.0.0.0/0", "invalid"},
	} {
		if err := os.WriteFile(path, []byte(line.rule+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
		got, err := checkReconnect(dir, trial, result)
		if err != nil || got.State != line.want {
			t.Fatalf("rule %q yielded %v, %v; want %s", line.rule, got, err, line.want)
		}
	}
	result.Connected = true
	if got, err := checkReconnect(dir, trial, result); err != nil || got.State != "failed" {
		t.Fatalf("blocker allowed a repeat connection: %v, %v", got, err)
	}
	trial.Mode = "logger"
	if got, err := checkReconnect(dir, trial, result); err != nil || got.State != "valid" {
		t.Fatalf("logger reconnect yielded %v, %v", got, err)
	}
	result.ControlConnected = false
	if got, err := checkReconnect(dir, trial, result); err != nil || got.State != "invalid" {
		t.Fatalf("unreachable control yielded %v, %v", got, err)
	}
}
