# Reims runtime patch set

The runtime build is pinned to these audited upstream commits:

| Component | Repository | Commit |
| --- | --- | --- |
| reims-vgpu | <https://github.com/steelbrain/reims-vgpu> | `b5eaebe8eedd0d99e8163e55658d062040353937` |
| QEMU submodule (`vendor/qemu`) | <https://github.com/steelbrain/qemu-reims-vgpu> | `21e663657d8eb188de0ae295ab90ea9422db52e5` |
| metal2vulkan | <https://github.com/steelbrain/metal2vulkan> | `d122da6ae3bb01419d2c1fb21cc92ddf55cdd5a2` |
| reims-util | <https://github.com/steelbrain/reims-util> | `7867384c0ab703b4c6aae36cbbb1a35fcffc8321` |

`reims-vgpu` already pins metal2vulkan in its Cargo workspace, so Blackburn
does not patch or replace that dependency. The accelerated window-close path is
owned by `reims-vgpu-window`: a confirmed close calls the C callback that asks
QEMU to power off. The Blackburn patch suppresses that callback for a detach
close and keeps the SDL shell alive, so no QEMU change is needed. QEMU's
separate SDL frontend is disabled in the upstream Linux build and is not the
accelerated presentation path.

`reims-vgpu/0001-detach-native-presentation.patch` adds
`REIMS_VGPU_CLOSE_POLICY=detach` and file-controlled native visibility. A user
close releases guest input, hides every live SDL shell, and atomically records
`hidden`; it never calls `close::request` or the host's close callback. The UI
thread polls `REIMS_VGPU_VIEW_STATE` every 100 ms using a monotonic deadline,
including while SDL has no events. Atomic writes of `visible\n` and `hidden\n`
reattach or detach the existing windows. Initial hidden state is honored, and
stale shown events cannot override a detach. Missing or invalid initial state
keeps the normal visible default; a later read error leaves the last valid
state in place.

The patch is based on the license expression in upstream reims-vgpu's root
`LICENSE`: GPL-2.0-or-later OR LGPL-3.0-or-later. See `LICENSE` in this
directory.
