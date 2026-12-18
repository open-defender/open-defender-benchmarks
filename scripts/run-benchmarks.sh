#!/usr/bin/env bash
set -euo pipefail

if [[ ${1:-} == --help || ${1:-} == -h ]]; then
    printf '%s\n' \
        'Usage: bash scripts/run-benchmarks.sh [AGENT_PATH [SUITE ...]]' \
        'Default suites: smoke ip-1000 quick. Select reference explicitly for the full suite.' \
        'Optional environment variables: BENCH_BOX, BENCH_BOX_VERSION, BENCH_VM_CPUS, BENCH_WORKERS.'
    exit 0
fi

repo_root=$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)
agent=${1:-}
if (( $# > 0 )); then
    shift
fi
suites=("$@")
if (( ${#suites[@]} == 0 )); then
    suites=(smoke ip-1000 quick)
fi
for suite in "${suites[@]}"; do
    case "$suite" in
        smoke|ip-1000|quick|monitors|firewall|reference) ;;
        *) printf 'Unknown suite: %s\n' "$suite" >&2; exit 2 ;;
    esac
done

for dependency in go vagrant VBoxManage sha256sum; do
    if ! command -v "$dependency" >/dev/null 2>&1; then
        printf 'Command not found on PATH: %s\n' "$dependency" >&2
        exit 1
    fi
done

if [[ -z "$agent" ]]; then
    read -r -p 'Path to the Linux amd64 Open Defender binary: ' agent
fi
if [[ ! -f "$agent" ]]; then
    printf 'Open Defender binary not found: %s\n' "$agent" >&2
    exit 1
fi
agent_directory=$(CDPATH= cd -- "$(dirname -- "$agent")" && pwd -P)
agent="$agent_directory/$(basename -- "$agent")"
sha256_line=$(sha256sum < "$agent")
sha256=${sha256_line%% *}
box=${BENCH_BOX:-bento/ubuntu-24.04}
box_version=${BENCH_BOX_VERSION:-202510.26.0}
workers=${BENCH_WORKERS:-1}
if ! [[ "$workers" =~ ^[0-9]+$ ]] || (( workers < 1 )); then
    printf 'BENCH_WORKERS must be a positive integer: %s\n' "$workers" >&2
    exit 2
fi

cd -- "$repo_root"
export GOTOOLCHAIN=local GOPROXY=off
go run ./cmd/bench doctor
for suite in "${suites[@]}"; do
    printf '\nRunning %s\n' "$suite"
    go run ./cmd/bench run --suite "$suite" --agent "$agent" --agent-sha256 "$sha256" \
        --box "$box" --box-version "$box_version" --workers "$workers"
done
printf '\nReports are in %s/results\n' "$repo_root"
