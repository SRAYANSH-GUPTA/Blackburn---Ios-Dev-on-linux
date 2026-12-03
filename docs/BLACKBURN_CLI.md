# Blackburn CLI

The Go CLI owns the clean-room Blackburn VM and simulator runtime. The runtime
implementation is in internal/vm, internal/simpool, and internal/guest. See
[NATIVE_VM_ENGINE_ARCHITECTURE.md](NATIVE_VM_ENGINE_ARCHITECTURE.md) for engine
boundaries and this reference for the command contract.

## Runtime, configuration, and paths

The default config file is ~/.config/blackburn/config.toml (or
XDG_CONFIG_HOME/blackburn/config.toml). The VM-related top-level settings are:

| Key | Values or behavior |
| --- | --- |
| runtime | host (default) or container |
| vm_name | Local VM name; defaults to mac |
| data_dir | Optional absolute Blackburn data root |

The default data root is ~/.local/share/blackburn. With default paths, VM files
live in ~/.local/share/blackburn/reims/vms/<name>. Runtime sources, installed
binaries, logs, and run state are also stored below the selected data directory.

The host runtime runs QEMU directly on Linux without Docker. The optional
container runtime uses runtime/container/Dockerfile. Select runtime = "container"
in config or set BLACKBURN_RUNTIME=container. Set BLACKBURN_CONTAINER_BIN to
choose the container command (default docker), BLACKBURN_CONTAINER to choose the
image/container name (default blackburn-vm), and BLACKBURN_RENDER_NODE to select
the render node (default /dev/dri/renderD128). The direct-process setting BLACKBURN_NVIDIA enables NVIDIA
container GPU passthrough when set to 1 or true.

The config path can be overridden with BLACKBURN_CONFIG. Session/operation state
defaults to XDG_STATE_HOME/blackburn (or ~/.local/state/blackburn) and can be
overridden with BLACKBURN_STATE_DIR. BLACKBURN_TIMEOUT sets the long build
timeout. XDG_DATA_HOME and XDG_CONFIG_HOME use their normal Linux meanings.

### BLACKBURN environment settings

The default literal environment file is ~/.config/blackburn/env; set
BLACKBURN_ENV to another path. This file is not sourced as shell code, and
process environment values take precedence. The file loader accepts these
settings:

| Setting | Meaning |
| --- | --- |
| BLACKBURN_ENV | Path to the literal settings file |
| BLACKBURN_DATA_DIR | Override the data root |
| BLACKBURN_VM | Override the selected VM name |
| BLACKBURN_RUNTIME | Select host or container |
| BLACKBURN_RENDER_NODE | Select the Vulkan render node |
| BLACKBURN_CONTAINER_BIN | Select Docker/Podman-compatible executable |
| BLACKBURN_CONTAINER | Select container/image name |
| BLACKBURN_SSH_HOST | Guest SSH alias used by Blackburn tools |
| BLACKBURN_SIM_STATE_DIR | Simulator lease state directory |

Additional process-environment overrides include BLACKBURN_MODE,
BLACKBURN_PROFILES_<MODE>_<FIELD>, BLACKBURN_ENDPOINTS_<NAME>_<FIELD>,
BLACKBURN_GUEST_MEMORY_MIB, BLACKBURN_VCPUS, BLACKBURN_SSH_ALIAS,
BLACKBURN_CONFIG, BLACKBURN_STATE_DIR, and BLACKBURN_TIMEOUT. The profile and
endpoint overrides use the TOML scalar field names in uppercase.

Use config show --effective to inspect merged configuration. Use config get KEY,
config set KEY VALUE, config validate, and config show to read, update, validate,
or print the TOML file. Configuration uses schema version 1. Modes are headless,
studio, hybrid, and direct; aliases agent, local, and remote normalize to
headless, studio, and hybrid.

## Native VM commands

~~~text
blackburn vm build [--upstream] [--container-image]
blackburn vm create [--name=NAME] [--disk=SIZE] [--start]
blackburn vm migrate [--source=DIR] [--destination=DIR] [--dry-run] [--copy] [--force]
blackburn vm gpus
blackburn vm next
blackburn vm ssh-bootstrap
blackburn vm qmp <status|powerdown|screendump PATH|send-key [--hold-ms=MS] KEY...>
~~~

| Command | Flags and behavior |
| --- | --- |
| vm build | --upstream skips Blackburn patches. --container-image builds the optional container image; runtime = container also builds it. Fetches pinned external runtime sources and compiles Reims/QEMU locally. |
| vm create | --name defaults to vm_name; --disk passes a disk size to reims-ctl; --start starts after creating. Requires an active local VM profile. |
| vm migrate | --source defaults to the legacy per-user data directory; --destination defaults to data_dir. --dry-run prints planned actions without writes. --copy retains the source. --force retains a conflicting destination as backup. Legacy VM must be stopped. |
| vm gpus | Lists detected Vulkan/GPU device records. Takes no flags. |
| vm next | Prints the next unused VM name and a create command. Takes no flags. |
| vm ssh-bootstrap | Creates the host-side Blackburn SSH key/config for Host blackburn. Takes no flags. |
| vm qmp status | Queries QMP status for the configured VM. |
| vm qmp powerdown | Requests guest powerdown through QMP. |
| vm qmp screendump PATH | Writes a QEMU screenshot to PATH. |
| vm qmp send-key | Accepts one or more QEMU key names and --hold-ms in the inclusive range 0–60000; default is 100 ms. |

blackburn vm build downloads or updates the pinned external build inputs
reims-vgpu, qemu-reims-vgpu, and reims-util. metal2vulkan is pinned by the
upstream Reims dependency. These sources are not vendored in this repository.
The pinned source versions are recorded in internal/vm/versions.go and
THIRD_PARTY_LICENSES.md.

The legacy migration defaults to ~/.local/share/macbox as its source when
--source is omitted. It discovers VM configurations, refuses running/paused
instances, sanitizes migrated VM settings, updates the Blackburn config and VM
registration, copies SSH credentials, and writes the Host blackburn SSH entry.
Review the actions first:

~~~bash
blackburn vm migrate --dry-run
blackburn vm migrate
~~~

Configuration loading normalizes endpoint provider = "macbox" to "blackburn".
The config setter does the same, and saved session provider values are normalized
when session state is read. Existing data is not moved or deleted by this
normalization; use vm migrate to transfer legacy VM data.

## Runtime initialization and lifecycle

~~~bash
blackburn init [--auto]
blackburn doctor [--mode=PRESET] [--json]
blackburn status [--json]
blackburn up [--mode=PRESET] [--wait=simulator]
blackburn down [--timeout=120s]
~~~

init probes x86_64 Linux/KVM, /dev/udmabuf, host memory, supported PCI GPUs,
Vulkan, and the selected runtime. It writes optimized local profiles and
prepares the workspace; --auto skips the confirmation prompt. It does not
install host packages, macOS, or Xcode.

Local hardware support requires Linux kernel 7.2 or later, accessible /dev/kvm
and /dev/udmabuf, and a supported Vulkan stack. The host probe recognizes Intel
PCI vendor 0x8086 with ANV, AMD 0x1002 with RADV, and NVIDIA 0x10de with NVIDIA
Vulkan. Host-native runtime is the default and has no Docker overhead. Container
mode requires the selected Docker/Podman-compatible executable.

up selects one of four modes: headless, studio, hybrid, or direct. headless is
the automation preset; studio enables Native Wayland presentation; hybrid uses
a configured remote Mac endpoint; direct is experimental and currently
unavailable. --wait=simulator waits for simulator readiness after VM startup.
down requests graceful shutdown and accepts a positive --timeout duration.

## Simulator and viewer commands

~~~bash
blackburn sim up
blackburn sim status
blackburn sim install /path/to/App.app
blackburn sim run com.example.app
blackburn sim shot /path/to/screenshot.png
blackburn sim down
blackburn view list
blackburn view get
blackburn view set native
blackburn view detach
~~~

simulator operations use the project checkout to maintain a per-project lease.
install accepts a local .app, validates its Mach-O architecture and iOS Simulator
platform, stages it to the guest, and installs it. It does not launch the app;
run launches an installed bundle identifier. shot captures the leased simulator.
The additional sim operations include touch, tap, key, text, stream, open, push,
privacy, location, ui, statusbar, addmedia, cert, container, defaults, pbcopy,
pbpaste, and screenshots. See the simulator power-tools section below for their
specific flags.

view values are none and native (aliases studio and local). view set can require
a restart; --allow-restart explicitly permits it and interrupts the running app
or debugger. view detach selects none. The view command requires a managed local
VM session.

The guest provisioning helper is deployed at ~/.blackburn/blackburn-guest over
SSH and can run base, tools, apple-tools, xcode, runtime, pool, and prewarm
operations. Blackburn also invokes it automatically for guest provisioning and
Metal prewarm where required.

## IDE configuration and F5 preflight (Phase 4)
Install the Dart/Flutter VS Code extensions, the Dart SDK, and the simulator-capable
`xcross` executable on the Linux extension host's PATH. `blackburn` must also be on
that PATH. VS Code Remote uses the remote Linux extension host's installation.
Use this checkout's xcross implementation: its DAP forwards launch environment
variables, consumes simulator flags from `args`, and recognizes the simulator's
forwarded `vm-service:` marker. An older installed xcross may lack these changes.

```bash
blackburn ide config --dir=/path/to/flutter_app --mode=headless
blackburn ide config --dir=/path/to/flutter_app --mode=headless --dry-run
blackburn ide f5 --dir=/path/to/flutter_app --mode=headless --dry-run
blackburn ide f5 --dir=/path/to/flutter_app --mode=headless --json
blackburn ide status --dir=/path/to/flutter_app --json
```

`--dir` defaults to the current directory, which must contain a Flutter
`pubspec.yaml`. Mode aliases and config/environment precedence match `up`.
`config` generates `.vscode/launch.json`, `tasks.json`, `settings.json`, and
`blackburn_dap.dart`. It merges the named Blackburn launch/task entries, retains
other configurations and settings, and preserves extra fields in managed entries.
JSONC comments and trailing commas are accepted. Changed files are normalized to
JSON, with the first original retained as `.blackburn-backup` (including comments).
Malformed files, symlinks, non-array task/configuration lists, existing unrelated
adapter settings, and an unrelated file at the shim path fail before writes.
Resolve adapter-setting conflicts explicitly before retrying. Generation is
idempotent; changing `--mode` updates the managed task and launch environment.
Dry-run emits a JSON plan without writes, provider calls, leases, or builds.

Open the Flutter project folder in VS Code. Select **Blackburn: iOS Simulator
(xcross DAP)** in Run and Debug and press F5. The launch uses `type: dart` and
`debuggerType: dart` to select the custom adapter without relying on stock Flutter's
Linux iOS device discovery. Both Dart adapter settings point to the generated
source shim, which delegates to `xcross flutter dap`; unmarked launches remain
routed by xcross to its stock adapter path.

The pre-launch task invokes `blackburn ide f5` with the configured mode and project
path. It acquires the CLI operation lock, ensures the VM/profile is compatible,
checks endpoint architecture, verifies the Metal prewarm barrier, leases/boots the
simulator through Blackburn simulator pool, and waits for `simctl bootstatus` on that explicit UDID.
Provider processes run in the selected project directory so Blackburn simulator pool's checkout
claim resolves correctly. Profile conflicts return the existing resource/restart
errors; this command never grants restart permission. Direct iOS is rejected.
Preflight diagnostics go to stderr; `--json` emits one launch-result object.
Human output supplies exported environment variables and a shell-quoted run line.

Preflight writes a private `.dart_tool/blackburn/launch.json` containing the leased
device, launch environment, and argv. The shim reads it when the DAP launch arrives,
replaces `__BLACKBURN_LEASED_UDID__`, and applies the resolved endpoint environment.
No UUID needs editing in launch.json. Failed readiness removes the previous launch
record before starting lifecycle work. xcross then owns compilation, deployment,
the app, authenticated loopback VM-service forwarding, and hot reload/restart.
The separate **Blackburn: build simulator** task runs
`xcross flutter build --target-platform simulator --debug` after preflight for
manual build verification; F5 lets xcross's run path perform its own build.

For a remote Mac, configure the verified simulator architecture before offline
configuration generation (Intel `x86_64`, Apple Silicon `arm64`):

```bash
blackburn config set endpoints.lan_mac.ssh_alias my-mac
blackburn config set endpoints.lan_mac.architecture arm64
blackburn ide config --dir=/path/to/flutter_app --mode=hybrid
```

An `auto` architecture is probed by real `ide f5`; offline config/dry-run requires
an explicit architecture. The selected architecture must match the observed Mac
host architecture. Hybrid prepares the remote simulator without allocating local
QEMU RAM or prewarming Apple's VM-specific graphics plugin. Remote stream/viewer
setup remains separate.

The shim forwards DAP frames with byte-counted UTF-8 framing and records DAP
`output` event text under `.dart_tool/blackburn/xcross.log`. This log can include
VM authentication tokens; preflight creates it with mode 0600 and resets it for
the next debug session. `ide status` checks the managed VS Code entries and shim,
parses forwarded `vm-service:` / `BLACKBURN_READY` markers, retains the exact auth
path/query, deduplicates endpoints, and probes their authenticated WebSocket
handshakes. Raw engine HTTP announcements refer to guest ports and are ignored.
Saved endpoints with failed handshakes are reported as unreachable, not active.
Tunnel process ownership is unverified; xcross owns it. Status reports configuration
health separately from an active debug connection and does not boot/prewarm.

Restarting viewer transitions emit versioned JSONL `session.restarting` and
`debug.invalidated` events on stderr with reason, UDID, and `reattach_required`.
Editors can consume these notifications; automatic debugger reconnect and
breakpoint reapplication are not implemented in this CLI slice. Stop debugging
through xcross's adapter; the shim only terminates its own adapter child on
cancellation and never stops the VM or releases a persistent simulator itself.

Tests exercise generated JSONC merges/idempotence, conflict refusal, dry-run,
mocked local/hybrid readiness and failures, forwarded-service discovery and live
WebSocket reachability, plus the generated Dart shim against a fragmented fake
DAP child (when Dart/Python are installed). These checks do not certify real F5
breakpoints, exceptions, source mapping, widget hot reload, Inspector/toolbar
support, network recovery, or xcross app/tunnel cleanup. Validate those on the
installed xcross and each supported mode before claiming Phase 4 certification.
A VS Code session selector/status extension remains separate work. Native LLDB
configuration and transport are described in the Wave 1–3 reference below.

## Laptop onboarding and appliances

```bash
blackburn init                 # inspect host; confirm optimized local profiles
blackburn init --auto          # apply detected defaults without prompting
blackburn appliance export --output=/fast-storage/golden.appliance.zst
blackburn appliance export --compress=none --output=/fast-storage/golden.appliance
blackburn appliance import /downloads/golden.appliance.zst
blackburn appliance import /downloads/golden.appliance.zst --force
```

Onboarding validates x86_64 Linux/KVM, /dev/udmabuf, supported Vulkan, and
host memory. It computes guest memory/vCPU defaults and CPU affinity, prepares
the workspace, and installs the bundled xcross launcher. It requires a stopped
local VM. Local profiles are retuned; remote endpoints and the selected default
mode are retained. cpu_set is a Linux CPU list; shader_cache_max_size accepts
2G or empty. Local launch rechecks saved CPU availability and warns on battery.


Export gracefully shuts down a managed local VM and retires its container;
unmanaged/paused/suspended VMs are refused. The default output is
`./blackburn.appliance.zst`, and existing output files are never overwritten.
Both `zstd` (default) and `none` omit zero disk blocks. Only standalone relative
disk/firmware references and portable QEMU options are supported.

Import verifies all logical-file SHA-256 hashes before installing the VM, retunes
resources for the recipient, and registers through reims-ctl's VM directory. It
never starts the guest. `--force` permits replacing an existing stopped VM,
retaining `<VM>.pre-import`; an existing backup blocks further replacement.
Fresh hosts still need the provider runtime/container and guest SSH access.
Hardware reports live under the Blackburn state directory as `hardware.json`
after `init`. See [laptop optimization and packaging](BLACKBURN_LAPTOP_OPTIMIZATION_AND_PACKAGING.md)
for the host matrix, archive format, benchmark protocol and setup prerequisites.

## Toolchain, multi-framework pipelines, and App Store Connect

### Host & guest toolchain (`blackburn toolchain`)

```bash
blackburn toolchain status [--mode=PRESET] [--json]
blackburn toolchain sync [--tools] [--apple-tools] [--pool] [--xcode=XIP] [--runtime=DMG] [--download-runtime] [--dry-run] [--json]
blackburn toolchain select /Applications/Xcode-26.6.app [--mode=PRESET] [--json]
blackburn toolchain repair [--mode=PRESET] [--dry-run] [--json]
```

- `status` probes host tools (`bundled_xcross`, `dart`, `flutter`, `node`, `npm`, `yarn`, `pnpm`, `bun`, `rsync`, `ssh`) and guest macOS tools (`uname -m`, `xcode-select -p`, `xcodebuild -version`, Mach-O slices of `xcodebuild`, SDKs, Simulator runtimes, `swiftc`, `node`, portable `ruby`, `pod`, `xcodeproj`, `xcodegen`, `fastlane`, `altool`).
- `select` verifies `xcodebuild` contains an `x86_64` slice when targeting an `x86_64` guest and returns exit `3` (`INCOMPATIBLE_ARCH`) before switching if pointed at an `arm64`-only Xcode (such as Xcode 27+).
- `sync` stages local `.xip` and `.dmg` installers into `~/.blackburn/downloads/` on the guest (avoiding macOS SSH TCC restrictions on `~/Downloads`) and invokes `~/.blackburn/blackburn-guest` (`tools`, `apple-tools`, `xcode`, `runtime`, `pool create`).

### React Native & Expo (`blackburn rn`)

```bash
blackburn rn info [--dir=DIR] [--json]
blackburn rn prebuild [--dir=DIR] [--mode=PRESET] [--clean] [--pods] [--rn-from-source] [--dry-run] [--json]
blackburn rn metro <start|stop|status> [--dir=DIR] [--mode=PRESET] [--port=8101] [--expo-go] [--reset-cache] [--json]
blackburn rn build [--dir=DIR] [--mode=PRESET] [--configuration=Debug|Release] [--target=simulator|device] [--scheme=SCHEME] [--xcconfig=FILE] [--port=8101] [--rn-from-source] [--udid=UDID] [--dry-run] [--json]
blackburn rn run [--dir=DIR] [--mode=PRESET] [--variant=debug|release|expo-go] [--port=8101] [--no-metro] [--rn-from-source] [--dry-run] [--json]
```

- Detects `expo-managed`, `expo-bare`, and `bare-rn`, package managers (`bun`, `pnpm`, `yarn`, `npm`), New Architecture, and Hermes settings.
- `metro` persists state under `<StateDir>/rn/<projectKey>/metro.json` and spawns both the local Metro server (`npx expo start` or `npx react-native start --host 127.0.0.1`) and an SSH reverse tunnel (`-R 127.0.0.1:<port>:127.0.0.1:<port>`). Debug builds configure `RCT_jsLocation` inside the simulator to `127.0.0.1:<port>`.
- `--rn-from-source` sets `RCT_USE_PREBUILT_RNCORE=0 RCT_USE_RN_DEP=0` for modules incompatible with prebuilt React Native Core.

### Xcode-free native iOS (`blackburn project`, `build`, `test`, `logs`, `ide`)

```bash
blackburn project init <NAME> [--dir=DIR] [--template=swiftui|uikit] [--bundle-id=ID] [--team=TEAM] [--deployment-target=17.0] [--json]
blackburn project info [--dir=DIR] [--effective] [--configuration=Debug|Release] [--sdk=iphonesimulator|iphoneos] [--scheme=SCHEME] [--mode=PRESET] [--json]
blackburn project generate [--dir=DIR] [--sync-back] [--mode=PRESET] [--json]
blackburn project set [--dir=DIR] [--bundle-id=...] [--display-name=...] [--version=...] [--build-number=...] [--team=...] [--deployment-target=...] [--signing-style=Automatic|Manual] [--json]
blackburn project capability <catalog|list|add|remove> [CAPABILITY] [--dir=DIR] [--value=...] [--json]
blackburn project spm <list|add|remove> [NAME] [--url=...] [--version=...] [--product=...] [--dir=DIR] [--json]
blackburn project icon <PNG_1024_PATH> [--dir=DIR] [--keep-alpha] [--json]

blackburn build [--dir=DIR] [--framework=auto|flutter|react-native|native] [--mode=PRESET] [--target=simulator|device] [--configuration=Debug|Release] [--scheme=SCHEME] [--udid=UDID] [--dry-run] [--json]
blackburn test [--dir=DIR] [--mode=PRESET] [--scheme=SCHEME] [--udid=UDID] [--dry-run] [--json]
blackburn logs [--dir=DIR] [--mode=PRESET] [--bundle-id=ID] [--udid=UDID] [--lines=N]
blackburn ide <config|f5|status> [--framework=auto|flutter|react-native|native] [--dir=DIR] [--mode=PRESET] [--dry-run] [--json]
```

- Pure-Go XML1 plist/entitlements and `.xcconfig` editors manage `Resources/Info.plist`, `Resources/App.entitlements`, `Config/*.xcconfig`, `project.yml` SPM packages, and 9 built-in Apple capabilities (`push-notifications`, `sign-in-with-apple`, `app-groups`, `associated-domains`, `keychain-sharing`, `background-modes`, `icloud`, `healthkit`, `in-app-purchase`) without touching macOS.
- `project icon` validates `1024x1024` PNGs and flattens alpha transparency onto an opaque white background unless `--keep-alpha` is set.
- `ide` auto-detects Flutter, React Native, or native projects (preserving Flutter's Dart DAP shim behavior unchanged and generating `node-terminal` VS Code configurations/tasks for RN and native).

### Signing and App Store Connect deployment (`blackburn signing`, `deploy`)

```bash
blackburn signing status [--keychain=blackburn-build.keychain-db] [--mode=PRESET] [--json]
blackburn signing init-keychain [--keychain=blackburn-build.keychain-db] [--mode=PRESET] [--dry-run] [--json]
blackburn signing import-p12 <P12_PATH> [--keychain=blackburn-build.keychain-db] [--mode=PRESET] [--dry-run] [--json]
blackburn signing sync [--method=auto|match|sigh] [--bundle-id=ID] [--keychain=...] [--readonly] [--mode=PRESET] [--dry-run] [--json]

blackburn deploy auth <set|status|verify> [--key-id=...] [--issuer-id=...] [--key-path=...] [--team-id=...] [--json]
blackburn deploy archive [--dir=DIR] [--framework=auto|flutter|react-native|native] [--scheme=SCHEME] [--configuration=Release] [--method=app-store-connect|release-testing|debugging] [--output=DIR] [--mode=PRESET] [--dry-run] [--json]
blackburn deploy validate <IPA_PATH> [--offline] [--dry-run] [--mode=PRESET] [--json]
blackburn deploy upload <IPA_PATH> [--app-id=...] [--build-number=...] [--track=testflight|appstore] [--wait] [--release-notes=TEXT] [--dry-run] [--mode=PRESET] [--json]
blackburn deploy release [--dir=DIR] [--framework=auto|flutter|react-native|native] [--track=testflight|appstore] [--bump-build] [--wait] [--release-notes=TEXT] [--output=DIR] [--mode=PRESET] [--dry-run] [--json]

```

- `signing init-keychain` and `import-p12` read `BLACKBURN_KEYCHAIN_PASSWORD` and `BLACKBURN_P12_PASSWORD` from the environment and pass them to the guest through ephemeral `0600` files cleaned up on `EXIT`.
- `deploy auth` stores `~/.config/blackburn/asc.toml` (`0600`, overridable via `ASC_KEY_ID`, `ASC_ISSUER_ID`, `ASC_KEY_PATH`, `APPLE_TEAM_ID`) and signs pure-Go ES256 (`R||S`) JWTs for App Store Connect API v1 verification and build polling.
- `deploy validate` inspects `.ipa` archives locally on Linux (`arm64` + `PLATFORM_IOS` Mach-O check, `embedded.mobileprovision`, `Info.plist`, icon alpha check) before running remote `xcrun altool --validate-app`, returning exit `3` (`INCOMPATIBLE_PLATFORM`) on Simulator or `x86_64` bundles.


## Wave 1–3: simulator scenarios, native tools, resources, and releases

These commands use `internal/simenv`, `internal/nativedx`,
`internal/diagnostics`, `internal/projectext`, `internal/asc/release.go`, and
`internal/ecosystem`. Syntax below lists command-specific flags. Do not infer
that `--mode`, `--dry-run`, or framework values work across command families.

### Simulator power tools

All commands below accept `--dir=DIR` (default `.`) and `--json`.
All except `screenshots` accept `--udid=UDID`; omission resolves the selected
endpoint's simulator. All except `container`, `defaults`, and `pbpaste` accept
`--dry-run`. These require a macOS endpoint; direct-ios is unsupported.
Relative file paths resolve under `--dir`.

| Command (`blackburn sim …`) | Specific flags |
| --- | --- |
| `open` | `--url=URL` |
| `push` | `--bundle-id=ID`, exactly one of `--payload=JSON` or `--file=PATH` |
| `privacy` | `--bundle-id=ID --action=grant/revoke/reset --service=SERVICE` |
| `location` | `--op=set/clear/gpx`, `--lat=N --lon=N`, or `--gpx=PATH` |
| `ui` | `--appearance=light/dark` and/or `--content-size=SIZE` |
| `statusbar` | `--time`, `--data-network`, `--wifi-mode`, `--wifi-bars`, `--cellular-mode`, `--cellular-bars`, `--battery-state`, `--battery-level`, `--clear` |
| `addmedia` | `--path=FILE` or one positional file |
| `cert` | `--path=FILE` or one positional file (adds a simulator root certificate) |
| `container` | `--bundle-id=ID --kind=app/data/groups` (default data) |
| `defaults` | `--bundle-id=ID` (reads defaults) |
| `pbcopy` | `--text=TEXT` or one positional string |
| `pbpaste` | No extra flags |
| `screenshots` | `--bundle-id=ID --devices=LIST`, exactly one of `--screens=JSON_OR_NAMES` or `--spec=FILE`, `--out=DIR` (default screenshots), `--clean-statusbar=true`, `--no-clean-statusbar` |

Slash-separated values in tables denote alternatives, not literal arguments.
`location` also accepts a positional operation, for example
`blackburn sim location set --lat=37.33 --lon=-122.03`.
Privacy services are `all`, `calendar`, `contacts-limited`, `contacts`, `location`,
`location-always`, `photos-add`, `photos`, `media-library`, `microphone`, `motion`,
`reminders`, `siri`, `camera`, and `notifications`; runtime support still applies.

```bash
blackburn sim push --bundle-id=com.example.app --payload='{"Simulator Target Bundle":"com.example.app","aps":{"alert":{"title":"Test","body":"Hello"},"badge":1,"sound":"default","mutable-content":1}}'
blackburn sim open --url=https://example.com/item/42
blackburn sim container --bundle-id=com.example.app --kind=groups --json
blackburn sim screenshots --devices=6.9,13-ipad --bundle-id=com.example.app \
  --screens='[{"name":"home","deep_link":"myapp://home","appearance":"dark","content_size":"large"}]' --out=./screenshots
```

Push JSON must contain an `aps` object. Injection tests simulator behavior rather
than production APNs transport. URL schemes need Info.plist registration;
Universal Links need associated domains and website association configuration.
Container lookup does not create an App Group. Screenshot specs use `name`,
`deep_link`, `appearance`, and `content_size`; comma-separated names are also
accepted. Device selection accepts concrete devices or classes `6.9`, `6.5`,
and `13-ipad`. The suite writes screenshot paths and a manifest.

### Native language server, debugger, preview, and diagnostics

All commands in this table accept `--dir=DIR`, `--dry-run`, and `--json`.
They use the configured endpoint and do not expose `--mode`.

| Command | Specific flags |
| --- | --- |
| `blackburn lsp` | `--scheme=SCHEME --write-bsp` |
| `blackburn debug` | `--bundle-id=ID --udid=UDID --pid=N --launch --proxy` |
| `blackburn preview` | `--scheme=SCHEME --udid=UDID --once --initial --hot-reload=true --shot-out=PATH --poll=300ms --debounce=400ms` |
| `blackburn crash list` | `--app=FILTER --ips=PATH --dsym=GUEST_PATH` (list uses app filter) |
| `blackburn crash symbolicate` | `--ips=PATH` required, `--dsym=GUEST_PATH`, `--app=FILTER` accepted |
| `blackburn profile` | `--udid=UDID --bundle-id=ID --template=time-profiler/allocations/leaks/hitches --duration=10 --out=PATH` |

`lsp --write-bsp` writes `buildServer.json` and exits; otherwise it proxies
SourceKit-LSP over SSH stdio with workspace path rewriting. The generated file
advertises `blackburn-xcode-bsp`, BSP 2.0, and argv `blackburn lsp --dir DIR`;
this transport is not evidence of complete editor/BSP interoperability.
Native project detection is required by lsp/debug/preview.

`debug --launch --bundle-id=ID` starts the simulator app waiting for a debugger
and reports its PID. `--launch` excludes `--pid`. Without launch, provide a
positive `--pid` or `--proxy`. `--proxy` transports LLDB DAP stdio; the editor's
DAP attach request supplies the PID. A standalone `--pid` reports the plan/PID
rather than starting an interactive debugger by itself.

`ide config --framework=native --dir=DIR` adds a `lldb-dap` attach launch named
**Blackburn: Native iOS Debug (LLDB)**, a PID prompt, a debugger-ready task,
workspace source mapping, and `buildServer.json`, alongside native build/test
terminal tasks. The adapter is `blackburn debug --proxy --dir=…`. Existing
changed configuration gets `.blackburn-backup` preservation. Real breakpoints,
source mapping, and editor extension compatibility still need live validation.

`preview` watches Swift/ObjC/asset/project sources (including `.swiftpm` Swift Playgrounds Apps). `--once` builds once, `--initial` starts an immediate build, and `--shot-out=PATH` saves a PNG simulator screenshot after each successful build or hot reload. Tier 1 caching reuses SSH ControlMaster connections, skips `xcodegen` when its input fingerprint is unchanged, caches `AppPath`/`BundleID` and simulator boot status, and excludes guest `.xcodeproj` bundles from `rsync --delete` when generating projects.

Tier 2A single-file Swift hot reload is enabled by `--hot-reload` (default `true`; use `--hot-reload=false` for rebuilds). The initial build captures `swift-frontend` invocations with `EMIT_FRONTEND_COMMAND_LINES=YES`, links with `-Xlinker -interposable`, enables `SWIFT_ENABLE_OPAQUE_TYPE_ERASURE=YES`, and injects `libBlackburnHotReload.dylib`. Compatible body-only Swift edits recompile only the changed file into an `eval_N.dylib`, rebind symbols and Objective-C methods in-process, and trigger SwiftUI/UIKit redraw without restarting the app. Structural edits (imports, type declarations, stored properties, signatures) and non-Swift assets automatically fall back to incremental rebuild; hot reload compiler errors surface directly. Live macOS/Simulator injection timing depends on the guest session, and runtime or compile-index unavailability also falls back to rebuild. This is not Xcode's SwiftUI `#Preview` canvas.

Tier 3 live preview uses `blackburn sim stream [--udid=UDID] [--fps=24] [--max-width=420] [--quality=75] [--dry-run] [--json]` on a macOS endpoint. FPS accepts 1–30, width 160–1200, and JPEG quality 30–95. `--dry-run --json` reports the plan; an active stream emits binary frames even with `--json`. The guest reads live `IOSurface` frames and sends `FRAME <byteLen> <outW> <outH> <pixW> <pixH>\n` followed by exactly `<byteLen>` raw JPEG bytes over SSH stdout. Stderr carries diagnostics. Stdin accepts `PING\n` to force a frame, `TOUCH down|move|up <nx> <ny>\n` with normalized coordinates in [0, 1], and `BUTTON home\n` for SimulatorKit HID input. HID availability depends on the installed SimulatorKit; video can remain available when HID is unsupported.

VS Code **Start Live UI Preview** runs this stream alongside `preview --initial --poll=80ms --debounce=100ms --json`, without screenshot capture after builds. Drag the preview for touch input or select **Home**. The canvas acknowledges each frame and retains only the newest pending frame, while build timing and hot-reload metadata remain visible. Successful builds ping the stream. **Rebuild** waits for the watcher to exit, rebuilds with `--once --hot-reload=false` while video stays active, then resumes watching. **Stop** and panel disposal stop both subprocesses and leave the VM running. Clients without binary-stream support retain the PNG `--shot-out` fallback. Live guest rendering and HID still require hardware validation.

Crash listing reads guest DiagnosticReports. Symbolication accepts local IPS
files or supported remote forms (`remote:…`, `~/Library/…`) and a guest dSYM.
Profile recording uses guest `xctrace` on an already running app, permits 1–300
seconds, exports trace table-of-contents data, and copies the trace locally only
when `--out` is supplied. Relative IPS/output paths resolve under `--dir`.

### Targets, assets, localization, StoreKit, and compliance

All commands below accept `--dir=DIR` and `--json`, with no dry-run flag.

| Command (`blackburn project …`) | Specific flags |
| --- | --- |
| `target add` | `--kind=widget/notification-service/share/ui-test/framework --name=NAME [--bundle-id=ID] [--app-group=group.ID]` |
| `asset color` | `--name=NAME --light=HEX [--dark=HEX]` |
| `asset image` | `--name=NAME [--1x=FILE] [--2x=FILE] [--3x=FILE] [--preserve-vector]` |
| `asset list` | No extra flags |
| `l10n init` | `--source-lang=en` |
| `l10n set` | `--key=KEY --locale=LOCALE --value=TEXT [--comment=TEXT]` |
| `l10n list` | No extra flags |
| `l10n audit` | `--locales=COMMA_SEPARATED_LOCALES` |
| `storekit init` | `--name=NAME --products=JSON_ARRAY_OR_FILE` |
| `compliance audit` | No extra flags |
| `compliance generate-privacy` | No extra flags |

Target generation requires block-style XcodeGen `project.yml`, chooses the first
application target, and rejects existing target names/directories. It creates
`Targets/<Name>/` sources, plist and entitlements. Non-UI-test targets are embedded;
UI tests join the app scheme. Default bundle IDs append the target name to the
app ID (underscores become hyphens). Explicit IDs are syntax-checked but extension
prefix pairing is not enforced. `--app-group` updates both app and new target
entitlements. Writes are atomic individually; failed creation removes the new
directory, and a failed project.yml commit attempts to restore app entitlements.
Inspect errors and diffs before retrying. Regenerate with `project generate`.
Capability edits target the main app; no `--target` capability flag exists.
Apple identifier registration and provisioning remain separate signing work.

StoreKit products have `ProductID`, `DisplayName`, `Description`, `Type`, and
`Price` string fields. Supported types are `consumable`, `non-consumable`, and
`auto-renewable`; IDs must be unique and prices nonnegative decimal strings.
Output is `Resources/<Name>.storekit` (default `BlackburnProducts`); subscriptions
get individual groups/monthly periods. This does not create ASC products or
activate an automated StoreKit test session. Product-file paths use shell cwd.

Compliance is a source-pattern audit with five Required Reason API categories:
`NSPrivacyAccessedAPICategoryUserDefaults` (CA92.1), `FileTimestamp` (C617.1),
`DiskSpace` (E174.1), `SystemBootTime` (35F9.1), and `ActiveKeyboards` (54BD.1),
where the last four use the same `NSPrivacyAccessedAPICategory` prefix.
Review suggested reasons against actual use; the scanner expects these codes
and can flag another applicable reason. It aggregates found manifests, so it
does not prove per-target declarations. It scans selected source extensions and
skips dependency/build directories, including Pods and node_modules.

The audit checks camera, location-when-in-use, photos, contacts, and HealthKit
read usage descriptions; warns when `ITSAppUsesNonExemptEncryption` is absent;
checks actual transparent pixels in 1024×1024 `.appiconset` PNGs; and warns on
OAuth/authentication references without the Sign in with Apple entitlement.
These are bounded heuristics rather than App Review approval or full SDK analysis.
Inspect `OK`, `Findings`, `RequiredAPIs`, and `MissingUsageKeys`: findings currently
do not produce a failing CLI exit status. CI must explicitly evaluate the report.

`generate-privacy` **replaces** `Resources/PrivacyInfo.xcprivacy` at the detected
project root (possibly under `ios/`), using scan-derived reasons, tracking false,
and empty tracking-domain/collected-data arrays. Preserve existing declarations,
review collection/tracking and SDK behavior, and verify app resource inclusion.
It does not merge a prior manifest or choose reasons from actual business intent.

### ASC release metadata, screenshots, groups, and review submission

These commands accept `--json`, call ASC HTTPS directly from Linux, and have
**no `--dry-run` or `--mode`**. Configure `deploy auth` first.

```bash
blackburn deploy metadata --app-id=APP_ID --version=1.2 [--release-type=MANUAL|AFTER_APPROVAL|SCHEDULED] [--build-id=BUILD_ID] [--locale=en-US] [--whats-new=TEXT] [--description=TEXT] [--keywords=TEXT] [--promo=TEXT] [--support-url=URL] [--marketing-url=URL] [--json]
blackburn deploy screenshots --localization-id=LOC_ID --display-type=DISPLAY_TYPE (--files=a.png,b.png | --dir=PNG_DIR) [--json]
blackburn deploy groups --list --app-id=APP_ID [--json]
blackburn deploy groups --add --group-id=GROUP_ID --build-id=BUILD_ID [--json]
blackburn deploy submit --app-id=APP_ID --version-id=VERSION_ID [--json]
```

`metadata` creates a new version on each invocation, optionally attaches a build,
and creates/updates that version's localization. Text fields require `--locale`;
empty text fields are omitted rather than clearing remote values. Release type
defaults to `AFTER_APPROVAL`; there is no schedule-date flag for `SCHEDULED`.
Screenshots require exactly one input source, validate PNG signatures, reserve
assets, upload chunks, and commit checksums. Supply the actual ASC display type
and correct screenshot dimensions; inspect returned asset delivery state.
Groups requires exactly one of `--list`/`--add`. Submit creates a review submission,
adds the version, then marks it submitted. Partial API success is not rolled back;
retain IDs and inspect ASC state before retrying version creation or submission.
Archive/upload/release does not itself submit an App Store version for review.
Execute submit only for the concrete version/build the user authorized to submit.

### KMP/Compose, physical devices, and CI

```bash
blackburn kmp <info|build|run> [--dir=DIR] [--scheme=SCHEME] [--config=Debug|Release] [--framework=auto|kmp] [--udid=UDID] [--dry-run] [--json]
blackburn device <list|install|run> [--dir=DIR] [--device=DEVICE_ID] [--artifact=PATH] [--bundle-id=ID] [--dry-run] [--json]
blackburn ci init [--dir=DIR] [--provider=github-actions|gitlab-ci] [--framework=auto|native|flutter|react-native] [--branch=main] [--track=testflight] [--force] [--json]
```

KMP detection reads root/shared/composeApp Gradle files and settings.gradle.kts
for the multiplatform plugin and explicit `iosX64`, `iosArm64`, or
`iosSimulatorArm64` declarations. Alias-only plugins/custom modules may not be
detected. Builds rsync to guest `~/.blackburn/workspaces/kmp-<hash>` and invoke
`./gradlew` there; provide an executable wrapper and a working guest JDK/toolchain.
Simulator architecture comes from endpoint settings or guest probing for `auto`:
Intel requires `iosX64`, arm64 requires `iosSimulatorArm64`. The task is the module
prefix plus `linkDebugFrameworkIosX64` (or Release/IosSimulatorArm64 equivalents).
An `iosApp` workspace/project additionally triggers xcodebuild. `run` requires
that host app and a simulator UDID, then installs/launches the discovered single
app. Framework-only builds need no host app. Artifacts stay on the guest.
KMP exposes no `--target`, `--arch`, or `--mode`; its CLI currently targets Simulator
only. Unified build/IDE/deploy do not accept `--framework=kmp`.

Device commands use guest `xcrun devicectl` for an available USB/paired Wi-Fi
physical iPhone/iPad. The device must be visible and trusted at the macOS endpoint;
USB connection to Linux alone is insufficient. Install requires `--device` and
an existing signed device `.ipa` or `.app`; it stages the artifact and cleans up
remote temporary files. Run requires `--device` and `--bundle-id`. No re-signing
occurs. KMP physical deployment needs a separately built signed device artifact;
the usual simulator workflow still requires no physical iPhone.

CI outputs `.github/workflows/blackburn-ios.yml` or `.gitlab-ci.yml`; existing
files are refused without `--force`. There is no dry-run. Framework auto detection
recognizes Flutter/RN and otherwise defaults to native. **KMP CI generation is
currently unsupported** (`--framework=kmp` is rejected); manually configure KMP
builds and device archive/signing steps. Generated jobs require a provisioned
self-hosted Blackburn runner (GitLab tag `blackburn`), macOS SSH access, signing,
and dependencies. Secrets are `ASC_KEY_ID`, `ASC_ISSUER_ID`, `ASC_KEY_B64`,
`BLACKBURN_KEYCHAIN_PASSWORD`, and `BLACKBURN_P12_PASSWORD`. The base64 key is
decoded into a temporary file with cleanup. Jobs run toolchain checks, compliance,
framework build/tests and deploy release; report findings need an explicit gate.
Generation does not provision runners, signing identities, or review submissions.

### Blackburn VS Code Extension: Xcode Workspace

[Blackburn iOS (Xcode Workspace)](../extensions/blackburn-vscode/) (`blackburn-ios`) provides project and release controls inside VS Code. Open the project folder, select the Blackburn iOS activity bar icon, and run **Open Xcode Workspace** (`blackburn.openWorkspace`). Workspace Trust and an installed/configured Blackburn CLI are required.

The four sidebar views are **Project & Targets**, **Simulator & Wayland**, **Apple Signing & Release**, and **Toolchain & Diagnostics**.

The nine Xcode Workspace sections are **General & Build Settings**, **Signing & Capabilities**, **Targets & Resources**, **Swift Packages**, **Compliance & Privacy**, **Simulator & Wayland**, **Diagnostics**, **Organizer & App Store Connect**, and **Toolchain & Ecosystem**.

| Command ID | Command title (Blackburn iOS) |
| --- | --- |
| `blackburn.openWorkspace` | Open Xcode Workspace |
| `blackburn.launchWaylandSimulator` | Launch Native Wayland Simulator |
| `blackburn.openSimulator` | Open Simulator.app |
| `blackburn.startHeadless` | Start Headless macOS VM |
| `blackburn.stopVm` | Stop macOS VM |
| `blackburn.buildAndRun` | Build & Run on Simulator |
| `blackburn.runTests` | Run XCTest / XCUITest |
| `blackburn.generateIdeConfig` | Generate VS Code Launch/Tasks & buildServer.json |
| `blackburn.openSection` | Open Xcode Workspace Section |
| `blackburn.refresh` | Refresh All Views |

**Launch Native Wayland Simulator** runs `blackburn up --mode=local --wait=simulator`, selects `blackburn view set native`, and opens Simulator.app with `blackburn sim up`. **Open Simulator.app** uses the same workflow. A usable Wayland session and native presentation support are required; a CLI restart requirement must be resolved explicitly. **Start Headless macOS VM** uses `blackburn up --mode=headless --wait=simulator`; **Stop macOS VM** runs `blackburn down`. Closing the workspace panel leaves the VM running.

**Build & Run on Simulator** prepares the selected mode and invokes `blackburn build --target=simulator`. **Run XCTest / XCUITest** invokes `blackburn test`. IDE generation runs `ide config`, plus `lsp --write-bsp` for native projects. Configure `blackburn.binaryPath` (default `blackburn`) and `blackburn.defaultMode` (`local` or `headless`, default `local`).

The extension calls the CLI directly; use `blackburn project info --dir=DIR --json`, `blackburn project compliance audit --dir=DIR --json`, `blackburn signing status --json`, `blackburn crash list --dir=DIR --json`, and `blackburn toolchain status --json` for structured inspection. Inspect compliance findings and review generated manifests. Signing passwords use masked inputs and child-process environment variables. App Review submission requires an explicit checkbox and native VS Code confirmation identifying the version. Build output appears in the console drawer and Blackburn iOS Output channel. The extension webview contains forms and results; simulator presentation uses native Wayland.

### 11-skill routing map

All 11 specialized Blackburn skills are installed under .agents/skills/; blackburn-ios-development contains the master routing table and VM/simulator runbook:

| Skill | When to use | Primary command families (`blackburn …`) |
| --- | --- | --- |
| [blackburn-ios-development](../.agents/skills/blackburn-ios-development/SKILL.md) | VM lifecycle, GPU, simulator and Flutter | up; sim; view; ide |
| [blackburn-react-native-ios](../.agents/skills/blackburn-react-native-ios/SKILL.md) | Expo/bare RN and Metro tunnels | `rn info/prebuild/metro/build/run` |
| [blackburn-native-ios-xcodefree](../.agents/skills/blackburn-native-ios-xcodefree/SKILL.md) | Native scaffolding and settings | `project; build; test; logs` |
| [blackburn-toolchain-manager](../.agents/skills/blackburn-toolchain-manager/SKILL.md) | Host/guest Xcode, SDKs and runtimes | `toolchain status/sync/select/repair` |
| [blackburn-appstore-deploy](../.agents/skills/blackburn-appstore-deploy/SKILL.md) | Signing, IPA export and upload | `signing; deploy auth/archive/validate/upload/release` |
| [blackburn-ios-ui-testing-and-qa](../.agents/skills/blackburn-ios-ui-testing-and-qa/SKILL.md) | UI scenarios, screenshots and XCTest | `sim ui/privacy/location/screenshots; test` |
| [blackburn-ios-debugging-and-profiling](../.agents/skills/blackburn-ios-debugging-and-profiling/SKILL.md) | Native debugging, crashes and traces | `debug; crash; profile` |
| [blackburn-swiftui-and-uikit-architecture](../.agents/skills/blackburn-swiftui-and-uikit-architecture/SKILL.md) | SwiftUI/UIKit structure and edit/build loop | `project; lsp; preview; build; test` |
| [blackburn-appstore-review-and-compliance](../.agents/skills/blackburn-appstore-review-and-compliance/SKILL.md) | Privacy checks and release preparation | `project compliance/storekit; deploy metadata/screenshots/groups/submit` |
| [blackburn-ios-extensions-and-capabilities](../.agents/skills/blackburn-ios-extensions-and-capabilities/SKILL.md) | Extensions, App Groups, push and links | `project target/capability; sim push/open/container` |
| [blackburn-kmp-compose-ios](../.agents/skills/blackburn-kmp-compose-ios/SKILL.md) | KMP/Compose, optional devices and CI limits | `kmp; device; ci init` |