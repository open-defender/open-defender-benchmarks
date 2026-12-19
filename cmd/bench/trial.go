package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

type guestSettings struct {
	Trial         trial
	Load          workload
	Rates, Timing map[string]int
	Sources       int
}

func agentConfig(t trial) map[string]any {
	firewall := t.FirewallEngine
	if firewall == "" {
		firewall = "iptables"
	}
	config := map[string]any{
		"blocked_ips_database": "/var/open-defender/blocked.db",
		"firewall_engine":      firewall, "firewall_chains": []string{"INPUT"},
		"ip_whitelist": []string{"127.0.0.1", "172.30.0.3"},
		"exporter":     map[string]bool{"enabled": false},
	}
	mode := func(id string) string {
		if slices.Contains(t.Monitors, id) {
			return t.Mode
		}
		return "disabled"
	}
	patterns := map[string][2]string{
		"ssh_monitor":       {"auth", `^ssh match (?P<ip>[0-9.]+)\r?\n?$`},
		"web_recon_monitor": {"web", `^recon match (?P<ip>[0-9.]+)\r?\n?$`},
		"web_brute_monitor": {"web", `^brute match (?P<ip>[0-9.]+)\r?\n?$`},
		"database_monitor":  {"database", `^database match (?P<ip>[0-9.]+)\r?\n?$`},
	}
	for name, fixture := range patterns {
		config[name] = map[string]any{"mode": mode(name), "engine": "syslog", "pattern": fixture[1], "log_path": "/opt/odbench/" + fixture[0] + ".log", "tries": 5, "window_seconds": 60, "ban_seconds": 300}
	}
	config["resource_monitor"] = map[string]any{
		"enabled":                slices.Contains(t.Monitors, "resource_monitor"),
		"cpu_usage_persentage":   map[string]int{"warning": 90, "alert": 99},
		"ram_usage_persentage":   map[string]int{"warning": 90, "alert": 99},
		"output_top_snaphot_dir": "/opt/odbench/snapshots",
	}
	config["ebpf_monitors"] = map[string]any{
		"network_antirecon":       map[string]any{"mode": mode("ebpf_monitors.network_antirecon"), "ports_count": 10, "window_seconds": 60, "ban_seconds": 300, "blacklist_ports": []int{18182}},
		"user_command_controller": map[string]any{"mode": mode("ebpf_monitors.user_command_controller"), "block_type": "positive", "target_commands": []string{"odbench-marked"}},
	}
	return config
}

func (e environment) runTrial(parent context.Context, m matrix, t trial, path string) (status, error) {
	ctx, cancel := context.WithTimeout(parent, time.Duration(t.Measure+m.Timing["readiness"]+m.Timing["warmup"]+m.Timing["drain"]+360)*time.Second)
	defer cancel()
	for _, vm := range []string{"target", "loadgen"} {
		if err := e.vagrant(ctx, "snapshot", "restore", vm, "clean", "--no-provision"); err != nil {
			return status{}, err
		}
		if err := e.remote(ctx, vm, "sudo python3 /opt/odbench/guest.py setup "+vm+" "+strconv.Itoa(m.Population.Count)); err != nil {
			return status{}, err
		}
	}
	settings := filepath.Join(path, "settings.json")
	config := filepath.Join(path, "config.yaml")
	if err := writeJSON(settings, guestSettings{t, m.Loads[t.Load], m.Rates, m.Timing, m.Population.Count}); err != nil {
		return status{}, err
	}
	if err := writeJSON(config, agentConfig(t)); err != nil {
		return status{}, err
	}
	if err := e.upload(ctx, "target", config, "odbench-config.yaml"); err != nil {
		return status{}, err
	}
	if slices.Contains(t.Monitors, "ebpf_monitors.user_command_controller") {
		check := "sudo test -r /sys/kernel/btf/vmlinux && sudo grep -Eq '(^|,)bpf(,|$)' /sys/kernel/security/lsm"
		if err := e.remote(ctx, "target", check); err != nil {
			return status{"unsupported", "guest kernel did not pass the BTF and BPF LSM check"}, nil
		}
	}
	for _, vm := range []string{"target", "loadgen"} {
		if err := e.upload(ctx, vm, settings, "odbench-settings.json"); err != nil {
			return status{}, err
		}
	}
	if err := e.remote(ctx, "target", "sudo python3 /opt/odbench/guest.py prepare"); err != nil {
		return status{"failed", err.Error()}, nil
	}
	for _, vm := range []string{"target", "loadgen"} {
		start := time.Now()
		out, err := e.sshOutput(ctx, vm, "date +%s.%N", "check guest clock")
		if err != nil {
			return status{}, err
		}
		elapsed := time.Since(start)
		guest, err := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
		if err != nil {
			return status{}, err
		}
		host := float64(start.Add(elapsed/2).UnixNano()) / 1e9
		if guest < host-elapsed.Seconds()/2-0.1 || guest > host+elapsed.Seconds()/2+0.1 {
			return status{}, fmt.Errorf("%s clock differs from host beyond the SSH timing bound", vm)
		}
	}
	start := time.Now().Add(20 * time.Second).Unix()
	warmupAt := time.Unix(start, 0).UTC().Add(time.Duration(m.Timing["readiness"]) * time.Second)
	measureAt := warmupAt.Add(time.Duration(m.Timing["warmup"]) * time.Second)
	measureEnd := measureAt.Add(time.Duration(t.Measure) * time.Second)
	e.progress.Printf("Guest schedule (UTC): warmup %s, measurement %s to %s, drain until %s",
		warmupAt.Format(time.RFC3339), measureAt.Format(time.RFC3339), measureEnd.Format(time.RFC3339),
		measureEnd.Add(time.Duration(m.Timing["drain"])*time.Second).Format(time.RFC3339))
	results := make(chan error, 2)
	for _, vm := range []string{"target", "loadgen"} {
		go func(vm string) {
			results <- e.remote(ctx, vm, "sudo python3 /opt/odbench/guest.py run "+vm+" "+strconv.FormatInt(start, 10))
		}(vm)
	}
	runErr := errors.Join(<-results, <-results)
	runErr = errors.Join(runErr, ctx.Err())
	e.progress.Print("Guest commands ended; collecting trial artifacts")
	captureCtx, stopCapture := context.WithTimeout(parent, 90*time.Second)
	defer stopCapture()
	var collectErr error
	for _, vm := range []string{"target", "loadgen"} {
		for _, name := range []string{"metrics.csv", "workload.json"} {
			collectErr = errors.Join(collectErr, e.capture(captureCtx, vm, "sudo cat /opt/odbench/"+name, filepath.Join(path, vm+"-"+name)))
		}
	}
	if t.Profile != "off" {
		collectErr = errors.Join(collectErr, e.capture(captureCtx, "target", "sudo journalctl -u open-defender.service --no-pager -o json", filepath.Join(path, "events.jsonl")))
	}
	for _, name := range []string{"ingress.txt", "firewall.txt"} {
		collectErr = errors.Join(collectErr, e.capture(captureCtx, "target", "sudo cat /opt/odbench/"+name, filepath.Join(path, name)))
	}
	if t.FirewallEngine == "xdp" && t.Profile != "off" {
		collectErr = errors.Join(collectErr, e.capture(captureCtx, "target", "sudo cat /opt/odbench/xdp-evidence.json", filepath.Join(path, "xdp-evidence.json")))
	}
	if err := errors.Join(runErr, collectErr); err != nil {
		return status{}, err
	}
	return assess(path, m, t)
}

type counts struct {
	LogStartUs, CommandStartUs, NetworkBlockUs                                          map[string]int64
	CommandBlockUs                                                                      []int64
	NetworkTimed                                                                        int
	Attempts, Connected, Executed, Denied, Errors, Unique, LogLines, Restarts, BanRules int
	Active                                                                              bool
	Reconnect                                                                           *reconnect
}

type reconnect struct {
	Source                      string
	Connected, ControlConnected bool
}

func droppedSource(line string) string {
	fields := strings.Fields(line)
	if len(fields) < 9 || (fields[2] != "DROP" && fields[2] != "REJECT") {
		return ""
	}
	if packets, err := strconv.ParseUint(fields[0], 10, 64); err == nil && packets > 0 {
		return strings.TrimSuffix(fields[7], "/32")
	}
	return ""
}

func checkReconnect(path string, t trial, result *reconnect) (status, error) {
	if result == nil || result.Source == "" || !result.ControlConnected {
		return status{"invalid", "reconnect or unblocked control connection could not be verified"}, nil
	}
	expectBlock := t.Mode == "blocker" && slices.Contains(t.Monitors, "ebpf_monitors.network_antirecon")
	if result.Connected == expectBlock {
		return status{"failed", fmt.Sprintf("unexpected reconnect outcome from %s (connected=%t)", result.Source, result.Connected)}, nil
	}
	if expectBlock {
		if t.FirewallEngine == "xdp" {
			var evidence struct {
				Attached, Banned bool
				Source           string
			}
			if err := readJSON(filepath.Join(path, "xdp-evidence.json"), &evidence); err != nil {
				return status{}, err
			}
			if !evidence.Attached || !evidence.Banned || evidence.Source != result.Source {
				return status{"invalid", "XDP attachment or source ban was not confirmed"}, nil
			}
			return status{"valid", ""}, nil
		}
		data, err := os.ReadFile(filepath.Join(path, "firewall.txt"))
		if err != nil {
			return status{}, err
		}
		for _, line := range strings.Split(string(data), "\n") {
			if droppedSource(line) == result.Source {
				return status{"valid", ""}, nil
			}
		}
		return status{"invalid", "reconnect failed without a matching firewall rule recording packet drops"}, nil
	}
	return status{"valid", ""}, nil
}

func assess(path string, m matrix, t trial) (status, error) {
	var sender, receiver counts
	for vm, c := range map[string]*counts{"loadgen": &sender, "target": &receiver} {
		if err := readJSON(filepath.Join(path, vm+"-workload.json"), c); err != nil {
			return status{}, err
		}
		observations, err := metrics(filepath.Join(path, vm+"-metrics.csv"))
		if err != nil {
			return status{}, err
		}
		if len(observations) < 2 || observations[len(observations)-1].Elapsed-observations[0].Elapsed < float64(t.Measure)*0.98 || len(observations) < t.Measure*99/100+1 {
			return status{"invalid", vm + " has incomplete measurements"}, nil
		}
		if vm == "target" && t.Profile != "off" {
			for _, observation := range observations {
				if !observation.Service {
					return status{"invalid", "target is missing Open Defender CPU or RAM samples"}, nil
				}
			}
		}
	}
	if t.Profile != "off" && (!receiver.Active || receiver.Restarts > 0) {
		return status{"failed", "agent exited or restarted"}, nil
	}
	if t.FirewallEngine == "xdp" && t.Profile != "off" {
		var evidence struct{ Attached bool }
		if err := readJSON(filepath.Join(path, "xdp-evidence.json"), &evidence); err != nil {
			return status{}, err
		}
		if !evidence.Attached {
			return status{"unsupported", "XDP attachment on the test interface was not confirmed"}, nil
		}
	}
	if t.CheckPopulation && receiver.Unique < m.Population.Count {
		return status{"invalid", fmt.Sprintf("target observed %d/%d network sources", receiver.Unique, m.Population.Count)}, nil
	}
	if m.Loads[t.Load].Active {
		data, err := os.ReadFile(filepath.Join(path, "events.jsonl"))
		if err != nil && t.Profile != "off" {
			return status{}, err
		}
		if sender.Attempts < m.Rates["test_connections"]*t.Measure*98/100 || sender.Errors > 0 {
			return status{"invalid", "generator could not deliver the scheduled operations"}, nil
		}
		if receiver.LogLines < (m.Rates["auth_lines"]+m.Rates["database_lines"]+m.Rates["web_lines"])*t.Measure*98/100 {
			return status{"saturated", "target did not record the scheduled log volume"}, nil
		}
		if receiver.Errors > 0 {
			return status{"saturated", "test command execution failed or timed out"}, nil
		}
		if t.Mode == "blocker" && slices.Contains(t.Monitors, "ebpf_monitors.user_command_controller") && m.Loads[t.Load].Marked > 0 && receiver.Denied == 0 {
			return status{"failed", "expected command denial was not observed"}, nil
		}
		if t.Mode == "blocker" && slices.Contains(t.Monitors, "ebpf_monitors.network_antirecon") && m.Loads[t.Load].Marked > 0 && !strings.Contains(string(data), "network_antirecon ->") {
			return status{"failed", "expected network enforcement event was not observed"}, nil
		}
		if m.Loads[t.Load].Marked >= 10 {
			for _, monitor := range t.Monitors {
				if slices.Contains(knownMonitors[:4], monitor) && !strings.Contains(string(data), monitor+" -> found offenders") {
					return status{"failed", "expected monitor alert was not observed for " + monitor}, nil
				}
			}
		}
		if t.Mode == "logger" && m.Loads[t.Load].Marked > 0 {
			for _, monitor := range t.Monitors {
				switch monitor {
				case "ebpf_monitors.user_command_controller":
					if !strings.Contains(string(data), "user_command_controller -> logged") {
						return status{"failed", "expected command alert was not observed"}, nil
					}
				case "ebpf_monitors.network_antirecon":
					if !strings.Contains(string(data), "network_antirecon ->") {
						return status{"failed", "expected network alert was not observed"}, nil
					}
				}
			}
		}
		if t.Mode == "logger" && (receiver.BanRules > 0 || receiver.Denied > 0) {
			return status{"failed", "unexpected enforcement in logger mode"}, nil
		}
	}
	if t.CheckReconnect {
		return checkReconnect(path, t, sender.Reconnect)
	}
	return status{"valid", ""}, nil
}
