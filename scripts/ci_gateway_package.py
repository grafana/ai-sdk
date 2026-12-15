import argparse
import hashlib
import io
import json
import os
from pathlib import Path, PurePosixPath
import re
import stat
import subprocess
import tarfile
import tempfile


def identity(value):
    if value is None:
        value = ":".join(os.environ[key] for key in ("GITHUB_RUN_ID", "GITHUB_RUN_ATTEMPT", "GITHUB_SHA"))
    match = re.fullmatch(r"[1-9][0-9]*:[1-9][0-9]*:([0-9a-f]{40})", value)
    if not match:
        raise ValueError("missing or invalid candidate workflow identity")
    return (value + "\n").encode(), match[1]


def file_digest(file):
    return hashlib.file_digest(file, "sha256").hexdigest()


def digest(path):
    with path.open("rb") as file:
        return file_digest(file)


def verify_contents(directory, revision):
    required = [
        "LICENSE", "module.js", "module.js.map", "plugin.json", "app-sdk-manifest.json", "SOURCE_REVISION",
        "licenses/grafana-ai-gateway/NOTICE", "licenses/grafana-ai-sdk/LICENSE", "licenses/grafana-ai-sdk/NOTICE",
        *(f"licenses/backend-linux_{arch}/THIRD_PARTY_MODULES.txt" for arch in ("amd64", "arm64")),
    ]
    for name in required:
        file = directory / name
        if not file.is_file() or not file.stat().st_size:
            raise ValueError(f"missing or empty package file: {name}")
    if not (directory / "licenses/frontend/THIRD_PARTY_MODULES.txt").is_file():
        raise ValueError("missing frontend license inventory")
    if (directory / "SOURCE_REVISION").read_text() != revision + "\n":
        raise ValueError("plugin SOURCE_REVISION does not match the candidate")
    plugin = json.loads((directory / "plugin.json").read_text())
    if plugin.get("id") != "grafana-aigateway-app" or plugin.get("executable") != "gpx_aigateway":
        raise ValueError("unexpected plugin ID or executable")
    for arch in ("amd64", "arm64"):
        binary = directory / f"gpx_aigateway_linux_{arch}"
        mode = binary.lstat().st_mode
        if not stat.S_ISREG(mode) or mode & 0o111 != 0o111:
            raise ValueError(f"{binary.name} is not an executable package file")
        build = json.loads(subprocess.check_output(["go", "version", "-m", "-json", binary]))
        settings = {field["Key"]: field["Value"] for field in build["Settings"]}
        expected = {"GOOS": "linux", "GOARCH": arch, "vcs.revision": revision, "vcs.modified": "false"}
        if any(settings.get(key) != value for key, value in expected.items()):
            raise ValueError(f"{binary.name} does not have clean Go build settings for this candidate")


def pack(archive, directory, receipt, revision):
    if subprocess.check_output(["git", "rev-parse", "HEAD"], text=True).strip() != revision:
        raise ValueError("source checkout does not match the candidate")
    verify_contents(directory, revision)
    with tarfile.open(archive, "x") as bundle:
        add_data(bundle, "candidate", receipt)
        bundle.add(directory, "dist", filter=lambda entry: regular_entry(entry.replace(mode=stat.S_IMODE(entry.mode), deep=False)))
        sums = [f"{digest(directory / entry.name.removeprefix('dist/'))}  {entry.name}\n"
                for entry in bundle.getmembers() if entry.isfile() and entry.name.startswith("dist/")]
        add_data(bundle, "payload.sha256", "".join(sums).encode())
    return digest(archive)


def add_data(bundle, name, data):
    info = tarfile.TarInfo(name)
    info.size = len(data)
    info.mode = 0o644
    bundle.addfile(info, io.BytesIO(data))


def regular_entry(entry):
    if (not (entry.isdir() or entry.isfile()) or not 0 <= entry.mode <= 0o777 or entry.sparse
            or any(c in entry.name for c in ("\\", "\n", "\r"))):
        raise ValueError(f"unsupported candidate archive entry: {entry.name}")
    return entry


def extraction_filter(entry, destination):
    safe = tarfile.data_filter(entry, destination)
    return safe.replace(mode=entry.mode, deep=False) if entry.isfile() else safe


def inventory(bundle, receipt):
    members = {}
    for entry in bundle.getmembers():
        name = entry.name
        path = PurePosixPath(name)
        if name in members or path.as_posix() != name or ".." in path.parts or not (
            name in ("candidate", "payload.sha256") or (path.parts and path.parts[0] == "dist")
        ):
            raise ValueError(f"unexpected candidate archive path: {name}")
        members[name] = regular_entry(entry)
    marker = members.pop("candidate", None)
    if not marker or not marker.isfile() or marker.size != len(receipt) or bundle.extractfile(marker).read() != receipt:
        raise ValueError("candidate archive belongs to a different run, attempt, or revision; rerun all jobs")
    sums = members.pop("payload.sha256", None)
    if not sums or not sums.isfile() or not sums.size:
        raise ValueError("candidate archive has no payload checksums")
    if "dist" not in members or not members["dist"].isdir():
        raise ValueError("candidate archive has no plugin distribution")
    return members


def verify_staging(bundle, members, directory, revision):
    paths = {"dist": directory}
    paths.update({f"dist/{p.relative_to(directory).as_posix()}": p for p in directory.rglob("*")})
    if paths.keys() != members.keys():
        raise ValueError("staged candidate archive inventory does not match")
    for name, path in paths.items():
        entry = members[name]
        mode = path.lstat().st_mode
        if entry.isdir() and stat.S_ISDIR(mode):
            continue
        if not entry.isfile() or not stat.S_ISREG(mode) or stat.S_IMODE(mode) != entry.mode:
            raise ValueError(f"staged candidate file type or mode does not match: {name}")
        with bundle.extractfile(entry) as source:
            if file_digest(source) != digest(path):
                raise ValueError(f"staged candidate bytes do not match: {name}")
    verify_contents(directory, revision)


def consume(archive, directory, sha256, mode, receipt, revision):
    if not re.fullmatch(r"[0-9a-f]{64}", sha256) or digest(archive) != sha256:
        raise ValueError("candidate archive SHA-256 does not match the producer digest")
    if subprocess.check_output(["git", "rev-parse", "HEAD"], text=True).strip() != revision:
        raise ValueError("consumer checkout does not match the candidate")
    with tarfile.open(archive, "r:") as bundle:
        members = inventory(bundle, receipt)
        if mode == "verify":
            verify_staging(bundle, members, directory, revision)
            return
        if directory.exists() or directory.is_symlink():
            raise ValueError(f"candidate restore destination already exists: {directory}")
        with tempfile.TemporaryDirectory(dir=directory.parent) as work:
            bundle.extractall(work, members=members.values(), filter=extraction_filter)
            staged = Path(work) / "dist"
            verify_staging(bundle, members, staged, revision)
            staged.rename(directory)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("mode", choices=["pack", "stage", "verify"])
    parser.add_argument("archive", type=Path)
    parser.add_argument("directory", type=Path)
    parser.add_argument("sha256", nargs="?")
    parser.add_argument("--identity")
    args = parser.parse_args()
    try:
        if args.identity is not None and args.mode != "verify":
            raise ValueError("explicit candidate identity is only accepted when verifying staging")
        receipt, revision = identity(args.identity)
        if args.mode == "pack":
            print(pack(args.archive, args.directory, receipt, revision))
        else:
            consume(args.archive, args.directory, args.sha256 or "", args.mode, receipt, revision)
    except (KeyError, OSError, ValueError, tarfile.TarError, subprocess.CalledProcessError) as error:
        parser.exit(1, f"candidate plugin package: {error}\n")


if __name__ == "__main__":
    main()
