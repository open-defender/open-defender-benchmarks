#!/bin/sh
set -eu
for tool in python3 iptables ip6tables tcpdump ip; do
    if ! command -v "$tool" >/dev/null 2>&1; then
        echo "Offline provisioning requires $tool in the Vagrant box. Install it in the image before benchmarking." >&2
        exit 1
    fi
done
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

if [ "${1:-}" = enable-bpf-lsm ]; then
    active=$(cat /sys/kernel/security/lsm)
    if ! printf ',%s,\n' "$active" | grep -q ',bpf,'; then
        if ! grep -qx 'CONFIG_BPF_LSM=y' "/boot/config-$(uname -r)"; then
            echo 'The Ubuntu guest kernel lacks CONFIG_BPF_LSM=y.' >&2
            exit 1
        fi
        case "$active" in
            ''|*[!a-zA-Z0-9_,]*) echo 'Cannot read the active guest LSM list.' >&2; exit 1 ;;
        esac
        mkdir -p /etc/default/grub.d
        cat >/etc/default/grub.d/99-odbench-bpf-lsm.cfg <<CONFIG
GRUB_CMDLINE_LINUX="\$(printf '%s\n' "\${GRUB_CMDLINE_LINUX:-}" | sed -E 's/(^|[[:space:]])lsm=[^[:space:]]+/\1/g') lsm=$active,bpf"
GRUB_CMDLINE_LINUX_DEFAULT="\$(printf '%s\n' "\${GRUB_CMDLINE_LINUX_DEFAULT:-}" | sed -E 's/(^|[[:space:]])lsm=[^[:space:]]+/\1/g')"
CONFIG
        update-grub
    fi
fi
