package cli

import (
	"archive/zip"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"blackburn/internal/asc"
	"blackburn/internal/config"
	"blackburn/internal/rn"
	"blackburn/internal/toolchain"
	"blackburn/internal/xcodefree"
)

func nativeFixture(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "Demo")
	if _, err := xcodefree.InitProject(xcodefree.InitOptions{Dir: dir, Name: "Demo", Template: "swiftui"}); err != nil {
		t.Fatal(err)
	}
	return dir
}
func rnFixture(t *testing.T, expo bool) string {
	t.Helper()
	dir := t.TempDir()
	deps := `"react-native":"0.82.0"`
	if expo {
		deps += `,"expo":"54.0.0"`
	}
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"name":"Demo","dependencies":{`+deps+`}}`), 0600); err != nil {
		t.Fatal(err)
	}
	return dir
}
func TestPipelineDryRuns(t *testing.T) {
	native, react, flutter := nativeFixture(t), rnFixture(t, true), ideProject(t)
	stageDir := t.TempDir()
	xip, runtime := filepath.Join(stageDir, "Xcode.xip"), filepath.Join(stageDir, "Runtime.dmg")
	for _, path := range []string{xip, runtime} {
		if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cases := [][]string{
		{"toolchain", "sync", "--tools", "--apple-tools", "--pool", "--xcode=" + xip, "--runtime=" + runtime, "--dry-run", "--json"},
		{"toolchain", "repair", "--dry-run", "--json"},
		{"rn", "prebuild", "--dir=" + react, "--clean", "--pods", "--rn-from-source", "--dry-run", "--json"},
		{"rn", "build", "--dir=" + react, "--scheme=Demo", "--xcconfig=Build.xcconfig", "--configuration=Release", "--target=device", "--port=8201", "--dry-run", "--json"},
		{"rn", "run", "--dir=" + react, "--variant=debug", "--dry-run", "--json"},
		{"rn", "run", "--dir=" + react, "--variant=release", "--dry-run", "--json"},
		{"rn", "run", "--dir=" + react, "--variant=expo-go", "--dry-run", "--json"},
		{"build", "--dir=" + react, "--dry-run", "--json"},
		{"build", "--dir=" + native, "--dry-run", "--json"},
		{"build", "--dir=" + flutter, "--dry-run", "--json"},
		{"test", "--dir=" + native, "--udid=SIM-42", "--dry-run", "--json"},
		{"signing", "init-keychain", "--dry-run", "--json"},
		{"signing", "import-p12", "/tmp/test.p12", "--dry-run", "--json"},
		{"signing", "sync", "--method=match", "--readonly", "--dry-run", "--json"},
	}
	for _, args := range cases {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			a, out, calls := testApp(t)
			if exit := a.Main(args); exit != 0 {
				t.Fatal(exit, a.Err, out.String())
			}
			if len(*calls) != 0 {
				t.Fatal("dry run invoked provider", *calls)
			}
			if !json.Valid(out.Bytes()) {
				t.Fatal(out.String())
			}
			if _, err := os.Stat(a.StateDir); !os.IsNotExist(err) {
				t.Fatal("dry run wrote state", err)
			}
		})
	}
}
func TestPipelineArgumentFailures(t *testing.T) {
	dir := rnFixture(t, false)
	cases := [][]string{
		{"toolchain"}, {"toolchain", "wat"}, {"toolchain", "select"}, {"toolchain", "status", "extra"},
		{"rn"}, {"rn", "info", "--dir=" + t.TempDir()}, {"rn", "build", "--dir=" + dir, "--port=0"}, {"rn", "run", "--dir=" + dir, "--variant=wat"}, {"rn", "run", "--dir=" + dir, "--variant=expo-go"},
		{"project"}, {"project", "capability", "wat"}, {"project", "spm", "wat"},
		{"build", "--dir=" + t.TempDir()}, {"build", "--framework=wat"}, {"build", "--configuration=wat"}, {"logs", "--lines=-1"},
		{"signing", "init-keychain"}, {"signing", "import-p12", "test.p12"}, {"signing", "sync", "--method=wat"},
		{"deploy"}, {"deploy", "auth", "wat"}, {"deploy", "upload"}, {"deploy", "release", "--track=wat"}, {"deploy", "archive", "--method=wat"},
	}
	for _, args := range cases {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			a, out, calls := testApp(t)
			args = append(args, "--json")
			if exit := a.Main(args); exit != 2 {
				t.Fatal(exit, a.Err, out.String())
			}
			if len(*calls) > 0 {
				t.Fatal("invalid input invoked provider", *calls)
			}
			var envelope struct {
				Schema int `json:"schema_version"`
				Error  struct {
					Code string `json:"code"`
				} `json:"error"`
			}
			if err := json.Unmarshal(out.Bytes(), &envelope); err != nil || envelope.Schema != 1 || envelope.Error.Code == "" {
				t.Fatal(out.String(), err)
			}
		})
	}
}
func TestPipelineErrorMapping(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code string
		exit int
	}{{toolchain.ErrIncompatibleArch, "INCOMPATIBLE_ARCH", 3}, {rn.ErrNotReactNative, "INVALID_ARGUMENT", 2}, {asc.ErrIncompatiblePlatform, "INCOMPATIBLE_PLATFORM", 3}} {
		var failure *Failure
		if !errors.As(pipelineError(tc.err), &failure) || failure.Code != tc.code || failure.Exit != tc.exit {
			t.Fatal(failure)
		}
	}
	a, out, calls := testApp(t)
	a.Run = func(_ context.Context, args, env []string) (string, error) {
		*calls = append(*calls, args)
		if strings.Contains(strings.Join(args, " "), "uname -m") {
			return "x86_64", nil
		}
		return "arm64", nil
	}
	if exit := a.Main([]string{"toolchain", "select", "/Applications/Xcode.app", "--json"}); exit != 3 || !strings.Contains(out.String(), "INCOMPATIBLE_ARCH") {
		t.Fatal(exit, out.String())
	}
	for _, args := range *calls {
		if strings.Contains(strings.Join(args, " "), "sudo") {
			t.Fatal("selected incompatible Xcode", args)
		}
	}
}
func TestProjectCommands(t *testing.T) {
	a, out, _ := testApp(t)
	dir := filepath.Join(t.TempDir(), "NewApp")
	cases := [][]string{
		{"project", "init", "NewApp", "--dir=" + dir, "--template=uikit", "--deployment-target=17.0"},
		{"project", "info", "--dir=" + dir},
		{"project", "set", "--dir=" + dir, "--bundle-id=com.test.app", "--display-name=Test", "--version=1.2", "--build-number=8", "--team=TEAM", "--deployment-target=18.0", "--signing-style=Manual"},
		{"project", "capability", "catalog"},
		{"project", "capability", "list", "--dir=" + dir},
		{"project", "spm", "add", "PackageOne", "--url=https://example.com/package.git", "--version=1.0.0", "--product=Library", "--dir=" + dir},
		{"project", "spm", "add", "https://example.com/another.git", "--name=PackageTwo", "--version=2.0.0", "--product=Other", "--dir=" + dir},
		{"project", "spm", "list", "--dir=" + dir},
		{"project", "spm", "remove", "PackageOne", "--dir=" + dir},
	}
	for _, args := range cases {
		out.Reset()
		if exit := a.Main(append(args, "--json")); exit != 0 {
			t.Fatal(args, exit, a.Err, out.String())
		}
		if !json.Valid(out.Bytes()) {
			t.Fatal(out.String())
		}
	}
	summary, err := xcodefree.DetectProject(dir)
	if err != nil || summary.BundleID != "com.test.app" || summary.BuildNumber != "8" {
		t.Fatal(summary, err)
	}
}
func TestProjectRemoteCommands(t *testing.T) {
	dir := nativeFixture(t)
	for _, op := range []string{"generate", "info"} {
		a, out, calls := testApp(t)
		base := a.Run
		a.Run = func(ctx context.Context, args, env []string) (string, error) {
			joined := strings.Join(args, " ")
			if strings.Contains(joined, "-list") {
				*calls = append(*calls, args)
				return `{"project":{"schemes":["Demo"]}}`, nil
			}
			if strings.Contains(joined, "-showBuildSettings") {
				*calls = append(*calls, args)
				return `[{"buildSettings":{"PRODUCT_BUNDLE_IDENTIFIER":"com.test.app"}}]`, nil
			}
			return base(ctx, args, env)
		}
		args := []string{"project", op, "--dir=" + dir, "--json"}
		if op == "info" {
			args = append(args, "--effective")
		}
		if exit := a.Main(args); exit != 0 {
			t.Fatal(exit, a.Err, out.String())
		}
		if len(*calls) == 0 || !strings.Contains(out.String(), "com.test.app") && op == "info" {
			t.Fatal(out.String(), *calls)
		}
	}
}
func TestPipelineLeaseResolution(t *testing.T) {
	dir := nativeFixture(t)
	a, out, calls := testApp(t)
	if exit := a.Main([]string{"test", "--dir=" + dir, "--json"}); exit != 3 || !strings.Contains(out.String(), "SIMULATOR_REQUIRED") {
		t.Fatal(exit, out.String())
	}
	c := config.Defaults()
	p := c.Profiles["headless"]
	ep := c.Endpoints[p.Endpoint]
	if err := a.save(Session{Mode: "headless", Profile: p, Endpoint: ep, Stage: "SIM_READY", Device: "LEASED-42"}); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if exit := a.Main([]string{"test", "--dir=" + dir, "--dry-run", "--json"}); exit != 0 || !strings.Contains(out.String(), "LEASED-42") {
		t.Fatal(exit, out.String())
	}
	out.Reset()
	if exit := a.Main([]string{"logs", "--udid=EXPLICIT-1", "--bundle-id=com.test.app", "--lines=12"}); exit != 0 {
		t.Fatal(exit, a.Err)
	}
	if !strings.Contains(strings.Join((*calls)[len(*calls)-1], " "), "tail -n 12") || !strings.Contains(out.String(), "EXPLICIT-1") {
		t.Fatal(out.String(), *calls)
	}
}
func TestArchivePreparation(t *testing.T) {
	for _, framework := range []string{"native", "react-native", "flutter"} {
		t.Run(framework, func(t *testing.T) {
			a, out, calls := testApp(t)
			var dir string
			switch framework {
			case "native":
				dir = nativeFixture(t)
			case "react-native":
				dir = rnFixture(t, true)
			default:
				dir = ideProject(t)
			}
			a.Env = append(a.Env, "ASC_KEY_ID=KEY123", "ASC_ISSUER_ID=issuer")
			for _, op := range []string{"archive", "release"} {
				out.Reset()
				args := []string{"deploy", op, "--dir=" + dir, "--dry-run", "--json"}
				if op == "release" {
					args = append(args, "--bump-build")
				}
				if exit := a.Main(args); exit != 0 {
					t.Fatal(exit, a.Err, out.String())
				}
				text := out.String()
				if !strings.Contains(text, "rsync") || !strings.Contains(text, "xcodebuild archive") {
					t.Fatal(text)
				}
				if framework == "native" && !strings.Contains(text, "xcodegen generate") {
					t.Fatal(text)
				}
				if framework == "react-native" && (!strings.Contains(text, "expo prebuild") || !strings.Contains(text, "pod install")) {
					t.Fatal(text)
				}
			}
			if len(*calls) > 0 {
				t.Fatal("archive dry run invoked provider", *calls)
			}
			req, commands, err := a.prepareArchive(context.Background(), dir, framework, "", config.Defaults().Endpoints["local"])
			if err != nil || !strings.HasPrefix(req.ProjectDir, "~/.blackburn/workspaces/") || req.Scheme == "" || (req.Project == "") == (req.Workspace == "") || len(commands) < 2 {
				t.Fatal(req, commands, err)
			}
		})
	}
}
func TestArchiveUsesAbsoluteGuestWorkspace(t *testing.T) {
	a, out, calls := testApp(t)
	dir := nativeFixture(t)
	// Stop just before key staging, after recording the exact archive request location.
	a.Env = append(a.Env, "ASC_KEY_ID=KEY123", "ASC_ISSUER_ID=issuer", "ASC_KEY_PATH=/missing/key.p8")
	base := a.Run
	a.Run = func(ctx context.Context, args, env []string) (string, error) {
		if strings.Contains(strings.Join(args, " "), `printf '%s' "$HOME"`) {
			*calls = append(*calls, args)
			return "/Users/build", nil
		}
		return base(ctx, args, env)
	}
	if exit := a.Main([]string{"deploy", "archive", "--dir=" + dir, "--json"}); exit != 5 {
		t.Fatal(exit, out.String())
	}
	foundSync, foundGenerate, foundHome := false, false, false
	for _, argv := range *calls {
		joined := strings.Join(argv, " ")
		if argv[0] == "rsync" {
			foundSync = true
		}
		if strings.Contains(joined, "xcodegen generate") {
			if !foundSync {
				t.Fatal("generated before sync")
			}
			foundGenerate = true
		}
		if strings.Contains(joined, `printf '%s' "$HOME"`) {
			foundHome = true
		}
	}
	if !foundSync || !foundGenerate || !foundHome {
		t.Fatal(*calls)
	}
}
func TestBuildBumps(t *testing.T) {
	native := nativeFixture(t)
	if err := bumpProjectBuild(native, "native"); err != nil {
		t.Fatal(err)
	}
	p, err := xcodefree.DetectProject(native)
	if err != nil || p.BuildNumber != "2" {
		t.Fatal(p, err)
	}
	flutter := ideProject(t)
	path := filepath.Join(flutter, "pubspec.yaml")
	b, _ := os.ReadFile(path)
	os.WriteFile(path, append(b, []byte("version: 1.2.3+8\n")...), 0600)
	if err = bumpProjectBuild(flutter, "flutter"); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(path)
	if !strings.Contains(string(b), "1.2.3+9") {
		t.Fatal(string(b))
	}
	expo := rnFixture(t, true)
	path = filepath.Join(expo, "app.json")
	os.WriteFile(path, []byte(`{"expo":{"slug":"demo","ios":{"buildNumber":"4","bundleIdentifier":"com.test.demo"}}}`), 0600)
	if err = bumpProjectBuild(expo, "react-native"); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(path)
	if !strings.Contains(string(b), `"buildNumber": "5"`) {
		t.Fatal(string(b))
	}
	bare := rnFixture(t, false)
	path = filepath.Join(bare, "ios/Demo.xcodeproj/project.pbxproj")
	os.MkdirAll(filepath.Dir(path), 0700)
	os.WriteFile(path, []byte("CURRENT_PROJECT_VERSION = 7;\nCURRENT_PROJECT_VERSION = 7;"), 0600)
	if err = bumpProjectBuild(bare, "react-native"); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(path)
	if strings.Count(string(b), "= 8;") != 2 {
		t.Fatal(string(b))
	}
}

func pipelineKey(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "AuthKey_KEY123.p8")
	if err = os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}
func TestArchiveSyncAndGuestPathEndToEnd(t *testing.T) {
	for _, framework := range []string{"native", "react-native"} {
		t.Run(framework, func(t *testing.T) {
			a, out, calls := testApp(t)
			dir := nativeFixture(t)
			if framework == "react-native" {
				dir = rnFixture(t, true)
			}
			key := pipelineKey(t)
			a.Env = append(a.Env, "ASC_KEY_ID=KEY123", "ASC_ISSUER_ID=issuer", "ASC_KEY_PATH="+key)
			output := t.TempDir()
			script := ""
			synced, prepared := false, false
			a.Run = func(_ context.Context, args, env []string) (string, error) {
				*calls = append(*calls, append([]string{}, args...))
				joined := strings.Join(args, " ")
				if args[0] == "rsync" {
					synced = true
				}
				if strings.Contains(joined, "xcodegen generate") || strings.Contains(joined, "expo prebuild") {
					if !synced {
						t.Fatal("prepare before sync")
					}
					prepared = true
				}
				if strings.Contains(joined, `printf '%s' "$HOME"`) {
					return "/Users/build", nil
				}
				if strings.Contains(joined, "find . -maxdepth 1") {
					return "./ActualName.xcodeproj\n./ActualName.xcworkspace\n", nil
				}
				if args[0] == "scp" {
					if args[1] == "-O" {
						if err := os.WriteFile(args[len(args)-1], []byte("mock exported IPA"), 0600); err != nil {
							t.Fatal(err)
						}
					} else {
						local := args[len(args)-2]
						if filepath.Base(local) == "job.sh" {
							b, err := os.ReadFile(local)
							if err != nil {
								t.Fatal(err)
							}
							script = string(b)
						}
					}
				}
				return "", nil
			}
			if exit := a.Main([]string{"deploy", "archive", "--dir=" + dir, "--output=" + output, "--json"}); exit != 0 {
				t.Fatal(exit, a.Err, out.String())
			}
			if !synced || !prepared || !strings.Contains(script, "cd -- '/Users/build/.blackburn/workspaces/") || strings.Contains(script, "cd -- '"+dir) {
				t.Fatal("wrong archive workspace", script, *calls)
			}
			if framework == "react-native" && (!strings.Contains(script, "ios/ActualName.xcworkspace") || !strings.Contains(script, "'-scheme' 'ActualName'")) {
				t.Fatal(script)
			}
			secret, _ := os.ReadFile(key)
			if strings.Contains(out.String(), string(secret)) || strings.Contains(out.String(), "BEGIN PRIVATE KEY") {
				t.Fatal("secret leaked")
			}
		})
	}
}
func TestDeployAuthNeverPrintsKey(t *testing.T) {
	a, out, calls := testApp(t)
	key := pipelineKey(t)
	for _, args := range [][]string{{"deploy", "auth", "set", "--key-id=KEY123", "--issuer-id=issuer", "--key-path=" + key, "--team-id=TEAM", "--json"}, {"deploy", "auth", "status", "--json"}} {
		out.Reset()
		if exit := a.Main(args); exit != 0 {
			t.Fatal(exit, a.Err, out.String())
		}
		if strings.Contains(out.String(), "BEGIN PRIVATE KEY") {
			t.Fatal("key bytes echoed")
		}
	}
	st, err := os.Stat(a.ascPath())
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatal(st, err)
	}
	if len(*calls) != 0 {
		t.Fatal("auth set/status contacted guest", *calls)
	}
}
func TestRNRunWithoutMetroUsesLease(t *testing.T) {
	a, out, calls := testApp(t)
	dir := rnFixture(t, false)
	c := config.Defaults()
	p := c.Profiles["headless"]
	ep := c.Endpoints[p.Endpoint]
	if err := a.save(Session{Mode: "headless", Profile: p, Endpoint: ep, Stage: "SIM_READY"}); err != nil {
		t.Fatal(err)
	}
	if exit := a.Main([]string{"rn", "run", "--dir=" + dir, "--no-metro", "--json"}); exit != 0 {
		t.Fatal(exit, a.Err, out.String())
	}
	if !strings.Contains(out.String(), "SIM-1") {
		t.Fatal(out.String())
	}
	launch := false
	for _, argv := range *calls {
		if strings.Contains(strings.Join(argv, " "), "simctl launch 'SIM-1'") {
			launch = true
		}
	}
	if !launch {
		t.Fatal("did not install/launch on lease", *calls)
	}
}
func TestPipelineParsePositionalAndFlags(t *testing.T) {
	var name string
	var dry bool
	f, err := pipelineParse("test", []string{"URL", "--name", "my package", "--dry-run"}, func(f *flag.FlagSet) {
		f.StringVar(&name, "name", "", "name")
		f.BoolVar(&dry, "dry-run", false, "plan")
	})
	if err != nil || name != "my package" || !dry || f.NArg() != 1 || f.Arg(0) != "URL" {
		t.Fatal(f, err, name, dry)
	}
	f, err = pipelineParse("test", []string{"--", "--literal"}, func(*flag.FlagSet) {})
	if err != nil || f.Arg(0) != "--literal" {
		t.Fatal(f, err)
	}
}

func TestFlutterUnifiedBuildUsesSelectedEndpoint(t *testing.T) {
	a, out, _ := testApp(t)
	dir := ideProject(t)
	c := config.Defaults()
	p := c.Profiles["hybrid"]
	ep := c.Endpoints[p.Endpoint]
	ep.Architecture = "arm64"
	ep.SSH = "my-air"
	// Read the profile's endpoint key rather than relying on a local provider.
	c.Endpoints[p.Endpoint] = ep
	if err := config.Save(a.ConfigPath, c); err != nil {
		t.Fatal(err)
	}
	called := false
	a.Run = func(_ context.Context, args, env []string) (string, error) {
		called = true
		if len(args) < 8 || args[0] != "env" || args[2] != dir || args[3] != filepath.Join(a.Root, "bin", "xcross") {
			t.Fatal(args)
		}
		text := strings.Join(env, "\n")
		if !strings.Contains(text, "XCROSS_SIMULATOR_HOST=my-air") || !strings.Contains(text, "XCROSS_SIMULATOR_ARCH=arm64") {
			t.Fatal(env)
		}
		return "built", nil
	}
	if exit := a.Main([]string{"build", "--dir=" + dir, "--mode=hybrid", "--json"}); exit != 0 || !called {
		t.Fatal(exit, called, a.Err, out.String())
	}
}
func TestOfflineValidationMapsPlatformWithoutProvider(t *testing.T) {
	a, out, calls := testApp(t)
	path := filepath.Join(t.TempDir(), "simulator.ipa")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	if err = z.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if exit := a.Main([]string{"deploy", "validate", path, "--offline", "--mode=direct", "--json"}); exit != 3 || !strings.Contains(out.String(), "INCOMPATIBLE_PLATFORM") {
		t.Fatal(exit, out.String())
	}
	if len(*calls) > 0 {
		t.Fatal(*calls)
	}
}

func TestSwiftPMPipelineDryRun(t *testing.T) {
	for _, rel := range []string{"TorisExam.swiftpm", "wrapper/TorisExam/TorisExam.swiftpm"} {
		t.Run(rel, func(t *testing.T) {
			dir := t.TempDir()
			bundle := filepath.Join(dir, rel)
			if err := os.MkdirAll(bundle, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(bundle, "Package.swift"), []byte(`let package = Package(name: "Toris Exam", products: [.iOSApplication(name: "Toris Exam", bundleIdentifier: "kartikay.TorisExam")])`), 0600); err != nil {
				t.Fatal(err)
			}
			for _, input := range []string{dir, bundle} {
				_, framework, err := detectFramework(input, "auto")
				if err != nil || framework != "native" {
					t.Fatal(framework, err)
				}
				a, out, calls := testApp(t)
				if exit := a.Main([]string{"build", "--dir=" + input, "--dry-run", "--json"}); exit != 0 {
					t.Fatal(exit, a.Err, out.String())
				}
				if len(*calls) != 0 || !strings.Contains(out.String(), "TorisExam.swiftpm") || strings.Contains(out.String(), "-project") || strings.Contains(out.String(), "-workspace") {
					t.Fatal(out.String(), *calls)
				}
			}
		})
	}
}
