package vm

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func buildFixture(t *testing.T) (Paths, string, *[][]string, BuildRunner) {
	t.Helper()
	p := testPaths(t)
	source := filepath.Join(p.SrcDir, "reims-vgpu")
	if err := os.MkdirAll(filepath.Join(source, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "rust-toolchain.toml"), []byte("[toolchain]\nchannel = \"nightly-test\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	patchDir := filepath.Join(repo, "runtime", "patches", "reims-vgpu")
	if err := os.MkdirAll(patchDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(patchDir, "0001.patch"), []byte("diff --git a/test b/test\n"), 0600); err != nil {
		t.Fatal(err)
	}
	commands := &[][]string{}
	runner := func(_ context.Context, dir string, args, env []string) (string, error) {
		command := append([]string{dir}, args...)
		command = append(command, env...)
		*commands = append(*commands, command)
		joined := strings.Join(args, " ")
		if strings.Contains(joined, "rev-parse HEAD") {
			return QEMUCommit, nil
		}
		if strings.Contains(joined, "xtask dist") {
			var dist string
			for i, arg := range args {
				if arg == "--out" && i+1 < len(args) {
					dist = args[i+1]
				}
			}
			if err := os.MkdirAll(filepath.Join(dist, "bin"), 0700); err != nil {
				return "", err
			}
			return "", os.WriteFile(filepath.Join(dist, "bin", "reims-vgpu-compile"), []byte("helper"), 0700)
		}
		if len(args) > 0 && args[0] == "ninja" && hasArg(args, "install") {
			dest := lastEnv(env, "DESTDIR")
			prefix := filepath.Join(dest, "reims-ctl-qemu", "bin")
			if err := os.MkdirAll(prefix, 0700); err != nil {
				return "", err
			}
			return "", os.WriteFile(filepath.Join(prefix, "qemu-system-x86_64"), []byte("qemu"), 0700)
		}
		if len(args) > 0 && args[0] == "cargo" && hasArg(args, "install") {
			for name, marker := range map[string]string{"reims-ctl": "crates/reims-ctl", "reims-util": "reims-util"} {
				if strings.Contains(joined, marker) {
					if err := os.MkdirAll(p.BinDir, 0700); err != nil {
						return "", err
					}
					if err := os.WriteFile(filepath.Join(p.BinDir, name), []byte(name), 0700); err != nil {
						return "", err
					}
				}
			}
		}
		return "", nil
	}
	return p, repo, commands, runner
}

func TestPinnedVersions(t *testing.T) {
	if ReimsVGPUCommit != "b5eaebe8eedd0d99e8163e55658d062040353937" || QEMUCommit != "21e663657d8eb188de0ae295ab90ea9422db52e5" || Metal2VulkanCommit != "d122da6ae3bb01419d2c1fb21cc92ddf55cdd5a2" || ReimsUtilCommit != "7867384c0ab703b4c6aae36cbbb1a35fcffc8321" || MinLinuxKernel != "7.2" {
		t.Fatal("upstream pins changed")
	}
}

func TestBuildStagesPinnedRuntimeAndCapabilities(t *testing.T) {
	p, repo, commands, runner := buildFixture(t)
	if err := Build(context.Background(), p, BuildOptions{RepoRoot: repo, Runner: runner}); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(p.ReimsDataDir, "qemu", "current")
	target, err := os.Readlink(link)
	if err != nil || filepath.Base(target) == "" {
		t.Fatalf("qemu current symlink %q: %v", target, err)
	}
	for _, path := range []string{filepath.Join(target, "bin", "qemu-system-x86_64"), filepath.Join(target, "bin", "reims-vgpu-compile")} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("missing built artifact %s: %v", path, err)
		}
	}
	caps, err := os.ReadFile(p.CapabilitiesPath())
	if err != nil || string(caps) != "detach-v1\n" {
		t.Fatalf("capabilities=%q err=%v", caps, err)
	}
	joined := ""
	for _, command := range *commands {
		joined += strings.Join(command, " ") + "\n"
	}
	for _, pin := range []string{ReimsVGPUCommit, ReimsUtilCommit, "git apply --check", "--target-list=x86_64-softmmu", "--enable-reims-vgpu", "--disable-sdl", "--disable-spice", "RUSTUP_TOOLCHAIN=nightly-test"} {
		if !strings.Contains(joined, pin) {
			t.Errorf("build omitted %q:\n%s", pin, joined)
		}
	}
	if strings.Contains(joined, "aarch64-softmmu") {
		t.Fatalf("build unexpectedly configured AArch64 emulation:\n%s", joined)
	}
}

func TestBuildReusesContentAddressedInstall(t *testing.T) {
	p, repo, commands, runner := buildFixture(t)
	opts := BuildOptions{RepoRoot: repo, Runner: runner}
	if err := Build(context.Background(), p, opts); err != nil {
		t.Fatal(err)
	}
	installed, err := os.Readlink(filepath.Join(p.ReimsDataDir, "qemu", "current"))
	if err != nil {
		t.Fatal(err)
	}
	previous := filepath.Join(p.ReimsDataDir, "qemu", "previous-current")
	if err := os.MkdirAll(previous, 0700); err != nil {
		t.Fatal(err)
	}
	if err := replaceSymlink(previous, filepath.Join(p.ReimsDataDir, "qemu", "current")); err != nil {
		t.Fatal(err)
	}
	*commands = nil
	if err := Build(context.Background(), p, opts); err != nil {
		t.Fatal(err)
	}
	if len(*commands) != 0 {
		t.Fatalf("cached build ran commands: %v", *commands)
	}
	current, err := os.Readlink(filepath.Join(p.ReimsDataDir, "qemu", "current"))
	if err != nil || current != installed {
		t.Fatalf("qemu current=%q, want %q (err=%v)", current, installed, err)
	}
}

func TestPruneQEMUBuildsKeepsCurrentAndNewestRollback(t *testing.T) {
	p := testPaths(t)
	qemuDir := filepath.Join(p.ReimsDataDir, "qemu")
	current := filepath.Join(qemuDir, "current-build")
	rollback := filepath.Join(qemuDir, "newest-rollback")
	stale := filepath.Join(qemuDir, "old-build")
	now := time.Now()
	for path, modified := range map[string]time.Time{current: now.Add(-3 * time.Hour), rollback: now.Add(-time.Hour), stale: now.Add(-2 * time.Hour)} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, modified, modified); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(qemuDir, "unfinished.staging"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := pruneQEMUBuilds(p, current); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{current, rollback, filepath.Join(qemuDir, "unfinished.staging")} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("expected %s to remain: %v", path, err)
		}
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("stale build remains: %v", err)
	}
}

func TestFailedBuildRetainsInstalledCapability(t *testing.T) {
	p := testPaths(t)
	installed := filepath.Join(p.ReimsDataDir, "qemu", "existing")
	if err := os.MkdirAll(installed, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(installed, ".blackburn-capabilities"), []byte("detach-v1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := replaceSymlink(installed, filepath.Join(p.ReimsDataDir, "qemu", "current")); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(p.SrcDir, "reims-vgpu")
	if err := os.MkdirAll(filepath.Join(source, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "rust-toolchain.toml"), []byte("channel='test'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	// Stop immediately after checkout by returning a mismatched vendor pin; this path
	// verifies upstream mode never applies local patches or leaves stale capabilities.
	run := func(_ context.Context, _ string, args, _ []string) (string, error) {
		if strings.Contains(strings.Join(args, " "), "rev-parse HEAD") {
			return "wrong", nil
		}
		return "", nil
	}
	err := Build(context.Background(), p, BuildOptions{Upstream: true, Runner: run})
	if err == nil {
		t.Fatal("mismatched QEMU pin accepted")
	}
	if _, err := os.Stat(p.CapabilitiesPath()); err != nil {
		t.Fatal("failed build should not mutate the installed capability marker")
	}
}

func TestBuildContainerUsesOnlyRuntimeDirectoryAsContext(t *testing.T) {
	root := t.TempDir()
	contextDir := filepath.Join(root, "runtime", "container")
	if err := os.MkdirAll(contextDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(contextDir, "Dockerfile"), []byte("FROM ubuntu:24.04\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var gotDir string
	var gotArgs []string
	runner := func(_ context.Context, dir string, args, _ []string) (string, error) {
		gotDir, gotArgs = dir, args
		return "", nil
	}
	paths := Paths{Container: "blackburn-vm", Docker: "docker"}
	if err := BuildContainer(context.Background(), paths, runner, root); err != nil {
		t.Fatal(err)
	}
	if gotDir != contextDir || len(gotArgs) == 0 || gotArgs[len(gotArgs)-1] != contextDir || strings.Contains(strings.Join(gotArgs, " "), "/blackburn") {
		t.Fatalf("container build context=%s args=%v", gotDir, gotArgs)
	}
}
