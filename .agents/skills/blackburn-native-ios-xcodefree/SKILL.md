---
name: blackburn-native-ios-xcodefree
description: >-
  Create, configure, build, unit-test, and inspect native SwiftUI and UIKit iOS apps completely
  without opening Xcode.app (`blackburn project`, `blackburn build`, `blackburn test`,
  `blackburn logs`, `blackburn ide`). Use when scaffolding new native iOS apps,
  editing Info.plist/entitlements/.xcconfig settings, toggling Apple capabilities, adding Swift
  Package Manager dependencies, installing 1024x1024 AppIcons, or running XCTest suites.
---

# Xcode-Free Native iOS Development (`blackburn project` + VS Code Xcode Workspace)

Blackburn replaces Xcode's GUI inspectors with declarative text files (`project.yml`, `Config/*.xcconfig`, `Resources/Info.plist`, `Resources/App.entitlements`), pure-Go local edits, remote `xcodegen` + `xcodebuild` execution on the macOS guest, and the VS Code Xcode Workspace (`blackburn-ios`).

---

## 1. Fast Decision Workflow

1. **Scaffold a new SwiftUI or UIKit app (pure Go, zero SSH needed)**:
   ```bash
   blackburn project init MyApp --dir=./MyApp --template=swiftui \
     --bundle-id=com.example.myapp --team=ABCDE12345 --deployment-target=17.0
   ```
   *(Templates: `swiftui` default or `uikit` with `SceneDelegate` + `UIApplicationSceneManifest`.)*

2. **Configure capabilities, SPM packages, build settings & icon locally on Linux**:
   ```bash
   blackburn project capability catalog --json
   blackburn project capability add push-notifications --dir=./MyApp
   blackburn project capability add app-groups --value=group.com.example.myapp --dir=./MyApp

   blackburn project spm add swift-collections --url=https://github.com/apple/swift-collections.git \
     --version=1.1.0 --product=Collections --dir=./MyApp

   blackburn project set --dir=./MyApp --display-name="My App" --version=1.2.0 --build-number=42
   blackburn project icon ./assets/icon-1024.png --dir=./MyApp
   ```
   *(AppIcon installer checks exact `1024x1024` dimensions and flattens transparency onto opaque white unless `--keep-alpha` is passed.)*

3. **Inspect local metadata or guest-resolved effective Xcode settings**:
   ```bash
   blackburn project info --dir=./MyApp --json
   blackburn project info --dir=./MyApp --effective --configuration=Debug --sdk=iphonesimulator --json
   ```

4. **Preview, build, run, test & stream logs**:
   ```bash
   blackburn build --dir=./MyApp --target=simulator --dry-run --json
   blackburn up --mode=headless --wait=simulator
   blackburn build --dir=./MyApp --target=simulator --configuration=Debug
   blackburn test --dir=./MyApp
   blackburn logs --dir=./MyApp --lines=100
   ```

5. **VS Code Xcode Workspace**:
   ```bash
   blackburn ide config --dir=./MyApp --framework=native
   ```

---

## 2. Built-in Capability Catalog (`internal/xcodefree/capabilities.go`)

| Capability ID | Modified Target File | Key Written |
| :--- | :--- | :--- |
| `push-notifications` | `Resources/App.entitlements` | `aps-environment` (`development`) |
| `sign-in-with-apple` | `Resources/App.entitlements` | `com.apple.developer.applesignin` (`["Default"]`) |
| `app-groups` | `Resources/App.entitlements` | `com.apple.security.application-groups` (auto-prefixes `group.`) |
| `associated-domains` | `Resources/App.entitlements` | `com.apple.developer.associated-domains` (`applinks:...`) |
| `keychain-sharing` | `Resources/App.entitlements` | `keychain-access-groups` (auto-prefixes `$(AppIdentifierPrefix)`) |
| `background-modes` | `Resources/Info.plist` | `UIBackgroundModes` (`fetch`, `remote-notification`, `location`, etc.) |
| `icloud` | `Resources/App.entitlements` | `com.apple.developer.icloud-container-identifiers`, `ubiquity-kvstore-identifier`, `icloud-services` |
| `healthkit` | Entitlements + `Info.plist` | `com.apple.developer.healthkit` + usage description keys |
| `in-app-purchase` | `project.yml` | `StoreKit.framework` SDK dependency |

> [!NOTE]
> Entitlement XML keys alone do not authorize restricted Apple services in production; ensure matching capabilities are enabled on the App ID and synced via provisioning profiles (`blackburn signing sync` or `-allowProvisioningUpdates`).

---

## 3. YAML & Plist Guardrails

- **Block-style YAML only for SPM edits**: `blackburn project spm` requires block-style YAML in `project.yml` (`packages:` and `dependencies:` lists). Flow-style inline maps (`dependencies: [{package: Foo}]`) are safely rejected without corrupting `project.yml`.
- **XML1 Plist required locally**: Local plist editing parses Apple XML1 plists and refuses compiled `bplist00` binary plists (`ErrBinaryPlist`); convert binary plists on the guest first with `plutil -convert xml1 <file>`.
- **Templates**: Reference scaffolds are included in [templates/project.yml](templates/project.yml) and [templates/Signing.xcconfig](templates/Signing.xcconfig).

## VS Code Xcode Workspace and Native Wayland

Open the project folder in **Blackburn iOS (Xcode Workspace)** (`blackburn-ios`), select the
Blackburn iOS activity bar icon, and run **Open Xcode Workspace** (`blackburn.openWorkspace`).
Workspace Trust and an installed/configured Blackburn CLI are required.

The four sidebar views are **Project & Targets**, **Simulator & Wayland**, **Apple Signing & Release**, **Toolchain & Diagnostics**.

The nine Xcode Workspace sections are **General & Build Settings**, **Signing & Capabilities**, **Targets & Resources**, **Swift Packages**, **Compliance & Privacy**, **Simulator & Wayland**, **Diagnostics**, **Organizer & App Store Connect**, **Toolchain & Ecosystem**.

For interactive simulation, run **Launch Native Wayland Simulator**
(`blackburn.launchWaylandSimulator`) or **Open Simulator.app** (`blackburn.openSimulator`).
Both prepare the native viewer with:

```bash
blackburn up --mode=local --wait=simulator
blackburn view set native
blackburn sim up
```

Use the invoking user's Wayland session. Resolve reported restart requirements explicitly.
**Start Headless macOS VM** (`blackburn.startHeadless`) uses
`blackburn up --mode=headless --wait=simulator` for automation without a viewer.
**Stop macOS VM** (`blackburn.stopVm`) runs `blackburn down`; closing the workspace panel leaves
it running. The extension calls the CLI directly. Configure `blackburn.binaryPath` and
`blackburn.defaultMode` (`local` or `headless`) as needed.

Use **Build & Run on Simulator** (`blackburn.buildAndRun`) to prepare the selected mode and
run `blackburn build --target=simulator`. **Run XCTest / XCUITest** (`blackburn.runTests`) runs
`blackburn test`. **Generate VS Code Launch/Tasks & buildServer.json**
(`blackburn.generateIdeConfig`) generates IDE configuration and the native LSP descriptor.
Use `blackburn project info --dir=./MyApp --json` for structured project inspection.
