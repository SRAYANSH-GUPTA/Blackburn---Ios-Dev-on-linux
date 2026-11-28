---
name: blackburn-appstore-deploy
description: >-
  Manage Apple signing keychains, `.p12` certificates, provisioning profiles, Release `.ipa`
  archiving, pre-flight Mach-O/icon validation, and App Store Connect / TestFlight uploads
  (`blackburn signing`, `blackburn deploy`) without opening Xcode Organizer or
  Keychain Access. Use when configuring `AuthKey_*.p8` team API keys, importing `.p12` signing
  identities headlessly, validating device IPAs, or shipping Flutter, React Native, or Native iOS
  apps to TestFlight or App Store Connect.
---

# Headless Signing & App Store Connect Deployment (`blackburn signing` + `blackburn deploy`)

Blackburn separates **API authentication** (`AuthKey_*.p8` JWT ES256 for App Store Connect API & `altool`) from **code-signing identities** (`.p12` certificate + private key in a dedicated macOS file keychain `blackburn-build.keychain-db`) and runs the full archive → export → validate → upload → TestFlight pipeline over SSH.

---

## 1. End-to-End Release Workflow

1. **Configure & verify your App Store Connect Team API Key (`.p8`)**:
   ```bash
   blackburn deploy auth set \
     --key-id=ABC123DEF4 \
     --issuer-id=00000000-0000-0000-0000-000000000000 \
     --key-path=/secure/AuthKey_ABC123DEF4.p8 \
     --team-id=TEAM123456
   blackburn deploy auth verify --json
   ```
   *(Stored `0600` in `~/.config/blackburn/asc.toml`; overridable via `ASC_KEY_ID`, `ASC_ISSUER_ID`, `ASC_KEY_PATH`, `APPLE_TEAM_ID`. **Team** API keys are required for provisioning endpoints.)*

2. **Verify or initialize the headless guest signing keychain**:
   ```bash
   blackburn signing status --json

   # Only if manual signing / local .p12 distribution cert is needed:
   BLACKBURN_KEYCHAIN_PASSWORD='...' blackburn signing init-keychain
   BLACKBURN_KEYCHAIN_PASSWORD='...' BLACKBURN_P12_PASSWORD='...' \
     blackburn signing import-p12 /secure/dist.p12
   ```
   *(Passwords are read from environment variables and staged via `0600` ephemeral files on the guest with `EXIT` trap cleanup — never passed on CLI argv visible in `ps`.)*

3. **Sync provisioning profiles (when not relying solely on `xcodebuild -allowProvisioningUpdates`)**:
   ```bash
   blackburn signing sync --method=auto --dry-run --json
   # Or via fastlane: --method=match --bundle-id=com.example.app --readonly
   # Or via fastlane cert+sigh: --method=sigh --bundle-id=com.example.app
   ```

4. **Archive, export, validate & ship (Flutter, React Native, or Native)**:
   ```bash
   # Preview full archive + export + upload plan first:
   blackburn deploy release --dir=/path/to/app --track=testflight --bump-build --dry-run --json

   # Step-by-step OR one-command release:
   blackburn deploy archive --dir=/path/to/app --method=app-store-connect --output=./dist --json
   blackburn deploy validate ./dist/MyApp.ipa --offline --json
   blackburn deploy validate ./dist/MyApp.ipa --json
   blackburn deploy upload ./dist/MyApp.ipa --track=testflight --app-id=1234567890 \
     --build-number=42 --wait --release-notes="Bug fixes and performance improvements"
   ```
   Or use **Organizer & App Store Connect** in the VS Code Xcode Workspace.

---

## 2. Pre-Flight `.ipa` Validation Rules (`blackburn deploy validate`)

`blackburn deploy validate <IPA> --offline` checks locally on Linux (pure Go, zero macOS call):
- Opens `.ipa` zip and verifies a single `Payload/<App>.app/` bundle.
- Inspects main Mach-O executable for an **`arm64` slice with `PLATFORM_IOS` (`1`)** or `LC_VERSION_MIN_IPHONEOS` (`0x24`). Simulator builds (`platform == 7`) and `x86_64`-only archives are immediately rejected with `INCOMPATIBLE_PLATFORM` (exit `3`).
- Confirms non-empty `embedded.mobileprovision` and `Info.plist`.
- Confirms `Assets.car` or `AppIcon*.png` exists and checks PNG icons for alpha transparency (which App Store Connect rejects).

Omitting `--offline` also stages the `.ipa` and `.p8` key (cleaned up via `trap` on `EXIT`) to run `xcrun altool --validate-app ... --output-format json` on the guest.

---

## 3. Critical Rules

- **Routine Simulator builds do NOT need production signing**: Skip this workflow during daily `iphonesimulator` work.
- **`.p8` vs `.p12`**: `AuthKey_*.p8` authenticates App Store Connect API JWTs (`ES256`) and `altool`; it is **not** a code-signing private key. Only a `.p12` (or Apple Cloud signing with `-allowProvisioningUpdates`) supplies a signing identity.
- **ExportOptions reference**: See [templates/ExportOptions.plist](templates/ExportOptions.plist). Supported `--method` values: `app-store-connect`, `release-testing`, `debugging`.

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

Use **Apple Signing & Release** for signing and release controls. For structured signing
inspection, run `blackburn signing status --json`. Password forms use masked inputs and
child-process environment variables.
