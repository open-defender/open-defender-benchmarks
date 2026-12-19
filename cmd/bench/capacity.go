package main

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
)

// Vagrantfile allocates 2048 MiB to loadgen and 4096 MiB to target.
// Budget an additional 512 MiB per pair for the hypervisor and runner.
const workerMiB = 2048 + 4096 + 512

func configuredCPUs() (int, error) {
	configured := os.Getenv("BENCH_VM_CPUS")
	if configured == "" {
		return 2, nil
	}
	n, err := strconv.Atoi(configured)
	if err != nil || n < 1 || n > 2 {
		return 0, fmt.Errorf("BENCH_VM_CPUS must be 1 or 2")
	}
	return n, nil
}

func capacity(cpus, vmCPUs int, total, available uint64) (int, int, int) {
	byCPU, byRAM := cpus/2/(2*vmCPUs), int(total/2/workerMiB)
	return byCPU, byRAM, min(byCPU, byRAM, int(available/workerMiB))
}

func recommend(vmCPUs int) (int, error) {
	total, available, err := hostMemory()
	if err != nil {
		return 0, fmt.Errorf("cannot determine available RAM: %w", err)
	}
	cpus := runtime.NumCPU()
	byCPU, byRAM, n := capacity(cpus, vmCPUs, total, available)
	fmt.Printf("Host: %d logical CPUs, %.1f GiB RAM (%.1f GiB available)\n", cpus, float64(total)/1024, float64(available)/1024)
	fmt.Printf("Per worker: 2 VMs, %d vCPUs, 6 GiB RAM + 512 MiB overhead allowance\n", 2*vmCPUs)
	fmt.Printf("50%% budget: %d logical CPUs, %.1f GiB RAM. Worker limits: CPU %d, RAM %d\n", cpus/2, float64(total)/2048, byCPU, byRAM)
	fmt.Printf("Maximum workers for this hardware: %d\n", min(byCPU, byRAM))
	if n < min(byCPU, byRAM) {
		fmt.Printf("Currently available RAM limits workers to %d (6.5 GiB per pair).\n", n)
	}
	if n == 0 {
		fmt.Println("Recommended workers: 0. No VM pair fits right now.")
		if byCPU == 0 && vmCPUs == 2 && cpus >= 4 {
			fmt.Println("Try BENCH_VM_CPUS=1.")
		}
		if byRAM == 0 {
			fmt.Println("A worker requires at least 13 GiB of total host RAM under this budget.")
		}
	} else {
		fmt.Printf("Recommended workers: %d (--workers %d or --workers auto)\n", n, n)
	}
	return n, nil
}

func runWorkers(value string, trials int) (int, error) {
	if value != "auto" {
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 {
			return 0, fmt.Errorf("--workers must be a positive integer or auto")
		}
		return n, nil
	}
	cpus, err := configuredCPUs()
	if err != nil {
		return 0, err
	}
	n, err := recommend(cpus)
	if err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, fmt.Errorf("no workers fit the 50%% budget")
	}
	return min(n, trials), nil
}
