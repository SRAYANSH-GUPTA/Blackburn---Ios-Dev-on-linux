---
name: blackburn-appstore-review-and-compliance
description: >-
  Audit Blackburn iOS projects for privacy and pre-submission findings, generate reviewed
  privacy and StoreKit resources, and manage App Store Connect metadata, screenshots,
  TestFlight groups, and App Review submissions through CLI or the VS Code Xcode Workspace. Use for release
  readiness and review automation; route signing identity setup to blackburn-appstore-deploy.
---

# App Store compliance and release review

Use the local source as the contract: `internal/cli/deploy.go`, `internal/cli/project_ext.go`,
`internal/projectext/{privacy,storekit}.go`, `internal/asc/release.go`, and
`extensions/blackburn-vscode/`.
These commands implement checks and automation, not certification of Apple's acceptance.
Preserve the user's authorization boundaries before uploads, metadata changes, group assignments,
and review submission. Staging this skill does not authorize those operations.

## Audit, inspect, correct, re-audit

```bash
blackburn project compliance audit --dir=/path/to/app --json
# Preserve/review any existing manifest before generating a replacement:
blackburn project compliance generate-privacy --dir=/path/to/app --json
blackburn project compliance audit --dir=/path/to/app --json
```

Both commands accept only `--dir` (default `.`) and `--json`; there is no `--dry-run`.
Audit returns `SchemaVersion`, `OK`, `HasPrivacyManifest`, `PrivacyManifestPath`,
`RequiredAPIs`, `MissingUsageKeys`, `Findings`, and `ScannedFiles`. Findings contain
`Severity`, `Code`, `Title`, `Detail`, `File`, `SuggestedFix`.
**Inspect `OK` and every finding explicitly.** A completed audit with errors in its report
still returns CLI success; warning findings alone leave `OK` true. CI must inspect the report.

The scanner's five Required Reason API mappings are implementation defaults:

| Category token | Suggested reason | Source patterns |
| --- | --- | --- |
| `NSPrivacyAccessedAPICategoryUserDefaults` | `CA92.1` | `UserDefaults`, `NSUserDefaults`, `@AppStorage` |
| `NSPrivacyAccessedAPICategoryFileTimestamp` | `C617.1` | `creationDate`, `modificationDate`, `NSURLCreationDateKey`, `stat(`, `lstat(` |
| `NSPrivacyAccessedAPICategoryDiskSpace` | `E174.1` | `volumeAvailableCapacity*`, `systemFreeSize`, `statfs(` |
| `NSPrivacyAccessedAPICategorySystemBootTime` | `35F9.1` | `systemUptime`, `mach_absolute_time` |
| `NSPrivacyAccessedAPICategoryActiveKeyboards` | `54BD.1` | `activeInputModes` |

These are source-pattern heuristics, including matches in comments or unused code, not
semantic analysis or a full API/SDK inventory. Scanned extensions are `.swift`, `.m`, `.mm`,
`.h`, `.dart`, `.ts`, `.tsx`, `.js`. `.git`, `node_modules`, `Pods`, `DerivedData`, `build`,
and `.dart_tool` are skipped. Dependencies, indirect calls, and other source types can be missed.
The audit aggregates declarations across discovered manifests, without validating bundle placement.
It compares its fixed suggested code, so an applicable alternative approved reason can still
produce a finding. Review actual use and current Apple reason requirements before declaring reasons.

Generation **replaces** `<root>/Resources/PrivacyInfo.xcprivacy` with an XML plist containing
sorted, deduplicated detected categories/reasons, `NSPrivacyTracking=false`, empty
`NSPrivacyTrackingDomains` and `NSPrivacyCollectedDataTypes`. It does not merge existing
tracking/data disclosures, justify reasons, fix Info.plist, or verify resource inclusion.
Root is the supplied project root, or its `ios/` directory when applicable. Review the diff,
restore truthful disclosures, and ensure the manifest ships in the correct bundle.

The usage-description checks are limited to:

| Source token | Required nonempty Info.plist key |
| --- | --- |
| `AVCaptureDevice`, `UIImagePickerController` | `NSCameraUsageDescription` |
| `CLLocationManager` | `NSLocationWhenInUseUsageDescription` |
| `PHPhotoLibrary` | `NSPhotoLibraryUsageDescription` |
| `CNContactStore` | `NSContactsUsageDescription` |
| `HKHealthStore` | `NSHealthShareUsageDescription` |

Edit the detected Info.plist with specific, truthful user-facing descriptions. Local plist
handling requires XML1. An absent `ITSAppUsesNonExemptEncryption` produces a warning;
choose its value based on actual encryption use, not a blanket false default.
`GIDSignIn`, `FBSDKLoginKit`, `AuthenticationServices`, `OAuth`, or `oauth` without a
`com.apple.developer.applesignin` entitlement triggers a Sign in with Apple review warning.
It does not determine whether the real authentication flow requires that service.
Where applicable, use `blackburn project capability add sign-in-with-apple --dir=/path/to/app`
and implement the actual flow as well as matching signing capabilities.

AppIcon audit checks only PNGs inside `.appiconset/` that are exactly 1024×1024 and flags
pixels with alpha below 255 (`app-icon-alpha`). It does not validate every icon size or
compiled catalog. `blackburn project icon /path/to/icon.png --dir=/path/to/app` installs a
1024×1024 icon and flattens transparency onto white by default; review the visual result.

## StoreKit configuration

```bash
blackburn project storekit init --dir=/path/to/app --name=Products \
  --products='[{"ProductID":"com.example.app.premium","DisplayName":"Premium","Description":"Premium access","Type":"non-consumable","Price":"4.99"}]' --json
```

Exact flags: `--dir`, `--json`, `--name`, `--products`. Products may be an inline JSON array
or a file path (read relative to the process working directory, not `--dir`). JSON fields:
`ProductID`, `DisplayName`, `Description`, `Type`, `Price` (all strings).
Types: `consumable`, `non-consumable`, `auto-renewable`; IDs must be nonempty/unique and
prices numeric/nonnegative. Default name is `BlackburnProducts`. Writes/replaces
`Resources/<name>.storekit` (v3.0, USA/en_US); each auto-renewable product gets a separate
monthly subscription group. It neither creates ASC products nor configures a scheme to use it.

## Authentication, archive, validation, upload

Use `blackburn-appstore-deploy` for keychain/certificate/provisioning details. `.p8` ASC API
credentials do not supply a code-signing identity. Configure credentials before these commands;
the current CLI even loads them before `validate --offline`.

```bash
blackburn deploy auth set --key-id=ABC123DEF4 --issuer-id=ISSUER_UUID \
  --key-path=/secure/AuthKey_ABC123DEF4.p8 --team-id=TEAM123456 --json
blackburn deploy auth status --json
blackburn deploy auth verify --json
blackburn deploy archive --dir=/path/to/app --framework=native --scheme=MyApp \
  --configuration=Release --method=app-store-connect --output=./dist --dry-run --json
# Remove --dry-run to archive/export after inspecting the plan.
blackburn deploy validate ./dist/MyApp.ipa --offline --json
blackburn deploy validate ./dist/MyApp.ipa --json
blackburn deploy upload ./dist/MyApp.ipa --track=testflight --app-id=1234567890 \
  --build-number=42 --wait --release-notes='Fixes for testing' --json
blackburn deploy release --dir=/path/to/app --framework=native --output=./dist \
  --track=testflight --bump-build --wait --dry-run --json
```

Exact accepted flags:

| Command | Flags |
| --- | --- |
| `auth set` | `--key-id`, `--issuer-id`, `--key-path`, `--team-id`, `--json` |
| `auth status`, `auth verify` | `--json` |
| `archive` | `--dir`, `--framework`, `--scheme`, `--configuration`, `--method`, `--output`, `--mode`, `--dry-run`, `--json` |
| `validate <IPA>` | `--offline`, `--mode`, `--dry-run`, `--json` |
| `upload <IPA>` | `--app-id`, `--build-number`, `--track`, `--wait`, `--release-notes`, `--mode`, `--dry-run`, `--json` |
| `release` | `--dir`, `--framework`, `--output`, `--track`, `--wait`, `--release-notes`, `--bump-build`, `--mode`, `--dry-run`, `--json` |

Frameworks: `auto|flutter|react-native|native`; tracks: `testflight|appstore`.
Archive configuration defaults to `Release` (`Debug` also accepted); export methods:
`app-store-connect|release-testing|debugging`. Release uses Release/app-store-connect internally
and exposes neither `--scheme` nor `--configuration` nor `--method`.
Offline validation checks the local device IPA; online validation/upload stages it and the key
for guest `altool`. A simulator archive is not a device IPA.
`--wait` on upload needs ASC app ID and build number; release resolves them from build settings.
Release notes imply waiting; on the TestFlight track they also set beta What's New and submit
Beta App Review. `--track=appstore` upload/release does **not** submit the App Store version
for App Review. Use the separate submission operation below.

## Metadata, screenshots, TestFlight groups, App Review

These commands use HTTPS directly without a guest. They accept `--json`, but no `--dry-run`,
`--mode`, or CLI `--confirm`. They mutate remote state immediately when invoked.

```bash
blackburn deploy metadata --app-id=1234567890 --version=1.2.0 --release-type=MANUAL \
  --build-id=BUILD_RESOURCE_ID --locale=en-US --whats-new='Fixes' \
  --description='App description' --keywords='notes,writing' --promo='Promotional text' \
  --support-url=https://example.com/support --marketing-url=https://example.com --json
blackburn deploy screenshots --localization-id=LOCALIZATION_ID \
  --display-type=APP_IPHONE_67 --dir=/path/to/pngs --json
# Alternative input: --files=/path/home.png,/path/details.png (exactly one input form).
blackburn deploy groups --list --app-id=1234567890 --json
blackburn deploy groups --add --group-id=GROUP_ID --build-id=BUILD_RESOURCE_ID --json
# Execute only when submission is within the user's authorized scope:
blackburn deploy submit --app-id=1234567890 --version-id=VERSION_RESOURCE_ID --json
```

`metadata` requires `--app-id` and `--version`; it **creates a version on every invocation**,
optionally attaches `--build-id` and updates/creates `--locale`. Text flags require locale.
`--release-type` accepts `MANUAL|AFTER_APPROVAL|SCHEDULED` (default `AFTER_APPROVAL`);
no schedule-date flag exists. Empty metadata fields are omitted and cannot clear remote text.
Do not retry the entire command blindly after a partial failure. Keep returned `version.id`
and `localization.id`; ASC build IDs are resource IDs, not the numeric build number.
Use **Organizer & App Store Connect** in the VS Code Xcode Workspace for release controls;
inspect the command and remote state before applying changes.

Screenshots require `--localization-id`, `--display-type`, and exactly one of `--files` or
`--dir`. The CLI prechecks all PNG signatures; the package finds/creates a screenshot set,
reserves assets, uploads returned chunks, and commits an MD5 checksum. Dimensions/display-type
compatibility remain server validation; no processing wait or rollback is implemented.
Groups support exactly one of `--list` (requires app ID) and `--add` (requires group/build IDs).
Submission creates `/reviewSubmissions`, adds `/reviewSubmissionItems`, then marks submitted;
partial remote changes can survive a failure. Inspect ASC state before retrying.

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

Use **Compliance & Privacy** to inspect audit findings and review generated manifests,
**Targets & Resources** for StoreKit resources, and **Organizer & App Store Connect** for releases.
App Review submission requires an explicit checkbox and native VS Code confirmation identifying
the version. Preserve the authorization boundaries and remote retry precautions above.
