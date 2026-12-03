# Third-Party Licenses & External Dependencies

Blackburn's own Go CLI, internal packages, scripts, container definition, documentation, skills, and VS Code extension are licensed under the **MIT License** (see [`LICENSE`](LICENSE)).

Other components are either separately licensed in-repo or fetched/built externally at setup time (`blackburn vm build` / `blackburn-guest`):

---

## 1. Vendored In-Repo Components

| Component | Path | License | Notes |
| --- | --- | --- | --- |
| Patch files for `reims-vgpu` | `runtime/patches/` | `GPL-2.0-or-later OR LGPL-3.0-or-later` | See [`runtime/patches/LICENSE`](runtime/patches/LICENSE), matching `steelbrain/reims-vgpu`. |
| `arxdeus/xcross` + `OpenAppleMacros` | `xcross/` | `AGPL-3.0` (with component notices under `xcross/third_party/`) | See [`xcross/LICENSE`](xcross/LICENSE). Unmodified upstream licensing applies when building/distributing `xcross`. |

---

## 2. External Build-Time VM Runtime Dependencies (Fetched by `blackburn vm build`, Not Vendored)

These upstream repositories are cloned and compiled on the user's machine (or inside the optional local container build) at their audited commits defined in [`internal/vm/versions.go`](internal/vm/versions.go):

| Dependency | Upstream Repository | Pinned Commit | Upstream License |
| --- | --- | --- | --- |
| `reims-vgpu` & `reims-ctl` | <https://github.com/steelbrain/reims-vgpu> | `b5eaebe8eedd0d99e8163e55658d062040353937` | `GPL-2.0-or-later OR LGPL-3.0-or-later` (see upstream root `LICENSE`) |
| `qemu-reims-vgpu` (`vendor/qemu`) | <https://github.com/steelbrain/qemu-reims-vgpu> | `21e663657d8eb188de0ae295ab90ea9422db52e5` | `GPL-2.0` (with `GPL-2.0-or-later` / file-specific compatible licenses as shipped upstream) |
| `metal2vulkan` | <https://github.com/steelbrain/metal2vulkan> | `d122da6ae3bb01419d2c1fb21cc92ddf55cdd5a2` | `GPL-2.0-or-later OR LGPL-3.0-or-later` (upstream `LICENSE`: GPL v2+ or LGPL v3+) |
| `reims-util` | <https://github.com/steelbrain/reims-util> | `7867384c0ab703b4c6aae36cbbb1a35fcffc8321` | `GPL-2.0-or-later OR LGPL-3.0-or-later` (`src/opencore/smbios.rs` under `BSD-3-Clause-OpenCorePkg`) |

If you redistribute compiled QEMU / `reims-vgpu` / `metal2vulkan` binaries (or prebuilt container images containing them), ensure you satisfy their respective GPL/LGPL source-offer and notice obligations. Building locally from source with `blackburn vm build` avoids distributing third-party copyleft binaries in the Blackburn source tree.

---

## 3. Optional Guest-Side Tooling (Installed Inside macOS Guest by `blackburn-guest`)

When provisioning the macOS guest (`blackburn-guest tools` / `apple-tools`), the script installs upstream tools from their official package managers (`go install`, `npm`, `gem`, Homebrew):

- `MobAI-App/simslim` (`go install github.com/MobAI-App/simslim/cmd/simslim@latest`) — upstream open-source license in repository
- `agent-device@0.21.31` (npm) — upstream open-source license in package
- CocoaPods, `xcodeproj`, `fastlane`, `xcodegen` — installed in guest via RubyGems / Homebrew under their respective upstream licenses

---

## 4. Apple Software Notice

macOS, Xcode, iOS Simulator runtimes, and Apple SDKs are proprietary software copyrighted by Apple Inc. Blackburn does not bundle, mirror, or redistribute Apple binaries or disk images. Users must supply their own lawfully obtained macOS / Xcode software and comply with all applicable Apple Software License Agreements.
