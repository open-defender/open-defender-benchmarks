#!/bin/sh
set -eu
export DEBIAN_FRONTEND=noninteractive
apt-get update -q
apt-get install -y --no-install-recommends python3 iptables tcpdump
systemctl disable --now apt-daily.timer apt-daily-upgrade.timer || true
systemctl stop apt-daily.service apt-daily-upgrade.service || true
swapoff -a
mkdir -p /opt/odbench /etc/open-defender /var/open-defender
id odbench >/dev/null 2>&1 || useradd --system --no-create-home odbench
cat >/etc/systemd/system/open-defender.service <<'UNIT'
[Unit]
Description=Open Defender benchmark service
[Service]
ExecStart=/opt/odbench/open-defender
Restart=always
RestartSec=5
CPUAccounting=yes
MemoryAccounting=yes
UNIT
systemctl daemon-reload
