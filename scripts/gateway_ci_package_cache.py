from datetime import datetime, timezone
import hashlib
import os
from pathlib import Path
import re
import shutil
import stat
import subprocess
import sys
import tempfile

import gateway_ci_trial as trial


GO_INDEX_BYTES = 175


def checked_path(raw):
    path = Path(raw)
    trial.require(path.is_absolute() and str(path) == raw and path.resolve() == path and
                  "\n" not in raw and "\r" not in raw, "unsafe cache path")
    return path


def plugin_key(now):
    trial.require(now.strftime("%G-W%V") == trial.CACHE_WEEK, "the pinned plugin cache week has ended")
    return trial.PLUGIN_SEED_KEY


def writer_path(go_cache, home, temp):
    path = checked_path(go_cache)
    trial.require(path == home / ".cache/go-build", "Go cache is not the canonical writer path")
    path.parent.mkdir(exist_ok=True)
    trial.require(path.parent.stat().st_dev == temp.stat().st_dev,
                  "writer and staging directories must share a filesystem")
    return path


def walk_error(error):
    raise error


def regular_entries(path):
    trial.require(path.is_dir() and not path.is_symlink(), "unsafe cache directory")
    for base, dirs, files in path.walk(on_error=walk_error, follow_symlinks=False):
        for name in dirs:
            trial.require(not (base / name).is_symlink(), "unsafe symlink in build cache")
        for name in files:
            entry = base / name
            trial.require(stat.S_ISREG(entry.lstat().st_mode), "unsafe file in build cache")
            yield entry


def owned_bundle(raw, temp):
    path = checked_path(raw)
    trial.require(path.parent == temp and path.is_dir() and
                  re.fullmatch(r"gateway-plugin-seed-[a-z0-9_]+", path.name), "not a trial-owned cache bundle")
    return path


def preserve_writer(path, temp, publish):
    if path.exists():
        for _ in regular_entries(path):
            pass
    bundle = Path(tempfile.mkdtemp(prefix="gateway-plugin-seed-", dir=temp))
    try:
        publish(bundle)
    except (KeyError, OSError):
        bundle.rmdir()
        raise
    if path.exists():
        path.rename(bundle / "initial")
    else:
        (bundle / "initially-absent").touch(exist_ok=False)
    return bundle


def resume_writer(path, bundle):
    trial.require(not os.path.lexists(path), "would clobber the canonical build cache")
    initial = bundle / "initial"
    if os.path.lexists(initial):
        trial.require(initial.is_dir() and not initial.is_symlink(), "unsafe preserved writer directory")
        initial.rename(path)
    (bundle / "initially-absent").unlink(missing_ok=True)


def cleanup_bundle(path, bundle):
    if (bundle / "initial").exists() or (bundle / "initially-absent").exists():
        if path.exists():
            partial = bundle / "failed-restore"
            trial.require(path.is_dir() and not os.path.lexists(partial), "unsafe partial cache restore")
            path.rename(partial)
        resume_writer(path, bundle)
    shutil.rmtree(bundle)


def seed_match(requested, matched, hit, expected):
    trial.require(hit == "true" and requested == matched == expected, "no exact current plugin seed; trial is ineligible")


def intact_go_object(cache, entry):
    if (entry.parent.parent != cache or entry.parent.name != entry.name[:2] or
            not re.fullmatch(r"[a-f0-9]{64}-a", entry.name)):
        return False
    with entry.open("rb") as source:
        record = source.read(GO_INDEX_BYTES + 1)
    match = re.fullmatch(rb"v1 ([a-f0-9]{64}) ([a-f0-9]{64}) ([ 0-9]{20}) ([ 0-9]{20})\n", record)
    if not match or match[1].decode() != entry.name[:-2] or not all(re.fullmatch(rb" *[0-9]+", field) for field in match.groups()[2:]):
        return False
    size, timestamp = int(match[3]), int(match[4])
    if not (0 < size < 2**63 and 0 <= timestamp < 2**63):
        return False
    digest = match[2].decode()
    data = cache / digest[:2] / (digest + "-d")
    if data.parent.is_symlink() or data.is_symlink() or not data.is_file() or data.stat().st_size != size:
        return False
    with data.open("rb") as source:
        return hashlib.file_digest(source, "sha256").hexdigest() == digest


def require_usable_seed(path):
    usable = False
    for entry in regular_entries(path):
        usable = usable or intact_go_object(path, entry)
    trial.require(usable, "plugin seed contains no intact Go action/data pair")


def stage_seed(path, bundle, requested, matched, hit, expected):
    seed_match(requested, matched, hit, expected)
    require_usable_seed(path)
    staged = bundle / "go-build"
    trial.require(not os.path.lexists(staged), "would clobber a staged plugin seed")
    path.rename(staged)
    return staged


def owned_seed(raw, temp):
    path = checked_path(raw)
    trial.require(path.name == "go-build", "not a trial-owned plugin seed")
    owned_bundle(str(path.parent), temp)
    return path


def verify_source(root, candidate):
    head = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=root, text=True).strip()
    status = subprocess.check_output(["git", "status", "--porcelain", "--untracked-files=all"], cwd=root)
    trial.require(head == candidate and not status, "package source is not the clean pinned candidate")


def package_environment(env, arm, temp, expected_key):
    package_env = dict(env, GITHUB_SHA=trial.CACHE_CANDIDATE)
    path, key = env.get("STAGED_SEED", ""), env.get("STAGED_KEY", "")
    if arm == "a":
        trial.require(not path and not key, "control received a plugin seed")
    else:
        trial.require(key == expected_key and bool(path), "treatment has no exact staged plugin seed")
        location = owned_seed(path, temp)
        require_usable_seed(location)
        package_env["GOCACHE"] = path
    return package_env, key or None


def package_receipt(root, run, key):
    dist = checked_path(str(root / "ai-gateway/dist"))
    trial.require(dist.is_dir(), "fresh package output missing")
    required = ["plugin.json", "module.js", "SOURCE_REVISION", "gpx_aigateway_linux_amd64", "gpx_aigateway_linux_arm64"]
    for name in required:
        path = dist / name
        trial.require(path.is_file() and not path.is_symlink() and path.stat().st_size > 0, "missing regular package output")
    trial.require((dist / "SOURCE_REVISION").read_text().strip() == run["candidate"] and
                  trial.read_json(dist / "plugin.json")["executable"] == "gpx_aigateway", "wrong package source or executable")
    package = {"seed": key}
    for arch in ("amd64", "arm64"):
        executable = dist / f"gpx_aigateway_linux_{arch}"
        info = subprocess.check_output(["go", "version", "-m", str(executable)], cwd=root, text=True)
        trial.binary_source(info.splitlines(), run["candidate"], arch=arch, race=False)
        with executable.open("rb") as source:
            package[arch] = "sha256:" + hashlib.file_digest(source, "sha256").hexdigest()
    trial.package_inputs(package, run, package["amd64"])
    return {**run, "package": package}


def build(root, temp, run, env, expected_key):
    verify_source(root, run["candidate"])
    dist = root / "ai-gateway/dist"
    trial.require(not os.path.lexists(dist), "refusing a stale or linked package output")
    package_env, key = package_environment(env, trial.cache_arm(run["ref"]), temp, expected_key)
    subprocess.run(["mise", "run", "build-ai-gateway-plugin"], cwd=root, env=package_env, check=True)
    verify_source(root, run["candidate"])
    trial.write_json(temp / "package-build.json", package_receipt(root, run, key))


def step_output(**values):
    with open(os.environ["GITHUB_OUTPUT"], "a", encoding="utf-8") as output:
        for name, value in values.items():
            print(f"{name}={value}", file=output)


def main(mode):
    env = os.environ
    run = trial.context(env)
    arm = trial.cache_arm(run["ref"])
    trial.require(arm is not None, "not an active cache proof ref")
    temp = checked_path(env["RUNNER_TEMP"])
    if mode in ("cleanup", "resume", "stage", "preserve"):
        path = writer_path(env["WRITER_PATH"], checked_path(env["HOME"]), temp)
        if mode == "preserve":
            preserve_writer(path, temp, lambda bundle: step_output(path=bundle))
            return
        bundle = owned_bundle(env["CACHE_BUNDLE"], temp)
        if mode == "resume":
            resume_writer(path, bundle)
        elif mode == "cleanup":
            cleanup_bundle(path, bundle)
        else:
            trial.require(arm == "b", "control may not stage a plugin seed")
            staged = stage_seed(path, bundle, env["PRIMARY_KEY"], env["MATCHED_KEY"], env["EXACT_HIT"], trial.PLUGIN_SEED_KEY)
            step_output(path=staged, key=trial.PLUGIN_SEED_KEY)
        return
    plugin = plugin_key(datetime.now(timezone.utc))
    if mode == "resolve":
        go_cache = subprocess.check_output(["go", "env", "GOCACHE"], text=True).strip()
        path = writer_path(go_cache, checked_path(env["HOME"]), temp)
        step_output(path=path, key=plugin)
    elif mode == "lookup":
        seed_match(env["PRIMARY_KEY"], env["MATCHED_KEY"], env["EXACT_HIT"], plugin)
    elif mode == "build":
        build(Path.cwd(), temp, run, env, plugin)
    else:
        raise ValueError("unknown cache trial mode")


if __name__ == "__main__":
    try:
        main(sys.argv[1])
    except ValueError as error:
        print(f"Cache trial rejected: {error}", file=sys.stderr)
        sys.exit(1)
    except (IndexError, KeyError, OSError, subprocess.CalledProcessError):
        print("Cache trial failed; check the preceding setup/build milestone.", file=sys.stderr)
        sys.exit(1)
