package rn

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func put(t *testing.T, root, path, body string) {
	t.Helper()
	path = filepath.Join(root, path)
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(path, []byte(body), 0600); e != nil {
		t.Fatal(e)
	}
}
func TestDetect(t *testing.T) {
	for _, flavor := range []string{"expo-managed", "expo-bare", "bare-rn"} {
		t.Run(flavor, func(t *testing.T) {
			d := t.TempDir()
			deps := `"react-native":"0.81.1"`
			if flavor != "bare-rn" {
				deps += `,"expo":"~54.0.0"`
			}
			put(t, d, "package.json", `{"name":"@scope/my-app","devDependencies":{`+deps+`}}`)
			put(t, d, "app.json", `{"name":"NativeApp","displayName":"Native App","expo":{"name":"Expo App","slug":"expo-app","ios":{"bundleIdentifier":"org.example.app"},"newArchEnabled":true,"jsEngine":"jsc"}}`)
			if flavor != "expo-managed" {
				put(t, d, "ios/NativeApp.xcodeproj/project.pbxproj", "")
				put(t, d, "ios/NativeApp.xcworkspace/contents.xcworkspacedata", "")
				put(t, d, "ios/Pods.xcworkspace/contents.xcworkspacedata", "")
				put(t, d, "ios/Podfile", "")
				put(t, d, "ios/Podfile.properties.json", `{"newArchEnabled":"false","hermesEnabled":true}`)
			}
			p, e := Detect(d)
			if e != nil {
				t.Fatal(e)
			}
			if p.Flavor != flavor || p.BundleID != "org.example.app" || p.SchemaVersion != 1 || p.ReactNativeVersion != "0.81.1" {
				t.Fatalf("%+v", p)
			}
			if flavor == "expo-managed" {
				if !p.NewArchEnabled || p.HermesEnabled || p.Scheme != "expo-app" {
					t.Fatal(p)
				}
			} else if p.NewArchEnabled || !p.HermesEnabled || !p.HasPodfile || p.Scheme != "NativeApp" {
				t.Fatal(p)
			}
			if flavor != "bare-rn" && p.ExpoSDKMajor != 54 {
				t.Fatal(p.ExpoSDKMajor)
			}
		})
	}
	d := t.TempDir()
	if _, e := Detect(d); !errors.Is(e, ErrNotReactNative) {
		t.Fatal(e)
	}
	put(t, d, "package.json", `{"dependencies":{"react":"1"}}`)
	if _, e := Detect(d); !errors.Is(e, ErrNotReactNative) {
		t.Fatal(e)
	}
	put(t, d, "package.json", `{`)
	if _, e := Detect(d); e == nil {
		t.Fatal("malformed JSON accepted")
	}
}
func TestDetectMonorepoAndPlist(t *testing.T) {
	root := t.TempDir()
	d := filepath.Join(root, "apps/mobile")
	put(t, root, "pnpm-lock.yaml", "")
	put(t, root, ".git/HEAD", "")
	put(t, d, "package.json", `{"name":"@scope/Mobile App","dependencies":{"react-native":"0.81"}}`)
	put(t, d, "ios/Mobile/Info.plist", `<?xml version="1.0"?><plist><dict><key>CFBundleIdentifier</key><string>org.example.native</string><key>CFBundleDisplayName</key><string>Mobile</string></dict></plist>`)
	put(t, d, "ios/Podfile.properties.json", `{"newArchEnabled":true,"expo.jsEngine":"jsc"}`)
	p, e := Detect(d)
	if e != nil {
		t.Fatal(e)
	}
	if p.Lockfile != filepath.Join(root, "pnpm-lock.yaml") || p.PackageManager != "pnpm" || p.BundleID != "org.example.native" || p.DisplayName != "Mobile" || !p.NewArchEnabled || p.HermesEnabled || p.Scheme != "scopeMobileApp" {
		t.Fatal(p)
	}
	put(t, d, ".git/HEAD", "")
	p, e = Detect(d)
	if e != nil || p.Lockfile != "" {
		t.Fatal(p, e)
	}
}
func TestCommands(t *testing.T) {
	for _, flavor := range []string{"expo-managed", "expo-bare", "bare-rn"} {
		got := StartCommand(ProjectInfo{Flavor: flavor}, 8101, true, true)
		want := []string{"npx", "expo", "start", "--localhost", "--port", "8101", "--go", "--clear"}
		if flavor == "bare-rn" {
			want = []string{"npx", "react-native", "start", "--host", "127.0.0.1", "--port", "8101", "--reset-cache"}
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatal(got)
		}
	}
	want := []string{"ssh", "-N", "-o", "BatchMode=yes", "-o", "ExitOnForwardFailure=yes", "-o", "ServerAliveInterval=30", "-o", "ControlMaster=no", "-R", "127.0.0.1:8101:127.0.0.1:8101", "macbox"}
	if got := TunnelCommand("macbox", 8101); !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}
func TestMetroLifecycle(t *testing.T) {
	ctx := context.Background()
	alive := map[int]bool{}
	calls := 0
	m := MetroManager{StateDir: t.TempDir(), ProcessAlive: func(pid int) bool { return alive[pid] }, Probe: func(_ context.Context, url string) bool { return strings.HasSuffix(url, ":8101/status") }, StartProc: func(_ string, _ []string, _ string, args []string) (int, error) {
		calls++
		alive[calls] = true
		return calls, nil
	}, StopProc: func(pid int) error { alive[pid] = false; return nil }}
	info := ProjectInfo{Dir: t.TempDir(), Flavor: "bare-rn"}
	if _, e := m.Start(ctx, info, "macbox", 0, true, false); e == nil || calls != 0 {
		t.Fatal("Expo Go accepted", e)
	}
	s, e := m.Start(ctx, info, "macbox", 0, false, false)
	if e != nil || s.PID != 1 || s.TunnelPID != 2 {
		t.Fatal(s, e)
	}
	if _, e = m.Status(ctx, info); e != nil {
		t.Fatal(e)
	}
	if _, e = m.Start(ctx, info, "macbox", 0, false, false); e != nil || calls != 2 {
		t.Fatal(e, calls)
	}
	if e = m.Stop(ctx, info); e != nil {
		t.Fatal(e)
	}
	if alive[1] || alive[2] {
		t.Fatal(alive)
	}
	if _, e = m.Status(ctx, info); !os.IsNotExist(e) {
		t.Fatal(e)
	}
	if e = m.Stop(ctx, info); e != nil {
		t.Fatal(e)
	}
	m.StartProc = func(_ string, _ []string, _ string, args []string) (int, error) {
		if args[0] == "ssh" {
			return 0, errors.New("SSH failed")
		}
		alive[3] = true
		return 3, nil
	}
	if _, e = m.Start(ctx, info, "macbox", 0, false, false); e == nil || alive[3] {
		t.Fatal("failed tunnel leaked Metro", e)
	}
}
func planText(p BuildPlan) string {
	var s []string
	for _, c := range p.Commands {
		s = append(s, strings.Join(c, " "))
	}
	return strings.Join(s, "\n")
}
func TestPipeline(t *testing.T) {
	ctx := context.Background()
	info := ProjectInfo{Dir: t.TempDir(), Name: "Demo", Scheme: "Demo", Flavor: "expo-managed", PackageManager: "npm"}
	calls := [][]string{}
	p := Pipeline{Run: func(_ context.Context, args, env []string) (string, error) {
		calls = append(calls, args)
		if args[0] == "ssh" && strings.Contains(args[len(args)-1], "xcodebuild") {
			return "APP_PATH=/tmp/Demo.app\nBUNDLE_ID=org.demo\nINSTALLED=1\nLAUNCHED=1\n", nil
		}
		return "", nil
	}}
	pre, e := p.Prebuild(ctx, info, "macbox", PrebuildOptions{Clean: true, Pods: true, RNFromSource: true, DryRun: true})
	if e != nil {
		t.Fatal(e)
	}
	for _, want := range []string{"--exclude ios/", "shasum -a 256", ".blackburn-deps.sum", "npm install", "expo prebuild -p ios --no-install --clean", "LANG=en_US.UTF-8", "pod install", "RCT_USE_PREBUILT_RNCORE=0 RCT_USE_RN_DEP=0"} {
		if !strings.Contains(planText(pre), want) {
			t.Fatal("missing", want, planText(pre))
		}
	}
	if len(calls) != 0 {
		t.Fatal("dry run executed")
	}
	if _, e = p.Prebuild(ctx, info, "macbox", PrebuildOptions{Pods: true}); e != nil || len(calls) != 3 {
		t.Fatal(e, calls)
	}
	calls = nil
	plan, e := p.Build(ctx, info, "macbox", BuildOptions{UDID: "SIM-1", DryRun: true})
	if e != nil {
		t.Fatal(e)
	}
	for _, want := range []string{"-sdk iphonesimulator", "-destination 'id=SIM-1'", "RCT_METRO_PORT=8101", "COMPILER_INDEX_STORE_ENABLE=NO", "xcrun simctl install 'SIM-1'", "RCT_jsLocation '127.0.0.1:8101'", "xcrun simctl launch 'SIM-1'"} {
		if !strings.Contains(planText(plan), want) {
			t.Fatal("missing", want)
		}
	}
	if len(calls) != 0 || plan.Installed {
		t.Fatal(plan, calls)
	}
	for _, cmd := range plan.Commands {
		if cmd[0] == "ssh" {
			if out, e := exec.Command("bash", "-n", "-c", cmd[len(cmd)-1]).CombinedOutput(); e != nil {
				t.Fatal(e, string(out))
			}
		}
	}
	result, e := p.Build(ctx, info, "macbox", BuildOptions{UDID: "SIM-1"})
	if e != nil || len(calls) != 3 || !result.Installed || !result.Launched || result.BundleID != "org.demo" || result.AppPath != "/tmp/Demo.app" {
		t.Fatal(result, e, calls)
	}
	plan, e = p.Build(ctx, info, "macbox", BuildOptions{Target: "device", Configuration: "Release", Xcconfig: "a'b.xcconfig", DryRun: true})
	if e != nil {
		t.Fatal(e)
	}
	text := planText(plan)
	if !strings.Contains(text, "-sdk iphoneos") || !strings.Contains(text, "generic/platform=iOS") || strings.Contains(text, "simctl install") || !strings.Contains(text, "-xcconfig 'a'\"'\"'b.xcconfig'") {
		t.Fatal(text)
	}
	p.Run = func(context.Context, []string, []string) (string, error) {
		return "failure", errors.New("rsync failure")
	}
	if _, e = p.Build(ctx, info, "macbox", BuildOptions{}); e == nil {
		t.Fatal("execution failure ignored")
	}
	info.Flavor = "bare-rn"
	plan, e = p.Prebuild(ctx, info, "macbox", PrebuildOptions{Pods: true, DryRun: true})
	if e != nil || strings.Contains(planText(plan), "expo prebuild") {
		t.Fatal(plan, e)
	}
	if _, e = p.Build(ctx, info, "-bad", BuildOptions{DryRun: true}); e == nil {
		t.Fatal("bad host accepted")
	}
}

func TestGuestBuildScriptExecution(t *testing.T) {
	home := t.TempDir()
	tools := filepath.Join(home, ".bun/bin")
	tool := func(name, body string) {
		put(t, tools, name, "#!/bin/bash\nset -eu\n"+body)
		if e := os.Chmod(filepath.Join(tools, name), 0700); e != nil {
			t.Fatal(e)
		}
	}
	tool("npm", `echo npm >> "$HOME/calls"; mkdir -p node_modules`)
	tool("pod", `echo pod >> "$HOME/calls"`)
	tool("npx", `echo npx >> "$HOME/calls"; mkdir -p ios/Generated.xcworkspace`)
	tool("xcodebuild", `echo xcodebuild >> "$HOME/calls"
mkdir -p ../.blackburn-build
case "$*" in *-showBuildSettings*) printf '[{"buildSettings":{"TARGET_BUILD_DIR":"/tmp","FULL_PRODUCT_NAME":"Demo.app"}}]' ;; esac`)
	info := ProjectInfo{Dir: t.TempDir(), Flavor: "expo-managed", PackageManager: "npm", Scheme: "Demo"}
	plan, e := (Pipeline{}).Build(context.Background(), info, "macbox", BuildOptions{DryRun: true})
	if e != nil {
		t.Fatal(e)
	}
	workspace := filepath.Join(home, strings.TrimPrefix(plan.RemoteDir, "~/"))
	put(t, workspace, "package.json", `{"name":"demo"}`)
	// Substitute only PlistBuddy, which cannot exist on this Linux host.
	script := strings.ReplaceAll(plan.Commands[2][4], "/usr/libexec/PlistBuddy -c 'Print :CFBundleIdentifier'", "printf org.demo --")
	for i := 0; i < 2; i++ {
		cmd := exec.Command("bash", "-c", script)
		cmd.Env = append(os.Environ(), "HOME="+home)
		if out, e := cmd.CombinedOutput(); e != nil {
			t.Fatal(e, string(out), script)
		}
	}
	b, e := os.ReadFile(filepath.Join(home, "calls"))
	if e != nil {
		t.Fatal(e)
	}
	if strings.Count(string(b), "npm\n") != 1 || strings.Count(string(b), "xcodebuild\n") != 4 {
		t.Fatal(string(b))
	}
	put(t, workspace, "package.json", `{"name":"changed"}`)
	cmd := exec.Command("bash", "-c", script)
	cmd.Env = append(os.Environ(), "HOME="+home)
	if out, e := cmd.CombinedOutput(); e != nil {
		t.Fatal(e, string(out))
	}
	b, _ = os.ReadFile(filepath.Join(home, "calls"))
	if strings.Count(string(b), "npm\n") != 2 {
		t.Fatal("dependency cache ignored manifest change", string(b))
	}
}

func TestSimulatorHelperBareDetection(t *testing.T) {
	source, e := os.ReadFile("../../macbox/sims/bin/mac-sim")
	if e != nil {
		t.Fatal(e)
	}
	s := string(source)
	start := strings.Index(s, "detect_app_dir() {")
	end := strings.Index(s[start:], "\nsdk_major() {")
	if start < 0 || end < 0 {
		t.Fatal("helper missing")
	}
	root := t.TempDir()
	put(t, root, "packages/native/package.json", `{"dependencies":{"react-native":"0.81"}}`)
	script := "log() { echo \"$*\" >&2; }; ROOT=" + quote(root) + "\n" + s[start:start+end] + "\ndetect_app_dir\n"
	out, e := exec.Command("bash", "-c", script).CombinedOutput()
	if e != nil || strings.TrimSpace(string(out)) != "packages/native" {
		t.Fatal(e, string(out))
	}
}

func TestRemoteHelperBareBuild(t *testing.T) {
	source, e := os.ReadFile("../../macbox/sims/bin/mac-sim-remote")
	if e != nil {
		t.Fatal(e)
	}
	for _, conf := range []string{"Debug", "Release"} {
		t.Run(conf, func(t *testing.T) {
			home := t.TempDir()
			bin := filepath.Join(home, ".macbox/bin")
			app := filepath.Join(home, "src")
			tool := func(name, body string) {
				put(t, bin, name, "#!/bin/bash\nset -eu\n"+body)
				if e := os.Chmod(filepath.Join(bin, name), 0700); e != nil {
					t.Fatal(e)
				}
			}
			tool("npm", `echo npm >> "$HOME/calls"; mkdir -p node_modules`)
			tool("pod", `echo pod >> "$HOME/calls"; mkdir -p Demo.xcworkspace`)
			tool("npx", `echo unexpected-expo >> "$HOME/calls"; exit 1`)
			tool("xcodebuild", `echo "xcodebuild $*" >> "$HOME/calls"
while [ "$#" -gt 0 ]; do case "$1" in -derivedDataPath) shift; dd="$1" ;; -configuration) shift; conf="$1" ;; esac; shift; done
mkdir -p "$dd/Build/Products/$conf-iphonesimulator/Demo.app"`)
			tool("xcrun", `echo "xcrun $*" >> "$HOME/calls"`)
			tool("plistbuddy", `echo org.demo`)
			put(t, app, "package.json", `{"dependencies":{"react-native":"0.81"}}`)
			put(t, app, "ios/Podfile", "")
			script := strings.ReplaceAll(string(source), "/usr/libexec/PlistBuddy", quote(filepath.Join(bin, "plistbuddy")))
			cmd := exec.Command("bash", "-c", script, "helper", "build", app, ".", "SIM-1", "8101", conf, "bare-rn")
			cmd.Env = append(os.Environ(), "HOME="+home)
			out, e := cmd.CombinedOutput()
			if e != nil || !strings.Contains(string(out), "BUNDLE_ID=org.demo") {
				t.Fatal(e, string(out))
			}
			b, _ := os.ReadFile(filepath.Join(home, "calls"))
			calls := string(b)
			if strings.Contains(calls, "unexpected-expo") || !strings.Contains(calls, "pod\n") || !strings.Contains(calls, "-workspace "+app+"/ios/Demo.xcworkspace") || !strings.Contains(calls, "-configuration "+conf) || !strings.Contains(calls, "simctl install SIM-1") {
				t.Fatal(calls)
			}
			if strings.Contains(calls, "RCT_jsLocation 127.0.0.1:8101") != (conf == "Debug") {
				t.Fatal(calls)
			}
		})
	}
}

func TestSimulatorHelperMetroCommands(t *testing.T) {
	b, e := os.ReadFile("../../macbox/sims/bin/mac-sim")
	if e != nil {
		t.Fatal(e)
	}
	s := string(b)
	start := strings.Index(s, "start_metro() {")
	end := strings.Index(s[start:], "\n# This checkout's folder name")
	for _, expo := range []bool{false, true} {
		t.Run(map[bool]string{false: "bare", true: "expo"}[expo], func(t *testing.T) {
			d := t.TempDir()
			deps := `{"dependencies":{"react-native":"0.81"}}`
			if expo {
				deps = `{"dependencies":{"expo":"54"}}`
			}
			put(t, d, "package.json", deps)
			script := `die() { echo "$*" >&2; exit 1; }
stop_metro() { :; }
systemd-run() { printf '%s\n' "$*" >> "$DEV_DIR/calls"; }
curl() { echo packager-status:running; }
on_mac() { echo packager-status:running; }
unit_active() { return 0; }
DEV_DIR=` + quote(d) + `
METRO_UNIT=metro TUNNEL_UNIT=tunnel PORT=8101 HOST=macbox
` + s[start:start+end] + "\nstart_metro " + quote(d) + "\n"
			cmd := exec.Command("bash", "-c", script)
			if out, e := cmd.CombinedOutput(); e != nil {
				t.Fatal(e, string(out))
			}
			b, _ := os.ReadFile(filepath.Join(d, "calls"))
			want := "npx react-native start --host 127.0.0.1 --port 8101"
			if expo {
				want = "npx expo start --localhost --port 8101"
			}
			if !strings.Contains(string(b), want) {
				t.Fatal(string(b))
			}
			if !expo {
				cmd = exec.Command("bash", "-c", script[:strings.LastIndex(script, "\nstart_metro ")]+"\nstart_metro "+quote(d)+" --go\n")
				out, e := cmd.CombinedOutput()
				if e == nil || !strings.Contains(string(out), "MODE=go requires Expo") {
					t.Fatal(e, string(out))
				}
			}
		})
	}
}
