package vm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"blackburn/internal/config"
	"github.com/pelletier/go-toml/v2"
)

type Runner func(context.Context, []string, []string) (string, error)

type VMStatus struct {
	Name     string `json:"name"`
	State    string `json:"state"`
	PID      int    `json:"pid,omitempty"`
	Headless bool   `json:"headless,omitempty"`
	Why      string `json:"why,omitempty"`
}

type StartOptions struct {
	Profile config.Profile
	Config  config.Config
}
type StopOptions struct{ Timeout time.Duration }

type Engine interface {
	State(context.Context) (VMStatus, error)
	ApplyProfile(config.Profile, config.Config) error
	Start(context.Context, StartOptions) error
	Stop(context.Context, StopOptions) error
	QEMURSSMiB(context.Context) (int64, error)
	ViewGet() (string, error)
	ViewSet(string) error
	ViewCapabilities(bool) (ViewCapabilities, error)
	DoctorChecks(context.Context) []Check
}

type HostEngine struct {
	Paths Paths
	Run   Runner
}

type ContainerEngine struct {
	Paths Paths
	Run   Runner
}

func execute(ctx context.Context, runner Runner, args, env []string) (string, error) {
	if len(args) == 0 {
		return "", errors.New("empty command")
	}
	fullEnv := append(os.Environ(), env...)
	if runner != nil {
		return runner(ctx, args, fullEnv)
	}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Env = fullEnv
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s: %w: %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

func (e *HostEngine) State(ctx context.Context) (VMStatus, error) {
	return state(ctx, e.Paths, e.Run)
}
func (e *ContainerEngine) State(ctx context.Context) (VMStatus, error) {
	insp, err := execute(ctx, e.Run, []string{e.Paths.Docker, "inspect", "--format", "{{.State.Running}}", e.Paths.Container}, nil)
	if err != nil {
		if strings.Contains(strings.ToLower(insp+err.Error()), "no such") {
			return VMStatus{Name: e.Paths.VMName, State: "stopped"}, nil
		}
		return VMStatus{Name: e.Paths.VMName, State: "stopped"}, err
	}
	if strings.TrimSpace(insp) != "true" {
		return VMStatus{Name: e.Paths.VMName, State: "stopped"}, nil
	}
	prefix := containerExecPrefix(e.Paths)
	out, err := execute(ctx, e.Run, append(append([]string{}, prefix...), containerCtlPath(e.Paths), "list", "--json"), nil)
	if err != nil {
		out, err = execute(ctx, e.Run, append(append([]string{}, prefix...), containerCtlPath(e.Paths), "list"), nil)
	}
	if err != nil {
		return VMStatus{}, err
	}
	return parseStatus(out, e.Paths.VMName)
}

func state(ctx context.Context, p Paths, run Runner) (VMStatus, error) {
	out, err := execute(ctx, run, []string{ctlPath(p), "list", "--json"}, ctlEnv(p))
	if err != nil {
		out, err = execute(ctx, run, []string{ctlPath(p), "list"}, ctlEnv(p))
	}
	if err != nil {
		return VMStatus{}, err
	}
	return parseStatus(out, p.VMName)
}

func parseStatus(out, name string) (VMStatus, error) {
	var rows []struct {
		Name     string `json:"name"`
		Dir      string `json:"dir"`
		State    string `json:"state"`
		PID      *int   `json:"pid"`
		Headless bool   `json:"headless"`
		Why      string `json:"why"`
	}
	if json.Unmarshal([]byte(out), &rows) == nil {
		for _, row := range rows {
			if row.Name == name {
				status := VMStatus{Name: name, State: normalizeState(row.State), Headless: row.Headless, Why: row.Why}
				if row.PID != nil {
					status.PID = *row.PID
				}
				return status, nil
			}
		}
		return VMStatus{Name: name, State: "stopped"}, nil
	}
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		nameAt := -1
		for i, field := range fields {
			if strings.Trim(field, ":,") == name {
				nameAt = i
				break
			}
		}
		if nameAt < 0 {
			continue
		}
		status := VMStatus{Name: name, State: "unknown"}
		for _, field := range fields[nameAt+1:] {
			token := strings.Trim(field, ":,")
			stateToken := strings.ToLower(token)
			if stateToken == "running" || stateToken == "paused" || stateToken == "stopped" || stateToken == "broken" {
				status.State = stateToken
			}
			if strings.HasPrefix(field, "pid=") {
				status.PID, _ = strconv.Atoi(strings.TrimPrefix(field, "pid="))
			}
			if status.PID == 0 {
				status.PID, _ = strconv.Atoi(token)
			}
			if strings.EqualFold(field, "headless") {
				status.Headless = true
			}
			if strings.HasPrefix(field, "why=") {
				status.Why = strings.Trim(strings.TrimPrefix(field, "why="), "\"'")
			}
		}
		return status, nil
	}
	return VMStatus{}, fmt.Errorf("could not parse reims-ctl list output for %q", name)
}

func normalizeState(s string) string {
	switch s {
	case "running", "paused", "stopped", "broken":
		return s
	default:
		return "unknown"
	}
}

func (e *HostEngine) ApplyProfile(p config.Profile, cfg config.Config) error {
	return applyProfile(e.Paths, p, cfg)
}
func (e *ContainerEngine) ApplyProfile(p config.Profile, cfg config.Config) error {
	return applyProfile(e.Paths, p, cfg)
}

func applyProfile(paths Paths, p config.Profile, cfg config.Config) error {
	if err := paths.ensure(); err != nil {
		return err
	}
	path := filepath.Join(paths.VMDir, "vm.toml")
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if len(data) == 0 {
		return fmt.Errorf("VM config does not exist: %s", path)
	}
	var root map[string]any
	if err = toml.Unmarshal(data, &root); err != nil {
		return err
	}
	root["cpus"] = p.CPUs
	root["memory_mib"] = p.Memory
	display := table(root, "display")
	display["resolution"] = p.Display
	extra := table(root, "extra_env")
	cache := cfg.ShaderCache
	if cache == "" {
		cache = "2G"
	}
	extra["MESA_SHADER_CACHE_MAX_SIZE"] = cache
	extra["REIMS_VGPU_CLOSE_POLICY"] = "detach"
	extra["REIMS_VGPU_VIEW_STATE"] = paths.ViewStatePath()
	if p.Window {
		extra["REIMS_VGPU_WINDOW"] = "1"
	} else {
		extra["REIMS_VGPU_WINDOW"] = "0"
	}
	if _, err = os.Stat(path + ".blackburn-backup"); os.IsNotExist(err) {
		if err = writeAtomic(path+".blackburn-backup", data, 0600); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	b, err := toml.Marshal(root)
	if err != nil {
		return err
	}
	return writeAtomic(path, b, 0600)
}

func table(root map[string]any, name string) map[string]any {
	if m, ok := root[name].(map[string]any); ok {
		return m
	}
	m := map[string]any{}
	root[name] = m
	return m
}

func (e *HostEngine) Start(ctx context.Context, opts StartOptions) error {
	return startHost(ctx, e.Paths, e.Run, opts)
}
func (e *ContainerEngine) Start(ctx context.Context, opts StartOptions) error {
	return startContainer(ctx, e.Paths, e.Run, opts)
}

func prepareStart(p Paths, opts StartOptions) ([]string, error) {
	if !validVMName(p.VMName) {
		return nil, fmt.Errorf("invalid VM name %q", p.VMName)
	}
	if err := p.ensure(); err != nil {
		return nil, err
	}
	view, resolution := "visible\n", opts.Profile.Display
	if !opts.Profile.Window {
		view = "hidden\n"
	}
	viewer := "headless\n"
	if opts.Profile.Window {
		viewer = "native\n"
	}
	for path, value := range map[string]string{p.ViewStatePath(): view, p.ViewPath(): map[bool]string{true: "native\n", false: "headless\n"}[opts.Profile.Window], p.ResolutionPath(): resolution + "\n", p.ViewerCapabilityPath(): viewer} {
		if err := writeAtomic(path, []byte(value), 0600); err != nil {
			return nil, err
		}
	}
	return ctlEnv(p), nil
}

func startHost(ctx context.Context, p Paths, run Runner, opts StartOptions) error {
	env, err := prepareStart(p, opts)
	if err != nil {
		return err
	}
	args := []string{ctlPath(p), "start", p.VMName}
	if !opts.Profile.Window {
		args = append(args, "--headless")
	}
	if opts.Config.CPUSet != "" {
		args = append([]string{"taskset", "-c", opts.Config.CPUSet}, args...)
	}
	_, err = execute(ctx, run, args, env)
	return err
}

func startContainer(ctx context.Context, p Paths, run Runner, opts StartOptions) error {
	ctlEnvironment, err := prepareStart(p, opts)
	if err != nil {
		return err
	}
	args := []string{p.Docker, "run", "--detach", "--name", p.Container}
	args = append(args, "--user", strconv.Itoa(os.Getuid())+":"+strconv.Itoa(os.Getgid()))
	if opts.Config.CPUSet != "" {
		args = append(args, "--cpuset-cpus", opts.Config.CPUSet)
	}
	args = append(args, "--device", "/dev/kvm", "--device", "/dev/udmabuf")
	if _, err := os.Stat(p.RenderNode); err == nil {
		args = append(args, "--device", p.RenderNode)
	}
	args = append(args, "--mount", "type=bind,src="+p.ReimsDataDir+",dst="+p.ReimsDataDir, "--mount", "type=bind,src="+p.ReimsConfigDir+",dst="+p.ReimsConfigDir)
	for _, dir := range []string{p.BinDir, p.RunDir, p.LogsDir, p.ShotsDir} {
		args = append(args, "--mount", "type=bind,src="+dir+",dst="+dir)
	}
	mountedRuntime := ""
	if runtimeDir := os.Getenv("XDG_RUNTIME_DIR"); runtimeDir != "" {
		if _, err := os.Stat(runtimeDir); err == nil {
			args = append(args, "--mount", "type=bind,src="+runtimeDir+",dst="+runtimeDir, "--env", "XDG_RUNTIME_DIR="+runtimeDir)
			mountedRuntime = runtimeDir
		}
	}
	if display := os.Getenv("WAYLAND_DISPLAY"); display != "" {
		args = append(args, "--env", "WAYLAND_DISPLAY="+display)
		socket := display
		if !filepath.IsAbs(socket) {
			socket = filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), socket)
		}
		if _, err := os.Stat(socket); err == nil {
			parent := filepath.Dir(socket)
			if parent != mountedRuntime {
				args = append(args, "--mount", "type=bind,src="+parent+",dst="+parent)
			}
		}
	}
	for _, item := range ctlEnvironment {
		args = append(args, "--env", item)
	}
	if p.NVIDIA {
		args = append(args, "--gpus", "all", "--env", "NVIDIA_VISIBLE_DEVICES=all", "--env", "NVIDIA_DRIVER_CAPABILITIES=compute,graphics,utility")
	}
	args = append(args, p.Container, "sleep", "infinity")
	if _, err = execute(ctx, run, args, nil); err != nil {
		return err
	}
	ctl := append(containerExecPrefix(p), containerCtlPath(p), "start", p.VMName)
	if !opts.Profile.Window {
		ctl = append(ctl, "--headless")
	}
	_, err = execute(ctx, run, ctl, nil)
	if err != nil {
		_, stopErr := execute(context.Background(), run, []string{p.Docker, "stop", "-t", "5", p.Container}, nil)
		_, rmErr := execute(context.Background(), run, []string{p.Docker, "rm", p.Container}, nil)
		if rmErr != nil {
			return errors.Join(err, stopErr, fmt.Errorf("remove failed container %s: %w", p.Container, rmErr))
		}
	}
	return err
}

func (e *HostEngine) Stop(ctx context.Context, opts StopOptions) error {
	return stopHost(ctx, e.Paths, e.Run, opts)
}
func (e *ContainerEngine) Stop(ctx context.Context, opts StopOptions) error {
	args := append(containerExecPrefix(e.Paths), containerCtlPath(e.Paths), "stop", e.Paths.VMName)
	if opts.Timeout > 0 {
		args = append(args, "--timeout", strconv.Itoa(max(1, int(opts.Timeout.Seconds()))))
	}
	if _, err := execute(ctx, e.Run, args, nil); err != nil {
		return err
	}
	if _, err := execute(ctx, e.Run, []string{e.Paths.Docker, "stop", e.Paths.Container}, nil); err != nil {
		return err
	}
	_, err := execute(ctx, e.Run, []string{e.Paths.Docker, "rm", e.Paths.Container}, nil)
	return err
}

// RetireContainer stops and removes a stopped container once QEMU is confirmed stopped.
func (e *ContainerEngine) RetireContainer(ctx context.Context) error {
	out, err := execute(ctx, e.Run, []string{e.Paths.Docker, "inspect", "--format", "{{.State.Running}}", e.Paths.Container}, nil)
	if err != nil {
		if strings.Contains(strings.ToLower(out+err.Error()), "no such") {
			return nil
		}
		return err
	}
	if strings.TrimSpace(out) == "true" {
		if _, err = execute(ctx, e.Run, []string{e.Paths.Docker, "stop", e.Paths.Container}, nil); err != nil {
			return err
		}
	}
	_, err = execute(ctx, e.Run, []string{e.Paths.Docker, "rm", e.Paths.Container}, nil)
	return err
}
func stopHost(ctx context.Context, p Paths, run Runner, opts StopOptions) error {
	args := []string{ctlPath(p), "stop", p.VMName}
	if opts.Timeout > 0 {
		args = append(args, "--timeout", strconv.Itoa(max(1, int(opts.Timeout.Seconds()))))
	}
	_, err := execute(ctx, run, args, ctlEnv(p))
	return err
}

func (e *HostEngine) QEMURSSMiB(ctx context.Context) (int64, error) {
	return qemuRSS(ctx, e.Paths, e.Run, false)
}
func (e *ContainerEngine) QEMURSSMiB(ctx context.Context) (int64, error) {
	return qemuRSS(ctx, e.Paths, e.Run, true)
}

func QEMURSSMiBForPID(p Paths, pid int) (int64, error) {
	if pid <= 0 {
		b, err := os.ReadFile(filepath.Join(p.VMDir, "qemu.pid"))
		if err != nil {
			return 0, err
		}
		pid, err = strconv.Atoi(strings.TrimSpace(string(b)))
		if err != nil {
			return 0, err
		}
	}
	if pid < 1 {
		return 0, fmt.Errorf("QEMU PID unavailable")
	}
	b, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "status"))
	if err != nil {
		return 0, err
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "VmRSS:") {
			f := strings.Fields(line)
			if len(f) < 2 {
				break
			}
			kb, err := strconv.ParseInt(f[1], 10, 64)
			return kb / 1024, err
		}
	}
	return 0, fmt.Errorf("VmRSS missing for PID %d", pid)
}

func qemuRSS(ctx context.Context, p Paths, run Runner, container bool) (int64, error) {
	var pid int
	if container {
		out, err := execute(ctx, run, []string{p.Docker, "top", p.Container, "-eo", "pid,args"}, nil)
		if err != nil {
			return 0, err
		}
		for _, line := range strings.Split(out, "\n") {
			f := strings.Fields(line)
			if len(f) > 1 && strings.Contains(strings.ToLower(strings.Join(f[1:], " ")), "qemu-system") {
				pid, _ = strconv.Atoi(f[0])
				break
			}
		}
		if pid == 0 {
			return 0, fmt.Errorf("QEMU process not found in container %s", p.Container)
		}
	} else {
		if s, err := state(ctx, p, run); err == nil {
			pid = s.PID
		}
	}
	return QEMURSSMiBForPID(p, pid)
}

func ctlPath(p Paths) string {
	path := filepath.Join(p.BinDir, "reims-ctl")
	if _, err := os.Stat(path); err == nil {
		return path
	}
	return "reims-ctl"
}
func containerCtlPath(p Paths) string { return filepath.Join(p.BinDir, "reims-ctl") }
func containerExecPrefix(p Paths) []string {
	return []string{p.Docker, "exec", "--env", "REIMS_CTL_DATA_DIR=" + p.ReimsDataDir, "--env", "REIMS_CTL_CONFIG_DIR=" + p.ReimsConfigDir, p.Container}
}
func ctlEnv(p Paths) []string {
	return []string{"REIMS_CTL_DATA_DIR=" + p.ReimsDataDir, "REIMS_CTL_CONFIG_DIR=" + p.ReimsConfigDir}
}

func writeAtomic(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".blackburn-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(mode); err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

func parsePID(s string) int { n, _ := strconv.Atoi(strings.TrimSpace(s)); return n }
