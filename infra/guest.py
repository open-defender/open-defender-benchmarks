#!/usr/bin/env python3
"""Replay synthetic records and ordinary connections inside the fixed VM pair."""

import concurrent.futures
from collections import deque
import csv
import http.server
import ipaddress
import json
import os
import pathlib
import pwd
import random
import shlex
import signal
import socket
import socketserver
import sqlite3
import subprocess
import sys
import threading
import time
import urllib.request

ROOT = pathlib.Path("/opt/odbench")
SETTINGS = pathlib.Path("/tmp/odbench-settings.json")
TARGET, GENERATOR = "172.30.0.2", "172.30.0.3"
NORMAL_PORT, MARKED_PORT, LOG_PORT = 18181, 18182, 18183
STREAMS = {"auth": "auth_lines", "web": "web_lines", "database": "database_lines"}
FIXTURE_BANK = {"auth": 0, "recon": 1, "brute": 2, "database": 3}
SERVICE = "open-defender.service"


def command(*args, trace=False, **kwargs):
    if trace:
        print(f"[guest setup] {shlex.join(args)}", flush=True)
    return subprocess.check_output(args, text=True, **kwargs).strip()


def iface(address):
    for device in json.loads(command("ip", "-j", "address", "show")):
        if any(info["local"] == address for info in device.get("addr_info", [])):
            return device["ifname"]
    raise RuntimeError(f"internal interface with {address} was not found")


def sources(count):
    return [str(ipaddress.IPv4Address("172.30.1.1") + i) for i in range(count)]


def scheduled_addresses(settings):
    rng = random.Random(settings["Trial"]["Seed"])
    addresses = sources(settings["Sources"])
    rng.shuffle(addresses)
    return addresses, rng.randrange(2048)


def last_marked_source(settings):
    addresses, _ = scheduled_addresses(settings)
    rate = settings["Rates"]["test_connections"]
    marked = settings["Load"]["marked_percent"]
    for index in range(settings["Trial"]["Measure"] * rate - 1, -1, -1):
        if index * marked % 100 < marked:
            return addresses[index % len(addresses)]
    return None


def setup(role, count):
    print(f"[{role}] Checking the test interface and disabling swap", flush=True)
    device = iface(GENERATOR if role == "loadgen" else TARGET)
    command("swapoff", "-a", trace=True)
    if not pathlib.Path("/sys/fs/cgroup/cgroup.controllers").exists():
        raise RuntimeError("cgroup v2 is required")
    if role == "loadgen":
        print(f"[{role}] Adding {count} test addresses to {device}", flush=True)
        aliases = "".join(f"address add {address}/32 dev {device}\n" for address in sources(count))
        command("ip", "-batch", "-", input=aliases, trace=True)
    else:
        print(f"[{role}] Preparing local test executables and snapshot directory", flush=True)
        for label in ("neutral", "marked"):
            path = ROOT / f"odbench-{label}"
            path.write_bytes(pathlib.Path("/usr/bin/true").read_bytes())
            path.chmod(0o755)
        (ROOT / "snapshots").mkdir(exist_ok=True)
    # Install the allow rules before changing the policy of the live SSH connection.
    print(f"[{role}] Applying guest egress rules on {device}", flush=True)
    command("iptables", "-A", "OUTPUT", "-m", "conntrack", "--ctstate", "ESTABLISHED,RELATED", "-j", "ACCEPT", trace=True)
    command("iptables", "-A", "OUTPUT", "-o", "lo", "-j", "ACCEPT", trace=True)
    command("iptables", "-A", "OUTPUT", "-o", device, "-d", "172.30.0.0/19", "-j", "ACCEPT", trace=True)
    command("iptables", "-P", "OUTPUT", "DROP", trace=True)
    command("ip6tables", "-P", "OUTPUT", "DROP", trace=True)
    print(f"[{role}] Guest setup complete", flush=True)


def prepare(settings):
    print("[target] Preparing test logs and Open Defender service", flush=True)
    for stream in STREAMS:
        (ROOT / f"{stream}.log").touch()
    trial = settings["Trial"]
    if trial["Profile"] == "off":
        command("systemctl", "stop", SERVICE)
        print("[target] Open Defender stopped for the control trial", flush=True)
        return
    if "ebpf_monitors.user_command_controller" in trial["Monitors"]:
        lsm = pathlib.Path("/sys/kernel/security/lsm")
        if not (lsm.exists() and "bpf" in lsm.read_text().strip().split(",")
                and pathlib.Path("/sys/kernel/btf/vmlinux").exists()):
            raise RuntimeError("the guest needs BTF and active BPF LSM")
    pathlib.Path("/etc/open-defender/config.yaml").write_bytes(
        pathlib.Path("/tmp/odbench-config.yaml").read_bytes())
    print("[target] Checking the Open Defender configuration", flush=True)
    command(str(ROOT / "open-defender"), "-t")
    print(command(str(ROOT / "open-defender"), "-s"), flush=True)
    command("systemctl", "start", SERVICE)
    print("[target] Open Defender service started", flush=True)


def wait_until(deadline):
    time.sleep(max(0, deadline - time.monotonic()))


def fields(path):
    return dict(line.split()[:2] for line in path.read_text().splitlines() if line.strip())


def collect(start, seconds, service):
    path = None
    if service:
        group = command("systemctl", "show", "-p", "ControlGroup", "--value", SERVICE)
        if group:
            path = pathlib.Path("/sys/fs/cgroup") / group.lstrip("/")
    with (ROOT / "metrics.csv").open("w", newline="") as output:
        writer = csv.writer(output)
        writer.writerow(["elapsed_s", "busy_ticks", "total_ticks", "ram_kib", "usage_usec",
                         "memory_bytes", "steal_ticks", "iowait_ticks", "anon_bytes",
                         "file_bytes", "oom_kill", "throttled_usec"])
        for tick in range(seconds + 1):
            wait_until(start + tick)
            elapsed = time.monotonic() - start
            cpu = list(map(int, pathlib.Path("/proc/stat").read_text().splitlines()[0].split()[1:9]))
            mem = fields(pathlib.Path("/proc/meminfo"))
            service_fields = [""] * 6
            if path:
                try:
                    cstat, memstat = fields(path / "cpu.stat"), fields(path / "memory.stat")
                    service_fields = [
                        cstat["usage_usec"], (path / "memory.current").read_text().strip(),
                        memstat["anon"], memstat["file"], fields(path / "memory.events")["oom_kill"],
                        cstat.get("throttled_usec", "0")]
                except FileNotFoundError:
                    pass
            writer.writerow([f"{elapsed:.6f}", sum(cpu[i] for i in (0, 1, 2, 5, 6)),
                             sum(cpu), int(mem["MemTotal:"]) - int(mem["MemAvailable:"]),
                             *service_fields[:2], cpu[7], cpu[4], *service_fields[2:]])


class TCPServer(socketserver.ThreadingTCPServer):
    allow_reuse_address = True
    daemon_threads = True


class Probe(socketserver.BaseRequestHandler):
    def handle(self):
        self.request.sendall(b"ok")


def record_thresholds(records, written, pending, starts):
    # Match tries=5 and window_seconds=60 in agentConfig. Each log has its own IP bank.
    for record in records:
        if " match " not in record:
            continue
        ip = record.rsplit(" ", 1)[1]
        if ip in starts:
            continue
        window = pending.setdefault(ip, deque(maxlen=5))
        window.append(written)
        if len(window) == 5 and written - window[0] <= 60_000_000:
            starts[ip] = written
            del pending[ip]


def receiver(start, finish):
    pending = {}
    counts = {"LogLines": 0, "Executed": 0, "Denied": 0, "Errors": 0,
              "LogStartUs": {}, "CommandStartUs": {}, "CommandBlockUs": []}
    account = pwd.getpwnam("odbench")

    class Receiver(http.server.BaseHTTPRequestHandler):
        def do_POST(self):
            size = int(self.headers.get("Content-Length", "0"))
            if (self.path != "/fixtures" or self.client_address[0] != GENERATOR
                    or not 0 < size <= 1_000_000):
                self.send_error(400)
                return
            body = json.loads(self.rfile.read(size))
            measured = 0 <= body["tick"] < finish - start
            for stream in STREAMS:
                records = body[stream]
                with (ROOT / f"{stream}.log").open("a") as output:
                    data = "\n".join(records) + "\n"
                    written = time.time_ns() // 1000
                    output.write(data)
                if measured:
                    counts["LogLines"] += len(records)
                    record_thresholds(records, written, pending, counts["LogStartUs"])
            for mark in body["execute"]:
                name = "odbench-marked" if mark else "odbench-neutral"
                stamp = time.time_ns() // 1000
                started = time.monotonic_ns()
                try:
                    with subprocess.Popen([str(ROOT / name)], user=account.pw_uid, group=account.pw_gid) as proc:
                        try:
                            if proc.wait(timeout=1):
                                raise subprocess.CalledProcessError(proc.returncode, proc.args)
                        except subprocess.TimeoutExpired:
                            proc.kill()
                            raise
                    if measured:
                        counts["Executed"] += 1
                        if mark:
                            counts["CommandStartUs"][proc.pid] = stamp
                except PermissionError:
                    if measured:
                        counts["Denied"] += 1
                        if mark:
                            counts["CommandBlockUs"].append((time.monotonic_ns() - started) // 1000)
                except subprocess.SubprocessError:
                    if measured:
                        counts["Errors"] += 1
            self.send_response(204)
            self.end_headers()

        def log_message(self, *_args):
            return

    return http.server.HTTPServer((TARGET, LOG_PORT), Receiver), counts


def target(settings, start, epoch):
    trial = settings["Trial"]
    service = trial["Profile"] != "off"
    finish = start + trial["Measure"]
    server, counts = receiver(start, finish)
    servers = [server, TCPServer((TARGET, NORMAL_PORT), Probe), TCPServer((TARGET, MARKED_PORT), Probe)]
    for item in servers:
        threading.Thread(target=item.serve_forever, daemon=True).start()
    source_set = set(sources(settings["Sources"]))
    capture_path = ROOT / "ingress.txt"
    with capture_path.open("w") as capture:
        observer = subprocess.Popen(
            ["tcpdump", "-l", "-nn", "-tt", "-i", iface(TARGET), "tcp",
             "and", "dst", "host", TARGET, "and", "dst", "portrange", f"{NORMAL_PORT}-{MARKED_PORT}"],
            stdout=capture, stderr=subprocess.DEVNULL)
        try:
            collect(start, trial["Measure"], service)
            wait_until(finish + settings["Timing"]["drain"])
        finally:
            observer.send_signal(signal.SIGINT)
            observer.wait(timeout=10)
            for item in servers:
                item.shutdown()
                item.server_close()
    if observer.returncode != 0:
        raise RuntimeError("ingress observation failed")
    unique = set()
    for line in capture_path.read_text().splitlines():
        parts = line.split()
        if len(parts) > 5 and parts[1] == "IP" and epoch <= float(parts[0]) < epoch + trial["Measure"]:
            address = parts[2].rsplit(".", 1)[0]
            if address in source_set:
                unique.add(address)
    counts["Unique"] = len(unique)
    counts["Active"] = subprocess.run(["systemctl", "is-active", "--quiet", SERVICE]).returncode == 0
    counts["Restarts"] = int(command("systemctl", "show", "-p", "NRestarts", "--value", SERVICE))
    rules = command("iptables", "-S", "INPUT").splitlines()
    counts["BanRules"] = sum("-j DROP" in line or "-j REJECT" in line for line in rules)
    (ROOT / "firewall.txt").write_text(command("iptables", "-L", "INPUT", "-n", "-v", "-x") + "\n")
    if trial.get("FirewallEngine") == "xdp" and service:
        source = last_marked_source(settings)
        link_info = json.loads(command("ip", "-j", "-details", "link", "show", "dev", iface(TARGET)))[0]
        banned = []
        if source is not None and trial["Mode"] == "blocker":
            with sqlite3.connect("file:/var/open-defender/blocked.db?mode=ro", uri=True) as db:
                banned = [ip for ip, in db.execute("SELECT ip FROM bans") if ip in source_set]
        evidence = {"Source": source, "Banned": source in banned, "NetworkBans": banned,
                    "Attached": bool(link_info.get("xdp")),
                    "Interface": link_info}
        (ROOT / "xdp-evidence.json").write_text(json.dumps(evidence) + "\n")
    return counts


def probe(address, marked, *, handshake_only=False):
    try:
        with socket.create_connection((TARGET, MARKED_PORT if marked else NORMAL_PORT),
                                      timeout=0.4, source_address=(address, 0)) as conn:
            return handshake_only or conn.recv(2) == b"ok"
    except (TimeoutError, ConnectionError):
        return False


def timed_probe(address, samples):
    """Keep the original workload result separate from the extra handshake checks."""
    start = time.monotonic_ns()
    connected = probe(address, True)
    if connected:
        for _ in range(50):
            time.sleep(0.01)
            elapsed = (time.monotonic_ns() - start) // 1000
            if not probe(address, False, handshake_only=True):
                if probe(GENERATOR, False, handshake_only=True):
                    samples[address] = elapsed
                break
    return connected


def batch(settings, tick, marked, offset):
    rates = settings["Rates"]
    body = {}
    for stream, rate_key in STREAMS.items():
        records = []
        for i in range(rates[rate_key]):
            index = tick * rates[rate_key] + i
            label = stream
            if stream == "web":
                label = "recon" if i < rates[rate_key] // 2 else "brute"
            is_marked = (index * marked % 100) < marked
            source = FIXTURE_BANK[label if stream == "web" else stream] * 8192
            source += (index // 100) % settings["Sources"] + offset
            address = ipaddress.IPv4Address("198.18.0.1") + source
            prefix = "ssh" if label == "auth" else label
            records.append(f"{prefix} {'match' if is_marked else 'normal'} {address}")
        body[stream] = records
    body["execute"] = [(tick * rates["test_executions"] + i) * marked % 100 < marked
                       for i in range(rates["test_executions"])]
    return body


def send(body):
    request = urllib.request.Request(f"http://{TARGET}:{LOG_PORT}/fixtures",
                                     data=json.dumps(body).encode("utf-8"), method="POST")
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    with opener.open(request, timeout=2) as response:
        if response.status != 204:
            raise RuntimeError("receiver did not acknowledge the batch")


def generate(settings, start):
    trial, timing, load = settings["Trial"], settings["Timing"], settings["Load"]
    marked_percent = load["marked_percent"]
    addresses, offset = scheduled_addresses(settings)
    counts = {"Attempts": 0, "Connected": 0, "Errors": 0}
    last_marked_address = None
    time_blocks = (trial.get("CheckReconnect") and trial.get("Mode") == "blocker"
                   and "ebpf_monitors.network_antirecon" in trial["Monitors"])
    timed = set()
    samples = {}
    with concurrent.futures.ThreadPoolExecutor(max_workers=1) as collector, \
            concurrent.futures.ThreadPoolExecutor(max_workers=16) as workers, \
            concurrent.futures.ThreadPoolExecutor(max_workers=1) as log_worker:
        sampled = collector.submit(collect, start, trial["Measure"], False)
        if load["Active"]:
            rate = settings["Rates"]["test_connections"]
            pending = []
            for tick in range(-timing["warmup"], trial["Measure"]):
                wait_until(start + tick)
                marked = marked_percent if tick >= 0 else 0
                records = batch(settings, abs(tick), marked, offset)
                records["tick"] = tick
                posted = log_worker.submit(send, records)
                probes = []
                for i in range(rate):
                    wait_until(start + tick + i / rate)
                    index = max(0, tick) * rate + i
                    selected = (index * marked % 100) < marked
                    address = addresses[index % len(addresses)]
                    if selected:
                        last_marked_address = address
                    if time_blocks and selected and address not in timed:
                        timed.add(address)
                        probes.append(workers.submit(timed_probe, address, samples))
                    else:
                        probes.append(workers.submit(probe, address, selected))
                if tick >= 0:
                    counts["Attempts"] += len(probes)
                pending.append((tick, posted, probes))
                while pending and pending[0][1].done() and all(p.done() for p in pending[0][2]):
                    settle(counts, *pending.pop(0))
            for entry in pending:
                settle(counts, *entry)
        sampled.result()
    if time_blocks:
        counts["NetworkBlockUs"] = samples
        counts["NetworkTimed"] = len(timed)
    if trial.get("CheckReconnect") and last_marked_address is not None:
        # Leave time for the last alert to be processed and keep these
        # connections outside the measurement and source-population window.
        wait_until(start + trial["Measure"] + 2)
        counts["Reconnect"] = {
            "Source": last_marked_address,
            "Connected": probe(last_marked_address, False, handshake_only=True),
            "ControlConnected": probe(GENERATOR, False, handshake_only=True),
        }
    return counts


def settle(counts, tick, posted, probes):
    try:
        posted.result()
    except (OSError, RuntimeError):
        if tick >= 0:
            counts["Errors"] += 1
    for probe_result in probes:
        sent = probe_result.result()
        if tick >= 0 and sent:
            counts["Connected"] += 1


def main():
    action = sys.argv[1]
    if action == "setup":
        setup(sys.argv[2], int(sys.argv[3]))
        return
    settings = json.loads(SETTINGS.read_text())
    if action == "prepare":
        prepare(settings)
        return
    if action != "run" or sys.argv[2] not in ("target", "loadgen"):
        raise ValueError("invalid guest action")
    epoch = int(sys.argv[3]) + settings["Timing"]["readiness"] + settings["Timing"]["warmup"]
    start = time.monotonic() + epoch - time.time()
    if start - time.monotonic() <= settings["Timing"]["warmup"]:
        raise RuntimeError("guest started too late for warmup")
    role = sys.argv[2]
    print(f"[{role}] Guest workload scheduled; first sample in {start - time.monotonic():.0f}s", flush=True)
    counts = target(settings, start, epoch) if role == "target" else generate(settings, start)
    (ROOT / "workload.json").write_text(json.dumps(counts) + "\n")
    print(f"[{role}] Guest workload complete; measurements ready", flush=True)


if __name__ == "__main__":
    main()
