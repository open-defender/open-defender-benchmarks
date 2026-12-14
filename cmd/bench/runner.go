package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"debug/elf"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type manifest struct {
	Suite, Box, BoxVersion, SHA256, Revision, Methodology string
	Started                                               time.Time
	HostOS, HostArch                                      string
	LogicalCPUs                                           int
	VMCPUs                                                int
	Trials                                                []trial
}

type environment struct {
	dir      string
	manifest manifest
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
		cmd := exec.CommandContext(ctx, name, "--version")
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

func prepare(ctx context.Context, profile, suite, agent, digest, box, version string) error {
	vmCPUs := 2
	if configured := os.Getenv("BENCH_VM_CPUS"); configured != "" {
		var err error
		vmCPUs, err = strconv.Atoi(configured)
		if err != nil || vmCPUs < 1 || vmCPUs > 2 {
			return fmt.Errorf("BENCH_VM_CPUS must be 1 or 2")
		}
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
		LogicalCPUs: runtime.NumCPU(), VMCPUs: vmCPUs, Trials: plan,
	}
	if err = writeJSON(filepath.Join(dir, "manifest.json"), metadata); err != nil {
		return err
	}
	fmt.Println(dir)
	return execute(ctx, dir)
}

func (e environment) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "vagrant", args...)
	cmd.Dir = filepath.Join(e.dir, "infra")
	cmd.Env = append(os.Environ(), "BENCH_BOX="+e.manifest.Box, "BENCH_BOX_VERSION="+e.manifest.BoxVersion, "BENCH_RUN_ID="+filepath.Base(e.dir), "VAGRANT_NO_COLOR=1")
	vmCPUs := e.manifest.VMCPUs
	if vmCPUs == 0 {
		vmCPUs = 2 // Older archives used two vCPUs.
	}
	cmd.Env = append(cmd.Env, "BENCH_VM_CPUS="+strconv.Itoa(vmCPUs))
	return cmd
}

func (e environment) vagrant(ctx context.Context, args ...string) error {
	cmd := e.command(ctx, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("vagrant %s: %w", strings.Join(args, " "), err)
	}
	return nil
}

func (e environment) ssh(ctx context.Context, vm, command string) *exec.Cmd {
	cmd := e.command(ctx, "ssh", vm, "--no-tty", "-c", command, "--", "-o", "BatchMode=yes", "-o", "ConnectTimeout=15")
	if runtime.GOOS == "windows" {
		// Match the SSH client shipped with Vagrant. Windows OpenSSH can
		// reject the base box key even when Vagrant's upload succeeds.
		cmd.Env = append(cmd.Env, "VAGRANT_PREFER_SYSTEM_BIN=0")
	}
	return cmd
}

func (e environment) remote(ctx context.Context, vm, command string) error {
	cmd := e.ssh(ctx, vm, command)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("vagrant ssh %s: %w", vm, err)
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

func (e environment) capture(ctx context.Context, vm, command, path string) error {
	cmd := e.ssh(ctx, vm, command)
	out, err := cmd.Output()
	if err != nil {
		var failure *exec.ExitError
		if errors.As(err, &failure) {
			return fmt.Errorf("%s: %w: %s", vm, err, failure.Stderr)
		}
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
	cmd := e.command(ctx, "up", "--provider=virtualbox")
	output := io.MultiWriter(os.Stdout, log)
	cmd.Stdout, cmd.Stderr = output, output
	runErr := cmd.Run()
	closeErr := log.Close()
	if runErr != nil {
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
		if err := e.remote(ctx, vm, "sudo install -m 644 /tmp/odbench-guest.py /opt/odbench/guest.py && sudo python3 /opt/odbench/guest.py setup "+vm+" "+strconv.Itoa(m.Population.Count)); err != nil {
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

type status struct{ State, Reason string }

func execute(ctx context.Context, dir string) (result error) {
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
	lock := filepath.Join(dir, "active.lock")
	file, err := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return fmt.Errorf("cannot acquire run lock %s: %w", lock, err)
	}
	file.Close()
	defer os.Remove(lock)
	e := environment{dir, metadata}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		result = errors.Join(result, e.vagrant(cleanup, "destroy", "-f"), report(dir))
	}()
	if err = e.provision(ctx, m); err != nil {
		return err
	}
	for i, t := range metadata.Trials {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		parent := filepath.Join(dir, "runs", fmt.Sprintf("%03d", i+1))
		retriedInfrastructureFailure := false
		for attempt := 1; ; attempt++ {
			path := filepath.Join(parent, fmt.Sprintf("attempt-%03d", attempt))
			var previous status
			if err = readJSON(filepath.Join(path, "status.json"), &previous); err == nil {
				if previous.State != "invalid" {
					break
				}
				continue
			}
			if _, err = os.Stat(path); err == nil {
				continue
			}
			if err = os.MkdirAll(path, 0755); err != nil {
				return err
			}
			state, trialErr := e.runTrial(ctx, m, t, path)
			if trialErr != nil {
				state = status{"invalid", trialErr.Error()}
				fmt.Fprintln(os.Stderr, trialErr)
			}
			if err = writeJSON(filepath.Join(path, "status.json"), state); err != nil {
				return err
			}
			if trialErr != nil && ctx.Err() == nil && !retriedInfrastructureFailure {
				retriedInfrastructureFailure = true
				continue
			}
			if state.State != "valid" {
				result = errors.Join(result, fmt.Errorf("trial %03d: %s: %s", i+1, state.State, state.Reason))
			}
			break
		}
	}
	return result
}
