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
NATIVE = "Linux-X64-go1.27.5-ubuntu26-build-v3-native-2026-W51"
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
        directory = self.writer / "ab"
        directory.mkdir()
        entry = directory / ("a" * 64 + "-d")
        entry.write_text("plugin compile input")
        return entry

    def test_writer_path_matches_save_version_and_rejects_staged_alias(self):
        self.assertEqual((PLUGIN, NATIVE), package.cache_keys(NOW))
        self.assertEqual(self.writer, package.writer_path(str(self.writer), self.home, self.temp))
        package.empty_writer(self.writer)
        with self.assertRaisesRegex(ValueError, "canonical writer path"):
            package.writer_path(str(self.temp / "go-build"), self.home, self.temp)
        def version(path):
            return hashlib.sha256(f"{path}|zstd-without-long|1.0".encode()).hexdigest()
        self.assertEqual("523652564e88043e86cdfc9972e7c5aeb8c931ab95bd29448b10984a94d19d94",
                         version("/home/runner/.cache/go-build"))
        self.assertNotEqual(version(str(self.writer)), version(str(self.temp / "go-build")))

    def test_move_plugin_seed_and_keep_later_native_restore_separate(self):
        entry = self.seed()
        before = entry.stat().st_ino
        staged = package.stage_seed(self.writer, self.temp, PLUGIN, PLUGIN, "true", PLUGIN)
        self.assertFalse(self.writer.exists())
        self.assertEqual(before, (staged / entry.relative_to(self.writer)).stat().st_ino)
        new_entry = self.seed()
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
        package.remove_seed(str(staged), self.temp)
        self.assertFalse(staged.parent.exists())
        self.assertEqual("native compile input", new_entry.read_text())
        with self.assertRaisesRegex(ValueError, "trial-owned"):
            package.remove_seed(str(self.writer), self.temp)

    def test_missing_stale_wrong_or_partial_seed_cannot_be_timed(self):
        for requested, matched, hit in ((PLUGIN, "", ""), (PLUGIN, NATIVE, "true"),
                                        (PLUGIN, PLUGIN.replace("W51", "W50"), "false"),
                                        (PLUGIN.replace("W51", "W50"), PLUGIN.replace("W51", "W50"), "true")):
            with self.subTest(matched=matched, hit=hit), self.assertRaisesRegex(ValueError, "trial is ineligible"):
                package.stage_seed(self.writer, self.temp, requested, matched, hit, PLUGIN)
        self.writer.mkdir()
        with self.assertRaisesRegex(ValueError, "no Go cache objects"):
            package.stage_seed(self.writer, self.temp, PLUGIN, PLUGIN, "true", PLUGIN)
        with self.assertRaisesRegex(ValueError, "no exact staged plugin seed"):
            package.package_environment({}, "b", self.temp, PLUGIN)
        with self.assertRaisesRegex(ValueError, "control received"):
            package.package_environment({"STAGED_KEY": PLUGIN}, "a", self.temp, PLUGIN)
        self.assertEqual([], list(self.temp.iterdir()))

    def test_live_cache_and_symlinks_are_not_touched(self):
        entry = self.seed()
        with self.assertRaisesRegex(ValueError, "clobber"):
            package.empty_writer(self.writer)
        alias = self.root / "alias"
        alias.symlink_to(self.home, target_is_directory=True)
        with self.assertRaisesRegex(ValueError, "unsafe cache path"):
            package.writer_path(str(alias / ".cache/go-build"), alias, self.temp)
        (self.writer / "linked").symlink_to(entry)
        with self.assertRaisesRegex(ValueError, "unsafe file"):
            package.stage_seed(self.writer, self.temp, PLUGIN, PLUGIN, "true", PLUGIN)
        self.assertTrue(entry.exists())
        with (patch.object(package, "checked_path", return_value=self.writer),
              patch.object(Path, "is_dir", return_value=True),
              patch.object(Path, "stat", autospec=True, side_effect=lambda path: SimpleNamespace(st_dev=int(path == self.temp))),
              self.assertRaisesRegex(ValueError, "share a filesystem")):
            package.writer_path(str(self.writer), self.home, self.temp)

    def test_failed_rename_leaves_writer_and_does_not_leak_staging(self):
        entry = self.seed()
        with patch.object(Path, "rename", side_effect=OSError("denied")), self.assertRaises(OSError):
            package.stage_seed(self.writer, self.temp, PLUGIN, PLUGIN, "true", PLUGIN)
        self.assertTrue(entry.exists())
        self.assertEqual([], list(self.temp.iterdir()))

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
