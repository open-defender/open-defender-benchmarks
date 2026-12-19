package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"debug/buildinfo"
	"debug/elf"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

type manifest struct {
	Suite, Box, BoxVersion, SHA256, Revision, Methodology string
	Started                                               time.Time
	HostOS, HostArch                                      string
	LogicalCPUs                                           int
	VMCPUs                                                int
	Workers                                               int
	AgentRevision                                         string
	Trials                                                []trial
}

type environment struct {
	dir      string
	manifest manifest
	progress *log.Logger
	worker   string
}

func writeJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err = os.WriteFile(tmp, append(data, '\n'), 0644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func readJSON(path string, value any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, value)
}

func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, data, 0644)
}

func doctor(ctx context.Context) error {
	for _, name := range []string{"vagrant", "VBoxManage"} {
		binary := name
		if runtime.GOOS == "windows" && name == "VBoxManage" && os.Getenv("ProgramFiles") != "" {
			if _, err := exec.LookPath(name); err != nil {
				binary = filepath.Join(os.Getenv("ProgramFiles"), "Oracle", "VirtualBox", "VBoxManage.exe")
			}
		}
		cmd := exec.CommandContext(ctx, binary, "--version")
		cmd.Env = append(os.Environ(), "VAGRANT_CHECKPOINT_DISABLE=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("%s is required and must be on PATH: %w %s", name, err, out)
		}
		fmt.Print(string(out))
	}
	return nil
}

func verifyAgent(path, digest string) error {
	if path == "" || len(digest) != 64 {
		return fmt.Errorf("--agent and --agent-sha256 are required")
	}
	file, err := elf.Open(path)
	if err != nil {
		return err
	}
	file.Close()
	if file.Machine != elf.EM_X86_64 || file.Class != elf.ELFCLASS64 {
		return fmt.Errorf("agent must be a Linux amd64 executable")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !strings.EqualFold(fmt.Sprintf("%x", sha256.Sum256(data)), digest) {
		return fmt.Errorf("agent SHA-256 mismatch")
	}
	return nil
}

func prepare(ctx context.Context, profile, suite, agent, digest, box, version string, workers int) error {
	if workers < 1 {
		return fmt.Errorf("--workers must be at least 1")
	}
	vmCPUs, err := configuredCPUs()
	if err != nil {
		return err
	}
	if version == "" {
		return fmt.Errorf("--box-version is required")
	}
	if err := verifyAgent(agent, digest); err != nil {
		return err
	}
	m, err := readMatrix(profile)
	if err != nil {
		return err
	}
	plan, err := m.plan(suite)
	if err != nil {
		return err
	}
	var nonce [6]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return err
	}
	start := time.Now().UTC()
	id := start.Format("20060102T150405Z") + "-" + hex.EncodeToString(nonce[:])
	dir := filepath.Join("results", id)
	if err = os.MkdirAll(filepath.Join(dir, "infra"), 0755); err != nil {
		return err
	}
	for src, dst := range map[string]string{
		profile: "matrix.json", agent: "infra/open-defender",
		"infra/Vagrantfile": "infra/Vagrantfile", "infra/provision.sh": "infra/provision.sh",
		"infra/guest.py": "infra/guest.py",
	} {
		if err = copyFile(src, filepath.Join(dir, dst)); err != nil {
			return err
		}
	}
	metadata := manifest{
		Suite: suite, Box: box, BoxVersion: version, SHA256: digest, Revision: m.Revision,
		Methodology: m.Methodology, Started: start, HostOS: runtime.GOOS, HostArch: runtime.GOARCH,
		LogicalCPUs: runtime.NumCPU(), VMCPUs: vmCPUs, Workers: workers, Trials: plan,
	}
	if info, err := buildinfo.ReadFile(agent); err == nil {
		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" {
				metadata.AgentRevision = setting.Value
				break
			}
		}
	}
	if err = writeJSON(filepath.Join(dir, "manifest.json"), metadata); err != nil {
		return err
	}
	fmt.Println(dir)
	return execute(ctx, dir, workers)
}

func (e environment) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "vagrant", args...)
	cmd.Dir = filepath.Join(e.dir, "infra")
	cmd.Env = append(os.Environ(), "BENCH_BOX="+e.manifest.Box, "BENCH_BOX_VERSION="+e.manifest.BoxVersion,
		"BENCH_RUN_ID="+filepath.Base(e.dir), "VAGRANT_NO_COLOR=1", "VAGRANT_CHECKPOINT_DISABLE=1")
	cmd.WaitDelay = 10 * time.Second
	vmCPUs := e.manifest.VMCPUs
	if vmCPUs == 0 {
		vmCPUs = 2 // Older archives used two vCPUs.
	}
	cmd.Env = append(cmd.Env, "BENCH_VM_CPUS="+strconv.Itoa(vmCPUs))
	if worker := e.worker; worker != "" {
		cmd.Env = append(cmd.Env, "BENCH_WORKER="+worker)
	}
	return cmd
}

func (e environment) vagrant(ctx context.Context, args ...string) error {
	label := "vagrant " + strings.Join(args, " ")
	if err := e.stream(e.command(ctx, args...), label); err != nil {
		return fmt.Errorf("%s: %w", label, err)
	}
	return nil
}

func (e environment) ssh(ctx context.Context, vm, command string) *exec.Cmd {
	cmd := e.command(ctx, "ssh", vm, "--no-tty", "-c", command, "--",
		"-o", "BatchMode=yes", "-o", "ConnectTimeout=15",
		"-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=3")
	if runtime.GOOS == "windows" {
		// Match the SSH client shipped with Vagrant. Windows OpenSSH can
		// reject the base box key even when Vagrant's upload succeeds.
		cmd.Env = append(cmd.Env, "VAGRANT_PREFER_SYSTEM_BIN=0")
	}
	return cmd
}

func (e environment) remote(ctx context.Context, vm, command string) error {
	label := vm + " SSH: " + command
	if err := e.stream(e.ssh(ctx, vm, command), label); err != nil {
		return fmt.Errorf("%s: %w", label, err)
	}
	return nil
}

func (e environment) upload(ctx context.Context, vm, path, name string) error {
	src, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	return e.vagrant(ctx, "upload", src, "/tmp/"+name, vm)
}

func (e environment) sshOutput(ctx context.Context, vm, command, label string) (out []byte, err error) {
	finish := e.watch(vm + " SSH: " + label)
	defer func() { finish(err) }()
	out, err = e.ssh(ctx, vm, command).Output()
	if err != nil {
		var failure *exec.ExitError
		if errors.As(err, &failure) {
			return nil, fmt.Errorf("%s: %w: %s", vm, err, failure.Stderr)
		}
		return nil, err
	}
	return out, nil
}

func (e environment) capture(ctx context.Context, vm, command, path string) error {
	out, err := e.sshOutput(ctx, vm, command, "collect "+filepath.Base(path))
	if err != nil {
		return err
	}
	return os.WriteFile(path, out, 0644)
}

func (e environment) startVMs(ctx context.Context) error {
	directory := filepath.Join(e.dir, "diagnostics", time.Now().UTC().Format("20060102T150405.000Z"))
	if err := os.MkdirAll(directory, 0755); err != nil {
		return err
	}
	log, err := os.Create(filepath.Join(directory, "vagrant-up.log"))
	if err != nil {
		return err
	}
	runErr := e.stream(e.command(ctx, "up", "--provider=virtualbox"), "boot and provision both VMs", log)
	closeErr := log.Close()
	if runErr != nil {
		e.progress.Printf("Saving VirtualBox diagnostics in %s", directory)
		diagnostics, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var collected error
		for _, vm := range []string{"loadgen", "target"} {
			collected = errors.Join(collected, e.saveVMFailure(diagnostics, directory, vm))
		}
		return errors.Join(fmt.Errorf("vagrant up failed: %w (diagnostics: %s)", runErr, directory), closeErr, collected)
	}
	return closeErr
}

func (e environment) saveVMFailure(ctx context.Context, directory, vm string) error {
	data, err := os.ReadFile(filepath.Join(e.dir, "infra", ".vagrant", "machines", vm, "virtualbox", "id"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	id := strings.TrimSpace(string(data))
	if id == "" {
		return nil
	}
	screen, err := filepath.Abs(filepath.Join(directory, vm+"-console.png"))
	if err != nil {
		return err
	}
	// A powered-off VM has no screenshot. Collect its log regardless.
	_ = exec.CommandContext(ctx, "VBoxManage", "controlvm", id, "screenshotpng", screen).Run()
	output, logErr := exec.CommandContext(ctx, "VBoxManage", "showvminfo", id, "--log", "0").CombinedOutput()
	writeErr := os.WriteFile(filepath.Join(directory, vm+"-VBox.log"), output, 0644)
	return errors.Join(logErr, writeErr)
}

func (e environment) provision(ctx context.Context, m matrix) error {
	if err := e.vagrant(ctx, "destroy", "-f"); err != nil {
		return err
	}
	if err := e.startVMs(ctx); err != nil {
		return err
	}
	for _, vm := range []string{"target", "loadgen"} {
		if err := e.upload(ctx, vm, filepath.Join(e.dir, "infra", "guest.py"), "odbench-guest.py"); err != nil {
			return err
		}
		if err := e.remote(ctx, vm, "sudo install -m 644 /tmp/odbench-guest.py /opt/odbench/guest.py"); err != nil {
			return err
		}
		if err := e.remote(ctx, vm, "sudo python3 /opt/odbench/guest.py setup "+vm+" "+strconv.Itoa(m.Population.Count)); err != nil {
			return err
		}
		if err := e.capture(ctx, vm, "uname -a && lscpu && cat /etc/os-release && dpkg-query -W", filepath.Join(e.dir, vm+"-environment.txt")); err != nil {
			return err
		}
	}
	if err := e.upload(ctx, "target", filepath.Join(e.dir, "infra", "open-defender"), "odbench-agent"); err != nil {
		return err
	}
	if err := e.remote(ctx, "target", "sudo install -m 755 /tmp/odbench-agent /opt/odbench/open-defender"); err != nil {
		return err
	}
	if err := e.vagrant(ctx, "halt"); err != nil {
		return err
	}
	for _, vm := range []string{"target", "loadgen"} {
		if err := e.vagrant(ctx, "snapshot", "save", vm, "clean"); err != nil {
			return err
		}
	}
	return nil
}

func (e environment) checkCachedBox(ctx context.Context) (err error) {
	finish := e.watch("check local Vagrant box cache")
	defer func() { finish(err) }()
	output, err := e.command(ctx, "box", "list").CombinedOutput()
	if err != nil {
		return fmt.Errorf("list cached Vagrant boxes: %w: %s", err, strings.TrimSpace(string(output)))
	}
	if !cachedVirtualBoxBox(string(output), e.manifest.Box, e.manifest.BoxVersion) {
		return fmt.Errorf("box %q version %q is not in the local VirtualBox cache; when online, run: vagrant box add %q --box-version %q --provider=virtualbox --architecture=amd64",
			e.manifest.Box, e.manifest.BoxVersion, e.manifest.Box, e.manifest.BoxVersion)
	}
	e.progress.Printf("Using cached VirtualBox box %s %s", e.manifest.Box, e.manifest.BoxVersion)
	return nil
}

func cachedVirtualBoxBox(list, name, version string) bool {
	for _, line := range strings.Split(list, "\n") {
		fields := strings.Fields(strings.NewReplacer("(", " ", ")", " ", ",", " ").Replace(line))
		if len(fields) >= 3 && fields[0] == name && fields[1] == "virtualbox" && fields[2] == version &&
			(len(fields) == 3 || fields[3] == "amd64" || fields[3] == "unknown") {
			return true
		}
	}
	return false
}

type status struct{ State, Reason string }

func execute(ctx context.Context, dir string, workers int) (result error) {
	var metadata manifest
	if err := readJSON(filepath.Join(dir, "manifest.json"), &metadata); err != nil {
		return err
	}
	m, err := readMatrix(filepath.Join(dir, "matrix.json"))
	if err != nil {
		return err
	}
	replayed, err := m.plan(metadata.Suite)
	if err != nil {
		return err
	}
	expected, _ := json.Marshal(replayed)
	saved, _ := json.Marshal(metadata.Trials)
	if string(expected) != string(saved) || m.Methodology != metadata.Methodology || m.Revision != metadata.Revision {
		return fmt.Errorf("archived matrix differs from the original suite")
	}
	if err = verifyAgent(filepath.Join(dir, "infra", "open-defender"), metadata.SHA256); err != nil {
		return err
	}
	if workers < 1 {
		workers = 1
	}
	if workers > len(metadata.Trials) {
		workers = len(metadata.Trials)
	}
	if workers > 1 {
		if err = os.MkdirAll(filepath.Join(dir, "workers"), 0755); err != nil {
			return err
		}
		for w := 1; w <= workers; w++ {
			workerDir := filepath.Join(dir, "workers", fmt.Sprintf("%02d", w))
			if err = os.MkdirAll(filepath.Join(workerDir, "infra"), 0755); err != nil {
				return err
			}
			for _, name := range []string{"matrix.json", "manifest.json"} {
				if err = copyFile(filepath.Join(dir, name), filepath.Join(workerDir, name)); err != nil {
					return err
				}
			}
			for _, name := range []string{"Vagrantfile", "provision.sh", "guest.py", "open-defender"} {
				if err = copyFile(filepath.Join(dir, "infra", name), filepath.Join(workerDir, "infra", name)); err != nil {
					return err
				}
			}
		}
	}
	lock := filepath.Join(dir, "active.lock")
	file, err := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return fmt.Errorf("cannot acquire run lock %s: %w", lock, err)
	}
	file.Close()
	defer os.Remove(lock)
	logPath := filepath.Join(dir, "run.log")
	runLog, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, runLog.Close()) }()
	e := environment{dir: dir, manifest: metadata,
		progress: log.New(io.MultiWriter(os.Stdout, runLog), "", log.Ldate|log.Ltime|log.LUTC)}
	releaseAwake := holdHostAwake(e.progress)
	defer releaseAwake()
	started := time.Now()
	e.progress.Printf("Suite %s (%d trials, %d workers), UTC timestamps, log: %s", metadata.Suite, len(metadata.Trials), workers, logPath)
	if metadata.AgentRevision == "" {
		e.progress.Printf("Agent revision unavailable in binary build information; SHA-256 %s", metadata.SHA256)
	} else if metadata.AgentRevision != metadata.Revision {
		e.progress.Printf("Agent binary revision %s differs from matrix baseline %s", metadata.AgentRevision, metadata.Revision)
	}
	if err := e.checkCachedBox(ctx); err != nil {
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		e.progress.Print("Cleaning up suite VMs")
		destroyErr := e.vagrant(cleanup, "destroy", "-f")
		if workers > 1 {
			for w := 1; w <= workers; w++ {
				worker := environment{dir: filepath.Join(dir, "workers", fmt.Sprintf("%02d", w)), manifest: metadata,
					progress: log.New(io.MultiWriter(os.Stdout, runLog), fmt.Sprintf("[w%02d] ", w), log.Ldate|log.Ltime|log.LUTC),
					worker:   fmt.Sprintf("-%02d", w)}
				worker.progress.Print("Cleaning up worker VMs")
				destroyErr = errors.Join(destroyErr, worker.vagrant(cleanup, "destroy", "-f"))
			}
		}
		e.progress.Print("Generating report.html and summary.csv")
		result = errors.Join(result, destroyErr, report(dir))
		if result != nil {
			e.progress.Printf("Suite %s ended with errors (elapsed %s): %v", metadata.Suite, time.Since(started).Round(time.Second), result)
		} else {
			e.progress.Printf("Suite %s complete (elapsed %s)", metadata.Suite, time.Since(started).Round(time.Second))
		}
	}()
	e.progress.Print("Preparing clean VM snapshots")
	if err = e.provision(ctx, m); err != nil {
		return err
	}
	e.progress.Print("VM preparation complete; starting trial loop")
	var next int
	var mu sync.Mutex
	var wg sync.WaitGroup
	var resultErr error
	for w := 1; w <= workers; w++ {
		worker := e
		if workers > 1 {
			worker = environment{dir: filepath.Join(dir, "workers", fmt.Sprintf("%02d", w)), manifest: metadata,
				progress: log.New(io.MultiWriter(os.Stdout, runLog), fmt.Sprintf("[w%02d] ", w), log.Ldate|log.Ltime|log.LUTC),
				worker:   fmt.Sprintf("-%02d", w)}
			worker.progress.Print("Preparing clean VM snapshots")
			if err = worker.provision(ctx, m); err != nil {
				return err
			}
			worker.progress.Print("VM preparation complete; starting trial loop")
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				mu.Lock()
				if next >= len(metadata.Trials) {
					mu.Unlock()
					return
				}
				i := next
				next++
				mu.Unlock()
				t := metadata.Trials[i]
				parent := filepath.Join(worker.dir, "runs", fmt.Sprintf("%03d", i+1))
				retriedInfrastructureFailure := false
				for attempt := 1; ; attempt++ {
					path := filepath.Join(parent, fmt.Sprintf("attempt-%03d", attempt))
					var previous status
					if err = readJSON(filepath.Join(path, "status.json"), &previous); err == nil {
						if previous.State != "invalid" {
							worker.progress.Printf("Trial %d/%d already recorded: %s", i+1, len(metadata.Trials), previous.State)
							if previous.State != "valid" {
								mu.Lock()
								resultErr = errors.Join(resultErr, fmt.Errorf("trial %03d: %s: %s", i+1, previous.State, previous.Reason))
								mu.Unlock()
							}
							break
						}
						continue
					}
					if _, err = os.Stat(path); err == nil {
						continue
					}
					if err = os.MkdirAll(path, 0755); err != nil {
						return
					}
					trialStart := time.Now()
					worker.progress.Printf("Trial %d/%d attempt %d: profile=%s mode=%q load=%s repeat=%d measurement=%ds",
						i+1, len(metadata.Trials), attempt, t.Profile, t.Mode, t.Load, t.Repetition, t.Measure)
					state, trialErr := worker.runTrial(ctx, m, t, path)
					if trialErr != nil {
						state = status{"invalid", trialErr.Error()}
					}
					if err = writeJSON(filepath.Join(path, "status.json"), state); err != nil {
						return
					}
					worker.progress.Printf("Trial %d/%d attempt %d: %s (elapsed %s) %s",
						i+1, len(metadata.Trials), attempt, state.State, time.Since(trialStart).Round(time.Second), state.Reason)
					if trialErr != nil && ctx.Err() == nil && !retriedInfrastructureFailure {
						retriedInfrastructureFailure = true
						worker.progress.Printf("Retrying trial %d/%d after an infrastructure error", i+1, len(metadata.Trials))
						continue
					}
					if state.State != "valid" {
						mu.Lock()
						resultErr = errors.Join(resultErr, fmt.Errorf("trial %03d: %s: %s", i+1, state.State, state.Reason))
						mu.Unlock()
					}
					break
				}
			}
		}()
	}
	wg.Wait()
	return errors.Join(result, resultErr)
}
