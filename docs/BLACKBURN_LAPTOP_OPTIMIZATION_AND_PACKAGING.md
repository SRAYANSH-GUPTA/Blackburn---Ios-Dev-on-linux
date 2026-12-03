# Blackburn Laptop Optimization and Appliance Packaging

This guide covers native VM sizing, supported Linux graphics, VM data locations,
legacy migration, and portable appliance transfer. The
[native engine architecture](NATIVE_VM_ENGINE_ARCHITECTURE.md) and
[CLI reference](BLACKBURN_CLI.md) describe the runtime and command flags.

## Host requirements and graphics

Blackburn requires x86_64 Linux, KVM API access, Linux kernel 7.2 or later,
/dev/udmabuf access, and a supported Vulkan device. The host probe recognizes
Intel PCI vendor 0x8086, AMD 0x1002, and NVIDIA 0x10de. blackburn doctor
requires Vulkan driver ANV, RADV, or NVIDIA. PCI recognition alone does not
establish that a specific driver or GPU is compatible.

| GPU vendor | Vulkan driver |
| --- | --- |
| Intel 0x8086 | Mesa ANV |
| AMD 0x1002 | Mesa RADV |
| NVIDIA 0x10de | NVIDIA Vulkan |

The host must grant the invoking user read/write access to /dev/kvm,
/dev/udmabuf, and the selected render node. blackburn init validates the
host and records detected hardware. It does not install system packages, change
kernel policy, or modify device permissions.

## Runtime and paths

The default runtime is host: QEMU runs directly on Linux with no container
overhead. Set runtime = "container" to use the optional slim container built
from runtime/container/Dockerfile; the configured container engine must be
available.

The default config is ~/.config/blackburn/config.toml. The default data root is
~/.local/share/blackburn; XDG_DATA_HOME or the data_dir setting can change it.
With default paths, a VM is stored at
~/.local/share/blackburn/reims/vms/<name>. Runtime binaries and source/build
artifacts are also stored below the Blackburn data root.

Useful configuration keys:

| Key | Meaning |
| --- | --- |
| runtime | host or container |
| vm_name | Selected local VM name |
| data_dir | Absolute data root |
| cpu_set | Optional Linux CPU affinity list |
| shader_cache_max_size | Empty or 2G |

## Hardware sizing

blackburn init probes online and allowed CPUs, memory, PCI display devices,
Vulkan, KVM, and power state. It uses Linux hybrid-core information when
available, stores the selected CPU list in cpu_set, and caps local VM vCPUs at
eight. If P-core identity is unavailable, it leaves CPU affinity to the
scheduler. It does not change host governors or power settings.

Detected guest memory follows installed RAM tiers, then leaves at least the
larger of 4 GiB or 25% of host RAM, plus 2 GiB runtime headroom. A guest default
below 4 GiB is rejected. Cold startup separately checks available memory against
the selected guest allocation plus 2 GiB. blackburn init --auto applies the
detected values without prompting; blackburn init asks before writing them.
Existing local profile allocations may be replaced, while remote endpoint and
default mode settings are retained.

## Build and create

blackburn vm build fetches pinned external upstream sources for Reims vGPU,
QEMU, and reims-util, and builds them locally. metal2vulkan is pinned through
the Reims source dependency. The code does not vendor these upstream projects.
For container runtime use, the build also creates the image from
runtime/container/Dockerfile.

~~~bash
blackburn init --auto
blackburn vm build
blackburn vm next
blackburn vm create --name=mac
blackburn vm ssh-bootstrap
~~~

Guest macOS, Xcode, simulator runtimes, and SSH authorization must be provisioned
separately. The engine does not package Apple's operating system or Xcode.

## Appliance transfer

~~~bash
blackburn down --timeout=180s
blackburn appliance export --output=/fast-storage/blackburn.appliance.zst
sha256sum /fast-storage/blackburn.appliance.zst
blackburn appliance import /downloads/blackburn.appliance.zst
blackburn doctor --json
blackburn up --mode=headless
~~~

Export requests graceful shutdown and refuses unsafe running states it cannot
manage. It leaves the VM stopped. Import verifies the package, stages the files,
and requires a stopped recipient VM. --force retains an existing VM as a
backup; it does not force-stop a running VM. Keep a verified copy of the previous
VM until the imported guest boots and passes simulator checks. Archive hashes
check file integrity, not the identity of the distributor.

Appliances contain VM files and configuration, not the native QEMU/runtime build.
Build the runtime on the recipient host or transfer it through a separately
managed installation process. Run onboarding on each recipient so CPU affinity,
memory, and Vulkan device settings match that laptop.

## Legacy data migration

For a VM created by the previous provider, use the migration command rather than
copying files by hand. Stop the old VM first:

~~~bash
blackburn vm migrate --dry-run
blackburn vm migrate
~~~

The default source is the legacy per-user data root; the destination defaults to
Blackburn's current data root. Use --source=DIR and --destination=DIR for custom
paths, --copy to retain the original data, and --force to retain a conflicting
destination as a backup. Migration updates VM configuration and registration,
prepares the Host blackburn SSH alias, and normalizes a legacy provider value to
blackburn. It does not copy the old provider's tool binaries.

## Release qualification

Hardware fixture coverage is not a laptop performance benchmark. Before declaring
a host qualified, record its CPU, kernel, Vulkan driver, GPU, memory, VM runtime,
guest macOS/Xcode/runtime versions, simulator launch, and repeated workload
measurements. Keep performance claims tied to the tested hardware and runtime
versions.
