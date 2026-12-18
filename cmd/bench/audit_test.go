package main

import (
	"path/filepath"
	"regexp"
	"testing"
)

func TestSyslogFixturePatterns(t *testing.T) {
	tests := map[string]string{
		"ssh_monitor": "ssh", "web_recon_monitor": "recon",
		"web_brute_monitor": "brute", "database_monitor": "database",
	}
	config := agentConfig(trial{Mode: "logger"})
	for monitor, prefix := range tests {
		t.Run(monitor, func(t *testing.T) {
			re := regexp.MustCompile(config[monitor].(map[string]any)["pattern"].(string))
			for _, ending := range []string{"", "\n", "\r\n"} {
				match := re.FindStringSubmatch(prefix + " match 198.18.0.1" + ending)
				if len(match) != 2 || match[1] != "198.18.0.1" {
					t.Errorf("fixture with ending %q did not expose its source IP: %v", ending, match)
				}
			}
			if re.MatchString(prefix + " normal 198.18.0.1\n") {
				t.Error("neutral fixture triggered the rule")
			}
		})
	}
}

func TestDefaultSuitePlans(t *testing.T) {
	m, err := readMatrix(filepath.Join("..", "..", "profiles", "reference.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, suite := range []struct {
		name            string
		trials, measure int
		population      bool
	}{
		{"smoke", 5, 30, false},
		{"ip-1000", 5, 900, true},
		{"quick", 34, 60, false},
		{"firewall", 5, 180, false},
		{"reference", 550, 180, true},
	} {
		t.Run(suite.name, func(t *testing.T) {
			plan, err := m.plan(suite.name)
			if err != nil {
				t.Fatal(err)
			}
			if len(plan) != suite.trials {
				t.Fatalf("got %d trials, want %d", len(plan), suite.trials)
			}
			for _, trial := range plan {
				if trial.Measure != suite.measure || trial.CheckPopulation != (suite.population && m.Loads[trial.Load].Active) {
					t.Fatalf("unexpected trial settings: %+v", trial)
				}
				if trial.CheckReconnect != (suite.name == "ip-1000" || suite.name == "firewall") {
					t.Fatalf("unexpected reconnect configuration: %+v", trial)
				}
				if suite.name != "firewall" && trial.FirewallEngine != "xdp" {
					t.Fatalf("default suite must use XDP: %+v", trial)
				}
			}
		})
	}
}

func TestLegacyMatrixKeepsIPTables(t *testing.T) {
	m, err := readMatrix(filepath.Join("..", "..", "profiles", "reference.json"))
	if err != nil {
		t.Fatal(err)
	}
	m.Defaults.FirewallEngine = ""
	plan, err := m.plan("smoke")
	if err != nil {
		t.Fatal(err)
	}
	for _, trial := range plan {
		if trial.FirewallEngine != "" || agentConfig(trial)["firewall_engine"] != "iptables" {
			t.Fatalf("legacy archive changed: %+v", trial)
		}
	}
}

func TestFirewallSuiteOverridesDefault(t *testing.T) {
	m, err := readMatrix(filepath.Join("..", "..", "profiles", "reference.json"))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := m.plan("firewall")
	if err != nil {
		t.Fatal(err)
	}
	for _, trial := range plan {
		want := "xdp"
		if trial.Profile == "network-iptables" || trial.Profile == "all-iptables" {
			want = "iptables"
		}
		if trial.FirewallEngine != want || agentConfig(trial)["firewall_engine"] != want {
			t.Fatalf("unexpected firewall for %+v", trial)
		}
	}
}

func TestCachedVirtualBoxBox(t *testing.T) {
	const list = "bento/ubuntu-24.04 (virtualbox, 202510.26.0, (amd64))\r\n" +
		"bento/ubuntu-24.04 (virtualbox, 202511.01.0, (arm64))\n" +
		"bento/ubuntu-24.04 (libvirt, 202512.01.0, (amd64))\n"
	for _, version := range []string{"202510.26.0", "202510.26.00", "202511.01.0", "202512.01.0"} {
		want := version == "202510.26.0"
		if got := cachedVirtualBoxBox(list, "bento/ubuntu-24.04", version); got != want {
			t.Errorf("cachedVirtualBoxBox(%s) = %t, want %t", version, got, want)
		}
	}
}
