package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"

	"blackburn/internal/appliance"
	"blackburn/internal/config"
	"blackburn/internal/hardware"
	"github.com/pelletier/go-toml/v2"
)

func (a *App) probeHardware() (hardware.Report, error) {
	if a.ProbeHardware != nil {
		return a.ProbeHardware()
	}
	return hardware.Probe("/")
}
func (a *App) prerequisites(c config.Config) (hardware.Report, error) {
	r, e := a.probeHardware()
	if e != nil {
		return r, e
	}
	// Injected probes are test fixtures. Real onboarding verifies KVM with its API ioctl.
	if a.ProbeHardware == nil {
		if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
			return r, fmt.Errorf("x86_64 Linux required")
		}
		cpuinfo, _ := os.ReadFile("/proc/cpuinfo")
		s := string(cpuinfo)
		if !strings.Contains(s, "GenuineIntel") && !strings.Contains(s, "AuthenticAMD") {
			return r, fmt.Errorf("Intel or AMD x86_64 CPU required")
		}
		f, e := os.OpenFile("/dev/kvm", os.O_RDWR, 0)
		if e != nil {
			return r, fmt.Errorf("KVM unavailable: %w", e)
		}
		version, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), 0xae00, 0)
		f.Close()
		if errno != 0 || version != 12 {
			return r, fmt.Errorf("KVM API unavailable (version %d, errno %d)", version, errno)
		}
		u, err := os.OpenFile("/dev/udmabuf", os.O_RDWR, 0)
		if err != nil {
			return r, fmt.Errorf("/dev/udmabuf access required: %w", err)
		}
		u.Close()
	}
	if r.GuestMiB < 4096 {
		return r, fmt.Errorf("insufficient RAM for host reserve and 4 GiB guest")
	}
	if len(r.GPUs) == 0 {
		return r, fmt.Errorf("supported display GPU not detected")
	}
	if a.vmPaths(c).Runtime == "container" {
		if _, e = a.Run(context.Background(), []string{a.vmPaths(c).Docker, "info"}, a.Env); e != nil {
			return r, fmt.Errorf("Docker or Podman unavailable: %w", e)
		}
	}
	v, e := a.call("vulkaninfo", "--summary")
	if e != nil {
		return r, fmt.Errorf("Vulkan unavailable: %w", e)
	}
	if !regexp.MustCompile(`(?mi)^\s*driverName\s*=\s*(?:Intel open-source Mesa driver|anv|Intel ANV|radv|AMD open-source driver|Mesa RADV|NVK|Mesa NVK|NVIDIA.*)$`).MatchString(v) {
		return r, fmt.Errorf("Intel ANV, AMD RADV, or NVIDIA Vulkan device required")
	}
	r.Vulkan = v
	return r, nil
}
func optimized(c config.Config, r hardware.Report) config.Config {
	c.CPUSet = r.CPUList
	c.ShaderCache = "2G"
	for name, p := range c.Profiles {
		if c.Endpoints[p.Endpoint].IsLocalVM() {
			if p.Memory <= 0 || p.Memory > r.GuestMiB {
				p.Memory = r.GuestMiB
			}
			if p.CPUs <= 0 || p.CPUs > r.VCPUs {
				p.CPUs = r.VCPUs
			}
			c.Profiles[name] = p
		}
	}
	return c
}
func (a *App) initialize(c config.Config, args []string) error {
	auto := false
	f, e := parse("init", args, func(f *flag.FlagSet) { f.BoolVar(&auto, "auto", false, "use detected defaults") })
	if e != nil {
		return e
	}
	if f.NArg() != 0 {
		return fail("INVALID_ARGUMENT", "unexpected arguments", 2)
	}
	if !validVMName(a.vmPaths(c).VMName) {
		return fail("INVALID_ARGUMENT", "invalid BLACKBURN_VM", 2)
	}
	unlock, e := a.lock()
	if e != nil {
		return e
	}
	defer unlock()
	r, e := a.prerequisites(c)
	if e != nil {
		return fail("UNMET_PREREQUISITE", e.Error(), 3)
	}
	fmt.Fprintf(a.Out, "Detected %d MiB RAM; guest %d MiB; %d vCPUs; affinity %q; power %s\n", r.TotalMiB, r.GuestMiB, r.VCPUs, r.CPUList, r.Power)
	for _, w := range r.Warnings {
		fmt.Fprintln(a.Err, "Warning:", w)
	}
	if !auto {
		fmt.Fprint(a.Out, "Write optimized local profiles and prepare workspace? [y/N] ")
		if a.In == nil {
			return fmt.Errorf("interactive input unavailable; use --auto")
		}
		s, e := bufio.NewReader(a.In).ReadString('\n')
		if e != nil {
			return e
		}
		if strings.ToLower(strings.TrimSpace(s)) != "y" && strings.ToLower(strings.TrimSpace(s)) != "yes" {
			return nil
		}
	}
	if e = a.checkApplianceState(c); e != nil {
		return e
	}
	running, e := a.running()
	if e != nil {
		return e
	}
	if running {
		return fail("RESOURCE_BUSY", "stop the VM before retuning local profiles", 4)
	}
	if e = a.prepareWorkspace(c); e != nil {
		return e
	}
	if e = a.installXcross(); e != nil {
		return e
	}
	fmt.Fprintf(a.Out, "Bundled xcross: %s (existing binary retained as .upstream-backup)\n", a.xcrossLink())
	c = optimized(c, r)
	if e = config.Save(a.ConfigPath, c); e != nil {
		return e
	}
	b, _ := json.MarshalIndent(r, "", "  ")
	if e = config.Atomic(filepath.Join(a.StateDir, "hardware.json"), b); e != nil {
		return e
	}
	fmt.Fprintln(a.Out, "Workspace prepared; import an appliance, then blackburn up. Existing VM files are retained.")
	return nil
}
func (a *App) vmDir(c config.Config) string {
	return a.vmPaths(c).VMDir
}
func (a *App) appliance(c config.Config, args []string) error {
	if len(args) == 0 {
		return fail("INVALID_ARGUMENT", "expected appliance export or import", 2)
	}
	output := "blackburn.appliance.zst"
	compression := "zstd"
	force := false
	sub := args[0]
	rest := args[1:]
	// Go flags stop at the first positional argument; support documented FILE --force.
	if sub == "import" && len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		rest = append(append([]string{}, rest[1:]...), rest[0])
	}
	f, e := parse("appliance", rest, func(f *flag.FlagSet) {
		if sub == "export" {
			f.StringVar(&output, "output", output, "output file")
			f.StringVar(&compression, "compress", compression, "zstd or none")
		} else if sub == "import" {
			f.BoolVar(&force, "force", false, "replace existing stopped VM; retain backup")
		}
	})
	if e != nil {
		return e
	}
	if (sub != "export" && sub != "import") || (sub == "export" && (f.NArg() != 0 || output == "" || (compression != "zstd" && compression != "none"))) || (sub == "import" && f.NArg() != 1) {
		return fail("INVALID_ARGUMENT", "usage: appliance export [--output=PATH] [--compress=zstd|none] | import FILE [--force]", 2)
	}
	if !validVMName(a.vmPaths(c).VMName) {
		return fail("INVALID_ARGUMENT", "BLACKBURN_VM must be a simple filename", 2)
	}
	unlock, e := a.lock()
	if e != nil {
		return e
	}
	defer unlock()
	if e = a.checkApplianceState(c); e != nil {
		return e
	}
	if sub == "export" {
		// A stopped provider container prevents its supervisor from restarting QEMU.
		s, e := a.session()
		if e != nil {
			return e
		}
		if !s.Endpoint.IsLocalVM() {
			s = Session{}
		}
		if e = a.down(s, a.Timeout); e != nil {
			return e
		}
		if e = retireStoppedEngine(context.Background(), a.vmEngine(c)); e != nil {
			return e
		}
		tmp, e := os.MkdirTemp(a.StateDir, "export-*")
		if e != nil {
			return e
		}
		defer os.RemoveAll(tmp)
		snapshot := filepath.Join(tmp, "blackburn.toml")
		if e = config.Save(snapshot, c); e != nil {
			return e
		}
		if e = appliance.Export(a.vmDir(c), snapshot, output, compression); e != nil {
			return e
		}
		fmt.Fprintln(a.Out, "Appliance exported:", output)
		return nil
	}
	r, e := a.prerequisites(c)
	if e != nil {
		return fail("UNMET_PREREQUISITE", e.Error(), 3)
	}
	running, e := a.running()
	if e != nil {
		return e
	}
	if running {
		return fail("RESOURCE_BUSY", "stop VM before import (even with --force)", 4)
	}
	// Retire any stopped supervisor before replacing its VM files.
	if e = retireStoppedEngine(context.Background(), a.vmEngine(c)); e != nil {
		return e
	}
	parent := filepath.Dir(a.vmDir(c))
	if e = os.MkdirAll(parent, 0700); e != nil {
		return e
	}
	stage, e := os.MkdirTemp(parent, ".import-*")
	if e != nil {
		return e
	}
	defer os.RemoveAll(stage)
	m, e := appliance.Extract(f.Arg(0), stage)
	if e != nil {
		return e
	}
	if _, e = config.Load(filepath.Join(stage, "blackburn.toml")); e != nil {
		return fmt.Errorf("invalid packaged configuration: %w", e)
	}
	// Imported profiles are hardware-specific; preserve recipient endpoint settings
	// and replace local allocations with this host's measured defaults.
	if e = a.installXcross(); e != nil {
		return e
	}
	fmt.Fprintf(a.Out, "Bundled xcross: %s (existing binary retained as .upstream-backup)\n", a.xcrossLink())
	c = optimized(c, r)
	if e = c.Validate(); e != nil {
		return e
	}
	data, e := os.ReadFile(filepath.Join(stage, "vm.toml"))
	if e != nil {
		return e
	}
	var vm map[string]any
	if e = toml.Unmarshal(data, &vm); e != nil {
		return e
	}
	vm["name"] = a.vmPaths(c).VMName
	vm["cpus"] = r.VCPUs
	vm["memory_mib"] = r.GuestMiB
	vm["extra_env"] = map[string]any{"MESA_SHADER_CACHE_MAX_SIZE": "2G", "REIMS_VGPU_CLOSE_POLICY": "detach", "REIMS_VGPU_WINDOW": "0"}
	data, e = toml.Marshal(vm)
	if e != nil {
		return e
	}
	if e = config.Atomic(filepath.Join(stage, "vm.toml"), data); e != nil {
		return e
	}
	if e = a.prepareWorkspace(c); e != nil {
		return e
	}
	// Preserve original manifest as provenance; vm.toml is deliberately retuned.
	b, _ := json.MarshalIndent(m, "", "  ")
	if e = config.Atomic(filepath.Join(stage, "appliance-manifest.json"), b); e != nil {
		return e
	}
	dstDir := a.vmDir(c)
	backup := dstDir + ".pre-import"
	if _, err := os.Lstat(backup); !os.IsNotExist(err) {
		return fmt.Errorf("backup already exists or inaccessible: %s", backup)
	}
	movedToBackup := false
	if info, err := os.Lstat(dstDir); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return fmt.Errorf("VM destination must be a directory")
		}
		entries, err := os.ReadDir(dstDir)
		if err != nil {
			return err
		}
		if len(entries) > 0 && !force {
			return fail("RESOURCE_BUSY", "VM exists; use --force to retain it as .pre-import", 4)
		}
		if e = os.Rename(dstDir, backup); e != nil {
			return e
		}
		movedToBackup = true
	} else if !os.IsNotExist(err) {
		return err
	}
	rollback := func(cause error) error {
		var rollbackErr error
		if err := os.RemoveAll(dstDir); err != nil {
			rollbackErr = errors.Join(rollbackErr, err)
		}
		if movedToBackup {
			if err := os.Rename(backup, dstDir); err != nil {
				rollbackErr = errors.Join(rollbackErr, err)
			}
		}
		if rollbackErr != nil {
			return errors.Join(cause, fmt.Errorf("import rollback failed: %w", rollbackErr))
		}
		return cause
	}
	if e = os.Rename(stage, dstDir); e != nil {
		if movedToBackup {
			if rbErr := os.Rename(backup, dstDir); rbErr != nil {
				return errors.Join(e, fmt.Errorf("import rollback failed: %w", rbErr))
			}
		}
		return e
	}
	if e = config.Save(a.ConfigPath, c); e != nil {
		return rollback(e)
	}
	// reims-ctl discovers VMs through this directory and vm.toml; no daemon registry.
	fmt.Fprintln(a.Out, "Appliance verified and registered:", dstDir)
	return nil
}
func validVMName(s string) bool {
	return s != "" && s != "." && s != ".." && filepath.Base(s) == s && !strings.ContainsAny(s, "/\\\x00")
}

// The normal lifecycle reports a boolean, but a paused/suspended QEMU must not
// be mistaken for a cleanly stopped disk owner during packaging.
func (a *App) checkApplianceState(c config.Config) error {
	status, err := a.vmEngine(c).State(context.Background())
	if err != nil {
		if _, statErr := os.Lstat(a.vmPaths(c).VMDir); os.IsNotExist(statErr) {
			return nil
		}
		return err
	}
	switch status.State {
	case "stopped", "running":
		return nil
	case "paused", "suspended", "broken", "unknown":
		return fail("RESOURCE_BUSY", "VM state "+status.State+" is not a clean shutdown; resume and shut down first", 4)
	default:
		return fail("RESOURCE_BUSY", "VM state "+status.State+" cannot be established", 4)
	}
}

// prepareWorkspace creates the native Blackburn paths and writes defaults only once.
func (a *App) prepareWorkspace(c config.Config) error {
	p := a.vmPaths(c)
	for _, dir := range []string{filepath.Join(p.ReimsDataDir, "vms"), p.RunDir, p.LogsDir, p.ShotsDir, p.BinDir, p.SrcDir, p.ReimsConfigDir} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
	}
	path := a.env("BLACKBURN_ENV", filepath.Join(p.ConfigDir, "env"))
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	sshHost := a.env("BLACKBURN_SSH_HOST", "blackburn")
	values := [][2]string{{"BLACKBURN_DATA_DIR", p.DataDir}, {"BLACKBURN_VM", p.VMName}, {"BLACKBURN_RUNTIME", p.Runtime}, {"BLACKBURN_RENDER_NODE", p.RenderNode}, {"BLACKBURN_CONTAINER_BIN", p.Docker}, {"BLACKBURN_CONTAINER", p.Container}, {"BLACKBURN_SSH_HOST", sshHost}}
	var b strings.Builder
	b.WriteString("# Blackburn workspace defaults. Existing files are never overwritten.\n")
	for _, value := range values {
		if strings.ContainsAny(value[1], "'\"$`\\;\n\r\x00") {
			return fmt.Errorf("%s must be a literal setting", value[0])
		}
		fmt.Fprintf(&b, "%s='%s'\n", value[0], value[1])
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if os.IsExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err = f.WriteString(b.String()); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return err
	}
	if err = f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return err
	}
	return f.Close()
}
