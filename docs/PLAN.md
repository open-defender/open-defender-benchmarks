# Open Defender Benchmarks implementation plan

**English** · [Русский](PLAN.ru.md) · [简体中文](PLAN.zh-CN.md)

The first release will use a single command to measure CPU and RAM on two VMs for each monitor and four groups. Run both `logger` and `blocker` for every monitor that supports them. The report should answer four questions.

1. How much CPU and RAM do the service and its child processes use?
2. How does utilization across the protected VM change under the same offered load?
3. At what load levels can the test environment sustain the requested rate and produce the expected alerts?
4. How does switching from logging to blocking affect CPU, RAM and test service availability for the same set of sources?

The [draft methodology](METHODOLOGY.md) and [experiment matrix](../profiles/reference.json) describe the pilot. The repository includes the command-line runner and an initial report. The acceptance criteria below track what the two-VM pilot and later reporting work still need to verify. No measurements are available yet.

## Test environment

Start with [Vagrant multi-machine](https://developer.hashicorp.com/vagrant/docs/multi-machine) and VirtualBox. One `Vagrantfile` defines both VMs. The host runs `bench`, an orchestrator written in Go. Distribute Windows and Linux binaries so users can run it without a local compiler. The host needs Vagrant, VirtualBox and hardware virtualization enabled.

```mermaid
flowchart LR
    H["Host · bench and Vagrant"]
    G["VM 1 · loadgen<br/>Schedule and generator"]
    T["VM 2 · target<br/>Receiver, test services and Open Defender"]
    R["Results archive<br/>HTML, SVG, CSV, JSON"]
    H -->|Control| G
    H -->|Control| T
    G -->|Internal network| T
    G -->|Counters and metrics| H
    T -->|Counters and metrics| H
    H --> R
```

| Node | Initial allocation | Responsibilities |
|---|---|---|
| `loadgen` | 2 vCPU, 2 GiB | Represents at least 1,000 fixed test IPv4 sources on the internal network. Replays the schedule and records send counts, latency and its own CPU and RAM usage. |
| `target` | 2 vCPU, 4 GiB | Receives events, writes test logs and runs harmless test operations and the agent. The collector runs separately from the service. |
| Host | Dedicated for the suite | Manages one VM pair, saves progress and generates the report after measurement. |

Use the same pinned Linux amd64 image with systemd and cgroup v2 on both VMs. Pilot Ubuntu 24.04 LTS, verify the kernel and build a custom image with BTF and active BPF LSM if necessary. Pin the box version, checksum, kernel, packages and boot parameters. Disable dynamic memory allocation, swap, background updates and shared host folders during measurement.

Give each suite a uniquely named [VirtualBox internal network](https://developer.hashicorp.com/vagrant/docs/providers/virtualbox/networking). Use a separate host management channel. After provisioning, restrict guest traffic to management and communication within the pair. The generator accepts only the configured `target` address. Use synthetic data with no real accounts or external destinations.

## Workflow

| Command | Result |
|---|---|
| `bench plan --suite reference` | Validate the matrix and estimate run order, count, duration and disk space without starting VMs. |
| `bench run --suite smoke` | Create both VMs, check readiness, complete five functional runs, generate the report and remove the suite VMs. |
| `bench run --suite ip-1000` | Run one control and two runs each for `network` and `all`. Measure for 15 minutes per run and verify distinct addresses at `target` ingress. |
| `bench run --suite quick` | Run all profiles at `medium`. At the other levels, compare the full group with the control. |
| `bench run --suite reference` | Run both modes across five load levels with five repetitions. |
| `bench resume --run-id ID` | Verify versions and hashes, restore the environment and rerun interrupted blocks while retaining earlier attempts. |
| `bench report --input results/ID` | Rebuild tables and charts offline from the archive without VMs. |

1. **Provision.** Check software versions, available resources and support for two VMs and snapshots. Download pinned artifacts, verify SHA-256 and use one agent build throughout. Record host and guest settings.
2. **Establish a clean baseline.** Prepare test services and empty logs, stop the agent and verify that no bans remain. Take [named snapshots](https://developer.hashicorp.com/vagrant/docs/cli/snapshot) of both powered-off VMs and test restoration.
3. **Run.** Restore both VMs before each configuration, synchronize clocks, apply the profile, check readiness and follow the methodology phases. Write data locally in each guest during measurement and suspend SSH polling.
4. **Validate.** Export data before restoring, check completeness and record status and checksums. On infrastructure failure, save diagnostics and retry the block once. Report agent failures and saturation without selecting a better run.
5. **Finish.** Report partial suites and return a nonzero exit code for failed mandatory checks. Clean up only the current suite's VMs and snapshots. After an interruption, verify resource IDs on the next launch. Keep the host archive.

## Milestones and acceptance criteria

| Milestone | Deliverables | Acceptance criteria |
|---|---|---|
| 1. Platform | `infra/Vagrantfile`, image setup, `bench doctor` and snapshot management | Restore both VMs twice in succession. Verify isolation, cgroup v2, XDP on the test interface, BTF, BPF LSM and a control event from an unprivileged user. |
| 2. First end-to-end run | `cmd/bench`, `cmd/collector`, `cmd/loadgen`, receiver and `off`/`ssh` profiles | One command compares the control, `ssh/logger` and `ssh/blocker`, saves CPU and RAM for the service and both VMs, verifies enforcement and cleans up. |
| 3. Monitor coverage | Expand JSON groups and modes, generate YAML, validate sources, schedule events and calibrate | Verify 22 variants per load level and all seven monitors in `all`. Each `ip-1000` run confirms at least 1,000 distinct addresses at `target` ingress. Record collector overhead in the pilot. |
| 4. Reproducibility | Seeded randomization, repetitions, quality checks and recovery | Resume without duplicate summary entries. Show injected sampling gaps, load shortfalls and agent restarts. |
| 5. Reporting | `internal/report`, offline HTML and SVG, field definitions, run guide and sample archive | Reproduce summary values without VMs. Trace each point to raw runs. Check units, missing data and negative differences. |
| 6. Public release | CI, binaries and a verified public archive | Complete `smoke`, `ip-1000` and the full suite on a clean host. Another contributor can reproduce the run and compare environments and variability. |

## Languages

English is the default for documentation and reports. Support Russian and Simplified Chinese (`zh-CN`) as well. The HTML language selector changes labels, explanations and chart legends. Keep field names, commands, profile IDs and raw data identical across languages.

## Continuous integration

- On each pull request, validate profile schemas, acyclic group expansion, deterministic scheduling, calculations on fixtures, report generation, documentation formatting and links.
- Schedule `smoke`, `ip-1000` and `quick` weekly on the dedicated virtualization host. Dispatch `reference` explicitly for release comparisons. Serialize suites per host. Base timeouts on the pilot with room for VM restoration.
- Keep external PR code off privileged runners. Before publication, allow only approved archive files and exclude keys, management addresses and secrets. Publish the methodology version with results.
- Compare releases on the same host and profile. Until repeated suites establish variability, report changes and spread without an arbitrary regression threshold.

## After the first release

Test bursts and find the throughput limit, then measure long-term memory growth. Compare `syslog`, `journal` and `docker` and measure exporter overhead. Add seven runs that omit one monitor at a time to estimate each monitor's contribution to the full group.
