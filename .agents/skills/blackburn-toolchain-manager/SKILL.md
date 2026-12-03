---
name: blackburn-toolchain-manager
description: >-
  Diagnose, provision, select, and repair the Linux host and macOS guest iOS
  toolchains with blackburn toolchain, blackburn init, and blackburn doctor.
  Use for Xcode architecture checks, SDK and Simulator runtime setup, CocoaPods,
  XcodeGen, Fastlane, and guest provisioning over the Host blackburn SSH alias.
---

# Blackburn Toolchain Management

The Linux host provides xcross and framework build tools. The macOS guest provides
Xcode, iOS SDKs, Simulator runtimes, simctl, and Apple build tools. Read
blackburn-ios-development for VM lifecycle and migration.

~~~bash
blackburn doctor --json
blackburn toolchain status --json
blackburn toolchain sync --tools --apple-tools --pool --dry-run --json
blackburn toolchain sync --tools --apple-tools --pool
blackburn toolchain repair --dry-run --json
blackburn toolchain repair
~~~

## Xcode and simulator compatibility

The local VM is x86_64. Confirm that the selected Xcode and Simulator runtime
contain compatible x86_64 components before using the local guest. An
arm64-only toolchain cannot run inside the x86_64 guest. Toolchain status checks
Xcode selection, binary slices, SDKs, runtimes, and common guest utilities.
Toolchain select validates the guest Xcode before changing its selection.

sync accepts --tools, --apple-tools, --pool, --xcode=XIP, --runtime=DMG,
--download-runtime, --dry-run, --mode=PRESET, and --json. Local installer files
are staged to ~/.blackburn/downloads in the guest to avoid macOS SSH privacy
restrictions on common user folders. The helper runs at
~/.blackburn/blackburn-guest and supports base, tools, apple-tools, xcode,
runtime, pool, and prewarm. The CLI deploys the helper when needed.

blackburn init --auto prepares host profiles and the bundled xcross launcher.
It does not install host packages, macOS, Xcode, or an iOS Simulator runtime.
For local guest setup use the Host blackburn SSH alias. The guest helper supports
macOS Bash 3.2; avoid Bash 4-only syntax in commands sent to it.
