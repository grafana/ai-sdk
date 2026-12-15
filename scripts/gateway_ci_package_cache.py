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


def checked_path(raw):
    path = Path(raw)
    trial.require(path.is_absolute() and str(path) == raw and path.resolve() == path and
                  "\n" not in raw and "\r" not in raw, "unsafe cache path")
    return path


def cache_keys(now):
    week = now.strftime("%G-W%V")
    plugin = trial.PLUGIN_SEED_PREFIX + week
    return plugin, plugin.replace("-plugin-", "-native-")


def writer_path(go_cache, home, temp):
    path = checked_path(go_cache)
    trial.require(path == home / ".cache/go-build", "Go cache is not the canonical writer path")
    trial.require(path.parent.is_dir() and path.parent.stat().st_dev == temp.stat().st_dev,
                  "writer and staging directories must share a filesystem")
    return path


def empty_writer(path):
    trial.require(not path.exists() or (path.is_dir() and not any(path.iterdir())), "would clobber an existing build cache")


def seed_match(requested, matched, hit, expected):
    trial.require(hit == "true" and requested == matched == expected, "no exact current plugin seed; trial is ineligible")


def restored_seed(path, requested, matched, hit, expected):
    seed_match(requested, matched, hit, expected)
    trial.require(path.is_dir(), "restored plugin seed directory missing")
    entries = 0
    for base, dirs, files in path.walk(follow_symlinks=False):
        for name in dirs:
            trial.require(not (base / name).is_symlink(), "unsafe symlink in plugin seed")
        for name in files:
            trial.require(stat.S_ISREG((base / name).lstat().st_mode), "unsafe file in plugin seed")
            entries += bool(re.fullmatch(r"[a-f0-9]{64}-[ad]", name))
    trial.require(entries, "restored plugin seed contains no Go cache objects")


def stage_seed(path, temp, requested, matched, hit, expected):
    restored_seed(path, requested, matched, hit, expected)
    staging = Path(tempfile.mkdtemp(prefix="gateway-plugin-seed-", dir=temp))
    try:
        path.rename(staging / "go-build")
    except OSError:
        staging.rmdir()
        raise
    return staging / "go-build"


def owned_seed(raw, temp):
    path = checked_path(raw)
    trial.require(path.name == "go-build" and path.parent.parent == temp and
                  re.fullmatch(r"gateway-plugin-seed-[a-z0-9_]+", path.parent.name), "not a trial-owned plugin seed")
    return path


def verify_source(root, candidate):
    head = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=root, text=True).strip()
    status = subprocess.check_output(["git", "status", "--porcelain", "--untracked-files=all"], cwd=root)
    trial.require(head == candidate and not status, "package source is not the clean pinned candidate")


def remove_seed(raw, temp):
    shutil.rmtree(owned_seed(raw, temp).parent)


def package_environment(env, arm, temp, expected_key):
    package_env = dict(env, GITHUB_SHA=trial.CACHE_CANDIDATE)
    path, key = env.get("STAGED_SEED", ""), env.get("STAGED_KEY", "")
    if arm == "a":
        trial.require(not path and not key, "control received a plugin seed")
    else:
        trial.require(key == expected_key and bool(path), "treatment has no exact staged plugin seed")
        location = owned_seed(path, temp)
        trial.require(location.is_dir() and any(location.iterdir()), "staged plugin seed missing")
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
    plugin = cache_keys(datetime.now(timezone.utc))[0]
    if mode in ("resolve", "stage"):
        trial.require(mode == "resolve" or arm == "b", "control may not restore a plugin seed")
        home = checked_path(env["HOME"])
        go_cache = subprocess.check_output(["go", "env", "GOCACHE"], text=True).strip()
        path = writer_path(go_cache, home, temp)
        if mode == "resolve":
            empty_writer(path)
            step_output(path=path, key=plugin)
        else:
            trial.require(str(path) == env["WRITER_PATH"], "Go cache writer path changed during restore")
            staged = stage_seed(path, temp, env["PRIMARY_KEY"], env["MATCHED_KEY"], env["EXACT_HIT"], plugin)
            step_output(path=staged, key=plugin)
    elif mode == "lookup":
        seed_match(env["PRIMARY_KEY"], env["MATCHED_KEY"], env["EXACT_HIT"], plugin)
    elif mode == "build":
        build(Path.cwd(), temp, run, env, plugin)
    elif mode == "cleanup":
        remove_seed(env["STAGED_SEED"], temp)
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
