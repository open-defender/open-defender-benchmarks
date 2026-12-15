package main

import (
	"io"
	"os/exec"
	"time"
)

const progressInterval = 30 * time.Second

func (e environment) watch(label string) func(error) {
	started := time.Now()
	e.progress.Printf("START %s", label)
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		ticker := time.NewTicker(progressInterval)
		defer ticker.Stop()
		defer close(stopped)
		for {
			select {
			case <-ticker.C:
				e.progress.Printf("WAIT %s (elapsed %s)", label, time.Since(started).Round(time.Second))
			case <-stop:
				return
			}
		}
	}()
	return func(err error) {
		close(stop)
		<-stopped
		elapsed := time.Since(started).Round(time.Millisecond)
		if err != nil {
			e.progress.Printf("FAIL %s (elapsed %s): %v", label, elapsed, err)
		} else {
			e.progress.Printf("DONE %s (elapsed %s)", label, elapsed)
		}
	}
}

func (e environment) stream(cmd *exec.Cmd, label string, extra ...io.Writer) (err error) {
	finish := e.watch(label)
	defer func() { finish(err) }()
	out := e.progress.Writer()
	if len(extra) > 0 {
		out = io.MultiWriter(append([]io.Writer{out}, extra...)...)
	}
	cmd.Stdout, cmd.Stderr = out, out
	return cmd.Run()
}
