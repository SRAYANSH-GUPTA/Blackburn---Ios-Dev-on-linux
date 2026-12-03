package vm

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"blackburn/internal/config"
	"github.com/pelletier/go-toml/v2"
)

type recordedCall struct {
	args []string
	env  []string
}

func testPaths(t *testing.T) Paths {
	t.Helper()
	root := t.TempDir()
	cfg := config.Defaults()
	cfg.DataDir = filepath.Join(root, "data")
	return ResolvePathsFrom(cfg, []string{"HOME=" + root, "XDG_DATA_HOME=" + filepath.Join(root, "xdg-data"), "XDG_CONFIG_HOME=" + filepath.Join(root, "xdg-config")})
}

func lastEnv(env []string, key string) string {
	for i := len(env) - 1; i >= 0; i-- {
		if strings.HasPrefix(env[i], key+"=") {
			return strings.TrimPrefix(env[i], key+"=")
		}
	}
	return ""
}

func hasArg(args []string, value string) bool {
	for _, arg := range args {
		if arg == value {
			return true
		}
	}
	return false
}

func TestResolvePathsAndOverrides(t *testing.T) {
	cfg := config.Defaults()
	p := ResolvePathsFrom(cfg, []string{
		"HOME=/tmp/test-home", "XDG_DATA_HOME=/srv/data", "XDG_CONFIG_HOME=/srv/config",
		"BLACKBURN_VM=work_2", "BLACKBURN_RUNTIME=container", "BLACKBURN_CONTAINER=vm-image",
		"BLACKBURN_CONTAINER_BIN=podman", "BLACKBURN_RENDER_NODE=/dev/dri/renderD129", "BLACKBURN_NVIDIA=true",
	})
	if p.DataDir != "/srv/data/blackburn" || p.ReimsDataDir != "/srv/data/blackburn/reims" || p.BinDir != "/srv/data/blackburn/bin" || p.RunDir != "/srv/data/blackburn/run" || p.LogsDir != "/srv/data/blackburn/logs" || p.ShotsDir != "/srv/data/blackburn/shots" || p.SrcDir != "/srv/data/blackburn/src" {
		t.Fatalf("unexpected XDG layout: %+v", p)
	}
	if p.ConfigDir != "/srv/config/blackburn" || p.ReimsConfigDir != "/srv/config/blackburn/reims" || p.VMName != "work_2" || p.Runtime != "container" || p.Container != "vm-image" || p.Docker != "podman" || p.RenderNode != "/dev/dri/renderD129" || !p.NVIDIA {
		t.Fatalf("overrides not applied: %+v", p)
	}
	p = ResolvePathsFrom(cfg, []string{"HOME=/tmp/test-home"})
	if p.DataDir != "/tmp/test-home/.local/share/blackburn" || p.VMName != "mac" || p.Runtime != "host" || p.Container != "blackburn-vm" || p.Docker != "docker" || p.RenderNode != "/dev/dri/renderD128" {
		t.Fatalf("unexpected defaults: %+v", p)
	}
}

func TestParseStatusJSONAndTextFallback(t *testing.T) {
	status, err := parseStatus(`[{"name":"mac","state":"running","pid":17,"headless":true},{"name":"old","state":"broken","pid":null,"why":"bad config"}]`, "mac")
	if err != nil || status.State != "running" || status.PID != 17 || !status.Headless {
		t.Fatalf("JSON status: %+v %v", status, err)
	}
	status, err = parseStatus(`[{"name":"old","state":"broken","why":"bad config"}]`, "old")
	if err != nil || status.State != "broken" || status.Why != "bad config" {
		t.Fatalf("broken status: %+v %v", status, err)
	}
	status, err = parseStatus("mac paused pid=42 why=full headless\n", "mac")
	if err != nil || status.State != "paused" || status.PID != 42 || status.Why != "full" || !status.Headless {
		t.Fatalf("text status: %+v %v", status, err)
	}
	status, err = parseStatus("[]", "missing")
	if err != nil || status.State != "stopped" {
		t.Fatalf("missing status: %+v %v", status, err)
	}
	status, err = parseStatus(`[{"name":"mac","state":"new-state"}]`, "mac")
	if err != nil || status.State != "unknown" {
		t.Fatalf("unknown status: %+v %v", status, err)
	}
	if _, err = parseStatus("unrecognized", "mac"); err == nil {
		t.Fatal("malformed text accepted")
	}
}

func TestStateUsesJSONThenTextAndPassesDataDirectories(t *testing.T) {
	p := testPaths(t)
	var calls []recordedCall
	run := func(_ context.Context, args, env []string) (string, error) {
		calls = append(calls, recordedCall{append([]string(nil), args...), append([]string(nil), env...)})
		if hasArg(args, "--json") {
			return "unsupported", fmt.Errorf("unsupported JSON")
		}
		return "mac running pid=31", nil
	}
	got, err := (&HostEngine{Paths: p, Run: run}).State(context.Background())
	if err != nil || got.State != "running" || got.PID != 31 || len(calls) != 2 {
		t.Fatalf("state=%+v calls=%d err=%v", got, len(calls), err)
	}
	for _, call := range calls {
		if lastEnv(call.env, "REIMS_CTL_DATA_DIR") != p.ReimsDataDir || lastEnv(call.env, "REIMS_CTL_CONFIG_DIR") != p.ReimsConfigDir {
			t.Fatalf("missing Reims paths: %+v", call.env)
		}
	}
}

func TestApplyProfilePreservesUnrelatedVMConfigAndFirstBackup(t *testing.T) {
	p := testPaths(t)
	if err := os.MkdirAll(p.VMDir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(p.VMDir, "vm.toml")
	original := []byte(`name = "mac"
cpus = 2
memory_mib = 4096
disk = "disk.qcow2"
extra_args = ["-set", "drive.disk.cache=writeback"]
[display]
resolution = "800x600"
[network]
enabled = false
ssh_port = 3333
[gpu]
device_id = 4660
[extra_env]
KEEP = "yes"
`)
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	profile := config.Defaults().Profiles["studio"]
	cfg := config.Defaults()
	if err := (&HostEngine{Paths: p}).ApplyProfile(profile, cfg); err != nil {
		t.Fatal(err)
	}
	backup, err := os.ReadFile(path + ".blackburn-backup")
	if err != nil || string(backup) != string(original) {
		t.Fatalf("backup changed: %s %v", backup, err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err = toml.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["cpus"] != int64(profile.CPUs) || doc["memory_mib"] != int64(profile.Memory) || doc["disk"] != "disk.qcow2" {
		t.Fatalf("root keys not updated/preserved: %#v", doc)
	}
	if got := doc["extra_args"].([]any); len(got) != 2 || got[0] != "-set" {
		t.Fatalf("extra_args lost: %#v", got)
	}
	network := doc["network"].(map[string]any)
	if network["enabled"] != false || network["ssh_port"] != int64(3333) {
		t.Fatalf("network changed: %#v", network)
	}
	display := doc["display"].(map[string]any)
	if display["resolution"] != profile.Display {
		t.Fatalf("resolution: %#v", display)
	}
	extra := doc["extra_env"].(map[string]any)
	if extra["KEEP"] != "yes" || extra["MESA_SHADER_CACHE_MAX_SIZE"] != "2G" || extra["REIMS_VGPU_CLOSE_POLICY"] != "detach" || extra["REIMS_VGPU_VIEW_STATE"] != p.ViewStatePath() || extra["REIMS_VGPU_WINDOW"] != "1" {
		t.Fatalf("extra env: %#v", extra)
	}
	profile.Window = false
	if err := (&HostEngine{Paths: p}).ApplyProfile(profile, cfg); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path + ".blackburn-backup"); string(got) != string(original) {
		t.Fatal("later update replaced the retained backup")
	}
}

func TestStartHostWritesControlFilesAndPinsCPUs(t *testing.T) {
	p := testPaths(t)
	var got recordedCall
	run := func(_ context.Context, args, env []string) (string, error) {
		got = recordedCall{append([]string(nil), args...), append([]string(nil), env...)}
		return "started", nil
	}
	cfg := config.Defaults()
	cfg.CPUSet = "2-5"
	profile := cfg.Profiles["headless"]
	if err := (&HostEngine{Paths: p, Run: run}).Start(context.Background(), StartOptions{Profile: profile, Config: cfg}); err != nil {
		t.Fatal(err)
	}
	if len(got.args) < 5 || strings.Join(got.args[:4], " ") != "taskset -c 2-5 reims-ctl" || !hasArg(got.args, "--headless") {
		t.Fatalf("host start args: %v", got.args)
	}
	if lastEnv(got.env, "REIMS_CTL_DATA_DIR") != p.ReimsDataDir || lastEnv(got.env, "REIMS_CTL_CONFIG_DIR") != p.ReimsConfigDir {
		t.Fatalf("start environment: %v", got.env)
	}
	for path, want := range map[string]string{p.ViewStatePath(): "hidden\n", p.ViewPath(): "headless\n", p.ResolutionPath(): profile.Display + "\n", p.ViewerCapabilityPath(): "headless\n"} {
		if b, err := os.ReadFile(path); err != nil || string(b) != want {
			t.Errorf("%s=%q, err=%v; want %q", path, b, err, want)
		}
	}
}

func TestStartContainerAddsDevicesMountsCPUSetAndNVIDIA(t *testing.T) {
	p := testPaths(t)
	p.Runtime, p.NVIDIA = "container", true
	var calls []recordedCall
	run := func(_ context.Context, args, env []string) (string, error) {
		calls = append(calls, recordedCall{append([]string(nil), args...), append([]string(nil), env...)})
		return "ok", nil
	}
	cfg := config.Defaults()
	cfg.CPUSet = "0-3"
	profile := cfg.Profiles["studio"]
	if err := (&ContainerEngine{Paths: p, Run: run}).Start(context.Background(), StartOptions{Profile: profile, Config: cfg}); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || !hasArg(calls[0].args, "--cpuset-cpus") || !hasArg(calls[0].args, "0-3") || !hasArg(calls[0].args, "/dev/kvm") || !hasArg(calls[0].args, "/dev/udmabuf") || !hasArg(calls[0].args, "--gpus") || !hasArg(calls[0].args, "all") {
		t.Fatalf("container run args: %+v", calls)
	}
	if !hasArg(calls[0].args, "--user") || !strings.Contains(strings.Join(calls[0].args, " "), p.ReimsDataDir) || !strings.Contains(strings.Join(calls[0].args, " "), p.ReimsConfigDir) {
		t.Fatalf("container mounts/user missing: %v", calls[0].args)
	}
	if !hasArg(calls[1].args, containerCtlPath(p)) || !hasArg(calls[1].args, p.VMName) {
		t.Fatalf("container start command: %v", calls[1].args)
	}
	for _, call := range calls {
		for _, key := range []string{"REIMS_CTL_DATA_DIR", "REIMS_CTL_CONFIG_DIR"} {
			if !strings.Contains(strings.Join(call.args, " "), key+"=") {
				t.Errorf("container command omitted %s: %v", key, call.args)
			}
		}
	}
	if strings.Contains(strings.Join(calls[0].args, " "), "wayvnc") || strings.Contains(strings.Join(calls[0].args, " "), "sway") {
		t.Fatal("forbidden desktop components appeared")
	}
}

func TestStopNeverUsesForceAndRetiresContainerAfterSuccess(t *testing.T) {
	p := testPaths(t)
	var hostArgs []string
	host := &HostEngine{Paths: p, Run: func(_ context.Context, args, _ []string) (string, error) { hostArgs = args; return "", nil }}
	if err := host.Stop(context.Background(), StopOptions{Timeout: 30 * time.Second}); err != nil {
		t.Fatal(err)
	}
	if hasArg(hostArgs, "--force") || !hasArg(hostArgs, "--timeout") {
		t.Fatalf("unsafe stop args: %v", hostArgs)
	}
	var calls [][]string
	container := &ContainerEngine{Paths: p, Run: func(_ context.Context, args, _ []string) (string, error) { calls = append(calls, args); return "", nil }}
	if err := container.Stop(context.Background(), StopOptions{}); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 3 || !hasArg(calls[0], "stop") || !hasArg(calls[1], "stop") || !hasArg(calls[2], "rm") || hasArg(calls[0], "--force") || hasArg(calls[1], "--force") || hasArg(calls[2], "--force") {
		t.Fatalf("container retirement order: %v", calls)
	}
}

func TestQEMURSSUsesStatePIDAndContainerTop(t *testing.T) {
	p := testPaths(t)
	pid := os.Getpid()
	runner := func(_ context.Context, args, _ []string) (string, error) {
		if hasArg(args, "--json") {
			return fmt.Sprintf(`[{"name":"mac","state":"running","pid":%d}]`, pid), nil
		}
		return "", nil
	}
	miB, err := (&HostEngine{Paths: p, Run: runner}).QEMURSSMiB(context.Background())
	if err != nil || miB <= 0 {
		t.Fatalf("host RSS=%d err=%v", miB, err)
	}
	containerRun := func(_ context.Context, args, _ []string) (string, error) {
		return fmt.Sprintf("PID COMMAND\n%d qemu-system-x86_64", pid), nil
	}
	miB, err = (&ContainerEngine{Paths: p, Run: containerRun}).QEMURSSMiB(context.Background())
	if err != nil || miB <= 0 {
		t.Fatalf("container RSS=%d err=%v", miB, err)
	}
}

func TestQEMURSSMiBForPIDReadsProcWithoutSubprocess(t *testing.T) {
	p := testPaths(t)

	miB, err := QEMURSSMiBForPID(p, os.Getpid())
	if err != nil || miB <= 0 {
		t.Fatalf("direct RSS=%d err=%v", miB, err)
	}

	if err := os.MkdirAll(p.VMDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.VMDir, "qemu.pid"), []byte(fmt.Sprintf(" %d\n", os.Getpid())), 0600); err != nil {
		t.Fatal(err)
	}
	miB, err = QEMURSSMiBForPID(p, 0)
	if err != nil || miB <= 0 {
		t.Fatalf("fallback RSS=%d err=%v", miB, err)
	}

	if err := os.Remove(filepath.Join(p.VMDir, "qemu.pid")); err != nil {
		t.Fatal(err)
	}
	if _, err := QEMURSSMiBForPID(p, -1); err == nil {
		t.Fatal("negative PID without qemu.pid succeeded")
	}
}

func TestViewStateAndCapabilities(t *testing.T) {
	p := testPaths(t)
	e := &HostEngine{Paths: p}
	if err := e.ViewSet("detach"); err != nil {
		t.Fatal(err)
	}
	if got, err := e.ViewGet(); err != nil || got != "hidden" {
		t.Fatalf("view=%q err=%v", got, err)
	}
	if err := e.ViewSet("attach"); err != nil {
		t.Fatal(err)
	}
	if got, err := e.ViewGet(); err != nil || got != "visible" {
		t.Fatalf("view=%q err=%v", got, err)
	}
	if err := e.ViewSet("unknown"); err == nil {
		t.Fatal("invalid target accepted")
	}
	if err := os.MkdirAll(filepath.Dir(p.CapabilitiesPath()), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.CapabilitiesPath(), []byte("detach-v1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.ViewerCapabilityPath(), []byte("native\n"), 0600); err != nil {
		t.Fatal(err)
	}
	caps, err := e.ViewCapabilities(true)
	if err != nil || !caps.Detach || !caps.Viewer || !caps.Running {
		t.Fatalf("capabilities=%+v err=%v", caps, err)
	}
	caps, err = e.ViewCapabilities(false)
	if err != nil || !caps.Detach || caps.Viewer || caps.Running {
		t.Fatalf("stopped capabilities=%+v err=%v", caps, err)
	}
}

func TestDoctorChecksContainerOnlyWhenSelected(t *testing.T) {
	p := testPaths(t)
	var commands [][]string
	run := func(_ context.Context, args, _ []string) (string, error) {
		commands = append(commands, args)
		if hasArg(args, "--summary") {
			return "driverName = Intel ANV", nil
		}
		return "Docker version test", nil
	}
	p.Runtime = "host"
	checks := doctorChecks(context.Background(), p, run)
	for _, check := range checks {
		if check.Name == "container_engine" {
			t.Fatal("host runtime checked container engine")
		}
	}
	p.Runtime = "container"
	checks = doctorChecks(context.Background(), p, run)
	found := false
	for _, check := range checks {
		if check.Name == "container_engine" && check.OK {
			found = true
		}
	}
	if !found || !kernelAtLeast("7.2.0-generic", "7.2") || kernelAtLeast("7.1.99", "7.2") {
		t.Fatalf("container/kernel checks: %+v", checks)
	}
}

func TestEngineInterfaceImplementations(t *testing.T) {
	var _ Engine = (*HostEngine)(nil)
	var _ Engine = (*ContainerEngine)(nil)
}

func TestContainerEngineStateStoppedOnMissingOrExitedContainer(t *testing.T) {
	p := testPaths(t)
	for _, tc := range []struct {
		name string
		out  string
		err  error
	}{
		{"missing", "Error: No such object: blackburn-vm", os.ErrNotExist},
		{"exited", "false\n", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			execCalled := false
			e := &ContainerEngine{Paths: p, Run: func(_ context.Context, args, _ []string) (string, error) {
				if hasArg(args, "exec") {
					execCalled = true
				}
				return tc.out, tc.err
			}}
			got, err := e.State(context.Background())
			if err != nil || got.State != "stopped" || execCalled {
				t.Fatalf("state=%+v err=%v execCalled=%v", got, err, execCalled)
			}
		})
	}
}

func TestStartContainerStopsAndRemovesOnFailure(t *testing.T) {
	p := testPaths(t)
	p.Runtime = "container"
	var calls [][]string
	e := &ContainerEngine{Paths: p, Run: func(_ context.Context, args, _ []string) (string, error) {
		calls = append(calls, append([]string(nil), args...))
		if len(args) > 2 && args[1] == "exec" {
			return "", errors.New("start failed")
		}
		if len(args) > 1 && args[1] == "rm" {
			return "", errors.New("rm failed")
		}
		return "", nil
	}}
	err := e.Start(context.Background(), StartOptions{Profile: config.Defaults().Profiles["studio"], Config: config.Defaults()})
	if err == nil || !strings.Contains(err.Error(), "start failed") || !strings.Contains(err.Error(), "remove failed container") {
		t.Fatalf("expected joined start+rm error, got %v", err)
	}
	if len(calls) != 4 || calls[2][1] != "stop" || calls[3][1] != "rm" {
		t.Fatalf("expected run, exec, stop, rm sequence, got %v", calls)
	}
}

func TestDoctorChecksVulkanDriverDetection(t *testing.T) {
	p := testPaths(t)
	cases := []struct {
		name   string
		output string
		wantOK bool
		detail string
	}{
		{
			name:   "intel_mesa_anv",
			output: "Devices:\n\tdeviceName = Intel(R) Arc(tm) Graphics (MTL)\n\tdriverID = DRIVER_ID_INTEL_OPEN_SOURCE_MESA\n\tdriverName = Intel open-source Mesa driver\n",
			wantOK: true,
			detail: "Intel open-source Mesa driver",
		},
		{
			name:   "amd_radv",
			output: "\tdriverID = DRIVER_ID_MESA_RADV\n\tdriverName = radv\n",
			wantOK: true,
			detail: "radv",
		},
		{
			name:   "nvidia_nvk",
			output: "\tdriverID = DRIVER_ID_MESA_NVK\n\tdriverName = NVK\n",
			wantOK: true,
			detail: "NVK",
		},
		{
			name:   "software_llvmpipe",
			output: "\tdriverID = DRIVER_ID_MESA_LLVMPIPE\n\tdriverName = llvmpipe\n",
			wantOK: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			run := func(_ context.Context, args, _ []string) (string, error) {
				if hasArg(args, "--summary") {
					return tc.output, nil
				}
				return "", nil
			}
			checks := doctorChecks(context.Background(), p, run)
			var got *Check
			for i := range checks {
				if checks[i].Name == "vulkan" {
					got = &checks[i]
					break
				}
			}
			if got == nil || got.OK != tc.wantOK {
				t.Fatalf("vulkan check=%+v wantOK=%v", got, tc.wantOK)
			}
			if tc.detail != "" && !strings.Contains(got.Detail, tc.detail) {
				t.Fatalf("vulkan detail=%q missing %q", got.Detail, tc.detail)
			}
		})
	}
}
