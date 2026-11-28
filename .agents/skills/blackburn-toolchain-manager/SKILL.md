---
name: blackburn-toolchain-manager
description: >-
  Diagnose, provision, select, and repair the Linux host and macOS guest iOS development toolchains
  (`blackburn toolchain`, `macbox-guest`, `blackburn init`, `blackburn doctor`) without using Xcode
  Settings UI. Use when checking Xcode CPU slice compatibility (x86_64 vs arm64-only Xcode 27),
  staging Xcode .xip or iOS simulator runtime .dmg files safely, installing CocoaPods/XcodeGen/Fastlane,
  or fixing METAL_ERROR_MODE, DevToolsSecurity, or PATH issues.
---

# Host & Guest Toolchain Management (`blackburn toolchain`)

Blackburn coordinates host cross-compilers (`xcross`, Dart/Flutter, Node/JS package managers, `rsync`, `ssh`) with the macOS guest's Apple developer stack (`Xcode.app`, iOS SDKs, Simulator runtimes, `swiftc`, `simctl`, `xcodegen`, `xcodeproj`, `fastlane`, `pod`, `altool`).

---

## 1. Fast Diagnostic & Repair Commands

```bash
# 1. Inspect complete host + guest toolchain inventory & Xcode CPU slice compatibility
blackburn toolchain status --json

# 2. Preview provisioning plan (zero side effects)
blackburn toolchain sync --tools --apple-tools --pool --dry-run --json

# 3. Install guest Node/Ruby/CocoaPods/Go/simslim/setmode + xcodeproj/fastlane/xcodegen + simulator pool
blackburn toolchain sync --tools --apple-tools --pool

# 4. Repair common guest issues (METAL_ERROR_MODE=5, DevToolsSecurity, firstLaunch, ~/.zshenv)
blackburn toolchain repair --dry-run --json
blackburn toolchain repair
```

---

## 2. Critical Traps & Guardrails

### Trap 1: `Bad CPU type in executable` (Xcode 27+ `arm64`-Only Binaries)
- On an `x86_64` macbox KVM guest, `xcodebuild` MUST contain an `x86_64` slice (use **Xcode 26.6 or earlier universal/Intel builds**).
- `blackburn toolchain status` inspects `lipo -archs <devDir>/usr/bin/xcodebuild` and raises a clear warning if `x86_64` is missing.
- `blackburn toolchain select /Applications/Xcode-26.6.app` verifies the `x86_64` slice BEFORE calling `xcode-select -s` and returns exit `3` (`INCOMPATIBLE_ARCH`) if you try to select an `arm64`-only Xcode on an `x86_64` guest.

### Trap 2: macOS TCC Blocks SSH Reads from `~/Downloads`
- Over SSH, macOS restricts `~/Downloads`, `~/Desktop`, and `~/Documents`.
- `blackburn toolchain sync --xcode=/path/to/Xcode_26.6.xip --runtime=/path/to/iOS_Runtime.dmg` automatically stages files into **`~/.macbox/downloads/`** on the guest (never `~/Downloads`).
- Pass `--download-runtime` instead of `--runtime=...` to run `xcodebuild -downloadPlatform iOS -architectureVariant universal` directly on the guest.

### Trap 3: Host Bundled `xcross` Link
- Run `blackburn init --auto` (and verify with `blackburn doctor`) so `~/.local/bin/xcross` links to Blackburn's bundled `bin/xcross` launcher, defaulting `XCROSS_SIMULATOR_ARCH=x86_64` and `XCROSS_SIMULATOR_HOST=macbox` on Linux.

### Trap 4: Guest `macbox-guest` Bash 3.2 Environment
- Guest helper `macbox/guest/macbox-guest` runs under macOS `/bin/bash` (3.2). Its subcommands are also callable directly over SSH:
  ```bash
  ssh macbox "~/.macbox/macbox-guest doctor"
  ssh macbox "~/.macbox/macbox-guest apple-tools"
  ```
- Note: `~/.macbox/bin/xcodegen`, `~/.local/portable-ruby/current/bin/ruby`, and user gems (`cocoapods`, `xcodeproj`, `fastlane`) are added to PATH in `~/.zshenv` and in Blackburn's non-interactive SSH probes.
