# Open Defender Benchmarks

[English](README.md) · [Русский](README.ru.md) · **简体中文**

本开源基准测试项目旨在用两台 Linux 虚拟机测量 [Open Defender](https://github.com/open-defender/open-defender) 的 CPU 和内存开销。测试涵盖七个监控模块及其组合。对于支持记录（`logger`）和阻断（`blocker`）的模块，将分别测量两种模式的开销。

运行器和离线报告已可用于试运行。两台虚拟机上的实际测量仍需在配备 VirtualBox 的宿主机上验证。

新运行默认使用 `firewall_engine: xdp`，需要支持 XDP 的 Open Defender 二进制文件。`firewall` 套件单独比较 XDP 和 iptables。

## 开始试运行

安装 Go 1.24 或更新版本、Vagrant 和 VirtualBox。将 `vagrant` 和 `VBoxManage` 加入 PATH，并启用硬件虚拟化。使用支持 cgroup v2 和 BTF 且版本固定的 Linux amd64 Vagrant 镜像。根据矩阵指定的代码版本准备 Linux amd64 Open Defender 可执行文件并计算其 SHA-256。

```text
go run ./cmd/bench doctor
go run ./cmd/bench plan --suite smoke
go run ./cmd/bench run --suite smoke --agent PATH_TO_BINARY --agent-sha256 HEX_DIGEST --box-version VERSION
```

默认镜像名为 `bento/ubuntu-24.04`。配置目标虚拟机时，脚本按需在客户机内核中启用 BPF LSM 并重启客户机。如果通过 `--box NAME` 选择其他镜像，请使用已启用 BPF LSM 的镜像。请从仓库根目录运行命令。结果保存在 `results/<run-id>/`。打开 `report.html` 查看报告，或使用 `summary.csv` 分析。使用 `go run ./cmd/bench resume --run-id ID` 恢复中断的套件，使用 `go run ./cmd/bench report --input results/ID` 重建报告。

常规顺序为 `smoke`、`ip-1000` 和 `quick`。44 次运行的各阶段共需 4 小时 47 分 30 秒，另计虚拟机和构件操作。需要完整矩阵时，请显式运行 `reference`。

`monitors` 套件在中等负载下分别测试各监控模块及组合的受支持模式，并包含 `off` 对照。共 22 次运行，各阶段至少需要 1 小时 50 分钟，另计虚拟机操作。每种配置运行一次。这些比较也包含在 `quick` 中。

`firewall` 套件在阻断模式下比较网络模块和全部模块的 `iptables` 与 `xdp`，并包含 `off` 对照。五次运行的阶段共需 35 分钟，另计虚拟机操作。测试验证重复连接，并记录 XDP 接口及封禁数据库记录。需要支持 XDP 的 Open Defender 二进制文件。比较结果前请检查实际使用的是 native 还是 generic 模式。

使用 Python 3 从保存的汇总生成图表：

```text
python scripts/plot-summary.py results/<run-id>/summary.csv
```

打开该套件目录中的 `summary-charts/index.html`。图表展示各次运行和中位数，包括代理 CPU、内存以及目标虚拟机相对对照组的变化。各单模块结果包含代理的公共开销，不能直接相加。

可通过控制台或 `results/<run-id>/run.log` 查看进度。日志记录虚拟机准备步骤、运行编号与结果，以及按 UTC 表示的计划测量时段。每隔 30 秒输出一次 `WAIT`，显示仍在执行的命令及其耗时。

[启动脚本](scripts/)会计算代理文件的校验和，并依次运行选定的套件。未指定套件时，按常规顺序运行。从仓库根目录执行以下任一命令即可运行单个套件。

| 环境 | 示例 |
|---|---|
| Linux Bash | `bash scripts/run-benchmarks.sh /path/to/open-defender_amd64 smoke` |
| Windows PowerShell | `.\scripts\run-benchmarks.ps1 -AgentPath 'C:\Downloads\open-defender_amd64' -Suites smoke` |
| Windows 命令提示符 | `scripts\run-benchmarks.bat -AgentPath "C:\Downloads\open-defender_amd64" -Suites smoke` |

省略代理路径时，脚本会提示输入。Bash 中可用多个独立参数指定套件。Windows 中可用 `-Suites "smoke,quick"`。Windows 脚本默认给每台虚拟机分配一个 vCPU，可用 `-VmCpus 2` 调整。所有脚本默认使用 Bento 镜像版本 `202510.26.0`。

如果 Ubuntu 在 Windows 宿主机上的 VirtualBox 中启动停滞，请在开始新套件前在 PowerShell 中设置 `$env:BENCH_VM_CPUS = '1'`。两台虚拟机将各使用一个 vCPU。运行器将此设置写入清单，并在恢复套件时继续使用。请比较使用相同 vCPU 数量的运行结果。

### 离线运行

预先安装 Go、Vagrant 和 VirtualBox，将 Linux amd64 代理程序保存在本地，并在联网时缓存固定版本的镜像。

```text
vagrant box add bento/ubuntu-24.04 --box-version 202510.26.0 --provider=virtualbox --architecture=amd64
```

启动脚本使用本地 Go 工具链。运行器要求镜像已进入本地缓存，并禁用 Vagrant 更新检查。客户机配置使用镜像自带的工具。自定义镜像必须包含 `python3`、`iptables`、`ip6tables`、`tcpdump` 和 `ip`。两台虚拟机仍使用内部网络和宿主机的 SSH 转发。在 Windows 上，运行器会在套件运行期间请求系统保持唤醒。

GitHub 工作流使用标签为 `open-defender-bench` 的专用 Linux 运行器。在仓库变量中设置 `BENCH_AGENT_PATH`、`BENCH_AGENT_SHA256` 和 `BENCH_BOX_VERSION`。使用自定义镜像时设置 `BENCH_BOX`。试运行通过后，将 `BENCH_RUNNER_ENABLED` 设为 `true` 启用工作流。GitHub 会将 HTML、CSV 和 SVG 报告保存为构件。

- [开发计划与验收标准](docs/PLAN.zh-CN.md)
- [测量方法](docs/METHODOLOGY.zh-CN.md)
- [共用实验矩阵](profiles/reference.json)

## 并发数建议与负载图表

在 Windows 和 Linux 上，`go run ./cmd/bench doctor` 根据逻辑 CPU 总数的一半、物理内存总量的一半和当前可用内存推荐并发数。使用 `--resources-only` 可跳过工具检查。每个工作进程需要两台虚拟机，每台分配 `BENCH_VM_CPUS` 个虚拟 CPU（命令行默认 2，PowerShell 默认 1）。两台虚拟机共需 6 GiB 内存，另预留 512 MiB 开销。实际开销可能变化。

使用 `run --workers auto`、PowerShell 的 `-Workers auto` 或 Bash 的 `BENCH_WORKERS=auto` 自动选择并发数。资源不足时自动模式会在启动虚拟机前停止。默认仍为一个工作进程，可手动指定数量。

报告会自动生成离线图表 `load.html`。也可运行 `go run ./cmd/bench charts --input results/ID/summary.csv` 或传入结果目录，按负载或配置比较代理、目标机及负载生成器的 CPU 和内存中位数并导出 SVG。仅统计有效测试。

## 检测和封禁延迟

对于有效的测试，`summary.csv` 和 `report.html` 按监控器列出样本数以及以毫秒为单位的 p50、p95、p99（排名向上取整）。空白表示无可用样本。只有匹配成功的事件才参与统计。

**TimeToDetect** 的终点是目标机 journald 记录首条匹配告警的时间。起点分别为每个 IP 首次向 18182 端口发送的 SYN 到达时、同一 IP 在 60 秒内达到 5 条匹配记录的那批日志写入时，或 logger 模式下命令启动时（按 PID 匹配）。旧测试可通过 `ingress.txt` 和 `events.jsonl` 恢复网络检测延迟。

**TimeToBlock** 记录被标记命令从启动到收到权限拒绝的时间。在 `ip-1000` 和 `firewall` 的网络封禁模式中，计时从首次尝试连接标记端口开始，到该 IP 首次向普通端口发起失败握手为止，不计最后一次握手的超时等待。首次连接成功后，生成器每次暂停 10 毫秒，最多额外探测 50 次。这些探测会增加负载，但不计入计划连接数。只有对照连接成功，并且 iptables 有对应的丢包计数或 XDP 已挂载且数据库中有对应的封禁记录，才计入样本。请将样本数与 `network_timed_sources` 对照。未确认或超出探测窗口的封禁不计入统计。合成日志中的 IP 不做封禁探测。
