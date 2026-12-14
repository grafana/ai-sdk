from contextlib import redirect_stdout
from copy import deepcopy
from io import StringIO
import json
from pathlib import Path
import subprocess
import unittest
from unittest.mock import patch

import gateway_ci_trial as trial


RUN = {"ref": "refs/heads/nrbrd/gateway-ci-ab-9db9c062/p01-a", "candidate": trial.CANDIDATE,
       "run": "27", "launch": "1" * 40, "attempt": "1"}
SOURCE = Path(__file__).resolve().parent.parent
INVENTORY = trial.inventory(SOURCE)
SUCCESS_A = ("success", "success", "success", "skipped")
SUCCESS_B = ("success", "success", "success", "success")
DIGEST = "sha256:" + "2" * 64


class MemoryPath:
    def __init__(self, tree, name="root"):
        self.tree = tree
        self.name = name

    def __truediv__(self, name):
        return MemoryPath(self.tree[name], name)

    def is_symlink(self):
        return False

    def is_file(self):
        return isinstance(self.tree, str)

    def open(self, encoding):
        return StringIO(self.tree)

    def iterdir(self):
        return [self / name for name in self.tree]


def projection(lane, run):
    rows = [{"id": name, "requests": count} for name, count in sorted(INVENTORY[lane].items())]
    scope = "full" if lane == "packaged" else "full-lane"
    detail = ({"grafana": DIGEST, "grafanaBoot": DIGEST, "grafanaManifest": DIGEST, "replay": DIGEST,
               "backend": DIGEST, "platform": "linux/amd64"} if lane == "packaged" else
              {"buildMs": {"pluginHostBuildMs": 12, "goDriverBuildMs": 1}})
    return {**run, **detail, "lane": lane, "scope": scope, "runnerImage": "20261129.15.1", "rows": rows}


def raw_evidence(lane):
    report = {"scope": "full" if lane == "packaged" else "full-lane", "errors": [], "rows": []}
    tree = {}
    build_info = [f"\tbuild\tvcs.revision={trial.CANDIDATE}", "\tbuild\tvcs.modified=false",
                  "\tbuild\tGOOS=linux", "\tbuild\tGOARCH=amd64"]
    for index, row in enumerate(projection(lane, RUN)["rows"]):
        name = f"{'row' if lane == 'packaged' else 'inbound'}-{index}.json"
        result = {"id": row["id"], "artifact": name, "outcome": "passed", "invoked": True, "errors": []}
        count = row["requests"]
        report["rows"].append(result)
        capture = {"chunks": [], "usage": [], "body": "PRIVATE"} if lane == "packaged" else [
            {"completed": True} for _ in range(count)
        ]
        requests = [{"method": "POST", "path": "/private", "headers": {}, "body": {"text": "PRIVATE"}}] * count
        tree[name] = {"result": result, "requestCount": count, "requests": requests, "capture": capture,
                      "credentialMatched": True, "credentialCheckResults": [True] * count}
        if lane == "packaged":
            provider = row["id"].split("/", 1)[0]
            result.update(provider=provider, stage="comparison")
            tree[name]["route"] = {"provider": provider, "rowID": row["id"]}
    if lane == "packaged":
        report.update(filter={"grafana-image": trial.GRAFANA_IMAGE}, metadata={
            "sourceRevision": trial.CANDIDATE, "checkoutStatus": "", "runnerHost": {"os": "linux", "arch": "x64"},
            "plugin": {"sourceRevision": trial.CANDIDATE, "revisionVerified": True,
                       "backend": "gpx_aigateway_linux_amd64", "backendSHA256": DIGEST[7:],
                       "backendModules": "\n".join(build_info)},
            "grafanaImage": {"id": DIGEST, "platform": "linux/amd64", "requested": trial.GRAFANA_IMAGE,
                             "manifestDigest": DIGEST},
            "replayImage": {"id": DIGEST, "platform": "linux/amd64", "requested": "node:24-alpine"},
            "rejectedProviders": {},
            "boots": [{"outcome": "ready", "providers": ["anthropic", "bedrock", "openai-compatible", "openai"],
                       "image": {"id": DIGEST, "manifest": {
                           "digest": DIGEST, "platform": {"os": "linux", "architecture": "amd64"}}}}]})
    else:
        race = build_info + ["\tbuild\t-race=true"]
        build = {"pluginBuildInfo": race, "hostBuildInfo": race, "goDriverBuildInfo": build_info,
                 "pluginHostBuildMs": 12, "goDriverBuildMs": 1}
        tree["inbound-build.json"] = build
        report.update(filter={"lane": "inbound"}, expectedRows=sorted(INVENTORY[lane]),
                      candidate={"revision": trial.CANDIDATE, "checkoutStatus": ""}, laneEvidence={"inbound": build})
    tree["report.json"] = report
    return tree


def encode(tree):
    return MemoryPath({name: json.dumps(value) for name, value in tree.items()})


class TrialTests(unittest.TestCase):
    def test_arm_gate_requires_classification_direct_and_expected_lanes(self):
        for run, good in ((RUN, SUCCESS_A), ({**RUN, "ref": RUN["ref"][:-1] + "b"}, SUCCESS_B)):
            trial.arm_jobs(run["ref"], good)
            for index in range(4):
                for state in ("success", "failure", "cancelled", "skipped", ""):
                    altered = good[:index] + (state,) + good[index + 1:]
                    if altered != good:
                        with self.subTest(ref=run["ref"], index=index, state=state), self.assertRaises(ValueError):
                            trial.arm_jobs(run["ref"], altered)

    def test_ref_and_attempt_namespace(self):
        env = {"GITHUB_REF": RUN["ref"], "GITHUB_SHA": RUN["launch"], "GITHUB_RUN_ID": "27", "GITHUB_RUN_ATTEMPT": "1"}
        self.assertEqual(RUN, trial.context(env))
        for key, value in (("GITHUB_REF", "refs/heads/main"), ("GITHUB_REF", RUN["ref"].replace("p01", "p06")),
                           ("GITHUB_SHA", "2"), ("GITHUB_RUN_ID", "0"), ("GITHUB_RUN_ATTEMPT", "2")):
            with self.subTest(key=key, value=value), self.assertRaises(ValueError):
                trial.context({**env, key: value})

    def test_valid_raw_evidence_projects_every_row_without_bodies(self):
        for lane in trial.EXPECTED:
            actual = trial.project(lane, encode(raw_evidence(lane)), INVENTORY[lane], RUN, "20261129.15.1")
            self.assertEqual(projection(lane, RUN), actual)
            self.assertNotIn("PRIVATE", json.dumps(actual))

    def test_incomplete_wrong_or_filtered_raw_evidence_is_rejected(self):
        for lane in trial.EXPECTED:
            row_file = "row-0.json" if lane == "packaged" else "inbound-0.json"
            for modify in (
                lambda tree: tree["report.json"]["filter"].update({"row": "filtered"}),
                lambda tree: tree["report.json"]["rows"][0].update({"id": "wrong"}),
                lambda tree: tree["report.json"]["rows"].__setitem__(0, tree["report.json"]["rows"][1]),
                lambda tree: tree["report.json"]["rows"][0].update({"outcome": "failed"}),
                lambda tree: tree["report.json"]["rows"][0].update({"invoked": False}),
                lambda tree: tree["report.json"]["rows"].pop(),
                lambda tree: tree.pop(row_file),
                lambda tree: tree[row_file].pop("capture"),
                lambda tree: tree[row_file].update({"requests": []}),
                lambda tree: tree[row_file].update({"result": {}}),
            ):
                tree = raw_evidence(lane)
                modify(tree)
                with self.subTest(lane=lane, invalid=modify.__code__.co_firstlineno), self.assertRaises((KeyError, ValueError)):
                    trial.project(lane, encode(tree), INVENTORY[lane], RUN, "20261129.15.1")

    def test_contradictory_rows_and_grafana_boot(self):
        cases = (
            ("packaged", lambda tree: tree["row-0.json"]["route"].update(rowID=tree["row-1.json"]["result"]["id"])),
            ("packaged", lambda tree: tree["row-0.json"]["route"].update(provider="wrong")),
            ("packaged", lambda tree: tree["row-0.json"]["result"].update(stage="execution")),
            ("packaged", lambda tree: tree["row-0.json"]["requests"][0].update(method="GET")),
            ("packaged", lambda tree: tree["report.json"]["metadata"]["boots"][0].update(outcome="failed")),
            ("packaged", lambda tree: tree["report.json"]["metadata"]["boots"][0]["providers"].pop()),
            ("packaged", lambda tree: tree["report.json"]["metadata"]["grafanaImage"].update(manifestDigest="sha256:" + "3" * 64)),
            ("packaged", lambda tree: tree["report.json"]["metadata"]["grafanaImage"].update(platform="linux/arm64")),
        )
        for lane, modify in cases:
            tree = raw_evidence(lane)
            modify(tree)
            with self.subTest(lane=lane, invalid=modify.__code__.co_firstlineno), self.assertRaises(ValueError):
                trial.project(lane, encode(tree), INVENTORY[lane], RUN, "20261129.15.1")

    def test_inbound_looks_past_the_first_completed_turn(self):
        tree = raw_evidence("inbound")
        turns = next(row["capture"] for row in tree.values() if "capture" in row and row["requestCount"] > 1)
        turns[-1]["completed"] = False
        self.assertTrue(turns[0]["completed"])
        with self.assertRaisesRegex(ValueError, "incomplete inbound SDK capture"):
            trial.project("inbound", encode(tree), INVENTORY["inbound"], RUN, "20261129.15.1")

    def test_moved_request_cannot_preserve_aggregate_or_raw_success(self):
        for lane in trial.EXPECTED:
            result = projection(lane, RUN)
            rows = result["rows"]
            one = next(index for index, row in enumerate(rows) if row["requests"] == 1)
            two = next(index for index, row in enumerate(rows) if row["requests"] == 2)
            rows[one]["requests"], rows[two]["requests"] = 2, 1
            with self.assertRaisesRegex(ValueError, "incomplete request evidence"):
                trial.validate(result, lane, INVENTORY[lane], RUN)

            tree = raw_evidence(lane)
            prefix = "row" if lane == "packaged" else "inbound"
            to, source = tree[f"{prefix}-{one}.json"], tree[f"{prefix}-{two}.json"]
            to["requests"].append(source["requests"].pop())
            to["requestCount"], source["requestCount"] = 2, 1
            if lane == "inbound":
                to["capture"].append(source["capture"].pop())
                to["credentialCheckResults"].append(source["credentialCheckResults"].pop())
            with self.assertRaisesRegex(ValueError, "contradictory native request evidence"):
                trial.project(lane, encode(tree), INVENTORY[lane], RUN, "20261129.15.1")

    def test_wrong_binary_revision_failed_race_or_missing_credential(self):
        checks = (("packaged", lambda tree: tree["report.json"]["metadata"]["plugin"].update(sourceRevision="wrong")),
                  ("inbound", lambda tree: tree["report.json"]["candidate"].update(revision="wrong")),
                  ("inbound", lambda tree: tree["inbound-build.json"]["pluginBuildInfo"].remove("\tbuild\t-race=true")),
                  ("inbound", lambda tree: tree["inbound-build.json"]["hostBuildInfo"].append("\tbuild\tvcs.modified=true")),
                  ("inbound", lambda tree: tree["inbound-0.json"].update(credentialMatched=False)))
        for lane, modify in checks:
            tree = raw_evidence(lane)
            modify(tree)
            with self.subTest(lane=lane, invalid=modify.__code__.co_firstlineno), self.assertRaises(ValueError):
                trial.project(lane, encode(tree), INVENTORY[lane], RUN, "20261129.15.1")

    def test_generated_but_incomplete_or_foreign_projection_is_rejected(self):
        for lane in trial.EXPECTED:
            base = projection(lane, RUN)
            trial.validate(base, lane, INVENTORY[lane], RUN)
            for modify in (
                lambda report: report.update(candidate="0" * 40),
                lambda report: report.update(launch="0" * 40),
                lambda report: report.update(run="26"),
                lambda report: report.update(attempt="2"),
                lambda report: report.update(scope="filtered"),
                lambda report: report.update(lane="wrong"),
                lambda report: report["rows"].pop(),
                lambda report: report["rows"][0].update(id=report["rows"][1]["id"]),
                lambda report: report["rows"][0].update(id="unknown"),
                lambda report: report["rows"][0].update(requests=0),
                lambda report: report["rows"][0].update(body="private"),
                lambda report: report["rows"][0].update(requests=100),
            ):
                damaged = deepcopy(base)
                modify(damaged)
                with self.subTest(lane=lane, invalid=modify.__code__.co_firstlineno), self.assertRaises(ValueError):
                    trial.validate(damaged, lane, INVENTORY[lane], RUN)

    def test_aggregate_reads_exactly_one_artifact_and_file_per_lane(self):
        packed, inbound = "gateway-ab-27-1-packaged", "gateway-ab-27-1-inbound"
        base = {packed: {"packaged.json": json.dumps(projection("packaged", RUN))},
                inbound: {"inbound.json": json.dumps(projection("inbound", RUN))}}
        trial.aggregate(MemoryPath(base), INVENTORY, RUN, SUCCESS_A)
        for modify in (lambda tree: tree.pop(inbound), lambda tree: tree.update({inbound + "-duplicate": tree[inbound]}),
                       lambda tree: tree[inbound].update({"duplicate.json": tree[inbound]["inbound.json"]})):
            damaged = deepcopy(base)
            modify(damaged)
            with self.assertRaises(ValueError):
                trial.aggregate(MemoryPath(damaged), INVENTORY, RUN, SUCCESS_A)
        with patch.object(trial, "read_json", wraps=trial.read_json) as read:
            with self.assertRaises(ValueError):
                trial.aggregate(MemoryPath(base), INVENTORY, RUN, ("success", "cancelled", "success", "skipped"))
            read.assert_not_called()

    def test_duplicate_json_keys_cannot_replace_attestation(self):
        with self.assertRaises(ValueError):
            trial.read_json(MemoryPath('{"candidate":"wrong","candidate":"right"}'))

    def test_trace_emits_only_fixed_milestones_and_counts(self):
        out = StringIO()
        sample = ["[build-ai-gateway-plugin] $ hidden", "exec: go build hidden", "$ tsx gateway.mts hidden",
                  "\x1b[0mpassed: private-row", "failed: private-row", "Report: private-path", "hidden error"]
        with redirect_stdout(out):
            trial.trace("packaged", sample)
        self.assertEqual(out.getvalue().splitlines(), ["packaged: package build started", "packaged: replay CLI started",
                         "packaged: first row result", "packaged: report written", "packaged: 1 passed, 1 failed, 0 not-executed"])

    def test_package_command_only_sees_candidate_sha(self):
        workflow = (SOURCE / ".github/workflows/gateway-ci-ab.yml").read_text()
        command = next(line.strip().removesuffix("|") for line in workflow.splitlines()
                       if 'mise run test-conformance-gateway 2>&1 |' in line)
        shell = '''
          output=proof
          mise() { printf 'build:%s\\n' "$GITHUB_SHA"; }
        ''' + command + '\nprintf "launch:%s\\n" "$GITHUB_SHA"'
        output = subprocess.check_output(["bash", "-e", "-c", shell],
                                         env={"CANDIDATE": trial.CANDIDATE, "GITHUB_SHA": RUN["launch"]}, text=True)
        self.assertEqual(output.splitlines(), [f"build:{trial.CANDIDATE}", f"launch:{RUN['launch']}"])

    def test_verifier_checkout_cannot_share_the_candidate_path(self):
        workflow = (SOURCE / ".github/workflows/gateway-ci-ab.yml").read_text()
        verifier = workflow.split("- &controls\n", 1)[1].split("- *candidate\n", 1)[0]
        self.assertIn("path: .gateway-ab-controls", verifier)
        self.assertIn('git -C "$controls" rev-parse HEAD', verifier)
        self.assertIn('mv "$controls" "$retained/checkout"', verifier)
        self.assertIn('"$retained/checkout/scripts/gateway_ci_trial.py"', verifier)
        expected = "- *controls\n      - *stage_controls\n      - *candidate"
        self.assertEqual(workflow.count(expected), 2)

    def test_candidate_source_check_explains_stray_or_wrong_head(self):
        workflow = (SOURCE / ".github/workflows/gateway-ci-ab.yml").read_text()
        block = workflow.split("name: Verify clean pinned source\n        run: |\n", 1)[1].split("\n      - &verify_tools", 1)[0]
        run = '''
          git() {
            case "$*" in
              'rev-parse HEAD') printf '%s\\n' "$HEAD" ;;
              'status --porcelain --untracked-files=all') printf '%s' "$STATUS"; return "$STATUS_RC" ;;
              *) return 128 ;;
            esac
          }
        ''' + block
        for head, status, status_rc, reason in (
            (trial.CANDIDATE, "", "0", ""),
            (trial.CANDIDATE, "?? private-stray-marker", "0", "Candidate checkout is not clean."),
            (RUN["launch"], "", "0", "Candidate HEAD does not match the pinned revision."),
            (trial.CANDIDATE, "", "128", "Could not read candidate status."),
        ):
            result = subprocess.run(["bash", "-e", "-c", run], env={"HEAD": head, "STATUS": status, "STATUS_RC": status_rc,
                                    "CANDIDATE": trial.CANDIDATE}, text=True, capture_output=True)
            with self.subTest(status=status, head=head, status_rc=status_rc):
                self.assertEqual(bool(reason), result.returncode != 0)
                self.assertEqual(reason, result.stderr.strip())
                self.assertEqual("", result.stdout)

    def test_workflow_isolated_trigger_permissions_and_graph(self):
        workflow = (SOURCE / ".github/workflows/gateway-ci-ab.yml").read_text()
        trigger = workflow.split("\non:\n", 1)[1].split("\npermissions:", 1)[0]
        self.assertEqual(trigger.strip(), "push:\n    branches:\n      - nrbrd/gateway-ci-ab-9db9c062/p0[1-5]-[ab]")
        for disallowed in ("secrets.", "pull_request:", "merge_group:", "workflow_dispatch:", "actions/cache/save",
                           "continue-on-error:", "write\n", "cache_save: true", "--scenario", "--client", "--row"):
            self.assertNotIn(disallowed, workflow)
        self.assertIn("permissions:\n  contents: read\n", workflow)
        self.assertIn("needs: [changes, direct, packaged, inbound]", workflow)
        self.assertIn("github.event.created && github.run_attempt == 1", workflow)
        for job in ("direct", "packaged", "inbound"):
            section = workflow.split(f"\n  {job}:\n", 1)[1].split("\n\n  ", 1)[0]
            self.assertIn("\n    needs: changes\n", "\n" + section)
        self.assertEqual(1, workflow.count("mise run gateway-conformance -- --lane inbound"))
        self.assertIn("- *recorded_inbound", workflow)
        self.assertIn("github.job == 'inbound' || endsWith(github.ref, '-a')", workflow)


if __name__ == "__main__":
    unittest.main()
