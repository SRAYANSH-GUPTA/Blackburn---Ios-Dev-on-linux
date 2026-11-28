---
name: blackburn-ios-extensions-and-capabilities
description: >-
  Add WidgetKit, notification service, share, UI-test, and framework targets to Blackburn
  XcodeGen projects, wire App Groups and capabilities, and test simulator push notifications,
  deep links, and group containers without opening Xcode. Use for extension targets and
  entitlement workflows; use blackburn-native-ios-xcodefree for the base application.
---

# iOS extensions and capabilities without Xcode

Source contract: `internal/cli/{project,project_ext,sim_power}.go`,
`internal/projectext/targets.go`, `internal/xcodefree/capabilities.go`,
`internal/simenv/simenv.go`, and `extensions/blackburn-vscode/`.
Local target/capability edits need no running macOS guest. Build and simulator execution do.

## Inspect the application and YAML first

```bash
blackburn project info --dir=/path/to/MyApp --json
blackburn project capability catalog --json
blackburn project capability list --dir=/path/to/MyApp --json
```

`target add` requires an existing `project.yml` with a first `type: application` target.
It is a constrained text editor, not a general YAML parser: use space-indented block mappings
and lists; tabs, flow maps/lists, anchors, aliases, and merge keys are rejected. The implementation
requires top-level `targets`, two-space target entries, and four-space target properties.
Convert incompatible YAML deliberately before adding a target; do not assume arbitrary Xcode
projects or all valid YAML shapes are supported.

## Add a target

```bash
blackburn project target add --dir=/path/to/MyApp --kind=widget --name=TodayWidget \
  --bundle-id=com.example.myapp.widget --app-group=group.com.example.myapp --json
blackburn project target add --dir=/path/to/MyApp --kind=notification-service \
  --name=NotificationService --bundle-id=com.example.myapp.notifications --json
blackburn project target add --dir=/path/to/MyApp --kind=share --name=ShareExtension \
  --bundle-id=com.example.myapp.share --app-group=group.com.example.myapp --json
blackburn project target add --dir=/path/to/MyApp --kind=ui-test --name=MyAppUITests --json
blackburn project target add --dir=/path/to/MyApp --kind=framework --name=SharedKit --json
```

Exact flags: `--dir` (default `.`), `--kind`, `--name`, `--bundle-id`, `--app-group`, `--json`.
No positional arguments, `--force`, or `--dry-run` exist. Kind and name are required; names
must be non-keyword Swift identifiers. Duplicate target names (case insensitive) or existing
`Targets/<Name>` directories are refused. If omitted, bundle ID is the application's bundle ID
plus `.<Name>` with underscores replaced by hyphens. Explicit App Groups must already have
`group.` prefix and valid dotted identifier syntax; target add does not auto-prefix them.

The result contains `Name`, `Kind`, `BundleID`, `ProjectYML`, `Files`. Generated files under
the directory containing `project.yml`:

- `Targets/<Name>/<Name>.swift`
- `Targets/<Name>/Info.plist`
- `Targets/<Name>/<Name>.entitlements`

The YAML target points to these files and excludes plist/entitlements from sources. App icon
and accent catalog settings are cleared for the new target. The first application embeds
extensions/frameworks through a target dependency with `embed: true`. A UI-test target depends
on the application and is added to its `scheme.testTargets` instead.

| Kind | Generated behavior |
| --- | --- |
| `widget` | WidgetKit timeline sample plus ActivityKit attributes/Live Activity and WidgetBundle; Live Activity is availability-gated to iOS extension 16.1 |
| `notification-service` | `UNNotificationServiceExtension` initially passes content through; principal class and service extension point are set |
| `share` | `SLComposeServiceViewController`, text-only activation rule, completes request on post |
| `ui-test` | XCTest launch smoke test; `bundle.ui-testing` target |
| `framework` | Public Swift struct, framework target, `DEFINES_MODULE: YES`, `SKIP_INSTALL: YES` |

These are starter sources; implement actual sharing, notification modification, widgets, and
Live Activity application integration. Inspect deployment/API availability and generated diffs.
With `--app-group`, the same `com.apple.security.application-groups` value is added to both
the detected main application entitlements and the new target's entitlements, preserving existing
main groups. Without it the new target gets an empty entitlement plist.

Writes use atomic file replacement and rollback on ordinary errors: incomplete target directories
are removed; if final project.yml commit fails, original main entitlements are restored (or the
new entitlement file removed). Rollback errors are surfaced. This is not a crash-proof multi-file
transaction; inspect state after process termination or rollback errors rather than blindly retrying.

## Configure capabilities

```bash
blackburn project capability add push-notifications --dir=/path/to/MyApp --value=development --json
blackburn project capability add app-groups --dir=/path/to/MyApp --value=group.com.example.myapp --json
blackburn project capability add associated-domains --dir=/path/to/MyApp --value=applinks:example.com --json
blackburn project capability add background-modes --dir=/path/to/MyApp --value=remote-notification --json
blackburn project capability list --dir=/path/to/MyApp --json
# Remove one array value, or omit --value to remove the capability key:
blackburn project capability remove app-groups --dir=/path/to/MyApp --value=group.com.example.myapp --json
```

Subcommands: `catalog`, `list`, `add <ID>`, `remove <ID>`; flags `--dir`, `--value`, `--json`.
The capability editor operates on the detected main application files, with no target-selection
flag. It does not update all extension entitlements; inspect/edit each extension when necessary.
Local plist editing requires XML1; binary plists are rejected.

| ID | Effect |
| --- | --- |
| `push-notifications` | `aps-environment`; `development` default or `production` |
| `app-groups` | `com.apple.security.application-groups`; capability add auto-prefixes `group.` |
| `associated-domains` | `com.apple.developer.associated-domains` array |
| `keychain-sharing` | `keychain-access-groups`; auto-prefixes `$(AppIdentifierPrefix)` |
| `background-modes` | `UIBackgroundModes` array in Info.plist |
| `sign-in-with-apple` | `com.apple.developer.applesignin` contains `Default` |
| `icloud` | iCloud container identifiers, ubiquity key-value identifier, CloudDocuments service |
| `healthkit` | HealthKit entitlement and default read/write usage descriptions; customize their wording |
| `in-app-purchase` | Adds StoreKit.framework SDK dependency in project.yml |

Local entitlements do not register App IDs, authorize services, or update production provisioning.
For device distribution, ensure app/extension IDs and App Groups match signing profiles; use
`blackburn-appstore-deploy` for signing. A deep-link URL also needs its corresponding app-side
registration/handling; associated-domains alone does not register a custom URL scheme.

## Build and test

```bash
blackburn project generate --dir=/path/to/MyApp --sync-back --json
blackburn up --mode=headless --wait=simulator
blackburn build --dir=/path/to/MyApp --target=simulator --configuration=Debug
blackburn test --dir=/path/to/MyApp --scheme=MyApp
```

Generation runs guest XcodeGen; `--sync-back` fetches the generated project. Simulator builds
use the guest toolchain. Check the containing app's scheme includes the added test target.
Use the QA skill for a broader UI-test plan.

Edit [templates/push-payload.apns](templates/push-payload.apns) to replace
`Simulator Target Bundle` with the containing application's bundle identifier. Keep it consistent
with `--bundle-id`; Blackburn validates the `aps` object and passes the explicit CLI bundle ID
to simctl (it does not infer the recipient from the template).

```bash
blackburn sim push --dir=/path/to/MyApp --udid=booted --bundle-id=com.example.myapp \
  --file=/absolute/path/to/push-payload.apns --dry-run --json
# Remove --dry-run to send to the installed containing application.
blackburn sim open --udid=booted --url=myapp://home --dry-run --json
blackburn sim container --udid=booted --bundle-id=com.example.myapp --kind=groups --json
```

`push` accepts `--dir`, `--udid`, `--bundle-id`, exactly one of `--file` or `--payload`,
`--dry-run`, `--json`. Relative files resolve under `--dir`. Payload must be valid JSON with
an `aps` object; it is base64-piped over SSH into `xcrun simctl push <udid> <bundle> -`.
The template includes alert, badge, sound, and `mutable-content: 1`; verify actual extension
execution on the selected runtime rather than treating a successful push command as proof.
Simulator injection does not test an APNs server, production tokens, or delivery to physical devices.

`open` accepts `--dir`, `--udid`, `--url`, `--dry-run`, `--json`; it requires a URL scheme and
rejects whitespace/control characters, then runs `simctl openurl`.
`container` accepts `--dir`, `--udid`, `--bundle-id`, `--kind=app|data|groups`, `--json`,
with default kind `data` and **no dry-run**. It invokes `get_app_container` and returns the
trimmed guest path/output in a PlanResult (`schema_version`, `dry_run`, `commands`, `output`,
`value`); these are macOS guest paths, not Linux paths. Group container discovery does not
prove that app and extension actually share data; test reads/writes from both processes.

Omitting `--udid` resolves the leased simulator; dry plans may fall back to `booted`.
Operations require a macOS endpoint and reject the direct-ios provider.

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

Use **Targets & Resources** for target edits and **Signing & Capabilities** for capabilities.
Use the CLI push, deep-link, and container commands above with the intended simulator UDID.
