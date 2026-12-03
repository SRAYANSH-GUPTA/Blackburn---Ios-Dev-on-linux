---
name: blackburn-ios-ui-testing-and-qa
description: >-
  Run Xcode-free iOS QA, XCUITest, accessibility checks, and App Store screenshot
  collection with `blackburn test`, `blackburn project target add --kind ui-test`,
  and `blackburn sim`. Use for UI automation, Dynamic Type, deep links, simulated
  push, permissions, GPS/GPX, media, clipboard, certificates, and Native Wayland simulator controls.
---

# iOS UI Testing & QA (`blackburn test` + `blackburn sim`)

Use a configured `blackburn` or `remote-mac` endpoint with guest Xcode and a compatible simulator runtime. Linux drives the commands; Apple test execution stays on macOS. Read [references/qa-checklist.md](references/qa-checklist.md) for release coverage and evidence requirements.

---

## 1. Prepare a Repeatable Test

```bash
blackburn up --mode=headless --wait=simulator
blackburn sim up
blackburn project target add --dir=./MyApp --kind=ui-test --name=MyAppUITests
blackburn test --dir=./MyApp --scheme=MyApp --dry-run --json
blackburn test --dir=./MyApp --scheme=MyApp
```

`target add` requires block-style `project.yml`, creates `Targets/MyAppUITests/`, adds a `bundle.ui-testing` target dependent on the app, and adds it to the app target's `scheme.testTargets`. Run it once; duplicate names/directories are rejected. The generated test only checks foreground launch: replace it with assertions for the requested flow. `blackburn test` runs the native XCTest pipeline; it has `--scheme`, `--udid`, `--mode`, `--dry-run`, and `--json`, but no `--only-testing` flag.

Use stable SwiftUI `.accessibilityIdentifier("checkout.confirm")` or UIKit `accessibilityIdentifier` values. In XCUITest, query identifiers, use `waitForExistence(timeout:)`, and assert resulting state. Avoid fixed sleeps and localized labels as selectors. Verify labels, traits, focus order, and meaningful errors separately; identifiers do not establish accessibility quality.

## 2. Interactive Reproduction

```bash
blackburn up --mode=local --wait=simulator
blackburn view set native
blackburn sim up
blackburn sim touch 120 240
blackburn sim tap 'label=Save'
blackburn sim key home
blackburn sim text 'QA example'
blackburn sim shot /tmp/myapp-home.png
```

`touch X Y` uses logical points. `tap TARGET` forwards an agent-device click selector (the example requires a visible Save label); this is separate from XCTest. `key` supports home, enter/return, backspace/delete, tab, escape/esc, space, or a single character. Input needs the leased device (`sim up`) and the guest agent-device bridge. `shot PATH` also accepts `shot --output=PATH`.

## 3. Environment & State Matrix

```bash
blackburn sim ui --appearance=dark --content-size=accessibility-extra-extra-extra-large
blackburn sim ui --appearance=light --content-size=large
blackburn sim open --url='myapp://orders/42'
blackburn sim push --bundle-id=com.example.myapp --payload='{"aps":{"alert":{"title":"QA","body":"Open order"},"badge":1},"orderId":"42"}'
blackburn sim privacy --action=revoke --service=location --bundle-id=com.example.myapp
blackburn sim privacy --action=reset --service=location --bundle-id=com.example.myapp
blackburn sim privacy --action=grant --service=photos --bundle-id=com.example.myapp
blackburn sim location --op=set --lat=37.3349 --lon=-122.009
blackburn sim location --dir=./MyApp --op=gpx --gpx=fixtures/route.gpx
blackburn sim location --op=clear
blackburn sim pbcopy --text='QA clipboard'
blackburn sim pbpaste
blackburn sim addmedia --dir=./MyApp --path=fixtures/photo.jpg
blackburn sim cert --dir=./MyApp --path=fixtures/qa-root.pem
blackburn sim container --bundle-id=com.example.myapp --kind=data --json
blackburn sim defaults --bundle-id=com.example.myapp --json
```

These environment operations accept `--udid` (otherwise resolve the simulator), `--dir`, and `--json`. Mutating operations support `--dry-run`; `container`, `defaults`, and `pbpaste` do not. File inputs resolve relative to `--dir`. Push requires exactly one of `--payload` or `--file`, with a JSON `aps` object. Exercise foreground, background, notification tap, and cold-launch paths separately; simulated delivery does not test APNs credentials or transport.

Privacy actions are `grant|revoke|reset`. Services accepted by Blackburn: `all`, `calendar`, `contacts-limited`, `contacts`, `location`, `location-always`, `photos-add`, `photos`, `media-library`, `microphone`, `motion`, `reminders`, `siri`, `camera`, `notifications`. Guest simctl/runtime support can vary; preserve errors and test permission dialogs manually when needed. Only `reset all` can omit a bundle ID, and then affects all apps: prefer app-scoped changes.

GPX must contain a `gpx` root and valid `wpt`, `trkpt`, or `rtept` coordinates. Blackburn passes extracted coordinates to `simctl location start`; GPX timestamps are not replayed. `cert` validates a PEM `CERTIFICATE` and adds it as a simulator root certificate. Use a dedicated QA simulator: this changes trust and does not bypass app certificate pinning. `container` supports `app|data|groups` and returns a guest path; `defaults` exports JSON without writing preferences.

## 4. Screenshot Automation

```bash
blackburn sim statusbar --time=9:41 --data-network=wifi --wifi-mode=active --wifi-bars=3 --cellular-mode=active --cellular-bars=4 --battery-state=charged --battery-level=100
blackburn sim screenshots --dir=./MyApp --bundle-id=com.example.myapp --devices=booted --screens='[{"name":"home-light","deep_link":"myapp://home","appearance":"light","content_size":"large"},{"name":"home-dark","deep_link":"myapp://home","appearance":"dark","content_size":"large"}]' --out=qa/screenshots --dry-run --json
# Remove --dry-run after preparing every destination and checking screen readiness.
blackburn sim screenshots --dir=./MyApp --devices=booted --screens=home --out=qa/screenshots
blackburn sim statusbar --clear
```

Provide exactly one of `--screens` (JSON array or comma-separated names) or `--spec` (local JSON array file). Screens support `name`, `deep_link`, `appearance`, `content_size`. `--devices` accepts comma-separated UDIDs, `booted`, or built-in classes `6.9`, `6.5`, `13-ipad`; classes need available matching device records and reject ambiguity unless one match is booted. Prefer explicit UDIDs for repeatable collection.

Boot each destination and install/launch the app beforehand. The suite does not boot, install, launch by bundle ID, or wait for navigation/animations; `--bundle-id` is validated only. Named screens alone do not navigate. For asynchronous routes, establish readiness through UI tests and use individual `shot` captures if necessary. The suite writes `<device>-<screen>.png` and `manifest.json`, verifies PNG decoding, and cleans temporary guest files. It does not verify App Store dimensions or upload assets. Check actual pixel sizes and current submission requirements.

Clean status bar defaults to true (`9:41`, Wi-Fi, full battery); `--no-clean-statusbar` disables it. Zero numeric status bar values select defaults, so `--battery-level=0` cannot represent an empty battery. Suite cleanup clears status bar overrides, but leaves appearance/content size changed. Reset QA state explicitly afterward.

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

Use **Run XCTest / XCUITest** (`blackburn.runTests`) to invoke `blackburn test`.
Use the CLI environment and screenshot commands above for repeatable QA state and evidence.
