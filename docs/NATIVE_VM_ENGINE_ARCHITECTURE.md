# Native VM engine architecture — clean-room upstream research

Research snapshot: 2026-12-02 21:17 UTC (2026-12-03 in Asia/Kolkata). This is a source audit, not a build, boot, migration, or performance certification. Only public upstream checkouts were examined. The local repository's `macbox/` directory was neither read nor inspected. This report is the only repository file written.

## 1. Source identity and reproducibility

| Component | Exact audited or pinned commit | Evidence |
| --- | --- | --- |
| steelbrain/reims-vgpu, latest observed `HEAD` / master | `b5eaebe8eedd0d99e8163e55658d062040353937` | Final `git ls-remote … HEAD`, shallow fetch of master, `git rev-parse HEAD` |
| vendor/qemu, steelbrain/qemu-reims-vgpu | `21e663657d8eb188de0ae295ab90ea9422db52e5` | `git ls-tree HEAD vendor/qemu` (gitlink mode 160000); fetched and inspected this commit |
| QEMU repository's independent latest HEAD | `e9fa1f66f0d47c74b6766e1b8b87ad7c2a9394d5` | `git ls-remote https://github.com/steelbrain/qemu-reims-vgpu HEAD`; **not** the audited gitlink |
| metal2vulkan and metal2vulkan-runtime, workspace pins | `d122da6ae3bb01419d2c1fb21cc92ddf55cdd5a2` | Root `Cargo.toml`, both git dependencies; fetched and inspected this commit |
| metal2vulkan independent latest HEAD | `9a89d5e25ca6878edfdf26e7c8c771fc21e57e5d` | `git ls-remote https://github.com/steelbrain/metal2vulkan HEAD`; not substituted for the workspace pin |
| reims-util pin and independent latest HEAD | `7867384c0ab703b4c6aae36cbbb1a35fcffc8321` | `crates/reims-ctl/src/reims_util.rs::{REPO,REV}` and `git ls-remote https://github.com/steelbrain/reims-util HEAD` agree |

The initial shallow clone landed on `5c2ba166a82f6d295c00213339b8c8ef9fb28ddd`. Master moved during the audit. The checkout was refreshed to the final SHA above; its delta affected `crates/reims-vgpu/src/graphics/decode/{surface_cache,surface_shapes}.rs` and `docs/conventions.md`, not the CLI, window, dependency pins, or installer investigated here. “Latest” means observed at this snapshot, not a moving dependency promise.

`.gitmodules` names path `vendor/qemu`, URL `https://github.com/steelbrain/qemu-reims-vgpu`, and tracking branch `steelbrain/reims-vgpu-rebase-2`. The **gitlink SHA**, not that branch's current tip or the QEMU repository's HEAD, controls a reproducible build. No recursive QEMU submodule initialization was needed for this inspection.

Immutable upstream roots: [reims-vgpu audited tree](https://github.com/steelbrain/reims-vgpu/tree/b5eaebe8eedd0d99e8163e55658d062040353937), [QEMU pinned tree](https://github.com/steelbrain/qemu-reims-vgpu/tree/21e663657d8eb188de0ae295ab90ea9422db52e5), [metal2vulkan pinned tree](https://github.com/steelbrain/metal2vulkan/tree/d122da6ae3bb01419d2c1fb21cc92ddf55cdd5a2).

## 2. Architectural conclusion

The current accelerated path is `reims-graphics-pci` (PCI **1234:5247**), reims-vgpu's own guest driver and Metal bundle, a statically linked Rust host library, and metal2vulkan's Vulkan runtime. It is no longer the old `apple-gfx` device running ported Apple paravirtual GPU drivers. Linux presentation is SDL3 inside the library; QEMU itself uses `-display none` for this path. QEMU's GTK display is used for `vmware-svga`, which has no GPU acceleration.

Three integration consequences follow directly from the sources:

1. `reims-ctl start` does **not** require a functioning systemd user manager. It selects a plain detached launch and warns when one is absent.
2. Existing upstream close confirmation prevents accidental unconfirmed power-off, but it does **not** implement detach. Confirmed Turn Off still powers QEMU off.
3. `start --headless` creates no native library window. The upstream terminal `view` attaches to such a VM without stopping it; native SDL reattachment is a different capability and needs the patch described below.

Sources: [`qemu.rs`](https://github.com/steelbrain/reims-vgpu/blob/b5eaebe8eedd0d99e8163e55658d062040353937/crates/reims-ctl/src/qemu.rs), [`reims-graphics-pci.c`](https://github.com/steelbrain/qemu-reims-vgpu/blob/21e663657d8eb188de0ae295ab90ea9422db52e5/hw/display/reims-graphics-pci.c), [`sdl.rs`](https://github.com/steelbrain/reims-vgpu/blob/b5eaebe8eedd0d99e8163e55658d062040353937/crates/reims-vgpu-window/src/sdl.rs).

## 3. Exact CLI surface and output contracts

`crates/reims-ctl/src/cli.rs::{Cli,Cmd,CreateArgs,SetArgs,DownloadsCmd}` is the authority. No command opens the interactive TUI unless no subcommand is supplied or `tui` is selected. Value options accept `--name value` or `--name=value`. The optional Boolean values below accept a bare flag as `true` and explicit `true`/`false`; this is distinct from simple presence-only flags.

### Public commands

| Command | Positional arguments and flags |
| --- | --- |
| `list` | `--json` |
| `create` | Optional positional `NAME` or `--name NAME`; complete options below |
| `delete NAME` | `--keep-files`, `--yes` / `-y` |
| `start NAME` | `--headless` (this start only, not persisted) |
| `stop NAME` | `--force`, `--timeout SECONDS`; 0 waits indefinitely; default VM timeout is 90 seconds |
| `resume NAME` | No additional flags; resumes disk-full-paused QEMU |
| `show NAME` | No `--json`; human-readable settings/state |
| `set NAME` | Complete options below; applies at next start, with OpenCore renewal as required |
| `view NAME` | `--fps N` (default 15), `--protocol kitty\|iterm\|sixel\|blocks`; first display only; Ctrl-] disconnects and leaves VM running |
| `command NAME` | `--output PATH` / `-o PATH`; prints a POSIX shell script, or writes it mode 0755 |
| `insert NAME PATH` | Installer image; DMG converted to raw in VM directory |
| `eject NAME` | Removes installer setting; a running VM drops it at its next start |
| `update-opencore NAME` | `--boot-selection [true\|false]`; bare flag means true; VM must be stopped |
| `gpus` | No `--json` |
| `usb [NAME]` | Repeatable `--add DEVICE`, `--remove DEVICE`; Linux; running VM hotplug supported |
| `disks [NAME]` | Repeatable `--add DISK`, `--remove DISK`; Linux whole-disk passthrough |
| `downloads` | No action lists downloads; `downloads delete NAME... [--yes\|-y]` |
| `logs NAME` | `--lines N` / `-n N` (default 40), `--serial` |
| `report NAME` | Creates report ZIP in Downloads; no JSON CLI result |
| `update` | `--channel stable\|development`; stable maps to master, development to development branch |
| `doctor` | Host/install diagnostics; no `--json` |
| `tui` | Interactive UI |

**There is no public `migrate` subcommand.** `migrate.rs` is run automatically. There are also no upstream `detach`, `attach`, `view set`, or native `hide`/`show` subcommands.

Hidden commands are `__vulkan-probe` and `__record-install --repo PATH [--qemu PATH] [--commit STRING] [--shell PATH]`; commit defaults to the empty string. Standard Clap `--help`/`-h` and `--version`/`-V` apply. Version includes package version and a build commit stamp (with `-dirty` where applicable).

### `create` options

`--name`, `--dir`, `--cpus`, `--memory` (size such as `8G`), `--disk-size` (such as `128G`), `--disk`, `--disk-mode` (default `copy`, choices interpreted as `copy` or `in-place`), `--macos VERSION`, `--offline`, `--installer PATH`, `--ipsw latest|PATH`, `--opencore PATH`, `--mac`, `--graphics reims-vgpu|vmware-svga`, `--displays N` (1–4), `--resolution WIDTHxHEIGHT`, `--borderless [BOOL]`, `--gpu`, `--logs [BOOL]`, `--audio [BOOL]`, `--network [BOOL]`, `--ssh-port PORT` (0 means none), `--start`.

`--disk` conflicts with `--disk-size`; `--macos` conflicts with `--installer`; `--offline` requires `--macos`; `--ipsw` conflicts with `--macos`, `--installer`, `--disk`, and `--opencore`. `--disk-mode copy` uses reflink when possible, otherwise a full copy. `--opencore` expects OVMF_CODE.fd and OVMF_VARS.fd beside the supplied image.

### `set` options

`--cpus`, `--memory`, `--graphics reims-vgpu|vmware-svga`, `--displays N`, `--disk-controller ahci|nvme|virtio`, `--resolution`, `--borderless [BOOL]`, `--capture [BOOL]`, `--gpu`, `--logs [BOOL]`, `--log-level FILTER`, `--audio [BOOL]`, `--audio-backend auto|pipewire|pa|alsa|none`, `--network [BOOL]`, `--ssh-port PORT`, `--mac`, `--stop-timeout SECONDS`, `--extra-args SHELL_QUOTED_STRING`, repeatable `--env KEY=VALUE`. Empty `--extra-args` clears the list. `--env KEY=` removes a variable, rather than persisting an empty value. Environment names must be letters/digits/underscore, not start with a digit.

The graphics CLI accepts `reims-vgpu` or `vmware-svga`; the legacy `apple-gfx` spelling is a **serde alias for existing configuration**, not an advertised CLI choice.

### JSON contracts

Only `list --json` is a public structured VM output mode. `cli.rs::list` constructs a pretty-printed JSON **array**, including broken registry entries:

```typescript
type VmList = Array<{
  name: string;
  dir: string;
  state: "running" | "paused" | "stopped" | "broken";
  pid: number | null;
  why?: string;
  headless?: true;
}>;
```

`name`, `dir`, `state`, and `pid` are always present. `why` is omitted when absent; it explains disk-full pauses or a known stop reason. `headless` is emitted only for a running, non-paused VM detected as started headless. It is absent, not `false`, otherwise (including paused). Example shape, not captured runtime evidence:

```json
[
  {"name":"mac","dir":"/vms/mac","state":"running","pid":1234,"headless":true},
  {"name":"old","dir":"/vms/old","state":"stopped","pid":null}
]
```

`show`, `gpus`, `doctor`, `start`, `stop`, and the other public commands do not gain JSON by adding `--json`. Migration messages go to stderr so `list --json` remains parseable. `start` returns text such as `NAME: running, pid N`, optional window status, progress, and warnings. Do not invent a JSON status API from Rust internal structs.

Separate internal protocols:

- `qmp.rs::Qmp::connect` validates a `{"QMP":...}` greeting, then sends `{"execute":"qmp_capabilities"}`. `execute` sends `{"execute":COMMAND,"arguments":VALUE}` (arguments omitted if none), returns the JSON value under `return`, skips unsolicited events, and reports `error.desc`. QMP is newline-delimited JSON, not the CLI list schema. The socket serves one active client at a time; use short connections so another manager or `view` can connect.
- `reims_util.rs::Event` consumes line-delimited events tagged by `event`: `step {message:string}`, `progress {done:u64,total:u64|null}` (total optional), `note {message:string}`, `done {result:any}`, `error {message:string}`. `reims-util --json …` is an internal helper interface, not a `reims-ctl --json` global mode. Installer result readers are `OnlineResult {title,image}`, `OfflineResult {installer:{version},image}`; installer listing reads `Version {name,slug}`.
- Hidden `__vulkan-probe` calls `gpu.rs::probe_main` and emits **one JSON object per GPU per line**, not an array. `GpuInfo` serializes all fields: `{name:string,vendor_id:u32,device_id:u32,kind:string,driver_file:string,shares_driver:bool,shares_ids:bool,driver_id:u32,past_manifest:bool,driver_version:u32,driver_name:string,driver_info:string}`. `kind` is `discrete`, `integrated`, `virtual`, `cpu`, or `other`. Raw probe records use an empty `driver_file`, false sharing/past-manifest flags; the parent probe logic annotates/merges them. Unsupported driver detail reads use ID 0 and empty text. This is an internal GPU discovery protocol, not `gpus --json`.
- `Install` and `Registry` are serde TOML storage models, not published JSON endpoints.

Source: [`cli.rs`](https://github.com/steelbrain/reims-vgpu/blob/b5eaebe8eedd0d99e8163e55658d062040353937/crates/reims-ctl/src/cli.rs), [`qmp.rs`](https://github.com/steelbrain/reims-vgpu/blob/b5eaebe8eedd0d99e8163e55658d062040353937/crates/reims-ctl/src/qmp.rs), [`reims_util.rs`](https://github.com/steelbrain/reims-vgpu/blob/b5eaebe8eedd0d99e8163e55658d062040353937/crates/reims-ctl/src/reims_util.rs).

## 4. Linux launch, systemd, and container execution

### What `start` actually does

`cli.rs::main` runs automatic migrations, opens the registered VM, calls `runtime::prepare` (pending migrations, driver/OpenCore renewal and related preparation), emits warnings, then calls `runtime::start`.

`runtime.rs::{UserManager::current,launch,launched,start}` implements the following decision:

| Linux condition | Launch |
| --- | --- |
| `systemd-run --version` succeeds and `systemctl --user show --property=Version --value` answers, and caller is inside `/user@UID.service/` or manager lingers | `Launch::Scope("reims-ctl-NAME.scope")` |
| No answering user manager | `Launch::Plain(Some("no systemd user manager answers"))` |
| Manager answers, but caller is outside it and `loginctl show-user UID --property=Linger --value` is not `yes` | Plain launch with logout-lifetime warning |

The scope wrapper is exactly:

```sh
systemd-run --user --scope --quiet --collect \
  --unit=reims-ctl-NAME.scope \
  "--description=reims-ctl: NAME's QEMU" -- QEMU ARGUMENTS...
```

`launched` preserves generated environment and unset variables. Scope separation is for CPU scheduling fairness beside builds. It is not a VM prerequisite. A regular Docker container without user systemd takes the plain path; absence of systemd alone does not fail `start`. If a manager passes the probes but the actual scope invocation fails, `start` does not implement an unconditional second plain-launch retry: it observes launch failure through its startup handling/logs.

`start` rejects duplicate VM or disk use, checks files/config/host, resolves GPU, generates invocation, prepares runtime state, logs the command, sets working directory to the VM directory, and uses `os::spawn_detached`. It waits for the PID and answering QMP (startup deadline 60 s). Keeping the container alive remains the container supervisor's responsibility: a detached child cannot outlive container termination.

**Current host requirement:** `runtime.rs::MIN_LINUX = (7,2)`; `preflight_on` rejects older Linux for the reims GPU. QEMU also checks it. The source explains a pre-7.2 udmabuf/large-page mapping issue. `/dev/udmabuf` is needed for **all** Linux GPUs, not just AMD. A container shares the host kernel; a newer container image cannot satisfy an older host kernel. Expose required device access, Vulkan ICDs/libraries, and desktop sockets for a native window. These are source-derived requirements, not tested Docker recipes.

### What `command` does, and when to use it

`Cmd::Command` calls `runtime::invocation_for_print` → `qemu::invocation` → `Invocation::shell_script`. It prints `#!/bin/sh`, comments, explicit `unset` statements, quoted `export` statements, then **`exec` QEMU** with its arguments. It prints no systemd wrapper and does not launch anything. `--output` writes mode 0755. It does not reproduce the complete `start` preflight, driver renewal, stale socket/PID cleanup, run-log setup, or readiness wait. `invocation_for_print` even falls back to a printable context if normal context discovery fails; a printable script is not readiness proof.

For a supervised container, generate in the container's actual mount/path environment and execute the reviewed script as the long-lived process:

```sh
reims-ctl command mac --output /run/reims-launch.sh
# In the VM directory, after configuration/driver preparation and stale-state handling:
exec /run/reims-launch.sh
```

The script inherits its working directory; it does not emit `cd`. Paths printed for a host install do not automatically exist in a container. Normal `start --headless` is also usable without systemd if the container deliberately stays alive, but its detached semantics differ from a foreground PID-1/supervisor arrangement.

`command` has **no `--headless` flag**. Set persistent `[extra_env] REIMS_VGPU_WINDOW = "0"` for an upstream generated headless command. The generator removes an inherited `REIMS_VGPU_WINDOW` by default; simply exporting it in the caller is insufficient unless preserved through VM `extra_env`. `start --headless` overrides that VM environment to `0` for its own launch. A native detachable window instead needs window creation enabled, as section 7 specifies.

### Storage, PID, QMP and logs

`paths.rs` and `vm.rs` define:

| Purpose | Default / override |
| --- | --- |
| Registry | `$XDG_CONFIG_HOME/reims-ctl/vms.toml`, default `~/.config/reims-ctl/vms.toml`; registry has `[[vm]]` entries `{name,dir}` |
| Data | `$XDG_DATA_HOME/reims-ctl`, default `~/.local/share/reims-ctl` |
| VM directory | data directory `vms/NAME`, or `create --dir` |
| Config/data overrides | `REIMS_CTL_CONFIG_DIR`, `REIMS_CTL_DATA_DIR` |
| Cache | `$XDG_CACHE_HOME/reims-ctl`, default `~/.cache/reims-ctl` |
| Install record | data `install.toml`; old config `install.toml` is a fallback |
| PID / logs | VM `qemu.pid`, `logs/qemu.log`, `logs/serial.log` |
| QMP | VM `qmp.sock` if full path <100 bytes; otherwise runtime `NAME.qmp`, then 16-hex-digit FNV-1a name hash plus `.qmp`, then short runtime fallback |
| Runtime fallback | `$XDG_RUNTIME_DIR/reims-ctl`; else `$TMPDIR/reims-ctl-UID` (default `/tmp`); final short fallback `/tmp/reims-ctl-UID` |

XDG values are used when absolute. Keep registry paths, PID namespace, QMP path, and mounted data consistent between commands; a host and container are not interchangeable managers merely because they see the same disk file.

`logs.rs::bundle` writes ZIP entries `system.txt`, `vulkaninfo.txt`, `vm.toml`, `launch.sh`, `state.txt`, and `logs/…`. Logs are capped at 64 MiB each; vulkaninfo has a 30 s limit. For a running VM, it requests `/machine/peripheral/gfx` QOM property `x-write-counts=true` twice 10 s apart, producing pacing evidence. This is diagnostics, not a structured live VM control API.

Sources: [`runtime.rs`](https://github.com/steelbrain/reims-vgpu/blob/b5eaebe8eedd0d99e8163e55658d062040353937/crates/reims-ctl/src/runtime.rs), [`paths.rs`](https://github.com/steelbrain/reims-vgpu/blob/b5eaebe8eedd0d99e8163e55658d062040353937/crates/reims-ctl/src/paths.rs), [`logs.rs`](https://github.com/steelbrain/reims-vgpu/blob/b5eaebe8eedd0d99e8163e55658d062040353937/crates/reims-ctl/src/logs.rs).

## 5. Build and installation pipeline

`rust-toolchain.toml`: **`nightly-2026-11-03`**, components rustfmt and clippy, targets `aarch64-apple-darwin`, `x86_64-unknown-linux-gnu`, `x86_64-apple-darwin`, `x86_64-pc-windows-gnullvm`. Workspace stable API/MSRV floor is `rust-version = "1.98.1"`; this is distinct from the selected nightly compiler.

`scripts/install-ctl.sh [--yes] [--update] [--skip-qemu]` provisions dependencies using the supported host package manager and Rust through rustup as needed. It fetches the pinned QEMU submodule without its submodules. Linked worktrees with an empty vendor/qemu are deliberately refused rather than rewriting shared submodule worktree metadata. `--skip-qemu` requires an existing installed QEMU and retains it, with stale/missing-component warnings.

The normal Linux x86-64 path:

1. Run `CARGO_TARGET_DIR="$TARGET" cargo xtask dist --platform vulkan`. `TARGET` is `CARGO_TARGET_DIR` if provided, otherwise checkout `target`.
2. `xtask/src/dist.rs::{cmd_dist,parse_args,c_api_args,helper_args,layout}` builds release by default, accepts `--platform vulkan`, `--profile dev|release|checked`, `--release`, `--out DIR`. Vulkan is the only platform. Output defaults to `target/dist-vulkan`.
3. Output: `lib/libreims_vgpu.a`, Linux `lib/libreims_vgpu.so`, `include/reims_vgpu.h`, `lib/pkgconfig/reims-vgpu.pc`, `bin/reims-vgpu-compile`, plus `share/doc/reims-vgpu/{LICENSE,LICENSES/*.txt}`. `reims-vgpu.pc` is relocatable (`prefix=${pcfiledir}/../..`), advertises `-lreims_vgpu` and static native dependencies.
4. `xtask/src/dist/linux.rs` builds `reims-vgpu-c`; the archive contains Rust and SDL3. It relocatably links/localizes symbols so only the C `rvg_*` API is globally exposed, avoiding conflicts with a host SDL. It applies `crates/reims-vgpu-c/link-order.txt`. QEMU links this **static archive** through pkg-config; replacing only a `.so` will not patch an installed QEMU.
5. The library's metallibs come from committed `crates/reims-vgpu-vulkan/metallibs`, or `RVG_METALLIB_DIR`; regenerating them is a Mac-side `cargo xtask metallibs DIR` operation, not needed for the ordinary Linux build.
6. Configure/build QEMU under cache `qemu-build-linux-x86_64`, using `PKG_CONFIG_PATH=$DIST/lib/pkgconfig` and the exact explicit flags below. Changing the QEMU source SHA clears its build directory. Source/options/pkg-config changes or failed dry-run trigger reconfiguration.

```text
--prefix=/reims-ctl-qemu
--target-list=x86_64-softmmu,aarch64-softmmu
--enable-kvm
--disable-sdl
--enable-gtk
--enable-slirp
--enable-libusb
--enable-spice
--enable-gnutls
--enable-reims-vgpu
--disable-docs
--disable-tests
--disable-werror
```

QEMU SDL is explicitly **disabled**; library SDL3 remains present. These are the installer's explicit flags, not a claim that configure has no other defaults. `meson.build` uses static `dependency('reims-vgpu', method:'pkg-config', static:true, …)`; `hw/display/meson.build` adds the reims graphics transport.

7. `ninja -C "$BUILD"`, then `DESTDIR="$STAGE" ninja -C "$BUILD" install` into cache `qemu-stage/reims-ctl-qemu`. Copy the dist stage helper beside QEMU in `bin/`. Check each system binary's `-device help` for `"reims-graphics-pci"`.
8. Move the complete staged prefix to data `qemu/YYYYMMDD-HHMMSS-<short-reims-commit>`, atomically redirect Unix `qemu/current` with `ln -sfn "$ID" …`. Keep three newest builds and any builds whose executables are still running. QEMU data/firmware is kept in the same relocatable prefix, not just copied as a standalone executable.
9. Install `reims-ctl` with cache `ctl-target` and `cargo install --locked --force --quiet --path crates/reims-ctl`; default binary destination `~/.cargo/bin` (Cargo install-root settings can change it). The script also installs `reims-restore` for its arm64 workflow and records the installation through `__record-install`.
10. `reims_util.rs::install` runs `cargo install --locked --quiet --git https://github.com/steelbrain/reims-util --rev 7867384c0ab703b4c6aae36cbbb1a35fcffc8321 reims-util`. It uses an emptied cache `util-target` and deletes it afterward. The helper is installed alongside the usual Cargo binaries; an already-current installation is retained. Binary lookup is `REIMS_CTL_UTIL`, then beside reims-ctl, then PATH.

`reims-vgpu-compile` is mandatory beside the host executable for kernels past the runtime's stage bound; implementation is `crates/reims-vgpu-vulkan/src/rt_platform/stage.rs`. Omitting it can reject heavy GPU programs even if a desktop initially renders.

`install.rs::Install` records `repo`, `commit`, `qemu`, `installed_at`, optional `shell`. `install.rs::{qemu_binary,qemu_img}` uses `REIMS_CTL_QEMU` when supplied (qemu-img beside that binary), otherwise data `qemu/current/bin/qemu-system-{x86_64,aarch64}`. Embedded guest kexts and ROM belong to the reims-ctl build; the host GPU library belongs to QEMU's build. Keep these aligned.

Sources: [`install-ctl.sh`](https://github.com/steelbrain/reims-vgpu/blob/b5eaebe8eedd0d99e8163e55658d062040353937/scripts/install-ctl.sh), [`xtask/src/dist.rs`](https://github.com/steelbrain/reims-vgpu/blob/b5eaebe8eedd0d99e8163e55658d062040353937/xtask/src/dist.rs), [`xtask/src/dist/linux.rs`](https://github.com/steelbrain/reims-vgpu/blob/b5eaebe8eedd0d99e8163e55658d062040353937/xtask/src/dist/linux.rs), [`install.rs`](https://github.com/steelbrain/reims-vgpu/blob/b5eaebe8eedd0d99e8163e55658d062040353937/crates/reims-ctl/src/install.rs).

## 6. Window ownership, close callbacks, and current hide/show mechanics

### The exact close path

| Source path | Symbols / responsibility |
| --- | --- |
| `crates/reims-vgpu-window/src/close.rs` | `Asks::{request,answered}`, `Step::{Nothing,Ask,Tell}`, `Answer::{TurnOff,Cancel,Unshown}`, thread-local `ASKS`, `request`, `answered`; one confirmation at a time; Cancel is default; a dialog that cannot show never powers off |
| `crates/reims-vgpu-window/src/env.rs` | `Settings`, `settings`, `parse`, `parse_impl`, `parse_capture`; `OnceLock` snapshot of borderless/screens/window implementation/capture settings |
| `crates/reims-vgpu-window/src/sdl.rs` | Shared SDL modules and `os` platform re-export; Linux/Windows SDL UI and render thread ownership; macOS SDL shares the main-thread AppKit application |
| `crates/reims-vgpu-window/src/sdl/shell.rs` | `Shell::event`, `Shell::close_requested`, `Closing`, `close_asked`, `let_go_for_close`, `answered`, `quit_asked`, `open`, `close`, `released`, `destroy`, `shows`, `batch_over` |
| `crates/reims-vgpu-window/src/native/sdl_thread/ui.rs` | Library `reims-vgpu.ui` thread, `post`, `run`, `run_jobs`, `dispatch`; SDL initialization and events; `WAIT_MS = 1000`; SDL hint `SDL_QUIT_ON_LAST_WINDOW_CLOSE = "0"` |
| `crates/reims-vgpu-window/src/native/sdl_thread/sdl.rs` | `open`, `Input::close_requested`, `input_event`, `ask`, question overlay/message-box fallback, `close`; all native SDL calls on UI thread |
| `crates/reims-vgpu-window/src/native/sdl_thread/input.rs` | `Input` holds/queued events, release and capture semantics, `ToHost`; a close releases guest keys/buttons and capture, not merely host focus |
| `crates/reims-vgpu-window/src/native/sdl_thread/question.rs` | `Question` and its key/click/layout state for the Linux confirmation drawn over the guest image; no live detach protocol |
| `crates/reims-vgpu-window/src/native/sdl_thread/render.rs` | `Surface::set_visible`, `Surface::close`; per-window `reims-vgpu.window` render thread sleeps when invisible, redraws on becoming visible, tears presenter down on close |
| `crates/reims-vgpu-c/src/window.rs` | `RvgWindowCloseFn`, `RvgWindowCallbacks.close`, `RvgWindowConfig`, `window_callbacks`; bridges callback lifetime/thread contract to Rust closures |
| `crates/reims-vgpu-c/src/graphics.rs` | `RvgGraphicsDeviceConfig.window`, `display_windows`, headless mode fields, `rvg_graphics_device_create`, release lifecycle; NULL window means no native window |
| QEMU `hw/display/reims-graphics-pci.c` | `reims_graphics_window_wanted`, `reims_graphics_window_close_cb`, `reims_graphics_event_push`, `reims_graphics_event_bh`; queues window input into a BQL-side bottom half |

The path is:

```text
SDL_EVENT_WINDOW_CLOSE_REQUESTED
  → Shell::close_requested
  → close_asked → let_go_for_close
  → close::request(host_hears)
  → Step::Ask → OS question (Linux overlay, with SDL message-box fallback)
  → TurnOff → shell::answered → Closing::tell_host
  → WindowCallbacks.close → C RvgWindowCallbacks.close
  → reims_graphics_window_close_cb
  → queued REIMS_GRAPHICS_EVENT_CLOSE
  → reims_graphics_event_bh (under BQL)
  → shutdown_action = SHUTDOWN_ACTION_POWEROFF
  → qemu_system_shutdown_request(SHUTDOWN_CAUSE_HOST_UI)
```

After Turn Off, later requests can take `Step::Tell` immediately because `Asks.ending` is set. Cancel or Unshown clears the open question and tells no callback. Input release comes before the dialog, so Cancel does not leave stuck guest modifiers or mouse buttons.

**Both facts are true:** upstream SDL3 disables automatic quit-on-last-window-close, **and** upstream reims graphics still deliberately powers QEMU off through its confirmed close callback. The hint is not a detach implementation. QEMU's unrelated `ui/sdl2.c` still contains shutdown-on-close/SDL_QUIT paths, but the installer's `--disable-sdl` and the reims `-display none` path do not use that frontend. Patching QEMU SDL2 would miss the current accelerated window.

`reims_graphics_window_wanted` requires QEMU display type `DISPLAY_TYPE_NONE` and `REIMS_VGPU_WINDOW != "0"`. Device realization installs `reims_graphics_window_close_cb` for every display. With no library window, the configured headless resolution is offered at 60 Hz.

### What hides versus what destroys

Native `sdl.rs::open` creates `SDL_WINDOW_VULKAN | SDL_WINDOW_HIGH_PIXEL_DENSITY | SDL_WINDOW_RESIZABLE | SDL_WINDOW_HIDDEN`, places/configures it, then unconditionally calls `SDL_ShowWindow`. It sets render target and `surface().set_visible(true)`.

Normal shown/exposed/hidden/occluded events are settled at `shell::batch_over`, which calls `Surface::set_visible`. This avoids rendering into a hidden FIFO swapchain. Showing again marks the surface dirty and wakes rendering. These are reusable pieces for detach.

By contrast, `shell::close(id)` is **display teardown**: it marks the shell closed; OS `close` hides it, and actual SDL destruction waits for the render thread's `released`. `Surface::close` ends the render lifecycle. Calling this to implement a user detach would destroy the state needed for simple show/reattach. Native OS `sdl.rs::close` contains `SDL_HideWindow`, but its caller is the teardown path; its name alone is not a reusable detach API.

Existing variables in window `env.rs` are `REIMS_VGPU_WINDOW_BORDERLESS`, `REIMS_VGPU_WINDOW_SCREENS`, `REIMS_VGPU_WINDOW_IMPL` (macOS SDL selection), and `REIMS_VGPU_WINDOW_CAPTURE`. QEMU handles `REIMS_VGPU_WINDOW`. No `REIMS_VGPU_CLOSE_POLICY` or `REIMS_VGPU_VIEW_STATE` implementation was found. Changing an external process's environment does not mutate a running QEMU; `env::settings` is also cached.

Sources: [`close.rs`](https://github.com/steelbrain/reims-vgpu/blob/b5eaebe8eedd0d99e8163e55658d062040353937/crates/reims-vgpu-window/src/close.rs), [`shell.rs`](https://github.com/steelbrain/reims-vgpu/blob/b5eaebe8eedd0d99e8163e55658d062040353937/crates/reims-vgpu-window/src/sdl/shell.rs), [`native SDL ui.rs`](https://github.com/steelbrain/reims-vgpu/blob/b5eaebe8eedd0d99e8163e55658d062040353937/crates/reims-vgpu-window/src/native/sdl_thread/ui.rs), [`C window API`](https://github.com/steelbrain/reims-vgpu/blob/b5eaebe8eedd0d99e8163e55658d062040353937/crates/reims-vgpu-c/src/window.rs).

## 7. Minimal clean-room detach patch: precise proposed scope

This section specifies a **new, unimplemented candidate patch**, derived from the upstream source above. It is not a claim that upstream supports these variables, nor a compiled diff. The task authorizes only this report, so no patch was applied to either source tree or local product code.

### Minimal supported contract

For Linux SDL native presentation, keep the existing native window/display objects alive and hide/show them. Use:

```text
REIMS_VGPU_CLOSE_POLICY=detach
REIMS_VGPU_VIEW_STATE=/absolute/private/path/view-state
```

The second variable is a **file path**, not a mutable environment Boolean. Define its file contents as exactly `visible\n` or `hidden\n` (accept a trimmed trailing newline). Initial missing/invalid/unreadable content leaves the normal visible default; subsequent read failures retain the last valid state and log a diagnostic. Keep the file in a per-VM directory owned by the launching user; use bounded reads (for example 64 bytes) and reject oversized/unknown contents. The controller writes a sibling temporary file and renames it over the destination, rather than truncate/write. This is a proposed protocol; no pre-existing format was discovered.

One VM-wide file controls all of that process's display windows; close under detach hides all displays, and `visible` restores all still-live shells. Do not create a second independent window/render implementation or alter the C ABI.

### Smallest changes needed

| File | Exact existing hook and required change |
| --- | --- |
| `crates/reims-vgpu-window/src/env.rs` | Add cached parsing for `REIMS_VGPU_CLOSE_POLICY` (only `detach` selects the new path; unset/unknown retains existing confirmation) and a `REIMS_VGPU_VIEW_STATE` path. Keep file-content reads live, outside the `OnceLock` settings snapshot. Add parser tests. |
| `crates/reims-vgpu-window/src/sdl/shell.rs` | At `Shell::close_requested`, branch **before** `close_asked` when detach policy is selected. Call existing `let_go_for_close(self)`, hide live shells without `close::request`, without a question, and without `tell_host`. Expose a crate-private desired-visibility application over `OPEN`, skipping closed shells, and use the same operation for file changes. Persist `hidden` to the state file on detach so a stale `visible` value cannot reopen the window at the next poll. Preserve `close_asked`, `answered`, `quit_asked` semantics for the default policy. |
| `crates/reims-vgpu-window/src/native/sdl_thread/sdl.rs` | Add a reversible visibility operation around `SDL_HideWindow` / `SDL_ShowWindow`, with immediate `Surface::set_visible(false)` on hide and dirty/wakeup through `set_visible(true)` on successful show. Do not set `Shell.closed`, release display objects, call `Surface::close`, or destroy the SDL window. Suppress `open`'s unconditional show when initial desired state is hidden; its surface must start invisible too. |
| `crates/reims-vgpu-window/src/native/sdl_thread/ui.rs` | Poll the state file from `run` on the SDL UI thread on a monotonic deadline, even when no events arrive. Apply visibility before `SDL_WaitEventTimeout` and bound the timeout by the next poll (e.g. 100 ms). A poll only after a successful SDL event will never reattach a quiet hidden window. Rate-limit polling under an event flood too. Keep `SDL_QUIT_ON_LAST_WINDOW_CLOSE=0`. |

These four files are the minimum Linux implementation surface for both close-to-detach and external live reattach. A tiny dedicated state module is optional organization, not a required new layer. The `close.rs` state machine, `input.rs`, `question.rs`, `render.rs`, and C API need no behavioral changes for this Linux scope: reuse input release, bypass the confirmation branch only under detach, and reuse visibility scheduling. Update their API comments where they assert all user closes ask/turn off, since that statement becomes conditional. Tests can live beside the touched code; no new dependency is needed.

Required edge semantics, which a real patch must implement rather than omit:

- `let_go_for_close` must still flush key/button releases and apply capture changes before hiding. Clear/cancel any existing overlay through the normal question cancellation machinery if external hide occurs while the default confirmation is open; avoid taking the `OPEN` RefCell recursively while iterating shells.
- A state-file write failure on user close **must still hide and suppress the power-off callback**. Retain the detached state and ignore the previously consumed file revision until an externally changed valid file is seen; log the write failure. Otherwise an unchanged old `visible` file would undo detach on every poll.
- Apply file changes only when their revision/content changes; do not repeatedly `SDL_ShowWindow`/raise a window at each poll. A local close that successfully writes `hidden` updates the consumed revision. Use atomic replacement semantics, not only file length as the change detector.
- If native hide/show fails, log and preserve accurate local state. Update render visibility consistently with successful SDL operations/events; stale shown/exposed events queued before a hide must not make the renderer visible again. Keep an explicit desired-hidden gate in `batch_over` if needed. Reattach must redraw the retained current frame with no incoming guest damage required.
- This retains display/GPU objects and can retain swapchain allocations. It stops native presentation work while hidden; it is not evidence of VM RAM savings or a fresh compositor connection. Disconnect/restart of Wayland itself is outside this minimal contract.

Conceptual control flow (specification, not paste-ready Rust):

```text
on close request:
    if policy != detach: existing close_asked(self, close::request)
    else:
        release and flush guest input/capture
        update desired state to hidden, all live shells
        hide them and pause presentation, retaining display/window ownership
        atomically save hidden, or latch local detach until a new file revision
        return without host close callback

on UI timer, whether or not SDL produced an event:
    read bounded state file
    if a new valid revision: update desired visibility of live shells
    process SDL events; visibility settlement respects desired-hidden
```

For a proposed patch build, configure VM `[extra_env]` through the existing CLI:

```sh
reims-ctl set mac --env REIMS_VGPU_CLOSE_POLICY=detach \
  --env REIMS_VGPU_VIEW_STATE=/run/user/1000/reims/mac/view-state
reims-ctl start mac
```

The UID/path is an example, not a portable constant. Create the private directory/state file as the VM user beforehand. Use the controller's atomic file replacement to switch hidden/visible. **Do not combine this minimal patch with `start --headless` or `REIMS_VGPU_WINDOW=0`.** Those prevent QEMU from supplying native window configs; there is no SDL shell for the library to show later. Starting hidden here means create the SDL objects on an available desktop but suppress their initial presentation. It is not upstream's no-window headless mode.

### Is any QEMU patch needed?

**No**, for the retained-window contract above. Suppressing the host close callback in the library prevents `REIMS_GRAPHICS_EVENT_CLOSE`; leave QEMU's legitimate confirmed-close/shutdown path intact. A QEMU-only change that ignores that event would prevent power-off but would neither hide the window nor implement reattach. A new QMP or C-ABI visibility method is unnecessary for the file-control contract.

If product requirements insist that `start --headless`/`REIMS_VGPU_WINDOW=0` also support later native reattach, this is **additional scope**. Merely adding a special case to `reims_graphics_window_wanted` to create windows when `REIMS_VGPU_VIEW_STATE` exists would redefine “headless,” require an available desktop, and can make reported headless status misleading. A genuine no-window/no-desktop start with later creation needs explicit window lifecycle and display-mode/callback attachment support in the library/C API and QEMU. It cannot honestly be described as the four-file hide/show patch. The existing terminal `reims-ctl view` already supplies a no-native-window attach/detach path without that work.

On macOS, AppKit and its SDL implementation route Quit/window closes through their own main-thread code. The Linux patch must be cfg-scoped appropriately; full cross-platform `detach` needs matching AppKit/menu behavior, not just edits to Linux's `ui.rs`. This report does not assert macOS implementation completeness.

### License and verification gate

The root `LICENSE` states **`GPL-2.0-or-later OR LGPL-3.0-or-later`** for reims-vgpu, except QEMU and separately identified third-party material. Keep a reims-vgpu patch under that expression. `question.rs`'s 8×8 font glyphs are separately public-domain material from SDL; no font changes are needed. QEMU as a whole is GPL version 2 with file-specific compatible licenses; `hw/display/reims-graphics-pci.c` itself is marked `GPL-2.0-or-later`. Any optional QEMU patch must honor its file header and GPL distribution requirements; do not relabel QEMU as LGPL.

Before shipping a real patch: unit-test policy/state parsing, default confirmation preservation, no close callback on detach, key/button release order, state-file errors and unchanged-visible latch, repeated detach/reattach, quiet-window timer polling, and multi-display teardown races. On Wayland, hold a modifier/button while closing, verify PID/QMP/SSH stay live, reattach without guest damage, repeat, then issue an intentional guest shutdown. Check QEMU log has no HOST_UI shutdown during detach. These tests were **specified, not run** here. Rebuild `cargo xtask dist` and QEMU because the library is statically linked.

## 8. Older `vm.toml` compatibility and migrations 1–6

### Serde compatibility is deliberately permissive

`crates/reims-ctl/src/vm.rs::VmConfig` derives serde `Serialize, Deserialize`; **it has no `#[serde(deny_unknown_fields)]`**. Its display/GPU/audio/network/logs nested structs likewise do not impose that attribute. Unknown legacy keys are ignored on load and disappear when the configuration is reserialized; acceptance does not mean their old behavior survives.

Required top-level fields: `name: String`, `profile: Profile`, `cpus: u32`, `memory_mib: u64`, `disk: PathBuf`. Profile strings are `q35-x86_64` and `vmapple-arm64`. The x86-64 profile needs valid `[q35]` firmware/OpenCore paths under config validation. Optional/defaulted fields:

| Field or table | Current data shape and defaults |
| --- | --- |
| `disk_format` | `qcow2` default, or `raw` |
| `stop_timeout_secs` | u64, default 90; 0 means no finite stop timeout |
| `extra_args` | `Vec<String>`, default empty; appended unchanged after generated QEMU arguments |
| `graphics` | Optional `reims-vgpu` / `vmware-svga`; absent defaults to reims; serde alias `apple-gfx` maps to reims |
| `[display]` | count=1, resolution=`1920x1080`, borderless=false, capture=true; old count 5–8 clamps to 4; invalid other counts fail validation |
| `[gpu]` | Optional `driver_file:PathBuf`, `device_id:u32`, `select:String` (vendor:device hex), `name:String` |
| `[audio]` | enabled=true, backend optional |
| `[network]` | enabled=true, mac default random, ssh_port optional u16 (0 maps to none) |
| `[logs]` | enabled=false, level=`info` |
| `[q35]` | required opencore/firmware_code/firmware_vars; opencore_format defaults qcow2, installer optional; cpu_model/cpu_flags defaulted, disk_controller defaults ahci, disk_port defaults 3 |
| `[extra_env]` | string-to-string BTreeMap; preserved, validated names; overrides generated environment, except explicit `start --headless` wins for WINDOW |
| `usb` / `[[host_disk]]` | Default empty USB/host-disk selections; newer features not required in old configs |
| `[vmapple]` | Optional arm64-specific boot storage/identity; not needed for an older q35 VM |

`video_acceleration = false` is ignored. It does **not** disable new reims video acceleration. Old `[display] hidpi` and `refresh` are ignored too. The upstream test `vm.rs::tests::apple_gfx_s_settings_are_read_past` explicitly loads `video_acceleration=false`, hidpi, refresh and old display counts, checks the new config, and checks those old keys vanish on save.

### `extra_args` survives; its semantics are the integration hazard

An old array containing `"-netdev", "{\"type\":\"passt\",…}", "-device", "virtio-net-pci…", "-set", "drive.disk.cache=writeback"` is accepted as string data. No migration rewrites arbitrary QEMU arguments into new typed settings or checks them against a running emulator. `qemu.rs::invocation` appends them after the generated arguments.

The default `[network] enabled=true` generates user NAT (`net0`) and its own virtio-net-pci. A custom passt netdev/device can collide in IDs, address placement, MAC, or introduce a second NIC. Select `[network] enabled=false` when the custom arguments fully own networking; preserve the desired SSH forwarding in that custom backend. The audited installer explicitly enables slirp, not an explicit passt feature; availability and validity of the old passt JSON must be checked against the actual built QEMU (`-netdev help` and an isolated launch). Parsing the TOML is not a backend-availability test.

The generated system disk still has drive ID `disk`, so `drive.disk.cache=writeback` targets a recognizable generated drive. That does not certify the whole legacy array: confirm QEMU's `-set` option/property support and cache behavior in the selected binary. `writeback` is a guest-storage policy, not a graphics optimization; do not silently retain it as a proven safe default after changing the launch pipeline.

`extra_env` also survives unchanged: obsolete/removed environment variables can silently have no effect, and stale GPU-driver overrides can defeat a newer GPU selection. No old local config was read; compatibility conclusions cover the described shapes, not an inspected specific VM.

### Built-in migrations

`crates/reims-ctl/src/migrate.rs::CURRENT = 6`. `run` is invoked before ordinary CLI commands (and through interactive startup), not by a `migrate` command. State is config `migrations.toml`: `done` plus `deferred` VM directories; `migrations.lock` prevents concurrent migration. Registry entries are the discovery boundary: dropping an unregistered `vm.toml` somewhere does not enroll it.

| Migration | Selection and action |
| --- | --- |
| 1 | q35 VM with absent graphics setting: remake OpenCore for new reims device; add own guest kexts, preserve Mac identity |
| 2 | Image still loads the old ported Apple stack, with selection rules distinguishing absent graphics and apple-gfx migrations: remake for its chosen graphics; VMware choice stays VMware |
| 3 | Saved `graphics="apple-gfx"`: alias reads as ReimsVgpu; remake OpenCore for the own device and save new graphics spelling |
| 4 | Any q35 image listing Lilu, ReimsGraphicsLoader, RgfxIOGraphicsFamilyBridge or RgfxAppleGraphicsDeviceControlBridge, even disabled: remake without the old loader/shims; reims device gets Graft-based set |
| 5 | Old GPU selection naming manifest/name (optional device ID) without ID-based `select`: unique matching host GPU is saved using current IDs; may update running VM settings for next start |
| 6 | GPU saved under a manifest whose probe went beyond that driver (e.g. NVIDIA GPU attributed to Intel manifest): unique matching discovered GPU becomes current ID-based selection; may also update running settings |

Migrations 1–4 back up old images as `<image>.pre-migration-N`. Running VMs are deferred to `migrate::at_start`; driver image changes are not hot-injected. Failed migration reports that VM was left as it was and suggests `update-opencore`; global migration state can still advance, so this is not a promise of endless automatic retries after every failure. GPU matching ambiguity is left alone.

The seven old ported bundle names in `migrate.rs::PORTED` are `AppleParavirtGPULoader.kext`, `IOGPUFamilyBridge.kext`, `IOGraphicsFamilyBridge.kext`, `AppleGraphicsDeviceControlBridge.kext`, `AppleParavirtIOSurface.kext`, `AppleParavirtGPUIOGPUFamily.kext`, and `APVDisplayPort.kext`.

### Does an old macOS 26 disk migrate without Recovery?

**The supported automatic path is to keep the OS disk, rebuild OpenCore and boot the new device; routine manual Recovery work is not part of migrations 1–6.** `opencore.rs::renew` reads the old image's `config.plist` and carries SystemProductName/model, serial, MLB, UUID, six-byte ROM, and picker selection into a new image. OVMF variables are retained. Other custom OpenCore changes are **not** carried over. It checks the VM/image are not in use, builds a new image before renaming it into place, then updates VM settings.

`runtime::prepare` calls deferred migration and detects older/incomplete own-driver sets. It renews an older set before start; an arbitrary user image containing **none** of the known drivers can be left unchanged with a warning instead. `reims-ctl update-opencore NAME` is the explicit stopped-VM repair path for that case. The installed reims-util must match the expected functionality, identity must be readable, and firmware/image paths must exist.

The new RgfxGate installs/adopts the matching user-space Metal bundle during normal guest boot. Upstream `docs/qemu.md`, “drivers of another build,” reports a 2026-12-02 macOS 26.7.2 test where an old pre-Graft OpenCore image was remade and the first boot rendered Metal; an interrupted partial new-image generation left the original image unchanged. That is upstream evidence for the mechanism, not a test of this user's disk.

Do **not** guarantee automatic success for every disk called “macOS 26.” README says the distributed driver support is 26.4+ for now; `guest/prebuilt/set.toml` declares a broader MinKernel 20.0.0 and the docs contain tests of older macOS too. Those facts are not equivalent to a support promise for an unknown 26.0/26.x disk. Old installed patches, custom OpenCore settings, malformed identity, unsupported guest build, or a stale bundle can require investigation. A new device does not inherently require Recovery; a broken guest or incompatible build can. Back up disk, OpenCore and NVRAM before a real migration.

Source: [`vm.rs`](https://github.com/steelbrain/reims-vgpu/blob/b5eaebe8eedd0d99e8163e55658d062040353937/crates/reims-ctl/src/vm.rs), [`migrate.rs`](https://github.com/steelbrain/reims-vgpu/blob/b5eaebe8eedd0d99e8163e55658d062040353937/crates/reims-ctl/src/migrate.rs), [`opencore.rs`](https://github.com/steelbrain/reims-vgpu/blob/b5eaebe8eedd0d99e8163e55658d062040353937/crates/reims-ctl/src/opencore.rs), [`upstream migration/driver boot observations`](https://github.com/steelbrain/reims-vgpu/blob/b5eaebe8eedd0d99e8163e55658d062040353937/docs/qemu.md#x86-64-macos-guests-drivers-of-another-build).

## 9. Guest driver stack and Metal readiness

`crates/reims-ctl/src/prebuilt.rs` embeds the guest files at build time. `guest/prebuilt/set.toml` injects these x86-64 bundles in order:

| Bundle | Function / identity |
| --- | --- |
| `Graft.kext` | Binds/routes the own guest kexts; `ai.aneesiqbal.graft` |
| `ReimsGraphics.kext` | Framebuffer, accelerator and device control; `ai.aneesiqbal.ReimsGraphics`; IOClasses `ReimsGraphics`, `RgfxAccelerator`, `RgfxDeviceControl`; PCI match `0x52471234` |
| `RgfxGate.kext` | Installs and admits the own Metal bundle; `ai.aneesiqbal.RgfxGate` |

The table also records executable SHA-256s and MinKernel/MaxKernel (set MinKernel `20.0.0`, empty MaxKernel). The source manifest is `guest/prebuilt/sources.toml`. `firmware/prebuilt/ReimsGraphics.rom` supplies the option ROM; reims-ctl extracts embedded ROM/kext content into hash-named data `prebuilt` files/directories before use. An external random `.rom`/kext set is not required for a normal installer build.

For arm64, the separate `guest/prebuilt-arm64e/set.toml`, Ambrosia firmware/module and configuration bundle are used; that is not the x86-64 OpenCore lane.

**`AppleParavirtGPUMetalIOGPUFamily` is not the driver/plugin identity of `reims-graphics-pci`.** A literal search of audited guest/host source and documentation did not find that symbol. More decisively, the device has its own PCI ID, matched by ReimsGraphics, and its own Metal registration. Do not require an `AppleParavirtGPUMetalIOGPUFamily` IORegistry node to declare the new device healthy. This does not claim that no unrelated macOS installation can contain an Apple paravirtual binary on disk.

`guest/kext/src/RgfxAccelerator.cpp` sets:

```text
MetalPluginName = reims-graphics
MetalPluginClassName = RgfxMetalDevice
```

`guest/rgfxgate/src/{RgfxGateInstall.cpp,rgfx_match.h}` installs `/Library/GPUBundles/reims-graphics.bundle`; the corresponding guest implementation is under `guest/bundle/src/`. This is not an AppleParavirt Metal plugin. The accelerator delays registration until a compatible bundle exists. Recovery/installer sessions normally draw without Metal; a framebuffer desktop alone is not GPU readiness evidence.

### Verification procedure (commands to run on the eventual VM, not executed here)

Host:

```sh
reims-ctl doctor
reims-ctl gpus
reims-ctl show mac
reims-ctl logs mac -n 200
reims-ctl report mac
```

Check installed QEMU contains `reims-graphics-pci`, correct ROM path, matching reims-ctl/QEMU/library build stamps, Vulkan GPU choice, KVM/kernel/device accessibility. `report` has the exact launch and host Vulkan evidence.

`docs/api.md` describes always-emitted mismatch lines from `crates/reims-vgpu/src/graphics/guest_drivers.rs`:

- `reims-vgpu: guest drivers left: <why>`: incompatible wire/kext build; emitted after 60 s following a version read if drivers leave.
- `reims-vgpu: guest bundle not used: <why>`: missing/older bundle and install-pass outcome; once per boot, omitted for installer/Recovery.
- `reims-vgpu: guest bundle used: <why>`: later guest reboot in the same run recovered the host's bundle.

A healthy matching boot need not emit any of those lines; absence alone is not positive proof.

Guest:

```sh
system_profiler SPDisplaysDataType
ioreg -r -c ReimsGraphics -l -w0
ioreg -r -c RgfxAccelerator -l -w0
kmutil showloaded
ls -ld /Library/GPUBundles/reims-graphics.bundle
xcrun simctl list devices available
```

On the x86-64 target, check the profiler's GPU/Metal support, the own IORegistry accelerator and plugin properties, the three loaded kext identities and installed bundle. `kmutil showloaded` can require elevated privileges depending on the guest. `docs/qemu.md` records that SPDisplaysDataType can omit an arm64 display, so it is not a universal sole test.

For positive functional proof, run a tiny Metal program that calls `MTLCreateSystemDefaultDevice`, creates/submits a command buffer, waits and checks its completion/error; then boot an installed simulator (`xcrun simctl boot UDID`, `xcrun simctl bootstatus UDID -b`) and launch the intended test app. `simctl list` demonstrates Xcode/runtime inventory, not successful GPU execution. A screenshot also does not prove Metal because software rendering can display a desktop.

Sources: [`prebuilt.rs`](https://github.com/steelbrain/reims-vgpu/blob/b5eaebe8eedd0d99e8163e55658d062040353937/crates/reims-ctl/src/prebuilt.rs), [`guest set.toml`](https://github.com/steelbrain/reims-vgpu/blob/b5eaebe8eedd0d99e8163e55658d062040353937/guest/prebuilt/set.toml), [`RgfxAccelerator.cpp`](https://github.com/steelbrain/reims-vgpu/blob/b5eaebe8eedd0d99e8163e55658d062040353937/guest/kext/src/RgfxAccelerator.cpp), [`guest-driver diagnostic protocol`](https://github.com/steelbrain/reims-vgpu/blob/b5eaebe8eedd0d99e8163e55658d062040353937/docs/api.md#the-guest-drivers-lines).

## 10. Pinned metal2vulkan: Flutter flags and in-place targets

All conclusions in this section use **`d122da6ae3bb01419d2c1fb21cc92ddf55cdd5a2`**, not the independently newer HEAD.

### Flutter Impeller module flags: already accepted

`crates/metal2vulkan-air/src/abi/module.rs::module_flags` explicitly matches byte-string names `b"Dwarf Version"` and `b"Debug Info Version"` alongside `wchar_size`, `frame-pointer`, and `SDK Version`. For these informational flags it consumes the value with `n.next(key)?`, checks end with `n.finish()?`, then continues. Their presence no longer goes through the unknown-module-flag rejection path. No downstream patch to add those two names is needed at this pin.

This verifies the parser case only. It does not prove every Flutter Impeller shader feature or the intended app's rendering behavior works; no Flutter app was built or launched.

### In-place rendering exists, but the old switch is not this API

No `host_rt_in_place` identifier was found in the pinned tree. The current Metal-shaped runtime contains capability-driven paths:

- `crates/metal2vulkan-runtime/src/texture.rs::{Buffer::new_texture,linear_layout,Device::minimum_linear_texture_alignment}` can put a texture in place over buffer bytes when tiling/usage/pitch/memory constraints allow; otherwise an optimal image and copies track the buffer. Relevant backing/resolve structures are in the same file.
- `crates/metal2vulkan-runtime/src/surface.rs::Device::new_exported_surface` chooses in-place versus copy form from Vulkan queries. `InPlaceTiling`, `Query::plane`, `held_usage`, `linear_alone`, `tiling_verdict`, `dma_buf_in_place` and `opaque_in_place` implement the decisions. DMA-buf planes use `VK_EXT_image_drm_format_modifier` / `DRM_FORMAT_MOD_LINEAR`; opaque exported handles use `VK_IMAGE_TILING_LINEAR`.
- Some linear images render through `VK_NV_linear_color_attachment`. `pass.rs::mixes_linear` and `StandIn` avoid mixing attachment types illegally: passes composed of suitable linear attachments render in place, while mixed passes use an optimal stand-in. `render_encoder.rs` also handles attachment/resolve fallback.
- `counters.rs` exposes metrics including `surfaces_in_place`, copy causes and bytes (`over_copies_linear`, `over_copies_linear_features`, `over_copies_pitch`, etc.). Use counters and driver capability evidence, not an assumed environment toggle, to establish whether a workload takes the fast path.

These are present implementation mechanisms, not proof that every render target on every Intel/AMD GPU is zero-copy. Format, Vulkan extensions/features, image usage, alignment, pitch, imports, mixed attachments and driver behavior determine the path. The old `host_rt_in_place=1` tuning instruction should not be carried forward as if it were a supported current switch.

### `M2V_*` environment-variable audit

A search of production `crates/metal2vulkan-runtime/src` excluding `src/tests` found no `M2V_*` environment reader or production render-target toggle. The `M2V_*` names found under its tests are:

| Test source | Variables |
| --- | --- |
| `src/tests/validation.rs` | `M2V_DIRECT_DRIVER`, `M2V_UNVALIDATED_CHILD` |
| `src/tests/translate.rs` | `M2V_TEST_CACHE_DIR`, `M2V_TEST_DEVICE` |
| `src/tests/cache.rs` | `M2V_RT_STORE_EXIT_DIR`, `M2V_RT_STORE_STRESS_DIR` |
| `src/tests/command.rs` | `M2V_TEARDOWN_CHILD`, `M2V_TEARDOWN_RUNS` |
| `src/tests/locks.rs` | `M2V_LOCK_EVENT` |

They are test harness controls, not recommended VM settings. This conclusion is scoped to the audited runtime, not every crate in the metal2vulkan repository or its latest HEAD. Reims presentation variables and Vulkan loader selection variables are separate interfaces.

Sources: [`AIR module flags`](https://github.com/steelbrain/metal2vulkan/blob/d122da6ae3bb01419d2c1fb21cc92ddf55cdd5a2/crates/metal2vulkan-air/src/abi/module.rs), [`runtime texture.rs`](https://github.com/steelbrain/metal2vulkan/blob/d122da6ae3bb01419d2c1fb21cc92ddf55cdd5a2/crates/metal2vulkan-runtime/src/texture.rs), [`runtime surface.rs`](https://github.com/steelbrain/metal2vulkan/blob/d122da6ae3bb01419d2c1fb21cc92ddf55cdd5a2/crates/metal2vulkan-runtime/src/surface.rs), [`runtime pass.rs`](https://github.com/steelbrain/metal2vulkan/blob/d122da6ae3bb01419d2c1fb21cc92ddf55cdd5a2/crates/metal2vulkan-runtime/src/pass.rs).

## 11. Evidence limits and workspace hygiene

Inspected public upstream source at the immutable commits above. No local `macbox/` source/config, existing VM disk, running guest, container, signing material, or proprietary Apple binaries was inspected. No upstream install script, build, unit test, VM boot/migration, GPU benchmark, Flutter launch, or proposed detach patch was executed. Upstream tests and boot observations cited here are evidence read from upstream, not new measurements.

Temporary research trees were `/tmp/reims-research` (including its pinned `m2v-research` checkout) and `/tmp/qemu-research`. They are removed after report review; cleanup verification is recorded below after checking their absence. No other temporary clone was created, and no repository file other than this report was written.

Cleanup verified after final source/report review: `/tmp/reims-research` and `/tmp/qemu-research` do not exist (including the nested metal2vulkan checkout).
