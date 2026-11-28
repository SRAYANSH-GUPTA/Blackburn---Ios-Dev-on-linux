import argparse
import importlib.util
import json
from pathlib import Path
import shlex
import subprocess
import tempfile
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location(
    "hotreload", Path(__file__).with_name("blackburn-hotreload.py"))
hr = importlib.util.module_from_spec(spec)
spec.loader.exec_module(hr)


class HotReloadTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(prefix="blackburn test ")
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        self.source = self.root / "Sources" / "My View.swift"
        self.source.parent.mkdir()
        self.source.write_text("struct View {}")
        self.other = self.source.parent / "Other.swift"
        self.other.write_text("")
        self.out = self.root / "session"
        self.index = self.root / "index.json"
        self.recipe = {
            "tool": "/Xcode Toolchain/swift-frontend",
            "args": ["-frontend", "-c", "-primary-file", str(self.source),
                     "-primary-file", str(self.other), "-Onone", "-parse-as-library",
                     "-module-name", "App", "-target", "x86_64-apple-ios16.0-simulator",
                     "-sdk", "/SDK path", "-F", "/Framework path", "-I", "/Modules",
                     "-Xcc", "-DDEBUG=1", "-o", "/old.o"],
            "arch": "x86_64", "sdk": "/SDK path", "target": "x86_64-apple-ios16.0-simulator",
            "framework_search_paths": ["/Framework path"], "library_search_paths": ["/Library path"],
        }
        hr.atomic_json(self.index, {"workspace": str(self.root),
                                   "files": {str(self.source): self.recipe}})
        self.opts = argparse.Namespace(index=str(self.index), file=str(self.source),
                                       seq=7, out_dir=str(self.out), ack_timeout=0.05)

    def test_extract_quoted_paths_responses_filelist(self):
        response = self.root / "arguments response"
        filelist = self.root / "sources list"
        filelist.write_text(str(self.source) + "\n" + str(self.other) + "\n")
        args = ["-frontend", "-c", "-filelist", str(filelist),
                "-primary-file", str(self.source), "-target",
                self.recipe["target"], "-sdk", "/SDK path", "-module-name", "App",
                "-F/Framework path", "-I", "/Modules", "-L", "/Library path"]
        response.write_text(shlex.join(args))
        log = self.root / "build.log"
        log.write_text("warning: ignored\n" + shlex.join(
            [self.recipe["tool"], "@" + str(response)]) + "\n")
        result = hr.extract_index(argparse.Namespace(
            log=str(log), workspace=str(self.root), out=str(self.index)))
        self.assertTrue(result["ok"])
        self.assertEqual(result["files_indexed"], 1)
        index = json.loads(self.index.read_text())
        recipe = index["files"]["Sources/My View.swift"]
        self.assertIn(str(self.other), recipe["args"])
        self.assertNotIn("-filelist", recipe["args"])
        self.assertFalse(any(a.startswith("@") for a in recipe["args"]))
        self.assertEqual(recipe["framework_search_paths"], ["/Framework path"])
        self.assertEqual(recipe["library_search_paths"], ["/Library path"])

    def test_extract_swiftc_frontend(self):
        log = self.root / "build.log"
        log.write_text(shlex.join(["swiftc"] + self.recipe["args"]) + "\n" +
                       "swiftc -emit-module ignored.swift\n")
        result = hr.extract_index(argparse.Namespace(
            log=str(log), workspace=str(self.root), out=str(self.index)))
        self.assertEqual(result["files_indexed"], 2)

    def test_incremental_index_retains_existing_recipes_and_drops_deleted_files(self):
        log = self.root / "build.log"
        log.write_text(shlex.join([self.recipe["tool"]] + self.recipe["args"]))
        opts = argparse.Namespace(log=str(log), workspace=str(self.root), out=str(self.index))
        self.assertEqual(hr.extract_index(opts)["files_indexed"], 2)
        log.write_text("Build completed with no Swift compilation\n")
        self.assertEqual(hr.extract_index(opts)["files_indexed"], 2)
        self.other.unlink()
        self.assertEqual(hr.extract_index(opts)["files_indexed"], 1)

    def test_recursive_response_rejected(self):
        response = self.root / "cycle"
        response.write_text("@" + shlex.quote(str(response)))
        with self.assertRaises(ValueError):
            hr.expand_args(["@" + str(response)], str(self.root))

    def test_recompile_rewrites_outputs_and_primary(self):
        recipe = dict(self.recipe)
        recipe["args"] = recipe["args"] + [str(self.other)] + sum(
            ([flag, "/old"] for flag in sorted(hr.OUTPUT_FLAGS - {"-o"})), []) + [
                "-emit-module", "-O", "-emit-object", "-output-file-map=/old"]
        command = hr.compile_command(recipe, str(self.source), self.out / "eval_7.o", str(self.root))
        self.assertEqual(command.count("-primary-file"), 1)
        self.assertEqual(command.count(str(self.source)), 1)
        self.assertEqual(command.count(str(self.other)), 1)
        self.assertEqual(command.count("-o"), 1)
        self.assertEqual(command.count("-c"), 1)
        self.assertEqual(command.count("-Onone"), 1)
        self.assertIn("-parse-as-library", command)
        self.assertIn("-Xcc", command)
        self.assertIn("/Modules", command)
        self.assertNotIn("/old", command)
        self.assertNotIn("-O", command)
        self.assertEqual(command[-1], str(self.out / "eval_7.o"))

    def test_missing_file_fallback(self):
        self.opts.file = "Missing.swift"
        with patch.object(hr, "run") as run:
            self.assertEqual(hr.recompile(self.opts)["fallback_reason"], "file_not_in_index")
            run.assert_not_called()

    def test_compiler_error_no_link_or_trigger(self):
        with patch.object(hr, "run", return_value=subprocess.CompletedProcess([], 1, "", "syntax error")) as run:
            result = hr.recompile(self.opts)
        self.assertTrue(result["compile_error"])
        self.assertEqual(result["error"], "syntax error")
        self.assertEqual(run.call_count, 1)
        self.assertFalse((self.out / "trigger.json").exists())

    def test_link_failure(self):
        with patch.object(hr, "run", side_effect=[
            subprocess.CompletedProcess([], 0, "", ""),
            subprocess.CompletedProcess([], 1, "", "link error"),
        ]):
            self.assertEqual(hr.recompile(self.opts)["fallback_reason"], "link_failed")

    def test_ack_polling(self):
        def acknowledge(_delay):
            hr.atomic_json(self.out / "ack.json", {"seq": 7, "ok": True,
                                                  "rebound_symbols": 4, "patched_objc_classes": 2})
        with patch.object(hr, "run", return_value=subprocess.CompletedProcess([], 0, "", "")) as run,                 patch.object(hr.time, "sleep", side_effect=acknowledge):
            result = hr.recompile(self.opts)
        self.assertTrue(result["ok"])
        self.assertEqual(result["rebound_symbols"], 4)
        self.assertEqual(result["patched_objc_classes"], 2)
        self.assertGreaterEqual(result["compile_ms"], 0)
        self.assertGreaterEqual(result["link_ms"], 0)
        self.assertGreaterEqual(result["inject_ms"], 0)
        self.assertEqual(run.call_count, 3)
        link = run.call_args_list[1].args[0]
        self.assertIn("-Wl,-interposable", link)
        self.assertIn("/Framework path", link)
        trigger = json.loads((self.out / "trigger.json").read_text())
        self.assertEqual(trigger["dylib"], "eval_7.dylib")

    def test_ack_timeout_ignores_stale_sequence(self):
        hr.atomic_json(self.out / "ack.json", {"seq": 6, "ok": True})
        with patch.object(hr, "run", return_value=subprocess.CompletedProcess([], 0, "", "")):
            result = hr.recompile(self.opts)
        self.assertEqual(result["fallback_reason"], "ack_timeout_or_runtime_error")

    def test_runtime_ack_error(self):
        hr.atomic_json(self.out / "ack.json", {"seq": 7, "ok": False, "error": "no symbols"})
        with patch.object(hr, "run", return_value=subprocess.CompletedProcess([], 0, "", "")):
            result = hr.recompile(self.opts)
        self.assertFalse(result["ok"])
        self.assertEqual(result["error"], "no symbols")

    def test_runtime_cache_and_sdk_arch_invalidation(self):
        src = self.root / "assets"
        src.mkdir()
        for name in ("blackburn_fishhook.h", "blackburn_fishhook.c", "BlackburnHotReloadRuntime.swift"):
            (src / name).write_text(name)
        out = src / "runtime.dylib"
        out.write_bytes(b"test")
        opts = argparse.Namespace(src_dir=str(src), arch="x86_64", out=str(out))
        def fake_run(args, cwd=None):
            return subprocess.CompletedProcess(args, 0, "/SDK\n" if "--show-sdk-path" in args else "", "")
        with patch.object(hr, "run", side_effect=fake_run) as run:
            self.assertFalse(hr.ensure_runtime(opts)["cached"])
            self.assertEqual(run.call_count, 4)
            self.assertTrue(hr.ensure_runtime(opts)["cached"])
            self.assertEqual(run.call_count, 5)
            opts.arch = "arm64"
            self.assertFalse(hr.ensure_runtime(opts)["cached"])
            self.assertEqual(run.call_count, 9)

    def test_streamer_cache_source_toolchain_and_failure(self):
        source = self.root / "BlackburnSimStream.swift"
        source.write_text("first")
        out = self.root / "streamer"
        opts = argparse.Namespace(src_dir=str(self.root), out=str(out))
        toolchain = "/Xcode\n"
        failed = False
        def fake_run(args, cwd=None):
            if args == ["xcode-select", "-p"]:
                return subprocess.CompletedProcess(args, 0, toolchain, "")
            if failed:
                return subprocess.CompletedProcess(args, 1, "", "compile failed")
            self.assertEqual(args[:3], ["xcrun", "swiftc", "-O"])
            Path(args[-1]).write_bytes(source.read_bytes())
            return subprocess.CompletedProcess(args, 0, "", "")
        with patch.object(hr, "run", side_effect=fake_run) as run:
            self.assertFalse(hr.ensure_streamer(opts)["cached"])
            self.assertEqual(run.call_count, 2)
            self.assertEqual(hr.ensure_streamer(opts), {"ok": True, "cached": True, "binary": str(out)})
            self.assertEqual(run.call_count, 3)
            source.write_text("second")
            self.assertFalse(hr.ensure_streamer(opts)["cached"])
            self.assertEqual(run.call_count, 5)
            toolchain = "/OtherXcode\n"
            self.assertFalse(hr.ensure_streamer(opts)["cached"])
            self.assertEqual(run.call_count, 7)
            stamp = Path(str(out) + ".hash").read_text()
            source.write_text("broken")
            failed = True
            self.assertFalse(hr.ensure_streamer(opts)["ok"])
            self.assertEqual(out.read_bytes(), b"second")
            self.assertEqual(Path(str(out) + ".hash").read_text(), stamp)

    def test_cli_completion_is_single_json_line(self):
        result = subprocess.run(["python3", str(Path(hr.__file__)), "recompile",
                                 "--index", str(self.index), "--file", "Missing.swift",
                                 "--seq", "1", "--out-dir", str(self.out)],
                                capture_output=True, text=True, check=True)
        self.assertEqual(len(result.stdout.splitlines()), 1)
        self.assertEqual(json.loads(result.stdout)["fallback_reason"], "file_not_in_index")


if __name__ == "__main__":
    unittest.main()
