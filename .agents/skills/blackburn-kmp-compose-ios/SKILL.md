---
name: blackburn-kmp-compose-ios
description: >-
  Inspect, build, and run Kotlin Multiplatform or Compose Multiplatform iOS projects through
  Blackburn's macOS guest Gradle and simulator pipeline, install and launch signed apps on
  CoreDevice physical devices, and generate supported Blackburn CI workflows. Use for KMP
  iOS and physical-device workflows; KMP CI generation is currently unsupported.
---

# KMP / Compose iOS, CoreDevice, and CI

Source contract: `internal/cli/ecosystem.go` and `internal/ecosystem/{kmp,device,ci}.go`.
KMP builds run on a macOS SSH endpoint (`macbox` or `remote-mac`), not a Linux Kotlin/Native
cross-compiler. Use `macbox-ios-development` for VM/simulator lifecycle and
`blackburn-toolchain-manager` for guest toolchain readiness. These commands do not scaffold
KMP projects or install a JDK/Gradle toolchain. Inspect the project's Gradle wrapper, JDK,
Kotlin/Compose requirements, and iOS wrapper before building.

## Detect the project

```bash
blackburn kmp info --dir=/path/to/KMPApp --json
```

CLI flags accepted on each `kmp info|build|run`: `--dir` (default `.`), `--scheme`,
`--config` (default `Debug`), `--framework=auto|kmp`, `--udid`, `--dry-run`, `--json`.
`info` returns detection only; build-related flags do not execute a build. Use **`--config`**,
not the unified build command's `--configuration` flag. No `--target`, `--arch`, or `--mode`
flag is exposed by this CLI.

Detection reads `build.gradle.kts`, `build.gradle`, `shared/build.gradle.kts`,
`shared/build.gradle`, `composeApp/build.gradle.kts`, `composeApp/build.gradle`, and
`settings.gradle.kts`. After stripping comments it requires a literal
`kotlin("multiplatform")` or `org.jetbrains.kotlin.multiplatform` plugin match and a literal
`iosX64(`, `iosArm64(`, or `iosSimulatorArm64(` declaration. Version-catalog aliases and
convention-plugin-only declarations may not be detected. It does not recursively discover
arbitrary modules or evaluate Gradle.

JSON fields (Go field casing): `SchemaVersion`, `Dir`, `Name`, `IOSAppDir`, `Workspace`,
`Project`, `Scheme`, `GradleTask`, `Targets`. `Targets` lists detected iOS target tokens.
`GradleTask` in info is an inferred Debug framework task, preferring iosX64 if declared;
build recalculates it for the endpoint architecture/configuration. It infers a module prefix
from matching `shared/` or `composeApp/` sources, so inspect the plan for multi-module projects.

An optional `iosApp/` wrapper is inspected for the first `.xcworkspace` and `.xcodeproj`;
workspace is preferred for builds and scheme inference, otherwise project, with `iosApp`
as fallback scheme. Custom wrapper layouts are not detected by this implementation.

## Build and run on the simulator

```bash
blackburn kmp build --dir=/path/to/KMPApp --config=Debug --framework=kmp --dry-run --json
blackburn up --mode=headless --wait=simulator
blackburn kmp build --dir=/path/to/KMPApp --config=Debug --json
blackburn kmp run --dir=/path/to/KMPApp --scheme=iosApp --config=Debug --json
# To choose an explicit simulator:
blackburn kmp run --dir=/path/to/KMPApp --udid=SIMULATOR_UDID --config=Release --dry-run --json
```

`build|run` resolve the configured macOS endpoint. Configuration is `Debug|Release`.
Endpoint architecture `x86_64` selects `iosX64`; `arm64` selects `iosSimulatorArm64`;
`auto` runs `uname -m` on the guest and verifies that matching target was declared.
An Intel macbox simulator needs iosX64, not iosArm64 or iosSimulatorArm64.

The generated command sequence:

1. Create guest `~/.blackburn/workspaces/kmp-<hash-of-absolute-local-dir>`.
2. Rsync project sources over batch-mode SSH, excluding `.git`, `.gradle`, `build`,
   `.blackburn-build`.
3. Run guest `./gradlew [module:]link<Debug|Release>Framework<IosX64|IosSimulatorArm64>`.
4. If the wrapper exists, run `xcodebuild` against its workspace/project and chosen scheme,
   `-sdk iphonesimulator`, generic simulator destination or the supplied UDID,
   `-derivedDataPath .blackburn-build`, matching `ARCHS`, `CODE_SIGNING_ALLOWED=NO`.
5. For `run`, resolve build settings using guest Python 3 (assert exactly one `.app`),
   read its bundle identifier with PlistBuddy, and invoke `xcrun simctl install` then `launch`.

The implementation invokes simctl directly over SSH; it does not call `mac-sim` in this path.
`run` resolves the leased UDID if omitted (dry plans can fall back to `booted`) and requires
an iOS wrapper; framework-only projects can build but cannot run. No automatic wrapper/framework
linkage or Compose hot reload is supplied: the existing Xcode wrapper must consume the framework.

Result fields: `SchemaVersion`, `Target`, `Configuration`, `Architecture`, `GradleTask`,
`RemoteDir`, `Output`, `Commands`, `DryRun`. Inspect `Commands` in a dry run. Artifacts remain
in the guest workspace; this result has no local artifact download field. Dry-run still performs
local detection and endpoint resolution but skips the generated build/transfer commands.

The Go package accepts `KMPOptions.Target=device` (iosArm64/iphoneos), but **the CLI never
sets it and defaults to simulator**. Do not invent `blackburn kmp build --target=device`.
For a physical KMP app obtain a separately signed device artifact using the project's actual
macOS release workflow, then use CoreDevice below. Unified `blackburn build` and
`blackburn deploy archive|release` do not list KMP as a supported framework.

## Physical iPhone / iPad deployment with CoreDevice

A physical device is optional and separate from the simulator workflow. The device must be
reachable, paired/trusted, and usable by `devicectl` on the **macOS endpoint**. USB passthrough
or a working paired Wi-Fi connection must already exist; Blackburn does not pair devices,
create a tunnel, or forward a Linux USB device automatically. It has no transport-selection flag.
Use the discovered connection/state rather than claiming a device is connected from configuration.

```bash
blackburn device list --json
blackburn device list --dry-run --json
blackburn device install --dir=/path/to/app --device=DEVICE_IDENTIFIER \
  --artifact=dist/MyApp.ipa --dry-run --json
# Remove --dry-run to install the signed artifact.
blackburn device run --device=DEVICE_IDENTIFIER --bundle-id=com.example.myapp --dry-run --json
```

All three accept `--dir`, `--json`, `--dry-run`, `--device`, `--artifact`, `--bundle-id`;
only relevant fields are consumed by each subcommand. There are no positional arguments,
`--udid`, `--mode`, or `--framework` flags here. Install requires nonempty `--device` and
`--artifact`; run requires nonempty `--device` and `--bundle-id`.

`list` invokes guest `xcrun devicectl list devices --json-output -`. It strips a preceding
human-readable table, parses `result.devices`, and returns a normalized JSON array with
`Identifier`, `Name`, `Model`, `OSVersion`, `Connection`, `State`. Identifier falls back to
hardware UDID; Connection is transport type, State prefers tunnel state then pairing state.
Missing JSON/device IDs are errors; an empty device list is valid. Dry list returns a command
plan instead of discovering devices.

Install accepts a local `.ipa` regular file or `.app` directory; relative artifacts resolve
under `--dir`. It creates a random guest staging directory, rsyncs the artifact, unpacks IPAs
with `ditto`, requires exactly one `Payload/*.app`, and executes
`xcrun devicectl device install app --device <ID> <app>`. An EXIT trap removes staging;
transfer/execution failures also attempt cleanup. It does not sign, re-sign, or certify the
artifact's platform/provisioning, so supply a correctly signed device build.
Run invokes `xcrun devicectl device process launch --device <ID> <bundle>`.

Install/run JSON results have `DeviceID`, `ArtifactPath`, `BundleID`, `RemotePath`, `Output`,
`Commands`, `DryRun`. This is Blackburn's result with raw command output, not a promise that
underlying install/launch output is JSON. Dry install still validates the local artifact exists.

## CI/CD generation and its boundaries

```bash
# For an actual supported project, choose the provider you use:
blackburn ci init --dir=/path/to/NativeApp --provider=github-actions \
  --framework=native --branch=main --track=testflight --json
blackburn ci init --dir=/path/to/ReactNativeApp --provider=gitlab-ci \
  --framework=react-native --branch=main --track=testflight --json
```

Exact flags: `--dir`, `--provider=github-actions|gitlab-ci`,
`--framework=auto|flutter|react-native|native`, `--branch` (default `main`),
`--track` (default `testflight`), `--force`, `--json`. There is **no dry-run**.
Existing destination files are refused unless `--force` is explicit; inspect them before replacing.
Output: `Provider`, `Framework`, `Path`, `Written`.

Destinations are `.github/workflows/blackburn-ios.yml` and `.gitlab-ci.yml`.
Auto detection selects Flutter for `pubspec.yaml`, React Native for `react-native` or `expo`
in package dependencies/devDependencies, and otherwise defaults to native. It does not detect
KMP. **`--framework=kmp` is rejected as unsupported; do not use auto as a KMP workaround.**
For KMP, author a project-specific workflow only when requested, using the verified KMP command
plan and that project's Gradle/wrapper/signing setup; generated native CI is not KMP support.

Generated workflows require an already provisioned Blackburn runner and SSH macOS endpoint:
GitHub uses `runs-on: self-hosted`; GitLab uses tag `blackburn`. They do not install Blackburn,
SDKs, SSH keys, JDK, certificates, or provisioning profiles. Secret variables emitted are
`ASC_KEY_ID`, `ASC_ISSUER_ID`, `ASC_KEY_B64`, `BLACKBURN_KEYCHAIN_PASSWORD`,
`BLACKBURN_P12_PASSWORD`. `ASC_KEY_B64` is decoded to a private temporary `ASC_KEY_PATH`
with umask 077 and EXIT cleanup. Team/configuration/signing readiness must be provisioned separately.

Generated steps check/repair toolchain, run compliance audit, then:

| Framework | Preparation and checks |
| --- | --- |
| Flutter | `flutter pub get`, `flutter test`, device Release build |
| React Native / Expo | `npm ci`, `npm test -- --runInBand`, device Release build |
| Native | device Release build, `blackburn test` (requires simulator readiness) |

All finish with `blackburn deploy release --track=<track>`; this can upload on a matching branch.
The generator checks track for unsafe multiline/expression content but leaves supported track
validation to deploy (`testflight|appstore`). Compliance audit reports must be inspected explicitly:
its CLI success is not a pass/fail compliance gate. Review and adapt generated CI before enabling
it; generating a workflow does not certify live runner, hardware, signing, or ASC behavior.
