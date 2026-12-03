---
name: blackburn-ios-development
description: >-
  Develop iOS apps from Linux with Blackburn's native VM engine, guest toolchain,
  simulator controls, xcross, and Native Wayland viewer. Use for VM creation or
  migration, simulator setup, Flutter builds, host prerequisites, and general
  Blackburn lifecycle troubleshooting.
---

# Blackburn iOS Development

Use this skill as the general entry point for iOS work in this repository.
For exact CLI flags see [BLACKBURN_CLI.md](../../../docs/BLACKBURN_CLI.md);
for engine design see [NATIVE_VM_ENGINE_ARCHITECTURE.md](../../../docs/NATIVE_VM_ENGINE_ARCHITECTURE.md).

## Skill routing

| Skill | Use it for |
| --- | --- |
| blackburn-ios-development | VM, simulator, xcross, and general lifecycle |
| blackburn-react-native-ios | React Native and Expo |
| blackburn-native-ios-xcodefree | Native Swift project scaffolding |
| blackburn-toolchain-manager | Guest Xcode, SDK, and runtime setup |
| blackburn-appstore-deploy | Signing, IPA export, and upload |
| blackburn-ios-ui-testing-and-qa | XCTest and repeatable simulator QA |
| blackburn-ios-debugging-and-profiling | LSP, DAP, crash reports, and Instruments |
| blackburn-swiftui-and-uikit-architecture | SwiftUI and UIKit design |
| blackburn-appstore-review-and-compliance | Privacy review and release preparation |
| blackburn-ios-extensions-and-capabilities | Extensions, entitlements, and capabilities |
| blackburn-kmp-compose-ios | Kotlin Multiplatform and Compose |

## Runtime and prerequisites

Blackburn's clean-room MIT engine is implemented in internal/vm,
internal/simpool, and internal/guest. The default runtime = "host" runs QEMU
directly on Linux. runtime = "container" selects the optional slim image built
from runtime/container/Dockerfile.

The host path requires x86_64 Linux, Intel or AMD virtualization, KVM API access,
Linux kernel 7.2 or later, /dev/udmabuf, and a Vulkan driver supported by the
host: Intel ANV (0x8086), AMD RADV (0x1002), or NVIDIA Vulkan (0x10de).
Check prerequisites before setup:

~~~bash
blackburn doctor --json
blackburn vm gpus
~~~

The engine builds pinned upstream reims-vgpu, qemu-reims-vgpu, and reims-util
sources; metal2vulkan is pinned by the upstream Reims dependency. They are
external build inputs, not vendored source. See THIRD_PARTY_LICENSES.md for
third-party notices.

## Create or migrate a VM

For a new local VM:

~~~bash
blackburn init --auto
blackburn vm build
blackburn vm next
blackburn vm create --name=mac
blackburn vm ssh-bootstrap
~~~

Then complete macOS installation, user and SSH setup, Xcode installation, and
iOS Simulator runtime installation in the guest. The engine does not include
Apple operating-system or Xcode images. The helper is installed over SSH at
~/.blackburn/blackburn-guest; it supports base, tools, apple-tools, xcode,
runtime, pool, and prewarm.

For an existing legacy VM, preview the migration before it writes anything:

~~~bash
blackburn vm migrate --dry-run
blackburn vm migrate
~~~

Migration requires the old VM to be stopped. It moves data by default; use
--copy to keep the source, --source or --destination for custom roots, and
--force to retain a conflicting destination as a backup. Legacy config and
session provider values named macbox normalize to blackburn when read.

## Daily simulator workflow

Start an interactive Native Wayland session and lease a simulator:

~~~bash
blackburn up --mode=studio --wait=simulator
blackburn view set native
~~~

For automation, use the headless preset:

~~~bash
blackburn up --mode=headless --wait=simulator
blackburn sim up
~~~

Core simulator commands:

~~~bash
blackburn sim up
blackburn sim status
blackburn sim install build/Runner.app
blackburn sim run com.example.app
blackburn sim shot artifacts/simulator.png
blackburn sim down
blackburn down
~~~

sim install validates the local .app Mach-O architecture and simulator
platform before staging it. sim run launches the bundle identifier on the
project's leased device. Use blackburn sim touch, tap, key, or text for input.
The guest uses simctl; this is not a physical iPhone workflow.

To switch presentation on a running local session, use blackburn view list,
blackburn view get, blackburn view set none, or blackburn view set native.
A transition that needs a restart reports it; --allow-restart is explicit and
disconnects the app/debugger session. blackburn view detach selects none.

## Flutter and xcross

The bundled launcher defaults to the x86_64 iOS Simulator target on x86_64 Linux.
The local SSH alias is blackburn, and direct xcross commands should use
XCROSS_SIMULATOR_HOST=blackburn.

~~~bash
export XCROSS_SIMULATOR_ARCH=x86_64
export XCROSS_SIMULATOR_HOST=blackburn
cd /path/to/flutter-app
xcross flutter build --target-platform simulator --debug
~~~

The repository wrapper handles SDK extraction and simulator lifecycle:

~~~bash
scripts/blackburn-sim.sh extract-sdk /path/to/Xcode.xip
scripts/blackburn-sim.sh build-sim
scripts/blackburn-sim.sh run-sim
~~~

run-sim leases a device with blackburn sim up and keeps xcross attached for
Flutter hot reload. Simulator runtime installation is a separate guest operation.

## Configuration and paths

The default config file is ~/.config/blackburn/config.toml. Common settings are
runtime, vm_name, and absolute data_dir. The default VM directory is
~/.local/share/blackburn/reims/vms/<name>; XDG_DATA_HOME and data_dir can change
the root.

The default runtime is host. Choose container only when the optional container
engine is configured. blackburn config show --effective displays effective
settings. The recognized literal settings file is ~/.config/blackburn/env
(or the path in BLACKBURN_ENV); process environment values take precedence.

## QMP and diagnostics

~~~bash
blackburn status --json
blackburn doctor --json
blackburn vm qmp status
blackburn vm qmp powerdown
blackburn vm qmp screendump /tmp/guest.ppm
blackburn vm qmp send-key --hold-ms=100 esc
~~~

Use blackburn vm qmp only while the configured VM is running. For guest
provisioning and toolchain issues, use the specialized toolchain skill. Do not
replace QMP controls with deleted provider commands or manipulate the VM disk
while QEMU is running.
