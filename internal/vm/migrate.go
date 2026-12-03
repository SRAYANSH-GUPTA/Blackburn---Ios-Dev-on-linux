package vm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"blackburn/internal/config"
	"github.com/pelletier/go-toml/v2"
)

type MigrateOptions struct {
	Home        string
	Source      string
	Destination string
	ConfigPath  string
	Env         []string
	DryRun      bool
	Copy        bool
	Force       bool
	Run         Runner
}
type MigrateResult struct {
	Source      string   `json:"source"`
	Destination string   `json:"destination"`
	VMs         []string `json:"vms"`
	Actions     []string `json:"actions"`
	DryRun      bool     `json:"dry_run"`
}

type fileSnapshot struct {
	path    string
	data    []byte
	mode    os.FileMode
	existed bool
}

type legacyVM struct {
	name   string
	srcDir string
	dstDir string
	toml   []byte
	mode   os.FileMode
}

type movedVM struct {
	vm     legacyVM
	backup string
	moved  bool
}

func envLookup(env []string, key string) string {
	prefix := key + "="
	for i := len(env) - 1; i >= 0; i-- {
		if strings.HasPrefix(env[i], prefix) {
			return strings.TrimPrefix(env[i], prefix)
		}
	}
	return ""
}

func Migrate(ctx context.Context, opts MigrateOptions) (MigrateResult, error) {
	home := opts.Home
	if home == "" {
		home = envLookup(opts.Env, "HOME")
	}
	if home == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return MigrateResult{}, err
		}
	}
	resolveEnv := append([]string{"HOME=" + home}, opts.Env...)
	defaultPaths := ResolvePathsFrom(config.Defaults(), resolveEnv)
	source := opts.Source
	if source == "" {
		dataHome := envLookup(opts.Env, "XDG_DATA_HOME")
		if !filepath.IsAbs(dataHome) {
			dataHome = filepath.Join(home, ".local", "share")
		}
		source = filepath.Join(dataHome, "macbox")
	}
	destination := opts.Destination
	if destination == "" {
		destination = defaultPaths.DataDir
	}
	result := MigrateResult{Source: source, Destination: destination, DryRun: opts.DryRun}
	sourceInfo, err := os.Lstat(source)
	if err != nil {
		return result, err
	}
	if !sourceInfo.IsDir() || sourceInfo.Mode()&os.ModeSymlink != 0 {
		return result, fmt.Errorf("legacy data path is not a real directory: %s", source)
	}
	newPaths := ResolvePathsFrom(config.Defaults(), append(append([]string(nil), resolveEnv...), "BLACKBURN_DATA_DIR="+destination))
	configPath := opts.ConfigPath
	if configPath == "" {
		configPath = envLookup(opts.Env, "BLACKBURN_CONFIG")
	}
	if configPath == "" {
		configPath = filepath.Join(newPaths.ConfigDir, "config.toml")
	}
	vms, err := discoverLegacyVMs(source, newPaths.ReimsDataDir)
	if err != nil {
		return result, err
	}
	if len(vms) == 0 {
		return result, errors.New("legacy data contains no vm.toml")
	}
	if err := legacyStopped(ctx, source, home, vms, opts.Run); err != nil {
		return result, err
	}
	for _, vm := range vms {
		result.VMs = append(result.VMs, vm.name)
		if info, err := os.Lstat(vm.dstDir); err == nil {
			nonEmpty := !info.IsDir() || info.Mode()&os.ModeSymlink != 0
			if !nonEmpty {
				entries, readErr := os.ReadDir(vm.dstDir)
				if readErr != nil {
					return result, readErr
				}
				nonEmpty = len(entries) > 0
			}
			if nonEmpty && !opts.Force {
				return result, fmt.Errorf("destination exists: %s (use force to retain it as a backup)", vm.dstDir)
			}
		} else if !os.IsNotExist(err) {
			return result, err
		}
	}
	port := sshPort(home)
	result.Actions = append(result.Actions,
		fmt.Sprintf("migrate %d VM(s) into %s", len(vms), filepath.Join(newPaths.ReimsDataDir, "vms")),
		"sanitize vm.toml and retain pre-migration backups",
		"register VMs in "+filepath.Join(newPaths.ReimsConfigDir, "vms.toml"),
		"copy SSH credentials and configure Host blackburn",
		"set local provider to blackburn",
	)
	if opts.DryRun {
		return result, nil
	}
	vmsRoot := filepath.Join(newPaths.ReimsDataDir, "vms")
	if err = os.MkdirAll(vmsRoot, 0700); err != nil {
		return result, err
	}

	transferred := make([]movedVM, 0, len(vms))
	rollbackTransferred := func() error {
		var rollbackErr error
		for i := len(transferred) - 1; i >= 0; i-- {
			item := transferred[i]
			if item.moved {
				if err := writeAtomic(filepath.Join(item.vm.dstDir, "vm.toml"), item.vm.toml, item.vm.mode); err != nil {
					rollbackErr = errors.Join(rollbackErr, err)
				} else {
					_ = os.Remove(filepath.Join(item.vm.dstDir, "vm.toml.pre-migrate"))
					if err := os.Rename(item.vm.dstDir, item.vm.srcDir); err != nil {
						rollbackErr = errors.Join(rollbackErr, err)
					}
				}
			} else {
				if err := os.RemoveAll(item.vm.dstDir); err != nil {
					rollbackErr = errors.Join(rollbackErr, err)
				}
			}
			if item.backup != "" {
				if err := os.Rename(item.backup, item.vm.dstDir); err != nil {
					rollbackErr = errors.Join(rollbackErr, err)
				}
			}
		}
		return rollbackErr
	}

	for _, item := range vms {
		stage, err := os.MkdirTemp(vmsRoot, ".import-"+item.name+"-")
		if err != nil {
			return result, errors.Join(err, rollbackTransferred())
		}
		_ = os.Remove(stage)
		moved := false
		if opts.Copy {
			err = copyTreeSparse(item.srcDir, stage)
		} else {
			err = os.Rename(item.srcDir, stage)
			moved = err == nil
			if isCrossDevice(err) {
				err = copyTreeSparse(item.srcDir, stage)
			}
		}
		if err != nil {
			_ = os.RemoveAll(stage)
			return result, errors.Join(err, rollbackTransferred())
		}
		if err = sanitizeVMConfig(filepath.Join(stage, "vm.toml"), item.name, port, newPaths.RunDir); err != nil {
			if moved {
				_ = writeAtomic(filepath.Join(stage, "vm.toml"), item.toml, item.mode)
				_ = os.Remove(filepath.Join(stage, "vm.toml.pre-migrate"))
				_ = os.Rename(stage, item.srcDir)
			} else {
				_ = os.RemoveAll(stage)
			}
			return result, errors.Join(err, rollbackTransferred())
		}
		var backup string
		if info, err := os.Lstat(item.dstDir); err == nil {
			entries, readErr := os.ReadDir(item.dstDir)
			if info.IsDir() && info.Mode()&os.ModeSymlink == 0 && readErr == nil && len(entries) == 0 {
				err = os.Remove(item.dstDir)
			} else {
				backup, err = unusedBackup(item.dstDir + ".pre-migrate")
				if err == nil {
					err = os.Rename(item.dstDir, backup)
				}
			}
			if err != nil {
				if moved {
					_ = writeAtomic(filepath.Join(stage, "vm.toml"), item.toml, item.mode)
					_ = os.Remove(filepath.Join(stage, "vm.toml.pre-migrate"))
					_ = os.Rename(stage, item.srcDir)
				} else {
					_ = os.RemoveAll(stage)
				}
				return result, errors.Join(err, rollbackTransferred())
			}
		}
		if err = os.Rename(stage, item.dstDir); err != nil {
			if backup != "" {
				_ = os.Rename(backup, item.dstDir)
			}
			if moved {
				_ = writeAtomic(filepath.Join(stage, "vm.toml"), item.toml, item.mode)
				_ = os.Remove(filepath.Join(stage, "vm.toml.pre-migrate"))
				_ = os.Rename(stage, item.srcDir)
			} else {
				_ = os.RemoveAll(stage)
			}
			return result, errors.Join(err, rollbackTransferred())
		}
		transferred = append(transferred, movedVM{vm: item, backup: backup, moved: moved})
	}

	rollbackFiles := []fileSnapshot{}
	rollbackAll := func(cause error) error {
		var rollbackErr error
		for i := len(rollbackFiles) - 1; i >= 0; i-- {
			if err := restoreFile(rollbackFiles[i]); err != nil {
				rollbackErr = errors.Join(rollbackErr, err)
			}
		}
		if err := rollbackTransferred(); err != nil {
			rollbackErr = errors.Join(rollbackErr, err)
		}
		if rollbackErr != nil {
			return errors.Join(cause, fmt.Errorf("migration rollback failed: %w", rollbackErr))
		}
		return cause
	}

	if err = snapshotFile(&rollbackFiles, configPath); err == nil {
		c, e := config.Load(configPath)
		if e == nil {
			ep := c.Endpoints["local"]
			ep.Provider = "blackburn"
			ep.SSH = "blackburn"
			if ep.Architecture == "" {
				ep.Architecture = "x86_64"
			}
			c.Endpoints["local"] = ep
			if destination != defaultPaths.DataDir || envLookup(opts.Env, "BLACKBURN_DATA_DIR") != "" {
				c.DataDir = destination
			}
			e = config.Save(configPath, c)
		}
		err = e
	}
	if err == nil {
		registry := filepath.Join(newPaths.ReimsConfigDir, "vms.toml")
		err = snapshotFile(&rollbackFiles, registry)
		if err == nil {
			err = registerMigrated(newPaths, vms)
		}
	}
	if err == nil {
		err = copySSHCredentials(home, opts.Run, &rollbackFiles)
	}
	if err == nil {
		err = writeSSHConfig(home, port, &rollbackFiles)
	}
	if err != nil {
		return result, rollbackAll(err)
	}
	for _, item := range transferred {
		if !item.moved && !opts.Copy {
			// Cross-device copy succeeded and everything committed; remove the old VM directory only.
			if err = os.RemoveAll(item.vm.srcDir); err != nil {
				return result, fmt.Errorf("migration committed but could not remove legacy VM %s: %w", item.vm.srcDir, err)
			}
		}
	}
	return result, nil
}

func discoverLegacyVMs(source, reimsDataDir string) ([]legacyVM, error) {
	var patterns []string
	if _, err := os.Stat(filepath.Join(source, "vm.toml")); err == nil {
		patterns = append(patterns, filepath.Join(source, "vm.toml"))
	} else {
		for _, glob := range []string{
			filepath.Join(source, "home", ".local", "share", "reims-ctl", "vms", "*", "vm.toml"),
			filepath.Join(source, "vms", "*", "vm.toml"),
		} {
			matches, err := filepath.Glob(glob)
			if err != nil {
				return nil, err
			}
			patterns = append(patterns, matches...)
		}
	}
	sort.Strings(patterns)
	seen := map[string]bool{}
	vms := make([]legacyVM, 0, len(patterns))
	for _, path := range patterns {
		srcDir := filepath.Dir(path)
		name := filepath.Base(srcDir)
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("VM config is not a regular file: %s", path)
		}
		var doc map[string]any
		if err := toml.Unmarshal(b, &doc); err == nil {
			if n, ok := doc["name"].(string); ok && validVMName(n) {
				name = n
			}
		}
		if !validVMName(name) {
			return nil, fmt.Errorf("invalid VM name %q from %s", name, path)
		}
		if seen[name] {
			return nil, fmt.Errorf("duplicate legacy VM name %q", name)
		}
		seen[name] = true
		vms = append(vms, legacyVM{
			name:   name,
			srcDir: srcDir,
			dstDir: filepath.Join(reimsDataDir, "vms", name),
			toml:   b,
			mode:   info.Mode().Perm(),
		})
	}
	return vms, nil
}

func isExecNotFound(err error) bool {
	if errors.Is(err, exec.ErrNotFound) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "executable file not found") || strings.Contains(msg, "no such file or directory")
}

func qmpSocketActive(path string) bool {
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSocket == 0 {
		return false
	}
	conn, err := net.DialTimeout("unix", path, 250*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func qemuProcessRunningFor(vmDir string) int {
	if vmDir == "" {
		return 0
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 {
			continue
		}
		cmdline, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "cmdline"))
		if err != nil || len(cmdline) == 0 {
			continue
		}
		args := strings.Split(string(bytes.TrimRight(cmdline, "\x00")), "\x00")
		if len(args) == 0 || !strings.Contains(filepath.Base(args[0]), "qemu") {
			continue
		}
		joined := strings.Join(args, " ")
		if strings.Contains(joined, vmDir) {
			return pid
		}
	}
	return 0
}

func legacyStopped(ctx context.Context, source, home string, vms []legacyVM, run Runner) error {
	dataDir := source
	configDir := filepath.Join(home, ".config", "macbox")
	if nestedData := filepath.Join(source, "home", ".local", "share", "reims-ctl"); isDir(nestedData) {
		dataDir = nestedData
	}
	if nestedConfig := filepath.Join(source, "home", ".config", "reims-ctl"); isDir(nestedConfig) {
		configDir = nestedConfig
	}
	out, err := execute(ctx, run, []string{"reims-ctl", "list", "--json"}, []string{"REIMS_CTL_DATA_DIR=" + dataDir, "REIMS_CTL_CONFIG_DIR=" + configDir})
	if err == nil {
		var rows []struct {
			State string `json:"state"`
			Name  string `json:"name"`
		}
		if jsonErr := json.Unmarshal([]byte(out), &rows); jsonErr != nil {
			return fmt.Errorf("legacy VM status probe returned malformed JSON: %w", jsonErr)
		}
		for _, row := range rows {
			if row.State != "stopped" {
				state := row.State
				if state == "" {
					state = "unknown"
				}
				return fmt.Errorf("legacy VM %q is %s; stop it before migration", row.Name, state)
			}
		}
	} else if !isExecNotFound(err) {
		return fmt.Errorf("legacy VM status probe failed: %w", err)
	}
	for _, vm := range vms {
		pidPath := filepath.Join(vm.srcDir, "qemu.pid")
		b, e := os.ReadFile(pidPath)
		if e == nil {
			pid, convErr := strconv.Atoi(strings.TrimSpace(string(b)))
			if convErr != nil || pid <= 0 {
				return fmt.Errorf("malformed legacy QEMU PID file %s; cannot verify VM is stopped", pidPath)
			}
			if killErr := syscall.Kill(pid, 0); killErr == nil || errors.Is(killErr, syscall.EPERM) {
				return fmt.Errorf("legacy QEMU PID %d is still alive; stop it before migration", pid)
			}
		} else if !os.IsNotExist(e) {
			return e
		}
		for _, sock := range []string{
			filepath.Join(vm.srcDir, vm.name+".qmp"),
			filepath.Join(vm.srcDir, "qemu.qmp"),
			filepath.Join(source, "run", vm.name+".qmp"),
			filepath.Join(source, "home", ".local", "share", "reims-ctl", "run", vm.name+".qmp"),
			filepath.Join(source, "home", ".local", "share", "macbox", "run", vm.name+".qmp"),
		} {
			if qmpSocketActive(sock) {
				return fmt.Errorf("legacy QMP socket %s is active; stop the VM before migration", sock)
			}
		}
		if pid := qemuProcessRunningFor(vm.srcDir); pid > 0 {
			return fmt.Errorf("legacy QEMU process PID %d is running for %s; stop it before migration", pid, vm.srcDir)
		}
	}
	return nil
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func sanitizeVMConfig(path, vmName string, defaultPort int, runDir string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var root map[string]any
	if err = toml.Unmarshal(b, &root); err != nil {
		return err
	}
	delete(root, "video_acceleration")
	if display, ok := root["display"].(map[string]any); ok {
		delete(display, "hidpi")
		delete(display, "refresh")
	}
	extra := table(root, "extra_env")
	for k, v := range extra {
		value, _ := v.(string)
		if k == "SDL_VIDEO_DRIVER" || strings.Contains(value, "/tmp/host-wayland") || strings.Contains(value, "/tmp/xdg") {
			delete(extra, k)
		}
	}
	if name, ok := root["name"].(string); ok && validVMName(name) {
		vmName = name
	}
	extra["REIMS_VGPU_CLOSE_POLICY"] = "detach"
	extra["REIMS_VGPU_VIEW_STATE"] = filepath.Join(runDir, vmName, "view-state")
	args, ok := stringArgs(root["extra_args"])
	if ok {
		kept := make([]any, 0, len(args))
		removed := map[int]bool{}
		for i := 0; i+1 < len(args); i++ {
			if args[i] != "-netdev" {
				continue
			}
			var netdev map[string]any
			if json.Unmarshal([]byte(args[i+1]), &netdev) != nil || netdev["type"] != "passt" {
				continue
			}
			device := -1
			for j := i + 2; j+1 < len(args); j++ {
				if args[j] == "-device" && strings.HasPrefix(args[j+1], "virtio-net-pci") {
					device = j
					break
				}
			}
			if device < 0 {
				continue
			}
			removed[i] = true
			removed[i+1] = true
			removed[device] = true
			removed[device+1] = true
			i = device + 1
		}
		if len(removed) > 0 {
			for i, arg := range args {
				if !removed[i] {
					kept = append(kept, arg)
				}
			}
			root["extra_args"] = kept
			network := table(root, "network")
			network["enabled"] = true
			network["ssh_port"] = defaultPort
		}
	}
	backup := path + ".pre-migrate"
	if _, err = os.Stat(backup); os.IsNotExist(err) {
		if err = writeAtomic(backup, b, 0600); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	updated, err := toml.Marshal(root)
	if err != nil {
		return err
	}
	return writeAtomic(path, updated, 0600)
}

func stringArgs(value any) ([]string, bool) {
	switch args := value.(type) {
	case []string:
		return args, true
	case []any:
		out := make([]string, 0, len(args))
		for _, v := range args {
			s, ok := v.(string)
			if !ok {
				return nil, false
			}
			out = append(out, s)
		}
		return out, true
	default:
		return nil, false
	}
}

func sshPort(home string) int {
	b, _ := os.ReadFile(filepath.Join(home, ".ssh", "config"))
	in := false
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) > 0 && strings.EqualFold(f[0], "Host") {
			in = false
			for _, host := range f[1:] {
				if host == "macbox" {
					in = true
				}
			}
			continue
		}
		if in && len(f) > 1 && strings.EqualFold(f[0], "Port") {
			if n, e := strconv.Atoi(f[1]); e == nil && n > 0 && n < 65536 {
				return n
			}
		}
	}
	return 2226
}

func registerMigrated(p Paths, vms []legacyVM) error {
	path := filepath.Join(p.ReimsConfigDir, "vms.toml")
	var root map[string]any
	if b, err := os.ReadFile(path); err == nil {
		if err = toml.Unmarshal(b, &root); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if root == nil {
		root = map[string]any{}
	}
	rows, _ := root["vm"].([]any)
	for _, vm := range vms {
		entry := map[string]any{"name": vm.name, "dir": vm.dstDir}
		found := false
		for _, raw := range rows {
			if m, ok := raw.(map[string]any); ok && m["name"] == vm.name {
				m["dir"] = vm.dstDir
				found = true
			}
		}
		if !found {
			rows = append(rows, entry)
		}
	}
	root["vm"] = rows
	b, err := toml.Marshal(root)
	if err != nil {
		return err
	}
	return writeAtomic(path, b, 0600)
}

func copySSHCredentials(home string, run Runner, snapshots *[]fileSnapshot) error {
	sshDir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(sshDir, 0700); err != nil {
		return err
	}
	for _, pair := range [][2]string{{"macbox_ed25519", "blackburn_ed25519"}, {"macbox_ed25519.pub", "blackburn_ed25519.pub"}, {"known_hosts_macbox", "known_hosts_blackburn"}} {
		src, dst := filepath.Join(sshDir, pair[0]), filepath.Join(sshDir, pair[1])
		srcInfo, err := os.Lstat(src)
		if os.IsNotExist(err) {
			continue
		} else if err != nil {
			return err
		}
		if srcInfo.Mode()&os.ModeSymlink != 0 || !srcInfo.Mode().IsRegular() {
			return fmt.Errorf("SSH source is not a regular file: %s", src)
		}
		if _, err := os.Lstat(dst); err == nil {
			return fmt.Errorf("SSH destination exists: %s", dst)
		} else if !os.IsNotExist(err) {
			return err
		}
		if err := snapshotFile(snapshots, dst); err != nil {
			return err
		}
		data, err := os.ReadFile(src)
		if err != nil {
			return err
		}
		if err := writeAtomic(dst, data, 0600); err != nil {
			return err
		}
	}
	for _, path := range []string{filepath.Join(sshDir, "blackburn_ed25519"), filepath.Join(sshDir, "blackburn_ed25519.pub")} {
		if err := snapshotFile(snapshots, path); err != nil {
			return err
		}
	}
	return ensureSSHKey(filepath.Join(sshDir, "blackburn_ed25519"), run)
}

func writeSSHConfig(home string, port int, snapshots *[]fileSnapshot) error {
	path := filepath.Join(home, ".ssh", "config")
	if snapshots != nil {
		if err := snapshotFile(snapshots, path); err != nil {
			return err
		}
	}
	b, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	lines := strings.Split(string(b), "\n")
	kept := make([]string, 0, len(lines))
	for i := 0; i < len(lines); {
		f := strings.Fields(strings.TrimSpace(lines[i]))
		if len(f) > 0 && strings.EqualFold(f[0], "Host") {
			match := false
			for _, h := range f[1:] {
				match = match || h == "blackburn"
			}
			if match {
				i++
				for i < len(lines) {
					nf := strings.Fields(strings.TrimSpace(lines[i]))
					if len(nf) > 0 && strings.EqualFold(nf[0], "Host") {
						break
					}
					i++
				}
				continue
			}
		}
		kept = append(kept, lines[i])
		i++
	}
	text := strings.TrimRight(strings.Join(kept, "\n"), "\n")
	if text != "" {
		text += "\n\n"
	}
	text += fmt.Sprintf("Host blackburn\n  HostName 127.0.0.1\n  Port %d\n  User maac\n  IdentityFile ~/.ssh/blackburn_ed25519\n  IdentitiesOnly yes\n  UserKnownHostsFile ~/.ssh/known_hosts_blackburn\n", port)
	if err = writeAtomic(path, []byte(text), 0600); err != nil {
		return err
	}
	return os.Chmod(path, 0600)
}

func snapshotFile(snapshots *[]fileSnapshot, path string) error {
	if *snapshots == nil {
		*snapshots = []fileSnapshot{}
	}
	for _, s := range *snapshots {
		if s.path == path {
			return nil
		}
	}
	data, err := os.ReadFile(path)
	if err == nil {
		st, e := os.Stat(path)
		if e != nil {
			return e
		}
		*snapshots = append(*snapshots, fileSnapshot{path: path, data: data, mode: st.Mode().Perm(), existed: true})
		return nil
	}
	if !os.IsNotExist(err) {
		return err
	}
	*snapshots = append(*snapshots, fileSnapshot{path: path})
	return nil
}
func restoreFile(s fileSnapshot) error {
	if s.existed {
		return writeAtomic(s.path, s.data, s.mode)
	}
	err := os.Remove(s.path)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
func isCrossDevice(err error) bool {
	var link *os.LinkError
	return errors.As(err, &link) && errors.Is(link.Err, syscall.EXDEV)
}

func unusedBackup(path string) (string, error) {
	for i := 0; ; i++ {
		candidate := path
		if i > 0 {
			candidate = fmt.Sprintf("%s-%d-%d", path, os.Getpid(), i)
		}
		if _, err := os.Lstat(candidate); os.IsNotExist(err) {
			return candidate, nil
		} else if err != nil {
			return "", err
		}
	}
}

func copyTreeSparse(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			link, e := os.Readlink(path)
			if e != nil {
				return e
			}
			if e = os.MkdirAll(filepath.Dir(target), 0700); e != nil {
				return e
			}
			return os.Symlink(link, target)
		}
		if d.IsDir() {
			return os.MkdirAll(target, info.Mode().Perm())
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("unsupported file type in migration: %s", path)
		}
		return copySparseFile(path, target, info.Mode().Perm())
	})
}

func copySparseFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_RDWR, mode)
	if err != nil {
		return err
	}
	defer out.Close()
	if err = out.Truncate(st.Size()); err != nil {
		return err
	}
	const (
		seekData = 3
		seekHole = 4
	)
	for offset := int64(0); offset < st.Size(); {
		data, e := syscall.Seek(int(in.Fd()), offset, seekData)
		if e != nil {
			if errors.Is(e, syscall.ENXIO) {
				break
			}
			if errors.Is(e, syscall.EINVAL) || errors.Is(e, syscall.ENOTSUP) {
				if err = out.Truncate(0); err != nil {
					return err
				}
				if _, err = in.Seek(0, io.SeekStart); err != nil {
					return err
				}
				if _, err = out.Seek(0, io.SeekStart); err != nil {
					return err
				}
				_, err = io.Copy(out, in)
				return err
			}
			return e
		}
		hole, e := syscall.Seek(int(in.Fd()), data, seekHole)
		if e != nil {
			return e
		}
		if hole > st.Size() {
			hole = st.Size()
		}
		if _, err = out.Seek(data, io.SeekStart); err != nil {
			return err
		}
		if _, err = io.Copy(out, io.NewSectionReader(in, data, hole-data)); err != nil {
			return err
		}
		offset = hole
	}
	return out.Sync()
}
