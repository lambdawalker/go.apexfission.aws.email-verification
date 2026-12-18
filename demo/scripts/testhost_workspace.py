"""Prepare deployment settings for a legacy checkout or a fresh CI runner.

Legacy mode rewrites the local deployment manifest. Named CI mode restores the
shared domain and index records without copying a workstation vault.
"""

import argparse
import json
import os
from pathlib import Path
import re


def select_legacy(root):
    if (root / ".deploy/deployment.json").exists():
        raise ValueError("Use a checkout without a named deployment binding")
    path = root / "deploy.json"
    spec = json.loads(path.read_text())
    if not spec.get("DeploymentRegistry"):
        return
    for key in ("DeploymentRegistry", "DeploymentDomain", "EnvironmentHostnames", "StackIdentity", "StandardIndex"):
        del spec[key]
    spec.update(json.loads((root / "demo/scripts/legacy-testhost.json").read_text()))
    path.write_text(json.dumps(spec, indent=2) + "\n")


def prepare_runner(root, home, env):
    # Restore only non-secret Composer records. Never import a workstation vault.
    name = env["PROJECT"]
    if len(name) > 120 or not re.fullmatch(r"[a-z][a-z0-9]*(?:[.-][a-z0-9]+)*", name):
        raise ValueError("Invalid BENCH_PROJECT")
    spec = json.loads((root / "deploy.json").read_text())
    index = json.loads(env["BENCH_INDEX_RECORD"])
    domain = json.loads(env["BENCH_DOMAIN_RECORD"])
    if (index["Deployment"] != name or index["Account"] != env["BENCH_ACCOUNT"]
            or index["PulumiProject"] != spec["StandardIndex"]["PulumiProject"]
            or not index["URL"] or not index["AppliedAt"]):
        raise ValueError("Shared index does not match this deployment")
    record = dict(Version=2, Name=name, Repository=spec["Repository"].lower(),
                  PulumiProject=spec["PulumiProject"], IndexProject=index["PulumiProject"])
    base = home / ".infra-composer"
    target = base / name
    base.mkdir(mode=0o700, exist_ok=True)
    (base / "_deployments").mkdir(mode=0o700, exist_ok=True)
    target.mkdir(mode=0o700)
    (target / "shared").mkdir(mode=0o700)
    for path, data in [(base / "_deployments" / (name + ".json"), record),
                       (target / "domain.json", domain),
                       (target / "shared/index.json", index)]:
        with path.open("x") as output:
            json.dump(data, output)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=["legacy", "named-ci"])
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[2]
    if args.mode == "legacy":
        select_legacy(root)
    elif os.environ.get("GITHUB_ACTIONS") == "true":
        prepare_runner(root, Path.home(), os.environ)
    else:
        parser.error("named-ci requires a fresh GitHub Actions runner")
