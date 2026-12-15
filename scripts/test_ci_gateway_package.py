import hashlib
import io
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tarfile
import tempfile
import unittest

from ci_gateway_package import regular_entry


SCRIPT = Path(__file__).with_name("ci_gateway_package.py").resolve()
FILES = [
    "LICENSE", "module.js", "module.js.map", "app-sdk-manifest.json",
    "licenses/grafana-ai-gateway/NOTICE", "licenses/grafana-ai-sdk/LICENSE", "licenses/grafana-ai-sdk/NOTICE",
    "licenses/frontend/THIRD_PARTY_MODULES.txt", "licenses/frontend/modules/frontend@1/LICENSE",
    *(f"licenses/backend-linux_{arch}/THIRD_PARTY_MODULES.txt" for arch in ("amd64", "arm64")),
]


class CandidatePackageTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        temp = tempfile.TemporaryDirectory()
        cls.addClassCleanup(temp.cleanup)
        cls.root = Path(temp.name)
        cls.repo = cls.root / "repository"
        cls.repo.mkdir()
        cls.dist = cls.root / "dist"
        cls.dist.mkdir()
        cls.env = dict(os.environ, GITHUB_RUN_ID="1234", GITHUB_RUN_ATTEMPT="2", GOWORK="off", GOFLAGS="",
                       GOPROXY="off", GOSUMDB="off", CGO_ENABLED="0")
        subprocess.run(["git", "init", "-q", "--template="], cwd=cls.repo, check=True)
        (cls.repo / "go.mod").write_text("module example.net/candidate-test\n\ngo 1.25\n")
        (cls.repo / "main.go").write_text("package main\n\nfunc main() {}\n")
        subprocess.run(["git", "add", "go.mod", "main.go"], cwd=cls.repo, check=True)
        subprocess.run(["git", "-c", "user.name=CI", "-c", "user.email=ci@example.net",
                        "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null",
                        "commit", "-qm", "candidate"], cwd=cls.repo, check=True)
        revision = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=cls.repo, text=True).strip()
        cls.env["GITHUB_SHA"] = revision
        for name in FILES:
            path = cls.dist / name
            path.parent.mkdir(exist_ok=True, parents=True)
            path.write_text(f"test payload for {name}\n")
        (cls.dist / "licenses/frontend/modules/frontend@1/LICENSE").chmod(0o444)
        (cls.dist / "plugin.json").write_text('{"id":"grafana-aigateway-app","executable":"gpx_aigateway"}\n')
        (cls.dist / "SOURCE_REVISION").write_text(revision + "\n")
        for arch in ("amd64", "arm64"):
            subprocess.run(["go", "build", "-buildvcs=true", "-trimpath", "-o",
                            cls.dist / f"gpx_aigateway_linux_{arch}", "."],
                           cwd=cls.repo, env=dict(cls.env, GOOS="linux", GOARCH=arch), check=True)
        cls.archive = cls.root / "candidate.tar"
        result = cls.command("pack", cls.archive, cls.dist)
        if result.returncode != 0:
            raise AssertionError(result.stderr)
        cls.sha256 = result.stdout.strip()

    @classmethod
    def command(cls, *args, env=None):
        return subprocess.run([sys.executable, SCRIPT, *args], cwd=cls.repo, env=dict(cls.env, **(env or {})),
                              capture_output=True, text=True)

    def test_exact_package_is_independently_restored_and_verified(self):
        with tempfile.TemporaryDirectory(dir=self.root) as tmp:
            for name in ("playwright", "providerwire"):
                staged = Path(tmp) / name
                result = self.command("stage", self.archive, staged, self.sha256)
                self.assertEqual(result.returncode, 0, result.stderr)
                for path in self.dist.rglob("*"):
                    if path.is_file():
                        copy = staged / path.relative_to(self.dist)
                        self.assertEqual(path.read_bytes(), copy.read_bytes(), copy.name)
                        self.assertEqual(path.stat().st_mode, copy.stat().st_mode, copy.name)
                mounted = Path(tmp) / f"mounted-{name}"
                shutil.copytree(staged, mounted)
                result = self.command("verify", self.archive, mounted, self.sha256)
                self.assertEqual(result.returncode, 0, result.stderr)

    def test_gateway_command_verifies_the_actual_staged_copy(self):
        image_module = (SCRIPT.parent.parent / "test/conformance/tools/gateway-image.mts").as_uri()
        script = """
import { writeFileSync } from "node:fs";
import { join } from "node:path";
const { stagePlugin, verifyStagedCandidate } = await import(process.argv[1]);
const [, , source, target, mutate] = process.argv;
stagePlugin(source, target);
if (mutate === "true") writeFileSync(join(target, "module.js"), "wrong frontend bytes");
await verifyStagedCandidate(target, process.cwd(), new AbortController().signal);
"""
        with tempfile.TemporaryDirectory(dir=self.root) as tmp:
            source = Path(tmp) / "restored"
            result = self.command("stage", self.archive, source, self.sha256)
            self.assertEqual(result.returncode, 0, result.stderr)
            for index, (mutate, attempt, error) in enumerate([
                ("false", "2", None),
                ("true", "2", "staged candidate bytes do not match: dist/module.js"),
                ("false", "3", "different run, attempt, or revision"),
            ]):
                with self.subTest(mutate=mutate, attempt=attempt):
                    env = dict(self.env, GITHUB_RUN_ATTEMPT=attempt,
                               AI_GATEWAY_CANDIDATE_TAR=str(self.archive), AI_GATEWAY_CANDIDATE_TAR_SHA256=self.sha256)
                    result = subprocess.run(
                        ["node", "--input-type=module", "--eval", script,
                         image_module, source, Path(tmp) / f"mounted-{index}", mutate],
                        cwd=self.repo, env=env, capture_output=True, text=True,
                    )
                    if error is None:
                        self.assertEqual(result.returncode, 0, result.stderr)
                    else:
                        self.assertNotEqual(result.returncode, 0)
                        self.assertIn(error, result.stderr)

    def test_rejects_unavailable_stale_or_mismatched_artifacts(self):
        with tempfile.TemporaryDirectory(dir=self.root) as tmp:
            staged = Path(tmp) / "unverified"
            for archive, digest, env, reason in [
                (self.root / "missing.tar", self.sha256, {}, "No such file"),
                (self.archive, "0" * 64, {}, "producer digest"),
                (self.archive, "", {}, "producer digest"),
                (self.archive, self.sha256, {"GITHUB_RUN_ID": "1235"}, "different run, attempt, or revision"),
                (self.archive, self.sha256, {"GITHUB_RUN_ATTEMPT": "3"}, "different run, attempt, or revision"),
                (self.archive, self.sha256, {"GITHUB_SHA": "a" * 40}, "checkout does not match"),
            ]:
                with self.subTest(reason=reason, env=env):
                    result = self.command("stage", archive, staged, digest, env=env)
                    self.assertNotEqual(result.returncode, 0)
                    self.assertIn(reason, result.stderr)
                    self.assertFalse(staged.exists())

    def test_rejects_drift_in_consumed_staging(self):
        with tempfile.TemporaryDirectory(dir=self.root) as tmp:
            for index, (name, mode) in enumerate([
                ("module.js", "content"),
                ("licenses/frontend/modules/frontend@1/LICENSE", "missing"),
                ("gpx_aigateway_linux_amd64", "mode"),
                ("gpx_aigateway_linux_arm64", "mode"),
                ("gpx_aigateway_linux_arm64", "symlink"),
            ]):
                with self.subTest(file=name, mode=mode):
                    staged = Path(tmp) / f"staged-{index}"
                    result = self.command("stage", self.archive, staged, self.sha256)
                    self.assertEqual(result.returncode, 0, result.stderr)
                    path = staged / name
                    if mode == "content":
                        path.write_text("different bytes")
                    elif mode == "mode":
                        path.chmod(0o644)
                    else:
                        path.unlink()
                        if mode == "symlink":
                            path.symlink_to(self.dist / name)
                    result = self.command("verify", self.archive, staged, self.sha256)
                    self.assertNotEqual(result.returncode, 0)
                    self.assertIn("staged candidate", result.stderr)

    def test_rejects_wrong_backend_architecture_and_source_marker(self):
        with tempfile.TemporaryDirectory(dir=self.root) as tmp:
            fixture = Path(tmp) / "dist"
            shutil.copytree(self.dist, fixture)
            archive = Path(tmp) / "bad.tar"
            shutil.copy2(fixture / "gpx_aigateway_linux_amd64", fixture / "gpx_aigateway_linux_arm64")
            result = self.command("pack", archive, fixture)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("gpx_aigateway_linux_arm64 does not have clean Go build settings", result.stderr)
            self.assertFalse(archive.exists())
            (fixture / "SOURCE_REVISION").write_text("local-unverified: development build from an unverified working tree\n")
            result = self.command("pack", archive, fixture)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("SOURCE_REVISION does not match", result.stderr)

    def test_rejects_modes_outside_posix_permissions(self):
        for mode in (-1, 0o1000, 0o100644):
            with self.subTest(mode=oct(mode)):
                entry = tarfile.TarInfo("dist/module.js")
                entry.mode = mode
                with self.assertRaisesRegex(ValueError, "unsupported candidate archive entry"):
                    regular_entry(entry)

    def test_rejects_ambiguous_or_non_regular_archive_members(self):
        with tempfile.TemporaryDirectory(dir=self.root) as tmp:
            for index, (name, kind, reason) in enumerate([
                ("dist/plugin.json", tarfile.REGTYPE, "unexpected candidate archive path"),
                ("dist/../surprise", tarfile.REGTYPE, "unexpected candidate archive path"),
                ("dist/alias", tarfile.SYMTYPE, "unsupported candidate archive entry"),
            ]):
                with self.subTest(name=name):
                    archive = Path(tmp) / f"candidate-{index}.tar"
                    staged = Path(tmp) / "staged"
                    shutil.copyfile(self.archive, archive)
                    with tarfile.open(archive, "a") as bundle:
                        entry = tarfile.TarInfo(name)
                        entry.type = kind
                        entry.linkname = "plugin.json" if kind == tarfile.SYMTYPE else ""
                        bundle.addfile(entry, io.BytesIO())
                    digest = hashlib.sha256(archive.read_bytes()).hexdigest()
                    result = self.command("stage", archive, staged, digest)
                    self.assertNotEqual(result.returncode, 0)
                    self.assertIn(reason, result.stderr)
                    self.assertFalse(staged.exists())
