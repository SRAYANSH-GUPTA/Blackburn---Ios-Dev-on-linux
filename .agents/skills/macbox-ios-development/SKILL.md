---
name: macbox-ios-development
description: >-
  Operational runbook and workflow guide for compiling, signing, simulating, and debugging iOS apps
  (Flutter, native Swift/ObjC, UIKit) on an Intel Linux host without a physical Mac or iPhone.
  Covers macbox VM lifecycle (Native Wayland or headless automation), GPU acceleration
  (reims-vgpu + metal2vulkan on Intel Arc/Iris), xcross x86_64 simulator compilation, simctl control,
  QMP input automation, and troubleshooting common traps (METAL_ERROR_MODE=5, Python 3.14 socket modes,
  arm64 vs x86_64 Xcode architecture mismatches).
---

# macOS & iOS Development on Intel & AMD Linux (`blackburn` + `macbox` + `xcross`)

This skill provides the core VM lifecycle, simulator, and Flutter runbook for developing, compiling, simulating, and debugging iOS applications on an **`x86_64` Intel or AMD Linux laptop** without a physical iPhone.

## 11-Skill Routing Table

Choose the skill that owns the requested work; use this runbook for VM, GPU, simulator, and Flutter operations.

| Skill | Route here for | Core commands |
| --- | --- | --- |
| `macbox-ios-development` | VM lifecycle, GPU/Metal, Flutter xcross, simulator and QMP troubleshooting | `macbox up`, `macbox view local`, `xcross flutter build --target-platform simulator`, `blackburn sim` |
| `blackburn-toolchain-manager` | Host/guest toolchain inspection, provisioning, Xcode selection and repair | `blackburn toolchain status\|sync\|select\|repair` |
| `blackburn-react-native-ios` | Expo and bare React Native iOS builds, Metro, simulator execution | `blackburn rn info\|prebuild\|metro\|build\|run` |
| `blackburn-native-ios-xcodefree` | SwiftUI/UIKit app scaffolding, settings, SPM and native build/test | `blackburn project init\|info\|generate\|set\|spm\|icon`, `blackburn build\|test\|logs` |
| `blackburn-swiftui-and-uikit-architecture` | Native app structure, state/UI boundaries, assets and localization | `blackburn project asset`, `blackburn project l10n` |
| `blackburn-ios-extensions-and-capabilities` | Widget/share/notification/UI-test/framework targets, App Groups and entitlements | `blackburn project target add`, `blackburn project capability`, `blackburn sim push\|open\|container` |
| `blackburn-ios-debugging-and-profiling` | SourceKit-LSP, LLDB DAP, rebuild previews, crashes and Instruments | `blackburn lsp`, `blackburn debug`, `blackburn preview`, `blackburn crash`, `blackburn profile` |
| `blackburn-ios-ui-testing-and-qa` | XCUITest, accessibility/environment checks and screenshot suites | `blackburn test`, `blackburn sim ui\|privacy\|location\|screenshots` |
| `blackburn-appstore-review-and-compliance` | Privacy/compliance findings, StoreKit, ASC metadata/screenshots/groups and App Review | `blackburn project compliance`, `blackburn project storekit init`, `blackburn deploy metadata\|screenshots\|groups\|submit` |
| `blackburn-appstore-deploy` | Signing identities, keychains, profiles, device IPA archive/validation/upload | `blackburn signing`, `blackburn deploy auth\|archive\|validate\|upload\|release` |
| `blackburn-kmp-compose-ios` | KMP/Compose guest builds, physical CoreDevice deployment and supported CI generation | `blackburn kmp info\|build\|run`, `blackburn device list\|install\|run`, `blackburn ci init` (KMP CI generation unsupported) |

---

## 1. System Architecture

```
┌─────────────────────────────────────────────────────────────────────────────┐
│                             Intel Linux Host (x86_64)                       │
│                                                                             │
│  [xcross CLI / Dart] ──(Native Linux Cross-Compile)──> Runner.app (x86_64)   │
│         │                                                    │              │
│         │ (Port Forward / SSH)                               │ (scp / rsync)│
│         ▼                                                    ▼              │
│  ┌───────────────────────────────────────────────────────────────────────┐  │
│  │                        macbox Container (Docker)                      │  │
│  │                                                                       │  │
│  │  ┌─────────────────────────────────────────────────────────────────┐  │  │
│  │  │                      QEMU / KVM macOS Guest                     │  │  │
│  │  │                                                                 │  │  │
│  │  │   • macOS Tahoe (x86_64)                                        │  │  │
│  │  │   • GPU: reims-vgpu + metal2vulkan (Vulkan via Intel Arc iGPU)  │  │  │
│  │  │   • Apple Command Line Tools (clang, git, simctl)               │  │  │
│  │  │   • CoreSimulator Runtime (x86_64-apple-ios-simulator)          │  │  │
│  │  └─────────────────────────────────────────────────────────────────┘  │  │
│  └───────────────────────────────────────────────────────────────────────┘  │
│         │                                                    │              │
│         ▼ (Wayland socket passthrough)                                      │
│  Native Wayland desktop and Simulator.app                                   │
│  [blackburn up --mode=local --wait=simulator]                                 │
└─────────────────────────────────────────────────────────────────────────────┘
```

---

## 2. Essential Commands & Lifecycle Management

`macbox` is symlinked globally to `~/.local/bin/macbox` (available from any directory in `$PATH`).
> [!IMPORTANT]
> **NEVER run `macbox` with `sudo`**. Running with `sudo` strips Linux Wayland session environment variables (`WAYLAND_DISPLAY`, `XDG_RUNTIME_DIR`) and breaks local desktop window rendering.

### Basic Status & Control
```bash
# Check container and VM state, CPU/RSS, active display mode, and SSH status
macbox status

# Start or stop the VM
macbox up
macbox down

# View logs
macbox logs qemu       # QEMU / vGPU / Metal logs
macbox logs sway       # Wayland compositor logs
```

### Display & View Modes
```bash
blackburn up --mode=local --wait=simulator
blackburn view set native
blackburn sim up
# Click inside the window to capture mouse/keyboard.
# Press Ctrl + Alt + Super (or Ctrl + Option + Command) to release capture.
```

For automation without a viewer, use `blackburn up --mode=headless --wait=simulator`.
Resolve restart requirements explicitly before changing an incompatible session.

### Headless GUI Automation via QMP
```bash
# Take a screenshot without any screen interaction (outputs PPM format)
macbox screenshot /tmp/screen.ppm
python3 -c "from PIL import Image; Image.open('/tmp/screen.ppm').save('/tmp/screen.png')"

# Send keyboard events or text
macbox key esc                # Press Escape key
macbox key ret                # Press Return / Enter key
macbox type "password123"     # Type string into focused window

# Send mouse events
macbox click 960 540          # Left click at X, Y
macbox click 960 540 right    # Right click
macbox click 960 540 double   # Double click
macbox move 500 500           # Move cursor
```

### SSH into macOS Guest
```bash
# Connect directly to the macOS guest (user: maac, passwordless sudo)
ssh macbox

# Execute commands remotely
ssh macbox "sw_vers && uptime"
```

---

## 3. iOS Compilation Pipeline (`xcross` on Linux)

### Target Architectures
When compiling for the local `macbox` simulator on Intel Linux:
- **Build Target**: `x86_64-apple-ios-simulator` (Mach-O 64-bit executable `x86_64`).
- **Do NOT compile for `arm64-apple-ios-simulator`** when targeting the local Intel `macbox` VM (Intel KVM CPUs cannot execute ARM64 instructions).

### Building a Flutter App for Simulator
```bash
cd /path/to/flutter_app

# 1. Compile Flutter bundle targeting x86_64 simulator (bundled bin/xcross defaults to x86_64 on Linux)
xcross flutter build --target-platform simulator

# Or via Blackburn unified CLI / VS Code:
blackburn build --dir=/path/to/flutter_app --target=simulator
blackburn ide config --dir=/path/to/flutter_app

# 2. Output location
# build/xcross-ios-simulator/x86_64/Runner.app
```

### Deploying & Running on Simulator
```bash
# 1. Native Wayland VM boot + Metal prewarm + simulator lease
blackburn up --mode=local --wait=simulator
blackburn view set native
blackburn sim up

# 2. Validate Mach-O slice & install onto the leased simulator
blackburn sim install build/xcross-ios-simulator/x86_64/Runner.app

# 3. Launch the app in the Native Wayland simulator
blackburn sim run com.example.app
```

### Dart VM Service & Hot Reload
- `xcross` sets up SSH port-forwarding to tunnel the Dart VM Service port (e.g. `8181`) from `127.0.0.1:8181` inside the macOS simulator back to the Linux host.
- Press `r` in `xcross run` or send `reloadSources` JSON-RPC request to trigger instantaneous Hot Reload.

---

## 4. Critical Traps & Troubleshooting Runbook

### Trap 1: `xcodebuild: (errno=Bad CPU type in executable)`
- **Symptom**: Unpacking Xcode 27+ `.xip` and running `xcodebuild` fails with `Bad CPU type in executable`. Running `file .../xcodebuild` shows `Mach-O 64-bit executable arm64`.
- **Root Cause**: Xcode 27 dropped `x86_64` host slices and is Apple Silicon only. macOS running under QEMU on an Intel host cannot execute `arm64` binaries (Rosetta only does x86_64 -> arm64 on Apple Silicon, not arm64 -> x86_64 on Intel).
- **Solution**:
  1. Use Apple Command Line Tools (`/Library/Developer/CommandLineTools`), which retains native `x86_64-apple-darwin` binaries:
     ```bash
     ssh macbox "sudo xcode-select -s /Library/Developer/CommandLineTools"
     ```
  2. For Xcode IDE, use `Xcode_26.6.xip` (last universal Xcode release supporting Intel hosts).
  3. Standalone simulator runtimes can be added directly via `xcrun simctl runtime add <runtime.dmg>`.

### Trap 2: vGPU / Metal Shader Crash (`newRenderPipelineDescriptorWithSerializedData`)
- **Symptom**: QEMU crashes after 30–60 seconds with:
  `reims-vgpu: fatal: platform call newRenderPipelineDescriptorWithSerializedData... Metal aborts at a render descriptor with no vertex function`.
- **Root Cause**: macOS Tahoe compiles complex desktop blur/transparency shaders using newer Metal IR that `metal2vulkan` rejects, causing `reims-vgpu` to abort.
- **Solution**:
  1. Set `METAL_ERROR_MODE=5` in **both** system and user domain:
     ```bash
     ssh macbox "sudo defaults write /Library/Preferences/.GlobalPreferences METAL_ERROR_MODE -int 5"
     ssh macbox "defaults write NSGlobalDomain METAL_ERROR_MODE -int 5"
     ```
  2. Enable Reduce Transparency (bypasses heavy blur shaders):
     ```bash
     ssh macbox "defaults write com.apple.universalaccess reduceTransparency -bool true"
     ```
  3. Run base provisioning:
     ```bash
     macbox provision base
     ```

### Trap 3: Python 3.14 QMP Socket `[Errno 22] Invalid argument`
- **Symptom**: `macbox screenshot` or `cmd_gui` fails with `OSError: [Errno 22] Invalid argument` in `socket.py:readinto`.
- **Root Cause**: In Python 3.14, `socket.makefile("rw")` is invalid on AF_UNIX sockets and raises `EINVAL`.
- **Solution**: In `macbox/lib/vmctl.py`, create separate read and write streams:
  ```python
  self.r = self.s.makefile("r")
  self.w = self.s.makefile("w")
  ```

### Trap 4: Native Wayland window unavailable
- Run as the invoking desktop user with a usable `WAYLAND_DISPLAY` and `XDG_RUNTIME_DIR`.
- Use `blackburn up --mode=local --wait=simulator`, `blackburn view set native`, and `blackburn sim up`.
- Inspect `blackburn status` and resolve reported restart requirements explicitly.

### Trap 5: High Memory Usage (7.9 GB Allocated)
- **Symptom**: Host memory monitor shows QEMU occupying ~7.9 GB RAM.
- **Explanation**: `macbox.env` defaults to `MACBOX_MEMORY=8G` to ensure macOS has ample headroom during OS installation.
- **Tuning**: Once setup is complete, you can safely reduce memory to `6G` or `4G`:
  Edit `~/.config/macbox/blackburn.env` -> `MACBOX_MEMORY=6G`, then restart the VM.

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
