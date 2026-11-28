package projectext

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"blackburn/internal/config"
	"blackburn/internal/xcodefree"
)

func project(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if _, e := xcodefree.InitProject(xcodefree.InitOptions{Dir: dir, Name: "Demo", Template: "swiftui", BundleID: "com.example.demo"}); e != nil {
		t.Fatal(e)
	}
	return dir
}
func read(t *testing.T, path string) []byte {
	t.Helper()
	b, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func put(t *testing.T, path, stringValue string) {
	t.Helper()
	if e := config.Atomic(path, []byte(stringValue)); e != nil {
		t.Fatal(e)
	}
}
func jsonFile(t *testing.T, path string) map[string]any {
	t.Helper()
	var v map[string]any
	if e := json.Unmarshal(read(t, path), &v); e != nil {
		t.Fatal(e)
	}
	return v
}

func TestAddTarget(t *testing.T) {
	for _, kind := range []string{"widget", "notification-service", "share", "ui-test", "framework"} {
		t.Run(kind, func(t *testing.T) {
			dir := project(t)
			opts := TargetOptions{Kind: kind, Name: "Extra"}
			if kind == "widget" {
				opts.AppGroup = "group.com.example.demo"
			}
			r, e := AddTarget(dir, opts)
			if e != nil {
				t.Fatal(e)
			}
			if r.Name != "Extra" || r.BundleID != "com.example.demo.Extra" || len(r.Files) != 3 {
				t.Fatalf("result: %+v", r)
			}
			for _, path := range r.Files {
				read(t, path)
			}
			p, e := xcodefree.DetectProject(dir)
			if e != nil {
				t.Fatal(e)
			}
			yaml := string(read(t, r.ProjectYML))
			typ := "app-extension"
			switch kind {
			case "framework":
				typ = "framework"
			case "ui-test":
				typ = "bundle.ui-testing"
			}
			if !strings.Contains(yaml, "type: "+typ) {
				t.Fatal(yaml)
			}
			if kind == "ui-test" {
				if !strings.Contains(yaml, "- \"Extra\"") || !strings.Contains(yaml, "- target: \"Demo\"") {
					t.Fatal(yaml)
				}
			} else {
				if !strings.Contains(yaml, "- target: \"Extra\"\n        embed: true") {
					t.Fatal(yaml)
				}
			}
			ip, e := xcodefree.ReadPlist(filepath.Join(dir, "Targets/Extra/Info.plist"))
			if e != nil {
				t.Fatal(e)
			}
			if typ == "app-extension" {
				ext, _ := plistValue(ip, "NSExtension").(xcodefree.Plist)
				want := map[string]string{"widget": "com.apple.widgetkit-extension", "notification-service": "com.apple.usernotifications.service", "share": "com.apple.share-services"}[kind]
				if xcodefree.GetString(ext, "NSExtensionPointIdentifier") != want {
					t.Fatal(ext)
				}
			}
			if kind == "widget" {
				ep, e := xcodefree.ReadPlist(p.Entitlements)
				if e != nil {
					t.Fatal(e)
				}
				if got := xcodefree.GetStringSlice(ep, "com.apple.security.application-groups"); len(got) != 1 || got[0] != opts.AppGroup {
					t.Fatal(got)
				}
				ep, e = xcodefree.ReadPlist(filepath.Join(dir, "Targets/Extra/Extra.entitlements"))
				if e != nil || len(xcodefree.GetStringSlice(ep, "com.apple.security.application-groups")) != 1 {
					t.Fatal(ep, e)
				}
			}
			before := read(t, r.ProjectYML)
			if _, e = AddTarget(dir, opts); e == nil {
				t.Fatal("duplicate accepted")
			}
			if !bytes.Equal(before, read(t, r.ProjectYML)) {
				t.Fatal("duplicate modified YAML")
			}
		})
	}
}
func TestAddTargetYAMLRefusal(t *testing.T) {
	for _, fragment := range []string{"targets: {Demo: {type: application}}", "targets:\n  Demo: {type: application}", "targets:\n  Demo:\n    type: application\n    dependencies: []", "targets:\n  Demo:\n    type: application\n    scheme: {testTargets: []}", "targets:\n  Demo:\n    type: application\n    scheme:\n      testTargets: null"} {
		t.Run(fragment, func(t *testing.T) {
			dir := project(t)
			path := filepath.Join(dir, "project.yml")
			put(t, path, "name: Demo\n"+fragment+"\n")
			before := read(t, path)
			if _, e := AddTarget(dir, TargetOptions{Kind: "ui-test", Name: "UITests"}); e == nil {
				t.Fatal("flow YAML accepted")
			}
			if !bytes.Equal(before, read(t, path)) {
				t.Fatal("YAML changed on refusal")
			}
			if _, e := os.Stat(filepath.Join(dir, "Targets")); !os.IsNotExist(e) {
				t.Fatal("created target on refusal", e)
			}
		})
	}
}
func TestTargetValidationAndRepeatedAdd(t *testing.T) {
	dir := project(t)
	for _, opts := range []TargetOptions{{Kind: "widget", Name: "../escape"}, {Kind: "widget", Name: "class"}, {Kind: "unknown", Name: "Good"}, {Kind: "widget", Name: "Demo"}, {Kind: "widget", Name: "demo"}, {Kind: "widget", Name: "Good", BundleID: "bad\nID"}, {Kind: "widget", Name: "Good", AppGroup: "no-prefix"}} {
		if _, e := AddTarget(dir, opts); e == nil {
			t.Fatalf("accepted %+v", opts)
		}
	}
	for _, name := range []string{"One", "Two"} {
		if _, e := AddTarget(dir, TargetOptions{Kind: "framework", Name: name}); e != nil {
			t.Fatal(e)
		}
	}
	yaml := string(read(t, filepath.Join(dir, "project.yml")))
	if strings.Count(yaml, "    dependencies:") != 2 {
		t.Fatal(yaml)
	}
	if _, e := xcodefree.DetectProject(dir); e != nil {
		t.Fatal(e)
	}
}

func TestAssets(t *testing.T) {
	dir := project(t)
	path, e := AddColorSet(dir, "Brand", "#FF8000", "#00112280")
	if e != nil {
		t.Fatal(e)
	}
	colors := jsonFile(t, path)["colors"].([]any)
	if len(colors) != 2 {
		t.Fatal(colors)
	}
	components := colors[1].(map[string]any)["color"].(map[string]any)["components"].(map[string]any)
	if components["alpha"] != "0.501961" {
		t.Fatal(components)
	}
	if _, e = AddColorSet(dir, "Bad", "red", "#000000"); e == nil {
		t.Fatal("invalid color accepted")
	}
	if _, e = AddColorSet(dir, "../escape", "#000000", "#000000"); e == nil {
		t.Fatal("invalid name accepted")
	}
	source := filepath.Join(t.TempDir(), "mark.svg")
	put(t, source, `<svg xmlns="http://www.w3.org/2000/svg" width="1" height="1"/>`)
	path, e = AddImageSet(dir, "Mark", map[string]string{"universal": source}, true)
	if e != nil {
		t.Fatal(e)
	}
	value := jsonFile(t, path)
	if value["properties"].(map[string]any)["preserves-vector-representation"] != true {
		t.Fatal(value)
	}
	if !bytes.Equal(read(t, source), read(t, filepath.Join(filepath.Dir(path), "universal.svg"))) {
		t.Fatal("copy differs")
	}
	if _, e = AddImageSet(dir, "Bad", map[string]string{"4x": source}, false); e == nil {
		t.Fatal("bad scale accepted")
	}
	if _, e = AddImageSet(dir, "Bad", map[string]string{"1x": source, "2x": "missing.png"}, false); e == nil {
		t.Fatal("missing source accepted")
	}
	if _, e = os.Stat(filepath.Join(dir, "Resources/Assets.xcassets/Bad.imageset")); !os.IsNotExist(e) {
		t.Fatal("created partial asset")
	}
	entries, e := ListAssets(dir)
	if e != nil || len(entries) != 4 {
		t.Fatalf("%+v %v", entries, e)
	}
}

func TestCatalog(t *testing.T) {
	dir := project(t)
	path, e := InitCatalog(dir, "en")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = InitCatalog(dir, "fr"); e != nil {
		t.Fatal(e)
	}
	if e = SetEntry(dir, "hello", "en", "Hello", "Greeting"); e != nil {
		t.Fatal(e)
	}
	if e = SetEntry(dir, "hello", "fr", "Bonjour", ""); e != nil {
		t.Fatal(e)
	}
	if e = SetEntry(dir, "bye", "en", "Bye", ""); e != nil {
		t.Fatal(e)
	}
	c, e := ListEntries(dir)
	if e != nil || c.SourceLanguage != "en" || len(c.Strings) != 2 {
		t.Fatal(c, e)
	}
	if string(c.Strings["hello"]["comment"]) != `"Greeting"` {
		t.Fatal(c)
	}
	r, e := AuditLocales(dir, []string{"en", "fr", "de"})
	if e != nil || r.OK || len(r.MissingKeys["en"]) != 0 || strings.Join(r.MissingKeys["fr"], ",") != "bye" || strings.Join(r.MissingKeys["de"], ",") != "bye,hello" {
		t.Fatal(r, e)
	}
	raw := jsonFile(t, path)
	raw["customMetadata"] = map[string]string{"keep": "yes"}
	stringsMap := raw["strings"].(map[string]any)
	stringsMap["hello"].(map[string]any)["extractionState"] = "manual"
	if e = writeJSON(path, raw); e != nil {
		t.Fatal(e)
	}
	if e = SetEntry(dir, "hello", "en", "Updated", ""); e != nil {
		t.Fatal(e)
	}
	raw = jsonFile(t, path)
	if raw["customMetadata"].(map[string]any)["keep"] != "yes" || raw["strings"].(map[string]any)["hello"].(map[string]any)["extractionState"] != "manual" {
		t.Fatal(raw)
	}
	other := t.TempDir()
	if e = SetEntry(other, "hello", "en", "Hello", ""); e != nil {
		t.Fatal(e)
	}
}
func TestStoreKit(t *testing.T) {
	dir := project(t)
	products := []StoreKitProduct{{"coins", "Coins", "100 coins", "consumable", "0.99"}, {"premium", "Premium", "Unlock", "non-consumable", "4.99"}, {"monthly", "Monthly", "Monthly access", "auto-renewable", "2.99"}}
	path, e := InitStoreKit(dir, "", products)
	if e != nil {
		t.Fatal(e)
	}
	raw := jsonFile(t, path)
	items := raw["products"].([]any)
	groups := raw["subscriptionGroups"].([]any)
	if len(items) != 2 || len(groups) != 1 {
		t.Fatal(raw)
	}
	groupLocale := groups[0].(map[string]any)["localizations"].([]any)[0].(map[string]any)
	if groupLocale["name"] != "Monthly" || groupLocale["locale"] != "en_US" {
		t.Fatal(groupLocale)
	}
	if items[0].(map[string]any)["type"] != "Consumable" || items[1].(map[string]any)["type"] != "NonConsumable" {
		t.Fatal(items)
	}
	sub := groups[0].(map[string]any)["subscriptions"].([]any)[0].(map[string]any)
	if sub["type"] != "RecurringSubscription" || sub["recurringSubscriptionPeriod"] != "P1M" {
		t.Fatal(sub)
	}
	before := read(t, path)
	if _, e = InitStoreKit(dir, "", products); e != nil {
		t.Fatal(e)
	}
	if !bytes.Equal(before, read(t, path)) {
		t.Fatal("nondeterministic storekit")
	}
	products[0].Type = "unknown"
	if _, e = InitStoreKit(dir, "", products); e == nil {
		t.Fatal("bad product accepted")
	}
	if !bytes.Equal(before, read(t, path)) {
		t.Fatal("modified on validation error")
	}
}

func TestCompliance(t *testing.T) {
	dir := project(t)
	put(t, filepath.Join(dir, "Sources/Privacy.swift"), "let defaults = UserDefaults.standard\nlet boot = ProcessInfo.processInfo.systemUptime\nlet camera = AVCaptureDevice.self\n")
	put(t, filepath.Join(dir, "node_modules/ignored.ts"), "CLLocationManager")
	r, e := AuditCompliance(dir)
	if e != nil {
		t.Fatal(e)
	}
	if r.OK || r.HasPrivacyManifest || len(r.RequiredAPIs) != 2 || strings.Join(r.MissingUsageKeys, ",") != "NSCameraUsageDescription" {
		t.Fatalf("%+v", r)
	}
	encryption := false
	for _, f := range r.Findings {
		if f.Code == "missing-encryption-declaration" && f.Severity == "warning" {
			encryption = true
		}
	}
	if !encryption {
		t.Fatal(r.Findings)
	}
	path, e := GeneratePrivacyManifest(dir, r)
	if e != nil {
		t.Fatal(e)
	}
	manifest, e := xcodefree.ReadPlist(path)
	if e != nil {
		t.Fatal(e)
	}
	if xcodefree.GetBool(manifest, "NSPrivacyTracking") || len(plistValue(manifest, "NSPrivacyAccessedAPITypes").([]any)) != 2 {
		t.Fatal(manifest)
	}
	infoPath := filepath.Join(dir, "Resources/Info.plist")
	info, e := xcodefree.ReadPlist(infoPath)
	if e != nil {
		t.Fatal(e)
	}
	xcodefree.SetValue(&info, "NSCameraUsageDescription", "Take photos.")
	xcodefree.SetValue(&info, "ITSAppUsesNonExemptEncryption", false)
	if e = xcodefree.WritePlist(infoPath, info); e != nil {
		t.Fatal(e)
	}
	r, e = AuditCompliance(dir)
	if e != nil || !r.OK || !r.HasPrivacyManifest || len(r.Findings) != 0 {
		t.Fatal(r, e)
	}
	entries := plistValue(manifest, "NSPrivacyAccessedAPITypes").([]any)
	entry := entries[0].(xcodefree.Plist)
	xcodefree.SetValue(&entry, "NSPrivacyAccessedAPITypeReasons", []string{"WRONG"})
	entries[0] = entry
	xcodefree.SetValue(&manifest, "NSPrivacyAccessedAPITypes", entries)
	if e = xcodefree.WritePlist(path, manifest); e != nil {
		t.Fatal(e)
	}
	r, e = AuditCompliance(dir)
	if e != nil || r.OK {
		t.Fatal("undeclared reason accepted", r, e)
	}
}
func TestCompliancePatternsOAuthAndIcon(t *testing.T) {
	dir := project(t)
	put(t, filepath.Join(dir, "Sources/More.m"), "NSUserDefaults @AppStorage creationDate modificationDate NSURLCreationDateKey stat (buf) lstat(buf) volumeAvailableCapacityForImportantUsage systemFreeSize statfs(buf) mach_absolute_time() activeInputModes GIDSignIn PHPhotoLibrary CLLocationManager CNContactStore HKHealthStore")
	r, e := AuditCompliance(dir)
	if e != nil {
		t.Fatal(e)
	}
	categories := map[string]bool{}
	for _, h := range r.RequiredAPIs {
		categories[h.Category] = true
	}
	if len(categories) != 5 || len(r.MissingUsageKeys) != 4 {
		t.Fatal(r)
	}
	oauth := false
	for _, f := range r.Findings {
		if f.Code == "missing-sign-in-with-apple" {
			oauth = true
		}
	}
	if !oauth {
		t.Fatal(r)
	}
	img := image.NewNRGBA(image.Rect(0, 0, 1024, 1024))
	img.Set(0, 0, color.NRGBA{R: 255, A: 128})
	var b bytes.Buffer
	if e = png.Encode(&b, img); e != nil {
		t.Fatal(e)
	}
	icon := filepath.Join(dir, "Resources/Assets.xcassets/AppIcon.appiconset/icon.png")
	if e = config.Atomic(icon, b.Bytes()); e != nil {
		t.Fatal(e)
	}
	r, e = AuditCompliance(dir)
	if e != nil {
		t.Fatal(e)
	}
	alpha := false
	for _, f := range r.Findings {
		if f.Code == "app-icon-alpha" && f.Severity == "error" {
			alpha = true
		}
	}
	if !alpha {
		t.Fatal(r)
	}
}

func TestComplianceScansCrossPlatformSources(t *testing.T) {
	dir := t.TempDir()
	if _, e := xcodefree.InitProject(xcodefree.InitOptions{Dir: filepath.Join(dir, "ios"), Name: "Demo"}); e != nil {
		t.Fatal(e)
	}
	put(t, filepath.Join(dir, "pubspec.yaml"), "flutter:\n")
	put(t, filepath.Join(dir, "lib/main.dart"), "UserDefaults")
	r, e := AuditCompliance(dir)
	if e != nil || len(r.RequiredAPIs) != 1 || r.OK {
		t.Fatal(r, e)
	}
	path, e := GeneratePrivacyManifest(dir, r)
	if e != nil || path != filepath.Join(dir, "ios/Resources/PrivacyInfo.xcprivacy") {
		t.Fatal(path, e)
	}
	r, e = AuditCompliance(dir)
	if e != nil || !r.OK {
		t.Fatal(r, e)
	}
}
