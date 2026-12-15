//go:build !windows

package main

import "log"

func holdHostAwake(_ *log.Logger) func() {
	return func() {}
}
