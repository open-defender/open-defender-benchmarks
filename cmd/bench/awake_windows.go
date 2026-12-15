package main

import (
	"log"
	"runtime"
	"syscall"
)

func holdHostAwake(progress *log.Logger) func() {
	const continuous, systemRequired = 0x80000000, 0x00000001
	setState := syscall.NewLazyDLL("kernel32.dll").NewProc("SetThreadExecutionState")
	runtime.LockOSThread()
	previous, _, err := setState.Call(continuous | systemRequired)
	if previous == 0 {
		runtime.UnlockOSThread()
		progress.Printf("Could not prevent idle sleep during the suite: %v", err)
		return func() {}
	}
	progress.Print("Holding Windows awake during the suite")
	return func() {
		defer runtime.UnlockOSThread()
		if state, _, err := setState.Call(continuous); state == 0 {
			progress.Printf("Could not release Windows idle-sleep request: %v", err)
		}
	}
}
