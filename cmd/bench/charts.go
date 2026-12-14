package main

import (
	"fmt"
	"html"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func quantile(sorted []float64, q float64) float64 {
	position := float64(len(sorted)-1) * q
	left, right := int(math.Floor(position)), int(math.Ceil(position))
	return sorted[left] + (sorted[right]-sorted[left])*(position-float64(left))
}

func writeDeltaChart(dir, name, heading, unit string, rows []reportRow, metric func(reportRow) *float64) error {
	groups := map[string][]float64{}
	limit := 0.0
	for _, row := range rows {
		if value := metric(row); value != nil {
			key := row.Trial.Profile + " / " + row.Trial.Mode + " / " + row.Trial.Load
			groups[key] = append(groups[key], *value)
			limit = max(limit, math.Abs(*value))
		}
	}
	limit = max(limit, 0.001)
	keys := make([]string, 0, len(groups))
	for key := range groups {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	height := max(106, 66+24*len(keys))
	x := func(value float64) float64 { return 610 + 320*value/limit }
	var svg strings.Builder
	fmt.Fprintf(&svg, `<svg xmlns="http://www.w3.org/2000/svg" width="1040" height="%d" viewBox="0 0 1040 %d" role="img"><title>%s</title><rect width="100%%" height="100%%" fill="#ffffff"/><g font-family="system-ui,sans-serif" fill="#172235"><text x="16" y="25" font-size="18">%s (%s)</text>`,
		height, height, html.EscapeString(heading), html.EscapeString(heading), html.EscapeString(unit))
	fmt.Fprintf(&svg, `<line x1="610" y1="46" x2="610" y2="%d" stroke="#64748b"/><text x="606" y="42" font-size="12">0</text>`, height-14)
	if len(keys) == 0 {
		svg.WriteString(`<text x="16" y="74">No valid pairs</text>`)
	}
	for i, key := range keys {
		values := groups[key]
		slices.Sort(values)
		y := 58 + i*24
		fmt.Fprintf(&svg, `<text x="16" y="%d" font-size="12">%s (n=%d)</text>`, y+4, html.EscapeString(key), len(values))
		fmt.Fprintf(&svg, `<line x1="%.2f" x2="%.2f" y1="%d" y2="%d" stroke="#2563eb" stroke-width="5"/>`, x(quantile(values, .25)), x(quantile(values, .75)), y, y)
		for _, value := range values {
			fmt.Fprintf(&svg, `<circle cx="%.2f" cy="%d" r="2" fill="#0891b2"/>`, x(value), y)
		}
		median := quantile(values, .50)
		fmt.Fprintf(&svg, `<circle cx="%.2f" cy="%d" r="4" fill="#172235"><title>Median %.3f %s</title></circle><text x="950" y="%d" font-size="12">%+.3f</text>`, x(median), y, median, html.EscapeString(unit), y+4, median)
	}
	svg.WriteString("</g></svg>\n")
	return os.WriteFile(filepath.Join(dir, name), []byte(svg.String()), 0644)
}

func writeCharts(dir string, rows []reportRow) error {
	path := filepath.Join(dir, "charts")
	if err := os.MkdirAll(path, 0755); err != nil {
		return err
	}
	charts := []struct {
		name, title, unit string
		metric            func(reportRow) *float64
	}{
		{"target-cpu.svg", "Target CPU overhead relative to off", "pp", func(row reportRow) *float64 { return row.DeltaCPU }},
		{"target-ram.svg", "Target RAM overhead relative to off", "MiB", func(row reportRow) *float64 { return row.DeltaRAM }},
		{"mode-cpu.svg", "Target CPU difference between blocker and logger", "pp", func(row reportRow) *float64 { return row.ModeCPU }},
		{"mode-ram.svg", "Target RAM difference between blocker and logger", "MiB", func(row reportRow) *float64 { return row.ModeRAM }},
	}
	for _, chart := range charts {
		if err := writeDeltaChart(path, chart.name, chart.title, chart.unit, rows, chart.metric); err != nil {
			return err
		}
	}
	return nil
}
