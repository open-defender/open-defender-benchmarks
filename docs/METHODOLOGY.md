# Open Defender measurement methodology

**English** · [Русский](METHODOLOGY.ru.md) · [简体中文](METHODOLOGY.zh-CN.md)

This `draft-2` methodology accompanies the [implementation plan](PLAN.md) and uses [revision 6229384](https://github.com/open-defender/open-defender/tree/6229384df9133674b1f60491b10e1df83c021a4c) as its baseline. The [experiment matrix](../profiles/reference.json) defines the proposed scenarios. Run a pilot, finalize the parameters and version the methodology before publishing comparisons.

## 1. Comparisons

One observation is one run on a pair of VMs restored from snapshots. A block fixes the load, source population and repetition number. Use the same schedule of attempts for every configuration, including events for disabled monitors. Blocking can affect the delivered load. Randomize blocks and configurations reproducibly. Save the original seed, the seed derived for each block, the run order and the schedule hash.

| Profile | Monitors in the [configuration model](https://github.com/open-defender/open-defender/blob/6229384df9133674b1f60491b10e1df83c021a4c/pkg/config/model.go) | Input or control |
|---|---|---|
| `off` | Service stopped | Collectors, receiver and workload follow the same schedule. |
| `ssh` | `ssh_monitor` | Synthetic authentication log. |
| `web-recon` | `web_recon_monitor` | Marked records in a test HTTP log. |
| `web-brute` | `web_brute_monitor` | A second set of marked records in the same file. |
| `database` | `database_monitor` | Synthetic database log. |
| `resource` | `resource_monitor` | Periodic CPU and RAM polling. Measure snapshot writes separately. |
| `network` | `ebpf_monitors.network_antirecon` | Normal IPv4/TCP connections to two predefined test services on `target`. |
| `command` | `ebpf_monitors.user_command_controller` | An unprivileged local process runs two harmless test binaries. |
| `web` | `web-recon` + `web-brute` | Two readers share one source. |
| `logs` | `ssh` + `web` + `database` | All four log monitors. |
| `ebpf` | `network` + `command` | Both kernel monitors. |
| `all` | `logs` + `resource` + `ebpf` | All seven monitors together. |

Recursively expand JSON `include` entries into a union of monitors. Apply the profile's `modes` or both `agent_modes` if omitted. All monitors with a `mode` field in a group use the same mode. Only set `enabled` for `resource_monitor`. The `[null]` value for `off` and `resource` means one run each with no mode selection. This yields 6 × 2 individual variants, 4 × 2 group variants and two without a mode, for 22 in total.

The service runs by default. Generate complete YAML for each run. Explicitly disable unselected monitors and the exporter. Use `engine: syslog` with test paths for all logs, including the database. Save the effective YAML and its SHA-256. Keep thresholds, windows, ban durations and firewall implementation fixed within each `logger` and `blocker` pair. Check for residual firewall rules and ban database entries before each run.

Stop the service for `off`. With all monitors disabled, the [agent loop](https://github.com/open-defender/open-defender/blob/6229384df9133674b1f60491b10e1df83c021a4c/pkg/monitor/monitor.go) can exit and [systemd can restart it](https://github.com/open-defender/open-defender/blob/6229384df9133674b1f60491b10e1df83c021a4c/pkg/installer/installer.go). Each individual profile includes shared agent overhead. Adding individual results would count that overhead multiple times when estimating `all`.

## 2. Activity and calibration

Hold total activity constant across active workloads and vary the fraction of events marked as attack-like in each stream. Synthetic labels and test policy define these events. The experiment measures processing costs. It cannot establish the security of real services or detection accuracy.

| Load | Log lines/s | Marked share | Marked lines/s | Connections/s | Executions/s |
|---|---:|---:|---:|---:|---:|
| `idle` | 0 | N/A | 0 | 0 | 0 |
| `background` | 1,000 | 0% | 0 | 10 | 10 |
| `low` | 1,000 | 1% | 10 | 10 | 10 |
| `medium` | 1,000 | 10% | 100 | 10 | 10 |
| `high` | 1,000 | 50% | 500 | 10 | 10 |

- Generate 250 lines/s each for SSH and the database, plus 500 HTTP lines/s split evenly between the two categories. Reproduce the same distribution of record sizes and source IDs. Exclude passwords. Account for HTTP records that match both monitors.
- Apply fractions over 10-second intervals. At 1%, mark exactly one of 100 connections and one of 100 executions. Deliver logs over a persistent TCP connection on a separate service channel. Count service traffic separately. The executor on `target` accepts only predefined operation IDs.
- The network policy marks one of two test services. The command policy selects one of two binaries and a dedicated UID. Fix `resource` thresholds and count warnings and snapshots. In a separate experiment, compare polling with snapshot creation under controlled local CPU and RAM load.
- Follow the schedule independently of response time. Save planned, sent, received and completed counts and lag per stream. Keep the receiver and executor in separate cgroups outside the agent service, including during `off`.
- Pilot `off`, `all/logger` and `all/blocker` at every level. Repeat `off` with sparse and regular sampling to quantify collector overhead. If the generator limits throughput, fix the environment or reduce the rate across the matrix before freezing the version. Retain saturation caused by the agent on `target` as a result.

### Sources and enforcement checks

Set a minimum of 1,000 distinct test IPv4 sources on `loadgen` in `source_population`. Increase the population with `unique_ipv4`. Before running the suite, verify that `target` can distinguish the entire population on the internal network. A single shared address fails this check. Fix membership and scheduling before the run and keep them unchanged when blocks occur.

| Count | Interpretation |
|---|---|
| Distinct IPv4 sources before filtering on the `target` test interface | Confirms network source diversity. Exclude management and log delivery. |
| Distinct IPv4 sources in synthetic records | Measures the population seen by log monitors and ban tracking. Records continue on schedule after a ban. |
| Unique IPs with confirmed bans and peak simultaneous bans | Measures enforcement outcomes. A thousand sources need not produce a thousand simultaneous bans. |

Use disjoint address sets for logs and network tests. Exclude service addresses. Require the entire network population during the measurement window of `ip-1000` and active `reference` runs. For `idle` check readiness only before the run. The `smoke` suite checks functionality because 30 seconds at 10 connections/s allows only 300 attempts. When population checks apply, reject schedules with too few distinct sources in advance. If network observation is unavailable, mark the run `unsupported`. Synthetic records alone cannot validate a network test.

In `logger`, verify alerts and the absence of new bans. In `blocker`, compare decisions with [actual bans](https://github.com/open-defender/open-defender/blob/6229384df9133674b1f60491b10e1df83c021a4c/pkg/banpool/service.go) and test operation outcomes. Count new bans, extensions, removals, enforcement errors and denied allowed operations separately. For `command`, check the test program's result including expected `EPERM` independently of IPs. Exercise checks that can trigger bans in a diagnostic run on the same pair before restoring snapshots. Use neutral warmup traffic and leave `idle` quiet. Confirm no active test bans at measurement start.

## 3. Readiness and phases

Check the kernel version, cgroup v2, counter access, disk space and clock offset. Time each phase with the VM's monotonic clock from an agreed start. Record UTC and measured synchronization error.

| Phase | Duration | Procedure |
|---|---:|---|
| Readiness | 180 s | Run `open-defender -t`, compare `-s` with the matrix, start the service and verify selected monitors. For `off`, verify the process is absent. |
| Warmup | 30 s | Verify counters and steady rates without marked events. |
| Measurement | 180 s | Sample every second, including both boundaries for deltas. Only this phase contributes to the primary summary. |
| Drain | 30 s | Stop the input. Measure late events, remaining queue depth where available and memory recovery. |

[`-s` reads configuration](https://github.com/open-defender/open-defender/blob/6229384df9133674b1f60491b10e1df83c021a4c/pkg/app/app.go). Also check the PID, restart count, read errors, control records for each source and expected journal messages. Verify [XDP attachment](https://github.com/open-defender/open-defender/blob/6229384df9133674b1f60491b10e1df83c021a4c/pkg/ebpfmonitors/network_monitor.go) on the test interface itself. For `resource`, use a diagnostic profile to confirm polling with a test warning before taking the snapshot. Watch for errors during each run.

The [command controller](https://github.com/open-defender/open-defender/blob/6229384df9133674b1f60491b10e1df83c021a4c/README.md) requires BTF and active BPF LSM. Use guest namespaces present at startup. Confirm a control event after the 150 s activation delay. Elapsed time alone cannot establish readiness. Tag control and warmup events separately and account for their effect on threshold counters.

### Time budget

| Suite | Runs | Measurement per run | Total across all phases |
|---|---:|---:|---:|
| `smoke` | 5 | 30 s | 22 min 30 s |
| `ip-1000` | 5 | 15 min | 1 h 35 min |
| `quick` | 34 | 60 s | 2 h 50 min |
| `reference` | 22 × 5 × 5 = 550 | 180 s | 64 h 10 min |

`quick` measures each variant once. At `medium`, it covers all profiles. At the other four load levels, it compares `off`, `all/logger` and `all/blocker`.

After measurement, `ip-1000` checks a new TCP connection to the neutral port from the last marked IP and a control connection from the generator's service IP. Both connections run during drain. In `blocker`, the reconnect must fail and the corresponding firewall rule must record packets. In `off` and `logger`, both connections must succeed. The report includes the source IP and both outcomes.

Allow extra time for provisioning, restoration and export. The `ip-1000` suite runs `off`, `network/logger`, `network/blocker`, `all/logger` and `all/blocker` at `medium`. Each run takes 19 minutes across all phases. Single-repetition suites validate the environment and cannot establish regressions.

## 4. Required metrics

Find the systemd service's cgroup via `ControlGroup`. Follow the [cgroup v2](https://docs.kernel.org/admin-guide/cgroup-v2.html) and [procfs](https://docs.kernel.org/filesystems/proc.html) accounting rules. Save raw cumulative counters and actual sample timestamps.

| Scope | Calculation | Interpretation |
|---|---|---|
| Service and descendants | CPU = `100 × Δusage_usec / Δt_usec` from `cpu.stat` | 100% is one fully busy core. Two vCPUs can reach 200%. Also divide by the vCPU count to express a share of VM capacity. |
| Service and descendants | RAM = `memory.current / 2²⁰` MiB | Memory charged to the cgroup, including cache. Show `anon` and `file` from `memory.stat` separately. |
| Each VM | CPU = `100 × Δbusy / Δtotal` using the aggregate `cpu` line in `/proc/stat` | `busy = user + nice + system + irq + softirq` and `total = busy + idle + iowait + steal`. Range 0 to 100% of VM capacity. Avoid double counting `guest`. Report `steal` and `iowait` separately. |
| Each VM | RAM = `(MemTotal − MemAvailable) / 1024` MiB using KiB from `/proc/meminfo` | Estimate of occupied memory accounting for reclaimable cache. |

Service metrics are absent (`null`) for `off`. VM CPU includes kernel and helper activity. Some eBPF costs may fall outside the service cgroup, so show both scopes. Generator consumption is diagnostic and excluded from agent costs.

**Additional first-release metrics.** Record actual rates by source, schedule completion, expected and observed alerts, restarts, OOM events, CPU throttling, disk I/O and log volume. For unambiguous matches, measure p50/p95 latency from receipt to logging using a single clock on `target`. For threshold events, start at the input that satisfied the triggering condition.

Independently model expected alerts from received records, configuration, windows and counters since monitor startup. A marked record need not cause an alert. Track late events and journal rate limiting. Use `unknown` for ambiguous matches. A journal discrepancy alone cannot establish internal agent loss.

For both modes, record planned attempts, requests sent, observations before filtering, confirmed denials and successful completions. For `blocker` also measure p50/p95 time to enforcement, active bans over time and database size. Mark bans still in force at the end of the measurement window.

## 5. Quality checks and statistics

Proposed pilot tolerances are 2% deviation from scheduled attempts per active stream per phase and a clock offset of at most 100 ms. A confirmed, expected `blocker` denial counts as an attempt and is excluded from loss and saturation counts. The 2% tolerance does not apply to the source population. Cover at least 99% of expected measurement intervals. Verify zero test operations during `idle`. Freeze tolerances before the suite.

| Status | Condition | Reporting |
|---|---|---|
| `valid` | Ready, load sustained and counters within tolerances | Include in primary charts and paired comparisons. |
| `saturated` | Generator keeps pace but the target falls behind or demonstrably misses processing work | Mark separately with actual rates, CPU and RAM. |
| `failed` | Agent startup error on a supported host, confirmed policy violation, crash, OOM or restart | Include diagnostics, partial data and failure rate. |
| `invalid` | Generator failure, insufficient sources, clock drift, unreliable counters or unexplained delivery shortfall | Retain artifacts and exclusion reason. |
| `unsupported` | Missing kernel or hypervisor capability | Show the gap and mark the suite incomplete. |

1. Compute mean CPU from cumulative counters at the window boundaries and time-weighted mean RAM. For both, report p50, p95 and the maximum of one-second samples. Sampling may miss short peaks. Flag gaps and counter resets.
2. Subtract the same block's `off` mean from each `target` mean. Report CPU differences in percentage points of VM capacity and RAM in MiB. For example, 14% versus 11% adds 3 percentage points. Retain negative differences.
3. Show all five repetitions, the median and interquartile range. For differences, report the median of paired differences. Seconds within a run are dependent observations. Never replace a missing control with one from another block. Report valid pairs out of five and flag incomplete suites.
4. Compare input and configuration hashes, environments, collector versions and methodology versions before comparing releases. Separate suites with changed conditions. Report the highest verified sustainable level separately from the throughput limit, which requires its own test.
5. Within a profile and block, calculate `blocker − logger` for service and VM CPU and RAM. Show delivered rates and denial fractions alongside. The difference includes both enforcement costs and changes in load on the protected services.

## 6. Publishing results

Store each suite under `results/<run-id>/`.

| Files | Contents |
|---|---|
| `manifest.json`, `matrix.json` | Artifact versions and SHA-256, Git SHAs of both projects, OS, CPU, kernel, VM settings, hypervisor, timestamps, order and seed. |
| `runs/<id>/config.yaml`, `status.json` | Effective configuration, block, repetition, attempt, phase times, readiness checks and reasons for deviations. |
| `runs/<id>/metrics.csv`, `workload.csv`, `events.jsonl` | Timestamps, node, phase, units, workload counters and alerts. |
| `summary.csv`, `report.html`, `charts/*.svg` | Summary, filterable offline report and README charts. |

Provide five chart types with filters for agent mode and source count.

1. Separate CPU and RAM time series with phase boundaries and actual rates.
2. Profile-by-load heatmaps for median incremental CPU and RAM on `target`. Distinguish gaps and saturation from zeros.
3. Service CPU and RAM across individual monitors, groups and `all` with repetition points and interquartile ranges.
4. Requested and delivered rates, expected and observed alerts by load. Use distinct symbols for generator lag and target saturation.
5. Paired `logger` and `blocker` CPU and RAM charts, distinct network sources, active bans over time and confirmed denial fractions.
