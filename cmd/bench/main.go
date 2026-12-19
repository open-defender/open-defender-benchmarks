package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
)

func main() {
	if err := entry(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func entry() error {
	if len(os.Args) < 2 {
		return fmt.Errorf("usage: bench plan|doctor|run|resume|report|charts [flags]")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	verb := os.Args[1]
	flags := flag.NewFlagSet(verb, flag.ContinueOnError)
	suite := flags.String("suite", "smoke", "experiment suite")
	profile := flags.String("matrix", "profiles/reference.json", "experiment matrix")
	agent := flags.String("agent", "", "Linux amd64 Open Defender binary")
	digest := flags.String("agent-sha256", "", "SHA-256 of the agent binary")
	box := flags.String("box", "bento/ubuntu-24.04", "Vagrant box")
	version := flags.String("box-version", "", "pinned Vagrant box version")
	input := flags.String("input", "", "results directory")
	id := flags.String("run-id", "", "run ID under results")
	workers := flags.String("workers", "1", "parallel trial workers (positive integer, or auto for run)")
	resourcesOnly := flags.Bool("resources-only", false, "doctor: skip Vagrant and VirtualBox checks")
	if err := flags.Parse(os.Args[2:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments")
	}
	switch verb {
	case "report", "charts":
		if *input == "" {
			return fmt.Errorf("--input is required")
		}
		if verb == "charts" {
			return dashboard(*input)
		}
		return report(*input)
	case "resume":
		if filepath.Base(*id) != *id || *id == "" || *id == "." || *id == ".." {
			return fmt.Errorf("invalid --run-id")
		}
		n, err := strconv.Atoi(*workers)
		if err != nil || n < 1 {
			return fmt.Errorf("resume requires a positive integer for --workers")
		}
		return execute(ctx, filepath.Join("results", *id), n)
	case "doctor":
		cpus, err := configuredCPUs()
		if err != nil {
			return err
		}
		_, err = recommend(cpus)
		if *resourcesOnly {
			return err
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
		return doctor(ctx)
	case "plan", "run":
		m, err := readMatrix(*profile)
		if err != nil {
			return err
		}
		trials, err := m.plan(*suite)
		if err != nil {
			return err
		}
		if verb == "plan" {
			seconds := 0
			for i, t := range trials {
				fmt.Printf("%03d %-11s %-7s %-10s repeat %d\n", i+1, t.Profile, t.Mode, t.Load, t.Repetition)
				seconds += t.Measure + m.Timing["readiness"] + m.Timing["warmup"] + m.Timing["drain"]
			}
			fmt.Printf("%d trials, %d s across phases, plus VM and artifact operations\n", len(trials), seconds)
			return nil
		}
		n, err := runWorkers(*workers, len(trials))
		if err != nil {
			return err
		}
		if err := doctor(ctx); err != nil {
			return err
		}
		return prepare(ctx, *profile, *suite, *agent, *digest, *box, *version, n)
	default:
		return fmt.Errorf("unknown command %q", verb)
	}
}
