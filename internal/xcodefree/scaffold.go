package xcodefree

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"blackburn/internal/config"
)

type InitOptions struct{ Dir, Name, Template, BundleID, TeamID, DeploymentTarget string }
type ProjectSummary struct {
	Dir, Name, Framework, BundleID, DisplayName, MarketingVersion, BuildNumber, TeamID, DeploymentTarget, SigningStyle string
	InfoPlist, Entitlements, ProjectYML                                                                                string
	Xcodeproj, Workspace, SwiftPM                                                                                      string
	XcodeProjects, Workspaces                                                                                          []string
	Settings                                                                                                           map[string]string
	Capabilities                                                                                                       []ActiveCapability
	Packages                                                                                                           []SPMPackage
}
type SettingsPatch struct {
	BundleID, DisplayName, MarketingVersion, BuildNumber, TeamID, DeploymentTarget, SigningStyle string
	Settings                                                                                     map[string]string
}

var bundlePattern = regexp.MustCompile(`^[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+$`)
var versionPattern = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+){0,2}$`)

func InitProject(o InitOptions) (ProjectSummary, error) {
	if !identifier.MatchString(o.Name) || strings.Contains(" _ associatedtype class deinit enum extension fileprivate func import init inout internal let open operator private precedencegroup protocol public rethrows static struct subscript typealias var break case continue default defer do else fallthrough for guard if in repeat return switch where while as Any catch false is nil super self Self throw throws true try ", " "+o.Name+" ") {
		return ProjectSummary{}, fmt.Errorf("project name must be a Swift identifier")
	}
	if o.Template == "" {
		o.Template = "swiftui"
	}
	if o.Template != "swiftui" && o.Template != "uikit" {
		return ProjectSummary{}, fmt.Errorf("template must be swiftui or uikit")
	}
	if o.Dir == "" {
		o.Dir = o.Name
	}
	if o.BundleID == "" {
		o.BundleID = "com.example." + strings.ReplaceAll(o.Name, "_", "-")
	}
	if o.DeploymentTarget == "" {
		o.DeploymentTarget = "16.0"
	}
	if !bundlePattern.MatchString(o.BundleID) || !versionPattern.MatchString(o.DeploymentTarget) || strings.ContainsAny(o.TeamID, "\r\n") {
		return ProjectSummary{}, fmt.Errorf("invalid bundle ID, team ID or deployment target")
	}
	entries, e := os.ReadDir(o.Dir)
	if e != nil && !os.IsNotExist(e) {
		return ProjectSummary{}, e
	}
	if len(entries) > 0 {
		return ProjectSummary{}, fmt.Errorf("project directory must be empty")
	}
	files := map[string]string{
		"project.yml": fmt.Sprintf(`name: %s
options:
  minimumXcodeGenVersion: "2.0.0"
configs:
  Debug: debug
  Release: release
configFiles:
  Debug: Config/Debug.xcconfig
  Release: Config/Release.xcconfig
targets:
  %s:
    type: application
    platform: iOS
    sources:
      - Sources
      - path: Resources
        excludes:
          - Info.plist
          - App.entitlements
    settings:
      base:
        PRODUCT_NAME: %s
    scheme:
      testTargets:
        - %sTests
  %sTests:
    type: bundle.unit-test
    platform: iOS
    sources:
      - Tests
    settings:
      base:
        PRODUCT_BUNDLE_IDENTIFIER: %s.tests
        GENERATE_INFOPLIST_FILE: YES
        INFOPLIST_FILE: ""
        CODE_SIGN_ENTITLEMENTS: ""
    dependencies:
      - target: %s
`, o.Name, o.Name, o.Name, o.Name, o.Name, o.BundleID, o.Name),
		"Config/Base.xcconfig":                                         fmt.Sprintf("PRODUCT_BUNDLE_IDENTIFIER = %s\nIPHONEOS_DEPLOYMENT_TARGET = %s\nSWIFT_VERSION = 5.0\nTARGETED_DEVICE_FAMILY = 1,2\nINFOPLIST_FILE = Resources/Info.plist\nCODE_SIGN_ENTITLEMENTS = Resources/App.entitlements\nASSETCATALOG_COMPILER_APPICON_NAME = AppIcon\nASSETCATALOG_COMPILER_GLOBAL_ACCENT_COLOR_NAME = AccentColor\nMARKETING_VERSION = 1.0\nCURRENT_PROJECT_VERSION = 1\n", o.BundleID, o.DeploymentTarget),
		"Config/Debug.xcconfig":                                        "#include \"Base.xcconfig\"\n#include \"Signing.xcconfig\"\nSWIFT_OPTIMIZATION_LEVEL = -Onone\nSWIFT_ACTIVE_COMPILATION_CONDITIONS = DEBUG\nENABLE_TESTABILITY = YES\nDEBUG_INFORMATION_FORMAT = dwarf\n",
		"Config/Release.xcconfig":                                      "#include \"Base.xcconfig\"\n#include \"Signing.xcconfig\"\nSWIFT_OPTIMIZATION_LEVEL = -O\nSWIFT_COMPILATION_MODE = wholemodule\nDEBUG_INFORMATION_FORMAT = dwarf-with-dsym\n",
		"Config/Signing.xcconfig":                                      "CODE_SIGN_STYLE = Automatic\nDEVELOPMENT_TEAM = " + o.TeamID + "\n",
		"Resources/Assets.xcassets/Contents.json":                      "{\"info\":{\"author\":\"xcode\",\"version\":1}}\n",
		"Resources/Assets.xcassets/AppIcon.appiconset/Contents.json":   "{\"images\":[{\"idiom\":\"universal\",\"platform\":\"ios\",\"size\":\"1024x1024\"}],\"info\":{\"author\":\"xcode\",\"version\":1}}\n",
		"Resources/Assets.xcassets/AccentColor.colorset/Contents.json": "{\"colors\":[{\"idiom\":\"universal\",\"color\":{\"color-space\":\"srgb\",\"components\":{\"red\":\"0.0\",\"green\":\"0.45\",\"blue\":\"0.9\",\"alpha\":\"1.0\"}}}],\"info\":{\"author\":\"xcode\",\"version\":1}}\n",
		"Tests/" + o.Name + "Tests.swift":                              "import XCTest\n@testable import " + o.Name + "\n\nfinal class " + o.Name + "Tests: XCTestCase {\n    func testBundleIdentifier() {\n        XCTAssertNotNil(Bundle(for: Self.self).bundleIdentifier)\n    }\n}\n",
		".gitignore":                                                   ".DS_Store\n.build/\nDerivedData/\n*.xcodeproj/\n*.xcworkspace/\nxcuserdata/\n",
	}
	if o.Template == "swiftui" {
		files["Sources/BlackburnHotReload.swift"] = injectionHelper
		files["Sources/App.swift"] = "import SwiftUI\n\n@main\nstruct " + o.Name + "App: App {\n    var body: some Scene {\n        WindowGroup { ContentView() }\n    }\n}\n"
		files["Sources/ContentView.swift"] = "import SwiftUI\n\nstruct ContentView: View {\n    @ObserveInjection private var redraw\n    var body: some View {\n        Text(\"Hello, " + o.Name + "!\").padding().enableInjection()\n    }\n}\n"
	} else {
		files["Sources/AppDelegate.swift"] = "import UIKit\n\n@main\nclass AppDelegate: UIResponder, UIApplicationDelegate {}\n"
		files["Sources/SceneDelegate.swift"] = "import UIKit\n\nclass SceneDelegate: UIResponder, UIWindowSceneDelegate {\n    var window: UIWindow?\n    func scene(_ scene: UIScene, willConnectTo session: UISceneSession, options connectionOptions: UIScene.ConnectionOptions) {\n        guard let scene = scene as? UIWindowScene else { return }\n        let window = UIWindow(windowScene: scene)\n        window.rootViewController = ViewController()\n        self.window = window\n        window.makeKeyAndVisible()\n    }\n}\n"
		files["Sources/ViewController.swift"] = "import UIKit\n\nclass ViewController: UIViewController {\n    override func viewDidLoad() {\n        super.viewDidLoad()\n        view.backgroundColor = .systemBackground\n        let label = UILabel()\n        label.text = \"Hello, " + o.Name + "!\"\n        label.translatesAutoresizingMaskIntoConstraints = false\n        view.addSubview(label)\n        NSLayoutConstraint.activate([label.centerXAnchor.constraint(equalTo: view.centerXAnchor), label.centerYAnchor.constraint(equalTo: view.centerYAnchor)])\n    }\n}\n"
	}
	keys := []string{}
	for k := range files {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, p := range keys {
		if e := config.Atomic(filepath.Join(o.Dir, p), []byte(files[p])); e != nil {
			return ProjectSummary{}, e
		}
	}
	p := Plist{{"CFBundleIdentifier", "$(PRODUCT_BUNDLE_IDENTIFIER)"}, {"CFBundleName", "$(PRODUCT_NAME)"}, {"CFBundleDisplayName", o.Name}, {"CFBundleExecutable", "$(EXECUTABLE_NAME)"}, {"CFBundlePackageType", "APPL"}, {"CFBundleShortVersionString", "$(MARKETING_VERSION)"}, {"CFBundleVersion", "$(CURRENT_PROJECT_VERSION)"}, {"UILaunchScreen", Plist{}}, {"UISupportedInterfaceOrientations", []string{"UIInterfaceOrientationPortrait", "UIInterfaceOrientationLandscapeLeft", "UIInterfaceOrientationLandscapeRight"}}}
	if o.Template == "uikit" {
		SetValue(&p, "UIApplicationSceneManifest", Plist{{"UIApplicationSupportsMultipleScenes", false}, {"UISceneConfigurations", Plist{{"UIWindowSceneSessionRoleApplication", []any{Plist{{"UISceneConfigurationName", "Default Configuration"}, {"UISceneDelegateClassName", "$(PRODUCT_MODULE_NAME).SceneDelegate"}}}}}}})
	}
	if e := WritePlist(filepath.Join(o.Dir, "Resources/Info.plist"), p); e != nil {
		return ProjectSummary{}, e
	}
	if e := WritePlist(filepath.Join(o.Dir, "Resources/App.entitlements"), Plist{}); e != nil {
		return ProjectSummary{}, e
	}
	return DetectProject(o.Dir)
}
func DetectProject(dir string) (ProjectSummary, error) {
	abs, e := filepath.Abs(dir)
	if e != nil {
		return ProjectSummary{}, e
	}
	if st, e := os.Stat(abs); e != nil {
		return ProjectSummary{}, e
	} else if !st.IsDir() {
		return ProjectSummary{}, fmt.Errorf("project must be a directory")
	}
	s := ProjectSummary{Dir: abs, Name: filepath.Base(abs), Framework: "native"}
	if b, e := os.ReadFile(filepath.Join(abs, "pubspec.yaml")); e == nil && strings.Contains(string(b), "flutter:") {
		s.Framework = "flutter"
	} else if b, e := os.ReadFile(filepath.Join(abs, "package.json")); e == nil && strings.Contains(string(b), `"react-native"`) {
		s.Framework = "react-native"
	}
	root, e := discoverProjectRoot(abs)
	if e != nil {
		return s, e
	}
	if root != projectRoot(abs) {
		s.Name = filepath.Base(root)
	}
	if isSwiftPM(root) {
		e = readSwiftPM(&s, root)
		return s, e
	}
	lines, e := projectLines(root)
	if e != nil && !os.IsNotExist(e) {
		return s, e
	}
	if e == nil {
		s.ProjectYML = filepath.Join(root, "project.yml")
		for _, l := range lines {
			k, v, ok := yamlKey(l)
			if ok && indent(l) == 0 && k == "name" {
				s.Name = yamlScalar(v)
			}
		}
	}
	if s.Name == "" || s.Name == "." || s.Name == ".." || filepath.Base(s.Name) != s.Name || strings.ContainsAny(s.Name, "\r\n\x00") {
		return s, fmt.Errorf("invalid project name in project.yml")
	}
	s.Settings, e = ParseAllXcconfigDir(filepath.Join(root, "Config"))
	if e != nil {
		return s, e
	}
	if e = mergeYAMLSettings(lines, s.Settings); e != nil {
		return s, e
	}
	s.InfoPlist, s.Entitlements, e = projectPaths(root)
	if e != nil {
		return s, e
	}
	p, e := optionalPlist(s.InfoPlist)
	if e != nil {
		return s, e
	}
	if _, e = optionalPlist(s.Entitlements); e != nil {
		return s, e
	}
	s.BundleID = s.Settings["PRODUCT_BUNDLE_IDENTIFIER"]
	if v := GetString(p, "CFBundleIdentifier"); v != "" && !strings.Contains(v, "$(") {
		s.BundleID = v
	}
	s.DisplayName = GetString(p, "CFBundleDisplayName")
	s.MarketingVersion = s.Settings["MARKETING_VERSION"]
	if v := GetString(p, "CFBundleShortVersionString"); v != "" && !strings.Contains(v, "$(") {
		s.MarketingVersion = v
	}
	s.BuildNumber = s.Settings["CURRENT_PROJECT_VERSION"]
	if v := GetString(p, "CFBundleVersion"); v != "" && !strings.Contains(v, "$(") {
		s.BuildNumber = v
	}
	s.TeamID = s.Settings["DEVELOPMENT_TEAM"]
	s.DeploymentTarget = s.Settings["IPHONEOS_DEPLOYMENT_TARGET"]
	s.SigningStyle = s.Settings["CODE_SIGN_STYLE"]
	s.Capabilities, e = ListCapabilities(root)
	if e != nil {
		return s, e
	}
	s.Packages, e = ListSPMPackages(root)
	if e != nil {
		return s, e
	}
	s.XcodeProjects, _ = filepath.Glob(filepath.Join(root, "*.xcodeproj"))
	s.Workspaces, _ = filepath.Glob(filepath.Join(root, "*.xcworkspace"))
	if len(s.XcodeProjects) > 0 {
		s.Xcodeproj = s.XcodeProjects[0]
	}
	if len(s.Workspaces) > 0 {
		s.Workspace = s.Workspaces[0]
	}
	return s, nil
}
func UpdateSettings(dir string, p SettingsPatch) (ProjectSummary, error) {
	if p.BundleID != "" && !bundlePattern.MatchString(p.BundleID) {
		return ProjectSummary{}, fmt.Errorf("invalid bundle ID")
	}
	for _, v := range []string{p.MarketingVersion, p.BuildNumber, p.DeploymentTarget} {
		if v != "" && !versionPattern.MatchString(v) {
			return ProjectSummary{}, fmt.Errorf("invalid version %q", v)
		}
	}
	if p.SigningStyle != "" && p.SigningStyle != "Automatic" && p.SigningStyle != "Manual" {
		return ProjectSummary{}, fmt.Errorf("invalid signing style")
	}
	root := projectRoot(dir)
	info, _, e := projectPaths(root)
	if e != nil {
		return ProjectSummary{}, e
	}
	ip, e := optionalPlist(info)
	if e != nil {
		return ProjectSummary{}, e
	}
	updates := map[string]string{}
	for k, v := range p.Settings {
		updates[k] = v
	}
	for k, v := range map[string]string{"PRODUCT_BUNDLE_IDENTIFIER": p.BundleID, "MARKETING_VERSION": p.MarketingVersion, "CURRENT_PROJECT_VERSION": p.BuildNumber, "DEVELOPMENT_TEAM": p.TeamID, "IPHONEOS_DEPLOYMENT_TARGET": p.DeploymentTarget, "CODE_SIGN_STYLE": p.SigningStyle} {
		if v != "" {
			updates[k] = v
		}
	}
	for k, v := range updates {
		if !validAssignment(k, v) {
			return ProjectSummary{}, fmt.Errorf("invalid setting %q", k)
		}
	}
	lines, e := projectLines(root)
	hasYAML := e == nil
	if e != nil && !os.IsNotExist(e) {
		return ProjectSummary{}, e
	}
	if hasYAML {
		indices, err := settingLines(lines)
		if err != nil {
			return ProjectSummary{}, err
		}
		for _, i := range indices {
			l := lines[i]
			k, _, _ := yamlKey(l)
			if v, found := updates[k]; found {
				comment := ""
				if _, c, ok := strings.Cut(l, " #"); ok {
					comment = " #" + c
				}
				lines[i] = strings.Repeat(" ", indent(l)) + k + ": " + yamlQuote(v) + comment
			}
		}
	}
	paths, e := filepath.Glob(filepath.Join(root, "Config", "*.xcconfig"))
	if e != nil {
		return ProjectSummary{}, e
	}
	seen := map[string]bool{}
	for _, path := range paths {
		f, e := ReadXcconfig(path)
		if e != nil {
			return ProjectSummary{}, e
		}
		u := map[string]string{}
		for k, v := range updates {
			if _, ok := f.Settings[k]; ok {
				u[k] = v
				seen[k] = true
			}
		}
		if len(u) > 0 {
			if e = UpsertXcconfig(path, u); e != nil {
				return ProjectSummary{}, e
			}
		}
	}
	base := map[string]string{}
	sign := map[string]string{}
	for k, v := range updates {
		if !seen[k] {
			if k == "DEVELOPMENT_TEAM" || k == "CODE_SIGN_STYLE" {
				sign[k] = v
			} else {
				base[k] = v
			}
		}
	}
	for path, u := range map[string]map[string]string{"Base.xcconfig": base, "Signing.xcconfig": sign} {
		if len(u) > 0 {
			if e = UpsertXcconfig(filepath.Join(root, "Config", path), u); e != nil {
				return ProjectSummary{}, e
			}
		}
	}
	for k, v := range map[string]string{"CFBundleIdentifier": p.BundleID, "CFBundleDisplayName": p.DisplayName, "CFBundleShortVersionString": p.MarketingVersion, "CFBundleVersion": p.BuildNumber} {
		if v != "" {
			SetValue(&ip, k, v)
		}
	}
	if e = WritePlist(info, ip); e != nil {
		return ProjectSummary{}, e
	}
	if hasYAML {
		if e = saveProject(root, lines); e != nil {
			return ProjectSummary{}, e
		}
	}
	return DetectProject(dir)
}

const injectionHelper = `import SwiftUI

#if DEBUG
final class BlackburnInjectionObserver: ObservableObject {
    static let shared = BlackburnInjectionObserver()
    @Published var injectionNumber = 0
    private var observer: NSObjectProtocol?
    private init() {
        observer = NotificationCenter.default.addObserver(
            forName: Notification.Name("INJECTION_BUNDLE_NOTIFICATION"), object: nil, queue: .main
        ) { [weak self] _ in self?.injectionNumber += 1 }
    }
}

@propertyWrapper struct ObserveInjection: DynamicProperty {
    @ObservedObject private var observer = BlackburnInjectionObserver.shared
    var wrappedValue: Void { _ = observer.injectionNumber }
    init() {}
}
extension View {
    func enableInjection() -> AnyView { AnyView(self) }
}
#else
@propertyWrapper struct ObserveInjection {
    var wrappedValue: Void { () }
    init() {}
}
extension View {
    func enableInjection() -> Self { self }
}
#endif
`
