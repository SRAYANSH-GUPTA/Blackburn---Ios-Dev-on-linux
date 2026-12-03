# Blackburn xcross Simulator Guide

This guide uses Blackburn's native VM engine. See the
[native engine architecture](NATIVE_VM_ENGINE_ARCHITECTURE.md) for runtime design and
the [CLI reference](BLACKBURN_CLI.md) for complete flags and configuration.

## Build and create the VM

~~~bash
blackburn init --auto
blackburn vm build
blackburn vm next
blackburn vm create --name=mac
blackburn vm ssh-bootstrap
~~~

<code>blackburn vm build</code> fetches pinned <code>reims-vgpu</code>, <code>qemu-reims-vgpu</code>, and
<code>reims-util</code> sources and builds them locally; <code>metal2vulkan</code> is pinned by the
upstream Reims dependency. These projects are external build inputs, not vendored
source. Use <code>blackburn vm build --container-image</code> to also build the optional image
from <code>runtime/container/Dockerfile</code>.

<code>blackburn vm create</code> creates the local VM using the active local profile.
Complete macOS installation, guest account and SSH setup, Xcode installation, and
iOS Simulator runtime installation in the guest. The engine does not download or
include Apple's operating system or developer tools.

The standard Linux host runtime is <code>runtime = "host"</code> and runs without Docker.
Set <code>runtime = "container"</code> in Blackburn config to run the VM inside the optional
slim container. The VM data root defaults to <code>~/.local/share/blackburn</code>; the guest
VM directory is <code>~/.local/share/blackburn/reims/vms/&lt;name&gt;</code>.

## Start and prepare the guest

~~~bash
blackburn doctor --json
blackburn up --mode=studio
blackburn vm gpus
ssh blackburn 'sw_vers && xcrun simctl list runtimes'
ssh blackburn '~/.blackburn/blackburn-guest prewarm'
~~~

<code>blackburn up</code> manages VM startup, guest readiness, and the Metal prewarm check.
Use <code>--mode=headless</code> for automation without Native Wayland presentation.
<code>blackburn init</code> requires x86_64 Linux, KVM, Linux kernel 7.2 or later,
<code>/dev/udmabuf</code>, and a supported Vulkan path: Intel ANV (<code>0x8086</code>), AMD RADV
(<code>0x1002</code>), or NVIDIA Vulkan (<code>0x10de</code>).

## Install the compilation SDK

The guest must have Xcode installed. The wrapper accepts a local Xcode archive or
app and can copy the installed Xcode app from <code>Host blackburn</code> over SSH:

~~~bash
scripts/blackburn-sim.sh extract-sdk /path/to/Xcode.xip
scripts/blackburn-sim.sh extract-sdk /path/to/Xcode.app
scripts/blackburn-sim.sh extract-sdk
~~~

The no-argument form copies <code>/Applications/Xcode.app</code> from the configured guest
before installing the SDK for Linux xcross. Simulator runtime installation stays
in the macOS guest.

## Build, run, and hot reload

On an x86_64 Linux host, the bundled xcross launcher defaults to the x86_64
Simulator architecture. The host alias is <code>blackburn</code>; set it explicitly for
direct xcross use:

~~~bash
export XCROSS_SIMULATOR_ARCH=x86_64
export XCROSS_SIMULATOR_HOST=blackburn
cd /path/to/flutter-app
xcross flutter build --target-platform simulator --debug
~~~

The helper script offers the same build and interactive run:

~~~bash
scripts/blackburn-sim.sh build-sim
scripts/blackburn-sim.sh run-sim
~~~

<code>run-sim</code> leases a device with <code>blackburn sim up</code>, passes its UDID to xcross, and
keeps the xcross Flutter run process attached for hot reload and restart. The
app bundle is built on Linux and installed/launched by the guest simulator.
<code>blackburn sim status</code>, <code>blackburn sim shot PATH</code>, and <code>blackburn sim down</code>
inspect, capture, and release the leased simulator.

For a remote Mac configured under another SSH alias, set
<code>XCROSS_SIMULATOR_HOST</code> to that alias and set <code>XCROSS_SIMULATOR_ARCH</code> to the
simulator architecture supported by that host. Do not change the default host
when using the local Blackburn VM.

## Migrating a legacy VM

Migration is only needed for data from a legacy setup. Preview before transferring:

~~~bash
blackburn vm migrate --dry-run
blackburn vm migrate
~~~

The migration requires stopped VMs. It moves data by default; <code>--copy</code> keeps the
source, and <code>--force</code> retains a conflicting destination as a backup. Legacy
<code>provider = "macbox"</code> config values and saved session providers normalize to
<code>blackburn</code> when read.
