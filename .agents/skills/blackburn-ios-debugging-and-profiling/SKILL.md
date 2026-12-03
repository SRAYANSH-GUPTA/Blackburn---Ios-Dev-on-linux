---
name: blackburn-ios-debugging-and-profiling
description: >-
  Debug and profile native iOS apps headlessly through `blackburn ide`, `blackburn lsp`,
  `blackburn debug`, `blackburn preview`, `blackburn crash`, and `blackburn profile`.
  Use for sourcekit-lsp URI bridging, lldb-dap attachment, SwiftUI rebuild loops,
  .ips symbolication, Instruments traces, logs, and VS Code Diagnostics.
---

# iOS Debugging & Profiling (Linux Editor -> macOS Guest)

Use the configured `blackburn` or `remote-mac` endpoint and matching simulator architecture. Guest Xcode supplies `sourcekit-lsp`, `lldb-dap`, `dwarfdump`, `atos`, and `xctrace`; a Linux editor is the client. Keep the exact app build, matching symbols, runtime, and reproduction steps with findings.

---

## 1. Editor / LSP Setup

```bash
blackburn ide config --dir=./MyApp --framework=native
blackburn ide f5 --dir=./MyApp --framework=native
blackburn ide status --dir=./MyApp --framework=native --json
blackburn build --dir=./MyApp --target=simulator
blackburn lsp --dir=./MyApp --scheme=MyApp --write-bsp --json
# Editor-managed stdio language server process:
blackburn lsp --dir=./MyApp
```

`ide config` merges `.vscode/launch.json` and `tasks.json`, preserving unrelated entries and backing up replaced files with `.blackburn-backup`. Native generation also writes `buildServer.json`. It creates build/test/readiness tasks, a terminal build launcher, and a separate `lldb-dap` attach configuration. Install/configure a compatible editor language/debug adapter extension; generated files alone do not install one. Native `ide f5` prepares the guest and leases a simulator; the generated task then builds.

`buildServer.json` contains `name: blackburn-xcode-bsp`, `bspVersion: 2.0`, supported languages, `argv: [blackburn, lsp, --dir, <local project>]`, `blackburnWorkspace`, and `scheme`. `lsp --write-bsp` writes this descriptor and exits. This is Blackburn's generated BSP descriptor, not evidence of a full Xcode build-settings BSP service: its argv actually starts the LSP proxy. A successful JSON write does not prove semantic indexing works. Diagnose editor protocol compatibility and guest compiler context if completion is incomplete.

The proxy starts `xcrun sourcekit-lsp` over SSH in the hashed `.blackburn/workspaces/<hash>` guest workspace, resolving guest HOME for live transport. Content-Length framed JSON rewrites `file://` URIs in both directions, including dictionary keys, only within the project root. DAP rewrites plain source paths similarly. Run a build first to sync local sources: starting LSP alone does not rsync the project or automatically configure editor LSP settings. Regenerate after moving the checkout; the hash depends on its absolute path.

## 2. Stop at Launch / Attach

```bash
blackburn debug --dir=./MyApp --bundle-id=com.example.myapp --launch --json
# Substitute the positive PID returned above:
blackburn debug --dir=./MyApp --pid=1234 --dry-run --json
# The editor runs this as its stdio DAP adapter:
blackburn debug --dir=./MyApp --proxy
```

`--launch` invokes guest `xcrun simctl launch --wait-for-debugger UDID BUNDLE`, parses the returned PID, and leaves attachment to the client. This is the launch-and-wait workflow; the actual simctl flag is `--wait-for-debugger`, not `--wait-for`. The generated native debug configuration prompts for the guest PID and starts `blackburn debug --proxy`, which forwards to `xcrun lldb-dap`. The DAP client must send an attach request with that PID before continuing execution. `--pid` by itself reports the plan/result; it does not attach LLDB. `--launch` requires `--bundle-id` and excludes `--pid`; `--udid` selects the launch device.

If breakpoints remain unresolved, verify matching binary/source revision, Debug symbols, guest workspace mapping, and adapter attachment. Keep protocol stdout clean; diagnostics belong on stderr. Avoid restarting or erasing a simulator while an investigation is active.

## 3. SwiftUI Live Preview Loop

```bash
blackburn preview --dir=./MyApp --scheme=MyApp --once
blackburn preview --dir=./MyApp --scheme=MyApp --poll=300ms --debounce=400ms --json
blackburn up --mode=local --wait=simulator
blackburn view set native
blackburn sim up
```

Preview uses the native simulator build/install/launch pipeline, not Xcode Canvas or Swift hot reload. `--once` builds immediately. Watch mode snapshots `Sources`, `Resources`, `Config`, `Tests`, and `project.yml`, then builds on changes; run `--once` first for an initial image. `Targets/` is not watched: rebuild manually after extension/UI-test edits. Debounce batches changes, permits one build at a time, and queues edits arriving during a build. Build errors emit events and watching continues; Ctrl-C stops it. Poll/debounce durations must be positive. Use explicit `--udid` if multiple destinations exist.

## 4. Logs, State & Crash Symbolication

```bash
blackburn logs --dir=./MyApp --bundle-id=com.example.myapp --lines=100
blackburn sim container --bundle-id=com.example.myapp --kind=data --json
blackburn sim defaults --bundle-id=com.example.myapp --json
blackburn crash list --dir=./MyApp --app=MyApp --json
blackburn crash symbolicate --dir=./MyApp --ips=crashes/MyApp.ips --dsym='~/Symbols/MyApp.app.dSYM' --dry-run --json
blackburn crash symbolicate --dir=./MyApp --ips='remote:~/Library/Logs/DiagnosticReports/MyApp.ips' --dsym='~/Symbols/MyApp.app.dSYM' --json
```

Crash listing scans guest `~/Library/Logs/DiagnosticReports/*.ips`, filters case-insensitively by filename, and sorts newest first. `--ips` is local (relative to `--dir`) unless prefixed `remote:` or `~/Library/`; use `remote:` for an absolute guest path copied from the listing. `--dsym` always names a guest dSYM bundle; Blackburn does not upload local symbols.

The parser handles .ips v2's consecutive header/payload JSON objects, extracting exception, termination, used images, and faulting-thread frames. It computes addresses as image base + image offset and rejects malformed payloads/overflow. Symbolication runs guest `xcrun dwarfdump --uuid`, requires matching image UUID and architecture when a dSYM is supplied, then runs `xcrun atos -arch ... -o ... -l <image base> <addresses>`. Source file/line is extracted when atos provides it. Without dSYM, it uses image paths recorded in the crash, which must still exist on the guest.

Preserve symbols from the actual crashing build; never force mismatched UUIDs. A supplied dSYM is checked against every image requiring resolution, so an app-only dSYM can fail for unresolved framework frames. Remote `--dry-run` only plans the file read; it cannot parse unseen contents or establish symbol compatibility. Scaffold Debug uses `dwarf`; Release uses `dwarf-with-dsym`. Configure symbol output in `.xcconfig` when the investigation needs a retained Debug dSYM.

## 5. Instruments Without the GUI

```bash
blackburn profile --dir=./MyApp --bundle-id=com.example.myapp --template=time-profiler --duration=10 --out=qa/cpu.trace --dry-run --json
blackburn profile --dir=./MyApp --bundle-id=com.example.myapp --template=time-profiler --duration=10 --out=qa/cpu.trace --json
```

Launch the app and establish the reproduction first. Supported templates are exactly:

| CLI template | Guest Instruments template | Investigate |
| :--- | :--- | :--- |
| `time-profiler` | Time Profiler | CPU stacks / main-thread work |
| `allocations` | Allocations | Allocation growth and retained objects |
| `leaks` | Leaks | Reported memory leaks |
| `hitches` | Animation Hitches | Frame stalls during interaction |

CLI defaults to `time-profiler`, 10 seconds; duration is 1–300 seconds. `--udid` overrides resolution. Blackburn runs `xctrace record --device <UDID> --attach <bundle ID>` into a random guest `/tmp/blackburn-profile-*.trace`, then `xctrace export --input <trace> --toc`. It returns raw TOC and table schema/attribute metadata; this is not automatic bottleneck analysis. `--out` recursively copies the trace locally with scp; without it, the trace stays on the guest. Use a new output path per run.

For deeper export, use a table schema from the returned TOC and run guest `xcrun xctrace export --input <guest trace> --xpath '<XPath selecting that table>'`. Inspect actual run/table structure instead of guessing a schema. Guest tool versions, permissions, and simulator template support determine whether recording works. VM CPU/GPU translation distorts timings; use traces for diagnosis and qualify physical-device performance separately.

## VS Code Xcode Workspace and Native Wayland

Open the project folder in **Blackburn iOS (Xcode Workspace)** (`blackburn-ios`), select the
Blackburn iOS activity bar icon, and run **Open Xcode Workspace** (`blackburn.openWorkspace`).
Workspace Trust and an installed/configured Blackburn CLI are required.

The four sidebar views are **Project & Targets**, **Simulator & Wayland**, **Apple Signing & Release**, **Toolchain & Diagnostics**.

The nine Xcode Workspace sections are **General & Build Settings**, **Signing & Capabilities**, **Targets & Resources**, **Swift Packages**, **Compliance & Privacy**, **Simulator & Wayland**, **Diagnostics**, **Organizer & App Store Connect**, **Toolchain & Ecosystem**.

For interactive simulation, run **Launch Native Wayland Simulator**
(`blackburn.launchWaylandSimulator`) or **Open Simulator.app** (`blackburn.openSimulator`).
Both prepare the native viewer with:

```bash
blackburn up --mode=local --wait=simulator
blackburn view set native
blackburn sim up
```

Use the invoking user's Wayland session. Resolve reported restart requirements explicitly.
**Start Headless macOS VM** (`blackburn.startHeadless`) uses
`blackburn up --mode=headless --wait=simulator` for automation without a viewer.
**Stop macOS VM** (`blackburn.stopVm`) runs `blackburn down`; closing the workspace panel leaves
it running. The extension calls the CLI directly. Configure `blackburn.binaryPath` and
`blackburn.defaultMode` (`local` or `headless`) as needed.

Use **Diagnostics** for crash and profile controls. For structured crash inspection, run
`blackburn crash list --dir=./MyApp --json`; retain the symbolication and profiling workflow above.
**Generate VS Code Launch/Tasks & buildServer.json** (`blackburn.generateIdeConfig`) generates
IDE configuration and, for native projects, the LSP descriptor.
