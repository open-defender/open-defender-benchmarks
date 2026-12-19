package main

import (
	"syscall"
	"unsafe"
)

func hostMemory() (uint64, uint64, error) {
	// MEMORYSTATUSEX has two DWORDs followed by seven DWORDLONGs.
	var state struct {
		Length, Load     uint32
		Total, Available uint64
		Other            [5]uint64
	}
	state.Length = uint32(unsafe.Sizeof(state))
	ok, _, err := syscall.NewLazyDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx").Call(uintptr(unsafe.Pointer(&state)))
	if ok == 0 {
		return 0, 0, err
	}
	return state.Total >> 20, state.Available >> 20, nil
}
