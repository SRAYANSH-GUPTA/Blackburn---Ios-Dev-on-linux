// Package cli implements Blackburn's synchronous control plane.
package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"blackburn/internal/asc"
	"blackburn/internal/config"
	"blackburn/internal/guest"
	"blackburn/internal/hardware"
	"blackburn/internal/simpool"
	"blackburn/internal/vm"
	"github.com/pelletier/go-toml/v2"
)

type Failure struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Exit    int    `json:"-"`
}

func (f *Failure) Error() string            { return f.Message }
func fail(code, msg string, exit int) error { return &Failure{code, msg, exit} }

type Runner func(context.Context, []string, []string) (string, error)

func prepareCmd(ctx context.Context, args, env []string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
	}
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

func Execute(ctx context.Context, args, env []string) (string, error) {
	b, e := prepareCmd(ctx, args, env).CombinedOutput()
	if e != nil {
		return string(b), fmt.Errorf("%s: %w: %s", args[0], e, strings.TrimSpace(string(b)))
	}
	return string(b), nil
}

func ExecuteBytes(ctx context.Context, args, env []string) ([]byte, error) {
	cmd := prepareCmd(ctx, args, env)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	b, e := cmd.Output()
	if e != nil {
		return b, fmt.Errorf("%s: %w: %s", args[0], e, strings.TrimSpace(stderr.String()))
	}
	return b, nil
}

type App struct {
	IsBlackburnPID       func(pid int) bool
	SignalProcess        func(pid int, sig syscall.Signal) error
	NewASC               func(asc.Credentials) *asc.Client
	In                   io.Reader
	ProbeHardware        func() (hardware.Report, error)
	Out, Err             io.Writer
	Run                  Runner
	RunBytes             simpool.ByteRunner
	Root                 string
	Env                  []string
	ConfigPath, StateDir string
	Timeout              time.Duration
	AvailableMiB         func() int64
}
type Session struct {
	ProjectDevices map[string]string `json:"project_devices,omitempty"`
	Viewer         string            `json:"viewer,omitempty"`
	Mode           string            `json:"mode"`
	Profile        config.Profile    `json:"profile"`
	Endpoint       config.Endpoint   `json:"endpoint"`
	Stage          string            `json:"stage"`
	Device         string            `json:"device,omitempty"`
}

func canonicalProjectOwner(dir string) string {
	if dir == "" || dir == "." {
		dir, _ = os.Getwd()
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	for root := dir; ; root = filepath.Dir(root) {
		if _, err := os.Stat(filepath.Join(root, ".git")); err == nil {
			return root
		}
		if filepath.Dir(root) == root {
			break
		}
	}
	return dir
}
func (s *Session) DeviceFor(dir string) string {
	if len(s.ProjectDevices) > 0 {
		return s.ProjectDevices[canonicalProjectOwner(dir)]
	}
	return s.Device
}
func (s *Session) SetDeviceFor(dir, udid string) {
	if s.ProjectDevices == nil {
		s.ProjectDevices = map[string]string{}
	}
	s.ProjectDevices[canonicalProjectOwner(dir)] = udid
	s.Device = udid
}
func (s *Session) ClearDeviceFor(dir string) {
	delete(s.ProjectDevices, canonicalProjectOwner(dir))
	s.Device = ""
	if len(s.ProjectDevices) == 1 {
		for _, udid := range s.ProjectDevices {
			s.Device = udid
		}
	}
	if len(s.ProjectDevices) == 0 {
		s.ProjectDevices = nil
	}
}
func (s *Session) ClearAllDevices() { s.Device = ""; s.ProjectDevices = nil }

type Check struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

func New(root string) *App {
	a := &App{In: os.Stdin, Out: os.Stdout, Err: os.Stderr, Run: Execute, RunBytes: ExecuteBytes, Root: root, Env: os.Environ(), ConfigPath: config.Path(), StateDir: filepath.Join(config.Base("XDG_STATE_HOME", ".local/state"), "blackburn"), Timeout: 180 * time.Second}
	a.StateDir = a.env("BLACKBURN_STATE_DIR", a.StateDir)
	return a
}
func (a *App) available() int64 {
	if a.AvailableMiB != nil {
		return a.AvailableMiB()
	}
	return memAvailable()
}
func (a *App) env(key, def string) string {
	for _, s := range a.Env {
		k, v, _ := strings.Cut(s, "=")
		if k == key {
			return v
		}
	}
	return def
}
func (a *App) call(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), a.Timeout)
	defer cancel()
	return a.Run(ctx, args, a.Env)
}
func (a *App) longTimeout() time.Duration {
	if a.Timeout > 0 && a.Timeout < 10*time.Second {
		return a.Timeout
	}
	if raw := a.env("BLACKBURN_TIMEOUT", ""); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			return d
		}
	}
	if a.Timeout > 20*time.Minute {
		return a.Timeout
	}
	return 20 * time.Minute
}
func (a *App) json(v any) { _ = json.NewEncoder(a.Out).Encode(v) }

type lockInfo struct {
	PID       int    `json:"pid"`
	Command   string `json:"command,omitempty"`
	StartedAt string `json:"started_at,omitempty"`
}

func (a *App) readLockInfo() *lockInfo {
	b, err := os.ReadFile(filepath.Join(a.StateDir, "operation.lock"))
	var info lockInfo
	if err != nil || json.Unmarshal(b, &info) != nil || info.PID <= 0 {
		return nil
	}
	return &info
}

func (a *App) activeOperation() *lockInfo {
	f, err := os.Open(filepath.Join(a.StateDir, "operation.lock"))
	if err != nil {
		return nil
	}
	defer f.Close()
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == nil {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		return nil
	}
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return a.readLockInfo()
	}
	return nil
}

func (a *App) lock() (func(), error) { return a.lockOp("") }

func (a *App) lockOp(op string) (func(), error) {
	if e := os.MkdirAll(a.StateDir, 0700); e != nil {
		return nil, e
	}
	f, e := os.OpenFile(filepath.Join(a.StateDir, "operation.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, e
	}
	if e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		f.Close()
		if !errors.Is(e, syscall.EWOULDBLOCK) {
			return nil, e
		}
		msg := "another Blackburn operation is in progress"
		if holder := a.readLockInfo(); holder != nil {
			msg += fmt.Sprintf(" (pid %d", holder.PID)
			if holder.Command != "" {
				msg += ": " + holder.Command
			}
			msg += ")"
		}
		return nil, fail("RESOURCE_BUSY", msg, 4)
	}
	if e = f.Truncate(0); e == nil {
		_, e = f.Seek(0, 0)
	}
	if e == nil {
		e = json.NewEncoder(f).Encode(lockInfo{PID: os.Getpid(), Command: op, StartedAt: time.Now().UTC().Format(time.RFC3339)})
	}
	if e == nil {
		e = f.Sync()
	}
	if e != nil {
		_ = f.Close()
		return nil, e
	}
	return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN); _ = f.Close() }, nil
}
func isStartupCommand(command string) bool {
	args := strings.Fields(command)
	return len(args) > 0 && (args[0] == "up" || (args[0] == "sim" && len(args) > 1 && args[1] == "up"))
}

func (a *App) isBlackburnPID(pid int) bool {
	if pid <= 0 || pid == os.Getpid() {
		return false
	}
	if a.IsBlackburnPID != nil {
		return a.IsBlackburnPID(pid)
	}
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	return err == nil && strings.Contains(filepath.Base(strings.SplitN(string(b), "\x00", 2)[0]), "blackburn")
}

func (a *App) signalProcess(pid int, sig syscall.Signal) error {
	if a.SignalProcess != nil {
		return a.SignalProcess(pid, sig)
	}
	return syscall.Kill(pid, sig)
}

func (a *App) lockDown() (func(), error) {
	unlock, err := a.lockOp("down")
	var busy *Failure
	if !errors.As(err, &busy) || busy.Code != "RESOURCE_BUSY" {
		return unlock, err
	}
	holder := a.readLockInfo()
	if holder == nil || !isStartupCommand(holder.Command) || !a.isBlackburnPID(holder.PID) {
		return nil, err
	}
	fmt.Fprintf(a.Err, "Canceling in-progress %s (pid %d)...\n", holder.Command, holder.PID)
	if signalErr := a.signalProcess(holder.PID, syscall.SIGTERM); signalErr != nil {
		return nil, signalErr
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
		unlock, err = a.lockOp("down")
		if !errors.As(err, &busy) || busy.Code != "RESOURCE_BUSY" {
			return unlock, err
		}
	}
	return nil, err
}

func (a *App) session() (Session, error) {
	var s Session
	b, e := os.ReadFile(filepath.Join(a.StateDir, "session.json"))
	if os.IsNotExist(e) {
		return s, nil
	}
	if e != nil {
		return s, e
	}
	e = json.Unmarshal(b, &s)
	if s.Endpoint.Provider == "macbox" {
		s.Endpoint.Provider = "blackburn"
	}
	return s, e
}
func (a *App) save(s Session) error {
	b, e := json.Marshal(s)
	if e != nil {
		return e
	}
	return config.Atomic(filepath.Join(a.StateDir, "session.json"), b)
}
func (a *App) ssh(ep config.Endpoint, command string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), a.Timeout)
	defer cancel()
	return a.sshContext(ctx, ep, command)
}
func (a *App) sshContext(ctx context.Context, ep config.Endpoint, command string) (string, error) {
	if ep.SSH == "" || strings.HasPrefix(ep.SSH, "-") || strings.IndexFunc(ep.SSH, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return "", fail("INVALID_ARGUMENT", "invalid SSH endpoint", 2)
	}
	args := append([]string{"ssh", "-T"}, simpool.ControlArgs(ep, a.env("BLACKBURN_SIM_STATE_DIR", ""), a.Env)...)
	args = append(args, "--", ep.SSH, command)
	return a.Run(ctx, args, a.Env)
}
func (a *App) vmPaths(c config.Config) vm.Paths { return vm.ResolvePathsFrom(c, a.Env) }
func (a *App) vmEngine(c config.Config) vm.Engine {
	p := a.vmPaths(c)
	if p.Runtime == "container" {
		return &vm.ContainerEngine{Paths: p, Run: vm.Runner(a.Run)}
	}
	return &vm.HostEngine{Paths: p, Run: vm.Runner(a.Run)}
}
func (a *App) simManager(s Session, projectDir string, keepFrontend bool) *simpool.Manager {
	return &simpool.Manager{Endpoint: s.Endpoint, StateDir: a.env("BLACKBURN_SIM_STATE_DIR", ""), ProjectDir: projectDir, SimProfile: s.Profile.SimProfile, KeepFrontend: keepFrontend, Env: a.Env, Run: simpool.Runner(a.Run), RunBytes: a.RunBytes}
}
func (a *App) guestProvisioner() *guest.Provisioner {
	return &guest.Provisioner{Run: guest.Runner(a.Run), Env: a.Env}
}
func (a *App) vmStateContext(ctx context.Context) (string, error) {
	c, err := config.Load(a.ConfigPath)
	if err != nil {
		return "unknown", err
	}
	state, err := a.vmEngine(c).State(ctx)
	if err != nil {
		if _, statErr := os.Lstat(a.vmPaths(c).VMDir); os.IsNotExist(statErr) {
			return "stopped", nil
		}
	}
	return state.State, err
}
func (a *App) vmState() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), a.Timeout)
	defer cancel()
	return a.vmStateContext(ctx)
}
func (a *App) running() (bool, error) { state, err := a.vmState(); return state == "running", err }

func (a *App) Main(args []string) int {
	a.Env = append([]string{"PATH=" + filepath.Join(a.Root, "bin") + string(os.PathListSeparator) + a.env("PATH", os.Getenv("PATH"))}, withoutPath(a.Env)...)
	wantJSON := false
	for _, arg := range args {
		if arg == "--json" {
			wantJSON = true
		}
	}
	e := a.dispatch(args)
	if e == nil {
		return 0
	}
	var diagnosed *diagnosedFailure
	if errors.As(e, &diagnosed) {
		return 3
	}
	var f *Failure
	if !errors.As(e, &f) {
		f = &Failure{"OPERATION_FAILED", e.Error(), 5}
	}
	if wantJSON {
		a.json(map[string]any{"schema_version": 1, "error": f})
	} else {
		fmt.Fprintf(a.Err, "blackburn: %s: %s\n", f.Code, f.Message)
	}
	return f.Exit
}
func parse(name string, args []string, setup func(*flag.FlagSet)) (*flag.FlagSet, error) {
	f := flag.NewFlagSet(name, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	setup(f)
	if e := f.Parse(args); e != nil {
		return nil, fail("INVALID_ARGUMENT", e.Error(), 2)
	}
	return f, nil
}
func (a *App) dispatch(args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprintln(a.Out, "Usage: blackburn lsp|debug|preview|profile [arguments]\n       blackburn crash <list|symbolicate> [arguments]\n       blackburn kmp <info|build|run> [arguments]\n       blackburn device <list|install|run> [arguments]\n       blackburn ci init [arguments]\n       blackburn toolchain <status|sync|select|repair> [arguments]\n       blackburn vm <build|create|migrate|gpus|next|ssh-bootstrap|qmp> [arguments]\n       blackburn rn <info|prebuild|metro|build|run> [arguments]\n       blackburn project <init|info|generate|set|capability|spm|icon|target|asset|l10n|storekit|compliance> [arguments]\n       blackburn build|test|logs [arguments]\n       blackburn signing <status|init-keychain|import-p12|sync> [arguments]\n       blackburn deploy <auth|archive|validate|upload|release|metadata|screenshots|groups|submit> [arguments]\n       blackburn init [--auto]\n       blackburn appliance export [--output=PATH] [--compress=zstd|none]\n       blackburn appliance import FILE [--force]\n       blackburn ide <config|f5|status> [--framework=auto|flutter|react-native|native] [--dir=DIR] [--mode=PRESET] [--dry-run] [--json]\n       blackburn view list|get|set VIEWER [--allow-restart]|detach\n       blackburn mode [list|get|set PRESET]\n       blackburn up [--mode=PRESET]\n       blackburn down [--timeout=120s]\n       blackburn status [--json]\n       blackburn doctor [--mode=PRESET] [--json]\n       blackburn sim <up|shot|install|run|status|down|touch|tap|key|text|open|push|privacy|location|ui|statusbar|addmedia|cert|container|defaults|pbcopy|pbpaste|screenshots> [arguments]\n       blackburn config <get KEY|set KEY VALUE|show|validate>\nPresets: headless (agent), studio (local), hybrid (remote), direct")
		return nil
	}
	env, envErr := LoadEnv(a.Env)
	if envErr != nil {
		return fail("INVALID_CONFIG", envErr.Error(), 2)
	}
	a.Env = env
	c, e := config.Load(a.ConfigPath)
	if e != nil {
		return fail("INVALID_CONFIG", e.Error(), 2)
	}
	if args[0] == "init" {
		return a.initialize(c, args[1:])
	}
	if args[0] == "appliance" {
		return a.appliance(c, args[1:])
	}
	if args[0] == "vm" {
		return a.vmCommand(c, args[1:])
	}
	cmd := args[0]
	args = args[1:]
	op := strings.Join(strings.Fields(cmd+" "+strings.Join(args, " ")), " ")
	if len(op) > 256 {
		op = op[:256]
	}
	switch cmd {
	case "lsp", "debug", "preview":
		return a.devx(c, cmd, args)
	case "crash", "profile":
		return a.diagnostics(c, cmd, args)
	case "kmp", "device", "ci":
		return a.ecosystem(c, cmd, args)
	case "toolchain":
		return a.toolchain(c, args)
	case "rn":
		return a.reactNative(c, args)
	case "project":
		return a.project(c, args)
	case "build", "test", "logs":
		return a.projectPipeline(c, cmd, args)
	case "signing":
		return a.signing(c, args)
	case "deploy":
		return a.deploy(c, args)
	}
	if cmd == "ide" {
		return a.ide(c, args)
	}
	if cmd == "view" {
		return a.view(args)
	}
	if cmd == "mode" || cmd == "config" {
		unlock, e := a.lockOp(op)
		if e != nil {
			return e
		}
		defer unlock()
		if cmd == "mode" {
			return a.mode(c, args)
		}
		return a.configuration(c, args)
	}
	mode := ""
	asJSON := false
	timeout := 120 * time.Second
	wait := ""
	if cmd == "up" || cmd == "doctor" || cmd == "status" || cmd == "down" {
		f, e := parse(cmd, args, func(f *flag.FlagSet) {
			if cmd == "up" || cmd == "doctor" {
				f.StringVar(&mode, "mode", "", "preset")
			}
			if cmd == "up" {
				f.StringVar(&wait, "wait", "", "wait target: simulator")
			}
			if cmd == "doctor" || cmd == "status" {
				f.BoolVar(&asJSON, "json", false, "JSON output")
			}
			if cmd == "down" {
				f.DurationVar(&timeout, "timeout", timeout, "graceful shutdown deadline")
			}
		})
		if e != nil {
			return e
		}
		if f.NArg() != 0 {
			return fail("INVALID_ARGUMENT", "unexpected arguments", 2)
		}
		if timeout <= 0 {
			return fail("INVALID_ARGUMENT", "timeout must be positive", 2)
		}
	}
	effective, m, e := config.Effective(c, mode, a.Env)
	if e != nil {
		return fail("INVALID_CONFIG", e.Error(), 2)
	}
	p := effective.Profiles[m]
	ep := effective.Endpoints[p.Endpoint]
	if cmd == "status" {
		return a.status(m, asJSON)
	}
	if cmd == "doctor" {
		return a.doctor(p, ep, asJSON)
	}
	if cmd != "up" && cmd != "down" && cmd != "sim" {
		return fail("INVALID_ARGUMENT", "unknown command "+cmd, 2)
	}
	var unlock func()
	if cmd == "down" {
		unlock, e = a.lockDown()
	} else {
		unlock, e = a.lockOp(op)
	}
	if e != nil {
		return e
	}
	defer func() { unlock() }()
	s, e := a.session()
	if e != nil {
		return e
	}
	if cmd == "up" {
		if wait != "" && wait != "simulator" {
			return fail("INVALID_ARGUMENT", "supported wait targets: simulator", 2)
		}
		if err := a.up(m, p, ep, s); err != nil {
			return err
		}
		if wait == "simulator" {
			s, err := a.session()
			if err != nil {
				return err
			}
			if s.Mode == "" {
				s = Session{Mode: m, Profile: p, Endpoint: ep}
			}
			sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return a.simContext(sigCtx, &s, []string{"up"})
		}
		return nil
	}
	if s.Mode == "" && cmd == "sim" {
		s = Session{Mode: m, Profile: p, Endpoint: ep}
	}
	if cmd == "sim" && len(args) > 0 && args[0] == "stream" {
		// A long-lived read-only stream must not block builds or simulator controls.
		unlock()
		unlock = func() {}
	}
	if cmd == "down" {
		return a.down(s, timeout)
	}
	return a.sim(&s, args)
}
func (a *App) mode(c config.Config, args []string) error {
	if len(args) == 0 {
		args = []string{"get"}
	}
	switch {
	case len(args) == 1 && args[0] == "list":
		for _, m := range config.Modes {
			p := c.Profiles[m]
			fmt.Fprintf(a.Out, "%-8s %5d MiB %d vCPUs %s\n", m, p.Memory, p.CPUs, p.Presentation)
		}
		return nil
	case len(args) == 1 && args[0] == "get":
		_, m, e := config.Effective(c, "", a.Env)
		if e != nil {
			return fail("INVALID_CONFIG", e.Error(), 2)
		}
		fmt.Fprintln(a.Out, m)
		return nil
	case len(args) == 2 && args[0] == "set":
		m, e := config.Normalize(args[1])
		if e != nil {
			return fail("INVALID_ARGUMENT", e.Error(), 2)
		}
		c.Mode = m
		if e = config.Save(a.ConfigPath, c); e != nil {
			return e
		}
		fmt.Fprintf(a.Out, "Default mode: %s (active session unchanged)\n", m)
		return nil
	}
	return fail("INVALID_ARGUMENT", "usage: mode list|get|set PRESET", 2)
}
func (a *App) configuration(c config.Config, args []string) error {
	if len(args) == 0 {
		args = []string{"show"}
	}
	switch args[0] {
	case "show":
		if len(args) == 2 && args[1] == "--effective" {
			var e error
			c, _, e = config.Effective(c, "", a.Env)
			if e != nil {
				return fail("INVALID_CONFIG", e.Error(), 2)
			}
		} else if len(args) != 1 {
			return fail("INVALID_ARGUMENT", "usage: config show [--effective]", 2)
		}
		b, e := toml.Marshal(c)
		if e == nil {
			_, e = a.Out.Write(b)
		}
		return e
	case "validate":
		if len(args) == 1 {
			fmt.Fprintln(a.Out, "Configuration valid")
			return nil
		}
	case "get":
		if len(args) == 2 {
			b, _ := toml.Marshal(c)
			var v any
			_ = toml.Unmarshal(b, &v)
			for _, part := range strings.Split(args[1], ".") {
				table, ok := v.(map[string]any)
				if !ok {
					return fail("INVALID_ARGUMENT", "unknown config key", 2)
				}
				v, ok = table[part]
				if !ok {
					return fail("INVALID_ARGUMENT", "unknown config key", 2)
				}
			}
			switch value := v.(type) {
			case map[string]any:
				a.json(value)
			default:
				fmt.Fprintln(a.Out, v)
			}
			return nil
		}
	case "set":
		if len(args) == 3 {
			if e := config.Set(&c, args[1], args[2]); e != nil {
				return fail("INVALID_CONFIG", e.Error(), 2)
			}
			if e := c.Validate(); e != nil {
				return fail("INVALID_CONFIG", e.Error(), 2)
			}
			return config.Save(a.ConfigPath, c)
		}
	}
	return fail("INVALID_ARGUMENT", "usage: config get KEY|set KEY VALUE|show [--effective]|validate", 2)
}
func (a *App) prewarm(ep config.Endpoint) error {
	ctx, cancel := context.WithTimeout(context.Background(), a.Timeout)
	defer cancel()
	return a.prewarmContext(ctx, ep)
}
func (a *App) prewarmContext(ctx context.Context, ep config.Endpoint) error {
	if !ep.IsLocalVM() {
		_, err := a.sshContext(ctx, ep, "xcrun simctl list devices --json")
		return err
	}
	identityCommand := `set -eu
boottime=$(sysctl -n kern.boottime)
gpu=''
for candidate in /Library/GPUBundles/reims-graphics.bundle /Library/Extensions/ReimsGraphics.kext /Library/Extensions/Graft.kext; do
  if [ -e "$candidate" ]; then gpu=$candidate; break; fi
done
if [ -n "$gpu" ]; then
  identity_file="$gpu/Contents/Info.plist"
  [ -f "$identity_file" ] || identity_file="$gpu"
elif [ -x /System/Library/Extensions/AppleParavirtGPUMetalIOGPUFamily.bundle/Contents/MacOS/AppleParavirtGPUMetalIOGPUFamily ]; then
  gpu=/System/Library/Extensions/AppleParavirtGPUMetalIOGPUFamily.bundle
  identity_file="$gpu/Contents/MacOS/AppleParavirtGPUMetalIOGPUFamily"
else
  echo 'no supported simulator GPU bundle found' >&2; exit 1
fi
identity=$(/usr/bin/shasum -a 256 "$identity_file" | /usr/bin/awk '{print $1}')
printf '%s\n%s:%s\n' "$boottime" "$gpu" "$identity"
/usr/bin/xcrun simctl list devices --json >/dev/null`
	identity, err := a.sshContext(ctx, ep, identityCommand)
	if err != nil {
		return fail("PREWARM_FAILED", err.Error(), 5)
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.TrimSpace(identity))))
	stamp := filepath.Join(a.StateDir, "prewarm", fmt.Sprintf("%x", sha256.Sum256([]byte(ep.SSH))))
	if old, readErr := os.ReadFile(stamp); readErr == nil && string(old) == key {
		return nil
	} else if readErr != nil && !os.IsNotExist(readErr) {
		return readErr
	}
	if _, err = a.guestProvisioner().Prewarm(ctx, ep); err != nil {
		return fail("PREWARM_FAILED", err.Error(), 5)
	}
	return config.Atomic(stamp, []byte(key))
}
func (a *App) up(m string, p config.Profile, ep config.Endpoint, s Session) error {
	sigCtx, stopSig := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSig()
	ctx, cancel := context.WithTimeout(sigCtx, a.Timeout)
	defer cancel()
	if ep.Provider == "direct-ios" {
		return fail("CAPABILITY_UNSUPPORTED", "direct iOS provider is experimental and not installed", 3)
	}
	if s.Mode != "" && s.Stage != "STOPPED" && s.Endpoint != ep {
		return fail("RESOURCE_BUSY", "another endpoint session is active; release it with blackburn down first", 4)
	}
	if ep.IsMacHost() && !ep.IsLocalVM() {
		if _, err := a.sshContext(ctx, ep, "uname -m && xcrun --find simctl"); err != nil {
			return err
		}
		if s.Mode != m || s.Stage == "STOPPED" {
			s = Session{Mode: m, Profile: p, Endpoint: ep, Stage: "GUEST_READY"}
		}
		if err := a.save(s); err != nil {
			return err
		}
		fmt.Fprintln(a.Out, "Remote endpoint ready; no local VM allocated")
		return nil
	}
	c, err := config.Load(a.ConfigPath)
	if err != nil {
		return err
	}
	engine := a.vmEngine(c)
	status, err := engine.State(ctx)
	if err != nil {
		return err
	}
	running := status.State == "running"
	if status.State != "running" && status.State != "stopped" {
		return fail("RESOURCE_BUSY", "VM state "+status.State+" is not cleanly stopped; resume and shut down first", 4)
	}
	if running {
		if s.Mode != m || !reflect.DeepEqual(s.Profile, p) || s.Endpoint != ep {
			return fail("RESTART_REQUIRED", "running VM has a different or unmanaged profile; run blackburn down before up", 6)
		}
		if p.Presentation == "native" {
			caps, capErr := engine.ViewCapabilities(true)
			if capErr != nil || !caps.Viewer {
				return fail("UNMET_PREREQUISITE", "native viewer capability unavailable", 3)
			}
		}
		if err = a.prewarmContext(ctx, ep); err != nil {
			return err
		}
		if s.Stage != "SIM_READY" || s.DeviceFor("") == "" {
			s.Stage = "PREWARMED"
			if err = a.save(s); err != nil {
				return err
			}
		}
		fmt.Fprintln(a.Out, "VM already running; profile unchanged; prewarm verified")
		return nil
	}
	if p.Presentation == "native" {
		if err = a.nativeSocket(); err != nil {
			return err
		}
	}
	const coldStartHeadroomMiB = 2048
	available := a.available()
	need := int64(p.Memory + coldStartHeadroomMiB)
	if available > 0 && available < need {
		return fail("MEMORY_ADMISSION_FAILED", fmt.Sprintf("need %d MiB available (%d MiB guest + %d MiB headroom); have %d MiB", need, p.Memory, coldStartHeadroomMiB, available), 4)
	}
	host, probeErr := a.probeHardware()
	if probeErr == nil {
		for _, warning := range host.Warnings {
			fmt.Fprintln(a.Err, "Warning:", warning)
		}
	}
	if c.CPUSet != "" {
		if probeErr != nil {
			return probeErr
		}
		allowed := map[int]bool{}
		for _, cpu := range host.CPUs {
			allowed[cpu.ID] = true
		}
		ids, _ := hardware.List(c.CPUSet)
		for _, id := range ids {
			if !allowed[id] {
				return fmt.Errorf("configured CPU %d is offline or unavailable; rerun blackburn init", id)
			}
		}
	}
	if err = engine.ApplyProfile(p, c); err != nil {
		return err
	}
	s = Session{Mode: m, Profile: p, Endpoint: ep, Stage: "STARTING"}
	if err = a.save(s); err != nil {
		return err
	}
	if err = engine.Start(ctx, vm.StartOptions{Profile: p, Config: c}); err != nil {
		return err
	}
	for {
		if _, err = a.sshContext(ctx, ep, "xcrun --find simctl"); err == nil {
			break
		}
		if ctx.Err() != nil {
			state, _ := engine.State(context.Background())
			if state.State == "stopped" {
				_ = retireStoppedEngine(context.Background(), engine)
				s.Stage = "STOPPED"
				s.ClearAllDevices()
				if saveErr := a.save(s); saveErr != nil {
					return saveErr
				}
			}
			return fail("GUEST_UNAVAILABLE", "startup canceled before guest became ready", 5)
		}
		state, stateErr := engine.State(ctx)
		if stateErr == nil && state.State == "stopped" {
			s.Stage = "STOPPED"
			s.ClearAllDevices()
			if saveErr := a.save(s); saveErr != nil {
				return saveErr
			}
			return fail("GUEST_UNAVAILABLE", "macOS VM stopped before SSH became ready", 5)
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
	s.Stage = "GUEST_READY"
	if err = a.save(s); err != nil {
		return err
	}
	if err = a.prewarmContext(ctx, ep); err != nil {
		return err
	}
	s.Stage = "PREWARMED"
	if err = a.save(s); err != nil {
		return err
	}
	fmt.Fprintf(a.Out, "%s ready (Metal prewarm passed)\n", m)
	return nil
}
func retireStoppedEngine(ctx context.Context, engine vm.Engine) error {
	if retire, ok := engine.(interface{ RetireContainer(context.Context) error }); ok {
		return retire.RetireContainer(ctx)
	}
	return nil
}

func isShutdownDisconnect(out string, err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(out + "\n" + err.Error())
	if strings.Contains(msg, "shutdown now") || strings.Contains(msg, "system shutdown time has arrived") {
		return true
	}
	return strings.Contains(msg, "exit status 255") && strings.Contains(msg, "closed by remote host")
}
func isSSHBootUnreachable(out string, err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(out + "\n" + err.Error())
	for _, text := range []string{"kex_exchange_identification", "connection reset", "connection refused", "connection closed", "operation timed out", "connection timed out"} {
		if strings.Contains(msg, text) {
			return true
		}
	}
	return false
}

func (a *App) down(s Session, timeout time.Duration) error {
	if s.Endpoint.IsMacHost() && !s.Endpoint.IsLocalVM() {
		manager := a.simManager(s, "", true)
		if manager.HasClaims() || s.Device != "" || len(s.ProjectDevices) > 0 {
			if err := manager.ReleaseAll(context.Background()); err != nil {
				return err
			}
		}
		s.ClearAllDevices()
		s.Stage = "STOPPED"
		if err := a.save(s); err != nil {
			return err
		}
		fmt.Fprintln(a.Out, "Remote session released; shared Mac remains running")
		return nil
	}
	if s.Endpoint.Provider == "direct-ios" {
		return fail("CAPABILITY_UNSUPPORTED", "direct provider unavailable", 3)
	}
	c, err := config.Load(a.ConfigPath)
	if err != nil {
		return err
	}
	engine := a.vmEngine(c)
	deadline := time.Now().Add(timeout)
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	status, err := engine.State(ctx)
	if err != nil {
		return err
	}
	if status.State == "stopped" {
		if err = retireStoppedEngine(ctx, engine); err != nil {
			return err
		}
		s.Stage = "STOPPED"
		if err = a.clearLocalSimClaims(&s); err != nil {
			return err
		}
		s.ClearAllDevices()
		return a.save(s)
	}
	if status.State != "running" {
		return fail("RESOURCE_BUSY", "VM state "+status.State+" cannot be safely stopped; resume and shut down first", 4)
	}
	if s.Mode == "" {
		return fail("RESOURCE_BUSY", "refusing to shut down an unmanaged VM", 4)
	}
	manager := a.simManager(s, "", s.Profile.Presentation != "none")
	if manager.HasClaims() {
		if err = manager.ReleaseAll(ctx); err != nil {
			return err
		}
	}
	starting := s.Stage == "STARTING"
	s.Stage = "QUIESCING"
	if err = a.save(s); err != nil {
		return err
	}
	if out, sshErr := a.sshContext(ctx, s.Endpoint, "sudo -n shutdown -h now"); sshErr != nil && !isShutdownDisconnect(out, sshErr) {
		if !starting && !isSSHBootUnreachable(out, sshErr) {
			return sshErr
		}
		if err = engine.Stop(ctx, vm.StopOptions{Timeout: time.Until(deadline)}); err != nil {
			return errors.Join(sshErr, err)
		}
	}
	for {
		status, err = engine.State(ctx)
		if err != nil {
			return err
		}
		if status.State == "stopped" {
			break
		}
		if status.State != "running" {
			return fail("RESOURCE_BUSY", "VM state "+status.State+" cannot be safely stopped; resume and shut down first", 4)
		}
		if time.Now().After(deadline) {
			return fail("SHUTDOWN_TIMEOUT", "graceful shutdown timed out; VM retained, no forced stop attempted", 5)
		}
		select {
		case <-ctx.Done():
			return fail("SHUTDOWN_TIMEOUT", "graceful shutdown timed out; VM retained, no forced stop attempted", 5)
		case <-time.After(time.Second):
		}
	}
	if err = retireStoppedEngine(ctx, engine); err != nil {
		return err
	}
	s.Stage = "STOPPED"
	if err = a.clearLocalSimClaims(&s); err != nil {
		return err
	}
	s.ClearAllDevices()
	if err = a.save(s); err != nil {
		return err
	}
	fmt.Fprintln(a.Out, "VM stopped gracefully")
	return nil
}
func memAvailable() int64 {
	b, _ := os.ReadFile("/proc/meminfo")
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		if len(f) > 1 && f[0] == "MemAvailable:" {
			n, _ := strconv.ParseInt(f[1], 10, 64)
			return n / 1024
		}
	}
	return 0
}
func (a *App) status(desired string, asJSON bool) error {
	s, e := a.session()
	if e != nil {
		return e
	}
	c, e := config.Load(a.ConfigPath)
	if e != nil {
		return e
	}
	engine := a.vmEngine(c)
	state := "stopped"
	observation := ""
	viewer := "none"
	devices := []map[string]any{}
	var observedState vm.VMStatus
	var stateErr error
	if s.Mode != "" && s.Endpoint.IsMacHost() && !s.Endpoint.IsLocalVM() && s.Stage == "STOPPED" {
		state = "released"
	} else if s.Mode != "" && s.Endpoint.IsMacHost() && !s.Endpoint.IsLocalVM() {
		if _, e = a.ssh(s.Endpoint, "true"); e == nil {
			state = "reachable"
		} else {
			state = "unreachable"
			observation = e.Error()
		}
	} else {
		observedState, stateErr = engine.State(context.Background())
		if stateErr != nil {
			state = "unknown"
			observation = stateErr.Error()
		} else {
			state = observedState.State
		}
	}
	if state == "running" || state == "reachable" {
		viewer = s.Profile.Presentation
		if s.Endpoint.IsLocalVM() {
			var observed string
			var err error
			if state == "running" {
				observed, err = a.viewerForRunningState(s, true)
			} else {
				observed, err = a.viewer(s)
			}
			if err != nil {
				viewer = "unknown"
				observation = err.Error()
			} else {
				viewer = observed
			}
		}
		if s.Mode == "" {
			viewer = "unknown"
		}
		if out, e := a.ssh(s.Endpoint, "xcrun simctl list devices booted --json"); e == nil {
			var raw struct {
				Devices map[string][]map[string]any `json:"devices"`
			}
			if json.Unmarshal([]byte(out), &raw) == nil {
				for _, list := range raw.Devices {
					devices = append(devices, list...)
				}
			}
		} else {
			observation = e.Error()
		}
	}
	transport := "none"
	memory := map[string]any{"guest_allocation_mib": s.Profile.Memory, "host_available_mib": memAvailable(), "qemu_rss_mib": nil}
	if state == "running" {
		var rss int64
		var err error
		if s.Endpoint.IsLocalVM() && observedState.PID > 0 && c.Runtime != "container" {
			rss, err = vm.QEMURSSMiBForPID(a.vmPaths(c), observedState.PID)
		} else {
			rss, err = engine.QEMURSSMiB(context.Background())
		}
		if err == nil {
			memory["qemu_rss_mib"] = rss
		}
	}
	leased := s.DeviceFor("")
	var active any
	for _, d := range devices {
		if d["udid"] == leased {
			active = leased
		}
	}
	result := struct {
		SchemaVersion     int              `json:"schema_version"`
		LeasedSimulator   string           `json:"leased_simulator"`
		DesiredMode       string           `json:"desired_mode"`
		RunningMode       any              `json:"running_mode"`
		VMState           string           `json:"vm_state"`
		Stage             string           `json:"stage"`
		ActiveSimulator   any              `json:"active_simulator"`
		BootedSimulators  []map[string]any `json:"booted_simulators"`
		ViewerType        string           `json:"viewer_type"`
		ViewTransport     string           `json:"view_transport"`
		ViewerObservation string           `json:"viewer_observation"`
		Memory            map[string]any   `json:"memory"`
		Diagnostic        string           `json:"diagnostic"`
		ActiveOperation   *lockInfo        `json:"active_operation,omitempty"`
	}{
		SchemaVersion: 1, LeasedSimulator: leased, DesiredMode: desired,
		VMState: state, Stage: s.Stage, ActiveSimulator: active, BootedSimulators: devices,
		ViewerType: viewer, ViewTransport: transport,
		ViewerObservation: "provider presentation state; client connection not verified",
		Memory:            memory, Diagnostic: observation, ActiveOperation: a.activeOperation(),
	}
	if s.Mode != "" && (state == "running" || state == "reachable") {
		result.RunningMode = s.Mode
	}
	if asJSON {
		a.json(result)
	} else {
		fmt.Fprintf(a.Out, "Mode: %v (default %s)\nVM: %s; stage: %s\nSimulator: %s\nViewer: %s (%s; client connection unverified)\nMemory: guest %d MiB; host available %d MiB\n", result.RunningMode, desired, state, s.Stage, leased, viewer, transport, s.Profile.Memory, memAvailable())
		if observation != "" {
			fmt.Fprintln(a.Out, observation)
		}
	}
	return nil
}
func (a *App) doctor(p config.Profile, ep config.Endpoint, asJSON bool) error {
	checks := []Check{}
	add := func(name, detail string, e error) {
		if e != nil {
			detail = e.Error()
		}
		checks = append(checks, Check{name, e == nil, strings.TrimSpace(detail)})
	}
	probe := func(name string, args ...string) { s, e := a.call(args...); add(name, s, e) }
	link, linkErr := os.Readlink(a.xcrossLink())
	if linkErr == nil && link != filepath.Join(a.Root, "bin", "xcross") {
		linkErr = fmt.Errorf("xcross points to %s", link)
	}
	if linkErr != nil {
		linkErr = fmt.Errorf("%v; run blackburn init --auto to install bundled xcross", linkErr)
	}
	add("bundled_xcross", link, linkErr)
	probe("xcross", filepath.Join(a.Root, "bin", "xcross"), "--version")
	if ep.Provider == "direct-ios" {
		add("provider", "", errors.New("direct iOS provider unavailable"))
	} else {
		if ep.IsLocalVM() {
			c, err := config.Load(a.ConfigPath)
			if err != nil {
				add("vm_engine", "", err)
			} else {
				ctx, cancel := context.WithTimeout(context.Background(), a.Timeout)
				for _, check := range a.vmEngine(c).DoctorChecks(ctx) {
					add(check.Name, check.Detail, checkError(check.OK, check.Detail))
				}
				cancel()
			}
		}
		for _, q := range []struct{ name, command string }{{"architecture", "uname -m"}, {"xcode", "xcode-select -p && xcodebuild -version"}, {"simctl", "xcrun --find simctl"}, {"sdks", "xcodebuild -showsdks"}, {"runtimes", "xcrun simctl list runtimes --json"}} {
			s, e := a.ssh(ep, q.command)
			if q.name == "architecture" && e == nil && ep.Architecture != "auto" && strings.TrimSpace(s) != ep.Architecture {
				e = fmt.Errorf("expected %s, observed %s", ep.Architecture, strings.TrimSpace(s))
			}
			add(q.name, s, e)
		}
	}
	ok := true
	for _, c := range checks {
		ok = ok && c.OK
	}
	result := map[string]any{"schema_version": 1, "ok": ok, "endpoint": p.Endpoint, "checks": checks, "scope": "prerequisites; does not certify GPU rendering or toolchain compatibility"}
	if asJSON {
		a.json(result)
	} else {
		for _, c := range checks {
			label := "OK"
			if !c.OK {
				label = "FAIL"
			}
			fmt.Fprintf(a.Out, "%s %-14s %s\n", label, c.Name, c.Detail)
		}
	}
	if !ok { // Result already carries diagnostics; avoid a second JSON object.
		return &diagnosedFailure{}
	}
	return nil
}

type diagnosedFailure struct{}

func (*diagnosedFailure) Error() string { return "doctor found unmet prerequisites" }

func checkError(ok bool, detail string) error {
	if ok {
		return nil
	}
	if detail == "" {
		detail = "check failed"
	}
	return errors.New(detail)
}
