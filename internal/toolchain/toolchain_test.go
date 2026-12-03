package toolchain

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"blackburn/internal/config"
)

var testEndpoint = config.Endpoint{Provider: "blackburn", SSH: "blackburn", Architecture: "x86_64"}

func healthyRun(t *testing.T, slices string, calls *[][]string) Runner {
	t.Helper()
	return func(_ context.Context, args, env []string) (string, error) {
		*calls = append(*calls, append([]string(nil), args...))
		if args[0] != "ssh" {
			return "", nil
		}
		if !reflect.DeepEqual(args[:7], []string{"ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=5", "blackburn", args[6]}) {
			t.Fatalf("invalid SSH command: %q", args)
		}
		cmd := strings.TrimPrefix(args[len(args)-1], guestEnv)
		switch {
		case cmd == "uname -m":
			return "x86_64", nil
		case cmd == "xcode-select -p":
			return "/Applications/Xcode.app/Contents/Developer", nil
		case cmd == "xcodebuild -version":
			return "Xcode 26.6\nBuild version test", nil
		case strings.HasPrefix(cmd, "lipo -archs"):
			return slices, nil
		case cmd == "xcodebuild -showsdks -json":
			return `[{"canonicalName":"iphonesimulator26.6","displayName":"Simulator - iOS 26.6","platformPath":"/Platforms/iPhoneSimulator.platform","sdkVersion":"26.6"}]`, nil
		case cmd == "xcrun simctl list runtimes -j":
			return `{"runtimes":[{"name":"iOS 26.6","identifier":"com.apple.CoreSimulator.SimRuntime.iOS-26-6","version":"26.6","isAvailable":true}]}`, nil
		case cmd == "DevToolsSecurity -status":
			return "Developer mode is currently enabled.", nil
		default:
			return "test-version", nil
		}
	}
}
func hostManager(t *testing.T) *Manager {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "bin", "xcross"), []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	return &Manager{Root: root, LookupHostTool: func(name string) (string, error) { return "/usr/bin/" + name, nil }}
}
func tool(t *testing.T, checks []ToolStatus, name string) ToolStatus {
	t.Helper()
	for _, check := range checks {
		if check.Name == name {
			return check
		}
	}
	t.Fatalf("missing check %s", name)
	return ToolStatus{}
}
func TestStatus(t *testing.T) {
	for _, slices := range []string{"x86_64 arm64", "arm64"} {
		t.Run(slices, func(t *testing.T) {
			m := hostManager(t)
			var calls [][]string
			m.Run = healthyRun(t, slices, &calls)
			r, err := m.Status(context.Background(), testEndpoint)
			if err != nil {
				t.Fatal(err)
			}
			want := strings.Contains(slices, "x86_64")
			if r.OK != want || tool(t, r.Guest, "xcode").OK != want || tool(t, r.Guest, "x86_64_slice").OK != want {
				t.Fatalf("unexpected report: %+v", r)
			}
			if !want && (len(r.Warnings) == 0 || !strings.Contains(r.Warnings[0], "Bad CPU type") || !strings.Contains(r.Warnings[0], "26.6")) {
				t.Fatalf("missing actionable architecture warning: %v", r.Warnings)
			}
			if len(r.SDKs) != 1 || r.SDKs[0].Version != "26.6" || r.SDKs[0].Platform != "iPhoneSimulator" {
				t.Fatalf("SDKs: %+v", r.SDKs)
			}
			if len(r.Runtimes) != 1 || !r.Runtimes[0].Available || r.Runtimes[0].Kind != "iOS" {
				t.Fatalf("runtimes: %+v", r.Runtimes)
			}
			for _, args := range calls {
				if !strings.Contains(args[len(args)-1], "$HOME/.local/portable-ruby/current/bin:") {
					t.Fatalf("missing portable PATH: %v", args)
				}
			}
		})
	}
}
func TestStatusFailures(t *testing.T) {
	for _, failure := range []string{"host", "sdks", "runtimes", "ssh", "optional"} {
		t.Run(failure, func(t *testing.T) {
			m := hostManager(t)
			var calls [][]string
			good := healthyRun(t, "x86_64", &calls)
			if failure == "host" {
				m.LookupHostTool = func(name string) (string, error) {
					if name == "rsync" {
						return "", errors.New("missing")
					}
					return name, nil
				}
			}
			m.Run = func(ctx context.Context, args, env []string) (string, error) {
				cmd := args[len(args)-1]
				switch {
				case failure == "sdks" && strings.Contains(cmd, "-showsdks"):
					return "not JSON", nil
				case failure == "runtimes" && strings.Contains(cmd, "list runtimes"):
					return `{"runtimes":[{"name":"unavailable","isAvailable":false}]}`, nil
				case failure == "ssh":
					return "connection refused", errors.New("exit 255")
				case failure == "optional" && strings.HasSuffix(cmd, "node -v"):
					return "", errors.New("missing")
				}
				return good(ctx, args, env)
			}
			r, err := m.Status(context.Background(), testEndpoint)
			if err != nil {
				t.Fatal(err)
			}
			if r.OK != (failure == "optional") {
				t.Fatalf("unexpected OK for %s: %+v", failure, r)
			}
		})
	}
}
func TestSelectXcode(t *testing.T) {
	for _, p := range []string{"", "/tmp/Xcode.app", "/Applications/Xcode", "/Applications/../tmp/Xcode.app", "/Applications/Xcode\n.app", "/Applications/Xcode\t.app", "/Applications/Xcode\x00.app"} {
		t.Run(p, func(t *testing.T) {
			m := &Manager{Run: func(context.Context, []string, []string) (string, error) {
				t.Fatal("ran command for invalid path")
				return "", nil
			}}
			if _, err := m.SelectXcode(context.Background(), testEndpoint, p); err == nil {
				t.Fatalf("accepted %q", p)
			}
		})
	}
	for _, slices := range []string{"arm64", "x86_64 arm64"} {
		t.Run(slices, func(t *testing.T) {
			var calls [][]string
			m := &Manager{Run: healthyRun(t, slices, &calls)}
			r, err := m.SelectXcode(context.Background(), testEndpoint, "/Applications/./Xcode.app")
			if slices == "arm64" {
				if !errors.Is(err, ErrIncompatibleArch) {
					t.Fatalf("wrong error: %v", err)
				}
				if len(calls) != 2 {
					t.Fatalf("mutated guest before guard: %v", calls)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				if !r.LicenseOK || !r.FirstLaunchOK || !r.DevToolsOK || r.Version == "" || r.SelectedDeveloperDir != "/Applications/Xcode.app/Contents/Developer" {
					t.Fatalf("result: %+v", r)
				}
				if !strings.Contains(calls[2][6], "sudo -n xcode-select -s '/Applications/Xcode.app/Contents/Developer'") {
					t.Fatalf("selection: %v", calls[2])
				}
			}
		})
	}
}
func TestSelectXcodeQuotingAndFallback(t *testing.T) {
	var calls [][]string
	good := healthyRun(t, "", &calls)
	m := &Manager{Run: func(ctx context.Context, args, env []string) (string, error) {
		if strings.Contains(args[len(args)-1], "lipo -archs") {
			calls = append(calls, args)
			if !strings.Contains(args[6], "|| file '") {
				t.Fatal("missing file fallback")
			}
			return "Mach-O 64-bit executable x86_64", nil
		}
		return good(ctx, args, env)
	}}
	_, err := m.SelectXcode(context.Background(), testEndpoint, "/Applications/Xcode'$(touch-pwned).app")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(calls[2][6], `Xcode'"'"'$(touch-pwned).app`) {
		t.Fatalf("unsafe quote: %s", calls[2][6])
	}
}
func TestSync(t *testing.T) {
	m := hostManager(t)
	var calls [][]string
	m.Run = func(_ context.Context, args, _ []string) (string, error) {
		calls = append(calls, append([]string(nil), args...))
		return "", nil
	}
	xip := filepath.Join(t.TempDir(), "Xcode test'26.xip")
	dmg := filepath.Join(t.TempDir(), "runtime.dmg")
	for _, f := range []string{xip, dmg} {
		if err := os.WriteFile(f, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	opts := SyncOptions{Tools: true, AppleTools: true, Pool: true, XcodeXIP: xip, RuntimeDMG: dmg, DownloadRuntime: true, DryRun: true}
	p, err := m.Sync(context.Background(), testEndpoint, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 0 || len(p.Executed) != 0 {
		t.Fatal("dry-run executed commands")
	}
	if len(p.StagedFiles) != 2 || p.StagedFiles[0] != "~/.blackburn/downloads/"+filepath.Base(xip) {
		t.Fatalf("staging: %+v", p)
	}
	want := []string{"prepare", "stage_xcode", "stage_runtime", "sync_guest", "tools", "apple-tools", "xcode", "runtime", "pool"}
	for i, step := range p.Steps {
		if step.Name != want[i] {
			t.Fatalf("wrong step %d: %+v", i, step)
		}
		if strings.Contains(strings.Join(step.Command, " "), "~/Downloads") {
			t.Fatal("TCC folder used")
		}
	}
	opts.DryRun = false
	executed, err := m.Sync(context.Background(), testEndpoint, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(executed.Executed, want) {
		t.Fatalf("executed: %v", executed.Executed)
	}
}
func TestSyncRuntimeAndFailure(t *testing.T) {
	m := &Manager{Root: t.TempDir(), Home: t.TempDir()}
	xip := filepath.Join(m.Home, "Xcode.xip")
	if err := os.WriteFile(xip, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := m.Sync(context.Background(), testEndpoint, SyncOptions{DownloadRuntime: true, XcodeXIP: "~/Xcode.xip", DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(p.Steps[1].Command, " "), xip) || p.Steps[len(p.Steps)-1].Name != "runtime" {
		t.Fatalf("home expansion or runtime plan: %+v", p.Steps)
	}
	calls := 0
	m.Run = func(context.Context, []string, []string) (string, error) {
		calls++
		if calls == 2 {
			return "failed", errors.New("exit 1")
		}
		return "", nil
	}
	p, err = m.Sync(context.Background(), testEndpoint, SyncOptions{Tools: true})
	if err == nil || calls != 2 || !reflect.DeepEqual(p.Executed, []string{"prepare"}) {
		t.Fatalf("did not stop on failure: %+v %v", p, err)
	}
}
func TestRepair(t *testing.T) {
	calls := 0
	m := &Manager{Run: func(context.Context, []string, []string) (string, error) { calls++; return "", nil }}
	planned, err := m.Repair(context.Background(), testEndpoint, true)
	if err != nil || calls != 0 || len(planned) != 1 || !strings.Contains(planned[0], "blackburn-guest base") {
		t.Fatalf("dry run: %v %v %d", planned, err, calls)
	}
	done, err := m.Repair(context.Background(), testEndpoint, false)
	if err != nil || !reflect.DeepEqual(done, planned) || calls != 2 {
		t.Fatalf("repair: %v %v %d", done, err, calls)
	}
	m.Run = func(context.Context, []string, []string) (string, error) { return "guest failed", errors.New("exit 1") }
	if _, err := m.Repair(context.Background(), testEndpoint, false); err == nil {
		t.Fatal("ignored repair failure")
	}
}
func TestInvalidEndpoint(t *testing.T) {
	m := &Manager{Run: func(context.Context, []string, []string) (string, error) {
		t.Fatal("executed invalid endpoint")
		return "", nil
	}}
	for _, alias := range []string{"", "-oProxyCommand=oops", "mac\nother", "mac\x00other"} {
		ep := config.Endpoint{SSH: alias}
		if _, err := m.Status(context.Background(), ep); err == nil {
			t.Fatal("Status accepted invalid endpoint")
		}
		if _, err := m.SelectXcode(context.Background(), ep, "/Applications/Xcode.app"); err == nil {
			t.Fatal("Select accepted invalid endpoint")
		}
		if _, err := m.Sync(context.Background(), ep, SyncOptions{}); err == nil {
			t.Fatal("Sync accepted invalid endpoint")
		}
		if _, err := m.Repair(context.Background(), ep, true); err == nil {
			t.Fatal("Repair accepted invalid endpoint")
		}
	}
}

func TestAppleToolsUseEmbeddedGuestProvisioner(t *testing.T) {
	m := hostManager(t)
	var calls [][]string
	m.Run = func(_ context.Context, args, _ []string) (string, error) {
		calls = append(calls, append([]string(nil), args...))
		return "", nil
	}
	plan, err := m.Sync(context.Background(), testEndpoint, SyncOptions{AppleTools: true})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(plan.Executed, []string{"prepare", "sync_guest", "apple-tools"}) {
		t.Fatalf("guest provisioning steps: %+v", plan.Executed)
	}
	joined := ""
	for _, call := range calls {
		joined += strings.Join(call, " ") + "\n"
	}
	if !strings.Contains(joined, "$HOME/.blackburn/blackburn-guest") {
		t.Fatalf("guest helper routing: %s", joined)
	}
}

func TestArches(t *testing.T) {
	for _, tc := range []struct {
		output string
		want   []string
	}{
		{"x86_64 arm64", []string{"x86_64", "arm64"}},
		{"/Applications/Xcode-x86_64.app/bin: Mach-O 64-bit executable arm64", []string{"arm64"}},
		{"/Applications/Xcode-x86_64.app/bin: cannot open (No such file)", nil},
		{"/Applications/Xcode-x86_64.app/bin: ASCII text", nil},
		{"Mach-O 64-bit executable arm64e", []string{"arm64e"}},
	} {
		if got := arches(tc.output); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("arches(%q) = %v, want %v", tc.output, got, tc.want)
		}
	}
}

func TestFastlaneProbeSkipsUpdateChangelog(t *testing.T) {
	m := hostManager(t)
	var calls [][]string
	m.Run = healthyRun(t, "x86_64", &calls)
	if _, err := m.Status(context.Background(), testEndpoint); err != nil {
		t.Fatal(err)
	}
	for _, args := range calls {
		cmd := args[len(args)-1]
		if strings.Contains(cmd, "fastlane --version") {
			if !strings.Contains(cmd, "FASTLANE_SKIP_UPDATE_CHECK=1 FASTLANE_HIDE_CHANGELOG=1 fastlane --version") {
				t.Fatal(cmd)
			}
			return
		}
	}
	t.Fatal("missing fastlane probe")
}
