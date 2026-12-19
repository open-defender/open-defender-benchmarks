package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLatencyPercentiles(t *testing.T) {
	var samples []int64
	for i := 100; i > 0; i-- {
		samples = append(samples, int64(i*1000))
	}
	if got := percentiles(samples); got != (latency{100, 50, 95, 99}) {
		t.Fatal(got)
	}
	if percentiles(nil).N != 0 {
		t.Fatal("empty series")
	}
}

func TestDetectionTimes(t *testing.T) {
	dir := t.TempDir()
	data := map[string]string{
		"ingress.txt": `1.000000 IP 172.30.1.1.123 > 172.30.0.2.18181: Flags [S], seq 1
2.000001 IP 172.30.1.1.456 > 172.30.0.2.18182: Flags [S], seq 2
2.001001 IP 172.30.1.1.456 > 172.30.0.2.18182: Flags [S], seq 2`,
		"events.jsonl": `{"__REALTIME_TIMESTAMP":"123","MESSAGE":"network_antirecon -> ip 172.30.1.1 hit blacklisted port 18182"}
{"__REALTIME_TIMESTAMP":"2001501","MESSAGE":"network_antirecon -> ip 172.30.1.1 hit blacklisted port 18182"}
{"__REALTIME_TIMESTAMP":"2002501","MESSAGE":"network_antirecon -> ip 172.30.1.1 hit blacklisted port 18182"}
{"__REALTIME_TIMESTAMP":"3010000","MESSAGE":"ssh_monitor -> found offenders ip 198.18.1.1 while scanning syslog"}
{"__REALTIME_TIMESTAMP":"3020000","MESSAGE":"user_command_controller -> logged command \"odbench-marked\" uid=996 pid=42 tid=42"}`,
	}
	for file, body := range data {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	d, err := detectionTimes(dir, counts{LogStartUs: map[string]int64{"198.18.1.1": 3000000}, CommandStartUs: map[string]int64{"42": 3019000}})
	if err != nil || d["network"].N != 1 || d["network"].P50 != 1.5 || d["ssh"].P95 != 10 || d["command"].P99 != 1 {
		t.Fatal(d, err)
	}
}

func TestBlockTimesRequireEvidence(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "firewall.txt"), []byte("1 60 DROP 0 -- * * 172.30.1.1 0.0.0.0/0\n0 0 DROP 0 -- * * 172.30.1.2 0.0.0.0/0"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "xdp-evidence.json"), []byte(`{"Attached":true,"NetworkBans":["172.30.1.1"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, engine := range []string{"iptables", "xdp"} {
		d, err := blockTimes(dir, trial{Mode: "blocker", FirewallEngine: engine}, counts{CommandBlockUs: []int64{501}}, counts{NetworkBlockUs: map[string]int64{"172.30.1.1": 11000, "172.30.1.2": 900000}})
		if err != nil || d["network"].N != 1 || d["network"].P95 != 11 || d["command"].P50 != 0.501 {
			t.Fatal(d, err)
		}
	}
}
