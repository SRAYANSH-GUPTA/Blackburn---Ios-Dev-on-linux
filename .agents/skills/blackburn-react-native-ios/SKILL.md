---
name: blackburn-react-native-ios
description: >-
  Build, run, debug, and package Expo (managed or bare) and bare React Native iOS apps on Intel/AMD
  Linux via Blackburn (`blackburn rn`, `mac-sim`, `blackburn ide`) without
  opening Xcode. Use when detecting React Native flavors, running Expo prebuild or CocoaPods,
  starting Metro over SSH reverse tunnels, configuring VS Code tasks, or archiving a React Native
  release `.ipa` for TestFlight/App Store Connect.
---

# React Native & Expo iOS Pipeline (`blackburn rn`)

Blackburn runs Metro on the Linux host, forwards it to the macOS guest over an SSH reverse tunnel (`127.0.0.1:8101`), executes `expo prebuild` / `pod install` / `xcodebuild` remotely in `~/.blackburn/workspaces/<projectKey>`, and installs/launches onto the leased iOS Simulator.

---

## 1. Fast Decision Workflow

1. **Inspect the project first (zero side effects)**:
   ```bash
   blackburn rn info --dir=/path/to/app --json
   ```
   Check `Flavor` (`expo-managed`, `expo-bare`, or `bare-rn`), `PackageManager` (`bun`/`pnpm`/`yarn`/`npm`), `Scheme`, `BundleID`, `NewArchEnabled`, and `HermesEnabled`.

2. **Preview the build/run plan with `--dry-run`**:
   ```bash
   blackburn rn run --dir=/path/to/app --variant=debug --dry-run --json
   ```

3. **Run on simulator (starts VM, leases simulator, launches Metro + SSH tunnel, builds & opens app)**:
   - **Debug + Fast Refresh (default)**:
     ```bash
     blackburn rn run --dir=/path/to/app --variant=debug
     ```
   - **Expo Go (managed/bare Expo only — fails on `bare-rn`)**:
     ```bash
     blackburn rn run --dir=/path/to/app --variant=expo-go
     ```
   - **Release bundle on simulator (embedded JS, no Metro)**:
     ```bash
     blackburn rn run --dir=/path/to/app --variant=release
     ```

4. **Generate VS Code launch tasks (optional)**:
   ```bash
   blackburn ide config --dir=/path/to/app --framework=react-native
   ```

5. **Open the VS Code Xcode Workspace** with **Open Xcode Workspace**
   (`blackburn.openWorkspace`) in `blackburn-ios`. Use the CLI commands below for Metro
   and prebuild operations.

---

## 2. Subcommand Reference (`internal/cli/rn.go`)

| Command | Purpose & Flags |
| :--- | :--- |
| `blackburn rn info` | Inspect `package.json`, lockfile, `app.json`, `ios/`, `Podfile.properties.json`. Flags: `--dir=DIR`, `--json` |
| `blackburn rn prebuild` | Rsync project to guest (`~/.blackburn/workspaces/<key>`), install JS deps, run `npx expo prebuild -p ios` and/or `pod install`. Flags: `--dir`, `--mode`, `--clean`, `--pods`, `--rn-from-source`, `--dry-run`, `--json` |
| `blackburn rn metro start\|stop\|status` | Manage Linux Metro bundler + SSH reverse tunnel (`-R 127.0.0.1:<port>:127.0.0.1:<port>`). Flags: `--dir`, `--mode`, `--port=8101`, `--expo-go`, `--reset-cache`, `--json` |
| `blackburn rn build` | Compile `.app` via remote `xcodebuild` (`ONLY_ACTIVE_ARCH=YES`, `COMPILER_INDEX_STORE_ENABLE=NO`). Flags: `--dir`, `--mode`, `--configuration=Debug\|Release`, `--target=simulator\|device`, `--scheme`, `--xcconfig`, `--port=8101`, `--rn-from-source`, `--udid`, `--dry-run`, `--json` |
| `blackburn rn run` | End-to-end boot simulator + start Metro/tunnel + build + `simctl install` + set `RCT_jsLocation` + `simctl launch`. Flags: `--dir`, `--mode`, `--variant=debug\|release\|expo-go`, `--port=8101`, `--no-metro`, `--rn-from-source`, `--dry-run`, `--json` |

---

## 3. Low-RAM & Alternative Runners

- **Headless automation without an interactive viewer**:
  ```bash
  blackburn up --mode=headless --wait=simulator
  blackburn rn run --dir=/path/to/app --mode=headless
  ```
- **`mac-sim` Wrapper (supports Expo & bare React Native)**:
  ```bash
  cd /path/to/app
  mac-sim up
  mac-sim run                  # Debug build + Metro tunnel
  MODE=release mac-sim run     # Release build without Metro
  MODE=go mac-sim run          # Expo Go (Expo apps only)
  RN_FROM_SOURCE=1 mac-sim run # Build React Native core from source
  ```

---

## 4. Shipping to TestFlight / App Store Connect

```bash
# Dry-run archive plan first
blackburn deploy archive --dir=/path/to/app --framework=react-native --dry-run --json

# Archive, export signed arm64 device IPA, validate, and upload to TestFlight
blackburn deploy release --dir=/path/to/app --framework=react-native --bump-build --track=testflight --wait
```
See `blackburn-appstore-deploy` for `.p8` API key, keychain `.p12`, and provisioning setup, and [references/rn-troubleshooting.md](references/rn-troubleshooting.md) for Metro, Hermes, New Architecture, and pod build troubleshooting.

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
