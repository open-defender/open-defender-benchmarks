# Open Defender Benchmarks

[English](README.md) · [Русский](README.ru.md) · **简体中文**

本开源基准测试项目旨在用两台 Linux 虚拟机测量 [Open Defender](https://github.com/open-defender/open-defender) 的 CPU 和内存开销。测试涵盖七个监控模块及其组合。对于支持记录（`logger`）和阻断（`blocker`）的模块，将分别测量两种模式的开销。

运行器和离线报告已可用于试运行。两台虚拟机上的实际测量仍需在配备 VirtualBox 的宿主机上验证。

## 开始试运行

安装 Go 1.24 或更新版本、Vagrant 和 VirtualBox。将 `vagrant` 和 `VBoxManage` 加入 PATH，并启用硬件虚拟化。使用固定版本的 Linux amd64 Vagrant 镜像，确保支持 cgroup v2、BTF 并启用 BPF LSM。根据矩阵指定的代码版本准备 Linux amd64 Open Defender 可执行文件并计算其 SHA-256。

```text
go run ./cmd/bench doctor
go run ./cmd/bench plan --suite smoke
go run ./cmd/bench run --suite smoke --agent PATH_TO_BINARY --agent-sha256 HEX_DIGEST --box-version VERSION
```

默认镜像名为 `bento/ubuntu-24.04`。若默认镜像未启用 BPF LSM，可通过 `--box NAME` 选择经过验证的其他镜像。请从仓库根目录运行命令。结果保存在 `results/<run-id>/`。打开 `report.html` 查看报告，或使用 `summary.csv` 分析。使用 `go run ./cmd/bench resume --run-id ID` 恢复中断的套件，使用 `go run ./cmd/bench report --input results/ID` 重建报告。

`smoke` 通过后，运行 `ip-1000`，在每次 15 分钟的测量中验证来源数量。完整矩阵使用 `reference`。

GitHub 工作流使用标签为 `open-defender-bench` 的专用 Linux 运行器。在仓库变量中设置 `BENCH_AGENT_PATH`、`BENCH_AGENT_SHA256` 和 `BENCH_BOX_VERSION`。使用自定义镜像时设置 `BENCH_BOX`。试运行通过后，将 `BENCH_RUNNER_ENABLED` 设为 `true` 启用工作流。GitHub 会将 HTML、CSV 和 SVG 报告保存为构件。

- [开发计划与验收标准](docs/PLAN.zh-CN.md)
- [测量方法](docs/METHODOLOGY.zh-CN.md)
- [共用实验矩阵](profiles/reference.json)
