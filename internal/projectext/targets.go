// Package projectext adds resources and targets to XcodeGen projects.
package projectext

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"blackburn/internal/config"
	"blackburn/internal/xcodefree"
)

type TargetOptions struct{ Kind, Name, BundleID, AppGroup string }
type TargetResult struct {
	Name, Kind, BundleID, ProjectYML string
	Files                            []string
}

var swiftIdentifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
var bundleID = regexp.MustCompile(`^[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+$`)

func quote(s string) string { b, _ := json.Marshal(s); return string(b) }
func rootDir(dir string) string {
	for _, marker := range []string{"project.yml", "Config", "Resources"} {
		if _, e := os.Stat(filepath.Join(dir, marker)); e == nil {
			return dir
		}
	}
	if st, e := os.Stat(filepath.Join(dir, "ios")); e == nil && st.IsDir() {
		return filepath.Join(dir, "ios")
	}
	return dir
}
func writeJSON(path string, v any) error {
	b, e := json.MarshalIndent(v, "", "  ")
	if e != nil {
		return e
	}
	return config.Atomic(path, append(b, '\n'))
}
func level(s string) int { return len(s) - len(strings.TrimLeft(s, " ")) }
func endBlock(lines []string, i int) int {
	for j := i + 1; j < len(lines); j++ {
		s := strings.TrimSpace(lines[j])
		if s != "" && !strings.HasPrefix(s, "#") && level(lines[j]) <= level(lines[i]) {
			return j
		}
	}
	return len(lines)
}
func keyValue(s string) (string, string) {
	k, v, _ := strings.Cut(strings.TrimSpace(s), ":")
	return scalar(k), strings.TrimSpace(v)
}
func scalar(s string) string {
	s = strings.TrimSpace(strings.SplitN(s, " #", 2)[0])
	var v string
	if json.Unmarshal([]byte(s), &v) == nil {
		return v
	}
	return strings.Trim(s, "'")
}
func insertLines(lines []string, i int, extra ...string) []string {
	out := append([]string{}, lines[:i]...)
	out = append(out, extra...)
	return append(out, lines[i:]...)
}
func childLine(lines []string, start, end, indent int, key string) int {
	for i := start; i < end; i++ {
		k, _ := keyValue(lines[i])
		if level(lines[i]) == indent && k == key {
			return i
		}
	}
	return -1
}

func AddTarget(dir string, opts TargetOptions) (TargetResult, error) {
	r := TargetResult{Name: opts.Name, Kind: opts.Kind}
	keywords := " _ associatedtype class deinit enum extension fileprivate func import init inout internal let open operator private precedencegroup protocol public rethrows static struct subscript typealias var break case continue default defer do else fallthrough for guard if in repeat return switch where while as Any catch false is nil super self Self throw throws true try actor async await some any "
	if !swiftIdentifier.MatchString(opts.Name) || strings.Contains(keywords, " "+opts.Name+" ") {
		return r, fmt.Errorf("target name must be a Swift identifier")
	}
	switch opts.Kind {
	case "widget", "notification-service", "share", "ui-test", "framework":
	default:
		return r, fmt.Errorf("unsupported target kind %q", opts.Kind)
	}
	p, e := xcodefree.DetectProject(dir)
	if e != nil {
		return r, e
	}
	if p.ProjectYML == "" {
		return r, fmt.Errorf("project.yml is required")
	}
	r.ProjectYML = p.ProjectYML
	root := filepath.Dir(p.ProjectYML)
	b, e := os.ReadFile(p.ProjectYML)
	if e != nil {
		return r, e
	}
	lines := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	// shortcut: edit only block YAML; use XcodeGen block syntax before adding targets.
	for _, l := range lines {
		k, v := keyValue(l)
		s := strings.TrimSpace(l)
		if strings.Contains(l, "\t") || strings.HasPrefix(v, "{") || strings.HasPrefix(v, "[") || strings.HasPrefix(v, "*") || strings.HasPrefix(v, "&") || strings.HasPrefix(s, "- {") || strings.HasPrefix(s, "- *") || strings.HasPrefix(s, "<<:") {
			return r, fmt.Errorf("unsupported YAML; use block-style mappings and lists without anchors")
		}
		switch k {
		case "targets", "dependencies", "scheme", "testTargets":
			if v != "" && !strings.HasPrefix(v, "#") {
				return r, fmt.Errorf("%s requires block-style YAML", k)
			}
		}
	}
	targets := childLine(lines, 0, len(lines), 0, "targets")
	if targets < 0 {
		return r, fmt.Errorf("project has no targets")
	}
	app := -1
	appName := ""
	for i := targets + 1; i < endBlock(lines, targets); i++ {
		if level(lines[i]) != 2 {
			continue
		}
		name, v := keyValue(lines[i])
		if strings.EqualFold(name, opts.Name) {
			return r, fmt.Errorf("target %s already exists", opts.Name)
		}
		if v != "" && !strings.HasPrefix(v, "#") {
			return r, fmt.Errorf("target requires block YAML")
		}
		t := childLine(lines, i+1, endBlock(lines, i), 4, "type")
		if t >= 0 {
			_, v = keyValue(lines[t])
			if scalar(v) == "application" && app < 0 {
				app = i
				appName = name
			}
		}
	}
	if app < 0 {
		return r, fmt.Errorf("no application target")
	}
	if opts.BundleID == "" {
		opts.BundleID = p.BundleID + "." + strings.ReplaceAll(opts.Name, "_", "-")
	}
	if !bundleID.MatchString(opts.BundleID) {
		return r, fmt.Errorf("invalid bundle ID")
	}
	r.BundleID = opts.BundleID
	if opts.AppGroup != "" && (!strings.HasPrefix(opts.AppGroup, "group.") || !bundleID.MatchString(opts.AppGroup)) {
		return r, fmt.Errorf("invalid App Group identifier")
	}
	rel := "Targets/" + opts.Name
	dst := filepath.Join(root, filepath.FromSlash(rel))
	if _, e = os.Stat(dst); e == nil {
		return r, fmt.Errorf("target directory already exists")
	} else if !os.IsNotExist(e) {
		return r, e
	}
	typ := "app-extension"
	if opts.Kind == "ui-test" {
		typ = "bundle.ui-testing"
	}
	if opts.Kind == "framework" {
		typ = "framework"
	}
	if opts.Kind == "ui-test" {
		scheme := childLine(lines, app+1, endBlock(lines, app), 4, "scheme")
		if scheme < 0 {
			lines = insertLines(lines, endBlock(lines, app), "    scheme:", "      testTargets:", "        - "+quote(opts.Name))
		} else {
			tests := childLine(lines, scheme+1, endBlock(lines, scheme), 6, "testTargets")
			if tests < 0 {
				lines = insertLines(lines, endBlock(lines, scheme), "      testTargets:", "        - "+quote(opts.Name))
			} else {
				lines = insertLines(lines, endBlock(lines, tests), "        - "+quote(opts.Name))
			}
		}
	} else {
		dep := childLine(lines, app+1, endBlock(lines, app), 4, "dependencies")
		if dep < 0 {
			lines = insertLines(lines, endBlock(lines, app), "    dependencies:", "      - target: "+quote(opts.Name), "        embed: true")
		} else {
			lines = insertLines(lines, endBlock(lines, dep), "      - target: "+quote(opts.Name), "        embed: true")
		}
	}
	target := fmt.Sprintf("  %s:\n    type: %s\n    platform: iOS\n    sources:\n      - path: %s\n        excludes:\n          - Info.plist\n          - %s.entitlements\n    settings:\n      base:\n        PRODUCT_BUNDLE_IDENTIFIER: %s\n        INFOPLIST_FILE: %s/Info.plist\n        CODE_SIGN_ENTITLEMENTS: %s/%s.entitlements\n        ASSETCATALOG_COMPILER_APPICON_NAME: \"\"\n        ASSETCATALOG_COMPILER_GLOBAL_ACCENT_COLOR_NAME: \"\"\n", opts.Name, typ, rel, opts.Name, quote(opts.BundleID), rel, rel, opts.Name)
	if opts.Kind == "ui-test" {
		target += "    dependencies:\n      - target: " + quote(appName) + "\n"
	}
	if opts.Kind == "framework" {
		target += "        DEFINES_MODULE: YES\n        SKIP_INSTALL: YES\n"
	}
	lines = insertLines(lines, endBlock(lines, targets), strings.Split(strings.TrimSuffix(target, "\n"), "\n")...)
	info := xcodefree.Plist{{Key: "CFBundleIdentifier", Value: "$(PRODUCT_BUNDLE_IDENTIFIER)"}, {Key: "CFBundleName", Value: "$(PRODUCT_NAME)"}, {Key: "CFBundleExecutable", Value: "$(EXECUTABLE_NAME)"}, {Key: "CFBundleShortVersionString", Value: "1.0"}, {Key: "CFBundleVersion", Value: "1"}}
	packageType := "XPC!"
	if opts.Kind == "framework" {
		packageType = "FMWK"
	} else if opts.Kind == "ui-test" {
		packageType = "BNDL"
	}
	xcodefree.SetValue(&info, "CFBundlePackageType", packageType)
	if typ == "app-extension" {
		point := map[string]string{"widget": "com.apple.widgetkit-extension", "notification-service": "com.apple.usernotifications.service", "share": "com.apple.share-services"}[opts.Kind]
		ext := xcodefree.Plist{{Key: "NSExtensionPointIdentifier", Value: point}}
		if opts.Kind != "widget" {
			xcodefree.SetValue(&ext, "NSExtensionPrincipalClass", "$(PRODUCT_MODULE_NAME)."+opts.Name)
		}
		if opts.Kind == "share" {
			xcodefree.SetValue(&ext, "NSExtensionAttributes", xcodefree.Plist{{Key: "NSExtensionActivationRule", Value: xcodefree.Plist{{Key: "NSExtensionActivationSupportsText", Value: true}}}})
		}
		xcodefree.SetValue(&info, "NSExtension", ext)
	}
	ent := xcodefree.Plist{}
	var mainEnt xcodefree.Plist
	var originalEnt []byte
	entExisted := false
	if opts.AppGroup != "" {
		originalEnt, e = os.ReadFile(p.Entitlements)
		if e != nil && !os.IsNotExist(e) {
			return r, e
		}
		entExisted = e == nil
		mainEnt, e = xcodefree.ReadPlist(p.Entitlements)
		if e != nil && !os.IsNotExist(e) {
			return r, e
		}
		xcodefree.EnsureStringInArray(&mainEnt, "com.apple.security.application-groups", opts.AppGroup)
		xcodefree.EnsureStringInArray(&ent, "com.apple.security.application-groups", opts.AppGroup)
	}
	if e = os.MkdirAll(dst, 0700); e != nil {
		return r, e
	}
	committed := false
	defer func() {
		if !committed {
			os.RemoveAll(dst)
		}
	}()
	source := filepath.Join(dst, opts.Name+".swift")
	if e = config.Atomic(source, []byte(targetSource(opts.Kind, opts.Name))); e != nil {
		return r, e
	}
	ip := filepath.Join(dst, "Info.plist")
	ep := filepath.Join(dst, opts.Name+".entitlements")
	if e = xcodefree.WritePlist(ip, info); e != nil {
		return r, e
	}
	if e = xcodefree.WritePlist(ep, ent); e != nil {
		return r, e
	}
	if opts.AppGroup != "" {
		if e = xcodefree.WritePlist(p.Entitlements, mainEnt); e != nil {
			return r, e
		}
	}
	if e = config.Atomic(p.ProjectYML, []byte(strings.Join(lines, "\n")+"\n")); e != nil {
		if opts.AppGroup != "" {
			if entExisted {
				e = errors.Join(e, config.Atomic(p.Entitlements, originalEnt))
			} else {
				e = errors.Join(e, os.Remove(p.Entitlements))
			}
		}
		return r, e
	}
	committed = true
	r.Files = []string{source, ip, ep}
	return r, nil
}

func targetSource(kind, name string) string {
	switch kind {
	case "framework":
		return "public struct " + name + " {\n    public init() {}\n}\n"
	case "ui-test":
		return "import XCTest\n\nfinal class " + name + ": XCTestCase {\n    func testLaunch() {\n        let app = XCUIApplication()\n        app.launch()\n        XCTAssertTrue(app.wait(for: .runningForeground, timeout: 10))\n    }\n}\n"
	case "notification-service":
		return "import UserNotifications\n\nfinal class " + name + ": UNNotificationServiceExtension {\n    private var handler: ((UNNotificationContent) -> Void)?\n    private var content: UNNotificationContent?\n    override func didReceive(_ request: UNNotificationRequest, withContentHandler contentHandler: @escaping (UNNotificationContent) -> Void) {\n        handler = contentHandler\n        content = request.content\n        contentHandler(request.content)\n        handler = nil\n    }\n    override func serviceExtensionTimeWillExpire() {\n        if let content = content { handler?(content) }\n        handler = nil\n    }\n}\n"
	case "share":
		return "import Social\n\nfinal class " + name + ": SLComposeServiceViewController {\n    override func isContentValid() -> Bool { !contentText.isEmpty }\n    override func didSelectPost() {\n        extensionContext?.completeRequest(returningItems: nil)\n    }\n}\n"
	default:
		return strings.ReplaceAll(`import WidgetKit
import SwiftUI
import ActivityKit

struct SampleEntry: TimelineEntry { let date: Date }
struct Provider: TimelineProvider {
    func placeholder(in context: Context) -> SampleEntry { SampleEntry(date: Date()) }
    func getSnapshot(in context: Context, completion: @escaping (SampleEntry) -> Void) { completion(placeholder(in: context)) }
    func getTimeline(in context: Context, completion: @escaping (Timeline<SampleEntry>) -> Void) {
        completion(Timeline(entries: [SampleEntry(date: Date())], policy: .after(Date().addingTimeInterval(3600))))
    }
}
struct TARGETWidget: Widget {
    var body: some WidgetConfiguration {
        StaticConfiguration(kind: "TARGET", provider: Provider()) { entry in
            Text(entry.date, style: .time)
        }.configurationDisplayName("TARGET").description("Your app at a glance.")
    }
}
@available(iOSApplicationExtension 16.1, *)
struct TARGETAttributes: ActivityAttributes {
    struct ContentState: Codable, Hashable { var message: String }
    var title: String
}
@available(iOSApplicationExtension 16.1, *)
struct TARGETLiveActivity: Widget {
    var body: some WidgetConfiguration {
        ActivityConfiguration(for: TARGETAttributes.self) { context in
            Text(context.state.message)
        } dynamicIsland: { context in
            DynamicIsland {
                DynamicIslandExpandedRegion(.center) { Text(context.state.message) }
            } compactLeading: { Text("•") } compactTrailing: { Text("•") } minimal: { Text("•") }
        }
    }
}
@main
struct TARGETBundle: WidgetBundle {
    @WidgetBundleBuilder var body: some Widget {
        TARGETWidget()
        if #available(iOSApplicationExtension 16.1, *) { TARGETLiveActivity() }
    }
}
`, "TARGET", name)
	}
}
