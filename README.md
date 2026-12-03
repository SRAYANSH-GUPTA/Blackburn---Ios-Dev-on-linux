# Blackburn ⚡

> **Full iOS app compilation, linking, GPU-accelerated simulation, and hot-reload debugging on non-Mac Intel & AMD Linux laptops — with no physical iPhone required.**

---

## Live Demo — VS Code Live UI Preview & SwiftUI Hot Reload

[![Blackburn Live UI Preview & SwiftUI Hot Reload on Linux](docs/assets/blackburn-live-preview-demo.gif)](docs/assets/blackburn-live-preview-demo.mp4)

> **Live UI Preview is now stable.** Edit native SwiftUI (`ContentView.swift`) inside VS Code on Linux with an embedded interactive iPhone 17 Pro simulator bezel, live `IOSurface` frame streaming, and in-process hot reload on save — no Mac or physical iPhone required. ([Download / watch full 1080p60 MP4](docs/assets/blackburn-live-preview-demo.mp4))

### Native Wayland macOS Guest (`Reims vGPU`)

![Blackburn macOS Guest running in a Native Wayland Reims vGPU window on Linux GNOME](docs/assets/blackburn-native-wayland-macos.jpg)

> Full GPU-accelerated macOS guest running directly as a Native Wayland window (`Reims vGPU`) on Linux — click to capture input, press <kbd>Ctrl</kbd>+<kbd>Alt</kbd>+<kbd>Super</kbd> to release focus back to Linux, or close the window without powering off the VM.

---

## Native Blackburn VM and Simulator engine

Blackburn now ships a clean-room MIT VM and Simulator control plane in <code>internal/vm</code>,
<code>internal/simpool</code>, and <code>internal/guest</code>. It manages Reims QEMU, guest provisioning,
simulator leases, QMP controls, and the Native Wayland viewer through the <code>blackburn</code>
CLI.

The default is host-native execution: <code>runtime = "host"</code> runs the VM directly on
Linux and adds no Docker layer. Set <code>runtime = "container"</code> to use the optional slim
image built from [<code>runtime/container/Dockerfile</code>](runtime/container/Dockerfile).
Both modes keep VM data under the configured Blackburn data directory.

<code>blackburn vm build</code> fetches and builds pinned upstream projects at build time. The
source tree does not vendor <code>reims-vgpu</code>, <code>qemu-reims-vgpu</code>, <code>metal2vulkan</code>, or
<code>reims-util</code>; Blackburn records the runtime patch set and dependency licenses
separately.

## Host requirements

- x86_64 Linux with Intel or AMD CPU virtualization and a usable KVM API.
- Linux kernel 7.2 or later, read/write access to <code>/dev/kvm</code> and <code>/dev/udmabuf</code>,
  and access to the selected Vulkan render node.
- A supported Vulkan driver: Intel ANV for PCI vendor <code>0x8086</code>, AMD RADV for
  <code>0x1002</code>, or NVIDIA Vulkan for <code>0x10de</code>.
- Guest RAM and storage sized for macOS, Xcode, and the selected iOS Simulator
  runtime. Blackburn does not include Apple's macOS or Xcode images.

<code>blackburn doctor</code> checks host and runtime prerequisites. <code>blackburn init</code> measures
hardware and prepares local profiles; <code>blackburn init --auto</code> applies the detected
settings without prompting.

## Quick start

~~~bash
blackburn init --auto
blackburn vm build
blackburn vm next
blackburn vm create --name=mac
blackburn up --mode=studio
blackburn sim up
~~~

<code>blackburn vm create</code> creates the named local VM using the active local profile.
Install and configure a compatible macOS guest, Xcode, an iOS Simulator runtime,
and SSH access before using simulator workflows. <code>blackburn vm ssh-bootstrap</code>
prepares the host SSH key and <code>Host blackburn</code> configuration.

For a Flutter workflow, <code>scripts/blackburn-sim.sh setup</code> runs initialization,
runtime build, VM creation, and startup; it does not install macOS or Xcode.
Then use:

~~~bash
scripts/blackburn-sim.sh extract-sdk /path/to/Xcode.xip
scripts/blackburn-sim.sh build-sim
scripts/blackburn-sim.sh run-sim
~~~

## VM, session, and simulator commands

~~~bash
blackburn vm build [--upstream] [--container-image]
blackburn vm create [--name=NAME] [--disk=SIZE] [--start]
blackburn vm migrate [--source=DIR] [--destination=DIR] [--dry-run] [--copy] [--force]
blackburn vm gpus
blackburn vm next
blackburn vm ssh-bootstrap
blackburn vm qmp status|powerdown|screendump PATH|send-key [--hold-ms=MS] KEY...
blackburn init [--auto]
blackburn up [--mode=headless|studio|hybrid|direct] [--wait=simulator]
blackburn sim up|status|down
blackburn sim shot PATH
blackburn sim install APP.app
blackburn sim run BUNDLE_ID
blackburn view list|get|set none|native [--allow-restart]|detach
~~~

<code>--upstream</code> omits Blackburn's Reims patch; <code>--container-image</code> builds the optional
container image. Container runtime configuration also makes <code>vm build</code> build that
image. <code>vm create --disk</code> passes a disk size to <code>reims-ctl</code>; <code>--start</code> starts the
new VM. <code>vm migrate --dry-run</code> prints the transfer plan without writing. A real
migration requires stopped legacy VMs; <code>--copy</code> retains source data and <code>--force</code>
keeps a conflicting destination as a backup.

The default data root is <code>~/.local/share/blackburn</code>, honoring <code>XDG_DATA_HOME</code> or
<code>data_dir</code>. The default VM directory is
<code>~/.local/share/blackburn/reims/vms/&lt;name&gt;</code>. Simulator leases and operation state
are kept under the Blackburn state directory.

<code>blackburn sim install</code> validates the local simulator app's architecture and stages
it to the guest. <code>blackburn sim run</code> launches an installed bundle identifier.
<code>blackburn sim shot</code> captures the leased simulator. <code>blackburn sim touch|tap|key|text</code>
provides simulator input; other <code>sim</code> subcommands cover simulator environment,
push, location, screenshots, and app-container inspection. <code>blackburn up --wait=simulator</code>
starts the selected VM session and waits for a simulator lease.

For an interactive guest, use <code>blackburn up --mode=studio</code>, then
<code>blackburn view set native</code>. <code>headless</code> is the automation preset; <code>hybrid</code> uses a
configured remote Mac endpoint. <code>local</code>, <code>agent</code>, and <code>remote</code> remain accepted
aliases for <code>studio</code>, <code>headless</code>, and <code>hybrid</code>.

## Configuration and migration

The default config is <code>~/.config/blackburn/config.toml</code> (or
<code>XDG_CONFIG_HOME/blackburn/config.toml</code>). Important top-level keys include
<code>runtime</code>, <code>vm_name</code>, and <code>data_dir</code>; profiles and endpoints select memory,
vCPUs, presentation, SSH alias, and architecture.

~~~toml
runtime = "host" # or "container"
vm_name = "mac"
# data_dir = "/absolute/path/to/blackburn-data"
~~~

Existing provider settings with <code>provider = "macbox"</code> are normalized to
<code>provider = "blackburn"</code> when configuration is loaded or set. Legacy session
provider values are normalized when session state is read. To transfer a legacy
VM tree, inspect the plan first, then run the migration:

~~~bash
blackburn vm migrate --dry-run
blackburn vm migrate
~~~

The migration defaults to the legacy data root and current Blackburn data root.
Use <code>--source</code> and <code>--destination</code> to select other directories. See
[<code>docs/BLACKBURN_CLI.md</code>](docs/BLACKBURN_CLI.md) and
[<code>docs/NATIVE_VM_ENGINE_ARCHITECTURE.md</code>](docs/NATIVE_VM_ENGINE_ARCHITECTURE.md)
for configuration and runtime details.

## Licensing

Blackburn's clean-room runtime and CLI are MIT licensed. See [LICENSE](LICENSE)
and the upstream dependency and patch notices in [THIRD_PARTY_LICENSES.md](THIRD_PARTY_LICENSES.md).

## Agent skills

| Skill | Use it for |
| --- | --- |
| [blackburn-ios-development](.agents/skills/blackburn-ios-development/SKILL.md) | VM, simulator, xcross, and general iOS workflow |
| [blackburn-toolchain-manager](.agents/skills/blackburn-toolchain-manager/SKILL.md) | Guest Xcode, SDK, and runtime setup |
| [blackburn-react-native-ios](.agents/skills/blackburn-react-native-ios/SKILL.md) | React Native and Expo |
| [blackburn-ios-ui-testing-and-qa](.agents/skills/blackburn-ios-ui-testing-and-qa/SKILL.md) | UI tests and simulator QA |
| [blackburn-ios-debugging-and-profiling](.agents/skills/blackburn-ios-debugging-and-profiling/SKILL.md) | Debugging, crash reports, and Instruments |
| [blackburn-kmp-compose-ios](.agents/skills/blackburn-kmp-compose-ios/SKILL.md) | Kotlin Multiplatform and Compose |

For the complete command reference, see [<code>docs/BLACKBURN_CLI.md</code>](docs/BLACKBURN_CLI.md),
the [native engine architecture](docs/NATIVE_VM_ENGINE_ARCHITECTURE.md), and the
[development manual](docs/BLACKBURN_IOS_DEVELOPMENT_MANUAL.md).
