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

func TestXDPReconnectRequiresAttachmentAndBan(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "xdp-evidence.json")
	trial := trial{Mode: "blocker", FirewallEngine: "xdp", Monitors: []string{"ebpf_monitors.network_antirecon"}}
	result := &reconnect{Source: "172.30.1.20", ControlConnected: true}
	for _, test := range []struct{ evidence, want string }{
		{`{"Source":"172.30.1.20","Attached":true,"Banned":true}`, "valid"},
		{`{"Source":"172.30.1.20","Attached":false,"Banned":true}`, "invalid"},
		{`{"Source":"172.30.1.21","Attached":true,"Banned":true}`, "invalid"},
		{`{"Source":"172.30.1.20","Attached":true,"Banned":false}`, "invalid"},
	} {
		if err := os.WriteFile(path, []byte(test.evidence), 0644); err != nil {
			t.Fatal(err)
		}
		got, err := checkReconnect(dir, trial, result)
		if err != nil || got.State != test.want {
			t.Fatalf("%s: %v, %v", test.evidence, got, err)
		}
	}
}
