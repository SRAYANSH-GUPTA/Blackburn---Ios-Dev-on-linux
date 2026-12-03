package ecosystem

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

func fixture(t *testing.T, dir, path, body string) {
	t.Helper()
	p := filepath.Join(dir, path)
	if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(p, []byte(body), 0600); e != nil {
		t.Fatal(e)
	}
}
func endpoint(arch string) config.Endpoint {
	return config.Endpoint{Provider: "blackburn", SSH: "blackburn", Architecture: arch}
}
func kmpFixture(t *testing.T) KMPProject {
	t.Helper()
	dir := t.TempDir()
	fixture(t, dir, "shared/build.gradle.kts", `plugins { kotlin("multiplatform") }; kotlin { iosX64(); iosArm64(); iosSimulatorArm64() }`)
	if e := os.MkdirAll(filepath.Join(dir, "iosApp", "Sample.xcodeproj"), 0700); e != nil {
		t.Fatal(e)
	}
	p, e := DetectKMP(dir)
	if e != nil {
		t.Fatal(e)
	}
	return p
}
func TestDetectKMP(t *testing.T) {
	for _, tc := range []struct {
		name, file, body string
		want             bool
	}{
		{"root", "build.gradle.kts", `plugins { kotlin("multiplatform") }; kotlin { iosX64(); iosArm64() }`, true},
		{"compose", "composeApp/build.gradle.kts", `plugins { id("org.jetbrains.kotlin.multiplatform") }; kotlin { iosSimulatorArm64() }`, true},
		{"groovy", "build.gradle", `plugins { id 'org.jetbrains.kotlin.multiplatform' }; kotlin { iosArm64() }`, true},
		{"missing plugin", "build.gradle.kts", `kotlin { iosX64() }`, false},
		{"missing ios", "build.gradle.kts", `plugins { kotlin("multiplatform") }; kotlin { jvm() }`, false},
		{"comment", "build.gradle.kts", `// kotlin("multiplatform") iosX64()`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			fixture(t, dir, tc.file, tc.body)
			p, e := DetectKMP(dir)
			if !tc.want {
				if !errors.Is(e, ErrNotKMP) {
					t.Fatalf("error: %v", e)
				}
				return
			}
			if e != nil || p.SchemaVersion != 1 || len(p.Targets) == 0 {
				t.Fatalf("%+v %v", p, e)
			}
			if tc.name == "compose" && p.GradleTask != ":composeApp:linkDebugFrameworkIosSimulatorArm64" {
				t.Fatal(p.GradleTask)
			}
		})
	}
	p := kmpFixture(t)
	if p.Scheme != "Sample" || p.IOSAppDir == "" || p.Project == "" || p.GradleTask != ":shared:linkDebugFrameworkIosX64" {
		t.Fatalf("%+v", p)
	}
	fixture(t, p.Dir, "iosApp/Sample.xcworkspace/contents.xcworkspacedata", "")
	p, e := DetectKMP(p.Dir)
	if e != nil || p.Workspace == "" {
		t.Fatalf("%+v %v", p, e)
	}
	if _, e = DetectKMP(t.TempDir()); !errors.Is(e, ErrNotKMP) {
		t.Fatal(e)
	}
}
func TestBuildKMP(t *testing.T) {
	p := kmpFixture(t)
	ctx := context.Background()
	for _, tc := range []struct{ arch, target, configuration, task string }{
		{"x86_64", "simulator", "Debug", ":shared:linkDebugFrameworkIosX64"},
		{"arm64", "simulator", "Release", ":shared:linkReleaseFrameworkIosSimulatorArm64"},
		{"x86_64", "device", "Release", ":shared:linkReleaseFrameworkIosArm64"},
		{"auto", "simulator", "Debug", "uname -m"},
	} {
		t.Run(tc.arch+tc.target, func(t *testing.T) {
			calls := 0
			r := KMPRunner{Run: func(context.Context, []string, []string) (string, error) { calls++; return "ok\n", nil }}
			o := KMPOptions{Target: tc.target, Configuration: tc.configuration, DryRun: true}
			got, e := r.BuildKMP(ctx, endpoint(tc.arch), p, o)
			if e != nil || calls != 0 || len(got.Commands) != 3 {
				t.Fatalf("%+v %v calls %d", got, e, calls)
			}
			if !strings.Contains(got.Commands[2][len(got.Commands[2])-1], tc.task) {
				t.Fatal(got.Commands)
			}
			o.DryRun = false
			got, e = r.BuildKMP(ctx, endpoint(tc.arch), p, o)
			if e != nil || calls != 3 || got.Output != "ok\nok\nok\n" {
				t.Fatalf("%+v %v calls %d", got, e, calls)
			}
		})
	}
	o := KMPOptions{UDID: "test-udid", Launch: true, DryRun: true}
	got, e := BuildKMP(ctx, endpoint("x86_64"), p, o)
	if e != nil {
		t.Fatal(e)
	}
	script := got.Commands[2][len(got.Commands[2])-1]
	for _, want := range []string{"simctl install", "simctl launch", "PlistBuddy", "ARCHS=x86_64", "-project", "settings.json"} {
		if !strings.Contains(script, want) {
			t.Fatal(want, script)
		}
	}
	for _, o := range []KMPOptions{{Target: "bad"}, {Configuration: "bad"}, {Launch: true}, {Launch: true, Target: "device", UDID: "x"}} {
		if _, e := BuildKMP(ctx, endpoint("x86_64"), p, o); e == nil {
			t.Fatalf("accepted %+v", o)
		}
	}
	p.Targets = []string{"iosArm64"}
	if _, e := BuildKMP(ctx, endpoint("arm64"), p, KMPOptions{DryRun: true}); e == nil {
		t.Fatal("accepted missing target")
	}
	boom := errors.New("gradle failed")
	calls := 0
	runner := KMPRunner{Run: func(context.Context, []string, []string) (string, error) { calls++; return "failure", boom }}
	if _, e := runner.BuildKMP(ctx, endpoint("x86_64"), kmpFixture(t), KMPOptions{}); !errors.Is(e, boom) || calls != 1 {
		t.Fatalf("%v %d", e, calls)
	}
}
func TestListDevices(t *testing.T) {
	body := `{"result":{"devices":[{"identifier":"device-id","deviceProperties":{"name":"Phone","osVersionNumber":"18.0"},"hardwareProperties":{"marketingName":"iPhone 16","udid":"udid"},"connectionProperties":{"transportType":"wired","tunnelState":"connected"}}]}}`
	var args []string
	manager := DeviceManager{Env: []string{"TEST=1"}, Run: func(_ context.Context, a, env []string) (string, error) {
		args = a
		if !reflect.DeepEqual(env, []string{"TEST=1"}) {
			t.Fatal(env)
		}
		return body, nil
	}}
	devices, e := manager.ListDevices(context.Background(), endpoint("auto"))
	if e != nil {
		t.Fatal(e)
	}
	want := []PhysicalDevice{{"device-id", "Phone", "iPhone 16", "18.0", "wired", "connected"}}
	if !reflect.DeepEqual(devices, want) || !strings.Contains(args[len(args)-1], "xcrun devicectl list devices --json-output -") {
		t.Fatalf("%+v %v", devices, args)
	}
	for _, bad := range []string{"oops", `{}`, `{"result":{"devices":[{}]}}`} {
		body = bad
		if _, e = manager.ListDevices(context.Background(), endpoint("auto")); e == nil {
			t.Fatal("accepted", bad)
		}
	}
	body = `{"result":{"devices":[]}}`
	devices, e = manager.ListDevices(context.Background(), endpoint("auto"))
	if e != nil || len(devices) != 0 {
		t.Fatalf("%v %v", devices, e)
	}
	body = `{"result":{"devices":[{"hardwareProperties":{"udid":"u","productType":"iPhone17,1"},"connectionProperties":{"pairingState":"paired"}}]}}`
	devices, e = manager.ListDevices(context.Background(), endpoint("auto"))
	if e != nil || devices[0].Identifier != "u" || devices[0].State != "paired" {
		t.Fatalf("%v %v", devices, e)
	}
}
func TestDeviceInstallAndLaunch(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	fixture(t, dir, "Odd ' app.ipa", "zip fixture")
	app := filepath.Join(dir, "Example.app")
	if e := os.Mkdir(app, 0700); e != nil {
		t.Fatal(e)
	}
	calls := 0
	manager := DeviceManager{Run: func(context.Context, []string, []string) (string, error) { calls++; return "ok", nil }}
	for _, artifact := range []string{filepath.Join(dir, "Odd ' app.ipa"), app} {
		r, e := manager.Install(ctx, endpoint("auto"), "device-id", artifact, true)
		if e != nil || calls != 0 || len(r.Commands) != 3 {
			t.Fatalf("%+v %v", r, e)
		}
		script := r.Commands[2][len(r.Commands[2])-1]
		if !strings.Contains(script, "trap 'rm -rf") || !strings.Contains(script, "devicectl device install app --device 'device-id'") {
			t.Fatal(script)
		}
		if strings.HasSuffix(artifact, ".ipa") && !strings.Contains(script, "ditto -x -k") {
			t.Fatal(script)
		}
		r, e = manager.Install(ctx, endpoint("auto"), "device-id", artifact, false)
		if e != nil || calls != 3 || r.Output != "okokok" {
			t.Fatalf("%+v %v %d", r, e, calls)
		}
		calls = 0
	}
	r, e := manager.Launch(ctx, endpoint("auto"), "device-id", "com.example.app", true)
	if e != nil || calls != 0 || !strings.Contains(r.Commands[0][len(r.Commands[0])-1], "device process launch") {
		t.Fatalf("%+v %v", r, e)
	}
	_, e = manager.Launch(ctx, endpoint("auto"), "device-id", "com.example.app", false)
	if e != nil || calls != 1 {
		t.Fatalf("%v %d", e, calls)
	}
	for _, artifact := range []string{filepath.Join(dir, "missing.ipa"), dir} {
		if _, e = manager.Install(ctx, endpoint("auto"), "device-id", artifact, true); e == nil {
			t.Fatal("accepted", artifact)
		}
	}
	if _, e = manager.Launch(ctx, endpoint("auto"), "-bad", "id", true); e == nil {
		t.Fatal("accepted option")
	}
	boom := errors.New("transfer failed")
	calls = 0
	manager.Run = func(context.Context, []string, []string) (string, error) {
		calls++
		if calls == 2 {
			return "", boom
		}
		return "", nil
	}
	if _, e = manager.Install(ctx, endpoint("auto"), "id", app, false); !errors.Is(e, boom) || calls != 3 {
		t.Fatalf("cleanup: %v calls=%d", e, calls)
	}
}
func TestGenerateCI(t *testing.T) {
	for _, provider := range []string{"github-actions", "gitlab-ci"} {
		for _, framework := range []string{"flutter", "react-native", "native"} {
			t.Run(provider+framework, func(t *testing.T) {
				dir := t.TempDir()
				switch framework {
				case "flutter":
					fixture(t, dir, "pubspec.yaml", "name: sample")
				case "react-native":
					fixture(t, dir, "package.json", `{"dependencies":{"expo":"~1"}}`)
				}
				t.Setenv("ASC_KEY_B64", "sentinel-private-key-do-not-write")
				o := CIOptions{Provider: provider, Framework: "auto"}
				r, e := GenerateCI(dir, o)
				if e != nil || !r.Written || r.Framework != framework {
					t.Fatalf("%+v %v", r, e)
				}
				b, e := os.ReadFile(r.Path)
				if e != nil {
					t.Fatal(e)
				}
				body := string(b)
				for _, want := range []string{"ASC_KEY_ID", "ASC_ISSUER_ID", "ASC_KEY_B64", "BLACKBURN_KEYCHAIN_PASSWORD", "BLACKBURN_P12_PASSWORD", "blackburn toolchain status", "blackburn toolchain repair", "blackburn project compliance audit", "blackburn build", "test", "blackburn deploy release", "--track=testflight", "ASC_KEY_PATH", "trap"} {
					if !strings.Contains(body, want) {
						t.Fatalf("missing %s: %s", want, body)
					}
				}
				if strings.Contains(body, "sentinel-private-key") || strings.Contains(body, "BEGIN PRIVATE KEY") {
					t.Fatal("secret leaked")
				}
				refused, e := GenerateCI(dir, o)
				if e == nil || refused.Written {
					t.Fatal("overwrite allowed")
				}
				b2, _ := os.ReadFile(r.Path)
				if string(b2) != body {
					t.Fatal("refusal changed file")
				}
				o.Force = true
				o.Branch = "release"
				o.Track = "appstore"
				r, e = GenerateCI(dir, o)
				if e != nil || !r.Written {
					t.Fatalf("%+v %v", r, e)
				}
				b, _ = os.ReadFile(r.Path)
				if !strings.Contains(string(b), "release") || !strings.Contains(string(b), "--track=appstore") {
					t.Fatal(string(b))
				}
			})
		}
	}
	for _, o := range []CIOptions{{Provider: "bad"}, {Framework: "bad"}, {Branch: "main\ninjected"}, {Track: "bad\n"}, {Track: "${{ secrets.ASC_KEY_B64 }}"}} {
		if _, e := GenerateCI(t.TempDir(), o); e == nil {
			t.Fatalf("accepted %+v", o)
		}
	}
	dir := t.TempDir()
	fixture(t, dir, "package.json", "broken")
	if _, e := GenerateCI(dir, CIOptions{}); e == nil {
		t.Fatal("accepted malformed package.json")
	}
}
func TestEndpointValidation(t *testing.T) {
	ctx := context.Background()
	for _, ep := range []config.Endpoint{{Provider: "direct-ios", SSH: "blackburn"}, {Provider: "blackburn", SSH: "-oBad"}, {Provider: "blackburn", SSH: "host\ninjected"}} {
		if _, e := (DeviceManager{}).Launch(ctx, ep, "id", "com.app", true); e == nil {
			t.Fatal("accepted", ep)
		}
		if _, e := BuildKMP(ctx, ep, KMPProject{}, KMPOptions{DryRun: true}); e == nil {
			t.Fatal("accepted", ep)
		}
	}
}

func TestRemoteShellSyntax(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash unavailable")
	}
	ctx := context.Background()
	p := kmpFixture(t)
	var commands [][]string
	for _, arch := range []string{"auto", "x86_64", "arm64"} {
		r, e := BuildKMP(ctx, endpoint(arch), p, KMPOptions{UDID: "quoted'udid", Launch: true, DryRun: true})
		if e != nil {
			t.Fatal(e)
		}
		commands = append(commands, r.Commands...)
	}
	dir := t.TempDir()
	fixture(t, dir, "quoted'file.ipa", "archive fixture")
	r, e := (DeviceManager{}).Install(ctx, endpoint("auto"), "quoted'id", filepath.Join(dir, "quoted'file.ipa"), true)
	if e != nil {
		t.Fatal(e)
	}
	commands = append(commands, r.Commands...)
	for _, args := range commands {
		if args[0] != "ssh" {
			continue
		}
		cmd := exec.Command(bash, "-n")
		script := args[len(args)-1]
		cmd.Stdin = strings.NewReader(script)
		if out, e := cmd.CombinedOutput(); e != nil {
			t.Fatalf("%v: %s\n%s", e, out, script)
		}
	}
}
