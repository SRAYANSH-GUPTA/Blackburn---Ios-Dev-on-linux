# Blackburn ⚡

> **Full iOS app compilation, linking, GPU-accelerated simulation, and hot-reload debugging on non-Mac Intel & AMD Linux laptops — with no physical iPhone required.**

---

## Live Demo — VS Code Live UI Preview & SwiftUI Hot Reload

[![Blackburn Live UI Preview & SwiftUI Hot Reload on Linux](docs/assets/blackburn-live-preview-demo.gif)](docs/assets/blackburn-live-preview-demo.mp4)

> **Live UI Preview is now stable.** Edit native SwiftUI (`ContentView.swift`) inside VS Code on Linux with an embedded interactive iPhone 17 Pro simulator bezel, live `IOSurface` frame streaming, and in-process hot reload on save — no Mac or physical iPhone required. ([Download / watch full 1080p60 MP4](docs/assets/blackburn-live-preview-demo.mp4))

---

## 1. Overview & Mission

iOS development traditionally mandates physical Apple hardware: macOS workstations for Xcode and physical iPhones for testing. **Blackburn** solves this constraint on **Intel and AMD `x86_64` Linux laptops** (Intel Core Ultra / Meteor Lake / Arrow Lake / Iris Xe, and AMD Ryzen 6000/7000/8000/AI 300 with Radeon 680M/780M/890M):

- **No physical iPhone needed**: Runs authentic Apple iOS Simulator runtimes (`x86_64-apple-ios-simulator`) locally with Intel Arc (`anv`) or AMD Radeon (`radv` + `/dev/udmabuf`) hardware graphics acceleration (60–96 FPS).
- **Multi-Framework, Zero Xcode GUI**: Build, simulate, test, and debug **Flutter**, **React Native / Expo** (Managed & Bare via Metro SSH reverse-tunnels), and **Native SwiftUI / UIKit** apps directly from Linux VS Code, the unified `blackburn` CLI, or the **Blackburn VS Code Extension** ([`blackburn-ios`](extensions/blackburn-vscode/), Xcode Workspace). Its controls cover project settings, signing, resources, compliance, diagnostics, and App Store Connect delivery.
- **Stable Live UI Preview & SwiftUI Hot Reload**: Embedded interactive Apple-bezel iOS Simulator inside VS Code (`Blackburn: Live UI Preview`) powered by live `IOSurface` streaming (`blackburn sim stream`) and single-file Swift hot reload (`blackburn preview --hot-reload=true`), updating SwiftUI/UIKit views in-process on save without restarting the app.
- **Native editor and QA tools**: SourceKit-LSP and LLDB DAP bridges, crash symbolication, Instruments traces, simulator permissions/location/appearance controls, and screenshot suites. Generate extension targets, assets, string catalogs, StoreKit configurations, and source-based privacy audits.
- **Kotlin / Compose Multiplatform**: `blackburn kmp info|build|run` uses Gradle and the iOS host app on the macOS endpoint. Optional `blackburn device` deploys to a paired USB/Wi-Fi iPhone/iPad visible there. CI generation supports native, Flutter, and React Native; KMP CI requires manual configuration.
- **Headless Signing & App Store Connect Shipping**: Manage Apple keychains, `.p12` identities, provisioning (`match`/`sigh`/automatic), `.ipa` pre-flight Mach-O validation, and TestFlight / App Store Connect uploads (`blackburn deploy`) without opening Xcode Organizer or Keychain Access.
- **Wayland-first & VS Code Live UI Preview presentation**: Use the stable embedded **Live UI Preview** inside VS Code or the **Native Wayland Simulator** (`blackburn up --mode=local --wait=simulator`) for interactive work, `headless` for CLI automation without a display, or `hybrid` for remote Mac compilation.
- **One-Command Portability**: Export your configured, tuned macOS + Xcode appliance and restore it on any new Intel or AMD laptop in under 5 minutes with `blackburn appliance export|import`.

```
┌────────────────────────────────────────────────────────────────────────┐
│                      BLACKBURN ARCHITECTURE                            │
├────────────────────────────────────────────────────────────────────────┤
│  LINUX HOST (Intel/AMD x86_64, Kernel 6.x+, Mesa ANV / RADV Vulkan)    │
│                                                                        │
│  ┌───────────────────────┐         ┌──────────────────────────────┐    │
│  │   Developer IDE       │         │    Blackburn Control Plane   │    │
│  │   VS Code + Dart DAP  │ ◄────── │    Unified Go CLI + Config   │    │
│  │   F5 / Hot-Reload     │         │    P-Core Affinity & Tuning  │    │
│  └───────────┬───────────┘         └──────────────┬───────────────┘    │
│              │                                    │                    │
│              ▼                                    ▼                    │
│  ┌───────────────────────┐         ┌──────────────────────────────┐    │
│  │  xcross Compiler      │         │   macbox QEMU KVM Container  │    │
│  │  Darwin SDK kit       │ ──────► │   reims-vgpu + metal2vulkan  │    │
│  │  Mach-O / Swift/Clang │         │   macOS Tahoe Guest OS       │    │
│  └───────────────────────┘         └──────────────┬───────────────┘    │
│                                                   │                    │
│                                                   ▼                    │
│                                    ┌──────────────────────────────┐    │
│                                    │   Apple CoreSimulator Pool   │    │
│                                    │   iOS 26.5 Universal Runtime │    │
│                                    │   Runner.app (Flutter/Swift) │    │
│                                    └──────────────────────────────┘    │
└────────────────────────────────────────────────────────────────────────┘
```

---

## 2. Hardware Requirements

| Component | Minimum | Recommended |
| :--- | :--- | :--- |
| **CPU** | Intel 11th Gen+ (`GenuineIntel`) or AMD Ryzen 5000+ (`AuthenticAMD`) with AVX2 | Intel Core Ultra (Meteor/Arrow Lake) or AMD Ryzen 7 7840HS / 8840HS / AI 9 HX 370 |
| **Virtualization** | Intel VT-x (`kvm_intel`) or AMD-V / SVM (`kvm_amd`, `/dev/kvm` accessible) | VT-x or SVM enabled in BIOS, user in `kvm` group (`options kvm ignore_msrs=1` on AMD) |
| **GPU & Vulkan** | Intel Iris Xe (`0x8086`) or AMD Radeon RDNA2+ (`0x1002`) | Intel Arc (`anv`) or AMD Radeon 680M/780M/890M/RX (`radv` + `/dev/udmabuf`) with Mesa 24.2+ |
| **RAM** | 16 GB Physical RAM | 16 GB to 32 GB RAM (Blackburn auto-sizes guest RAM to 6–10 GB) |
| **Storage** | 100 GB NVMe SSD | 150 GB+ NVMe SSD |
| **Host OS** | Any modern x86_64 Linux (Arch, Ubuntu 22.04+, Fedora) | Wayland desktop session (GNOME, Sway, KDE Wayland) |

---

## 3. Operational Modes & Viewer Matrix

Blackburn isolates execution from presentation so you only spend RAM on what you need:

| Mode | Default guest RAM | Presentation | Best For |
| --- | ---: | --- | --- |
| `studio` (`local`) | 8192 MiB | Native Wayland | Interactive development and UI checks |
| `headless` (`agent`) | 5120 MiB | Offscreen; no viewer | CLI automation and builds |
| `hybrid` (`remote`) | 0 locally | SSH endpoint; remote display unconfigured | Available remote Mac |
| `direct` | 2048 MiB | Provider unavailable | Experimental configuration; fails before launch |

Defaults can be resized by onboarding and user configuration. Frame pacing and memory use depend on hardware and workload.

---

## 4. Quick Start Guide

### 4.1 Install the CLI
Clone this repository and symlink the self-compiling launcher into your `PATH`:

```bash
cd ~/Documents/Golang/Blackburn
mkdir -p ~/.local/bin
ln -sf "$(pwd)/bin/blackburn" ~/.local/bin/blackburn

# Ensure ~/.local/bin is in your PATH (e.g. in ~/.bashrc or ~/.zshrc):
export PATH="$HOME/.local/bin:$PATH"
```

### 4.2 System Diagnostic & Onboarding
Run the hardware doctor to verify KVM, Intel Vulkan Mesa, and Docker:

```bash
# Auto-detect CPU cores, RAM and GPU; install the bundled xcross launcher
blackburn init --auto

# Verify prerequisites and the patched xcross link
blackburn doctor
```

`init` links `~/.local/bin/xcross` to this checkout's `bin/xcross`. An existing
regular binary is preserved as `xcross.upstream-backup`; an existing backup is
never overwritten. Blackburn and generated VS Code tasks always select the
bundled launcher, even if an upstream xcross appears earlier in your shell PATH.
Re-run `blackburn ide config --dir=/path/to/flutter_app` to update existing IDE files.

The launcher needs Dart with `dart build cli` support on PATH and compiles the bundled workspace on first use.
It caches the executable under `${XDG_CACHE_HOME:-~/.cache}/blackburn/xcross/`
and rebuilds when Dart/native sources, package manifests, or the Dart SDK change. Build output goes to
stderr so the DAP protocol stays clean.

On x86_64 Linux (Intel or AMD), no simulator environment exports are needed:

```bash
cd /path/to/flutter_app
xcross flutter build --target-platform simulator
blackburn sim install build/xcross-ios-simulator/x86_64/Runner.app
```

Use the `.app` path printed by the build (the app name may differ). Simulator
execution defaults to SSH alias `macbox` on Linux. Explicit
`XCROSS_SIMULATOR_HOST=my-mac`, `XCROSS_SIMULATOR_ARCH=arm64`, or `--arch arm64`
override the defaults (`--arch` wins over the architecture environment variable).
Device builds keep their existing behavior. After onboarding, use `rehash` in zsh
or `hash -r` in bash if the shell cached an old xcross location.

### 4.3 Start the Simulator
To boot the macOS VM, prewarm the Intel Arc Metal GPU driver, and open the slim iOS Simulator in **one command**:

```bash
# Native Wayland Simulator
blackburn up --mode=local --wait=simulator

# Headless automation (no interactive viewer)
# Stop an incompatible running session before changing modes.
blackburn up --mode=headless --wait=simulator
```

> [!TIP]
> **Keyboard / Mouse Capture**: Click into the native window to capture input. Press <kbd>Ctrl</kbd>+<kbd>Alt</kbd>+<kbd>Super</kbd> to release focus back to Linux. Closing the window safely detaches presentation without powering off the VM.

---

## 5. VS Code / IDE Integration (1-Click F5 & Hot Reload)

### Xcode Workspace

[Blackburn iOS (Xcode Workspace)](extensions/blackburn-vscode/) (`blackburn-ios`) provides project and release controls inside VS Code. Open the project folder, select the Blackburn iOS activity bar icon, and run **Open Xcode Workspace** (`blackburn.openWorkspace`). Workspace Trust and an installed/configured Blackburn CLI are required.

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
| `blackburn.startLivePreview` | Start Live UI Preview |
| `blackburn.stopLivePreview` | Stop Live UI Preview |
| `blackburn.refresh` | Refresh All Views |

**Launch Native Wayland Simulator** runs `blackburn up --mode=local --wait=simulator`, selects `blackburn view set native`, and opens Simulator.app with `blackburn sim up`. **Open Simulator.app** uses the same workflow. A usable Wayland session and native presentation support are required; a CLI restart requirement must be resolved explicitly. **Start Headless macOS VM** uses `blackburn up --mode=headless --wait=simulator`; **Stop macOS VM** runs `blackburn down`. Closing the workspace panel leaves the VM running.

**Build & Run on Simulator** prepares the selected mode and invokes `blackburn build --target=simulator`. **Run XCTest / XCUITest** invokes `blackburn test`. IDE generation runs `ide config`, plus `lsp --write-bsp` for native projects. Configure `blackburn.binaryPath` (default `blackburn`) and `blackburn.defaultMode` (`local` or `headless`, default `local`).

The extension calls the CLI directly; use `blackburn project info --dir=DIR --json`, `blackburn project compliance audit --dir=DIR --json`, `blackburn signing status --json`, `blackburn crash list --dir=DIR --json`, and `blackburn toolchain status --json` for structured inspection. Inspect compliance findings and review generated manifests. Signing passwords use masked inputs and child-process environment variables. App Review submission requires an explicit checkbox and native VS Code confirmation identifying the version. Build output appears in the console drawer and Blackburn iOS Output channel. The Xcode Workspace webview hosts project/release forms and results, while interactive simulator presentation is available both directly inside VS Code via **Live UI Preview** and in a standalone **Native Wayland** window.

### Live UI Preview (Stable)

**Blackburn: Live UI Preview** (`blackburn.startLivePreview`) is **stable** and brings an interactive iPhone simulator bezel directly beside your code in VS Code:

- **One-click launch**: Click **Start Live UI Preview** from any `.swift` editor title bar or the **Blackburn iOS** sidebar (**Project & Targets** / **Simulator & Wayland**).
- **Live `IOSurface` streaming & SwiftUI/UIKit Hot Reload**: Runs `blackburn sim stream` alongside `blackburn preview --initial --hot-reload=true` to recompile body-only Swift edits into a dynamic `.dylib`, rebind symbols in-process, and redraw the running app in seconds without restarting. Structural edits automatically fall back to an incremental rebuild.
- **Interactive device controls**: Touch and drag directly on the iPhone screen, rotate left/right, press **Home** or **Side Lock**, capture lossless PNG snapshots, toggle **Light/Dark** appearance, trigger a clean rebuild, or pop out to the **Native Wayland Simulator**.
- **Hardened lifecycle**: Startup automatically verifies memory headroom, simulator leases, and initial device orientation; stopping or closing the preview panel leaves the macOS VM running.

### Flutter F5 & Hot Reload

You can build, debug, and hot-reload Flutter apps with **zero terminal commands**:

1. Configure your Flutter project workspace:
   ```bash
   blackburn ide config --dir="/path/to/flutter_project"
   ```
   *(This safely injects `.vscode/launch.json`, `.vscode/tasks.json`, `.vscode/settings.json`, and the dynamic Dart DAP adapter shim `.vscode/blackburn_dap.dart`)*

2. Open the project in VS Code and press **<kbd>F5</kbd>**:
   - Blackburn automatically verifies the VM and boots it if stopped.
   - Prewarms the Metal driver to eliminate demand-paging faults.
   - Leases the slim simulator (`iPhone 17 Pro slim-1`).
   - Compiles via `xcross`, installs the `.app`, and connects to the authenticated Dart VM service.
   - Saves are automatically pushed via stateful Flutter hot reload!

---

## 6. Portability: Onboarding a Brand New Laptop in Minutes

You don't need to spend hours installing macOS and extracting Xcode on every new laptop. Use Blackburn's **Golden Appliance** transfer system:

### 6.1 On Your Existing Configured Machine (Export)
```bash
# 1. Ensure the VM is shut down gracefully
blackburn down

# 2. Export the tuned appliance (zero-blocks omitted, zstd compressed)
blackburn appliance export --output=~/blackburn-golden.appliance.zst
```

### 6.2 On the Brand New Laptop (Import)
1. Install prerequisites on the new machine:
   ```bash
   # Arch Linux (Intel or AMD):
   sudo pacman -S qemu-base libvirt docker vulkan-intel vulkan-radeon vulkan-tools zstd git go
   sudo usermod -aG docker,kvm,render $USER
   
   # Ubuntu / Debian (Intel or AMD):
   sudo apt install qemu-system-x86 libvirt-daemon-system docker.io mesa-vulkan-drivers vulkan-tools zstd git golang
   sudo usermod -aG docker,kvm,render $USER

   # Extra step for AMD Ryzen + Radeon laptops (enable ignore_msrs and /dev/udmabuf zero-copy import):
   sudo modprobe kvm_amd amdgpu udmabuf
   echo "udmabuf" | sudo tee /etc/modules-load.d/blackburn-udmabuf.conf
   echo "options kvm ignore_msrs=1" | sudo tee /etc/modprobe.d/blackburn-kvm.conf
   echo 'KERNEL=="udmabuf", GROUP="kvm", MODE="0660"' | sudo tee /etc/udev/rules.d/99-blackburn-udmabuf.rules
   sudo udevadm control --reload-rules && sudo udevadm trigger /dev/udmabuf
   ```
2. Clone Blackburn and link the CLI:
   ```bash
   git clone https://github.com/SRAYANSH-GUPTA/Blackburn---Ios-Dev-on-linux.git ~/Documents/Golang/Blackburn
   mkdir -p ~/.local/bin
   ln -sf ~/Documents/Golang/Blackburn/bin/blackburn ~/.local/bin/blackburn
   ```
3. Copy `blackburn-golden.appliance.zst` to the new laptop and run:
   ```bash
   # Automatically verifies KVM, extracts, validates SHA-256 digests, and re-tunes for new hardware:
   blackburn appliance import ~/blackburn-golden.appliance.zst
   
   # Launch!
   blackburn up --mode=local --wait=simulator
   ```

---

## 7. CLI Command Reference

```bash
# Lifecycle & Modes
blackburn mode list                           # List available profiles (headless, studio/local, hybrid/remote, direct)
blackburn mode set <mode>                     # Set saved default profile
blackburn up [--mode=PRESET] [--wait=simulator] # Start VM (optionally wait for simulator boot)
blackburn down [--timeout=120s]               # Gracefully shut down guest OS
blackburn status [--json]                     # Report VM state, active lease, memory, viewer, and IP
blackburn doctor [--mode=PRESET]              # Check KVM, Vulkan ANV/RADV, Docker, and SSH connectivity

# Simulator Automation
blackburn sim up                              # Lease and boot a clean slim simulator
blackburn sim status                          # Show leased device and boot state
blackburn sim shot <output.png>               # Capture lossless screenshot from simulator display
blackburn sim install <app_path>              # Install .app bundle into leased device
blackburn sim run <bundle_id>                 # Launch installed app
blackburn sim touch <x> <y>                   # Tap logical simulator points
blackburn sim tap 'label="Save"'                # Tap an agent-device selector
blackburn sim key <key>                       # home, enter/return, backspace, tab, or one character
blackburn sim text "hello"                    # Inject text input
blackburn sim down                            # Shutdown and release the simulator lease

# Viewer Switching (Decoupled Presentation)
blackburn view list                           # List available viewers (none, native; aliases studio/local)
blackburn view get                            # Show currently attached viewer
blackburn view set <viewer> [--allow-restart] # Switch viewer presentation without data loss
blackburn view detach                         # Detach UI presentation (keeps QEMU & Simulator alive)

# IDE & Debugging
blackburn ide config [--framework=auto|flutter|react-native|native] [--dir=DIR]
blackburn ide f5 [--framework=auto|flutter|react-native|native] [--dir=DIR] [--dry-run]
blackburn ide status [--framework=auto|flutter|react-native|native] [--dir=DIR]

# React Native & Expo Pipelines
blackburn rn info [--dir=DIR] [--json]          # Detect Expo managed/bare or bare RN project
blackburn rn prebuild [--dir=DIR] [--clean] [--pods] # Sync & run expo prebuild / pod install
blackburn rn metro <start|stop|status> [--dir=DIR] [--port=8101] # Metro + SSH reverse tunnel
blackburn rn build [--dir=DIR] [--configuration=Debug|Release]   # Build iOS .app on guest
blackburn rn run [--dir=DIR] [--variant=debug|release|expo-go]   # Boot, Metro tunnel & launch

# Xcode-Free Native SwiftUI / UIKit & Unified Runners
blackburn project init <NAME> [--template=swiftui|uikit]         # Scaffold XcodeGen project
blackburn project info [--dir=DIR] [--effective]                 # Inspect local or xcodebuild settings
blackburn project set [--bundle-id=...] [--version=...]          # Update Info.plist & .xcconfig
blackburn project capability <catalog|list|add|remove> [CAP]     # Toggle Apple capabilities
blackburn project spm <list|add|remove> [NAME] --url=...         # Manage Swift Package Manager deps
blackburn project icon <PNG_1024_PATH> [--dir=DIR]               # Validate & flatten 1024x1024 icon
blackburn build [--dir=DIR] [--framework=auto|flutter|react-native|native]
blackburn test [--dir=DIR] [--scheme=SCHEME]                     # Run XCTest suite on simulator
blackburn logs [--dir=DIR] [--bundle-id=ID] [--lines=N]          # Stream simulator logs

# Host & Guest Toolchains
blackburn toolchain status [--json]                              # Audit host + guest Xcode/SDKs/slices
blackburn toolchain sync [--tools] [--apple-tools] [--pool]      # Sync tools, gems, xcodegen & pool
blackburn toolchain select /Applications/Xcode-26.6.app          # Safe xcode-select with arch guard
blackburn toolchain repair                                       # Repair Metal, DevTools & PATH

# Signing & App Store Connect Deployment
blackburn signing status [--json]                                # Inspect keychain & profiles
blackburn signing init-keychain                                  # Create headless build keychain
blackburn signing import-p12 <P12_PATH>                          # Import signing identity without GUI
blackburn signing sync [--method=auto|match|sigh]                # Sync provisioning profiles
blackburn deploy auth <set|status|verify>                        # Configure Team ASC .p8 JWT key
blackburn deploy archive [--dir=DIR] [--output=./dist]           # Build & export signed device .ipa
blackburn deploy validate <IPA_PATH> [--offline]                 # Validate Mach-O, icon & altool
blackburn deploy upload <IPA_PATH> [--track=testflight] [--wait] # Upload & poll TestFlight build
blackburn deploy release [--dir=DIR] [--bump-build] [--wait]     # Archive + validate + upload

# Simulator Scenarios, Native Debugging & QA
blackburn sim open --url=myapp://home
blackburn sim push --bundle-id=com.example.app --file=./push.apns
blackburn sim ui --appearance=dark --content-size=large
blackburn sim screenshots --devices=6.9 --screens=home --out=./screenshots
blackburn sim stream --fps=24 --max-width=420 --quality=75
blackburn lsp --dir=DIR --write-bsp              # Write buildServer.json
blackburn debug --dir=DIR --launch --bundle-id=com.example.app
blackburn preview --dir=DIR --initial --hot-reload=true  # Live SwiftUI/UIKit hot reload (--once for single build)
blackburn crash list --app=MyApp
blackburn crash symbolicate --ips=./crash.ips --dsym=/guest/path/MyApp.app.dSYM
blackburn profile --bundle-id=com.example.app --template=time-profiler --duration=10

# Targets, Resources, Compliance & Release Review
blackburn project target add --kind=widget --name=TodayWidget --dir=DIR
blackburn project asset list --dir=DIR
blackburn project l10n init --dir=DIR --source-lang=en
blackburn project storekit init --dir=DIR --name=Products
blackburn project compliance audit --dir=DIR --json
blackburn project compliance generate-privacy --dir=DIR
blackburn deploy metadata --app-id=APP_ID --version=1.0 --locale=en-US --description='App description'
blackburn deploy screenshots --localization-id=LOC_ID --display-type=DISPLAY_TYPE --dir=./screenshots
blackburn deploy groups --list --app-id=APP_ID
blackburn deploy submit --app-id=APP_ID --version-id=VERSION_ID

# KMP, Physical Devices & CI
blackburn kmp info --dir=DIR
blackburn kmp build --dir=DIR --config=Debug
blackburn kmp run --dir=DIR --scheme=iosApp
blackburn device list
blackburn device install --device=DEVICE_ID --artifact=./SignedApp.ipa
blackburn device run --device=DEVICE_ID --bundle-id=com.example.app
blackburn ci init --provider=github-actions --framework=native

# Hardware & Appliance Portability
blackburn init [--auto]                       # Probe host hardware, P-cores, RAM, and write config
blackburn appliance export [--output=PATH]    # Export VM, OpenCore, NVRAM, and checksums
blackburn appliance import <FILE> [--force]   # Validate and import appliance on new machine
blackburn config show                         # Show effective TOML configuration
blackburn config set <key> <value>            # Update config key (e.g. profiles.studio.guest_memory_mib)
```

Native `blackburn ide config --framework=native --dir=DIR` also writes
`buildServer.json` and an LLDB DAP attach configuration with source mapping.
**Live UI Preview** (`blackburn.startLivePreview`, backed by `blackburn sim stream` + `blackburn preview --hot-reload=true`) is **stable** and supports single-file SwiftUI/UIKit hot reload with automatic incremental rebuild fallback for structural edits (it streams a live iOS Simulator rather than Xcode's `#Preview` canvas).
Compliance findings require inspection of report `OK`; they currently do not
change the audit command's exit status. Privacy generation replaces the manifest.
Release metadata creates an ASC version each time; metadata, screenshots, groups,
and submit have no dry-run. Submit only a reviewed, authorized version.
See [the full CLI reference](docs/BLACKBURN_CLI.md) for exact flags and API routes.

### AI Agent Skills (`.agents/skills/`)

All 11 specialized skills are installed under `.agents/skills/` (`macbox-ios-development` serves as the master router):

| Skill | When to use | Primary command families (`blackburn …`) |
| --- | --- | --- |
| [macbox-ios-development](.agents/skills/macbox-ios-development/SKILL.md) | VM lifecycle, GPU, simulator and Flutter | `up; sim; view; ide` |
| [blackburn-react-native-ios](.agents/skills/blackburn-react-native-ios/SKILL.md) | Expo/bare RN and Metro tunnels | `rn info/prebuild/metro/build/run` |
| [blackburn-native-ios-xcodefree](.agents/skills/blackburn-native-ios-xcodefree/SKILL.md) | Native scaffolding and settings | `project; build; test; logs` |
| [blackburn-toolchain-manager](.agents/skills/blackburn-toolchain-manager/SKILL.md) | Host/guest Xcode, SDKs and runtimes | `toolchain status/sync/select/repair` |
| [blackburn-appstore-deploy](.agents/skills/blackburn-appstore-deploy/SKILL.md) | Signing, IPA export and upload | `signing; deploy auth/archive/validate/upload/release` |
| [blackburn-ios-ui-testing-and-qa](.agents/skills/blackburn-ios-ui-testing-and-qa/SKILL.md) | UI scenarios, screenshots and XCTest | `sim ui/privacy/location/screenshots; test` |
| [blackburn-ios-debugging-and-profiling](.agents/skills/blackburn-ios-debugging-and-profiling/SKILL.md) | Native debugging, crashes and traces | `debug; crash; profile` |
| [blackburn-swiftui-and-uikit-architecture](.agents/skills/blackburn-swiftui-and-uikit-architecture/SKILL.md) | SwiftUI/UIKit structure and edit/build loop | `project; lsp; preview; build; test` |
| [blackburn-appstore-review-and-compliance](.agents/skills/blackburn-appstore-review-and-compliance/SKILL.md) | Privacy checks and release preparation | `project compliance/storekit; deploy metadata/screenshots/groups/submit` |
| [blackburn-ios-extensions-and-capabilities](.agents/skills/blackburn-ios-extensions-and-capabilities/SKILL.md) | Extensions, App Groups, push and links | `project target/capability; sim push/open/container` |
| [blackburn-kmp-compose-ios](.agents/skills/blackburn-kmp-compose-ios/SKILL.md) | KMP/Compose, optional devices and CI limits | `kmp; device; ci init` |

---

## 8. AI Agent Automated Onboarding Prompt

If you are using an AI coding assistant (**Antigravity, Codex, Claude Code, Cursor, Windsurf, Aider**) to set up Blackburn on a new Intel or AMD laptop, copy and paste the prompt below into the agent chat:

<details open>
<summary><b>📋 Click to expand: AI Agent Onboarding Prompt</b></summary>

```markdown
You are an expert Systems & Release Engineer. Your task is to set up and verify Blackburn (iOS Development & Simulator Kit on Intel & AMD Linux) on this laptop.

Repository Directory: /home/srayansh/Documents/Golang/Blackburn (or current working directory)

Follow these strict step-by-step instructions:

### Step 1: Host Prerequisites Check
1. Verify operating system is Linux x86_64 (`uname -m`).
2. Verify CPU is Intel (`GenuineIntel`) or AMD (`AuthenticAMD`) with AVX2 (`grep -m1 -E "vendor_id|model name" /proc/cpuinfo && grep -q avx2 /proc/cpuinfo`).
3. Check KVM accessibility: verify `/dev/kvm` exists and is readable/writable (`test -r /dev/kvm && test -w /dev/kvm`). If permission denied, advise adding the user to the `kvm` group.
   - If the CPU is `AuthenticAMD`, verify `kvm_amd` is loaded and recommend setting `options kvm ignore_msrs=1` in `/etc/modprobe.d/blackburn-kvm.conf`. Never enable `-cpu host` or `AVX-512` on AMD Zen 4/5 guests (keep the default `Skylake-Client-noTSX-IBRS` model).
4. Check Docker daemon status (`docker info`). Ensure user is in the `docker` group.
5. Check Vulkan driver: run `vulkaninfo --summary` and verify that the driver is either Intel Mesa ANV (`Intel open-source Mesa driver` / `anv`) or AMD Mesa RADV (`radv` / `AMD open-source driver`).
   - If the GPU is AMD Radeon (`0x1002`), verify `/dev/udmabuf` exists and is readable/writable (`test -r /dev/udmabuf && test -w /dev/udmabuf`) for zero-copy DMA-BUF guest memory import.

### Step 2: Install / Link the Blackburn CLI
1. Ensure the executable launcher is linked:
   mkdir -p ~/.local/bin
   ln -sf "$(pwd)/bin/blackburn" ~/.local/bin/blackburn
2. Ensure `~/.local/bin` is in PATH.
3. Test the CLI: run `blackburn --help` and verify all commands (`init`, `appliance`, `up`, `down`, `sim`, `ide`, `view`, `doctor`, `status`) are present.

### Step 3: Hardware Discovery & Auto-Tuning
1. Run `blackburn doctor`. If any check fails, resolve it before proceeding.
2. Run hardware discovery:
   blackburn init --auto
   This probes CPU topology (P-cores vs E-cores on Intel, or scheduler-managed Zen cores on AMD), sizes guest RAM safely according to host capacity (e.g. 6 GB on 16 GB laptops), configures Mesa shader caches (2 GB), and writes `~/.config/blackburn/config.toml`.

### Step 4: Provision or Import the macOS Appliance
Check if the local macbox VM already exists at `~/.local/share/macbox/home/.local/share/reims-ctl/vms/mac/vm.toml`:
- If YES: Ensure permissions in `~/.local/share/macbox/home` are owned by the current user (`chown -R $(id -u):$(id -g) ~/.local/share/macbox/home`).
- If an appliance archive (`*.appliance.zst`) is available: Run `blackburn appliance import /path/to/archive.appliance.zst`.
- If starting from scratch: Pull or build the container image via `./macbox/macbox build` and follow base disk initialization.

### Step 5: Verification & Simulator Launch
1. Ensure capability flag is set:
   test -f ~/.local/share/macbox/home/.local/share/reims-ctl/qemu/current/blackburn-viewer-capability || echo detach-v1 > ~/.local/share/macbox/home/.local/share/reims-ctl/qemu/current/blackburn-viewer-capability
2. Boot the Native Wayland Simulator with automatic simulator wait:
   blackburn up --mode=local --wait=simulator
3. Check status:
   blackburn status
   Ensure VM is running (`stage: SIM_READY`) and an explicit UDID is leased.
4. Capture a verification screenshot:
   blackburn sim shot ./verification_screenshot.png
   Verify the image is a valid PNG showing the iOS home screen.

### Step 6: Target Flutter Project Setup
If a target Flutter project exists:
1. Run:
   blackburn ide config --dir="/path/to/flutter_project"
2. Check IDE status:
   blackburn ide status --dir="/path/to/flutter_project"
3. Run a dry-run test:
   blackburn ide f5 --dir="/path/to/flutter_project" --dry-run --json

Output a concise summary of the discovered hardware, active mode, leased simulator UDID, and confirmation that the environment is ready for F5 debugging.
```
</details>

---

## 9. Documentation Index

- **Master Operational Manual**: [`docs/BLACKBURN_IOS_DEVELOPMENT_MANUAL.md`](file:///home/srayansh/Documents/Golang/Blackburn/docs/BLACKBURN_IOS_DEVELOPMENT_MANUAL.md) — 688 lines, troubleshooting traps (`SIGBUS`, `METAL_ERROR_MODE=5`, APFS page-in, QMP input, Impeller patches).
- **Multi-Mode Kit Architecture**: [`docs/BLACKBURN_MULTI_MODE_KIT_PLAN.md`](file:///home/srayansh/Documents/Golang/Blackburn/docs/BLACKBURN_MULTI_MODE_KIT_PLAN.md) — 5 operational presets, memory quotas, lifecycle boundaries.
- **Laptop Optimization & Packaging**: [`docs/BLACKBURN_LAPTOP_OPTIMIZATION_AND_PACKAGING.md`](file:///home/srayansh/Documents/Golang/Blackburn/docs/BLACKBURN_LAPTOP_OPTIMIZATION_AND_PACKAGING.md) — Hybrid CPU topology, P-core benchmarks, sparse streaming format.
- **AMD CPU & Radeon GPU Support**: [`reports/AMD CPU and Radeon GPU support.md`](file:///home/srayansh/Documents/Golang/Blackburn/reports/AMD%20CPU%20and%20Radeon%20GPU%20support.md) — `kvm_amd` / SVM virtualization, Zen 4/5 AVX-512 `XSAVE` precautions, `/dev/udmabuf` zero-copy RADV DMA-BUF import, and AMD host setup.
- **CLI Reference Guide**: [`docs/BLACKBURN_CLI.md`](file:///home/srayansh/Documents/Golang/Blackburn/docs/BLACKBURN_CLI.md) — Syntax, exit codes, and JSON schemas.
- **Research Reports**: [`reports/`](file:///home/srayansh/Documents/Golang/Blackburn/reports/) — Headless graphics decoupling, compilation pipelines, Apple signing/keychain CLI without GUI.

---

## 10. License & Intellectual Property Notice

Blackburn's tooling, scripts, patches, Go CLI, and documentation are provided under the MIT License. macOS, Xcode, CoreSimulator, Metal, and iOS are proprietary trademarks and software of Apple Inc. Blackburn does not distribute Apple proprietary binaries, disks, or SDKs; users acquire all Apple runtime media through standard authorized developer channels.
