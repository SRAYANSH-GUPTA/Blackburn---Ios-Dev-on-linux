# Blackburn iOS (Xcode Workspace)

A VS Code workspace for Blackburn iOS development on Linux: native Wayland simulator presentation, project configuration, signing, resources, privacy review, diagnostics and App Store Connect delivery. No runtime npm dependencies and no embedded browser simulator.

Open your iOS project folder, select the Blackburn activity bar icon and choose **Open Xcode Workspace**. In multi-root workspaces, commands ask which project to use. The four sidebar views show project identity, simulator state, signing status and host/guest tooling. Each row opens its corresponding workspace section.

The workspace has nine sections: General & Build Settings, Signing & Capabilities, Targets & Resources, Swift Packages, Compliance & Privacy, Simulator & Wayland, Diagnostics, Organizer & App Store Connect, and Toolchain & Ecosystem. Forms expose the supported Blackburn CLI operations; results and compliance findings remain visible beside the form. Build output streams into the console drawer and the **Blackburn iOS** Output channel.

## Native simulator workflow

**Launch Native Wayland Simulator** runs `blackburn up --mode=local --wait=simulator`, selects `view set native`, and runs `sim up` to open Simulator.app. **Open Simulator.app** uses the same local workflow, so it also works after headless use. A usable Wayland session, Blackburn native presentation support and a configured macOS endpoint are prerequisites. The extension does not bypass a CLI restart requirement.

**Start Headless macOS VM** runs `blackburn up --mode=headless --wait=simulator`. **Stop macOS VM** runs `blackburn down`. These actions operate on the managed Blackburn session. Closing the workspace panel leaves the VM running.

**Build & Run** prepares the simulator using the default mode, then runs `blackburn build --target=simulator` for the selected directory. Framework detection and build/install/launch behavior come from Blackburn. **Run XCTest / XCUITest** invokes `blackburn test`. **Generate VS Code Launch/Tasks & buildServer.json** runs `ide config` and adds `lsp --write-bsp` for detected native projects. Flutter and React Native use their CLI-provided IDE workflows.

## Configuration

| Setting | Default | Meaning |
| --- | --- | --- |
| `blackburn.binaryPath` | `blackburn` | Executable path; arguments are never interpreted by a shell. |
| `blackburn.defaultMode` | `local` | `local` for native Wayland, or `headless`, for build and IDE workflows. |

The CLI must already be installed and configured. Select **Toolchain & Ecosystem** to inspect Xcode, SDKs, XcodeGen, Fastlane and other available tools, sync Apple tools, repair the toolchain or generate a CI workflow. KMP information and physical-device enumeration are exposed where supported by the CLI.

## Signing and release

Select **Signing & Capabilities** to inspect identities, initialize a keychain, import a P12, sync profiles or configure App Store Connect using a local `.p8` path. Keychain and P12 passwords are requested through masked VS Code inputs and passed only through the child process environment. They are not stored by the extension.

Select **Organizer & App Store Connect** to archive, validate, upload, release, update localized version metadata, upload screenshots or manage TestFlight groups. These actions perform the named operations when submitted. App Review submission requires both the form's explicit confirmation checkbox and a native VS Code confirmation identifying the version.

The compliance audit displays the CLI's Required Reason APIs, missing usage descriptions, encryption and icon findings. Generated privacy manifests still require your review. Diagnostics includes crash listing/symbolication, bounded application logs, SourceKit build-server generation and launch waiting for LLDB; attach using the CLI-generated VS Code debug configuration.

## Security and development

Workspace Trust is required. The webview has a nonce-based CSP, no network access, no local resource roots and no arbitrary command execution interface. Action IDs and form fields are allowlisted; user data is rendered as text. Output redacts passwords, known environment secrets, private keys and common credential/token formats before it reaches either console.

From this directory:

```sh
npm install
npm run compile
npm test
npx @vscode/vsce package
```

Use Node 22.13 or newer for the dependency-free test harness. Tests use Node's built-in TypeScript stripping, assertions and test runner. If development dependencies are installed, the suite also runs the TypeScript compiler API with `strict: true`; otherwise that check is explicitly skipped. CLI-contract tests read repository Go files when run inside Blackburn. The suite never invokes Blackburn or changes a live VM.

In sandboxes that restrict Node test worker subprocesses, run:

```sh
NODE_OPTIONS=--test-isolation=none node --test test/extension.test.mjs
```

Live VS Code rendering, Wayland interaction, signing and App Store uploads require host testing. Blackburn may buffer underlying guest build output; the extension streams CLI output as soon as the CLI emits it. Output collection is bounded to 32 MiB per process.
