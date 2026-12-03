package vm

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type BuildRunner func(context.Context, string, []string, []string) (string, error)
type BuildOptions struct {
	Upstream       bool
	ContainerImage bool
	RepoRoot       string
	Runner         BuildRunner
}

type qemuPatch struct {
	path, name string
	contents   []byte
}

func Build(ctx context.Context, p Paths, opts BuildOptions) error {
	if err := p.ensure(); err != nil {
		return err
	}
	root := opts.RepoRoot
	if root == "" {
		root, _ = os.Getwd()
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	patched := !opts.Upstream
	patches, err := loadQEMUPatches(root, patched)
	if err != nil {
		return err
	}
	configureFlags := []string{"--prefix=/reims-ctl-qemu", "--target-list=x86_64-softmmu", "--enable-kvm", "--disable-sdl", "--enable-gtk", "--enable-slirp", "--enable-libusb", "--disable-spice", "--enable-gnutls", "--enable-reims-vgpu", "--disable-docs", "--disable-tests", "--disable-werror"}
	buildID := qemuBuildID(patches, configureFlags, opts.Upstream)
	installed := filepath.Join(p.ReimsDataDir, "qemu", buildID)
	existingInstall := false
	if _, statErr := os.Lstat(installed); statErr == nil {
		if !validQEMUInstall(installed, patched) {
			return fmt.Errorf("existing QEMU build is incomplete or incompatible: %s", installed)
		}
		existingInstall = true
	} else if !os.IsNotExist(statErr) {
		return statErr
	}
	ctlBin, utilBin := filepath.Join(p.BinDir, "reims-ctl"), filepath.Join(p.BinDir, "reims-util")
	if existingInstall && executableFile(ctlBin) && executableFile(utilBin) {
		if err = replaceSymlink(installed, filepath.Join(p.ReimsDataDir, "qemu", "current")); err != nil {
			return err
		}
		if err = pruneQEMUBuilds(p, installed); err != nil {
			return err
		}
		if opts.ContainerImage {
			return BuildContainer(ctx, p, opts.Runner, root)
		}
		return nil
	}
	source := filepath.Join(p.SrcDir, "reims-vgpu")
	if _, err := os.Stat(filepath.Join(source, ".git")); os.IsNotExist(err) {
		if err := os.MkdirAll(source, 0700); err != nil {
			return err
		}
		if _, err := buildRun(ctx, opts, source, []string{"git", "init"}, nil); err != nil {
			return err
		}
		if _, err := buildRun(ctx, opts, source, []string{"git", "remote", "add", "origin", ReimsVGPURepo}, nil); err != nil {
			return err
		}
	}
	if _, err := buildRun(ctx, opts, source, []string{"git", "fetch", "--depth", "1", "origin", ReimsVGPUCommit}, nil); err != nil {
		return err
	}
	if _, err := buildRun(ctx, opts, source, []string{"git", "checkout", "--detach", ReimsVGPUCommit}, nil); err != nil {
		return err
	}
	if _, err := buildRun(ctx, opts, source, []string{"git", "reset", "--hard", ReimsVGPUCommit}, nil); err != nil {
		return err
	}
	if _, err := buildRun(ctx, opts, source, []string{"git", "submodule", "update", "--init", "--depth", "1", "vendor/qemu"}, nil); err != nil {
		return err
	}
	out, err := buildRun(ctx, opts, source, []string{"git", "-C", "vendor/qemu", "rev-parse", "HEAD"}, nil)
	if err != nil {
		return err
	}
	if strings.TrimSpace(out) != QEMUCommit {
		return fmt.Errorf("vendor/qemu commit %s, want %s", strings.TrimSpace(out), QEMUCommit)
	}
	if patched {
		for _, patch := range patches {
			if _, err = buildRun(ctx, opts, source, []string{"git", "apply", "--check", patch.path}, nil); err != nil {
				return err
			}
			if _, err = buildRun(ctx, opts, source, []string{"git", "apply", patch.path}, nil); err != nil {
				return err
			}
		}
	}
	channel, err := rustChannel(filepath.Join(source, "rust-toolchain.toml"))
	if err != nil {
		return err
	}
	dist := filepath.Join(p.ReimsDataDir, "dist-vulkan")
	target := filepath.Join(p.ReimsDataDir, "target")
	cargoEnv := []string{"CARGO_TARGET_DIR=" + target, "RUSTUP_TOOLCHAIN=" + channel}
	if _, err = buildRun(ctx, opts, source, []string{"cargo", "xtask", "dist", "--platform", "vulkan", "--out", dist}, cargoEnv); err != nil {
		return err
	}
	libPC := filepath.Join(dist, "lib", "pkgconfig")
	build := filepath.Join(p.ReimsDataDir, "qemu-build-linux-x86_64")
	stage := filepath.Join(p.ReimsDataDir, "qemu-stage")
	if err = os.MkdirAll(build, 0700); err != nil {
		return err
	}
	if err = os.RemoveAll(stage); err != nil {
		return err
	}
	if err = os.MkdirAll(stage, 0700); err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	configure := append([]string{filepath.Join(source, "vendor", "qemu", "configure")}, configureFlags...)
	if _, err = buildRun(ctx, opts, build, configure, append(cargoEnv, "PKG_CONFIG_PATH="+libPC)); err != nil {
		return err
	}
	if _, err = buildRun(ctx, opts, build, []string{"ninja", "-C", build}, cargoEnv); err != nil {
		return err
	}
	if _, err = buildRun(ctx, opts, build, []string{"ninja", "-C", build, "install"}, append(cargoEnv, "DESTDIR="+stage)); err != nil {
		return err
	}
	prefix := filepath.Join(stage, "reims-ctl-qemu")
	if _, err = os.Stat(prefix); err != nil {
		return fmt.Errorf("QEMU install prefix missing: %w", err)
	}
	if err = copyFile(filepath.Join(dist, "bin", "reims-vgpu-compile"), filepath.Join(prefix, "bin", "reims-vgpu-compile"), 0755); err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(installed), 0700); err != nil {
		return err
	}
	if !existingInstall {
		installStage := installed + ".staging"
		if _, err = os.Lstat(installed); err == nil {
			return fmt.Errorf("QEMU build already exists: %s", installed)
		} else if !os.IsNotExist(err) {
			return err
		}
		if _, err = os.Lstat(installStage); err == nil {
			return fmt.Errorf("QEMU build staging path already exists: %s", installStage)
		} else if !os.IsNotExist(err) {
			return err
		}
		if err = copyTree(prefix, installStage); err != nil {
			_ = os.RemoveAll(installStage)
			return err
		}
		if patched {
			if err = writeAtomic(filepath.Join(installStage, ".blackburn-capabilities"), []byte("detach-v1\n"), 0600); err != nil {
				_ = os.RemoveAll(installStage)
				return err
			}
		}
		if err = os.Rename(installStage, installed); err != nil {
			_ = os.RemoveAll(installStage)
			return err
		}
	}
	if err = replaceSymlink(installed, filepath.Join(p.ReimsDataDir, "qemu", "current")); err != nil {
		return err
	}
	if !executableFile(ctlBin) {
		if _, err = buildRun(ctx, opts, source, []string{"cargo", "install", "--locked", "--force", "--quiet", "--path", filepath.Join(source, "crates", "reims-ctl"), "--root", p.DataDir}, cargoEnv); err != nil {
			return err
		}
	}
	if !executableFile(utilBin) {
		if _, err = buildRun(ctx, opts, source, []string{"cargo", "install", "--locked", "--force", "--quiet", "--root", p.DataDir, "--git", ReimsUtilRepo, "--rev", ReimsUtilCommit, "reims-util"}, cargoEnv); err != nil {
			return err
		}
	}
	if !executableFile(ctlBin) || !executableFile(utilBin) {
		return fmt.Errorf("reims-ctl and reims-util must be executable in %s", p.BinDir)
	}
	if err = pruneQEMUBuilds(p, installed); err != nil {
		return err
	}
	if opts.ContainerImage {
		return BuildContainer(ctx, p, opts.Runner, root)
	}
	return nil
}

func loadQEMUPatches(root string, patched bool) ([]qemuPatch, error) {
	if !patched {
		return nil, nil
	}
	patchDir := filepath.Join(root, "runtime", "patches", "reims-vgpu")
	paths, err := filepath.Glob(filepath.Join(patchDir, "*.patch"))
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("no Reims runtime patches found in %s", patchDir)
	}
	sort.Slice(paths, func(i, j int) bool { return filepath.Base(paths[i]) < filepath.Base(paths[j]) })
	patches := make([]qemuPatch, 0, len(paths))
	for _, path := range paths {
		contents, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		patches = append(patches, qemuPatch{path: path, name: filepath.Base(path), contents: contents})
	}
	return patches, nil
}

func qemuBuildID(patches []qemuPatch, configureFlags []string, upstream bool) string {
	h := sha256.New()
	write := func(value []byte) {
		_, _ = fmt.Fprintf(h, "%d:", len(value))
		_, _ = h.Write(value)
	}
	for _, value := range []string{"blackburn-qemu-build-v1", ReimsVGPUCommit, QEMUCommit, Metal2VulkanCommit} {
		write([]byte(value))
	}
	for _, flag := range configureFlags {
		write([]byte(flag))
	}
	if upstream {
		write([]byte("upstream"))
	} else {
		write([]byte("patched"))
		for _, patch := range patches {
			write([]byte(patch.name))
			write(patch.contents)
		}
	}
	return hex.EncodeToString(h.Sum(nil))[:12] + "-" + ReimsVGPUCommit[:8]
}

func executableFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0
}

func validQEMUInstall(path string, patched bool) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return false
	}
	if !executableFile(filepath.Join(path, "bin", "qemu-system-x86_64")) || !executableFile(filepath.Join(path, "bin", "reims-vgpu-compile")) {
		return false
	}
	capabilityPath := filepath.Join(path, ".blackburn-capabilities")
	if patched {
		info, err := os.Lstat(capabilityPath)
		if err != nil || !info.Mode().IsRegular() {
			return false
		}
		capabilities, err := os.ReadFile(capabilityPath)
		return err == nil && string(capabilities) == "detach-v1\n"
	}
	_, err = os.Lstat(capabilityPath)
	return os.IsNotExist(err)
}

func pruneQEMUBuilds(p Paths, keepCurrent string) error {
	qemuDir := filepath.Join(p.ReimsDataDir, "qemu")
	entries, err := os.ReadDir(qemuDir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	type candidate struct {
		name    string
		modTime time.Time
	}
	var candidates []candidate
	for _, entry := range entries {
		if entry.Name() == "current" || strings.HasSuffix(entry.Name(), ".staging") {
			continue
		}
		info, err := os.Lstat(filepath.Join(qemuDir, entry.Name()))
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			continue
		}
		candidates = append(candidates, candidate{name: entry.Name(), modTime: info.ModTime()})
	}
	candidateNames := make([]string, len(candidates))
	for i, build := range candidates {
		candidateNames[i] = build.name
	}
	active := activeQEMUBuilds(qemuDir, candidateNames)
	keepName := filepath.Base(filepath.Clean(keepCurrent))
	if keepCurrent == "" || keepName == "." {
		keepName = ""
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].modTime.Equal(candidates[j].modTime) {
			return candidates[i].name > candidates[j].name
		}
		return candidates[i].modTime.After(candidates[j].modTime)
	})
	rollbackKept := false
	for _, build := range candidates {
		if build.name == keepName || active[build.name] {
			continue
		}
		if !rollbackKept {
			rollbackKept = true
			continue
		}
		if err := os.RemoveAll(filepath.Join(qemuDir, build.name)); err != nil {
			return err
		}
	}
	return nil
}

func activeQEMUBuilds(qemuDir string, candidates []string) map[string]bool {
	active := make(map[string]bool)
	processes, err := os.ReadDir("/proc")
	if err != nil {
		return active
	}
	for _, process := range processes {
		if !process.IsDir() {
			continue
		}
		cmdline, _ := os.ReadFile(filepath.Join("/proc", process.Name(), "cmdline"))
		args := strings.Split(string(cmdline), "\x00")
		executable, _ := os.Readlink(filepath.Join("/proc", process.Name(), "exe"))
		if (len(args) == 0 || !strings.Contains(filepath.Base(args[0]), "qemu")) && !strings.Contains(filepath.Base(executable), "qemu") {
			continue
		}
		for _, build := range candidates {
			installDir := filepath.Join(qemuDir, build)
			needle := installDir + string(os.PathSeparator)
			if strings.Contains(strings.Join(args, " "), needle) || strings.Contains(executable, needle) {
				active[build] = true
			}
		}
	}
	return active
}

func BuildContainer(ctx context.Context, p Paths, runner BuildRunner, repoRoot string) error {
	if repoRoot == "" {
		repoRoot, _ = os.Getwd()
	}
	var err error
	repoRoot, err = filepath.Abs(repoRoot)
	if err != nil {
		return err
	}
	contextDir := filepath.Join(repoRoot, "runtime", "container")
	_, err = runnerOrExec(ctx, runner, contextDir, []string{p.Docker, "build", "-f", filepath.Join(contextDir, "Dockerfile"), "-t", p.Container, contextDir}, nil)
	return err
}

func buildRun(ctx context.Context, o BuildOptions, dir string, args, env []string) (string, error) {
	return runnerOrExec(ctx, o.Runner, dir, args, env)
}
func runnerOrExec(ctx context.Context, run BuildRunner, dir string, args, env []string) (string, error) {
	if len(args) == 0 {
		return "", fmt.Errorf("empty command")
	}
	full := append(os.Environ(), env...)
	if run != nil {
		return run(ctx, dir, args, full)
	}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir = dir
	cmd.Env = full
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s: %w: %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

func rustChannel(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(b), "\n") {
		key, val, ok := strings.Cut(line, "=")
		if ok && strings.TrimSpace(key) == "channel" {
			return strings.Trim(strings.TrimSpace(val), "\"'"), nil
		}
	}
	return "", fmt.Errorf("rust-toolchain.toml has no channel")
}

func replaceSymlink(target, path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	tmp := path + ".blackburn-tmp"
	_ = os.Remove(tmp)
	if err := os.Symlink(target, tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func copyFile(src, dst string, mode os.FileMode) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return fmt.Errorf("source is not a regular file: %s", src)
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	dir := filepath.Dir(dst)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	out, err := os.CreateTemp(dir, ".blackburn-copy-*")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	if err = out.Chmod(mode); err == nil {
		_, err = io.Copy(out, in)
	}
	if err == nil {
		err = out.Sync()
	}
	closeErr := out.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(out.Name(), dst)
}

func copyTree(src, dst string) error {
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
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			if err = os.MkdirAll(filepath.Dir(target), 0700); err != nil {
				return err
			}
			return os.Symlink(link, target)
		}
		if d.IsDir() {
			return os.MkdirAll(target, info.Mode().Perm())
		}
		return copyFile(path, target, info.Mode().Perm())
	})
}
