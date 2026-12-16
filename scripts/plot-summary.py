#!/usr/bin/env python3
"""Generate offline SVG charts from a benchmark summary.csv."""

import argparse
import csv
import html
import math
import pathlib
import statistics
import sys


METRICS = (
    ("service_cpu_pct_one_core", "Agent CPU", "% of one CPU"),
    ("service_ram_mib", "Agent RAM", "MiB"),
    ("delta_cpu_pp", "Target CPU change relative to off", "percentage points"),
    ("delta_ram_mib", "Target RAM change relative to off", "MiB"),
)
COLORS = {"logger": "#2563eb", "blocker": "#d97706", "": "#64748b"}


def chart(rows, field, title, unit, load):
    groups = {}
    for row in rows:
        if row["status"] != "valid" or row["load"] != load or not row.get(field):
            continue
        try:
            value = float(row[field])
        except ValueError as exc:
            raise ValueError(f"invalid {field} in run {row.get('id', '?')}") from exc
        if not math.isfinite(value):
            raise ValueError(f"non-finite {field} in run {row.get('id', '?')}")
        groups.setdefault((row["profile"], row["mode"]), []).append(value)

    height = max(150, 100 + len(groups) * 32)
    values = [value for group in groups.values() for value in group]
    minimum = min([0, *values])
    maximum = max([0, *values])
    if minimum == maximum:
        maximum = minimum + 1
    scale = lambda value: 300 + 420 * (value - minimum) / (maximum - minimum)
    parts = [
        f'<svg xmlns="http://www.w3.org/2000/svg" width="900" height="{height}" viewBox="0 0 900 {height}">',
        '<rect width="100%" height="100%" fill="white"/>',
        '<g font-family="Arial,sans-serif" fill="#172235">',
        f'<text x="20" y="28" font-size="18">{html.escape(title)} ({html.escape(unit)})</text>',
        f'<text x="20" y="51" font-size="12">Load: {html.escape(load)}. Valid runs only. Bars show medians, dots show runs.</text>',
        f'<line x1="{scale(0):.2f}" x2="{scale(0):.2f}" y1="66" y2="{height - 15}" stroke="#94a3b8"/>',
    ]
    if not groups:
        parts.append('<text x="20" y="88" font-size="14">No valid measurements</text>')
    for index, ((profile, mode), samples) in enumerate(sorted(groups.items())):
        y = 81 + index * 32
        median = statistics.median(samples)
        zero, end = scale(0), scale(median)
        label = f"{profile} / {mode or 'enabled'}"
        parts.append(f'<text x="20" y="{y + 4}" font-size="13">{html.escape(label)} (n={len(samples)})</text>')
        parts.append(f'<rect x="{min(zero, end):.2f}" y="{y - 9}" width="{abs(end-zero):.2f}" height="18" fill="{COLORS.get(mode, "#64748b")}"/>')
        for sample in samples:
            parts.append(f'<circle cx="{scale(sample):.2f}" cy="{y}" r="3" fill="#172235"><title>{sample:.3f}</title></circle>')
        parts.append(f'<text x="745" y="{y + 4}" font-size="13">{median:+.3f}</text>')
    parts.append("</g></svg>")
    return "\n".join(parts)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("summary", type=pathlib.Path, help="path to summary.csv")
    parser.add_argument("--output", type=pathlib.Path, help="output directory (default: summary directory/summary-charts)")
    args = parser.parse_args()
    with args.summary.open(encoding="utf-8-sig", newline="") as source:
        reader = csv.DictReader(source)
        required = {"status", "load", "profile", "mode", *(item[0] for item in METRICS)}
        missing = required.difference(reader.fieldnames or [])
        if missing:
            parser.error("missing CSV columns: " + ", ".join(sorted(missing)))
        rows = list(reader)
    loads = sorted({row["load"] for row in rows if row["load"]})
    output = args.output or args.summary.parent / "summary-charts"
    output.mkdir(parents=True, exist_ok=True)
    links = []
    for index, load in enumerate(loads, 1):
        for field, title, unit in METRICS:
            filename = f"load-{index}-{field}.svg"
            (output / filename).write_text(chart(rows, field, title, unit, load), encoding="utf-8")
            links.append((load, title, filename))
    excluded = sum(row["status"] != "valid" for row in rows)
    page = ['<!doctype html><html lang="en"><meta charset="utf-8"><title>Benchmark charts</title>',
            '<style>body{font:16px system-ui;margin:2em;color:#172235}img{max-width:100%;height:auto}section{margin-bottom:2em}</style>',
            '<h1>Benchmark summary</h1>',
            f'<p>Source: {html.escape(args.summary.name)}. Excluded runs: {excluded}. Each chart uses one load level.</p>']
    if not links:
        page.append("<p>No load levels found in the summary.</p>")
    for load, title, filename in links:
        page.append(f'<section><h2>{html.escape(load)}: {html.escape(title)}</h2><img src="{filename}" alt="{html.escape(title)}"></section>')
    page.append("</html>")
    (output / "index.html").write_text("\n".join(page), encoding="utf-8")
    print(output / "index.html")


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError, csv.Error) as error:
        print(f"Error: {error}", file=sys.stderr)
        sys.exit(1)
