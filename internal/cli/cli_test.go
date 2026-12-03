package cli

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"blackburn/internal/config"
	"blackburn/internal/hardware"
	"github.com/pelletier/go-toml/v2"
)

func testApp(t *testing.T) (*App, *bytes.Buffer, *[][]string) {
	t.Helper()
	dir := t.TempDir()
	out := &bytes.Buffer{}
	calls := [][]string{}
	a := &App{Out: out, Err: &bytes.Buffer{}, Root: dir, ConfigPath: filepath.Join(dir, "config.toml"), StateDir: filepath.Join(dir, "state"), Env: []string{"BLACKBURN_ENV=" + filepath.Join(dir, "absent.env"), "BLACKBURN_DATA_DIR=" + dir, "BLACKBURN_SIM_STATE_DIR=" + filepath.Join(dir, "sim"), "HOME=" + dir}, Timeout: time.Second}
	paths := a.vmPaths(config.Defaults())
	if err := os.MkdirAll(paths.VMDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(paths.VMRunDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(paths.VMDir, "vm.toml"), []byte("name='mac'\ndisk='disk.qcow2'\ncpus=4\nmemory_mib=5120\n[display]\nresolution='640x480'\n[extra_env]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.ViewStatePath(), []byte("visible\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.ViewerCapabilityPath(), []byte("native\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(paths.CapabilitiesPath()), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.CapabilitiesPath(), []byte("detach-v1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	a.Run = func(_ context.Context, args, env []string) (string, error) {
		calls = append(calls, append([]string{}, args...))
		joined := strings.Join(args, " ")
		switch {
		case strings.HasSuffix(joined, "view get"):
			return "native\n", nil
		case strings.Contains(joined, "reims-ctl list"):
			return "mac running\n", nil
		case strings.HasSuffix(joined, "uname -m"):
			return "x86_64\n", nil
		case strings.Contains(joined, "list devices booted"):
			return `{"devices":{"runtime":[{"udid":"SIM-1","state":"Booted"}]}}`, nil
		case strings.Contains(joined, "list devices available -j") || strings.Contains(joined, "'devices' 'available' '-j'"):
			return `{"devices":{"runtime":[{"udid":"SIM-1","name":"iPhone (blackburn slim)","state":"Booted","isAvailable":true}]}}`, nil
		case strings.HasSuffix(joined, " udid"):
			return "SIM-1\n", nil
		default:
			return "ok\n", nil
		}
	}
	return a, out, &calls
}
func TestCLIInvalidArgsNoMutation(t *testing.T) {
	for _, args := range [][]string{{"up", "--mode=unknown"}, {"up", "--wat"}, {"up", "junk"}, {"down", "--timeout=-1s"}, {"mode", "set", "wat"}, {"mode", "set", "studio", "--apply"}, {"config", "set", "bad", "1"}, {"sim", "run"}, {"sim", "wat"}, {"bogus"}, {"studio"}, {"up", "--mode=stream"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			a, _, calls := testApp(t)
			if exit := a.Main(args); exit != 2 {
				t.Fatalf("exit %d", exit)
			}
			if len(*calls) > 0 {
				t.Fatal("provider invoked", *calls)
			}
			if _, e := os.Stat(a.ConfigPath); !os.IsNotExist(e) {
				t.Fatal("config mutated")
			}
		})
	}
}
func TestModeAndConfigCommands(t *testing.T) {
	a, out, _ := testApp(t)
	for _, args := range [][]string{{"mode", "set", "local"}, {"mode", "get"}, {"config", "set", "profiles.studio.vcpus", "7"}, {"config", "get", "profiles.studio.vcpus"}, {"config", "show", "--effective"}, {"config", "validate"}, {"mode", "list"}} {
		if exit := a.Main(args); exit != 0 {
			t.Fatal(args, exit, a.Err)
		}
	}
	c, e := config.Load(a.ConfigPath)
	if e != nil || c.Mode != "studio" || c.Profiles["studio"].CPUs != 7 {
		t.Fatal(c, e)
	}
	if !strings.Contains(out.String(), "studio") {
		t.Fatal(out.String())
	}
}
func TestStatusJSON(t *testing.T) {
	a, out, _ := testApp(t)
	c := config.Defaults()
	_ = a.save(Session{Mode: "studio", Profile: c.Profiles["studio"], Endpoint: c.Endpoints["local"], Stage: "SIM_READY", Device: "SIM-1"})
	if exit := a.Main([]string{"status", "--json"}); exit != 0 {
		t.Fatal(exit)
	}
	var v map[string]any
	if e := json.Unmarshal(out.Bytes(), &v); e != nil {
		t.Fatal(e, out.String())
	}
	if v["schema_version"] != float64(1) || v["running_mode"] != "studio" || v["active_simulator"] != "SIM-1" || v["view_transport"] != "none" {
		t.Fatal(v)
	}
	if v["desired_mode"] != "headless" {
		t.Fatal("desired and running conflated")
	}
}

func TestStatusUsesOneVMObservationForViewerAndRSS(t *testing.T) {
	a, out, _ := testApp(t)
	c := config.Defaults()
	if err := a.save(Session{Mode: "studio", Profile: c.Profiles["studio"], Endpoint: c.Endpoints["local"], Stage: "SIM_READY", Device: "SIM-1"}); err != nil {
		t.Fatal(err)
	}
	run := a.Run
	listCalls := 0
	a.Run = func(ctx context.Context, args, env []string) (string, error) {
		if len(args) > 1 && args[0] == "reims-ctl" && args[1] == "list" {
			listCalls++
			return fmt.Sprintf(`[{"name":"mac","state":"running","pid":%d}]`, os.Getpid()), nil
		}
		return run(ctx, args, env)
	}
	if exit := a.Main([]string{"status", "--json"}); exit != 0 {
		t.Fatal(exit, a.Err)
	}
	var status struct {
		VMState    string         `json:"vm_state"`
		ViewerType string         `json:"viewer_type"`
		Memory     map[string]any `json:"memory"`
	}
	if err := json.Unmarshal(out.Bytes(), &status); err != nil {
		t.Fatal(err, out.String())
	}
	if listCalls != 1 || status.VMState != "running" || status.ViewerType != "native" || status.Memory["qemu_rss_mib"] == nil {
		t.Fatalf("list calls=%d status=%+v", listCalls, status)
	}
}

func TestSSHContextUsesPrivateControlMaster(t *testing.T) {
	a, _, calls := testApp(t)
	if _, err := a.sshContext(context.Background(), config.Defaults().Endpoints["local"], "true"); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 1 {
		t.Fatal(*calls)
	}
	args := (*calls)[0]
	joined := strings.Join(args, " ")
	for _, option := range []string{"ControlMaster=auto", "ControlPersist=300"} {
		if !strings.Contains(joined, "-o "+option) {
			t.Fatalf("missing %s in %v", option, args)
		}
	}
	controlPath := ""
	for _, arg := range args {
		if strings.HasPrefix(arg, "ControlPath=") {
			controlPath = strings.TrimPrefix(arg, "ControlPath=")
		}
	}
	if controlPath == "" || len(args) < 3 || args[len(args)-3] != "--" || args[len(args)-2] != "blackburn" || args[len(args)-1] != "true" {
		t.Fatalf("missing private ControlPath or SSH target delimiter: %v", args)
	}
	info, err := os.Stat(filepath.Dir(controlPath))
	if err != nil || info.Mode().Perm() != 0700 {
		t.Fatalf("ControlPath directory is not private: %s (%v, %v)", controlPath, info, err)
	}
}

func TestSSHContextRejectsInvalidEndpoint(t *testing.T) {
	for _, endpoint := range []string{"", "-bad", "bad alias", "bad\nalias"} {
		a, _, calls := testApp(t)
		if _, err := a.sshContext(context.Background(), config.Endpoint{SSH: endpoint}, "true"); err == nil {
			t.Fatalf("accepted endpoint %q", endpoint)
		}
		if len(*calls) != 0 {
			t.Fatalf("invoked SSH for invalid endpoint %q: %v", endpoint, *calls)
		}
	}
}

func TestDoctorJSONFailureSingleObject(t *testing.T) {
	a, out, _ := testApp(t)
	a.Run = func(context.Context, []string, []string) (string, error) { return "", errors.New("unavailable") }
	if exit := a.Main([]string{"doctor", "--json"}); exit != 3 {
		t.Fatal(exit)
	}
	var result struct {
		OK     bool    `json:"ok"`
		Checks []Check `json:"checks"`
	}
	if e := json.Unmarshal(out.Bytes(), &result); e != nil {
		t.Fatal(e, out.String())
	}
	if result.OK || len(result.Checks) < 8 {
		t.Fatal(result)
	}
}
func TestDoctorHybridSkipsLocalRequirements(t *testing.T) {
	a, out, calls := testApp(t)
	os.MkdirAll(filepath.Join(a.Root, "bin"), 0755)
	os.WriteFile(filepath.Join(a.Root, "bin", "xcross"), []byte("#!/bin/sh\n"), 0755)
	if err := a.installXcross(); err != nil {
		t.Fatal(err)
	}
	a.Run = func(_ context.Context, args, env []string) (string, error) {
		*calls = append(*calls, args)
		return "ok", nil
	}
	if exit := a.Main([]string{"doctor", "--mode=hybrid", "--json"}); exit != 0 {
		t.Fatal(exit, out.String())
	}
	for _, c := range *calls {
		if c[0] != "ssh" && c[0] != filepath.Join(a.Root, "bin", "xcross") {
			t.Fatal("local dependency in hybrid", c)
		}
	}
	var v map[string]any
	if e := json.Unmarshal(out.Bytes(), &v); e != nil || v["ok"] != true {
		t.Fatal(v, e)
	}
}
func TestJSONArgumentError(t *testing.T) {
	a, out, _ := testApp(t)
	if exit := a.Main([]string{"doctor", "--json", "--mode=wat"}); exit != 2 {
		t.Fatal(exit)
	}
	var v map[string]any
	if e := json.Unmarshal(out.Bytes(), &v); e != nil {
		t.Fatal(e)
	}
	if v["error"].(map[string]any)["code"] != "INVALID_CONFIG" {
		t.Fatal(v)
	}
}
func TestRepeatedUpDoesNotStartOrPrewarm(t *testing.T) {
	a, _, calls := testApp(t)
	c := config.Defaults()
	_ = a.save(Session{Mode: "headless", Profile: c.Profiles["headless"], Endpoint: c.Endpoints["local"]})
	if e := a.prewarm(c.Endpoints["local"]); e != nil {
		t.Fatal(e)
	}
	*calls = nil
	for i := 0; i < 2; i++ {
		if exit := a.Main([]string{"up"}); exit != 0 {
			t.Fatal(exit)
		}
	}
	for _, call := range *calls {
		j := strings.Join(call, " ")
		if strings.Contains(j, "reims-ctl start mac") || strings.Contains(j, "blackburn-guest' 'prewarm'") {
			t.Fatal(call)
		}
	}
}
func TestIncompatibleUpDoesNotRestart(t *testing.T) {
	a, _, calls := testApp(t)
	c := config.Defaults()
	_ = a.save(Session{Mode: "headless", Profile: c.Profiles["headless"], Endpoint: c.Endpoints["local"]})
	if exit := a.Main([]string{"up", "--mode=studio"}); exit != 6 {
		t.Fatal(exit)
	}
	for _, call := range *calls {
		if strings.Contains(strings.Join(call, " "), "shutdown") {
			t.Fatal(call)
		}
	}
}
func TestUpWaitSimulator(t *testing.T) {
	a, out, calls := testApp(t)
	c := config.Defaults()
	_ = a.save(Session{Mode: "headless", Profile: c.Profiles["headless"], Endpoint: c.Endpoints["local"]})
	if exit := a.Main([]string{"up", "--wait=simulator"}); exit != 0 {
		t.Fatal(exit, a.Err)
	}
	if !strings.Contains(out.String(), "SIM-1") {
		t.Fatal(out.String())
	}
	s, _ := a.session()
	if s.Device != "SIM-1" || s.Stage != "SIM_READY" {
		t.Fatal(s)
	}
	hasPoolList := false
	for _, call := range *calls {
		if strings.Contains(strings.Join(call, " "), "'xcrun' 'simctl' 'list' 'devices' 'available' '-j'") {
			hasPoolList = true
		}
	}
	if !hasPoolList {
		t.Fatal(*calls)
	}
}
func TestHybridNeverAllocatesLocalVM(t *testing.T) {
	a, _, calls := testApp(t)
	if exit := a.Main([]string{"up", "--mode=remote"}); exit != 0 {
		t.Fatal(exit)
	}
	for _, call := range *calls {
		if call[0] != "ssh" {
			t.Fatal(call)
		}
	}
	s, _ := a.session()
	if s.Profile.Memory != 0 || s.Mode != "hybrid" {
		t.Fatal(s)
	}
}
func TestDirectFailsBeforeMutation(t *testing.T) {
	a, _, calls := testApp(t)
	if exit := a.Main([]string{"up", "--mode=direct"}); exit != 3 {
		t.Fatal(exit)
	}
	if len(*calls) != 0 {
		t.Fatal(*calls)
	}
}
func TestPrewarmFailureBlocksSimulatorBoot(t *testing.T) {
	a, _, calls := testApp(t)
	a.Run = func(_ context.Context, args, env []string) (string, error) {
		*calls = append(*calls, args)
		return "", errors.New("signature failure")
	}
	if exit := a.Main([]string{"sim", "up"}); exit != 5 {
		t.Fatal(exit)
	}
	if len(*calls) != 1 || (*calls)[0][0] != "ssh" {
		t.Fatal(*calls)
	}
}
func TestSimUpReturnsExplicitUDIDAndPersists(t *testing.T) {
	a, out, calls := testApp(t)
	if exit := a.Main([]string{"sim", "up"}); exit != 0 {
		t.Fatal(exit, a.Err)
	}
	if out.String() != "SIM-1\n" {
		t.Fatal(out.String())
	}
	s, _ := a.session()
	if s.Device != "SIM-1" || s.Stage != "SIM_READY" {
		t.Fatal(s)
	}
	foundPrewarm := false
	for _, call := range *calls {
		foundPrewarm = foundPrewarm || (call[0] == "ssh" && strings.Contains(call[len(call)-1], "'prewarm'"))
	}
	if !foundPrewarm {
		t.Fatal(*calls)
	}
}
func TestSimRunLaunchesBundleNotBuild(t *testing.T) {
	a, _, calls := testApp(t)
	s := Session{Endpoint: config.Defaults().Endpoints["local"]}
	if _, err := a.simManager(s, "", false).Up(context.Background()); err != nil {
		t.Fatal(err)
	}
	if exit := a.Main([]string{"sim", "run", "com.example.app"}); exit != 0 {
		t.Fatal(exit, a.Err)
	}
	last := (*calls)[len(*calls)-1]
	if !strings.Contains(strings.Join(last, " "), "simctl launch 'SIM-1' 'com.example.app'") {
		t.Fatal(last)
	}
	for _, call := range *calls {
		if strings.Contains(strings.Join(call, " "), "simctl launch") && strings.Contains(strings.Join(call, " "), "flutter build") {
			t.Fatal("build command used")
		}
	}
}
func TestStatusAndSimDownDoNotPrewarm(t *testing.T) {
	for _, cmd := range []string{"status", "down"} {
		a, _, calls := testApp(t)
		if exit := a.Main([]string{"sim", cmd}); exit != 0 {
			t.Fatal(exit)
		}
		for _, call := range *calls {
			if strings.Contains(strings.Join(call, " "), "prewarm") {
				t.Fatal(call)
			}
		}
	}
}
func TestOperationLock(t *testing.T) {
	a, _, calls := testApp(t)
	unlock, e := a.lock()
	if e != nil {
		t.Fatal(e)
	}
	defer unlock()
	if exit := a.Main([]string{"up"}); exit != 4 {
		t.Fatal(exit)
	}
	if len(*calls) != 0 {
		t.Fatal(*calls)
	}
}
func TestGracefulDownNeverForces(t *testing.T) {
	a, _, calls := testApp(t)
	c := config.Defaults()
	_ = a.save(Session{Mode: "headless", Profile: c.Profiles["headless"], Endpoint: c.Endpoints["local"]})
	if exit := a.Main([]string{"down", "--timeout=1ns"}); exit != 5 {
		t.Fatal(exit)
	}
	for _, call := range *calls {
		j := strings.Join(call, " ")
		if strings.Contains(j, "--force") || strings.Contains(j, "rm -f") {
			t.Fatal(call)
		}
	}
	s, _ := a.session()
	if s.Stage != "QUIESCING" {
		t.Fatal(s)
	}
}
func TestStoppedProfilePreservesProviderFlags(t *testing.T) {
	a, _, _ := testApp(t)
	path := filepath.Join(a.vmPaths(config.Defaults()).VMDir, "vm.toml")
	original := []byte("name='mac'\ncpus=16\nmemory_mib=8192\nextra_args=['-netdev','passt','-display','sdl']\n[extra_env]\nM2V_LIVE='keep'\n[display]\nresolution='1920x1080'\n")
	_ = config.Atomic(path, original)
	c := config.Defaults()
	if e := a.vmEngine(c).ApplyProfile(c.Profiles["headless"], c); e != nil {
		t.Fatal(e)
	}
	b, _ := os.ReadFile(path)
	var v map[string]any
	if e := toml.Unmarshal(b, &v); e != nil {
		t.Fatal(e)
	}
	if v["cpus"] != int64(4) || v["memory_mib"] != int64(5120) || v["extra_env"].(map[string]any)["REIMS_VGPU_WINDOW"] != "0" || v["extra_env"].(map[string]any)["M2V_LIVE"] != "keep" {
		t.Fatal(v)
	}
	extra := v["extra_args"].([]any)
	if len(extra) != 4 || extra[1] != "passt" || extra[3] != "sdl" {
		t.Fatal(extra)
	}
	backup, _ := os.ReadFile(path + ".blackburn-backup")
	if string(backup) != string(original) {
		t.Fatal("backup changed")
	}
}
func TestBlackburnEnvLiteralAndPrecedence(t *testing.T) {
	p := filepath.Join(t.TempDir(), "env")
	_ = os.WriteFile(p, []byte("BLACKBURN_DATA_DIR='/custom/data'\nBLACKBURN_VM=from-file\n"), 0600)
	env, e := LoadEnv([]string{"BLACKBURN_ENV=" + p, "BLACKBURN_VM=from-process"})
	if e != nil {
		t.Fatal(e)
	}
	joined := strings.Join(env, "\n")
	if !strings.Contains(joined, "BLACKBURN_DATA_DIR=/custom/data") || !strings.Contains(joined, "BLACKBURN_VM=from-process") {
		t.Fatal(env)
	}
	_ = os.WriteFile(p, []byte("BLACKBURN_DATA_DIR=$(touch no)"), 0600)
	if _, e = LoadEnv([]string{"BLACKBURN_ENV=" + p}); e == nil {
		t.Fatal("accepted shell interpolation")
	}
	home := t.TempDir()
	defaultPath := filepath.Join(home, ".config", "blackburn", "env")
	if err := os.MkdirAll(filepath.Dir(defaultPath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(defaultPath, []byte("BLACKBURN_RUNTIME=container\n"), 0600); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadEnv([]string{"HOME=" + home})
	if err != nil || !strings.Contains(strings.Join(loaded, "\n"), "BLACKBURN_RUNTIME=container") {
		t.Fatalf("default env file not loaded: %v %v", loaded, err)
	}
}

func TestSessionNormalizesLegacyProvider(t *testing.T) {
	a, _, _ := testApp(t)
	if err := os.MkdirAll(a.StateDir, 0700); err != nil {
		t.Fatal(err)
	}
	legacy := `{"mode":"headless","endpoint":{"provider":"macbox","ssh_alias":"blackburn"},"stage":"GUEST_READY"}`
	if err := os.WriteFile(filepath.Join(a.StateDir, "session.json"), []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := a.session()
	if err != nil || s.Endpoint.Provider != "blackburn" || !s.Endpoint.IsLocalVM() {
		t.Fatalf("legacy session was not normalized: %+v %v", s, err)
	}
}

func writeMachO(t *testing.T, path string, cpu, platform uint32) {
	t.Helper()
	b := make([]byte, 56)
	for i, v := range []uint32{0xfeedfacf, cpu, 3, 2, 1, 24, 0, 0, 0x32, 24, platform, 0, 0, 0} {
		binary.LittleEndian.PutUint32(b[i*4:], v)
	}
	if e := os.WriteFile(path, b, 0755); e != nil {
		t.Fatal(e)
	}
}
func TestAppArchitectureAndPlatform(t *testing.T) {
	app := filepath.Join(t.TempDir(), "Demo.app")
	_ = os.Mkdir(app, 0700)
	for _, tt := range []struct {
		name          string
		cpu, platform uint32
		arch          string
		valid         bool
	}{{"intel simulator", 0x1000007, 7, "x86_64", true}, {"wrong cpu", 0x100000c, 7, "x86_64", false}, {"device slice", 0x100000c, 2, "arm64", false}, {"arm simulator", 0x100000c, 7, "arm64", true}} {
		t.Run(tt.name, func(t *testing.T) {
			writeMachO(t, filepath.Join(app, "Demo"), tt.cpu, tt.platform)
			e := ValidateApp(app, tt.arch)
			if (e == nil) != tt.valid {
				t.Fatal(e)
			}
		})
	}
}
func TestPrewarmCacheInvalidatesOnReboot(t *testing.T) {
	a, _, _ := testApp(t)
	boot := "boot1"
	scripts := 0
	a.Run = func(_ context.Context, args, env []string) (string, error) {
		if args[0] == "ssh" && strings.Contains(args[len(args)-1], "sysctl -n kern.boottime") {
			return boot + "\n/Library/GPUBundles/reims-graphics.bundle: gpu-hash", nil
		}
		if args[0] == "ssh" && strings.Contains(args[len(args)-1], "'prewarm'") {
			scripts++
		}
		return "ready", nil
	}
	ep := config.Defaults().Endpoints["local"]
	for i := 0; i < 2; i++ {
		if e := a.prewarm(ep); e != nil {
			t.Fatal(e)
		}
	}
	if scripts != 1 {
		t.Fatal(scripts)
	}
	boot = "boot2"
	if e := a.prewarm(ep); e != nil {
		t.Fatal(e)
	}
	if scripts != 2 {
		t.Fatal(scripts)
	}
}
func TestRepeatedUpRetriesFailedPrewarm(t *testing.T) {
	a, _, calls := testApp(t)
	c := config.Defaults()
	_ = a.save(Session{Mode: "headless", Profile: c.Profiles["headless"], Endpoint: c.Endpoints["local"], Stage: "GUEST_READY"})
	if exit := a.Main([]string{"up"}); exit != 0 {
		t.Fatal(exit)
	}
	found := false
	for _, call := range *calls {
		found = found || (call[0] == "ssh" && strings.Contains(call[len(call)-1], "'prewarm'"))
	}
	if !found {
		t.Fatal("readiness bypassed")
	}
	s, _ := a.session()
	if s.Stage != "PREWARMED" {
		t.Fatal(s)
	}
}
func TestHybridCannotOrphanActiveLocalSession(t *testing.T) {
	a, _, calls := testApp(t)
	c := config.Defaults()
	_ = a.save(Session{Mode: "headless", Profile: c.Profiles["headless"], Endpoint: c.Endpoints["local"], Stage: "SIM_READY"})
	if exit := a.Main([]string{"up", "--mode=hybrid"}); exit != 4 {
		t.Fatal(exit)
	}
	if len(*calls) != 0 {
		t.Fatal(*calls)
	}
}
func TestColdHeadlessLaunchAppliesSettingsAndReadiness(t *testing.T) {
	a, _, _ := testApp(t)
	a.AvailableMiB = func() int64 { return 32768 }
	path := filepath.Join(a.vmPaths(config.Defaults()).VMDir, "vm.toml")
	_ = config.Atomic(path, []byte("name='mac'\ncpus=8\nmemory_mib=8192\n"))
	base := a.Run
	launches := 0
	running := false
	a.Run = func(ctx context.Context, args, env []string) (string, error) {
		joined := strings.Join(args, " ")
		switch {
		case strings.Contains(joined, "reims-ctl list"):
			if running {
				return "mac running", nil
			}
			return "mac stopped", nil
		case strings.Contains(joined, "reims-ctl start mac"):
			launches++
			if !strings.Contains(joined, "--headless") {
				t.Fatal(args)
			}
			running = true
		}
		return base(ctx, args, env)
	}
	if exit := a.Main([]string{"up"}); exit != 0 {
		t.Fatal(exit, a.Err)
	}
	if launches != 1 {
		t.Fatal(launches)
	}
	s, _ := a.session()
	if s.Stage != "PREWARMED" || s.Mode != "headless" {
		t.Fatal(s)
	}
	if _, e := os.Stat(a.ConfigPath); !os.IsNotExist(e) {
		t.Fatal("up rewrote default")
	}
}
func TestMemoryAdmissionBeforeMutation(t *testing.T) {
	a, _, calls := testApp(t)
	a.AvailableMiB = func() int64 { return 100 }
	a.Run = func(_ context.Context, args, env []string) (string, error) {
		*calls = append(*calls, args)
		return "mac stopped", nil
	}
	if exit := a.Main([]string{"up"}); exit != 4 {
		t.Fatal(exit)
	}
	if len(*calls) != 1 {
		t.Fatal(*calls)
	}
	if _, e := os.Stat(filepath.Join(a.StateDir, "session.json")); !os.IsNotExist(e) {
		t.Fatal("session mutated")
	}
}
func TestLocalStudioMemoryAdmission16GB(t *testing.T) {
	setup := func(t *testing.T, avail int64) (*App, string) {
		a, _, _ := testApp(t)
		socket := filepath.Join(a.Root, "wayland-0")
		if err := syscall.Mknod(socket, syscall.S_IFSOCK|0600, 0); err != nil {
			t.Fatal(err)
		}
		a.Env = append(a.Env, "WAYLAND_DISPLAY="+socket)
		a.ProbeHardware = func() (hardware.Report, error) {
			return hardware.Report{CPUs: []hardware.CPU{{ID: 0}, {ID: 1}}}, nil
		}
		a.AvailableMiB = func() int64 { return avail }
		c := config.Defaults()
		s := c.Profiles["studio"]
		s.Memory = 6144
		c.Profiles["studio"] = s
		raw, err := toml.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		if err := config.Atomic(a.ConfigPath, raw); err != nil {
			t.Fatal(err)
		}
		_ = config.Atomic(filepath.Join(a.vmPaths(config.Defaults()).VMDir, "vm.toml"), []byte("cpus=4\nmemory_mib=5120\n"))
		origRun := a.Run
		running := false
		a.Run = func(ctx context.Context, args, env []string) (string, error) {
			joined := strings.Join(args, " ")
			if strings.Contains(joined, "reims-ctl list") {
				if running {
					return "mac running", nil
				}
				return "mac stopped", nil
			}
			if strings.Contains(joined, "reims-ctl start mac") {
				running = true
			}
			return origRun(ctx, args, env)
		}
		return a, filepath.Join(a.StateDir, "session.json")
	}

	aFail, sessFail := setup(t, 7000)
	if exit := aFail.Main([]string{"up", "--mode=local"}); exit != 4 {
		t.Fatalf("expected memory rejection exit 4 at 7000 MiB, got %d (%s)", exit, aFail.Err)
	}
	if _, e := os.Stat(sessFail); !os.IsNotExist(e) {
		t.Fatal("session mutated on low-memory rejection")
	}

	aOK, _ := setup(t, 10958)
	if exit := aOK.Main([]string{"up", "--mode=local"}); exit != 0 {
		t.Fatalf("expected 6 GiB local VM to admit at 10958 MiB available, got exit %d (%s)", exit, aOK.Err)
	}
}
func TestHybridDownKeepsMacRunning(t *testing.T) {
	a, _, calls := testApp(t)
	c := config.Defaults()
	_ = a.save(Session{Mode: "hybrid", Profile: c.Profiles["hybrid"], Endpoint: c.Endpoints["lan_mac"], Stage: "GUEST_READY"})
	if exit := a.Main([]string{"down"}); exit != 0 {
		t.Fatal(exit)
	}
	if len(*calls) != 0 {
		t.Fatal(*calls)
	}
}
func TestGracefulShutdownStopsNativeVM(t *testing.T) {
	a, _, calls := testApp(t)
	c := config.Defaults()
	_ = a.save(Session{Mode: "studio", Profile: c.Profiles["studio"], Endpoint: c.Endpoints["local"], Stage: "SIM_READY"})
	running := true
	a.Run = func(_ context.Context, args, env []string) (string, error) {
		*calls = append(*calls, args)
		joined := strings.Join(args, " ")
		switch {
		case strings.Contains(joined, "reims-ctl list"):
			if running {
				return "mac running", nil
			}
			return "mac stopped", nil
		case strings.Contains(joined, "shutdown -h now"):
			running = false
			return "", nil
		}
		return "", nil
	}
	if exit := a.Main([]string{"down"}); exit != 0 {
		t.Fatal(exit, a.Err)
	}
	s, _ := a.session()
	if s.Stage != "STOPPED" {
		t.Fatal(s)
	}
	for _, call := range *calls {
		if strings.Contains(strings.Join(call, " "), "reims-ctl stop mac") {
			t.Fatal("graceful guest shutdown unnecessarily stopped the VM", call)
		}
	}
}
func TestGracefulShutdownToleratesSSHDisconnect(t *testing.T) {
	a, _, _ := testApp(t)
	c := config.Defaults()
	_ = a.save(Session{Mode: "local", Profile: c.Profiles["local"], Endpoint: c.Endpoints["local"], Stage: "SIM_READY"})
	running := true
	a.Run = func(_ context.Context, args, env []string) (string, error) {
		joined := strings.Join(args, " ")
		switch {
		case strings.Contains(joined, "reims-ctl list"):
			if running {
				return "mac running", nil
			}
			return "mac stopped", nil
		case strings.Contains(joined, "shutdown -h now"):
			running = false
			return "Shutdown NOW!\n\nSystem shutdown time has arrived\nConnection to 127.0.0.1 closed by remote host.", errors.New("exit status 255")
		}
		return "", nil
	}
	if exit := a.Main([]string{"down"}); exit != 0 {
		t.Fatalf("expected clean shutdown on SSH exit 255 disconnect, got exit=%d stderr=%s", exit, a.Err)
	}
	s, _ := a.session()
	if s.Stage != "STOPPED" {
		t.Fatalf("expected STOPPED stage, got %+v", s)
	}
}
func TestGracefulShutdownFailsOnRealSSHError(t *testing.T) {
	a, _, _ := testApp(t)
	c := config.Defaults()
	_ = a.save(Session{Mode: "local", Profile: c.Profiles["local"], Endpoint: c.Endpoints["local"], Stage: "SIM_READY"})
	stopped := false
	a.Run = func(_ context.Context, args, env []string) (string, error) {
		joined := strings.Join(args, " ")
		switch {
		case strings.Contains(joined, "reims-ctl list"):
			if stopped {
				return "mac stopped", nil
			}
			return "mac running", nil
		case strings.Contains(joined, "shutdown -h now"):
			return "ssh: connect to host 127.0.0.1 port 50922: Connection refused", errors.New("exit status 255")
		case strings.Contains(joined, "reims-ctl stop mac"):
			stopped = true
			return "", errors.New("ACPI unavailable")
		}
		return "", nil
	}
	if exit := a.Main([]string{"down"}); exit == 0 {
		t.Fatal("expected non-zero exit when SSH connection is refused")
	}
}

func TestOperationLockMetadataAndStatus(t *testing.T) {
	for _, command := range []string{"up --mode=local --wait=simulator", ""} {
		t.Run(command, func(t *testing.T) {
			a, out, _ := testApp(t)
			if err := a.status("headless", true); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(a.StateDir, "operation.lock")); !os.IsNotExist(err) {
				t.Fatal("idle status created lock", err)
			}
			unlock, err := a.lockOp(command)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { unlock() }()
			info := a.readLockInfo()
			if info == nil || info.PID != os.Getpid() || info.Command != command {
				t.Fatal(info)
			}
			if _, err := time.Parse(time.RFC3339, info.StartedAt); err != nil {
				t.Fatal(err)
			}
			_, err = a.lockOp("down")
			expected := fmt.Sprintf("another Blackburn operation is in progress (pid %d", os.Getpid())
			if command != "" {
				expected += ": " + command
			}
			expected += ")"
			var busy *Failure
			if !errors.As(err, &busy) || busy.Code != "RESOURCE_BUSY" || busy.Message != expected {
				t.Fatal(err)
			}
			out.Reset()
			if err := a.status("headless", true); err != nil {
				t.Fatal(err)
			}
			var status struct {
				ActiveOperation *lockInfo `json:"active_operation"`
			}
			if err := json.Unmarshal(out.Bytes(), &status); err != nil {
				t.Fatal(err)
			}
			if status.ActiveOperation == nil || *status.ActiveOperation != *info {
				t.Fatal(out.String())
			}
			unlock()
			unlock = func() {}
			out.Reset()
			if err := a.status("headless", true); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(out.String(), "active_operation") {
				t.Fatal("stale metadata exposed", out.String())
			}
			release, err := a.lock()
			if err != nil {
				t.Fatal("status interfered with locking", err)
			}
			release()
		})
	}
}

func TestUpSSHWaitStopsWithVMOrContext(t *testing.T) {
	for _, canceled := range []bool{false, true} {
		t.Run(fmt.Sprint(canceled), func(t *testing.T) {
			a, _, _ := testApp(t)
			a.Timeout = 200 * time.Millisecond
			a.AvailableMiB = func() int64 { return 20000 }
			a.ProbeHardware = func() (hardware.Report, error) { return hardware.Report{}, nil }
			if err := config.Atomic(filepath.Join(a.vmPaths(config.Defaults()).VMDir, "vm.toml"), []byte("cpus=4\nmemory_mib=5120\n")); err != nil {
				t.Fatal(err)
			}
			sshCalls := 0
			started := false
			running := false
			a.Run = func(ctx context.Context, args, env []string) (string, error) {
				joined := strings.Join(args, " ")
				switch {
				case strings.Contains(joined, "reims-ctl list"):
					if running {
						return "mac running", nil
					}
					return "mac stopped", nil
				case strings.Contains(joined, "reims-ctl start mac"):
					started = true
					running = true
					if _, ok := ctx.Deadline(); !ok {
						t.Fatal("startup context lacks deadline")
					}
				case args[0] == "ssh":
					sshCalls++
					if !canceled {
						running = false
					}
					if !started {
						t.Fatal("SSH before startup")
					}
					if canceled {
						<-ctx.Done()
						running = false
						return "", ctx.Err()
					}
					running = false
					return "connection refused", errors.New("ssh failed")
				}
				return "", nil
			}
			start := time.Now()
			if exit := a.Main([]string{"up", "--mode=headless"}); exit != 5 {
				t.Fatal(exit, a.Err)
			}
			if time.Since(start) > time.Second || sshCalls != 1 || !started {
				t.Fatal("startup did not fail fast", sshCalls, started)
			}
			s, err := a.session()
			if err != nil || s.Stage != "STOPPED" || s.Device != "" {
				t.Fatal(s, err)
			}
			message := "macOS VM stopped before SSH became ready"
			if canceled {
				message = "startup canceled before guest became ready"
			}
			if !strings.Contains(a.Err.(*bytes.Buffer).String(), message) {
				t.Fatal(a.Err)
			}
		})
	}
}

func TestDownFallsBackToGracefulACPI(t *testing.T) {
	for _, sshError := range []string{"kex_exchange_identification", "Connection reset by peer", "connection refused", "connection closed", "operation timed out", "connection timed out", "boot not ready"} {
		t.Run(sshError, func(t *testing.T) {
			a, _, calls := testApp(t)
			c := config.Defaults()
			if err := a.save(Session{Mode: "headless", Endpoint: c.Endpoints["local"], Stage: "STARTING", Device: "SIM-1"}); err != nil {
				t.Fatal(err)
			}
			stopped := false
			a.Run = func(_ context.Context, args, env []string) (string, error) {
				*calls = append(*calls, args)
				joined := strings.Join(args, " ")
				if strings.Contains(joined, "--force") || strings.Contains(joined, "rm -f") {
					t.Fatal("unsafe shutdown", args)
				}
				switch {
				case strings.Contains(joined, "reims-ctl list"):
					if stopped {
						return "mac stopped", nil
					}
					return "mac running", nil
				case args[0] == "ssh":
					return sshError, errors.New("exit status 255")
				case strings.Contains(joined, "reims-ctl stop mac"):
					stopped = true
				}
				return "", nil
			}
			if exit := a.Main([]string{"down"}); exit != 0 {
				t.Fatal(exit, a.Err)
			}
			s, err := a.session()
			if !stopped || err != nil || s.Stage != "STOPPED" || s.Device != "" {
				t.Fatal(s, err)
			}
		})
	}
}

func TestDownPreemptsOnlyVerifiedStartup(t *testing.T) {
	for _, tt := range []struct {
		command  string
		verified bool
		pid      int
		preempt  bool
	}{
		{"up --mode=local", true, 123456, true}, {"sim up", true, 123456, true},
		{"deploy upload", true, 123456, false}, {"up", false, 123456, false}, {"up", true, os.Getpid(), false},
	} {
		t.Run(fmt.Sprintf("%s/%t/%d", tt.command, tt.verified, tt.pid), func(t *testing.T) {
			a, _, _ := testApp(t)
			release, err := a.lockOp(tt.command)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { release() }()
			raw, _ := json.Marshal(lockInfo{PID: tt.pid, Command: tt.command})
			if err := os.WriteFile(filepath.Join(a.StateDir, "operation.lock"), raw, 0600); err != nil {
				t.Fatal(err)
			}
			a.IsBlackburnPID = func(pid int) bool {
				if pid != tt.pid {
					t.Fatal(pid)
				}
				return tt.verified
			}
			signaled := false
			a.SignalProcess = func(pid int, sig syscall.Signal) error {
				if pid != tt.pid || sig != syscall.SIGTERM {
					t.Fatal(pid, sig)
				}
				signaled = true
				release()
				release = func() {}
				return nil
			}
			c := config.Defaults()
			if err := a.save(Session{Mode: "headless", Endpoint: c.Endpoints["local"], Stage: "STARTING", Device: "SIM-1"}); err != nil {
				t.Fatal(err)
			}
			stopped := false
			a.Run = func(_ context.Context, args, env []string) (string, error) {
				joined := strings.Join(args, " ")
				switch {
				case strings.Contains(joined, "reims-ctl list"):
					if stopped {
						return "mac stopped", nil
					}
					return "mac running", nil
				case args[0] == "ssh":
					stopped = true
				}
				return "", nil
			}
			exit := a.Main([]string{"down"})
			if signaled != tt.preempt {
				t.Fatal("unexpected signal", signaled)
			}
			if !tt.preempt {
				if exit != 4 {
					t.Fatal(exit)
				}
				return
			}
			if exit != 0 || !stopped {
				t.Fatal(exit, a.Err)
			}
			s, err := a.session()
			if err != nil || s.Stage != "STOPPED" || s.Device != "" {
				t.Fatal(s, err)
			}
			if !strings.Contains(a.Err.(*bytes.Buffer).String(), "Canceling in-progress "+tt.command) {
				t.Fatal(a.Err)
			}
		})
	}
}

func TestProjectDevicesCanonicalIsolation(t *testing.T) {
	root := t.TempDir()
	repoA := filepath.Join(root, "a")
	repoB := filepath.Join(root, "b")
	for _, dir := range []string{repoA, repoB} {
		if err := os.MkdirAll(filepath.Join(dir, "src"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: elsewhere"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(repoA, alias); err != nil {
		t.Fatal(err)
	}
	s := Session{Device: "LEGACY-1"}
	if s.DeviceFor(repoB) != "LEGACY-1" {
		t.Fatal("legacy fallback")
	}
	s.SetDeviceFor(filepath.Join(alias, "src"), "SIM-A")
	if s.DeviceFor(repoA) != "SIM-A" || s.DeviceFor(repoB) != "" {
		t.Fatal(s)
	}
	s.SetDeviceFor(repoB, "SIM-B")
	if s.DeviceFor(repoA) != "SIM-A" || s.DeviceFor(repoB) != "SIM-B" {
		t.Fatal(s)
	}
	s.ClearDeviceFor(repoA)
	if s.Device != "SIM-B" || s.DeviceFor(repoA) != "" {
		t.Fatal(s)
	}
	s.ClearDeviceFor(repoB)
	if s.Device != "" || len(s.ProjectDevices) != 0 {
		t.Fatal(s)
	}
	s.SetDeviceFor(repoA, "SIM-A")
	s.ClearAllDevices()
	if s.Device != "" || s.ProjectDevices != nil {
		t.Fatal(s)
	}
	a, _, _ := testApp(t)
	c := config.Defaults()
	s = Session{Mode: "headless", Profile: c.Profiles["headless"], Endpoint: c.Endpoints["local"], Stage: "SIM_READY"}
	s.SetDeviceFor(repoA, "SIM-A")
	s.SetDeviceFor(repoB, "SIM-B")
	if err := a.simFor(context.Background(), &s, []string{"down"}, repoA); err != nil {
		t.Fatal(err)
	}
	if s.Stage != "SIM_READY" || s.DeviceFor(repoB) != "SIM-B" || s.DeviceFor(repoA) != "" {
		t.Fatal(s)
	}
}
func TestDownClearsLocalSimulatorState(t *testing.T) {
	for _, running := range []bool{false, true} {
		t.Run(fmt.Sprint(running), func(t *testing.T) {
			a, _, _ := testApp(t)
			c := config.Defaults()
			s := Session{Mode: "headless", Profile: c.Profiles["headless"], Endpoint: c.Endpoints["local"], Stage: "SIM_READY"}
			s.SetDeviceFor("", "SIM-1")
			s.SetDeviceFor(t.TempDir(), "SIM-2")
			if err := a.save(s); err != nil {
				t.Fatal(err)
			}
			manager := a.simManager(s, a.Root, false)
			if _, err := manager.Up(context.Background()); err != nil {
				t.Fatal(err)
			}
			release := func() {}
			if running {
				release = a.registerSimHolder(&s, "SIM-1")
				defer release()
			}
			state := manager.StateDir
			live := running
			original := a.Run
			a.Run = func(ctx context.Context, args, env []string) (string, error) {
				joined := strings.Join(args, " ")
				if strings.Contains(joined, "reims-ctl list") {
					if live {
						return "mac running\n", nil
					}
					return "mac stopped\n", nil
				}
				if strings.Contains(joined, "shutdown -h now") {
					live = false
					return "", nil
				}
				return original(ctx, args, env)
			}
			if err := a.down(s, time.Second); err != nil {
				t.Fatal(err)
			}
			saved, err := a.session()
			if err != nil || saved.Stage != "STOPPED" || saved.Device != "" || len(saved.ProjectDevices) != 0 {
				t.Fatal(saved, err)
			}
			if a.hasLocalSimClaims(&s) {
				t.Fatal("claims retained")
			}
			for _, pattern := range []string{"claims/*", "holders/*"} {
				files, _ := filepath.Glob(filepath.Join(state, pattern))
				if len(files) > 0 {
					t.Fatal(files)
				}
			}
		})
	}
}
func TestPausedVMRefusesLifecycleAndReportsState(t *testing.T) {
	for _, op := range []string{"up", "down", "status"} {
		t.Run(op, func(t *testing.T) {
			a, out, calls := testApp(t)
			c := config.Defaults()
			s := Session{Mode: "headless", Profile: c.Profiles["headless"], Endpoint: c.Endpoints["local"], Stage: "SIM_READY", Device: "SIM-1"}
			if err := a.save(s); err != nil {
				t.Fatal(err)
			}
			original := a.Run
			a.Run = func(ctx context.Context, args, env []string) (string, error) {
				if strings.Contains(strings.Join(args, " "), "reims-ctl list") {
					*calls = append(*calls, args)
					return "mac paused\n", nil
				}
				return original(ctx, args, env)
			}
			args := []string{op}
			if op == "status" {
				args = append(args, "--json")
			}
			exit := a.Main(args)
			if op == "status" {
				var v map[string]any
				if err := json.Unmarshal(out.Bytes(), &v); err != nil || v["vm_state"] != "paused" || exit != 0 {
					t.Fatal(v, err, exit)
				}
			} else if exit != 4 {
				t.Fatal(exit, a.Err)
			}
			for _, call := range *calls {
				j := strings.Join(call, " ")
				if !strings.Contains(j, "reims-ctl list") {
					t.Fatal("paused VM mutated", call)
				}
			}
			saved, _ := a.session()
			if saved.Stage != s.Stage || saved.Device != s.Device {
				t.Fatal(saved)
			}
		})
	}
}
func TestExtractValidUDIDIgnoresTransportNoise(t *testing.T) {
	for _, tc := range []struct{ out, want string }{
		{"Warning: Permanently added 'blackburn'\nup: slim-1 (slim) 01234567-89AB-CDEF-0123-456789ABCDEF\nT3 Code: call device_open\n", "01234567-89AB-CDEF-0123-456789ABCDEF"},
		{"Warning: host key changed\nSIM-1\nPseudo-terminal will not be allocated\nblackburn-sim: notice\n", "SIM-1"},
		{"Warning: anything\nblackburn-sim: failure\nT3 Code: hint\nPseudo-terminal warning\n", ""},
		{"bad device\n\x00SIM-1\n", ""},
		{"up: slim-1 (slim) invalid!\n", ""},
	} {
		if got := extractValidUDID(tc.out); got != tc.want {
			t.Errorf("%q: got %q, want %q", tc.out, got, tc.want)
		}
	}
}
func TestSimulatorUpRollsBackNewLease(t *testing.T) {
	for _, existing := range []bool{false, true} {
		t.Run(fmt.Sprint(existing), func(t *testing.T) {
			a, _, calls := testApp(t)
			c := config.Defaults()
			s := Session{Mode: "studio", Profile: c.Profiles["studio"], Endpoint: c.Endpoints["local"], Stage: "PREWARMED"}
			if existing {
				s.SetDeviceFor("", "SIM-1")
			}
			before := s
			original := a.Run
			a.Run = func(ctx context.Context, args, env []string) (string, error) {
				joined := strings.Join(args, " ")
				if strings.Contains(joined, "open -a Simulator") {
					*calls = append(*calls, args)
					return "", errors.New("cannot open Simulator")
				}
				if strings.Contains(joined, "'xcrun' 'simctl' 'list' 'devices' 'available' '-j'") {
					*calls = append(*calls, args)
					return `{"devices":{"runtime":[{"udid":"SIM-1","name":"iPhone pool (blackburn slim 1)","state":"Booted","isAvailable":true}]}}`, nil
				}
				return original(ctx, args, env)
			}
			if err := a.sim(&s, []string{"up"}); err == nil {
				t.Fatal("expected frontend failure")
			}
			down := false
			for _, call := range *calls {
				j := strings.Join(call, " ")
				if strings.Contains(j, "'xcrun' 'simctl' 'shutdown' 'SIM-1'") {
					down = true
				}
			}
			if down == existing {
				t.Fatal("incorrect rollback", existing, *calls)
			}
			if !existing && (s.Device != before.Device || s.Stage != before.Stage || len(s.ProjectDevices) != 0) {
				t.Fatal("rollback mutated session", s)
			}
		})
	}
}
func TestSimulatorPoolStateAndHolder(t *testing.T) {
	a, _, _ := testApp(t)
	s := Session{Endpoint: config.Endpoint{SSH: "user@remote:22"}}
	want := a.env("BLACKBURN_SIM_STATE_DIR", "")
	manager := a.simManager(s, "", false)
	if manager.StateDir != want {
		t.Fatal(manager.StateDir, want)
	}
	release := a.registerSimHolder(&s, "sim-1")
	path := filepath.Join(manager.StateDir, "holders", fmt.Sprintf("SIM-1.%d", os.Getpid()))
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	release()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	override := t.TempDir()
	a.Env = append([]string{"BLACKBURN_SIM_STATE_DIR=" + override}, a.Env...)
	if a.simManager(s, "", false).StateDir != override {
		t.Fatal("explicit override ignored")
	}
}

func TestSimUpSaveFailureRollsBack(t *testing.T) {
	a, _, calls := testApp(t)
	c := config.Defaults()
	s := Session{Mode: "headless", Profile: c.Profiles["headless"], Endpoint: c.Endpoints["local"]}
	original := a.Run
	a.Run = func(ctx context.Context, args, env []string) (string, error) {
		if strings.Contains(strings.Join(args, " "), "'xcrun' 'simctl' 'list' 'devices' 'available' '-j'") {
			*calls = append(*calls, args)
			// An existing directory makes the atomic session rename fail.
			if err := os.MkdirAll(filepath.Join(a.StateDir, "session.json"), 0700); err != nil {
				t.Fatal(err)
			}
			return `{"devices":{"runtime":[{"udid":"SIM-1","name":"iPhone pool (blackburn slim 1)","state":"Booted","isAvailable":true}]}}`, nil
		}
		return original(ctx, args, env)
	}
	if err := a.sim(&s, []string{"up"}); err == nil {
		t.Fatal("save should fail")
	}
	last := (*calls)[len(*calls)-1]
	if !strings.Contains(strings.Join(last, " "), "'xcrun' 'simctl' 'shutdown' 'SIM-1'") {
		t.Fatal("no rollback", *calls)
	}
	if s.Device != "" || len(s.ProjectDevices) != 0 {
		t.Fatal(s)
	}
}
func TestDownPropagatesSingleDeadline(t *testing.T) {
	a, _, _ := testApp(t)
	c := config.Defaults()
	s := Session{Mode: "headless", Profile: c.Profiles["headless"], Endpoint: c.Endpoints["local"]}
	original := a.Run
	var deadline time.Time
	stopped := false
	a.Run = func(ctx context.Context, args, env []string) (string, error) {
		joined := strings.Join(args, " ")
		if strings.Contains(joined, "reims-ctl list") || strings.Contains(joined, "shutdown -h now") {
			got, ok := ctx.Deadline()
			if !ok {
				t.Fatal("deadline missing", args)
			}
			if deadline.IsZero() {
				deadline = got
			} else if !deadline.Equal(got) {
				t.Fatal("deadline restarted", got, deadline)
			}
			if strings.Contains(joined, "shutdown -h now") {
				stopped = true
				return "", nil
			}
			if stopped {
				return "mac stopped\n", nil
			}
			return "mac running\n", nil
		}
		return original(ctx, args, env)
	}
	if err := a.down(s, time.Second); err != nil {
		t.Fatal(err)
	}
}
func TestPipelineUDIDIsolatedByProject(t *testing.T) {
	a, _, _ := testApp(t)
	c := config.Defaults()
	ep := c.Endpoints["local"]
	repoA, repoB := t.TempDir(), t.TempDir()
	for _, dir := range []string{repoA, repoB} {
		if err := os.Mkdir(filepath.Join(dir, ".git"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	s := Session{Mode: "headless", Profile: c.Profiles["headless"], Endpoint: ep, Stage: "SIM_READY"}
	s.SetDeviceFor(repoA, "SIM-A")
	if err := a.save(s); err != nil {
		t.Fatal(err)
	}
	if got, err := a.pipelineUDIDFor(ep, "", repoA); err != nil || got != "SIM-A" {
		t.Fatal(got, err)
	}
	if got, err := a.pipelineUDIDFor(ep, "", repoB); err == nil || got != "" {
		t.Fatal("other project lease reused", got, err)
	}
	if got, err := a.pipelineUDIDFor(ep, "EXPLICIT-1", repoB); err != nil || got != "EXPLICIT-1" {
		t.Fatal(got, err)
	}
}

func TestExecuteCancellationSignalsChildren(t *testing.T) {
	dir := t.TempDir()
	ready, stopped := filepath.Join(dir, "ready"), filepath.Join(dir, "stopped")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	// The child handles TERM itself: killing just its parent would leave it running.
	go func() {
		_, err := Execute(ctx, []string{"bash", "-c", `bash -c 'trap '\''echo stopped > "$2"; exit 0'\'' TERM; echo ready > "$1"; while :; do sleep 0.1; done' child "$1" "$2" & wait`, "parent", ready, stopped}, os.Environ())
		done <- err
	}()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			<-done
			t.Fatal("child not ready")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancellation succeeded unexpectedly")
		}
	case <-time.After(4 * time.Second):
		t.Fatal("process tree did not stop")
	}
	if _, err := os.Stat(stopped); err != nil {
		t.Fatal("child did not receive SIGTERM", err)
	}
}

func TestExecuteBytesSeparatesStderrFromStdout(t *testing.T) {
	a := New(t.TempDir())
	if a.RunBytes == nil {
		t.Fatal("New did not initialize RunBytes")
	}
	got, err := ExecuteBytes(context.Background(), []string{"sh", "-c", `printf '\211PNG\r\n\032\n'; printf 'stderr note\n' >&2`}, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	if !bytes.Equal(got, want) {
		t.Fatalf("ExecuteBytes=%v want %v", got, want)
	}
}
