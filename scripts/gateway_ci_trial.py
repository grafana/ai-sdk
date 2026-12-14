import argparse
import json
import math
import os
from pathlib import Path
import re
import sys


CANDIDATE = "9db9c062314c9ec5ce77460d62f057cf0094cf24"
PROOF_REF = r"refs/heads/nrbrd/gateway-ci-ab-9db9c062/p0[1-5]-([ab])"
GRAFANA_IMAGE = "grafana/grafana:nightly@sha256:5d4bd69f298a7d45b3e14e93d65cd4636cc77619eea120bc1d065662c1b1ceb3"
EXPECTED = {"packaged": (330, 372), "inbound": (30, 48)}


def require(condition, message):
    if not condition:
        raise ValueError(message)


def unique_keys(pairs):
    result = dict(pairs)
    require(len(pairs) == len(result), "duplicate JSON member")
    return result


def read_json(path):
    require(path.is_file() and not path.is_symlink(), "missing regular evidence file")
    with path.open(encoding="utf-8") as source:
        return json.load(source, object_pairs_hook=unique_keys)


def inventory(source):
    root = source / "test/conformance"
    packaged = set()
    for category in ("recorded", "upstream"):
        for config in root.glob(f"*/{category}/*/config.yaml"):
            case = config.parent.relative_to(root)
            if case.parts[0] != "ui":
                packaged.update(f"{case.as_posix()}/{client}" for client in ("typescript", "go"))
    inbound = set()
    recorded = root / "testdata/inbound"
    for backend, api, sdk in (("openai-compatible", "openai-chat-completions", "openai"),
                              ("anthropic", "anthropic-messages", "anthropic")):
        for case in (recorded / backend / "recorded").iterdir():
            if case.is_dir():
                inbound.update(f"inbound/{case.relative_to(recorded).as_posix()}/{api}/{sdk}-{client}"
                               for client in ("go", "node"))
    result = {"packaged": packaged, "inbound": inbound}
    require(all(len(ids) == EXPECTED[lane][0] for lane, ids in result.items()), "candidate inventory changed")
    return result


def context(env):
    ref = env["GITHUB_REF"]
    require(re.fullmatch(PROOF_REF, ref) and env["GITHUB_RUN_ATTEMPT"] == "1", "not a first-attempt proof ref")
    result = {"candidate": CANDIDATE, "ref": ref, "launch": env["GITHUB_SHA"],
              "run": env["GITHUB_RUN_ID"], "attempt": env["GITHUB_RUN_ATTEMPT"]}
    require(re.fullmatch(r"[0-9a-f]{40}", result["launch"]) and re.fullmatch(r"[1-9][0-9]*", result["run"]),
            "invalid run identity")
    return result


def arm_jobs(ref, results):
    arm = re.fullmatch(PROOF_REF, ref)
    require(arm is not None, "invalid aggregate proof ref")
    require(results == ("success", "success", "success", "skipped" if arm[1] == "a" else "success"),
            "unexpected classifier, direct, packaged, or separate inbound status")


def sha(value):
    return isinstance(value, str) and re.fullmatch(r"sha256:[0-9a-f]{64}", value) is not None


def timing(value):
    return type(value) in (int, float) and value >= 0 and math.isfinite(value)


def passed(row):
    return (row["outcome"] == "passed" and row["invoked"] is True and row["errors"] == [] and
            row.get("failedStage") is None)


def binary_source(info, race):
    settings = {line.strip() for line in info}
    require({f"build\tvcs.revision={CANDIDATE}", "build\tvcs.modified=false", "build\tGOOS=linux",
             "build\tGOARCH=amd64"} <= settings, "wrong binary provenance")
    require(("build\t-race=true" in settings) == race, "wrong binary race build mode")


def project(lane, raw, expected, run, image):
    report = read_json(raw / "report.json")
    require(report["errors"] == [], "lane report contains errors")
    require(re.fullmatch(r"[0-9.]+", image), "invalid runner image version")
    projection = {**run, "lane": lane, "scope": report["scope"], "runnerImage": image}
    if lane == "packaged":
        filters = report["filter"]
        require(set(filters) <= {"plugin-dir", "grafana-image", "output"} and
                filters.get("grafana-image") == GRAFANA_IMAGE and report["scope"] == "full", "filtered packaged report")
        metadata = report["metadata"]
        plugin = metadata["plugin"]
        grafana, replay = metadata["grafanaImage"], metadata["replayImage"]
        require(metadata["sourceRevision"] == plugin["sourceRevision"] == CANDIDATE and
                metadata["checkoutStatus"] == "" and plugin["revisionVerified"] is True and
                plugin["backend"] == "gpx_aigateway_linux_amd64" and
                metadata["runnerHost"] == {"os": "linux", "arch": "x64"}, "wrong packaged candidate or runner")
        require(grafana["requested"] == GRAFANA_IMAGE and replay["requested"] == "node:24-alpine" and
                grafana["platform"] == replay["platform"] == "linux/amd64", "wrong replay image or platform")
        binary_source(plugin["backendModules"].splitlines(), race=False)
        projection.update(grafana=grafana["id"], replay=replay["id"], backend="sha256:" + plugin["backendSHA256"])
    else:
        require(report["filter"] == {"lane": "inbound"} and report["scope"] == "full-lane", "filtered inbound report")
        exact_ids(report["expectedRows"], expected)
        require(report["candidate"] == {"revision": CANDIDATE, "checkoutStatus": ""}, "wrong inbound candidate")
        build = read_json(raw / "inbound-build.json")
        require(build == report["laneEvidence"]["inbound"], "inbound build evidence mismatch")
        binary_source(build["pluginBuildInfo"], race=True)
        binary_source(build["hostBuildInfo"], race=True)
        binary_source(build["goDriverBuildInfo"], race=False)
        projection["buildMs"] = {key: build[key] for key in ("pluginHostBuildMs", "goDriverBuildMs")}
    names = set()
    rows = []
    pattern = r"row-[0-9]+\.json" if lane == "packaged" else r"inbound-[0-9]+\.json"
    exact_ids([row["id"] for row in report["rows"]], expected)
    for row in report["rows"]:
        name = row["artifact"]
        require(re.fullmatch(pattern, name) and name not in names, "unsafe or duplicate row artifact")
        names.add(name)
        evidence = read_json(raw / name)
        require(passed(row) and evidence["result"] == row, "row result and artifact disagree or failed")
        count = evidence["requestCount"]
        capture, requests = evidence["capture"], evidence["requests"]
        require(type(count) is int and isinstance(requests, list) and count == len(requests) and
                all(isinstance(request, dict) and {"method", "path", "headers", "body"} <= request.keys()
                    for request in requests), "missing native request evidence")
        if lane == "packaged":
            require(isinstance(capture["chunks"], list) and isinstance(capture["usage"], list), "missing packaged SDK capture")
        else:
            turns = capture if isinstance(capture, list) else [capture]
            require(len(turns) == count and all(type(turn["completed"]) is bool for turn in turns), "missing inbound SDK capture")
            checks = evidence["credentialCheckResults"]
            require(evidence["credentialMatched"] is True and len(checks) == count and all(check is True for check in checks),
                    "inbound credential evidence incomplete")
        rows.append({"id": row["id"], "requests": count})
    require({entry.name for entry in raw.iterdir() if re.fullmatch(pattern, entry.name)} == names,
            "unexpected row artifact")
    projection["rows"] = sorted(rows, key=lambda row: row["id"])
    validate(projection, lane, expected, run)
    return projection


def exact_ids(ids, expected):
    require(len(ids) == len(expected) and set(ids) == expected, "missing, duplicate, or unexpected row ID")


def validate(report, lane, expected, run):
    scope = "full" if lane == "packaged" else "full-lane"
    detail = {"grafana", "replay", "backend"} if lane == "packaged" else {"buildMs"}
    require(set(report) == set(run) | detail | {"lane", "scope", "rows", "runnerImage"} and
            all(report[key] == value for key, value in run.items()) and
            report["lane"] == lane and report["scope"] == scope, "wrong lane, candidate, scope, or run identity")
    require(re.fullmatch(r"[0-9.]+", report["runnerImage"]), "invalid runner image version")
    if lane == "packaged":
        require(all(sha(report[field]) for field in detail), "missing packaged build/image digest")
    else:
        times = report["buildMs"]
        require(set(times) == {"pluginHostBuildMs", "goDriverBuildMs"} and all(map(timing, times.values())),
                "missing inbound build timings")
    rows = report["rows"]
    exact_ids([row["id"] for row in rows], expected)
    require(all(set(row) == {"id", "requests"} and type(row["requests"]) is int and row["requests"] > 0 for row in rows)
            and sum(row["requests"] for row in rows) == EXPECTED[lane][1], "incomplete request evidence")


def aggregate(path, expected, run, results):
    arm_jobs(run["ref"], results)
    paths = {lane: f"gateway-ab-{run['run']}-{run['attempt']}-{lane}" for lane in EXPECTED}
    require({entry.name for entry in path.iterdir()} == set(paths.values()), "missing, duplicate or unexpected lane evidence")
    reports = {}
    for lane, name in paths.items():
        directory = path / name
        filename = f"{lane}.json"
        require(not directory.is_symlink() and {entry.name for entry in directory.iterdir()} == {filename},
                "missing or duplicate report in lane artifact")
        reports[lane] = read_json(directory / filename)
        validate(reports[lane], lane, expected[lane], run)
    require(reports["packaged"]["runnerImage"] == reports["inbound"]["runnerImage"], "runner images differ within arm")
    return reports


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("mode", choices=(*EXPECTED, "aggregate"))
    parser.add_argument("path", type=Path)
    parser.add_argument("output", type=Path, nargs="?")
    args = parser.parse_args()
    try:
        run = context(os.environ)
        expected = inventory(Path.cwd())
        if args.mode == "aggregate":
            aggregate(args.path, expected, run, tuple(os.environ[key] for key in (
                "CHANGES_RESULT", "DIRECT_RESULT", "PACKAGED_RESULT", "INBOUND_RESULT")))
            print("Verified exact same-run evidence: 330 packaged and 30 recorded inbound rows")
        else:
            report = args.path
            if args.mode == "inbound":
                candidates = list(report.glob("conformance-*/report.json"))
                require(len(candidates) == 1 and not candidates[0].parent.is_symlink(), "expected one inbound report")
                report = candidates[0].parent
            safe = project(args.mode, report, expected[args.mode], run, os.environ["ImageVersion"])
            with args.output.open("x", encoding="utf-8") as output:
                json.dump(safe, output, indent=2, allow_nan=False)
                output.write("\n")
    except (KeyError, TypeError, ValueError, OSError, AttributeError, OverflowError) as error:
        if type(error) is ValueError:
            print(f"Rejected trial evidence: {error}", file=sys.stderr)
        else:
            print("Rejected trial evidence: unreadable or invalid evidence shape", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
