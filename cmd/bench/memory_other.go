//go:build !windows

package main

import (
	"fmt"
	"os"
	"strings"
)

func hostMemory() (uint64, uint64, error) {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0, err
	}
	var total, available uint64
	var found bool
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "MemTotal:") {
			fmt.Sscanf(line, "MemTotal: %d kB", &total)
		}
		if strings.HasPrefix(line, "MemAvailable:") {
			_, err = fmt.Sscanf(line, "MemAvailable: %d kB", &available)
			found = err == nil
		}
	}
	if !found || total == 0 || available > total {
		return 0, 0, fmt.Errorf("invalid /proc/meminfo")
	}
	return total / 1024, available / 1024, nil
}
