package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Each population has its own clock and endpoint. Never pool monitors.
var detectNames = []string{"network", "ssh", "web_recon", "web_brute", "database", "command"}
var blockNames = []string{"network", "command"}

type latency struct {
	N             int
	P50, P95, P99 float64
}

func percentiles(us []int64) latency {
	n := len(us)
	if n == 0 {
		return latency{}
	}
	slices.Sort(us)
	ms := func(p int) float64 { return float64(us[(p*n-1)/100]) / 1000 }
	return latency{n, ms(50), ms(95), ms(99)}
}

func (l latency) String() string {
	return fmt.Sprintf("%.3f / %.3f / %.3f (n=%d)", l.P50, l.P95, l.P99, l.N)
}

type distribution map[string]latency

func (d distribution) columns(names []string) []string {
	var fields []string
	for _, name := range names {
		l := d[name]
		if l.N == 0 {
			fields = append(fields, "", "", "", "")
		} else {
			fields = append(fields, strconv.Itoa(l.N), number(&l.P50), number(&l.P95), number(&l.P99))
		}
	}
	return fields
}

func scanArtifact(path string, visit func(string)) error {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil
	} // older or incomplete runs
	if err != nil {
		return err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(nil, 4<<20)
	for scanner.Scan() {
		visit(scanner.Text())
	}
	return scanner.Err()
}

var alertIP = regexp.MustCompile(`(network_antirecon|ssh_monitor|web_recon_monitor|web_brute_monitor|database_monitor) -> (?:found offenders )?ip ([0-9.]+) `)

var loggedCommand = regexp.MustCompile(`user_command_controller -> logged command "odbench-marked" .* pid=([0-9]+)\b`)

func detectionTimes(dir string, target counts) (distribution, error) {
	logs := target.LogStartUs
	// Both tcpdump and journald use the target VM's realtime clock.
	network := map[string]int64{}
	err := scanArtifact(filepath.Join(dir, "ingress.txt"), func(line string) {
		if !strings.Contains(line, ".18182: Flags [S],") {
			return
		}
		fields := strings.Fields(line)
		if len(fields) < 7 || fields[1] != "IP" || fields[4] != "172.30.0.2.18182:" {
			return
		}
		port := strings.LastIndexByte(fields[2], '.')
		if port < 0 {
			return
		}
		ip := fields[2][:port]
		ts, err := strconv.ParseFloat(fields[0], 64)
		if err == nil && ts > 0 && network[ip] == 0 {
			network[ip] = int64(ts*1e6 + 0.5)
		}
	})
	if err != nil {
		return nil, err
	}
	if len(network)+len(logs)+len(target.CommandStartUs) == 0 {
		return nil, nil
	}
	samples := map[string][]int64{}
	err = scanArtifact(filepath.Join(dir, "events.jsonl"), func(line string) {
		var event struct {
			Message string
			Time    string `json:"__REALTIME_TIMESTAMP"`
		}
		if json.Unmarshal([]byte(line), &event) != nil {
			return
		}
		match := alertIP.FindStringSubmatch(event.Message)
		var name, key string
		starts := logs
		if match != nil {
			name, key = strings.TrimSuffix(match[1], "_monitor"), match[2]
			if name == "network_antirecon" {
				name, starts = "network", network
			}
		} else if cmd := loggedCommand.FindStringSubmatch(event.Message); cmd != nil {
			name, key, starts = "command", cmd[1], target.CommandStartUs
		} else {
			return
		}
		start := starts[key]
		end, err := strconv.ParseInt(event.Time, 10, 64)
		if err == nil && start > 0 && end >= start {
			samples[name] = append(samples[name], end-start)
			delete(starts, key) // one observation per source or PID
		}
	})
	result := distribution{}
	for name, us := range samples {
		result[name] = percentiles(us)
	}
	return result, err
}

func blockTimes(dir string, t trial, target, sender counts) (distribution, error) {
	result := distribution{}
	if t.Mode != "blocker" {
		return result, nil
	}
	if len(target.CommandBlockUs) > 0 {
		result["command"] = percentiles(target.CommandBlockUs)
	}
	if len(sender.NetworkBlockUs) == 0 {
		return result, nil
	}
	// Require independent target evidence for the same source as the failed handshake.
	confirmed := map[string]bool{}
	if t.FirewallEngine == "xdp" {
		var evidence struct {
			Attached    bool
			NetworkBans []string
		}
		if err := readJSON(filepath.Join(dir, "xdp-evidence.json"), &evidence); err != nil {
			return nil, err
		}
		if evidence.Attached {
			for _, ip := range evidence.NetworkBans {
				confirmed[ip] = true
			}
		}
	} else {
		err := scanArtifact(filepath.Join(dir, "firewall.txt"), func(line string) {
			if ip := droppedSource(line); ip != "" {
				confirmed[ip] = true
			}
		})
		if err != nil {
			return nil, err
		}
	}
	var us []int64
	for ip, v := range sender.NetworkBlockUs {
		if confirmed[ip] && v >= 0 {
			us = append(us, v)
		}
	}
	if len(us) > 0 {
		result["network"] = percentiles(us)
	}
	return result, nil
}
