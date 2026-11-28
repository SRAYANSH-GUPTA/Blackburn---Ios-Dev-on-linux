#!/usr/bin/env python3
"""Guest-side single-file Swift compilation and injection, using only the stdlib."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import shlex
import subprocess
import sys
import tempfile
import time


def atomic_json(path, value):
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    tmp = path.with_name(path.name + ".tmp")
    tmp.write_text(json.dumps(value) + "\n")
    os.replace(tmp, path)


def run(args, cwd=None):
    return subprocess.run(args, cwd=cwd, text=True, stdout=subprocess.PIPE,
                          stderr=subprocess.PIPE, check=False)


def resolved(path, workspace):
    p = Path(path)
    return str((p if p.is_absolute() else Path(workspace) / p).resolve())


def expand_args(args, workspace, seen=None):
    seen = set() if seen is None else seen
    expanded = []
    i = 0
    while i < len(args):
        arg = args[i]
        if arg.startswith("@"):
            path = resolved(arg[1:], workspace)
            if path in seen:
                raise ValueError("recursive response file: " + path)
            expanded.extend(expand_args(shlex.split(Path(path).read_text()),
                                        workspace, seen | {path}))
        elif arg == "-filelist":
            i += 1
            if i == len(args):
                raise ValueError("missing -filelist path")
            # Xcode filelists have one unquoted path per line (spaces are literal).
            for line in Path(resolved(args[i], workspace)).read_text().splitlines():
                line = line.strip()
                if line:
                    if line.startswith(('"', "'")):
                        line = shlex.split(line)[0]
                    expanded.append(resolved(line, workspace))
        else:
            expanded.append(arg)
        i += 1
    return expanded


def flag_value(args, flag, default=""):
    try:
        return args[args.index(flag) + 1]
    except (ValueError, IndexError):
        return default


def search_paths(args, flag):
    paths = []
    i = 0
    while i < len(args):
        arg = args[i]
        if arg == flag and i + 1 < len(args):
            paths.append(args[i + 1])
            i += 1
        elif arg.startswith(flag) and len(arg) > len(flag):
            paths.append(arg[len(flag):])
        i += 1
    return paths


def extract_index(opts):
    workspace = str(Path(opts.workspace).resolve())
    files = {}
    # Incremental builds may emit no frontend commands for unchanged Swift files.
    # The coordinator discards this index when the project graph/settings change.
    try:
        previous = json.loads(Path(opts.out).read_text())
        if previous.get("workspace") == workspace:
            for recipe in previous.get("files", {}).values():
                source = recipe.get("primary_file")
                if source and Path(source).is_file():
                    files[source] = recipe
                    try:
                        files[str(Path(source).relative_to(workspace))] = recipe
                    except ValueError:
                        pass
    except (OSError, ValueError):
        pass
    for line in Path(opts.log).read_text().splitlines():
        if "swift-frontend" not in line and "swiftc" not in line:
            continue
        try:
            tokens = shlex.split(line)
        except ValueError:
            continue
        for n, token in enumerate(tokens):
            if Path(token).name not in ("swift-frontend", "swiftc"):
                continue
            args = tokens[n + 1:]
            if Path(token).name == "swiftc":
                if not args or args[0] != "-frontend":
                    continue
            args = expand_args(args, workspace)
            if "-c" not in args and "-emit-object" not in args:
                continue
            target = flag_value(args, "-target")
            if not target or "simulator" not in target:
                continue
            sources = [resolved(a, workspace) for a in args if a.endswith(".swift")]
            primaries = [resolved(args[i + 1], workspace) for i, a in enumerate(args[:-1])
                         if a == "-primary-file"]
            for source in primaries or sources:
                recipe = {
                    "tool": token, "args": args, "primary_file": source,
                    "arch": target.split("-")[0], "sdk": flag_value(args, "-sdk"),
                    "target": target, "module_name": flag_value(args, "-module-name"),
                    "framework_search_paths": search_paths(args, "-F"),
                    "library_search_paths": search_paths(args, "-L"),
                    "swiftmodule_paths": search_paths(args, "-I"),
                }
                files[source] = recipe
                try:
                    files[str(Path(source).relative_to(workspace))] = recipe
                except ValueError:
                    pass
            break
    atomic_json(opts.out, {"workspace": workspace, "files": files})
    unique = {r["primary_file"] for r in files.values()}
    first = next(iter(files.values()), {})
    return {"ok": True, "files_indexed": len(unique),
            "arch": first.get("arch", ""), "target": first.get("target", "")}


OUTPUT_FLAGS = {
    "-output-file-map", "-supplementary-output-file-map",
    "-emit-dependencies-path", "-emit-reference-dependencies-path",
    "-serialize-diagnostics-path", "-emit-module-path", "-emit-module-doc-path",
    "-emit-module-source-info-path", "-emit-objc-header-path",
    "-emit-const-values-path", "-emit-abi-descriptor-path",
    "-index-store-path", "-index-unit-output-path", "-o",
}
OUTPUT_MODES = {"-emit-module", "-emit-module-only", "-emit-dependencies",
                "-emit-reference-dependencies", "-serialize-diagnostics",
                "-emit-objc-header", "-emit-const-values", "-emit-abi-descriptor",
                "-emit-module-separately", "-whole-module-optimization",
                "-wmo", "-O", "-Osize", "-Ounchecked", "-Onone", "-c", "-emit-object"}


def compile_command(recipe, source, obj, workspace):
    original = expand_args(recipe["args"], workspace)
    args = []
    sources = set()
    i = 0
    while i < len(original):
        arg = original[i]
        if arg in OUTPUT_FLAGS:
            i += 2
            continue
        if any(arg.startswith(f + "=") for f in OUTPUT_FLAGS):
            i += 1
            continue
        if arg == "-primary-file":
            # Keep other primary inputs as ordinary typechecking inputs.
            i += 1
            if i == len(original):
                raise ValueError("missing -primary-file path")
            arg = original[i]
        if arg not in OUTPUT_MODES:
            if arg.endswith(".swift"):
                path = resolved(arg, workspace)
                if path != source and path not in sources:
                    args.append(arg)
                    sources.add(path)
            else:
                args.append(arg)
        i += 1
    args.extend(["-c", "-Onone", "-primary-file", source, "-o", str(obj)])
    return [recipe["tool"]] + args


def ensure_streamer(opts):
    toolchain = run(["xcode-select", "-p"])
    if toolchain.returncode:
        return {"ok": False, "error": toolchain.stderr}
    source = Path(opts.src_dir) / "BlackburnSimStream.swift"
    out = Path(opts.out)
    version = hashlib.sha256(source.read_bytes() + toolchain.stdout.encode()).hexdigest()
    stamp = Path(str(out) + ".hash")
    if out.exists() and stamp.exists() and stamp.read_text() == version:
        return {"ok": True, "cached": True, "binary": str(out)}
    out.parent.mkdir(parents=True, exist_ok=True)
    # Compile beside the destination so a failed rebuild preserves the cached binary.
    with tempfile.TemporaryDirectory(prefix=".streamer-", dir=out.parent) as build_dir:
        temporary = Path(build_dir) / "blackburn-sim-stream"
        result = run(["xcrun", "swiftc", "-O", "-framework", "Foundation",
                      "-framework", "CoreGraphics", "-framework", "ImageIO",
                      "-framework", "IOSurface", str(source), "-o", str(temporary)])
        if result.returncode:
            return {"ok": False, "error": result.stderr}
        temporary.replace(out)
        stamp.write_text(version)
    return {"ok": True, "cached": False, "binary": str(out)}


def ensure_runtime(opts):
    sdk_run = run(["xcrun", "--sdk", "iphonesimulator", "--show-sdk-path"])
    if sdk_run.returncode:
        return {"ok": False, "error": sdk_run.stderr}
    sdk = sdk_run.stdout.strip()
    src = Path(opts.src_dir)
    out = Path(opts.out)
    digest = hashlib.sha256()
    for name in ("blackburn_fishhook.h", "blackburn_fishhook.c",
                 "BlackburnHotReloadRuntime.swift"):
        digest.update(name.encode())
        digest.update((src / name).read_bytes())
    digest.update((sdk + "\0" + opts.arch).encode())
    version = digest.hexdigest()
    stamp = Path(str(out) + ".hash")
    if out.exists() and stamp.exists() and stamp.read_text() == version:
        return {"ok": True, "cached": True, "dylib": str(out)}
    out.parent.mkdir(parents=True, exist_ok=True)
    obj = Path(str(out) + ".o")
    commands = [
        ["xcrun", "clang", "-arch", opts.arch, "-isysroot", sdk,
         "-mios-simulator-version-min=16.0", "-c", str(src / "blackburn_fishhook.c"),
         "-o", str(obj)],
        ["xcrun", "swiftc", "-target", opts.arch + "-apple-ios16.0-simulator",
         "-sdk", sdk, "-emit-library", "-import-objc-header",
         str(src / "blackburn_fishhook.h"), str(src / "BlackburnHotReloadRuntime.swift"),
         str(obj), "-framework", "Foundation", "-framework", "UIKit",
         "-framework", "SwiftUI", "-o", str(out)],
        ["codesign", "--force", "--sign", "-", str(out)],
    ]
    for command in commands:
        result = run(command)
        if result.returncode:
            return {"ok": False, "error": result.stderr}
    stamp.write_text(version)
    return {"ok": True, "cached": False, "dylib": str(out)}


def recompile(opts):
    index = json.loads(Path(opts.index).read_text())
    workspace = index["workspace"]
    source = resolved(opts.file, workspace)
    files = index["files"]
    recipe = files.get(source) or files.get(os.path.relpath(source, workspace))
    if recipe is None:
        return {"ok": False, "fallback_reason": "file_not_in_index"}
    out = Path(opts.out_dir)
    out.mkdir(parents=True, exist_ok=True)
    obj = out / ("eval_%d.o" % opts.seq)
    dylib = out / ("eval_%d.dylib" % opts.seq)
    start = time.monotonic()
    compiled = run(compile_command(recipe, source, obj, workspace), cwd=workspace)
    compile_ms = (time.monotonic() - start) * 1000
    if compiled.returncode:
        return {"ok": False, "compile_error": True, "error": compiled.stderr}
    start = time.monotonic()
    command = ["xcrun", "clang", "-arch", recipe["arch"], "-isysroot", recipe["sdk"],
               "-target", recipe["target"], "-dynamiclib", "-undefined", "dynamic_lookup",
               "-Wl,-interposable", str(obj)]
    for flag, key in (("-F", "framework_search_paths"), ("-L", "library_search_paths")):
        for path in recipe.get(key, []):
            command.extend([flag, path])
    command.extend(["-o", str(dylib)])
    linked = run(command, cwd=workspace)
    if linked.returncode:
        return {"ok": False, "fallback_reason": "link_failed", "error": linked.stderr}
    signed = run(["codesign", "--force", "--sign", "-", str(dylib)])
    if signed.returncode:
        return {"ok": False, "fallback_reason": "link_failed", "error": signed.stderr}
    link_ms = (time.monotonic() - start) * 1000
    start = time.monotonic()
    atomic_json(out / "trigger.json", {"seq": opts.seq, "dylib": dylib.name, "file": source})
    error = "Timed out waiting for injection acknowledgement"
    while time.monotonic() - start < opts.ack_timeout:
        try:
            ack = json.loads((out / "ack.json").read_text())
            if ack.get("seq") == opts.seq:
                if ack.get("ok"):
                    return {"ok": True, "seq": opts.seq,
                            "rebound_symbols": ack.get("rebound_symbols", 0),
                            "patched_objc_classes": ack.get("patched_objc_classes", 0),
                            "compile_ms": compile_ms, "link_ms": link_ms,
                            "inject_ms": (time.monotonic() - start) * 1000}
                error = ack.get("error", "Injection failed")
                break
        except (OSError, ValueError):
            pass
        time.sleep(0.025)
    return {"ok": False, "fallback_reason": "ack_timeout_or_runtime_error", "error": error}


def main():
    parser = argparse.ArgumentParser()
    subs = parser.add_subparsers(dest="command", required=True)
    p = subs.add_parser("ensure-streamer")
    p.add_argument("--src-dir", required=True)
    p.add_argument("--out", required=True)
    p = subs.add_parser("ensure-runtime")
    p.add_argument("--src-dir", required=True)
    p.add_argument("--arch", choices=("x86_64", "arm64"), required=True)
    p.add_argument("--out", required=True)
    p = subs.add_parser("extract-index")
    p.add_argument("--log", required=True)
    p.add_argument("--workspace", required=True)
    p.add_argument("--out", required=True)
    p = subs.add_parser("recompile")
    p.add_argument("--index", required=True)
    p.add_argument("--file", required=True)
    p.add_argument("--seq", type=int, required=True)
    p.add_argument("--out-dir", required=True)
    p.add_argument("--ack-timeout", type=float, default=2.5)
    opts = parser.parse_args()
    try:
        result = {"ensure-streamer": ensure_streamer, "ensure-runtime": ensure_runtime, "extract-index": extract_index,
                  "recompile": recompile}[opts.command](opts)
    except (OSError, ValueError, KeyError, IndexError) as exc:
        result = {"ok": False, "fallback_reason": "guest_tool_error", "error": str(exc)}
    print(json.dumps(result))


if __name__ == "__main__":
    main()
