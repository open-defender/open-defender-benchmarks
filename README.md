# Open Defender Benchmarks

**English** · [Русский](README.ru.md) · [简体中文](README.zh-CN.md)

An open benchmark for measuring the CPU and RAM costs of [Open Defender](https://github.com/open-defender/open-defender) on two Linux VMs. The design covers seven monitors individually and in groups, with separate measurements for logging (`logger`) and blocking (`blocker`) where supported.

The benchmark runner and offline report are available for a pilot. The live two-VM measurements still need validation on a VirtualBox host.

The default firewall engine for new runs is `xdp`. Use an Open Defender binary that supports `firewall_engine: xdp`. The `firewall` suite explicitly compares XDP and iptables.

## Run a pilot

Install Go 1.24 or newer, Vagrant and VirtualBox. Put `vagrant` and `VBoxManage` on PATH and enable hardware virtualization. Use a versioned Linux amd64 Vagrant box with cgroup v2 and BTF. Prepare a Linux amd64 Open Defender binary from the revision in the matrix and record its SHA-256.

```text
go run ./cmd/bench doctor
go run ./cmd/bench plan --suite smoke
go run ./cmd/bench run --suite smoke --agent PATH_TO_BINARY --agent-sha256 HEX_DIGEST --box-version VERSION
```

The default box name is `bento/ubuntu-24.04`. Its target VM provisioning enables BPF LSM in the guest kernel if needed and reboots the guest. If you select another box with `--box NAME`, use one with BPF LSM already active. Run from the repository root. Results go to `results/<run-id>/`. Open `report.html` or use `summary.csv` for analysis. Use `go run ./cmd/bench resume --run-id ID` to continue an interrupted run and `go run ./cmd/bench report --input results/ID` to rebuild its report.

The usual sequence is `smoke`, `ip-1000`, then `quick`. It budgets 4 h 47 min 30 s for 44 trials, plus VM and artifact operations. Run `reference` explicitly for the full matrix.

The `monitors` suite runs each monitor and group in both supported modes at medium load, alongside an `off` control. It contains 22 trials and takes at least 1 h 50 min plus VM operations. It uses one repetition, so repeat the suite to study variation. The `quick` suite also contains these comparisons.

The `firewall` suite compares `iptables` and `xdp` in blocker mode for the network monitor and all monitors, with an `off` control. Five trials take 35 minutes of scheduled phases plus VM operations. It verifies a repeat connection, and for XDP records the attached interface and ban database entry. Use a binary built from an Open Defender revision that supports XDP. Check the recorded interface details for native or generic attachment before comparing results.

Generate charts from any saved summary with Python 3:

```text
python scripts/plot-summary.py results/<run-id>/summary.csv
```

Open `summary-charts/index.html` in that run directory. The charts show individual runs and medians for agent CPU and RAM and target changes relative to the control. Values include shared agent overhead and are not additive.

Watch the console or follow `results/<run-id>/run.log`. The log shows VM setup steps, trial numbers and outcomes, and the planned measurement window in UTC. A `WAIT` message every 30 seconds names the command that is still running and shows its elapsed time.

The [launch scripts](scripts/) calculate the agent checksum and run the selected suites in order. With no suite specified, they use the usual sequence. Run a single suite from the repository root with one of these commands.

| Shell | Example |
|---|---|
| Bash on Linux | `bash scripts/run-benchmarks.sh /path/to/open-defender_amd64 smoke` |
| PowerShell on Windows | `.\scripts\run-benchmarks.ps1 -AgentPath 'C:\Downloads\open-defender_amd64' -Suites smoke` |
| Command Prompt on Windows | `scripts\run-benchmarks.bat -AgentPath "C:\Downloads\open-defender_amd64" -Suites smoke` |

Omit the agent path to enter it when prompted. Select multiple suites as separate arguments in Bash or use `-Suites "smoke,quick"` on Windows. The Windows scripts default to one vCPU per VM and accept `-VmCpus 2` to change it. All scripts default to Bento version `202510.26.0`.

On a Windows host where Ubuntu stalls during boot under VirtualBox, try setting `$env:BENCH_VM_CPUS = '1'` in PowerShell before starting a new suite. Both VMs then use one vCPU. The runner records that setting in the manifest and reuses it on resume. Compare results only across runs with the same vCPU count.

### Run offline

Install Go, Vagrant and VirtualBox once and keep the Linux amd64 agent binary on disk. Cache the pinned image while online:

```text
vagrant box add bento/ubuntu-24.04 --box-version 202510.26.0 --provider=virtualbox --architecture=amd64
```

The launch scripts use the local Go toolchain. The runner requires the box in the local cache and skips Vagrant update checks. Guest provisioning uses the tools already in the image. Custom images must include `python3`, `iptables`, `ip6tables`, `tcpdump` and `ip`. The two VMs still use their private network and host SSH forwarding. On Windows, the runner requests that the system stay awake while the suite runs.

The GitHub workflow uses a dedicated Linux runner with the `open-defender-bench` label. Set `BENCH_AGENT_PATH`, `BENCH_AGENT_SHA256` and `BENCH_BOX_VERSION` in repository variables. Set `BENCH_BOX` for a custom image. Enable the workflow with `BENCH_RUNNER_ENABLED=true` after the runner passes the local pilot. The workflow uploads the HTML, CSV and SVG reports.

- [Implementation plan and acceptance criteria](docs/PLAN.md)
- [Measurement methodology](docs/METHODOLOGY.md)
- [Shared experiment matrix](profiles/reference.json)

## Worker sizing and load charts

On Windows and Linux, `go run ./cmd/bench doctor` recommends a worker count using half of logical CPUs, half of total RAM and currently available memory. Use `--resources-only` to skip tool checks. Each worker needs two VMs with `BENCH_VM_CPUS` vCPUs each (CLI default 2, PowerShell default 1), 6 GiB RAM and an estimated 512 MiB overhead. This is a planning budget. Actual hypervisor overhead varies.

Use `run --workers auto`, PowerShell `-Workers auto` or Bash `BENCH_WORKERS=auto` to apply the recommendation. Auto stops before starting VMs if no pair fits. The default remains one worker and explicit counts override the recommendation.

Reports include an offline `load.html`. Rebuild it from saved results alone with `go run ./cmd/bench charts --input results/ID/summary.csv` or pass the run directory. Compare median CPU and RAM by load or profile for the agent, target or generator and export SVGs. Only valid trials contribute.

## Detection and blocking latency

For valid trials, `summary.csv` and `report.html` report the sample count and nearest-rank p50, p95 and p99 in milliseconds per monitor. Blank fields indicate missing observations. Only matched samples contribute to percentiles.

**TimeToDetect** ends when journald records the first matching alert on the target. It starts at the first SYN to port 18182 per IP, the batch write reaching five matching log entries per IP in 60 seconds, or command launch in logger mode (matched by PID). Older runs can recover network detection latency from `ingress.txt` and `events.jsonl`.

**TimeToBlock** measures marked command launch to permission denial. In `ip-1000` and `firewall` network blocker trials, it estimates the interval from the first marked connection attempt to the start of the first failed handshake on the normal port from that IP. After initial success the generator makes up to 50 extra probes with 10 ms pauses. These affect load but are excluded from scheduled connection counts. The failed probe's timeout is excluded. A successful control handshake and matching iptables drop counter or attached XDP with a matching ban database entry are required. Compare sample count with `network_timed_sources`. Unconfirmed or late blocks outside the probe window are omitted. Synthetic log IPs have no blocking probes.
