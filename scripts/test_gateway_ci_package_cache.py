from datetime import datetime, timezone
import hashlib
from pathlib import Path
import subprocess
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch

import gateway_ci_package_cache as package
import gateway_ci_trial as trial


SOURCE = Path(__file__).resolve().parent.parent
NOW = datetime(2026, 12, 15, tzinfo=timezone.utc)
PLUGIN = "Linux-X64-go1.27.5-ubuntu26-build-v3-plugin-2026-W51"
RUN = {"ref": "refs/heads/nrbrd/gateway-ci-cache-f930fb5e/p01-a", "candidate": trial.CACHE_CANDIDATE,
       "launch": "1" * 40, "run": "27", "attempt": "1"}


class PackageCacheTests(unittest.TestCase):
    def setUp(self):
        scratch = tempfile.TemporaryDirectory(prefix=".gateway-ci-cache-test-", dir=SOURCE)
        self.addCleanup(scratch.cleanup)
        self.root = Path(scratch.name)
        self.home = self.root / "home"
        self.writer = self.home / ".cache/go-build"
        self.writer.parent.mkdir(parents=True)
        self.temp = self.root / "runner-temp"
        self.temp.mkdir()

    def seed(self):
        self.writer.mkdir()
        body = b"plugin compile input"
        data_id = hashlib.sha256(body).hexdigest()
        entry = self.writer / data_id[:2] / (data_id + "-d")
        entry.parent.mkdir()
        entry.write_bytes(body)
        action_id = "a" * 64
        action = self.writer / "aa" / (action_id + "-a")
        action.parent.mkdir(exist_ok=True)
        action.write_text(f"v1 {action_id} {data_id} {len(body):20d} {1:20d}\n")
        return entry

    def bundle(self):
        announced = []
        bundle = package.preserve_writer(self.writer, self.temp, announced.append)
        self.assertEqual([bundle], announced)
        return bundle

    def test_writer_path_matches_save_version_and_rejects_staged_alias(self):
        self.assertEqual(PLUGIN, package.plugin_key(NOW))
        with self.assertRaisesRegex(ValueError, "cache week has ended"):
            package.plugin_key(datetime(2026, 12, 21, tzinfo=timezone.utc))
        self.writer.parent.rmdir()
        self.assertEqual(self.writer, package.writer_path(str(self.writer), self.home, self.temp))
        self.assertTrue(self.writer.parent.is_dir())
        self.assertFalse(self.writer.exists())
        with self.assertRaisesRegex(ValueError, "canonical writer path"):
            package.writer_path(str(self.temp / "go-build"), self.home, self.temp)
        def version(path):
            return hashlib.sha256(f"{path}|zstd-without-long|1.0".encode()).hexdigest()
        self.assertEqual("523652564e88043e86cdfc9972e7c5aeb8c931ab95bd29448b10984a94d19d94",
                         version("/home/runner/.cache/go-build"))
        self.assertNotEqual(version(str(self.writer)), version(str(self.temp / "go-build")))

    def test_move_plugin_seed_and_keep_later_native_restore_separate(self):
        self.writer.mkdir()
        stock = self.writer / "README"
        stock.write_text("stock cache")
        (self.writer / "00").mkdir()
        stock_inode = stock.stat().st_ino
        bundle = self.bundle()
        self.assertFalse(self.writer.exists())
        entry = self.seed()
        before = entry.stat().st_ino
        staged = package.stage_seed(self.writer, bundle, PLUGIN, PLUGIN, "true", PLUGIN)
        self.assertFalse(self.writer.exists())
        self.assertEqual(before, (staged / entry.relative_to(self.writer)).stat().st_ino)
        package.resume_writer(self.writer, bundle)
        self.assertEqual(stock_inode, stock.stat().st_ino)
        self.assertEqual("stock cache", stock.read_text())
        new_entry = self.writer / "native-object"
        new_entry.write_text("native compile input")
        base = {"GITHUB_SHA": RUN["launch"], "GOCACHE": str(self.writer)}
        env, key = package.package_environment({**base, "STAGED_SEED": str(staged), "STAGED_KEY": PLUGIN}, "b", self.temp, PLUGIN)
        self.assertEqual(str(staged), env["GOCACHE"])
        self.assertEqual(PLUGIN, key)
        self.assertEqual(trial.CACHE_CANDIDATE, env["GITHUB_SHA"])
        self.assertEqual(str(self.writer), base["GOCACHE"])
        self.assertEqual(RUN["launch"], base["GITHUB_SHA"])
        env, key = package.package_environment(base, "a", self.temp, PLUGIN)
        self.assertEqual(str(self.writer), env["GOCACHE"])
        self.assertIsNone(key)
        package.cleanup_bundle(self.writer, bundle)
        self.assertFalse(staged.parent.exists())
        self.assertEqual("native compile input", new_entry.read_text())
        with self.assertRaisesRegex(ValueError, "trial-owned"):
            package.owned_bundle(str(self.writer), self.temp)

    def test_missing_stale_wrong_or_partial_seed_cannot_be_timed(self):
        bundle = self.bundle()
        for requested, matched, hit in ((PLUGIN, "", ""), (PLUGIN, PLUGIN.replace("plugin", "native"), "true"),
                                        (PLUGIN, PLUGIN.replace("W51", "W50"), "false"),
                                        (PLUGIN.replace("W51", "W50"), PLUGIN.replace("W51", "W50"), "true")):
            with self.subTest(matched=matched, hit=hit), self.assertRaisesRegex(ValueError, "trial is ineligible"):
                package.stage_seed(self.writer, bundle, requested, matched, hit, PLUGIN)
        entry = self.seed()
        original = entry.read_bytes()
        entry.write_bytes(b"x" * len(original))
        with self.assertRaisesRegex(ValueError, "no intact Go action/data pair"):
            package.stage_seed(self.writer, bundle, PLUGIN, PLUGIN, "true", PLUGIN)
        entry.write_bytes(original)
        (self.writer / "ab").mkdir()
        action = next((self.writer / "aa").glob("*-a"))
        wrong_shard = self.writer / "ab" / action.name
        action.rename(wrong_shard)
        with self.assertRaisesRegex(ValueError, "no intact Go action/data pair"):
            package.stage_seed(self.writer, bundle, PLUGIN, PLUGIN, "true", PLUGIN)
        wrong_shard.rename(action)
        metadata = action.read_bytes()
        shifted = metadata[:133] + b" " + metadata[133:154] + metadata[155:]
        self.assertEqual(len(metadata), len(shifted))
        action.write_bytes(shifted)
        with self.assertRaisesRegex(ValueError, "no intact Go action/data pair"):
            package.stage_seed(self.writer, bundle, PLUGIN, PLUGIN, "true", PLUGIN)
        action.write_bytes(metadata)
        staged = package.stage_seed(self.writer, bundle, PLUGIN, PLUGIN, "true", PLUGIN)
        (staged / entry.relative_to(self.writer)).unlink()
        with self.assertRaisesRegex(ValueError, "no intact Go action/data pair"):
            package.package_environment({"STAGED_KEY": PLUGIN, "STAGED_SEED": str(staged)}, "b", self.temp, PLUGIN)
        with self.assertRaisesRegex(ValueError, "no exact staged plugin seed"):
            package.package_environment({}, "b", self.temp, PLUGIN)
        with self.assertRaisesRegex(ValueError, "control received"):
            package.package_environment({"STAGED_KEY": PLUGIN}, "a", self.temp, PLUGIN)

    def test_live_cache_and_symlinks_are_not_touched(self):
        bundle = self.bundle()
        entry = self.seed()
        with self.assertRaisesRegex(ValueError, "clobber"):
            package.resume_writer(self.writer, bundle)
        alias = self.root / "alias"
        alias.symlink_to(self.home, target_is_directory=True)
        with self.assertRaisesRegex(ValueError, "unsafe cache path"):
            package.writer_path(str(alias / ".cache/go-build"), alias, self.temp)
        (self.writer / "linked").symlink_to(entry)
        with self.assertRaisesRegex(ValueError, "unsafe file"):
            package.stage_seed(self.writer, bundle, PLUGIN, PLUGIN, "true", PLUGIN)
        self.assertTrue(entry.exists())
        with (patch.object(package, "checked_path", return_value=self.writer),
              patch.object(Path, "is_dir", return_value=True),
              patch.object(Path, "stat", autospec=True, side_effect=lambda path: SimpleNamespace(st_dev=int(path == self.temp))),
              self.assertRaisesRegex(ValueError, "share a filesystem")):
            package.writer_path(str(self.writer), self.home, self.temp)

    def test_output_failure_leaves_writer_and_does_not_leak_staging(self):
        entry = self.seed()
        def reject(_):
            raise OSError("output failed")
        with self.assertRaisesRegex(OSError, "output failed"):
            package.preserve_writer(self.writer, self.temp, reject)
        self.assertTrue(entry.exists())
        self.assertEqual([], list(self.temp.iterdir()))

    def test_failed_restore_preserves_initial_writer_and_control_resumes_it(self):
        entry = self.seed()
        before = entry.stat().st_ino
        bundle = self.bundle()
        package.resume_writer(self.writer, bundle)
        self.assertEqual(before, entry.stat().st_ino)
        package.cleanup_bundle(self.writer, bundle)
        bundle = self.bundle()
        self.writer.mkdir()
        partial = self.writer / "incomplete"
        partial.write_text("partial restoration")
        package.cleanup_bundle(self.writer, bundle)
        self.assertEqual(before, entry.stat().st_ino)
        self.assertFalse(partial.exists())
        self.assertFalse(bundle.exists())

    def test_initially_absent_writer_is_rolled_back_only_before_native_resume(self):
        bundle = self.bundle()
        self.writer.mkdir()
        (self.writer / "partial").write_text("partial restoration")
        package.cleanup_bundle(self.writer, bundle)
        self.assertFalse(self.writer.exists())
        self.assertFalse(bundle.exists())
        bundle = self.bundle()
        package.resume_writer(self.writer, bundle)
        self.writer.mkdir()
        native = self.writer / "native"
        native.write_text("legitimate native archive")
        package.cleanup_bundle(self.writer, bundle)
        self.assertEqual("legitimate native archive", native.read_text())
        self.assertFalse(bundle.exists())

    def test_failed_rename_leaves_writer_for_cleanup(self):
        bundle = self.bundle()
        entry = self.seed()
        with patch.object(Path, "rename", side_effect=OSError("denied")), self.assertRaises(OSError):
            package.stage_seed(self.writer, bundle, PLUGIN, PLUGIN, "true", PLUGIN)
        self.assertTrue(entry.exists())
        self.assertEqual(["initially-absent"], [item.name for item in bundle.iterdir()])

    def test_package_must_be_fresh_and_source_clean_even_on_failure(self):
        dist = self.root / "ai-gateway/dist"
        dist.mkdir(parents=True)
        with patch.object(package, "verify_source"), patch.object(subprocess, "run") as command:
            with self.assertRaisesRegex(ValueError, "stale or linked"):
                package.build(self.root, self.temp, RUN, {}, PLUGIN)
            command.assert_not_called()
        dist.rmdir()
        dist.symlink_to(self.temp / "absent")
        with patch.object(package, "verify_source"), self.assertRaisesRegex(ValueError, "stale or linked"):
            package.build(self.root, self.temp, RUN, {}, PLUGIN)
        dist.unlink()
        with patch.object(subprocess, "check_output", side_effect=[RUN["candidate"], b"?? stray"]), patch.object(subprocess, "run") as command:
            with self.assertRaisesRegex(ValueError, "clean pinned candidate"):
                package.build(self.root, self.temp, RUN, {}, PLUGIN)
            command.assert_not_called()
        with patch.object(package, "verify_source"), patch.object(subprocess, "run", side_effect=subprocess.CalledProcessError(1, "mise")):
            with self.assertRaises(subprocess.CalledProcessError):
                package.build(self.root, self.temp, RUN, {}, PLUGIN)
        self.assertFalse((self.temp / "package-build.json").exists())

    def test_receipt_hashes_both_clean_candidate_backends(self):
        dist = self.root / "ai-gateway/dist"
        dist.mkdir(parents=True)
        (dist / "SOURCE_REVISION").write_text(RUN["candidate"] + "\n")
        (dist / "plugin.json").write_text('{"executable":"gpx_aigateway"}')
        (dist / "module.js").write_text("frontend")
        def build_info(argv, **_):
            arch = argv[-1].rsplit("_", 1)[1]
            return f"\tbuild\tGOOS=linux\n\tbuild\tGOARCH={arch}\n\tbuild\tvcs.revision={RUN['candidate']}\n\tbuild\tvcs.modified=false\n"
        for arch in ("amd64", "arm64"):
            (dist / f"gpx_aigateway_linux_{arch}").write_text(arch)
        with patch.object(subprocess, "check_output", side_effect=build_info):
            result = package.package_receipt(self.root, RUN, None)
            self.assertEqual(RUN["candidate"], result["candidate"])
            for arch in ("amd64", "arm64"):
                self.assertEqual("sha256:" + hashlib.sha256(arch.encode()).hexdigest(), result["package"][arch])
        with patch.object(subprocess, "check_output", side_effect=lambda argv, **kw: build_info(argv, **kw).replace("GOARCH=arm64", "GOARCH=amd64")):
            with self.assertRaisesRegex(ValueError, "wrong binary provenance"):
                package.package_receipt(self.root, RUN, None)
        (dist / "SOURCE_REVISION").write_text(RUN["launch"] + "\n")
        with self.assertRaisesRegex(ValueError, "wrong package source"):
            package.package_receipt(self.root, RUN, None)

    def test_direct_summary_rejects_missing_entries_or_failed_exit(self):
        workflow = (SOURCE / ".github/workflows/gateway-ci-ab.yml").read_text()
        summary = workflow.split("name: Conformance test summary", 1)[1].split("run: |\n", 1)[1].split("\n  packaged:", 1)[0]
        for passed, failed, code in ((579, 0, 0), (0, 0, 0), (578, 0, 0), (579, 1, 0), (579, 0, 1)):
            with self.subTest(passed=passed, failed=failed, code=code):
                (self.temp / "direct.log").write_text("--- PASS: Example/sub\n" * passed + "--- FAIL: Example/sub\n" * failed)
                result = subprocess.run(["bash", "-e", "-c", summary],
                                        env={"RUNNER_TEMP": str(self.temp), "GITHUB_STEP_SUMMARY": str(self.temp / "summary"),
                                             "EXIT_CODE": str(code)}, text=True, capture_output=True)
                self.assertEqual((passed, failed, code) == (579, 0, 0), result.returncode == 0)
                self.assertIn(f"subtest entries: {passed} passed, {failed} failed", result.stdout)

    def test_atomic_evidence_neither_clobbers_nor_exposes_partial_json(self):
        out = self.temp / "index.json"
        trial.write_json(out, {"run": 1})
        with self.assertRaises(FileExistsError):
            trial.write_json(out, {"run": 2})
        self.assertEqual({"run": 1}, trial.read_json(out))
        with self.assertRaises(ValueError):
            trial.write_json(self.temp / "partial.json", {"bad": float("nan")})
        self.assertEqual([out], list(self.temp.iterdir()))


if __name__ == "__main__":
    unittest.main()
