package main

import "testing"

func TestWorkerBudget(t *testing.T) {
	for _, tc := range []struct {
		cores, perVM     int
		total, available uint64
		want             int
	}{
		{16, 2, 16384, 12000, 1},
		{16, 2, 16384, 6000, 0},
		{16, 2, 65536, 64000, 2},
		{16, 1, 65536, 64000, 4},
		{7, 2, 65536, 64000, 0},
		{8, 2, 2 * workerMiB, workerMiB, 1},
		{8, 2, 2*workerMiB - 1, workerMiB, 0},
	} {
		_, _, got := capacity(tc.cores, tc.perVM, tc.total, tc.available)
		if got != tc.want {
			t.Errorf("%+v: got %d workers", tc, got)
		}
	}
}

func TestWorkerOptions(t *testing.T) {
	t.Setenv("BENCH_VM_CPUS", "3")
	if _, err := runWorkers("auto", 5); err == nil {
		t.Fatal("invalid VM CPU allocation accepted")
	}
	if _, err := runWorkers("0", 5); err == nil {
		t.Fatal("zero accepted")
	}
	if n, err := runWorkers("2", 5); err != nil || n != 2 {
		t.Fatal(n, err)
	}
}
