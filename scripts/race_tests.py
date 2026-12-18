import argparse
from collections import Counter
import os
from pathlib import Path
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[1]
GATEWAY = "ai-gateway"
MODULES = (
    ".",
    GATEWAY,
    "providers/anthropic",
    "providers/openai",
    "providers/openai-compatible",
    "middleware/logger",
    "middleware/agentobservability",
    "middleware/prometheus",
)
ALL = {module: ("./...",) for module in MODULES}
SHARDS = {
    "sdk": {module: ALL[module] for module in MODULES if module != GATEWAY},
    "gateway-pkg": {GATEWAY: ("./pkg/...",)},
    "gateway-other": {GATEWAY: (
        "./anthropic/...", "./catalog/...", "./internal/...", "./openai/...",
        "./providerwire/...", "./test/conformance-driver/...", "./test/nativeproxy/...",
        "./test/platformhost/...", "./test/providerwire-v4/...",
    )},
    "contracts": {GATEWAY: ("./test/openai-responses-codec/...",)},
}


def run_go(module, args, *, capture_output=False):
    env = {**os.environ, "GOWORK": "off"}
    if module == GATEWAY:
        env["GOFLAGS"] = f"{env.get('GOFLAGS', '')} -mod=readonly".strip()
    if not capture_output:
        print(f"[race: {module}] go {' '.join(args)}", flush=True)
    return subprocess.run(
        ["go", *args], cwd=ROOT / module, env=env, check=True,
        stdout=subprocess.PIPE if capture_output else None, text=True,
    ).stdout


def packages(selections):
    for module, patterns in selections.items():
        yield from run_go(module, ("list", "-race", *patterns), capture_output=True).splitlines()


def check_coverage(shards):
    expected = set(packages(ALL))
    assigned = Counter(package for shard in shards for package in packages(SHARDS[shard]))
    errors = [
        *(f"no shard: {package}" for package in sorted(expected - assigned.keys())),
        *(f"not in inventory: {package}" for package in sorted(assigned.keys() - expected)),
        *(f"assigned {count} times: {package}" for package, count in sorted(assigned.items()) if count > 1),
    ]
    if errors:
        sys.exit("\n".join(errors))
    print(f"All {len(expected)} short race packages assigned exactly once")


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("shard", nargs="?", choices=["all", *SHARDS], default="all")
    parser.add_argument("--check", nargs="*", choices=SHARDS, metavar="SHARD")
    args = parser.parse_args()
    try:
        if args.check is not None:
            check_coverage(args.check or SHARDS)
            return
        for module, patterns in (ALL if args.shard == "all" else SHARDS[args.shard]).items():
            run_go(module, ("test", "-race", "-short", "-count=1", *patterns))
    except subprocess.CalledProcessError as error:
        sys.exit(error.returncode)


if __name__ == "__main__":
    main()
