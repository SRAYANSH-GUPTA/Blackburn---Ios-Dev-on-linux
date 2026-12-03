package xcodefree

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"blackburn/internal/config"
)

func writeTest(t *testing.T, p, s string) {
	t.Helper()
	if e := config.Atomic(p, []byte(s)); e != nil {
		t.Fatal(e)
	}
}
func readTest(t *testing.T, p string) string {
	t.Helper()
	b, e := os.ReadFile(p)
	if e != nil {
		t.Fatal(e)
	}
	return string(b)
}
func initTest(t *testing.T, template string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "project")
	if _, e := InitProject(InitOptions{Dir: dir, Name: "Example", Template: template}); e != nil {
		t.Fatal(e)
	}
	return dir
}
func TestPlist(t *testing.T) {
	p := Plist{{"string", "A<&\""}, {"int", int64(-7)}, {"real", 1.25}, {"true", true}, {"false", false}, {"data", []byte{0, 1, 255}}, {"date", time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}, {"array", []any{"one", int64(2), Plist{{"nested", "yes"}}}}}
	path := filepath.Join(t.TempDir(), "Info.plist")
	if e := WritePlist(path, p); e != nil {
		t.Fatal(e)
	}
	got, e := ReadPlist(path)
	if e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(got, p) {
		t.Fatalf("round trip: %#v", got)
	}
	text := readTest(t, path)
	if !strings.Contains(text, `<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN"`) || !strings.HasPrefix(text, `<?xml version="1.0" encoding="UTF-8"?>`) {
		t.Fatal(text)
	}
	EnsureStringInArray(&p, "new", "x")
	EnsureStringInArray(&p, "new", "x")
	if len(GetStringSlice(p, "new")) != 1 {
		t.Fatal(p)
	}
	RemoveStringInArray(&p, "new", "x")
	if plistValue(p, "new") != nil {
		t.Fatal(p)
	}
	SetValue(&p, "string", "changed")
	if GetString(p, "string") != "changed" || !GetBool(p, "true") {
		t.Fatal(p)
	}
	DeleteKey(&p, "string")
	if GetString(p, "string") != "" {
		t.Fatal(p)
	}
	writeTest(t, path, "bplist00foobar")
	if _, e = ReadPlist(path); !errors.Is(e, ErrBinaryPlist) {
		t.Fatal(e)
	}
	for _, bad := range []string{"<plist><dict><key>x</key></dict></plist>", "<plist><dict><key>x</key><unsupported/></dict></plist>", "<plist><dict><key>x</key><string>1</string><key>x</key><string>2</string></dict></plist>", "<plist><dict/>", "<plist><array/></plist>"} {
		writeTest(t, path, bad)
		if _, e = ReadPlist(path); e == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
}
func TestXcconfig(t *testing.T) {
	p := filepath.Join(t.TempDir(), "Base.xcconfig")
	writeTest(t, p, "// keep me\n#include \"Other.xcconfig\"\nFOO = old // inline\nFOO[sdk=iphonesimulator*] = conditional\n")
	if e := UpsertXcconfig(p, map[string]string{"FOO": "new", "BAR": "yes"}); e != nil {
		t.Fatal(e)
	}
	s := readTest(t, p)
	for _, want := range []string{"// keep me", `#include "Other.xcconfig"`, "FOO = new // inline", "FOO[sdk=iphonesimulator*] = conditional", "BAR = yes"} {
		if !strings.Contains(s, want) {
			t.Fatal(s)
		}
	}
	f, e := ReadXcconfig(p)
	if e != nil || f.Settings["FOO"] != "new" {
		t.Fatal(f, e)
	}
	all, e := ParseAllXcconfigDir(filepath.Dir(p))
	if e != nil || all["BAR"] != "yes" {
		t.Fatal(all, e)
	}
	if e = UpsertXcconfig(p, map[string]string{"FOO": "bad\nINJECT = yes"}); e == nil {
		t.Fatal("accepted multiline setting")
	}
}
func TestScaffold(t *testing.T) {
	for _, template := range []string{"swiftui", "uikit"} {
		t.Run(template, func(t *testing.T) {
			dir := initTest(t, template)
			s, e := DetectProject(dir)
			if e != nil {
				t.Fatal(e)
			}
			if s.Framework != "native" || s.Name != "Example" || s.BundleID != "com.example.Example" {
				t.Fatalf("%+v", s)
			}
			for _, p := range []string{"project.yml", "Config/Base.xcconfig", "Config/Debug.xcconfig", "Config/Release.xcconfig", "Config/Signing.xcconfig", "Resources/Info.plist", "Resources/App.entitlements", "Resources/Assets.xcassets/Contents.json", "Resources/Assets.xcassets/AppIcon.appiconset/Contents.json", "Resources/Assets.xcassets/AccentColor.colorset/Contents.json", "Tests/ExampleTests.swift", ".gitignore"} {
				if _, e := os.Stat(filepath.Join(dir, p)); e != nil {
					t.Fatal(e)
				}
			}
			ip, e := ReadPlist(s.InfoPlist)
			if e != nil {
				t.Fatal(e)
			}
			if template == "uikit" {
				if plistValue(ip, "UIApplicationSceneManifest") == nil {
					t.Fatal("missing scene manifest")
				}
				if _, e = os.Stat(filepath.Join(dir, "Sources/SceneDelegate.swift")); e != nil {
					t.Fatal(e)
				}
			} else if _, e = os.Stat(filepath.Join(dir, "Sources/ContentView.swift")); e != nil {
				t.Fatal(e)
			}
			s, e = UpdateSettings(dir, SettingsPatch{BundleID: "org.test.changed", DisplayName: "New <App>", MarketingVersion: "2.1", BuildNumber: "8", TeamID: "TEAM123", DeploymentTarget: "17.0", SigningStyle: "Manual", Settings: map[string]string{"SWIFT_VERSION": "6.0"}})
			if e != nil {
				t.Fatal(e)
			}
			if s.BundleID != "org.test.changed" || s.DisplayName != "New <App>" || s.MarketingVersion != "2.1" || s.BuildNumber != "8" || s.TeamID != "TEAM123" || s.DeploymentTarget != "17.0" || s.SigningStyle != "Manual" || s.Settings["SWIFT_VERSION"] != "6.0" {
				t.Fatalf("%+v", s)
			}
			if _, e = InitProject(InitOptions{Dir: dir, Name: "Example"}); e == nil {
				t.Fatal("overwrote existing project")
			}
		})
	}
	for _, name := range []string{"../bad", "a/b", "A B", "bad-name", ""} {
		if _, e := InitProject(InitOptions{Dir: filepath.Join(t.TempDir(), "app"), Name: name}); e == nil {
			t.Fatalf("accepted %q", name)
		}
	}
	for _, framework := range []string{"flutter", "react-native"} {
		dir := t.TempDir()
		if framework == "flutter" {
			writeTest(t, filepath.Join(dir, "pubspec.yaml"), "name: hello\nflutter:\n  uses-material-design: true\n")
		} else {
			writeTest(t, filepath.Join(dir, "package.json"), `{"dependencies":{"react-native":"latest"}}`)
		}
		if _, e := InitProject(InitOptions{Dir: filepath.Join(dir, "ios"), Name: "Example"}); e != nil {
			t.Fatal(e)
		}
		s, e := DetectProject(dir)
		if e != nil || s.Framework != framework || s.BundleID != "com.example.Example" {
			t.Fatal(s, e)
		}
	}
}
func TestCapabilities(t *testing.T) {
	dir := initTest(t, "swiftui")
	values := map[string]string{"app-groups": "org.example.shared", "associated-domains": "applinks:example.com", "keychain-sharing": "org.example.shared", "background-modes": "fetch", "icloud": "org.example.cloud"}
	for _, s := range Catalog() {
		if e := AddCapability(dir, s.ID, values[s.ID]); e != nil {
			t.Fatalf("%s: %v", s.ID, e)
		}
		if e := AddCapability(dir, s.ID, values[s.ID]); e != nil {
			t.Fatal(e)
		}
	}
	caps, e := ListCapabilities(dir)
	if e != nil || len(caps) != len(Catalog()) {
		t.Fatal(caps, e)
	}
	ip, ep, e := projectPaths(dir)
	if e != nil {
		t.Fatal(e)
	}
	p, e := ReadPlist(ep)
	if e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(GetStringSlice(p, "com.apple.security.application-groups"), []string{"group.org.example.shared"}) || !reflect.DeepEqual(GetStringSlice(p, "keychain-access-groups"), []string{"$(AppIdentifierPrefix)org.example.shared"}) {
		t.Fatal(p)
	}
	pi, e := ReadPlist(ip)
	if e != nil || GetString(pi, "NSHealthShareUsageDescription") == "" {
		t.Fatal(pi, e)
	}
	if e = AddCapability(dir, "background-modes", "audio"); e != nil {
		t.Fatal(e)
	}
	if e = RemoveCapability(dir, "background-modes", "fetch"); e != nil {
		t.Fatal(e)
	}
	pi, _ = ReadPlist(ip)
	if !reflect.DeepEqual(GetStringSlice(pi, "UIBackgroundModes"), []string{"audio"}) {
		t.Fatal(pi)
	}
	for _, s := range Catalog() {
		if e = RemoveCapability(dir, s.ID, ""); e != nil {
			t.Fatal(e)
		}
	}
	caps, e = ListCapabilities(dir)
	if e != nil || len(caps) != 0 {
		t.Fatal(caps, e)
	}
	p, _ = ReadPlist(ep)
	if plistValue(p, "com.apple.developer.icloud-services") != nil {
		t.Fatal(p)
	}
	if e = AddCapability(dir, "unknown", ""); e == nil {
		t.Fatal("accepted unknown capability")
	}
	// Custom paths come from xcconfig, with unrelated YAML kept intact.
	dir = t.TempDir()
	writeTest(t, filepath.Join(dir, "Config/Base.xcconfig"), "INFOPLIST_FILE = MyApp/Custom.plist\nCODE_SIGN_ENTITLEMENTS = MyApp/Custom.entitlements\n")
	if e = AddCapability(dir, "push-notifications", ""); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(filepath.Join(dir, "MyApp/Custom.entitlements")); e != nil {
		t.Fatal(e)
	}
}
func TestSPM(t *testing.T) {
	dir := initTest(t, "swiftui")
	path := filepath.Join(dir, "project.yml")
	writeTest(t, path, readTest(t, path)+"# keep options\nsettings:\n  base:\n    OTHER_LDFLAGS: '-ObjC'\n")
	p := SPMPackage{"Alamofire", "https://github.com/Alamofire/Alamofire.git", "from:5.9.0", "Alamofire"}
	if e := AddSPMPackage(dir, p); e != nil {
		t.Fatal(e)
	}
	pkgs, e := ListSPMPackages(dir)
	if e != nil || !reflect.DeepEqual(pkgs, []SPMPackage{p}) {
		t.Fatal(pkgs, e)
	}
	if e = AddSPMPackage(dir, p); e != nil {
		t.Fatal(e)
	}
	if count := strings.Count(readTest(t, path), "- package:"); count != 1 {
		t.Fatal(count)
	}
	q := SPMPackage{"Second", "git@github.com:org/repo.git", "branch:main", "Product"}
	if e = AddSPMPackage(dir, q); e != nil {
		t.Fatal(e)
	}
	if e = RemoveSPMPackage(dir, p.Name); e != nil {
		t.Fatal(e)
	}
	pkgs, e = ListSPMPackages(dir)
	if e != nil || len(pkgs) != 1 || pkgs[0].Name != "Second" {
		t.Fatal(pkgs, e)
	}
	s := readTest(t, path)
	if !strings.Contains(s, "OTHER_LDFLAGS: '-ObjC'") || !strings.Contains(s, "# keep options") {
		t.Fatal(s)
	}
	if e = RemoveSPMPackage(dir, q.Name); e != nil {
		t.Fatal(e)
	}
	for _, bad := range []SPMPackage{{"../bad", "https://example.com/repo.git", "1.0", ""}, {"Good", "file:///etc/passwd", "1.0", ""}, {"Good", "https://example.com/repo.git", "", ""}} {
		if e = AddSPMPackage(dir, bad); e == nil {
			t.Fatal("accepted", bad)
		}
	}
	writeTest(t, path, "name: Example\npackages: {Old: {url: 'https://example.com/repo'}}\ntargets: {}\n")
	before := readTest(t, path)
	if e = AddSPMPackage(dir, p); e == nil {
		t.Fatal("accepted unsupported flow layout")
	}
	if readTest(t, path) != before {
		t.Fatal("damaged YAML")
	}
}
func writePNG(t *testing.T, p string, img image.Image) {
	t.Helper()
	f, e := os.Create(p)
	if e != nil {
		t.Fatal(e)
	}
	if e = png.Encode(f, img); e != nil {
		t.Fatal(e)
	}
	if e = f.Close(); e != nil {
		t.Fatal(e)
	}
}
func TestIcon(t *testing.T) {
	dir := initTest(t, "swiftui")
	source := filepath.Join(t.TempDir(), "icon.png")
	writePNG(t, source, image.NewNRGBA(image.Rect(0, 0, 20, 20)))
	if _, e := InstallAppIcon(dir, source, true); e == nil {
		t.Fatal("accepted small image")
	}
	writeTest(t, source, "invalid")
	if _, e := InstallAppIcon(dir, source, true); e == nil {
		t.Fatal("accepted invalid image")
	}
	img := image.NewNRGBA(image.Rect(0, 0, 1024, 1024))
	img.SetNRGBA(0, 0, color.NRGBA{R: 255, A: 128})
	writePNG(t, source, img)
	r, e := InstallAppIcon(dir, source, true)
	if e != nil || !r.HadAlpha || !r.Flattened {
		t.Fatal(r, e)
	}
	f, e := os.Open(r.Path)
	if e != nil {
		t.Fatal(e)
	}
	out, e := png.Decode(f)
	f.Close()
	if e != nil {
		t.Fatal(e)
	}
	rr, g, b, a := out.At(1, 1).RGBA()
	if rr != 65535 || g != 65535 || b != 65535 || a != 65535 {
		t.Fatal("not opaque white")
	}
	rr, g, _, a = out.At(0, 0).RGBA()
	if rr != 65535 || g < 32000 || g > 33000 || a != 65535 {
		t.Fatal("bad alpha composite")
	}
	r, e = InstallAppIcon(dir, source, false)
	if e != nil || r.Flattened || !r.HadAlpha {
		t.Fatal(r, e)
	}
}
func TestNative(t *testing.T) {
	dir := initTest(t, "swiftui")
	ctx := context.Background()
	ep := config.Endpoint{Provider: "blackburn", SSH: "blackburn", Architecture: "x86_64"}
	var calls [][]string
	client := Client{Env: []string{"TEST=1"}, Run: func(_ context.Context, args, env []string) (string, error) {
		calls = append(calls, args)
		if !reflect.DeepEqual(env, []string{"TEST=1"}) {
			t.Fatal(env)
		}
		cmd := strings.Join(args, " ")
		if strings.Contains(cmd, "-showBuildSettings") {
			return `[{"buildSettings":{"TARGET_BUILD_DIR":"/tmp/build products","WRAPPER_NAME":"Example.app","PRODUCT_BUNDLE_IDENTIFIER":"org.example.app","SWIFT_VERSION":"5.0"}}]`, nil
		}
		if strings.Contains(cmd, "-list") {
			return `{"project":{"name":"Example","schemes":["Example"]}}`, nil
		}
		return "ok\n", nil
	}}
	gen, e := client.GenerateXcodeproj(ctx, dir, ep, true)
	if e != nil || len(calls) != 5 || !strings.Contains(gen.Workspace, ".blackburn/workspaces/") {
		t.Fatal(gen, e, calls)
	}
	settings, e := client.EffectiveBuildSettings(ctx, dir, ep, "Example", "Debug", "iphonesimulator")
	if e != nil || settings["SWIFT_VERSION"] != "5.0" {
		t.Fatal(settings, e)
	}
	before := len(calls)
	r, e := client.Build(ctx, dir, ep, BuildOptions{UDID: "test-device", DryRun: true})
	if e != nil || len(calls) != before || !r.DryRun {
		t.Fatal(r, e)
	}
	commands := fmtCommands(r.Commands)
	for _, want := range []string{"xcodegen", "iphonesimulator", "id=test-device", "ONLY_ACTIVE_ARCH=YES", "simctl' 'install", "simctl' 'launch"} {
		if !strings.Contains(commands, want) {
			t.Fatal(commands, want)
		}
	}
	r, e = client.Build(ctx, dir, ep, BuildOptions{UDID: "test-device"})
	if e != nil || r.AppPath != "/tmp/build products/Example.app" || r.BundleID != "org.example.app" {
		t.Fatal(r, e)
	}
	r, e = client.Build(ctx, dir, ep, BuildOptions{Target: "device", DryRun: true})
	if e != nil || !strings.Contains(fmtCommands(r.Commands), "generic/platform=iOS") || strings.Contains(fmtCommands(r.Commands), "simctl") {
		t.Fatal(r, e)
	}
	before = len(calls)
	tr, e := client.Test(ctx, dir, ep, TestOptions{UDID: "test-device", DryRun: true})
	if e != nil || len(calls) != before || !strings.Contains(fmtCommands(tr.Commands), "'test'") {
		t.Fatal(tr, e)
	}
	if _, e = client.Test(ctx, dir, ep, TestOptions{UDID: "test-device"}); e != nil {
		t.Fatal(e)
	}
	if _, e = client.Test(ctx, dir, ep, TestOptions{}); e == nil {
		t.Fatal("accepted empty UDID")
	}
	if _, e = client.Build(ctx, dir, ep, BuildOptions{Target: "bad"}); e == nil {
		t.Fatal("accepted invalid target")
	}
	if _, e = client.Build(ctx, dir, config.Endpoint{SSH: "-bad"}, BuildOptions{}); e == nil {
		t.Fatal("accepted option endpoint")
	}
	logs := StreamLogsCommand(ep, "UDID' ; bad", "org.example'quoted", 20)
	if !strings.Contains(logs[len(logs)-1], `'UDID'"'"' ; bad'`) || !strings.Contains(logs[len(logs)-1], "tail -n 20") {
		t.Fatal(logs)
	}
	if StreamLogsCommand(config.Endpoint{}, "x", "", 0) != nil {
		t.Fatal("invalid endpoint accepted")
	}
	fail := Client{Run: func(context.Context, []string, []string) (string, error) { return "", errors.New("offline") }}
	if _, e = fail.GenerateXcodeproj(ctx, dir, ep, false); e == nil {
		t.Fatal("lost runner error")
	}
	if _, e = fail.Build(ctx, dir, ep, BuildOptions{}); e == nil {
		t.Fatal("lost runner error")
	}
	if _, e = fail.Test(ctx, dir, ep, TestOptions{UDID: "x"}); e == nil {
		t.Fatal("lost runner error")
	}
	if _, e = decodeSettings(`[]`); e == nil {
		t.Fatal("accepted empty settings")
	}
}
func fmtCommands(cmds [][]string) string {
	var all []string
	for _, c := range cmds {
		all = append(all, strings.Join(c, " "))
	}
	return strings.Join(all, "\n")
}

func TestXcconfigBlockComments(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Base.xcconfig")
	original := "/*\nFOO = commented\n*/\n/* prefix */ FOO = old /* suffix */\nEMPTY = // keep empty comment\nURL = \"https://example.com/path\"\n"
	writeTest(t, path, original)
	if e := UpsertXcconfig(path, map[string]string{"FOO": "new", "EMPTY": "filled"}); e != nil {
		t.Fatal(e)
	}
	got := readTest(t, path)
	for _, want := range []string{"FOO = commented", "/* prefix */ FOO = new /* suffix */", "EMPTY = filled // keep empty comment", `URL = "https://example.com/path"`} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %s", want, got)
		}
	}
	f, e := ReadXcconfig(path)
	if e != nil || f.Settings["FOO"] != "new" || f.Settings["EMPTY"] != "filled" || f.Settings["URL"] != `"https://example.com/path"` {
		t.Fatal(f, e)
	}
	before := got
	if e = UpsertXcconfig(path, map[string]string{"FOO = injected": "bad"}); e == nil {
		t.Fatal("accepted invalid key")
	}
	if readTest(t, path) != before {
		t.Fatal("changed file on invalid update")
	}
}
func TestCustomProjectSettings(t *testing.T) {
	dir := t.TempDir()
	writeTest(t, filepath.Join(dir, "project.yml"), `name: Custom
targets:
  App:
    type: application
    settings:
      base:
        PRODUCT_BUNDLE_IDENTIFIER: org.example.custom # keep bundle comment
        INFOPLIST_FILE: App/Info.plist
        CODE_SIGN_ENTITLEMENTS: App/App.entitlements
  AppTests:
    type: bundle.unit-test
    settings:
      base:
        PRODUCT_BUNDLE_IDENTIFIER: org.example.tests
        INFOPLIST_FILE: Tests/Info.plist
        CODE_SIGN_ENTITLEMENTS: ""
`)
	if e := AddCapability(dir, "push-notifications", ""); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(filepath.Join(dir, "App/App.entitlements")); e != nil {
		t.Fatal(e)
	}
	s, e := DetectProject(dir)
	if e != nil || s.BundleID != "org.example.custom" || s.InfoPlist != filepath.Join(dir, "App/Info.plist") {
		t.Fatal(s, e)
	}
	s, e = UpdateSettings(dir, SettingsPatch{BundleID: "org.example.changed", DisplayName: "Changed"})
	if e != nil || s.BundleID != "org.example.changed" {
		t.Fatal(s, e)
	}
	yml := readTest(t, filepath.Join(dir, "project.yml"))
	for _, want := range []string{`PRODUCT_BUNDLE_IDENTIFIER: "org.example.changed" # keep bundle comment`, `PRODUCT_BUNDLE_IDENTIFIER: org.example.tests`} {
		if !strings.Contains(yml, want) {
			t.Fatal(yml)
		}
	}
	if e = AddSPMPackage(dir, SPMPackage{Name: "swift-collections", URL: "https://github.com/apple/swift-collections.git", Requirement: "1.0.0", Product: "Collections"}); e != nil {
		t.Fatal(e)
	}
}
func TestNativeInvalidJSON(t *testing.T) {
	dir := initTest(t, "swiftui")
	client := Client{Run: func(context.Context, []string, []string) (string, error) { return "not JSON", nil }}
	ep := config.Endpoint{SSH: "blackburn"}
	if _, e := client.GenerateXcodeproj(context.Background(), dir, ep, false); e == nil {
		t.Fatal("accepted invalid listing")
	}
	if _, e := client.EffectiveBuildSettings(context.Background(), dir, ep, "", "", ""); e == nil {
		t.Fatal("accepted invalid settings")
	}
	if _, e := client.Build(context.Background(), dir, ep, BuildOptions{UDID: "device"}); e == nil {
		t.Fatal("installed app without valid settings")
	}
}

func TestCapabilityDefaults(t *testing.T) {
	dir := initTest(t, "swiftui")
	for _, id := range []string{"icloud", "keychain-sharing"} {
		if e := AddCapability(dir, id, ""); e != nil {
			t.Fatal(e)
		}
	}
	_, path, e := projectPaths(dir)
	if e != nil {
		t.Fatal(e)
	}
	p, e := ReadPlist(path)
	if e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(GetStringSlice(p, "com.apple.developer.icloud-container-identifiers"), []string{"iCloud.$(PRODUCT_BUNDLE_IDENTIFIER)"}) || !reflect.DeepEqual(GetStringSlice(p, "keychain-access-groups"), []string{"$(AppIdentifierPrefix)$(PRODUCT_BUNDLE_IDENTIFIER)"}) {
		t.Fatal(p)
	}
}

func TestFlowDependenciesRefused(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "project.yml")
	text := `name: Example
packages:
  Existing:
    url: https://example.com/repo.git
    from: 1.0.0
targets:
  Example:
    type: application
    dependencies: [{package: Existing}]
`
	writeTest(t, path, text)
	for _, change := range []func() error{func() error { return RemoveSPMPackage(dir, "Existing") }, func() error {
		return AddSPMPackage(dir, SPMPackage{"New", "https://example.com/new.git", "1.0.0", "New"})
	}, func() error { return AddCapability(dir, "in-app-purchase", "") }} {
		if e := change(); e == nil {
			t.Fatal("accepted unsupported flow dependencies")
		}
		if readTest(t, path) != text {
			t.Fatal("modified unrelated YAML")
		}
	}
}

const playgroundManifest = `import PackageDescription
let package = Package(
 name: "Package Name",
 platforms: [.iOS("18.0")],
 products: [.iOSApplication(
  name: "Toris Exam",
  bundleIdentifier: "kartikay.TorisExam",
  teamIdentifier: "3V9DH6TBUG",
  displayVersion: "1.2",
  bundleVersion: "7"
 )]
)`

func TestSwiftPMDetection(t *testing.T) {
	for _, rel := range []string{"TorisExam.swiftpm", "wrapper/TorisExam/TorisExam.swiftpm"} {
		t.Run(rel, func(t *testing.T) {
			dir := t.TempDir()
			bundle := filepath.Join(dir, rel)
			writeTest(t, filepath.Join(bundle, "Package.swift"), playgroundManifest)
			for _, input := range []string{bundle, dir} {
				s, err := DetectProject(input)
				if err != nil || s.SwiftPM != bundle || s.Name != "Toris Exam" || s.BundleID != "kartikay.TorisExam" || s.TeamID != "3V9DH6TBUG" || s.DeploymentTarget != "18.0" || s.MarketingVersion != "1.2" || s.BuildNumber != "7" {
					t.Fatalf("%+v: %v", s, err)
				}
			}
			writeTest(t, filepath.Join(bundle, "Package.swift"), `let package = Package(name: "Fallback")`)
			s, err := DetectProject(bundle)
			if err != nil || s.Name != "Fallback" {
				t.Fatal(s, err)
			}
			writeTest(t, filepath.Join(bundle, "Package.swift"), `import PackageDescription`)
			s, err = DetectProject(bundle)
			if err != nil || s.Name != "TorisExam" {
				t.Fatal(s, err)
			}
		})
	}
}

func TestNestedProjectDiscovery(t *testing.T) {
	for _, marker := range []string{"App.xcodeproj/project.pbxproj", "App.xcworkspace/contents.xcworkspacedata", "project.yml"} {
		t.Run(marker, func(t *testing.T) {
			dir := t.TempDir()
			root := filepath.Join(dir, "wrapper", "App")
			writeTest(t, filepath.Join(root, marker), "name: App\n")
			s, err := DetectProject(dir)
			if err != nil || summaryRoot(s) != root {
				t.Fatal(s, err)
			}
			r, err := (Client{}).Build(context.Background(), dir, config.Endpoint{SSH: "blackburn"}, BuildOptions{DryRun: true})
			if err != nil || r.Commands[1][len(r.Commands[1])-2] != root+"/" {
				t.Fatal(r, err)
			}
			writeTest(t, filepath.Join(dir, "Other.swiftpm", "Package.swift"), playgroundManifest)
			if _, err := DetectProject(dir); err == nil {
				t.Fatal("accepted ambiguous nested projects")
			}
			writeTest(t, filepath.Join(dir, "project.yml"), "name: Root\n")
			s, err = DetectProject(dir)
			if err != nil || s.Name != "Root" {
				t.Fatal(s, err)
			}
		})
	}
	dir := t.TempDir()
	for _, skip := range []string{".git", "DerivedData", "Pods", "node_modules", ".build", ".blackburn", "one/two/three"} {
		writeTest(t, filepath.Join(dir, skip, "Ignored.swiftpm", "Package.swift"), playgroundManifest)
	}
	s, err := DetectProject(dir)
	if err != nil || s.SwiftPM != "" {
		t.Fatal(s, err)
	}
}

func TestSwiftPMBuildAndTest(t *testing.T) {
	dir := t.TempDir()
	bundle := filepath.Join(dir, "wrapper", "TorisExam", "TorisExam.swiftpm")
	writeTest(t, filepath.Join(bundle, "Package.swift"), playgroundManifest)
	var calls [][]string
	client := Client{Run: func(_ context.Context, args, _ []string) (string, error) {
		calls = append(calls, args)
		if strings.Contains(strings.Join(args, " "), "-showBuildSettings") {
			return `[{"buildSettings":{"WRAPPER_NAME":"Widget.appex"}},{"buildSettings":{"TARGET_BUILD_DIR":"/tmp/build products","WRAPPER_NAME":"Toris Exam.app","PRODUCT_BUNDLE_IDENTIFIER":"kartikay.TorisExam"}}]`, nil
		}
		return "", nil
	}}
	ep := config.Endpoint{SSH: "blackburn"}
	for _, dry := range []bool{true, false} {
		calls = nil
		r, err := client.Build(context.Background(), dir, ep, BuildOptions{UDID: "SIM-42", DryRun: dry})
		if err != nil || !strings.HasSuffix(r.Workspace, "/TorisExam.swiftpm") {
			t.Fatal(r, err)
		}
		if r.Commands[1][len(r.Commands[1])-2] != bundle+"/" {
			t.Fatal(r.Commands[1])
		}
		commands := fmtCommands(r.Commands)
		for _, forbidden := range []string{"'-project'", "'-workspace'", "xcodegen"} {
			if strings.Contains(commands, forbidden) {
				t.Fatal(commands)
			}
		}
		if !strings.Contains(commands, "'-scheme' 'Toris Exam'") || !strings.Contains(commands, "'-derivedDataPath' '../DerivedData'") {
			t.Fatal(commands)
		}
		boot := strings.Index(commands, "'bootstatus' 'SIM-42' '-b'")
		install := strings.Index(commands, "'install' 'SIM-42'")
		launch := strings.Index(commands, "'launch' 'SIM-42'")
		if boot < 0 || install <= boot || launch <= install {
			t.Fatal(commands)
		}
		if dry && len(calls) != 0 {
			t.Fatal(calls)
		}
		if !dry && (r.AppPath != "/tmp/build products/Toris Exam.app" || r.BundleID != "kartikay.TorisExam" || !reflect.DeepEqual(calls, r.Commands)) {
			t.Fatal(r, calls)
		}
	}
	tr, err := client.Test(context.Background(), dir, ep, TestOptions{UDID: "SIM-42", DryRun: true})
	if err != nil || !strings.HasSuffix(tr.Workspace, ".swiftpm") || strings.Contains(fmtCommands(tr.Commands), "'-project'") || tr.Commands[1][len(tr.Commands[1])-2] != bundle+"/" {
		t.Fatal(tr, err)
	}
	settings, err := client.EffectiveBuildSettings(context.Background(), dir, ep, "", "", "")
	if err != nil || settings["WRAPPER_NAME"] != "Toris Exam.app" {
		t.Fatal(settings, err)
	}
	fallbackClient := Client{Run: func(_ context.Context, args, _ []string) (string, error) {
		joined := strings.Join(args, " ")
		if strings.Contains(joined, "-showBuildSettings") {
			return "2026-11-28 09:34:23 xcodebuild[1]: [MT] warning\n[]\n", nil
		}
		if strings.Contains(joined, "PlistBuddy") {
			return "../DerivedData/Build/Products/Debug-iphonesimulator/Toris Exam.app\nkartikay.TorisExam\n", nil
		}
		return "", nil
	}}
	fr, err := fallbackClient.Build(context.Background(), dir, ep, BuildOptions{UDID: "SIM-42"})
	if err != nil || fr.AppPath != "../DerivedData/Build/Products/Debug-iphonesimulator/Toris Exam.app" || fr.BundleID != "kartikay.TorisExam" {
		t.Fatal(fr, err)
	}
}

func TestDecodeSettingsPrefersApp(t *testing.T) {
	for _, indicator := range []string{`"WRAPPER_EXTENSION":"app"`, `"PRODUCT_TYPE":"com.apple.product-type.application"`, `"WRAPPER_NAME":"Toris Exam.app"`} {
		settings, err := decodeSettings(`[{"buildSettings":{"TARGET_NAME":"Widget"}},{"buildSettings":{"TARGET_NAME":"App",` + indicator + `}}]`)
		if err != nil || settings["TARGET_NAME"] != "App" {
			t.Fatal(settings, err)
		}
	}
	settings, err := decodeSettings(`[{"buildSettings":{"TARGET_NAME":"First"}},{"buildSettings":{"TARGET_NAME":"Second"}}]`)
	if err != nil || settings["TARGET_NAME"] != "First" {
		t.Fatal(settings, err)
	}
	prefixed, err := decodeSettings("2026-11-28 09:34:23.123 xcodebuild[1402:12640] [MT] IDERunDestination: Supported platforms for the buildables in the current scheme is empty.\n[\n  {\"buildSettings\":{\"TARGET_NAME\":\"Toris Exam\",\"WRAPPER_NAME\":\"Toris Exam.app\"}}\n]\n")
	if err != nil || prefixed["WRAPPER_NAME"] != "Toris Exam.app" {
		t.Fatal(prefixed, err)
	}
}

func TestNestedXcodeAmbiguity(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"First", "Second"} {
		writeTest(t, filepath.Join(dir, "wrapper", name+".xcodeproj", "project.pbxproj"), "")
	}
	if _, err := DetectProject(dir); err == nil {
		t.Fatal("accepted multiple nested Xcode projects")
	}
}

func TestSwiftPMWithIOSChild(t *testing.T) {
	bundle := filepath.Join(t.TempDir(), "App.swiftpm")
	writeTest(t, filepath.Join(bundle, "Package.swift"), playgroundManifest)
	writeTest(t, filepath.Join(bundle, "ios", "source.swift"), "")
	r, err := (Client{}).Build(context.Background(), bundle, config.Endpoint{SSH: "blackburn"}, BuildOptions{DryRun: true})
	if err != nil || !strings.HasSuffix(r.Workspace, "/App.swiftpm") || r.Commands[1][len(r.Commands[1])-2] != bundle+"/" {
		t.Fatal(r, err)
	}
}

func TestSwiftPMSPMPackages(t *testing.T) {
	root := t.TempDir()
	parent := filepath.Join(root, "TorisExam")
	bundle := filepath.Join(parent, "TorisExam.swiftpm")
	manifest := filepath.Join(bundle, "Package.swift")
	writeTest(t, manifest, `// swift-tools-version: 6.0
import PackageDescription
import AppleProductTypes

let package = Package(
    name: "Toris Exam",
    platforms: [
        .iOS("18.0")
    ],
    products: [
        .iOSApplication(
            name: "Toris Exam",
            targets: ["AppModule"],
            bundleIdentifier: "kartikay.TorisExam"
        )
    ],
    targets: [
        .executableTarget(
            name: "AppModule",
            path: "."
        )
    ]
)`)

	// Initial list is empty
	pkgs, err := ListSPMPackages(parent)
	if err != nil || len(pkgs) != 0 {
		t.Fatalf("expected empty package list, got %v err=%v", pkgs, err)
	}

	// Add Alamofire from parent dir (same layout as cloned repo)
	alamo := SPMPackage{Name: "Alamofire", URL: "https://github.com/Alamofire/Alamofire.git", Requirement: "from:5.9.0", Product: "Alamofire"}
	if err := AddSPMPackage(parent, alamo); err != nil {
		t.Fatal(err)
	}
	// Idempotent re-add updates without duplicating
	if err := AddSPMPackage(bundle, alamo); err != nil {
		t.Fatal(err)
	}
	// Add second package with exactVersion -> exact mapping and different product name
	coll := SPMPackage{Name: "Collections", URL: "https://github.com/apple/swift-collections.git", Requirement: "exactVersion:1.1.0", Product: "Collections"}
	if err := AddSPMPackage(parent, coll); err != nil {
		t.Fatal(err)
	}

	pkgs, err = ListSPMPackages(parent)
	if err != nil || len(pkgs) != 2 {
		t.Fatalf("expected 2 packages, got %+v err=%v", pkgs, err)
	}
	if pkgs[0].Name != "Alamofire" || pkgs[0].Requirement != "from:5.9.0" || pkgs[0].Product != "Alamofire" {
		t.Fatalf("unexpected first package: %+v", pkgs[0])
	}
	if pkgs[1].Name != "swift-collections" || pkgs[1].Requirement != "exact:1.1.0" || pkgs[1].Product != "Collections" {
		t.Fatalf("unexpected second package: %+v", pkgs[1])
	}

	// DetectProject also populates Packages for SwiftPM apps
	sum, err := DetectProject(parent)
	if err != nil || len(sum.Packages) != 2 {
		t.Fatalf("expected DetectProject to list 2 packages, got %+v err=%v", sum.Packages, err)
	}

	// Verify Package.swift has dependencies before targets and target dependencies before path
	raw, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	depIdx := strings.Index(text, "\n    dependencies:")
	targetsIdx := strings.Index(text, "\n    targets:")
	if depIdx < 0 || targetsIdx < 0 || depIdx > targetsIdx {
		t.Fatalf("expected Package dependencies before targets:\n%s", text)
	}
	if !strings.Contains(text, `.product(name: "Collections", package: "swift-collections")`) {
		t.Fatalf("expected .product with derived package identity:\n%s", text)
	}

	// Remove Alamofire and verify Collections remains
	if err := RemoveSPMPackage(parent, "Alamofire"); err != nil {
		t.Fatal(err)
	}
	pkgs, err = ListSPMPackages(parent)
	if err != nil || len(pkgs) != 1 || pkgs[0].Name != "swift-collections" {
		t.Fatalf("expected only swift-collections remaining, got %+v err=%v", pkgs, err)
	}

	// Remove remaining package
	if err := RemoveSPMPackage(parent, "swift-collections"); err != nil {
		t.Fatal(err)
	}
	pkgs, err = ListSPMPackages(parent)
	if err != nil || len(pkgs) != 0 {
		t.Fatalf("expected 0 packages after removal, got %+v err=%v", pkgs, err)
	}
}

func TestFastPreviewBuildOptions(t *testing.T) {
	dir := initTest(t, "swiftui")
	ep := config.Endpoint{SSH: "blackburn"}
	var calls [][]string
	c := Client{Run: func(_ context.Context, args, _ []string) (string, error) { calls = append(calls, args); return "", nil }}
	o := BuildOptions{UDID: "SIM", ControlPath: "/tmp/control socket", SkipXcodegen: true, SkipBootStatus: true,
		CachedAppPath: "/build/Example.app", CachedBundleID: "com.example.app",
		ExtraBuildArgs: []string{"EMIT_FRONTEND_COMMAND_LINES=YES"}, BuildLogPath: "logs/build.log",
		LaunchEnv: map[string]string{"SIMCTL_CHILD_Z": "a'b", "SIMCTL_CHILD_A": "first"}}
	r, err := c.Build(context.Background(), dir, ep, o)
	if err != nil {
		t.Fatal(err)
	}
	commands := fmtCommands(r.Commands)
	for _, bad := range []string{"'xcodegen'", "-showBuildSettings", "'bootstatus'"} {
		if strings.Contains(commands, bad) {
			t.Fatalf("unexpected %s: %s", bad, commands)
		}
	}
	for _, want := range []string{"--exclude=*.xcodeproj", "--exclude=.blackburn-hotreload", "ControlMaster=auto", "ControlPersist=600", "set -o pipefail", "tee", "logs/build.log", "EMIT_FRONTEND_COMMAND_LINES=YES", "SIMCTL_CHILD_Z=", "--terminate-running-process"} {
		if !strings.Contains(commands, want) {
			t.Fatalf("missing %s: %s", want, commands)
		}
	}
	launch := r.Commands[len(r.Commands)-1]
	command := launch[len(launch)-1]
	if strings.Index(command, "SIMCTL_CHILD_A") > strings.Index(command, "SIMCTL_CHILD_Z") || !strings.Contains(command, "SIMCTL_CHILD_Z="+quote("a'b")) {
		t.Fatal(command)
	}
	if !reflect.DeepEqual(calls, r.Commands) {
		t.Fatal(calls, r.Commands)
	}
	sync := r.Commands[1]
	ws, _ := WorkspacePath(dir)
	if sync[len(sync)-2] != dir+"/" || sync[len(sync)-1] != ep.SSH+":"+ws+"/" {
		t.Fatal(sync)
	}
	if err = c.SyncFiles(context.Background(), dir, ep, o.ControlPath, []string{"Sources/ContentView.swift"}); err != nil {
		t.Fatal(err)
	}
	last := calls[len(calls)-1]
	if !strings.Contains(strings.Join(last, " "), "--relative") || last[len(last)-2] != dir+"/./Sources/ContentView.swift" {
		t.Fatal(last)
	}
	for _, paths := range [][]string{nil, {"../outside.swift"}, {"/absolute.swift"}, {"Sources/../project.yml"}, {"missing.swift"}, {"Sources/ContentView.swift\n"}, {"Sources"}} {
		if err = c.SyncFiles(context.Background(), dir, ep, "", paths); err == nil {
			t.Fatalf("accepted %q", paths)
		}
	}
	outside := filepath.Join(t.TempDir(), "outside.swift")
	writeTest(t, outside, "")
	if err = os.Symlink(outside, filepath.Join(dir, "Sources/escape.swift")); err != nil {
		t.Fatal(err)
	}
	if err = c.SyncFiles(context.Background(), dir, ep, "", []string{"Sources/escape.swift"}); err == nil {
		t.Fatal("accepted escaping symlink")
	}
	for _, invalid := range []BuildOptions{
		{ControlPath: "x\n"}, {BuildLogPath: "x\r"}, {ExtraBuildArgs: []string{""}},
		{ExtraBuildArgs: []string{"x\x00"}}, {LaunchEnv: map[string]string{"BAD-KEY": "value"}},
		{LaunchEnv: map[string]string{"KEY": "\x00"}},
	} {
		if _, err = c.Build(context.Background(), dir, ep, invalid); err == nil {
			t.Fatalf("accepted %+v", invalid)
		}
	}
	if SSHArgs(ep, "x\n", "true") != nil {
		t.Fatal("unsafe control path")
	}
	if !reflect.DeepEqual(SSHArgs(ep, "", "true"), ssh(ep, "true")) {
		t.Fatal("changed default SSH")
	}
}
