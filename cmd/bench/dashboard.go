package main

import (
	_ "embed"
	"encoding/csv"
	"fmt"
	"html/template"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
)

//go:embed dashboard.html
var dashboardHTML string

type chartRun struct {
	Profile, Mode, Load string
	Values              [6]*float64
}

func readResults(input io.Reader) ([]chartRun, error) {
	reader := csv.NewReader(input)
	header, err := reader.Read()
	if err != nil {
		return nil, err
	}
	cols := map[string]int{}
	for i, name := range header {
		cols[name] = i
	}
	for _, key := range []string{"status", "profile", "load", "mode"} {
		if _, ok := cols[key]; !ok {
			return nil, fmt.Errorf("summary.csv: missing %s", key)
		}
	}
	metrics := []string{"service_cpu_pct_one_core", "service_ram_mib", "target_cpu_pct", "target_ram_mib", "loadgen_cpu_pct", "loadgen_ram_mib"}
	var rows []chartRun
	for {
		record, err := reader.Read()
		if err == io.EOF {
			return rows, nil
		}
		if err != nil {
			return nil, err
		}
		if record[cols["status"]] != "valid" {
			continue
		}
		run := chartRun{Profile: record[cols["profile"]], Mode: record[cols["mode"]], Load: record[cols["load"]]}
		for j, key := range metrics {
			col, exists := cols[key]
			if !exists || record[col] == "" {
				continue
			}
			v, err := strconv.ParseFloat(record[col], 64)
			if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
				line, _ := reader.FieldPos(col)
				return nil, fmt.Errorf("invalid %s on line %d", key, line)
			}
			run.Values[j] = &v
		}
		rows = append(rows, run)
	}
}

func dashboard(input string) error {
	info, err := os.Stat(input)
	if err != nil {
		return err
	}
	if info.IsDir() {
		input = filepath.Join(input, "summary.csv")
	}
	file, err := os.Open(input)
	if err != nil {
		return err
	}
	defer file.Close()
	rows, err := readResults(file)
	if err != nil {
		return err
	}
	page, err := template.New("dashboard").Parse(dashboardHTML)
	if err != nil {
		return err
	}
	out := filepath.Join(filepath.Dir(input), "load.html")
	dest, err := os.Create(out)
	if err != nil {
		return err
	}
	err = page.Execute(dest, rows)
	closeErr := dest.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	fmt.Println(out)
	return nil
}
