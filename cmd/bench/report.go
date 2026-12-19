package main

import (
	"encoding/csv"
	"errors"
	"fmt"
	"html/template"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
)

type sample struct {
	Elapsed, Busy, Total, RAM, CPU, Memory float64
	Service                                bool
}

func metrics(path string) ([]sample, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	reader := csv.NewReader(file)
	head, err := reader.Read()
	if err != nil {
		return nil, err
	}
	want := []string{"elapsed_s", "busy_ticks", "total_ticks", "ram_kib", "usage_usec", "memory_bytes"}
	if len(head) < len(want) || !slices.Equal(want, head[:len(want)]) {
		return nil, fmt.Errorf("unexpected metrics header in %s", path)
	}
	var samples []sample
	for {
		row, err := reader.Read()
		if errors.Is(err, io.EOF) {
			return samples, nil
		}
		if err != nil {
			return nil, err
		}
		values := make([]float64, 6)
		service := row[4] != "" && row[5] != ""
		for i := 0; i < 6; i++ {
			if i >= 4 && !service {
				break
			}
			values[i], err = strconv.ParseFloat(row[i], 64)
			if err != nil {
				return nil, err
			}
		}
		current := sample{values[0], values[1], values[2], values[3], values[4], values[5], service}
		if len(samples) > 0 {
			previous := samples[len(samples)-1]
			if current.Elapsed <= previous.Elapsed || current.Total <= previous.Total || current.Busy < previous.Busy ||
				current.Service && previous.Service && current.CPU < previous.CPU {
				return nil, fmt.Errorf("counter reset or invalid interval in %s", path)
			}
		}
		samples = append(samples, current)
	}
}

type measurement struct {
	CPU, RAM               float64
	ServiceCPU, ServiceRAM *float64
}

func summarize(samples []sample) (measurement, bool) {
	if len(samples) < 2 {
		return measurement{}, false
	}
	first, last := samples[0], samples[len(samples)-1]
	duration := last.Elapsed - first.Elapsed
	var memory, agentMemory float64
	hasService := first.Service
	for i, now := range samples[1:] {
		prev := samples[i]
		dt := now.Elapsed - prev.Elapsed
		memory += (prev.RAM + now.RAM) * dt / 2
		agentMemory += (prev.Memory + now.Memory) * dt / 2
		hasService = hasService && now.Service
	}
	result := measurement{CPU: 100 * (last.Busy - first.Busy) / (last.Total - first.Total), RAM: memory / duration / 1024}
	if hasService {
		cpu, ram := 100*(last.CPU-first.CPU)/(duration*1e6), agentMemory/duration/(1024*1024)
		result.ServiceCPU = &cpu
		result.ServiceRAM = &ram
	}
	return result, true
}

type reportRow struct {
	TimeToDetect, TimeToBlock                     distribution
	NetworkTimed                                  int
	ID                                            int
	Trial                                         trial
	Status                                        status
	Target, Generator                             *measurement
	DeltaCPU, DeltaRAM, ModeCPU, ModeRAM          *float64
	Unique, BanRules, Attempts, Connected, Denied int
	Reconnect                                     *reconnect
}

func report(dir string) error {
	var m manifest
	if err := readJSON(filepath.Join(dir, "manifest.json"), &m); err != nil {
		return err
	}
	workers := m.Workers
	if workers < 1 {
		workers = 1
	}
	rows := make([]reportRow, 0, len(m.Trials))
	baseline := map[[2]string]*measurement{}
	logger := map[[3]string]*measurement{}
	for i, t := range m.Trials {
		row := reportRow{ID: i + 1, Trial: t, Status: status{"pending", ""}}
		for w := 1; w <= workers; w++ {
			root := dir
			if workers > 1 {
				root = filepath.Join(dir, "workers", fmt.Sprintf("%02d", w))
			}
			path := filepath.Join(root, "runs", fmt.Sprintf("%03d", i+1))
			entries, err := os.ReadDir(path)
			if err != nil && !os.IsNotExist(err) {
				return err
			}
			for j := len(entries) - 1; j >= 0; j-- {
				attempt := filepath.Join(path, entries[j].Name())
				if readJSON(filepath.Join(attempt, "status.json"), &row.Status) != nil {
					continue
				}
				for vm, dest := range map[string]**measurement{"target": &row.Target, "loadgen": &row.Generator} {
					if series, err := metrics(filepath.Join(attempt, vm+"-metrics.csv")); err == nil {
						if value, ok := summarize(series); ok {
							*dest = &value
						}
					}
				}
				var target, sender counts
				_ = readJSON(filepath.Join(attempt, "target-workload.json"), &target)
				_ = readJSON(filepath.Join(attempt, "loadgen-workload.json"), &sender)
				row.Unique, row.BanRules, row.Denied = target.Unique, target.BanRules, target.Denied
				row.Attempts, row.Connected = sender.Attempts, sender.Connected
				row.Reconnect = sender.Reconnect
				if row.Status.State == "valid" && t.Profile != "off" {
					row.TimeToDetect, err = detectionTimes(attempt, target)
					if err != nil {
						return err
					}
					row.TimeToBlock, err = blockTimes(attempt, t, target, sender)
					if err != nil {
						return err
					}
					row.NetworkTimed = sender.NetworkTimed
				}
				break
			}
			if row.Status.State != "pending" {
				break
			}
		}
		if row.Status.State == "valid" && row.Target != nil {
			rep := strconv.Itoa(t.Repetition)
			if t.Profile == "off" {
				baseline[[2]string{t.Load, rep}] = row.Target
			}
			if t.Mode == "logger" {
				logger[[3]string{t.Profile, t.Load, rep}] = row.Target
			}
		}
		rows = append(rows, row)
	}
	for i := range rows {
		row := &rows[i]
		if row.Status.State != "valid" || row.Target == nil {
			continue
		}
		t := row.Trial
		rep := strconv.Itoa(t.Repetition)
		if control := baseline[[2]string{t.Load, rep}]; control != nil && t.Profile != "off" {
			cpu, ram := row.Target.CPU-control.CPU, row.Target.RAM-control.RAM
			row.DeltaCPU, row.DeltaRAM = &cpu, &ram
		}
		if control := logger[[3]string{t.Profile, t.Load, rep}]; control != nil && t.Mode == "blocker" {
			cpu, ram := row.Target.CPU-control.CPU, row.Target.RAM-control.RAM
			row.ModeCPU, row.ModeRAM = &cpu, &ram
		}
	}
	if err := summaryCSV(dir, rows); err != nil {
		return err
	}
	if err := dashboard(dir); err != nil {
		return err
	}
	if err := writeCharts(dir, rows); err != nil {
		return err
	}
	page, err := template.New("report").Funcs(template.FuncMap{"number": number, "bar": bar}).Parse(reportHTML)
	if err != nil {
		return err
	}
	file, err := os.Create(filepath.Join(dir, "report.html"))
	if err != nil {
		return err
	}
	return errors.Join(page.Execute(file, struct {
		Manifest manifest
		Rows     []reportRow
	}{m, rows}), file.Close())
}

func number(value *float64) string {
	if value == nil {
		return ""
	}
	return fmt.Sprintf("%.3f", *value)
}

func bar(cpu float64) int {
	return int(max(0, min(100, cpu)))
}

func summaryCSV(dir string, rows []reportRow) error {
	file, err := os.Create(filepath.Join(dir, "summary.csv"))
	if err != nil {
		return err
	}
	writer := csv.NewWriter(file)
	header := []string{"id", "profile", "mode", "load", "repeat", "status", "reason", "target_cpu_pct", "target_ram_mib", "service_cpu_pct_one_core", "service_ram_mib", "loadgen_cpu_pct", "loadgen_ram_mib", "delta_cpu_pp", "delta_ram_mib", "blocker_minus_logger_cpu_pp", "blocker_minus_logger_ram_mib", "unique_ipv4", "ban_rules_at_end", "connections_attempted", "connections_completed", "command_denials", "reconnect_source", "reconnect_connected", "reconnect_control_connected"}
	for _, metric := range []struct {
		prefix string
		names  []string
	}{{"time_to_detect", detectNames}, {"time_to_block", blockNames}} {
		for _, name := range metric.names {
			prefix := metric.prefix + "_" + name + "_"
			header = append(header, prefix+"n", prefix+"p50_ms", prefix+"p95_ms", prefix+"p99_ms")
		}
	}
	_ = writer.Write(append(header, "network_timed_sources"))
	for _, row := range rows {
		t := row.Trial
		values := []string{strconv.Itoa(row.ID), t.Profile, t.Mode, t.Load, strconv.Itoa(t.Repetition), row.Status.State, row.Status.Reason}
		target, generator := make([]string, 4), make([]string, 2)
		if v := row.Target; v != nil {
			target = []string{number(&v.CPU), number(&v.RAM), number(v.ServiceCPU), number(v.ServiceRAM)}
		}
		if v := row.Generator; v != nil {
			generator = []string{number(&v.CPU), number(&v.RAM)}
		}
		values = append(values, target...)
		values = append(values, generator...)
		values = append(values, number(row.DeltaCPU), number(row.DeltaRAM), number(row.ModeCPU), number(row.ModeRAM), strconv.Itoa(row.Unique), strconv.Itoa(row.BanRules), strconv.Itoa(row.Attempts), strconv.Itoa(row.Connected), strconv.Itoa(row.Denied))
		if reconnect := row.Reconnect; reconnect != nil {
			values = append(values, reconnect.Source, strconv.FormatBool(reconnect.Connected), strconv.FormatBool(reconnect.ControlConnected))
		} else {
			values = append(values, "", "", "")
		}
		values = append(values, row.TimeToDetect.columns(detectNames)...)
		values = append(values, row.TimeToBlock.columns(blockNames)...)
		values = append(values, strconv.Itoa(row.NetworkTimed))
		_ = writer.Write(values)
	}
	writer.Flush()
	return errors.Join(writer.Error(), file.Close())
}

const reportHTML = `<!doctype html>
<html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Open Defender Benchmarks</title>
<style>
body {font: 16px system-ui, sans-serif; margin: 2rem; color: #172235; background: #f6f8fc}
table {border-collapse: collapse; background: white; width: 100%; font-variant-numeric: tabular-nums}
th,td {padding:.6rem; text-align:left; border-bottom:1px solid #dfe5ec}
th {background:#e8eef8} h1 {margin-bottom:.5rem} label {margin-right:1rem}
meter {display:block; width:7rem} .scroll {overflow:auto} code {overflow-wrap:anywhere}
</style>
<h1>Open Defender Benchmarks</h1>
<p>{{.Manifest.Suite}} · {{.Manifest.Methodology}}</p>
<p><span data-i="Agent revision">Agent revision</span> {{if .Manifest.AgentRevision}}<code>{{.Manifest.AgentRevision}}</code>{{else}}<span data-i="Unavailable">Unavailable</span>{{end}} · <span data-i="Matrix baseline">Matrix baseline</span> <code>{{.Manifest.Revision}}</code></p>
<p><label><span data-i="Language">Language</span> <select id="lang"><option value="en">English</option><option value="ru">Русский</option><option value="zh-CN">简体中文</option></select></label>
<label><span data-i="Mode">Mode</span> <select id="mode"><option value="*" data-i="All">All</option><option>logger</option><option>blocker</option></select></label>
<a href="summary.csv" data-i="Download CSV">Download CSV</a> ·
<a href="load.html">CPU &amp; RAM ↗</a> ·
<a href="charts/target-cpu.svg">Δ CPU</a> · <a href="charts/target-ram.svg">Δ RAM</a> ·
<a href="charts/mode-cpu.svg">blocker − logger CPU</a> · <a href="charts/mode-ram.svg">blocker − logger RAM</a></p>
<div class="scroll"><table>
<thead><tr><th data-i="Run">Run</th><th data-i="Profile">Profile</th><th data-i="Mode">Mode</th><th data-i="Load">Load</th><th data-i="Status">Status</th>
<th data-i="Target CPU %">Target CPU %</th><th data-i="Target RAM MiB">Target RAM MiB</th><th data-i="Agent CPU %">Agent CPU %</th><th data-i="Agent RAM MiB">Agent RAM MiB</th>
<th data-i="Unique IPv4">Unique IPv4</th><th data-i="Ban rules">Ban rules</th><th data-i="TCP reconnect">TCP reconnect</th><th data-i="Control connection">Control connection</th><th>Δ CPU pp</th><th>Δ RAM MiB</th><th>TimeToDetect · p50 / p95 / p99 (ms)</th><th>TimeToBlock · p50 / p95 / p99 (ms)</th></tr></thead>
<tbody>{{range .Rows}}<tr data-mode="{{.Trial.Mode}}">
<td>{{.ID}}</td><td>{{.Trial.Profile}}</td><td>{{.Trial.Mode}}</td><td>{{.Trial.Load}}</td><td title="{{.Status.Reason}}">{{.Status.State}}</td>
{{with .Target}}<td>{{printf "%.2f" .CPU}} <meter min="0" max="100" value="{{bar .CPU}}"></meter></td><td>{{printf "%.2f" .RAM}}</td><td>{{number .ServiceCPU}}</td><td>{{number .ServiceRAM}}</td>{{else}}<td></td><td></td><td></td><td></td>{{end}}
<td>{{.Unique}}</td><td>{{.BanRules}}</td>
<td>{{with .Reconnect}}<code>{{.Source}}</code> {{if .Connected}}<span data-i="Connected">Connected</span>{{else}}<span data-i="No connection">No connection</span>{{end}}{{end}}</td>
<td>{{with .Reconnect}}{{if .ControlConnected}}<span data-i="Connected">Connected</span>{{else}}<span data-i="No connection">No connection</span>{{end}}{{end}}</td>
<td>{{number .DeltaCPU}}</td><td>{{number .DeltaRAM}}</td>
<td>{{range $name,$value := .TimeToDetect}}<div>{{$name}} {{$value}}</div>{{end}}</td>
<td>{{range $name,$value := .TimeToBlock}}<div>{{$name}} {{$value}}</div>{{end}}{{if .NetworkTimed}}<div>TCP probes ≥10 ms · N={{.NetworkTimed}}</div>{{end}}</td>
</tr>{{end}}</tbody></table></div>
<script>
const terms = {
  ru: ["Язык","Режим","Все","Скачать CSV","Прогон","Профиль","Нагрузка","Статус","CPU цели, %","RAM цели, МиБ","CPU агента, %","RAM агента, МиБ","Уникальные IPv4","Правила блокировки","Ревизия агента","Недоступна","Ревизия в матрице","Повтор TCP","Контрольное соединение","Подключено","Без соединения"],
  "zh-CN": ["语言","模式","全部","下载 CSV","运行","配置","负载","状态","目标 CPU %","目标内存 MiB","代理 CPU %","代理内存 MiB","不同 IPv4","封禁规则","代理版本","不可用","矩阵基准版本","TCP 重连","对照连接","已连接","未连接"]
};
const keys = ["Language","Mode","All","Download CSV","Run","Profile","Load","Status","Target CPU %","Target RAM MiB","Agent CPU %","Agent RAM MiB","Unique IPv4","Ban rules","Agent revision","Unavailable","Matrix baseline","TCP reconnect","Control connection","Connected","No connection"];
document.querySelector("#lang").addEventListener("change", ({target}) => {
  document.documentElement.lang = target.value;
  for (const cell of document.querySelectorAll("[data-i]")) {
    const key = cell.dataset.i;
    cell.textContent = terms[target.value]?.[keys.indexOf(key)] ?? key;
  }
});
document.querySelector("#mode").addEventListener("change", ({target}) => {
  for (const row of document.querySelectorAll("[data-mode]")) row.hidden = target.value !== "*" && row.dataset.mode !== target.value;
});
</script></html>`
