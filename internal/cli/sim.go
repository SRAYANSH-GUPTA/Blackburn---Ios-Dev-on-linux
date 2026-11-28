package cli

import (
	"context"
	"debug/macho"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
)

func (a *App) macsimStateDir(s *Session) string {
	if state := a.env("MAC_SIM_STATE_DIR", ""); state != "" {
		return state
	}
	if s.Endpoint.Provider == "remote-mac" {
		return filepath.Join(a.StateDir, "sim", s.Profile.Endpoint)
	}
	base := a.env("XDG_STATE_HOME", "")
	if base == "" {
		base = filepath.Join(a.env("HOME", os.Getenv("HOME")), ".local", "state")
	}
	state := filepath.Join(base, "macbox", "mac-sim")
	if host := s.Endpoint.SSH; host != "" && host != "macbox" {
		state += "-" + regexp.MustCompile(`[^A-Za-z0-9._-]+`).ReplaceAllString(host, "-")
	}
	return state
}
func (a *App) hasLocalSimClaims(s *Session) bool {
	files, _ := filepath.Glob(filepath.Join(a.macsimStateDir(s), "claims", "*"))
	return len(files) > 0
}
func (a *App) clearLocalSimClaims(s *Session) error {
	state := a.macsimStateDir(s)
	if err := os.MkdirAll(state, 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(state, "pool.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	for _, pattern := range []string{"claims/*", "holders/*", "*/app", "*/idle-shutdown"} {
		files, err := filepath.Glob(filepath.Join(state, pattern))
		if err != nil {
			return err
		}
		for _, path := range files {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	return nil
}
func (a *App) registerSimHolder(s *Session, udid string) func() {
	dir := filepath.Join(a.macsimStateDir(s), "holders")
	if udid == "" || strings.ContainsAny(udid, "/\\\x00") {
		return func() {}
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		fmt.Fprintln(a.Err, err)
		return func() {}
	}
	path := filepath.Join(dir, strings.ToUpper(udid)+"."+strconv.Itoa(os.Getpid()))
	if err := os.WriteFile(path, nil, 0600); err != nil {
		fmt.Fprintln(a.Err, err)
	}
	return func() { _ = os.Remove(path) }
}

var simulatorIdentifier = regexp.MustCompile(`^(?:[A-Fa-f0-9]{8}-[A-Fa-f0-9]{4}-[A-Fa-f0-9]{4}-[A-Fa-f0-9]{4}-[A-Fa-f0-9]{12}|[A-Za-z0-9]+(?:-[A-Za-z0-9]+)+)$`)

func extractValidUDID(out string) string {
	lines := strings.Split(out, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if strings.HasPrefix(line, "up: ") {
			fields := strings.Fields(line)
			if len(fields) == 4 && simulatorIdentifier.MatchString(fields[3]) {
				return fields[3]
			}
		}
	}
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if strings.HasPrefix(line, "Warning:") || strings.HasPrefix(line, "mac-sim:") || strings.HasPrefix(line, "T3 Code:") || strings.HasPrefix(line, "Pseudo-terminal") {
			continue
		}
		if simulatorIdentifier.MatchString(line) {
			return line
		}
	}
	return ""
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }
func (a *App) macsim(s *Session, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), a.Timeout)
	defer cancel()
	return a.macsimContext(ctx, s, args...)
}
func (a *App) macsimContext(ctx context.Context, s *Session, args ...string) (string, error) {
	return a.macsimContextFor(ctx, s, "", args...)
}
func (a *App) macsimContextFor(ctx context.Context, s *Session, dir string, args ...string) (string, error) {
	state := a.macsimStateDir(s)
	env := append(append([]string{}, a.Env...), "MAC_SIM_HOST="+s.Endpoint.SSH, "MACBOX_SSH_HOST="+s.Endpoint.SSH, "MAC_SIM_STATE_DIR="+state)
	if s.Endpoint.Provider == "remote-mac" || s.Profile.Presentation != "none" {
		env = append(env, "MAC_SIM_KEEP_SIMULATOR_APP=1")
	}
	if dev := s.DeviceFor(dir); dev != "" {
		env = append(env, "MAC_SIM_DEVICE="+dev)
	}
	return a.Run(ctx, append([]string{filepath.Join(a.Root, "macbox/sims/bin/mac-sim")}, args...), env)
}
func (a *App) sim(s *Session, args []string) error {
	return a.simContext(context.Background(), s, args)
}
func (a *App) simContext(ctx context.Context, s *Session, args []string) error {
	return a.simFor(ctx, s, args, "")
}
func (a *App) simFor(ctx context.Context, s *Session, args []string, dir string) error {
	ctx, cancel := context.WithTimeout(ctx, a.Timeout)
	defer cancel()
	if len(args) > 0 {
		switch args[0] {
		case "open", "push", "privacy", "location", "ui", "statusbar", "addmedia", "cert", "container", "defaults", "pbcopy", "pbpaste", "screenshots":
			return a.simPower(s, args)
		case "stream":
			return a.simStream(s, args[1:])
		case "touch", "tap", "key", "text":
			return a.simInteractive(s, args)
		}
	}
	if len(args) == 0 {
		return fail("INVALID_ARGUMENT", "usage: sim up|shot PATH|install APP|run BUNDLE|status|down", 2)
	}
	op := args[0]
	args = args[1:]
	if op == "shot" && len(args) == 1 && strings.HasPrefix(args[0], "--output=") {
		args[0] = strings.TrimPrefix(args[0], "--output=")
	}
	n := 0
	switch op {
	case "up", "status", "down":
	case "shot", "install", "run":
		n = 1
	default:
		return fail("INVALID_ARGUMENT", "unknown simulator command "+op, 2)
	}
	if len(args) != n || (n == 1 && (args[0] == "" || strings.HasPrefix(args[0], "-"))) {
		return fail("INVALID_ARGUMENT", "invalid arguments for sim "+op, 2)
	}
	if s.Endpoint.Provider == "direct-ios" {
		return fail("CAPABILITY_UNSUPPORTED", "direct iOS provider unavailable", 3)
	}
	if op == "install" {
		arch := s.Endpoint.Architecture
		if arch == "auto" {
			out, e := a.ssh(s.Endpoint, "uname -m")
			if e != nil {
				return e
			}
			arch = strings.TrimSpace(out)
		}
		if e := ValidateApp(args[0], arch); e != nil {
			return fail("INCOMPATIBLE_ARCH", e.Error(), 2)
		}
	}
	if op != "status" && op != "down" {
		if e := a.prewarmContext(ctx, s.Endpoint); e != nil {
			return e
		}
	}
	var out string
	var e error
	switch op {
	case "up":
		hadDevice := s.DeviceFor(dir) != ""
		before := *s
		before.ProjectDevices = nil
		if s.ProjectDevices != nil {
			before.ProjectDevices = map[string]string{}
			for k, v := range s.ProjectDevices {
				before.ProjectDevices[k] = v
			}
		}
		rollback := func() {
			if hadDevice {
				return
			}
			rollbackCtx, cancel := context.WithTimeout(context.Background(), a.Timeout)
			defer cancel()
			_, _ = a.macsimContextFor(rollbackCtx, s, dir, "down")
			*s = before
		}
		out, e = a.macsimContextFor(ctx, s, dir, "up")
		if e == nil {
			device := extractValidUDID(out)
			if device == "" {
				raw, err := a.macsimContextFor(ctx, s, dir, "udid")
				if err != nil {
					rollback()
					return err
				}
				device = extractValidUDID(raw)
			}
			if device == "" {
				rollback()
				return errors.New("mac-sim returned an invalid UDID")
			}
			s.SetDeviceFor(dir, device)
			if s.Endpoint.Provider == "macbox" && s.Profile.Presentation != "none" {
				if _, err := a.sshContext(ctx, s.Endpoint, "open -a Simulator --args -CurrentDeviceUDID "+quote(device)); err != nil {
					rollback()
					return err
				}
			}
			s.Stage = "SIM_READY"
			if e = a.save(*s); e != nil {
				rollback()
				return e
			}
			fmt.Fprintln(a.Out, device)
		}
	case "run":
		device, err := a.macsimContextFor(ctx, s, dir, "udid")
		if err != nil {
			return err
		}
		device = strings.TrimSpace(device)
		if device == "" {
			return errors.New("no leased simulator")
		}
		out, e = a.ssh(s.Endpoint, "xcrun simctl launch "+quote(device)+" "+quote(args[0]))
	case "status":
		out, e = a.macsimContextFor(ctx, s, dir, "status")
	case "down":
		out, e = a.macsimContextFor(ctx, s, dir, "down")
		if e == nil {
			s.ClearDeviceFor(dir)
			if len(s.ProjectDevices) == 0 {
				s.Stage = "PREWARMED"
			}
			e = a.save(*s)
		}
	default:
		out, e = a.macsimContextFor(ctx, s, dir, append([]string{op}, args...)...)
	}
	if op != "up" {
		fmt.Fprint(a.Out, out)
	} else {
		fmt.Fprint(a.Err, out)
	}
	return e
}

// ValidateApp verifies every Mach-O payload's CPU and simulator platform before staging.
func ValidateApp(path, arch string) error {
	info, e := os.Stat(path)
	if e != nil {
		return e
	}
	if !info.IsDir() || !strings.HasSuffix(path, ".app") {
		return errors.New("expected a local .app bundle")
	}
	count := 0
	e = filepath.WalkDir(path, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if len(b) < 4 {
			return nil
		}
		magic := binary.BigEndian.Uint32(b[:4])
		if magic != 0xcffaedfe && magic != 0xfeedfacf && magic != 0xcafebabe && magic != 0xbebafeca {
			return nil
		}
		count++
		f, err := macho.Open(p)
		if err == nil {
			defer f.Close()
			return checkMachO(f, arch, p)
		}
		fat, err := macho.OpenFat(p)
		if err != nil {
			return err
		}
		defer fat.Close()
		for _, slice := range fat.Arches {
			if cpuMatches(slice.Cpu, arch) {
				return checkMachO(slice.File, arch, p)
			}
		}
		return fmt.Errorf("%s lacks %s slice", p, arch)
	})
	if e != nil {
		return e
	}
	if count == 0 {
		return errors.New("bundle contains no Mach-O payloads")
	}
	return nil
}
func cpuMatches(cpu macho.Cpu, arch string) bool {
	return arch == "x86_64" && cpu == macho.CpuAmd64 || arch == "arm64" && cpu == macho.CpuArm64
}
func checkMachO(f *macho.File, arch, path string) error {
	if !cpuMatches(f.Cpu, arch) {
		return fmt.Errorf("%s: CPU %s incompatible with %s", path, f.Cpu, arch)
	}
	for _, l := range f.Loads {
		b := l.Raw()
		if len(b) >= 12 && f.ByteOrder.Uint32(b[:4]) == 0x32 {
			if f.ByteOrder.Uint32(b[8:12]) != 7 {
				return fmt.Errorf("%s is not an iOS Simulator artifact", path)
			}
			return nil
		}
		if len(b) >= 16 && f.ByteOrder.Uint32(b[:4]) == 0x25 && arch == "x86_64" {
			return nil
		}
	}
	return fmt.Errorf("%s has no supported simulator platform command", path)
}
