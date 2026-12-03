# Blackburn iOS Development Manual

> **Current runbook:** Use [NATIVE_VM_ENGINE_ARCHITECTURE.md](NATIVE_VM_ENGINE_ARCHITECTURE.md)
> for engine design and [BLACKBURN_CLI.md](BLACKBURN_CLI.md) for the complete
> command and flag reference. This manual documents the native Blackburn engine.

## 1. Runtime model

Blackburn's clean-room MIT VM and simulator runtime lives in internal/vm,
internal/simpool, and internal/guest. The blackburn CLI owns VM lifecycle,
guest readiness, simulator leases, QMP operations, and Native Wayland presentation.

The default runtime = "host" starts QEMU directly on Linux without Docker.
runtime = "container" opts into the slim image in runtime/container/Dockerfile.
The external build inputs are pinned reims-vgpu, qemu-reims-vgpu,
metal2vulkan (through the Reims dependency), and reims-util; they are fetched
and built by blackburn vm build, not vendored.

The default data root is ~/.local/share/blackburn, adjusted by XDG_DATA_HOME
or data_dir. The default VM directory is
~/.local/share/blackburn/reims/vms/<name>. Guest helper provisioning installs
~/.blackburn/blackburn-guest on the configured SSH endpoint.

## 2. Host preparation

The local VM engine requires x86_64 Linux, Intel or AMD virtualization with KVM
API access, Linux kernel 7.2 or later, read/write access to /dev/kvm and
/dev/udmabuf, and a supported Vulkan stack. Supported display vendors are Intel
PCI 0x8086 with ANV, AMD 0x1002 with RADV, and NVIDIA 0x10de with NVIDIA
Vulkan. blackburn doctor reports unmet requirements; blackburn init probes
hardware and writes optimized local profiles.

~~~bash
blackburn doctor --json
blackburn vm gpus
blackburn init
# Or accept detected settings without prompting:
blackburn init --auto
~~~

blackburn init does not install Linux packages or macOS. Host setup must provide
the compiler dependencies and KVM/Vulkan device permissions. The runtime builder
pins upstream source revisions. See [THIRD_PARTY_LICENSES.md](../THIRD_PARTY_LICENSES.md)
for dependency notices.

## 3. Build and create a local VM

~~~bash
blackburn vm build
blackburn vm next
blackburn vm create --name=mac
blackburn vm ssh-bootstrap
blackburn up --mode=studio
~~~

blackburn vm build --upstream builds the unpatched upstream runtime.
blackburn vm build --container-image also builds the optional container image;
selecting runtime = "container" makes the normal build produce that image too.
blackburn vm create accepts --name, --disk, and --start. The command needs
a local VM profile. Install/configure macOS, the guest account, SSH authorization,
Xcode, and a Simulator runtime in the new guest before simulator development.
blackburn vm ssh-bootstrap creates the host-side Blackburn key and Host
blackburn SSH configuration.

For a scripted Flutter setup, scripts/blackburn-sim.sh setup runs
blackburn init --auto, blackburn vm build, blackburn vm create, blackburn up,
and blackburn vm next. It does not perform the Apple OS or Xcode installation.

## 4. SDK, build, and simulator

Install the Linux SDK from a local Xcode archive or app, or copy Xcode from the
guest with the wrapper:

~~~bash
scripts/blackburn-sim.sh extract-sdk /path/to/Xcode.xip
scripts/blackburn-sim.sh extract-sdk /path/to/Xcode.app
scripts/blackburn-sim.sh extract-sdk
~~~

The no-argument form reads /Applications/Xcode.app from the SSH endpoint. The
guest must already have Xcode; simulator runtime installation is separate.

For local x86_64 Simulator builds, use the bundled xcross launcher:

~~~bash
export XCROSS_SIMULATOR_ARCH=x86_64
export XCROSS_SIMULATOR_HOST=blackburn
xcross flutter build --target-platform simulator --debug
~~~

The repository wrapper provides the equivalent convenience commands:

~~~bash
scripts/blackburn-sim.sh build-sim
scripts/blackburn-sim.sh run-sim
~~~

run-sim runs blackburn sim up, passes the leased UDID to xcross, and keeps
Flutter hot reload attached. For a direct CLI run, Host blackburn is the local
SSH endpoint and XCROSS_SIMULATOR_HOST=blackburn selects it.

Core simulator operations are blackburn sim up, status, install APP.app,
run BUNDLE_ID, shot PATH, and down. blackburn sim install checks that the
.app has an iOS Simulator slice compatible with the endpoint before staging it.
sim run launches an installed bundle. Use blackburn sim touch, tap, key, or text
for input. blackburn up --mode=studio --wait=simulator starts the interactive VM
and waits for a simulator lease; blackburn up --mode=headless --wait=simulator
does the same for automation without native presentation.

To inspect or detach presentation, use blackburn view list, get, set none/native,
or detach. blackburn view set reports restart requirements; repeat with
--allow-restart only when disconnecting the active app/debug session is acceptable.

## 5. Legacy VM migration

Migrate only after stopping the legacy VM. Preview actions first:

~~~bash
blackburn vm migrate --dry-run
blackburn vm migrate
~~~

The default source is the old per-user data root and the destination is the
current Blackburn data root. --source and --destination override them.
Migration moves by default; --copy retains the source, and --force keeps a
conflicting destination as a backup. It sanitizes migrated VM configuration,
updates Blackburn VM registration and SSH configuration, and rolls back managed
file changes when migration fails. Existing config values with
provider = "macbox" and matching saved session values normalize to blackburn
when read.

## 6. VM controls and troubleshooting

~~~bash
blackburn status --json
blackburn doctor --json
blackburn vm gpus
blackburn vm qmp status
blackburn vm qmp powerdown
blackburn vm qmp screendump /tmp/guest.ppm
blackburn vm qmp send-key --hold-ms=100 esc
~~~

QMP controls require a running configured VM. blackburn vm qmp screendump writes
a QEMU guest screenshot; blackburn sim shot PATH captures the leased iOS
Simulator. blackburn down --timeout=120s requests a graceful VM shutdown.
Inspect guest Xcode and simulator state through the configured SSH host:

~~~bash
ssh blackburn 'sw_vers; uname -m; xcodebuild -version'
ssh blackburn 'xcrun simctl list runtimes; xcrun simctl list devices'
ssh blackburn '~/.blackburn/blackburn-guest prewarm'
~~~

blackburn vm qmp send-key accepts QEMU key names and an optional --hold-ms
from 0 through 60000. The default hold is 100 ms.

## 7. Configuration and references

The default configuration is ~/.config/blackburn/config.toml. Its main VM
settings are runtime (host or container), vm_name, and absolute data_dir.
The literal environment file defaults to ~/.config/blackburn/env; see the CLI
reference for recognized BLACKBURN_* settings and precedence.

Read the [native engine architecture](NATIVE_VM_ENGINE_ARCHITECTURE.md),
[CLI reference](BLACKBURN_CLI.md), [xcross guide](BLACKBURN_XCROSS_GUIDE.md),
[laptop optimization and packaging guide](BLACKBURN_LAPTOP_OPTIMIZATION_AND_PACKAGING.md),
[LICENSE](../LICENSE), and [third-party license notices](../THIRD_PARTY_LICENSES.md).
