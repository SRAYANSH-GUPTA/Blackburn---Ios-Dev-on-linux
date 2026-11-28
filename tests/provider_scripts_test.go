package blackburn_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fixtureTool(t *testing.T, dir, name, body string) {
	t.Helper()
	if e := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/bash\n"+body+"\n"), 0755); e != nil {
		t.Fatal(e)
	}
}
func TestRemoteBootFrontendPolicy(t *testing.T) {
	root, e := filepath.Abs("..")
	if e != nil {
		t.Fatal(e)
	}
	for _, keep := range []string{"0", "1"} {
		t.Run("keep="+keep, func(t *testing.T) {
			dir := t.TempDir()
			log := filepath.Join(dir, "calls")
			fixtureTool(t, dir, "xcrun", `if [[ "$*" == "simctl list devices" ]]; then echo 'SIM-1 (Booted)'; fi`)
			fixtureTool(t, dir, "pgrep", `echo pgrep >> "$TEST_LOG"; exit 0`)
			fixtureTool(t, dir, "osascript", `echo osascript >> "$TEST_LOG"`)
			cmd := exec.Command("bash", filepath.Join(root, "macbox/sims/bin/mac-sim-remote"), "boot", "SIM-1")
			cmd.Env = append(os.Environ(), "HOME="+dir, "PATH="+dir+":"+os.Getenv("PATH"), "TEST_LOG="+log, "MAC_SIM_KEEP_SIMULATOR_APP="+keep)
			if b, e := cmd.CombinedOutput(); e != nil {
				t.Fatal(e, string(b))
			}
			b, _ := os.ReadFile(log)
			if keep == "1" && len(b) != 0 {
				t.Fatal("shared frontend touched", string(b))
			}
			if keep == "0" && !strings.Contains(string(b), "osascript") {
				t.Fatal("legacy policy changed")
			}
		})
	}
}
func TestHeadlessMacboxSkipsDisplayStack(t *testing.T) {
	root, _ := filepath.Abs("..")
	b, e := os.ReadFile(filepath.Join(root, "macbox/macbox"))
	if e != nil {
		t.Fatal(e)
	}
	source := string(b)
	start := strings.Index(source, "cmd_up() {")
	end := strings.Index(source[start:], "\ncmd_down() {")
	if start < 0 || end < 0 {
		t.Fatal("missing provider function")
	}
	function := source[start : start+end]
	dir := t.TempDir()
	script := `
set -eu
need_init() { :; }
vm_exists() { return 0; }
container_start() { :; }
in_c() { echo "in_c $*" >> "$TEST_LOG"; }
vm_running() { return 1; }
ctl() { echo "ctl $*" >> "$TEST_LOG"; }
apply_tuning() { :; }
qemu_pid() { :; }
say() { :; }
` + function + "\ncmd_up\n"
	cmd := exec.Command("bash", "-c", script)
	log := filepath.Join(dir, "calls")
	cmd.Env = append(os.Environ(), "RUN="+dir, "DATA="+dir, "MACBOX_HEADLESS=true", "MACBOX_VM=mac", "MACBOX_CPUSET=", "MACBOX_SSH_HOST=test-mac", "TEST_LOG="+log)
	if b, e := cmd.CombinedOutput(); e != nil {
		t.Fatal(e, string(b))
	}
	b, _ = os.ReadFile(log)
	if strings.Contains(string(b), "display-up.sh") || strings.Contains(string(b), "test -S") {
		t.Fatal("headless allocated presentation", string(b))
	}
	if !strings.Contains(string(b), "ctl start mac") {
		t.Fatal("VM not launched", string(b))
	}
}
func TestPrewarmScriptUsesSelectedEndpoint(t *testing.T) {
	root, _ := filepath.Abs("..")
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	fixtureTool(t, dir, "ssh", `printf '%s\n' "$@" > "$TEST_LOG"; cat >> "$TEST_LOG"`)
	cmd := exec.Command("bash", filepath.Join(root, "scripts/blackburn-prewarm-metal.sh"))
	cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "BLACKBURN_SSH_ALIAS=chosen-mac", "TEST_LOG="+log)
	if b, e := cmd.CombinedOutput(); e != nil {
		t.Fatal(e, string(b))
	}
	b, _ := os.ReadFile(log)
	for _, want := range []string{"chosen-mac", "BatchMode=yes", "shasum -a 256", "codesign --verify", "xcrun simctl list devices"} {
		if !strings.Contains(string(b), want) {
			t.Fatal("missing", want, string(b))
		}
	}
}

// Run the actual provider functions with instrumented execution boundaries. Any
// accidental coupling of view operations to VM lifecycle fails these tests.
func TestViewerProviderKeepsExecutionAlive(t *testing.T) {
	root, _ := filepath.Abs("..")
	b, e := os.ReadFile(filepath.Join(root, "macbox/macbox"))
	if e != nil {
		t.Fatal(e)
	}
	source := string(b)
	start := strings.Index(source, "viewer_capable() {")
	end := strings.Index(source[start:], "resolution() {")
	functions := source[start : start+end]
	for _, tc := range []struct {
		backend, target, want string
		ok                    bool
	}{
		{"local", "detach", "none", true}, {"local", "local", "native", true},
		{"local", "stream", "native", false}, {"local", "browser-desktop", "native", false},
		{"none", "none", "none", true},
		{"none", "native", "none", false},
	} {
		t.Run(tc.backend+"/"+tc.target, func(t *testing.T) {
			dir := t.TempDir()
			log := filepath.Join(dir, "calls")
			if e := os.MkdirAll(filepath.Join(dir, "qemu/current"), 0700); e != nil {
				t.Fatal(e)
			}
			for _, name := range []string{"qemu/current/blackburn-viewer-capability", "viewer-capability"} {
				if e := os.WriteFile(filepath.Join(dir, name), []byte("detach-v1\n"), 0600); e != nil {
					t.Fatal(e)
				}
			}
			script := `set -eu
say() { echo "$*"; }
die() { echo "$*" >&2; exit 1; }
vm_running() { return 0; }
view() { echo "$BACKEND"; }
in_c() { echo "in_c $*" >> "$TEST_LOG"; }
cmd_down() { echo forbidden >> "$TEST_LOG"; exit 19; }
ctl() { echo forbidden >> "$TEST_LOG"; exit 19; }
guest() { echo forbidden >> "$TEST_LOG"; exit 19; }
` + functions + "\ncmd_view \"$TARGET\"\n"
			cmd := exec.Command("bash", "-c", script)
			cmd.Env = append(os.Environ(), "RUN="+dir, "DATA="+dir, "REPO="+root, "BACKEND="+tc.backend, "TARGET="+tc.target, "TEST_LOG="+log)
			out, err := cmd.CombinedOutput()
			if (err == nil) != tc.ok {
				t.Fatal(err, string(out))
			}
			calls, _ := os.ReadFile(log)
			if strings.Contains(string(calls), "forbidden") {
				t.Fatal(string(calls))
			}
			if tc.ok {
				state, _ := os.ReadFile(filepath.Join(dir, "view-state"))
				if strings.TrimSpace(string(state)) != tc.want {
					t.Fatal(string(state))
				}
			}
		})
	}
}

func TestAppleGraphicsCloseGuard(t *testing.T) {
	if _, e := exec.LookPath("cc"); e != nil {
		t.Skip("C compiler unavailable")
	}
	root, _ := filepath.Abs("..")
	patch, e := os.ReadFile(filepath.Join(root, "macbox/patches/qemu/0001-guard-native-close-poweroff.patch"))
	if e != nil {
		t.Fatal(e)
	}
	// Reconstruct the patched function from context/addition lines and execute it
	// with a shutdown spy. This tests both detach and legacy callback behavior.
	lines := []string{}
	for _, line := range strings.Split(string(patch), "\n") {
		if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
			lines = append(lines, line[1:])
		}
	}
	s := strings.Join(lines, "\n")
	start := strings.Index(s, "static void apple_gfx_input_close(void)")
	end := strings.Index(s[start:], "\n}") + 2
	if start < 0 || end < 2 {
		t.Fatal("guard function absent")
	}
	code := `#include <stdlib.h>
#include <string.h>
static int shutdown_action, calls;
#define SHUTDOWN_ACTION_POWEROFF 1
#define SHUTDOWN_CAUSE_HOST_UI 1
static void qemu_system_shutdown_request(int cause) { calls++; }
` + s[start:start+end] + `
int main(void) {
 setenv("REIMS_VGPU_CLOSE_POLICY", "detach", 1);
 apple_gfx_input_close(); if (calls != 0) return 1;
 unsetenv("REIMS_VGPU_CLOSE_POLICY");
 apple_gfx_input_close(); return calls != 1;
}
`
	dir := t.TempDir()
	file := filepath.Join(dir, "guard.c")
	bin := filepath.Join(dir, "guard")
	if e := os.WriteFile(file, []byte(code), 0600); e != nil {
		t.Fatal(e)
	}
	if out, e := exec.Command("cc", file, "-o", bin).CombinedOutput(); e != nil {
		t.Fatal(e, string(out))
	}
	if out, e := exec.Command(bin).CombinedOutput(); e != nil {
		t.Fatal(e, string(out))
	}
}

func TestArrowLakeFactsExcludeMeteorLake(t *testing.T) {
	root, _ := filepath.Abs("..")
	b, e := os.ReadFile(filepath.Join(root, "macbox/macbox"))
	if e != nil {
		t.Fatal(e)
	}
	source := string(b)
	start := strings.Index(source, "gpu_is_arl() {")
	end := strings.Index(source[start:], "\ntuning_on() {")
	if start < 0 || end < 0 {
		t.Fatal("missing GPU gate")
	}
	function := source[start : start+end]
	for _, tc := range []struct {
		id  string
		arl bool
	}{{"0x7d55", false}, {"0x7d45", false}, {"0x7d67", true}, {"0x7dd1", true}, {"0x9a49", false}, {"0x46a6", false}} {
		cmd := exec.Command("bash", "-c", `cat() { echo "$TEST_PCI"; }; `+function+"\ngpu_is_arl\n")
		cmd.Env = append(os.Environ(), "TEST_PCI="+tc.id, "MACBOX_RENDER_NODE=/dev/dri/renderD128")
		out, e := cmd.CombinedOutput()
		if (e == nil) != tc.arl {
			t.Fatal(tc, e, string(out))
		}
	}
	cmd := exec.Command("bash", "-c", `cat() { case "$1" in */vendor) echo 0x1002 ;; *) echo 0x7d67 ;; esac; }; `+function+"\ngpu_is_arl\n")
	cmd.Env = append(os.Environ(), "MACBOX_RENDER_NODE=/dev/dri/renderD128")
	if out, e := cmd.CombinedOutput(); e == nil {
		t.Fatal("AMD vendor matched Arrow Lake facts:", string(out))
	}
}

// Exercise the real pool/dispatch code; only the guest and systemd boundaries are faked.
type simPoolFixture struct {
	t                     *testing.T
	dir, source, dispatch string
}

func newSimPoolFixture(t *testing.T) *simPoolFixture {
	t.Helper()
	b, err := os.ReadFile("../macbox/sims/bin/mac-sim")
	if err != nil {
		t.Fatal(err)
	}
	source := string(b)
	i := strings.LastIndex(source, `cmd="${1:-status}"`)
	if i < 0 {
		t.Fatal("dispatch missing")
	}
	f := &simPoolFixture{t, t.TempDir(), source[:i], source[i:]}
	f.write("states", "SIM-1 Booted one\nSIM-2 Shutdown two\nSHARP-1 Shutdown sharp\n")
	f.write("bootid", "boot-one\n")
	return f
}
func (f *simPoolFixture) write(name, value string) {
	f.t.Helper()
	p := filepath.Join(f.dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(value), 0600); err != nil {
		f.t.Fatal(err)
	}
}
func (f *simPoolFixture) read(name string) string {
	b, _ := os.ReadFile(filepath.Join(f.dir, name))
	return strings.TrimSpace(string(b))
}
func (f *simPoolFixture) old(names ...string) {
	f.t.Helper()
	for _, name := range names {
		if err := os.Chtimes(filepath.Join(f.dir, name), time.Unix(1, 0), time.Unix(1, 0)); err != nil {
			f.t.Fatal(err)
		}
	}
}
func (f *simPoolFixture) run(owner string, extra []string, args ...string) (string, error) {
	f.t.Helper()
	boundary := `
sync_remote() { :; }
owner_key() { printf '%s' "$TEST_OWNER"; }
unit_active() { [ -f "$TEST_DIR/metro-active" ]; }
systemctl() { echo "systemctl $*" >> "$TEST_DIR/calls"; }
remote() {
 echo "$*" >> "$TEST_DIR/calls"
 case "$1" in
 state) [ ! -f "$TEST_DIR/offline" ] && cat "$TEST_DIR/states" ;;
 bootid) cat "$TEST_DIR/bootid" ;;
 boot) if [ -f "$TEST_DIR/check-lock" ]; then flock -n "$STATE_DIR/pool.lock" true && return 19; fi; [ ! -f "$TEST_DIR/fail-boot" ] ;;
 shutdown) if [ -f "$TEST_DIR/check-lock" ]; then flock -n "$STATE_DIR/pool.lock" true && return 19; fi; [ ! -f "$TEST_DIR/fail-shutdown" ] ;;
 idleinfo) printf '%s\n' 'SIM-1 Booted 999 logstream=0,webrtc=0,simapp=0' ;;
 appswitches) echo 0 ;;
 idleshutdown) echo shutdown ;;
 ad) : ;;
 esac
}
on_mac() { [ ! -f "$TEST_DIR/offline" ]; }
`
	cmd := exec.Command("bash", append([]string{"-c", f.source + boundary + f.dispatch, "mac-sim"}, args...)...)
	cmd.Env = append(os.Environ(), "MACBOX_CONFIG="+filepath.Join(f.dir, "absent"), "MAC_SIM_STATE_DIR="+f.dir, "MAC_SIM_POOL=slim-1:SIM-1:slim slim-2:SIM-2:slim sharp:SHARP-1:sharp", "TEST_DIR="+f.dir, "TEST_OWNER="+owner)
	cmd.Env = append(cmd.Env, extra...)
	b, err := cmd.CombinedOutput()
	return string(b), err
}
func TestSimulatorPoolOwnership(t *testing.T) {
	t.Run("deduplicate", func(t *testing.T) {
		f := newSimPoolFixture(t)
		f.write("claims/slim-1", "RepoA")
		f.write("claims/slim-2", "RepoA")
		if out, err := f.run("RepoB", nil, "up"); err != nil || !strings.Contains(out, "SIM-2") {
			t.Fatal(out, err)
		}
		if f.read("claims/slim-1") != "RepoA" || f.read("claims/slim-2") != "RepoB" {
			t.Fatal("claims lost")
		}
	})
	t.Run("explicit hijack", func(t *testing.T) {
		f := newSimPoolFixture(t)
		f.write("claims/slim-1", "RepoA")
		if out, err := f.run("RepoB", []string{"MAC_SIM_DEVICE=SIM-1"}, "up"); err == nil || !strings.Contains(out, "already in use by RepoA") {
			t.Fatal(out, err)
		}
		if f.read("claims/slim-1") != "RepoA" {
			t.Fatal("hijacked")
		}
	})
	t.Run("explicit switch", func(t *testing.T) {
		f := newSimPoolFixture(t)
		f.write("claims/slim-1", "RepoA")
		if out, err := f.run("RepoA", []string{"MAC_SIM_DEVICE=SIM-2"}, "up"); err != nil {
			t.Fatal(out, err)
		}
		if f.read("claims/slim-1") != "" || f.read("claims/slim-2") != "RepoA" {
			t.Fatal("duplicate owner")
		}
	})
	t.Run("renew before reap", func(t *testing.T) {
		f := newSimPoolFixture(t)
		f.write("claims/slim-1", "RepoA")
		f.old("claims/slim-1")
		f.write("slim-1/last-used", "")
		if out, err := f.run("RepoA", nil, "up"); err != nil || !strings.Contains(out, "SIM-1") {
			t.Fatal(out, err)
		}
		if strings.Contains(f.read("calls"), "shutdown SIM-1") {
			t.Fatal("active owner reaped")
		}
	})
	t.Run("kind switch", func(t *testing.T) {
		f := newSimPoolFixture(t)
		f.write("claims/slim-1", "RepoA")
		if out, err := f.run("RepoA", nil, "up", "--sharp"); err != nil || !strings.Contains(out, "SHARP-1") {
			t.Fatal(out, err)
		}
		if f.read("claims/slim-1") != "" || f.read("claims/sharp") != "RepoA" {
			t.Fatal("kind switch left old claim")
		}
	})
}
func TestSimulatorGuestRebootAndFailedBoot(t *testing.T) {
	f := newSimPoolFixture(t)
	f.write("check-lock", "")
	f.write("guest-boot-id", "old-boot")
	f.write("claims/slim-1", "RepoA")
	f.write("holders/SIM-1.99999999", "")
	f.write("slim-1/app", "app")
	f.write("slim-1/idle-shutdown", "old")
	if out, err := f.run("RepoB", nil, "up"); err != nil || !strings.Contains(out, "guest rebooted") {
		t.Fatal(out, err)
	}
	if f.read("claims/slim-1") != "RepoB" || f.read("guest-boot-id") != "boot-one" {
		t.Fatal("reconciliation failed")
	}
	for _, path := range []string{"holders/SIM-1.99999999", "slim-1/app", "slim-1/idle-shutdown"} {
		if _, err := os.Stat(filepath.Join(f.dir, path)); !os.IsNotExist(err) {
			t.Fatal("stale", path)
		}
	}
	f.write("fail-boot", "")
	if out, err := f.run("RepoC", nil, "up"); err == nil {
		t.Fatal(out, "boot should fail")
	}
	if f.read("claims/slim-2") != "" {
		t.Fatal("failed acquisition retained")
	}
	if out, err := f.run("RepoB", nil, "up"); err == nil {
		t.Fatal(out, "boot should fail")
	}
	if f.read("claims/slim-1") != "RepoB" {
		t.Fatal("existing lease lost")
	}
	if !strings.Contains(f.read("calls"), "boot SIM-1") {
		t.Fatal("already booted device not checked")
	}
}
func TestSimulatorHolderRenewsLeaseAndPreventsIdle(t *testing.T) {
	f := newSimPoolFixture(t)
	holder := exec.Command("sleep", "60")
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Process.Kill(); _ = holder.Wait() }()
	f.write("claims/slim-1", "RepoA")
	f.old("claims/slim-1")
	f.write(fmt.Sprintf("holders/sim-1.%d", holder.Process.Pid), "")
	f.write("holders/SIM-1.99999999", "")
	if out, err := f.run("RepoB", nil, "up"); err != nil || !strings.Contains(out, "SIM-2") {
		t.Fatal(out, err)
	}
	if f.read("claims/slim-1") != "RepoA" {
		t.Fatal("live preview reaped")
	}
	if out, err := f.run("RepoB", nil, "idle"); err != nil || !strings.Contains(out, "active preview/stream") {
		t.Fatal(out, err)
	}
	if strings.Contains(f.read("calls"), "idleshutdown SIM-1") {
		t.Fatal("live preview shut down")
	}
	if _, err := os.Stat(filepath.Join(f.dir, "holders/SIM-1.99999999")); !os.IsNotExist(err) {
		t.Fatal("dead holder retained")
	}
}
func TestSimulatorDownAndOfflineRelease(t *testing.T) {
	f := newSimPoolFixture(t)
	if out, err := f.run("RepoA", nil, "down"); err != nil || !strings.Contains(out, "no simulator claimed") {
		t.Fatal(out, err)
	}
	f.write("claims/slim-1", "RepoA")
	f.old("claims/slim-1")
	f.write("fail-shutdown", "")
	if out, err := f.run("RepoA", nil, "down"); err == nil {
		t.Fatal(out, "shutdown should fail")
	}
	if f.read("claims/slim-1") != "RepoA" {
		t.Fatal("failed shutdown lost claim")
	}
	if err := os.Remove(filepath.Join(f.dir, "fail-shutdown")); err != nil {
		t.Fatal(err)
	}
	if out, err := f.run("RepoA", nil, "down"); err != nil {
		t.Fatal(out, err)
	}
	if out, err := f.run("RepoA", nil, "down"); err != nil {
		t.Fatal(out, err)
	}
	f.write("claims/slim-1", "RepoA")
	f.write("claims/slim-2", "RepoB")
	f.write("holders/SIM-1.123", "")
	f.write("slim-1/app", "app")
	f.write("slim-2/idle-shutdown", "old")
	f.write("offline", "")
	f.write("calls", "")
	if out, err := f.run("RepoC", nil, "release-all", "--offline"); err != nil {
		t.Fatal(out, err)
	}
	for _, pat := range []string{"claims/*", "holders/*", "*/app", "*/idle-shutdown"} {
		files, _ := filepath.Glob(filepath.Join(f.dir, pat))
		if len(files) > 0 {
			t.Fatal("not cleared", files)
		}
	}
	if strings.Contains(f.read("calls"), "shutdown") || strings.Contains(f.read("calls"), "ad close") {
		t.Fatal("offline release contacted guest")
	}
	if out, err := f.run("RepoC", nil, "release-all", "--offline"); err != nil {
		t.Fatal(out, err)
	}
}
func TestRemoteShutdownVerificationAndBootStatus(t *testing.T) {
	root, _ := filepath.Abs("..")
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	fixtureTool(t, dir, "xcrun", `echo "$*" >> "$TEST_LOG"; if [ "$*" = 'simctl list devices' ]; then echo 'SIM-1 (Booted)'; fi`)
	for _, op := range []string{"boot", "shutdown"} {
		cmd := exec.Command("bash", filepath.Join(root, "macbox/sims/bin/mac-sim-remote"), op, "SIM-1")
		cmd.Env = append(os.Environ(), "HOME="+dir, "PATH="+dir+":"+os.Getenv("PATH"), "TEST_LOG="+log, "MAC_SIM_KEEP_SIMULATOR_APP=1")
		b, err := cmd.CombinedOutput()
		if op == "boot" && err != nil {
			t.Fatal(string(b), err)
		}
		if op == "shutdown" && (err == nil || !strings.Contains(string(b), "still booted")) {
			t.Fatal(string(b), err)
		}
	}
	b, _ := os.ReadFile(log)
	if !strings.Contains(string(b), "simctl bootstatus SIM-1 -b") || strings.Contains(string(b), "simctl boot SIM-1") {
		t.Fatal(string(b))
	}
}

func TestPoolCachePrefersBootedAndSurvivesOffline(t *testing.T) {
	f := newSimPoolFixture(t)
	f.write("pool.cache", "slim-1 OLD-1\n")
	f.write("states", "OLD-1 Shutdown iPhone (macbox slim 1)\nNEW-1 Booted iPhone (macbox slim 1)\n")
	env := []string{"MAC_SIM_POOL=", "MACBOX_POOL=slim-1"}
	if out, err := f.run("RepoA", env, "status"); err != nil {
		t.Fatal(out, err)
	}
	if f.read("pool.cache") != "slim-1 NEW-1" {
		t.Fatal("booted device not preferred", f.read("pool.cache"))
	}
	f.write("offline", "")
	if out, err := f.run("RepoA", env, "status"); err != nil {
		t.Fatal(out, err)
	}
	if f.read("pool.cache") != "slim-1 NEW-1" {
		t.Fatal("offline cache overwritten")
	}
	files, _ := filepath.Glob(filepath.Join(f.dir, "pool.cache.tmp.*"))
	if len(files) != 0 {
		t.Fatal("temporary cache leaked", files)
	}
}
func TestOfflineDownClearsClaimOutsidePool(t *testing.T) {
	f := newSimPoolFixture(t)
	f.write("claims/retired-1", "RepoA")
	f.write("retired-1/app", "old")
	f.write("offline", "")
	if out, err := f.run("RepoA", nil, "down", "--offline"); err != nil {
		t.Fatal(out, err)
	}
	if f.read("claims/retired-1") != "" || f.read("retired-1/app") != "" {
		t.Fatal("offline claim retained")
	}
}
func TestReapRetainsFailedShutdownClaim(t *testing.T) {
	f := newSimPoolFixture(t)
	f.write("claims/slim-1", "RepoA")
	f.old("claims/slim-1")
	f.write("fail-shutdown", "")
	if out, err := f.run("RepoB", nil, "up"); err != nil || !strings.Contains(out, "SIM-2") {
		t.Fatal(out, err)
	}
	if f.read("claims/slim-1") != "RepoA" {
		t.Fatal("reap discarded failed shutdown")
	}
}
func TestRemoteBootIdentityNormalization(t *testing.T) {
	root, _ := filepath.Abs("..")
	dir := t.TempDir()
	fixtureTool(t, dir, "sysctl", `printf '  { sec = 42,\n  usec = 5 }  \n'`)
	cmd := exec.Command("bash", filepath.Join(root, "macbox/sims/bin/mac-sim-remote"), "bootid")
	cmd.Env = append(os.Environ(), "HOME="+dir, "PATH="+dir+":"+os.Getenv("PATH"))
	b, err := cmd.CombinedOutput()
	if err != nil || string(b) != "{ sec = 42, usec = 5 }" {
		t.Fatal(string(b), err)
	}
}

func TestSimulatorDefaultStateEndpointNamespace(t *testing.T) {
	f := newSimPoolFixture(t)
	for _, host := range []string{"macbox", "user@other:2222"} {
		cmd := exec.Command("bash", "-c", f.source+`printf '%s' "$STATE_DIR"`, "mac-sim")
		env := []string{}
		for _, e := range os.Environ() {
			if !strings.HasPrefix(e, "MAC_SIM_STATE_DIR=") {
				env = append(env, e)
			}
		}
		cmd.Env = append(env, "MACBOX_CONFIG="+filepath.Join(f.dir, "absent"), "HOME="+f.dir, "XDG_STATE_HOME="+f.dir, "MAC_SIM_HOST="+host)
		b, err := cmd.CombinedOutput()
		want := filepath.Join(f.dir, "macbox/mac-sim")
		if host != "macbox" {
			want += "-user-other-2222"
		}
		if err != nil || string(b) != want {
			t.Fatal(string(b), want, err)
		}
	}
}
