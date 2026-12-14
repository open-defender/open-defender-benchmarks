# Open Defender Benchmarks

**English** · [Русский](README.ru.md) · [简体中文](README.zh-CN.md)

An open benchmark for measuring the CPU and RAM costs of [Open Defender](https://github.com/open-defender/open-defender) on two Linux VMs. The design covers seven monitors individually and in groups, with separate measurements for logging (`logger`) and blocking (`blocker`) where supported.

The benchmark runner and offline report are available for a pilot. The live two-VM measurements still need validation on a VirtualBox host.

## Run a pilot

Install Go 1.24 or newer, Vagrant and VirtualBox. Put `vagrant` and `VBoxManage` on PATH and enable hardware virtualization. Use a versioned Linux amd64 Vagrant box with cgroup v2, BTF and active BPF LSM. Prepare a Linux amd64 Open Defender binary from the revision in the matrix and record its SHA-256.

```text
go run ./cmd/bench doctor
go run ./cmd/bench plan --suite smoke
go run ./cmd/bench run --suite smoke --agent PATH_TO_BINARY --agent-sha256 HEX_DIGEST --box-version VERSION
```

The default box name is `bento/ubuntu-24.04`. Pass `--box NAME` to select a validated alternative if the default image lacks BPF LSM. Run from the repository root. Results go to `results/<run-id>/`. Open `report.html` or use `summary.csv` for analysis. Use `go run ./cmd/bench resume --run-id ID` to continue an interrupted run and `go run ./cmd/bench report --input results/ID` to rebuild its report.

After the smoke suite passes, run `ip-1000` to verify the source population across 15 minutes per trial. Use `reference` for the full matrix.

The GitHub workflow uses a dedicated Linux runner with the `open-defender-bench` label. Set `BENCH_AGENT_PATH`, `BENCH_AGENT_SHA256` and `BENCH_BOX_VERSION` in repository variables. Set `BENCH_BOX` for a custom image. Enable the workflow with `BENCH_RUNNER_ENABLED=true` after the runner passes the local pilot. The workflow uploads the HTML, CSV and SVG reports.

- [Implementation plan and acceptance criteria](docs/PLAN.md)
- [Measurement methodology](docs/METHODOLOGY.md)
- [Shared experiment matrix](profiles/reference.json)
