package toolchain

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"blackburn/internal/config"
)

var testEndpoint = config.Endpoint{SSH: "test-mac", Architecture: "x86_64"}

func healthyRun(t *testing.T, slices string, calls *[][]string) Runner {
	t.Helper()
	return func(_ context.Context, args, env []string) (string, error) {
		*calls = append(*calls, append([]string(nil), args...))
		if args[0] != "ssh" {
			return "", nil
		}
		if !reflect.DeepEqual(args[:7], []string{"ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=5", "test-mac", args[6]}) {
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
	m.Run = healthyRun(t, "x86_64", &calls)
	xip := filepath.Join(t.TempDir(), "Xcode test'26.xip")
	dmg := filepath.Join(t.TempDir(), "runtime.dmg")
	opts := SyncOptions{Tools: true, AppleTools: true, Pool: true, XcodeXIP: xip, RuntimeDMG: dmg, DownloadRuntime: true, DryRun: true}
	p, err := m.Sync(context.Background(), testEndpoint, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 0 || len(p.Executed) != 0 {
		t.Fatal("dry-run executed commands")
	}
	if len(p.StagedFiles) != 2 || p.StagedFiles[0] != "~/.macbox/downloads/"+filepath.Base(xip) {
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
	if _, err = m.Sync(context.Background(), testEndpoint, opts); err == nil || len(calls) != 0 {
		t.Fatal("did not validate files before mutations")
	}
	for _, f := range []string{xip, dmg} {
		if err := os.WriteFile(f, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	executed, err := m.Sync(context.Background(), testEndpoint, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(executed.Executed, want) {
		t.Fatalf("executed: %v", executed.Executed)
	}
	for i, step := range p.Steps {
		if !reflect.DeepEqual(calls[i], step.Command) {
			t.Fatalf("command %d differs from plan", i)
		}
	}
}
func TestSyncRuntimeAndFailure(t *testing.T) {
	m := &Manager{Root: t.TempDir(), Home: t.TempDir()}
	p, err := m.Sync(context.Background(), testEndpoint, SyncOptions{DownloadRuntime: true, XcodeXIP: "~/Xcode.xip", DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if p.Steps[1].Command[3] != filepath.Join(m.Home, "Xcode.xip") {
		t.Fatalf("home not expanded: %+v", p.Steps[1])
	}
	if p.Steps[len(p.Steps)-1].Name != "runtime" {
		t.Fatal("missing runtime download")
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
	if err != nil || calls != 0 || len(planned) != 5 {
		t.Fatalf("dry run: %v %v %d", planned, err, calls)
	}
	for _, part := range []string{"METAL_ERROR_MODE", "NSGlobalDomain", "DevToolsSecurity -enable", "-runFirstLaunch", "macbox-guest base"} {
		if !strings.Contains(strings.Join(planned, "\n"), part) {
			t.Fatalf("missing repair %s", part)
		}
	}
	done, err := m.Repair(context.Background(), testEndpoint, false)
	if err != nil || !reflect.DeepEqual(done, planned) || calls != len(planned) {
		t.Fatalf("repair: %v %v %d", done, err, calls)
	}
	m.Run = func(context.Context, []string, []string) (string, error) { return "sudo failed", errors.New("exit 1") }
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

// Exercise the guest function with local command stubs; no downloads or macOS mutations.
func TestAppleToolsInstaller(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash unavailable")
	}
	if _, err := exec.LookPath("shasum"); err != nil {
		t.Skip("shasum unavailable")
	}
	guest, err := filepath.Abs("../../macbox/guest/macbox-guest")
	if err != nil {
		t.Fatal(err)
	}
	source, err := os.ReadFile(guest)
	if err != nil {
		t.Fatal(err)
	}
	prefix, _, ok := strings.Cut(string(source), "\ncase \"${1:-help}\" in")
	if !ok {
		t.Fatal("guest dispatcher not found")
	}
	for _, checksum := range []string{"", "valid", "invalid"} {
		t.Run(checksum, func(t *testing.T) {
			home := t.TempDir()
			script := prefix + `
XCODEPROJ_VERSION=1.27.0 FASTLANE_VERSION=2.228.0 XCODEGEN_VERSION=2.44.1
mkdir -p "$DL" "$MB/bin" "$HOME/.local/portable-ruby/current/bin"
cat > "$HOME/.local/portable-ruby/current/bin/gem" <<'GEM'
#!/bin/bash
if [ "$1" = list ]; then exit 1; fi
printf '%s\n' "$*" >> "$HOME/gem.log"
GEM
chmod +x "$HOME/.local/portable-ruby/current/bin/gem"
curl() {
  printf 'download\n' >> "$HOME/download.log"
  while [ "$#" -gt 0 ]; do
    if [ "$1" = -o ]; then printf archive > "$2"; return; fi
    shift
  done
  return 1
}
unzip() {
  local dest="$4/xcodegen"
  mkdir -p "$dest/bin" "$dest/share/xcodegen/SettingPresets"
  printf '#!/bin/bash\necho "Version: 2.44.1"\n' > "$dest/bin/xcodegen"
  printf presets > "$dest/share/xcodegen/SettingPresets/preset.yml"
}
ditto() { mkdir -p "$2"; cp -R "$1/." "$2/"; }
case "$TEST_CHECKSUM" in
  valid) XCODEGEN_SHA256="$(printf archive | shasum -a 256 | cut -d' ' -f1)" ;;
  invalid) XCODEGEN_SHA256=bad ;;
  *) XCODEGEN_SHA256="" ;;
esac
tools_apple_cli
tools_apple_cli
`
			cmd := exec.Command("bash", "-c", script, guest)
			cmd.Env = append(os.Environ(), "HOME="+home, "TEST_CHECKSUM="+checksum)
			out, err := cmd.CombinedOutput()
			if checksum == "invalid" {
				if err == nil || !strings.Contains(string(out), "checksum mismatch") {
					t.Fatalf("checksum not enforced: %v %s", err, out)
				}
				if _, err := os.Stat(filepath.Join(home, ".macbox/bin/xcodegen")); !os.IsNotExist(err) {
					t.Fatal("installed invalid archive")
				}
				return
			}
			if err != nil {
				t.Fatalf("installer: %v: %s", err, out)
			}
			downloads, err := os.ReadFile(filepath.Join(home, "download.log"))
			if err != nil || string(downloads) != "download\n" {
				t.Fatalf("installer downloaded twice: %q %v", downloads, err)
			}
			gems, err := os.ReadFile(filepath.Join(home, "gem.log"))
			if err != nil {
				t.Fatal(err)
			}
			for _, gem := range []string{"xcodeproj -v 1.27.0", "fastlane -v 2.228.0"} {
				if !strings.Contains(string(gems), "install --user-install --no-document "+gem) {
					t.Fatalf("missing portable gem install: %s", gems)
				}
			}
			if _, err := os.Stat(filepath.Join(home, ".macbox/share/xcodegen/SettingPresets/preset.yml")); err != nil {
				t.Fatalf("missing XcodeGen presets: %v", err)
			}
		})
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
