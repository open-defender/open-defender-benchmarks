package main

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"slices"
)

type profile struct {
	Service           string
	Monitors, Include []string
	Modes             []*string
	FirewallEngine    string `json:"firewall_engine"`
}

type workload struct {
	Active bool
	Marked int `json:"marked_percent"`
}

type suite struct {
	Configurations, Loads []string
	ConfigurationsByLoad  map[string][]string `json:"configurations_by_load"`
	Repetitions           int
	Measure               int  `json:"measure_seconds"`
	CheckPopulation       bool `json:"check_population_during_measurement"`
	CheckReconnect        bool `json:"check_reconnect"`
}

type matrix struct {
	Methodology string
	Revision    string `json:"agent_revision"`
	Seed        int64
	Modes       []string `json:"agent_modes"`
	Population  struct {
		Minimum int `json:"minimum_unique_ipv4"`
		Count   int `json:"unique_ipv4"`
	} `json:"source_population"`
	Rates    map[string]int `json:"active_rates_per_second"`
	Timing   map[string]int `json:"timing_seconds"`
	Defaults struct {
		LogEngine      string `json:"log_engine"`
		Exporter       bool   `json:"exporter_enabled"`
		FirewallEngine string `json:"firewall_engine"`
	} `json:"agent_defaults"`
	Configurations map[string]profile
	Loads          map[string]workload
	Suites         map[string]suite
}

var knownMonitors = []string{"ssh_monitor", "web_recon_monitor", "web_brute_monitor", "database_monitor", "resource_monitor", "ebpf_monitors.network_antirecon", "ebpf_monitors.user_command_controller"}

type trial struct {
	Profile, Mode, Load string
	Monitors            []string
	Repetition          int
	Seed                int64
	Measure             int
	CheckPopulation     bool
	CheckReconnect      bool   `json:",omitempty"`
	FirewallEngine      string `json:",omitempty"`
}

func readMatrix(path string) (matrix, error) {
	var m matrix
	data, err := os.ReadFile(path)
	if err != nil {
		return m, err
	}
	err = json.Unmarshal(data, &m)
	return m, err
}

func (m matrix) monitors(id string, parents []string) ([]string, error) {
	p, ok := m.Configurations[id]
	if !ok || slices.Contains(parents, id) {
		return nil, fmt.Errorf("unknown or cyclic profile %q", id)
	}
	monitors := slices.Clone(p.Monitors)
	for _, child := range p.Include {
		extra, err := m.monitors(child, append(slices.Clone(parents), id))
		if err != nil {
			return nil, err
		}
		monitors = append(monitors, extra...)
	}
	for _, monitor := range monitors {
		if !slices.Contains(knownMonitors, monitor) {
			return nil, fmt.Errorf("unknown monitor %q", monitor)
		}
	}
	slices.Sort(monitors)
	return slices.Compact(monitors), nil
}

func (m matrix) plan(name string) ([]trial, error) {
	s, ok := m.Suites[name]
	if !ok || s.Repetitions < 1 || len(s.Loads) == 0 || len(s.Configurations) == 0 {
		return nil, fmt.Errorf("invalid suite %q", name)
	}
	for load, configurations := range s.ConfigurationsByLoad {
		if !slices.Contains(s.Loads, load) || len(configurations) == 0 {
			return nil, fmt.Errorf("invalid configuration override for load %q", load)
		}
	}
	seconds := s.Measure
	if seconds == 0 {
		seconds = m.Timing["measure"]
	}
	if seconds < 1 || m.Timing["sample_interval"] != 1 || m.Timing["readiness"] < 0 || m.Timing["warmup"] < 0 || m.Timing["drain"] < 0 {
		return nil, fmt.Errorf("invalid timing")
	}
	if m.Population.Minimum < 1000 || m.Population.Count < m.Population.Minimum || m.Population.Count > 4094 {
		return nil, fmt.Errorf("source population must be between its minimum (at least 1000) and 4094")
	}
	if m.Defaults.LogEngine != "syslog" || m.Defaults.Exporter {
		return nil, fmt.Errorf("this runner supports syslog with the exporter disabled")
	}
	if m.Defaults.FirewallEngine != "" && m.Defaults.FirewallEngine != "iptables" && m.Defaults.FirewallEngine != "xdp" {
		return nil, fmt.Errorf("invalid default firewall engine %q", m.Defaults.FirewallEngine)
	}
	for _, key := range []string{"auth_lines", "web_lines", "database_lines", "test_connections", "test_executions"} {
		if m.Rates[key] < 1 {
			return nil, fmt.Errorf("invalid rate %q", key)
		}
	}
	var blocks [][]trial
	rng := rand.New(rand.NewSource(m.Seed))
	for repetition := 1; repetition <= s.Repetitions; repetition++ {
		for _, load := range s.Loads {
			w, exists := m.Loads[load]
			if !exists || w.Marked < 0 || w.Marked > 100 {
				return nil, fmt.Errorf("invalid workload %q", load)
			}
			check := w.Active && s.CheckPopulation
			if s.CheckReconnect && (!w.Active || w.Marked == 0 || m.Timing["drain"] < 5) {
				return nil, fmt.Errorf("reconnect check requires marked traffic and at least five seconds of drain time")
			}
			if check && seconds*m.Rates["test_connections"] < m.Population.Count {
				return nil, fmt.Errorf("%s has too few scheduled connection attempts", load)
			}
			var block []trial
			seed := rng.Int63()
			configurations := s.Configurations
			if override, ok := s.ConfigurationsByLoad[load]; ok {
				configurations = override
			}
			for _, id := range configurations {
				monitors, err := m.monitors(id, nil)
				if err != nil {
					return nil, err
				}
				p := m.Configurations[id]
				if p.FirewallEngine == "" {
					p.FirewallEngine = m.Defaults.FirewallEngine
				}
				if p.FirewallEngine != "" && p.FirewallEngine != "iptables" && p.FirewallEngine != "xdp" {
					return nil, fmt.Errorf("invalid firewall engine %q", p.FirewallEngine)
				}
				modes := m.Modes
				if p.Modes != nil {
					modes = nil
					for _, mode := range p.Modes {
						if mode == nil {
							modes = append(modes, "")
						} else {
							modes = append(modes, *mode)
						}
					}
				}
				unmodeled := p.Service == "stopped" || (len(monitors) == 1 && monitors[0] == "resource_monitor")
				if len(modes) == 0 || len(monitors) == 0 && p.Service != "stopped" {
					return nil, fmt.Errorf("empty configuration %q", id)
				}
				for _, mode := range modes {
					if (mode == "" && !unmodeled) || (mode != "" && (unmodeled || mode != "logger" && mode != "blocker")) {
						return nil, fmt.Errorf("invalid mode %q for %s", mode, id)
					}
					block = append(block, trial{id, mode, load, monitors, repetition, seed, seconds, check, s.CheckReconnect, p.FirewallEngine})
				}
			}
			rng.Shuffle(len(block), func(i, j int) { block[i], block[j] = block[j], block[i] })
			blocks = append(blocks, block)
		}
	}
	rng.Shuffle(len(blocks), func(i, j int) { blocks[i], blocks[j] = blocks[j], blocks[i] })
	var result []trial
	for _, block := range blocks {
		result = append(result, block...)
	}
	return result, nil
}
