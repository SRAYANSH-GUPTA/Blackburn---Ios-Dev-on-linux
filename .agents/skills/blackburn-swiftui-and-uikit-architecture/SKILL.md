---
name: blackburn-swiftui-and-uikit-architecture
description: >-
  Structure maintainable Xcode-free SwiftUI and UIKit apps using Blackburn's
  project.yml, .xcconfig, asset catalogs, string catalogs, StoreKit configuration,
  and privacy manifests. Use `blackburn project asset`, `blackburn project l10n`,
  `blackburn project storekit`, `blackburn project compliance`, `blackburn preview`,
  and `blackburn lsp` when implementing native screens, resources, or app architecture.
---

# SwiftUI & UIKit Architecture (`project.yml` + Native Resources)

Keep the existing app's structure and add only the separation its features need. Blackburn edits declarative files locally on Linux and uses guest `xcodegen` / `xcodebuild`; do not hand-edit generated `.pbxproj` files.

---

## 1. Project Shape & Ownership

```bash
blackburn project init MyApp --dir=./MyApp --template=swiftui --bundle-id=com.example.myapp --deployment-target=17.0
# Use --template=uikit instead for AppDelegate / SceneDelegate scaffolding.
blackburn project info --dir=./MyApp --json
blackburn project generate --dir=./MyApp --sync-back
```

| Path | Responsibility |
| :--- | :--- |
| `project.yml` | XcodeGen targets, sources/resources, dependencies, schemes, config mappings |
| `Config/Base.xcconfig` | Shared bundle/deployment/Swift/build settings |
| `Config/Debug.xcconfig`, `Release.xcconfig` | Optimization, testability, symbol output; include base/signing configs |
| `Config/Signing.xcconfig` | Signing style and team |
| `Sources/` | SwiftUI App/screens or UIKit AppDelegate/SceneDelegate/controllers; feature logic |
| `Tests/`, `Targets/` | Tests and generated additional targets |
| `Resources/Info.plist`, `App.entitlements` | Usage descriptions, lifecycle metadata, capabilities |
| `Resources/Assets.xcassets` | Adaptive colors, images, AppIcon |
| `Resources/Localizable.xcstrings` | Localized string catalog JSON |
| `Resources/BlackburnProducts.storekit` | Default generated purchase configuration JSON |
| `Resources/PrivacyInfo.xcprivacy` | Privacy manifest XML plist |

Catalogs, StoreKit files, and privacy manifests are added when needed; initial scaffold does not create all of them. Keep block-style YAML for Blackburn's target/SPM editors. Ensure added resources remain in the appropriate target's resource membership after regeneration. `project generate --sync-back` fetches generated project output; edit `project.yml` and regenerate for lasting changes.

## 2. State, Concurrency & UI Boundaries

- SwiftUI: views render state; keep network/storage work in a model or existing service. Use `@State` for view-owned state and explicit inputs/bindings for shared state. For an iOS 17+ app, an `@Observable` model is an option; keep an existing ObservableObject design if it already works. Own long-running work deliberately and cancel screen work when appropriate.
- UIKit: keep app/scene setup thin; controllers own presentation/lifecycle and call feature models. Use Auto Layout safe-area guides, preferred text styles, and `adjustsFontForContentSizeCategory`. Bridge existing SwiftUI via `UIHostingController`, or UIKit via representables, when a feature needs it.
- Isolate UI mutation to `@MainActor`; use actors or existing synchronized owners for mutable shared data. Await asynchronous services without blocking the main thread. Handle cancellation/errors and reject stale results after navigation. Use `Sendable` values across isolation boundaries; do not silence data-race errors with unchecked conformance or blanket unsafe isolation.
- Scaffold sets `SWIFT_VERSION = 5.0`; Swift 6 is not implicitly enabled. Migrate deliberately through `.xcconfig` (for example `SWIFT_STRICT_CONCURRENCY = complete`, then `SWIFT_VERSION = 6.0` with a compatible guest compiler), fix diagnostics, and build/test each target. Do not change deployment target merely to hide a concurrency error.
- Use stable `.accessibilityIdentifier("checkout.confirm")` / `accessibilityIdentifier` for automation, plus useful spoken labels/traits. SwiftUI semantic fonts and UIKit Dynamic Type must survive accessibility text sizes. Keep navigation/deep-link handling testable in the app's existing routing layer; validate route input before loading private data.

## 3. Adaptive Assets & Localized Strings

```bash
blackburn project asset color --dir=./MyApp --name=Surface --light='#FFFFFF' --dark='#1C1C1E'
blackburn project asset image --dir=./MyApp --name=Logo --1x=./art/logo.png --2x=./art/logo@2x.png --3x=./art/logo@3x.png
blackburn project asset image --dir=./MyApp --name=Mark --1x=./art/mark.pdf --preserve-vector
blackburn project asset list --dir=./MyApp --json
blackburn project l10n init --dir=./MyApp --source-lang=en
blackburn project l10n set --dir=./MyApp --key=checkout.confirm --locale=en --value=Confirm --comment='Checkout button'
blackburn project l10n set --dir=./MyApp --key=checkout.confirm --locale=fr --value=Confirmer
blackburn project l10n list --dir=./MyApp --json
blackburn project l10n audit --dir=./MyApp --locales=en,fr --json
```

Colors accept `#RRGGBB` or `#RRGGBBAA` and write universal light + luminosity-dark entries in `<name>.colorset/Contents.json`. Use `Color("Surface")` or `UIColor(named: "Surface")` so appearance changes resolve adaptively. Image CLI accepts `--1x`, `--2x`, `--3x` and `.png`, `.jpg`, `.pdf`, `.svg`; there is no CLI `--universal` flag. Source image paths are relative to the process working directory, not `--dir`. `--preserve-vector` sets the catalog property; validate rendering with the selected SDK. Multiple discovered `Assets.xcassets` catalogs are rejected; otherwise missing catalogs default to `Resources/Assets.xcassets`. Reusing an asset name writes that asset's contents: review diffs before replacing existing resources.

`Localizable.xcstrings` uses `sourceLanguage`, `version: "1.0"`, and `strings[key].localizations[locale].stringUnit` with `state: translated` and `value`. Edits preserve unknown metadata and existing variation fields. `l10n audit` only checks presence of a stringUnit value for each requested locale/key: an empty locale list checks nothing, and plural/translation quality needs separate review. Use localized keys in UI, preserve translator comments, and test long strings/RTL where relevant.

## 4. StoreKit Configuration

```bash
blackburn project storekit init --dir=./MyApp --name=BlackburnProducts --products='[{"productID":"com.example.myapp.premium","displayName":"Premium","description":"Premium access","type":"non-consumable","price":"4.99"}]'
```

`--products` accepts a JSON array or a JSON file path relative to the process working directory. Fields are `ProductID`, `DisplayName`, `Description`, `Type`, `Price` (JSON matching is case-insensitive). Types: `consumable`, `non-consumable`, `auto-renewable`. IDs must be unique/nonempty; prices are numeric strings. Output is StoreKit version 3.0 JSON in `Resources/<name>.storekit`; default name is `BlackburnProducts`. Auto-renewables get a separate generated subscription group per product and monthly `P1M` period. Generation rewrites the file; preserve customized configurations before rerunning.

Generating a `.storekit` file does not activate it in a scheme, create App Store Connect products, or prove purchases work. Configure the intended scheme/testing setup in declarative project configuration, and exercise success/cancel/failure/restore and entitlement state through the app's existing purchase service.

## 5. Privacy & Compliance

```bash
blackburn project compliance audit --dir=./MyApp --json
blackburn project compliance generate-privacy --dir=./MyApp --json
```

Audit is a source-pattern scan, not a compiled-binary or App Store validation. It scans source for Required Reason API tokens, usage descriptions, authentication references, encryption declaration, and transparent 1024px PNG icons, skipping common generated/dependency folders. Read the report's `OK` and `Findings`; a completed CLI call alone does not mean compliance passed. L10n auditing similarly returns its result rather than failing solely because entries are missing.

`generate-privacy` overwrites `Resources/PrivacyInfo.xcprivacy` with tracking false, empty tracking domains/data collection arrays, and API categories/reasons inferred from source. Preserve existing reviewed declarations before using it. Its suggested mappings are UserDefaults `CA92.1`, file timestamps `C617.1`, disk space `E174.1`, boot time `35F9.1`, active keyboards `54BD.1`. The scanner expects these particular codes and can flag an alternative valid reason: review context rather than replacing a truthful declaration to satisfy a heuristic.

Use [templates/PrivacyInfo.xcprivacy](templates/PrivacyInfo.xcprivacy) as an XML structure example; remove unused API examples and select only reasons that describe actual behavior. Review collection/tracking by the app and dependencies; empty arrays are claims, not safe defaults for every app. Apple documents the schema and approved reasons in [NSPrivacyAccessedAPITypeReasons](https://developer.apple.com/documentation/bundleresources/app-privacy-configuration/nsprivacyaccessedapitypes/nsprivacyaccessedapitypereasons). Add meaningful Info.plist usage strings separately and ensure each bundle includes its manifest; manifest generation does not grant permissions or capabilities.

## 6. Edit / Preview / Inspect

```bash
blackburn ide config --dir=./MyApp --framework=native
blackburn lsp --dir=./MyApp --write-bsp
blackburn preview --dir=./MyApp --scheme=MyApp --once
blackburn preview --dir=./MyApp --scheme=MyApp
blackburn test --dir=./MyApp --scheme=MyApp
```

Build once to sync sources before the editor-managed `blackburn lsp --dir=./MyApp` stdio proxy. The generated `buildServer.json` points at this sourcekit-lsp bridge; it does not install editor integration. Preview rebuilds/installs/launches the simulator app after changes in `Sources`, `Resources`, `Config`, `Tests`, `project.yml`; it is not Canvas or in-process Swift reload. Watch mode does not build until a change; `Targets/` edits need manual rebuilding.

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

Use **Targets & Resources** for assets and localization, **Compliance & Privacy** for audit
findings and manifest review, and **Swift Packages** for package dependencies. Use the CLI
image-import and resource commands above as needed; review file replacements before applying them.
