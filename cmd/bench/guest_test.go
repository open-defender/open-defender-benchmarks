package main

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestGuestReadsMarkedPercentFromRunnerSettings(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the guest script imports the Linux pwd module")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is required to exercise the guest script")
	}
	m, err := readMatrix(filepath.Join("..", "..", "profiles", "reference.json"))
	if err != nil {
		t.Fatal(err)
	}
	settings := guestSettings{
		Trial:   trial{Seed: 1, Measure: 1, CheckReconnect: true},
		Load:    m.Loads["medium"],
		Rates:   m.Rates,
		Timing:  map[string]int{"warmup": 1},
		Sources: m.Population.Count,
	}
	input, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	code := `
import json
import runpy
import sys

generate = runpy.run_path(sys.argv[1])["generate"]
batches = []
connections = []
def probe(address, marked, *, handshake_only=False):
    connections.append((address, marked, handshake_only))
    return True

generate.__globals__.update(
    collect=lambda *args: None,
    probe=probe,
    send=batches.append,
    wait_until=lambda deadline: None,
)
counts = generate(json.load(sys.stdin), 0)
assert counts["Attempts"] == counts["Connected"] == 10, counts
assert len(batches) == 2, len(batches)
assert sum(batches[0]["execute"]) == 0, batches[0]["execute"]
assert sum(batches[1]["execute"]) == 1, batches[1]["execute"]
marked_sources = [address for address, marked, handshake in connections if marked]
assert len(marked_sources) == 1, marked_sources
assert connections[-2:] == [(marked_sources[0], False, True), ("172.30.0.3", False, True)], connections
assert counts["Reconnect"]["Source"] == marked_sources[0], counts

pending, starts = {}, {}
record = generate.__globals__["record_thresholds"]
record(["ssh match ip"] * 4 + ["ssh normal ip"], 1, pending, starts)
record(["ssh match ip"], 61_000_000, pending, starts)
assert not starts
record(["ssh match ip"] * 4, 62_000_000, pending, starts)
assert starts == {"ip": 62_000_000}

timed = generate.__globals__["timed_probe"]
for control in (True, False):
    results = iter([True, True, False, control])
    timed.__globals__["probe"] = lambda *a, **k: next(results)
    samples = {}
    assert timed("ip", samples)
    assert ("ip" in samples) == control, samples
    if control:
        assert samples["ip"] >= 20_000
`
	cmd := exec.Command(python, "-c", code, filepath.Join("..", "..", "infra", "guest.py"))
	cmd.Stdin = bytes.NewReader(input)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("guest workload failed: %v\n%s", err, output)
	}
}
