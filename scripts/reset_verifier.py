"""One-off, checkout-scoped email verifier teardown. Default is read-only."""
import argparse
import getpass
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
from dataclasses import dataclass

ROOT = Path(__file__).resolve().parents[1]
HOME = Path.home() / ".infra-composer"
REPO = "lambdawalker/go.apexfission.aws.email-verification"
HOST = "email-verification-testhost"
INDEX = "email-verification-discovery"


def require(ok, message):
    if not ok:
        raise RuntimeError(message)


def read(path):
    return json.loads(path.read_text(encoding="utf-8-sig"))


def safe(path):
    require(not path.is_symlink() and not getattr(path, "is_junction", lambda: False)()
            and path.resolve() == path.absolute(), f"Refusing redirected path {path}")
    return path


def command(args, cwd, env, *, capture=True, missing=None):
    result = subprocess.run(args, cwd=cwd, env=env, text=True, encoding="utf-8",
                            capture_output=capture)
    if result.returncode:
        if missing and missing in (result.stderr or ""):
            return None
        # Never echo stack exports, credentials, or GitHub variable values.
        raise RuntimeError(f"{' '.join(args[:3])} failed. Check the selected profile, permissions and state.")
    if capture:
        return json.loads(result.stdout) if result.stdout.strip() else {}


def unlock(path, password, magic):
    try:
        from cryptography.hazmat.primitives.ciphers.aead import AESGCM
        from cryptography.exceptions import InvalidTag
    except ImportError:
        raise RuntimeError("Use uv run --locked scripts/reset_verifier.py for vault support") from None
    raw = safe(path).read_bytes()
    require(raw[:4] == magic and len(raw) >= 48, f"Invalid vault {path}")
    key = hashlib.pbkdf2_hmac("sha256", password.encode(), raw[4:20], 600000, 32)
    try:
        return AESGCM(key).decrypt(raw[20:32], raw[32:], str(path).encode()).decode()
    except InvalidTag:
        raise RuntimeError(f"Cannot unlock {path}. Check the original path and vault password.") from None


@dataclass
class Target:
    project: str
    stack: str
    saved: dict
    records: Path
    vault: Path
    name: str
    identity: str = ""

    def __post_init__(self):
        s = self.saved
        require(re.fullmatch(r"[0-9]{12}", s["Account"]) and s["Profile"]
                and re.fullmatch(r"[a-z]{2}(-[a-z]+)+-[0-9]+", s["Region"])
                and re.fullmatch(r"s3://[a-z0-9.-]+(?:/[A-Za-z0-9._/-]+)?", s["Backend"])
                and ".." not in s["Backend"], f"Invalid AWS target for {self.stack}")
        self.bucket = s["Backend"][5:].split("/")[0]
        receipt = self.records / "stack.json"
        if receipt.exists():
            r = read(receipt)
            require(r["Stack"] == self.stack and all(r[k] == s[k] for k in ("Account", "Region", "Backend")),
                    f"Stack receipt mismatch for {self.stack}")
        self.env = {k: v for k, v in os.environ.items() if not k.startswith(("AWS_", "PULUMI_"))}
        self.env.update(AWS_PROFILE=s["Profile"], AWS_REGION=s["Region"], AWS_DEFAULT_REGION=s["Region"],
                        AWS_PAGER="", PULUMI_BACKEND_URL=s["Backend"], PULUMI_SKIP_UPDATE_CHECK="true")
        self.cwd = ROOT
        self.github = None

    def aws(self, *args, **kw):
        return command(["aws", *args, "--output", "json"], self.cwd, self.env, **kw)

    def s3(self, action, *args, **kw):
        return self.aws("s3api", action, "--bucket", self.bucket,
                        "--expected-bucket-owner", self.saved["Account"], *args, **kw)

    def verify(self):
        try:
            user = self.aws("sts", "get-caller-identity")
        except RuntimeError:
            raise RuntimeError(f"Check AWS credentials. For SSO run aws sso login --profile {self.saved['Profile']}") from None
        require(user["Account"] == self.saved["Account"], "AWS account mismatch")
        self.s3("head-bucket")

    def pulumi(self, *args, **kw):
        return command(["pulumi", *args, "--non-interactive"], self.cwd, self.env, **kw)

    def exists(self):
        rows = self.pulumi("stack", "ls", "--json")
        require(isinstance(rows, list), "Invalid Pulumi listing")
        return any(row["name"].split("/")[-1] == self.stack for row in rows)

    def inspect(self):
        state = self.pulumi("stack", "export", "--stack", self.stack)["deployment"]
        require(not state.get("pending_operations"), f"Reconcile pending operations on {self.stack}")
        prefix = f"urn:pulumi:{self.stack}::{self.project}::"
        resources = state["resources"]
        for r in resources:
            require(r["urn"].startswith(prefix) and r["type"], "Wrong Pulumi stack or project")
            if r["type"] == "pulumi:pulumi:Stack":
                outputs = r.get("outputs", {})
                if self.identity and outputs.get("deploymentIdentity"):
                    require(outputs["deploymentIdentity"] == self.identity, "Deployment identity mismatch")
                if self.saved.get("URL") and outputs.get("discoveryURL"):
                    require(outputs["discoveryURL"] == self.saved["URL"], "Index URL mismatch")
            require(not r.get("retainOnDelete"), f"Resolve retained resource {r['urn']} first")
        return [r for r in resources if not r.get("external") and not r["type"].startswith("pulumi:")]

    def plan(self, tmp):
        self.cwd = tmp / self.stack
        self.cwd.mkdir()
        (self.cwd / "Pulumi.yaml").write_text(f"name: {self.project}\nruntime: go\n")
        print(f"  {self.project} / {self.stack}  {self.saved['Profile']}  {self.saved['Region']}  {self.saved['Backend']}")
        self.verify()
        self.resources = self.inspect() if self.exists() else None
        if self.resources is None:
            marker = self.records / "reset-stack.json"
            removed = marker.exists() and read(marker) == {"stack": self.stack, "backend": self.saved["Backend"]}
            expected = ((self.records / "stack.json").exists() or self.saved.get("URL")
                        or (self.records / "applied.json").exists())
            require(removed or not expected, "Expected stack missing. Verify the backend and deployment records.")
            print("    Stack absent")
        else:
            for r in self.resources:
                print("    ", r["type"], r["urn"].split("::")[-1], "(protected)" if r.get("protect") else "")
        self.check_github()

    def credentials(self, password, central):
        if self.resources is None:
            return
        vault = self.vault / "vault.bin"
        secret = (unlock(vault, password, b"OCV1") if vault.exists()
                  else getpass.getpass(f"Pulumi passphrase for {self.stack}: "))
        require(secret, "Empty Pulumi passphrase")
        self.env["PULUMI_CONFIG_PASSPHRASE"] = secret
        if any(r["type"].startswith("cloudflare:") for r in self.resources):
            token = self.env.get("CLOUDFLARE_API_TOKEN")
            for folder in (self.vault, central):
                path = folder / "credentials.bin"
                if not token and path.exists():
                    token = json.loads(unlock(path, password, b"ICV1")).get("cloudflare")
            self.env["CLOUDFLARE_API_TOKEN"] = token or getpass.getpass("Cloudflare API token: ")
            require(self.env["CLOUDFLARE_API_TOKEN"], "Missing Cloudflare token")

    def destroy(self):
        self.verify()
        require(self.exists() == (self.resources is not None), "Stack listing changed")
        if self.resources is None:
            return
        require(self.inspect() == self.resources, "Stack changed since review. Re-run the plan.")
        for r in self.resources:
            if r.get("protect"):
                self.pulumi("state", "unprotect", r["urn"], "--stack", self.stack, "--yes", capture=False)
        if self.resources:
            self.pulumi("destroy", "--stack", self.stack, "--yes", capture=False)
        require(not self.inspect(), f"Resources remain in {self.stack}")
        self.records.mkdir(parents=True, exist_ok=True)
        safe(self.records / "reset-stack.json").write_text(json.dumps({"stack": self.stack, "backend": self.saved["Backend"]}), encoding="utf-8")
        self.pulumi("stack", "rm", self.stack, "--yes", capture=False)
        require(not self.exists(), f"Stack still exists: {self.stack}")

    def check_github(self):
        self.github = None
        if self.project != HOST:
            return
        name = "testhost-" + self.saved["Environment"]
        receipt = self.records / f"github-{name}.json"
        if not receipt.exists():
            require(not (self.records / "github-settings.json").exists(), "Incomplete GitHub setup. Reconcile first.")
            return
        r = read(receipt)
        require(r["Repository"] == REPO and r["Environment"] == name and r.get("CompletedAt")
                and not r["CompletedAt"].startswith("0001"), "Invalid GitHub receipt")
        base = f"repos/{REPO}/environments/{name}"
        remote = command(["gh", "api", base], self.cwd, self.env, missing="HTTP 404")
        if remote is None:
            return
        for key, value in {"BENCH_PROJECT": self.name, "BENCH_ACCOUNT": self.saved["Account"],
                           "BENCH_BACKEND": self.saved["Backend"]}.items():
            variable = command(["gh", "api", base + "/variables/" + key], self.cwd, self.env)
            require(variable["value"] == value, f"GitHub scope mismatch for {name}")
        self.github = base
        print("    GitHub environment including secrets and protections:", name)


def discover(index_backend, no_index):
    local = safe(ROOT / ".deploy")
    old, new = local / "project.json", local / "deployment.json"
    require(old.exists() != new.exists(), "Expected exactly one legacy or named deployment binding in .deploy")
    legacy = old.exists()
    binding = read(old if legacy else new)
    name = binding["Name"] if legacy else binding
    require(re.fullmatch(r"[a-z][a-z0-9]*(?:[.-][a-z0-9]+)*", name) and len(name) <= 120, "Invalid deployment")
    central = safe(HOME / name)
    registry = safe(HOME / "_deployments" / (name + ".json"))
    require(central.is_dir(), f"Missing {central}")
    require(not (HOME / "_deployments" / (name + ".lock")).exists(), "Deployment is locked")
    if legacy:
        require(binding["Version"] == 1 and binding == read(central / "project.json") and Path(binding["Root"]) == ROOT
                and not registry.exists(), "Wrong legacy checkout or conflicting deployment")
    else:
        r = read(registry)
        require(r["Version"] == 2 and (r["Name"], r["Repository"], r["PulumiProject"], r["IndexProject"]) ==
                (name, REPO, HOST, INDEX), "Wrong repository or deployment")
        require(not index_backend and not no_index, "Named deployments use the saved index record")
    for folder in (local, central):
        require(not any(folder.rglob("*.lock")), f"Close running wizards and reconcile locks in {folder}")
    slug = re.split("[.-]", name)[-1][:12] + "-" + hashlib.sha256(name.encode()).hexdigest()[:12]
    targets, urls = [], set()
    if legacy:
        local_envs = safe(local / "environments")
        if local_envs.exists():
            for folder in local_envs.iterdir():
                if folder.is_dir() and (folder / "settings.json").exists():
                    require((central / "environments" / folder.name / "settings.json").is_file(),
                            f"Missing central settings for {folder.name}. Restore before resetting.")
    envs = safe(central / "environments")
    for folder in sorted(envs.iterdir()) if envs.exists() else []:
        if not safe(folder).is_dir():
            continue
        env = folder.name
        require(re.fullmatch("[a-z][a-z0-9-]{0,30}", env) and env not in ("prod", "production"), "Unsafe environment")
        settings = folder / "settings.json"
        if not settings.exists():
            require(not any((folder / f).exists() for f in ("stack.json", "state-bucket.json", "applied.json")),
                    f"Recover missing settings in {folder}")
            continue
        s = read(settings)
        require(s["Environment"] == env and s["Version"] == 1, "Wrong saved environment")
        vault = safe(local / "environments" / env) if legacy else folder
        if legacy and (vault / "settings.json").exists():
            local_settings = read(vault / "settings.json")
            require(all(local_settings[k] == s[k] for k in ("Account", "Region", "Backend", "Environment")),
                    f"Local and central settings differ for {env}")
        stack = ("test" if legacy else slug) + "-" + env
        targets.append(Target(HOST, stack, s, folder, vault, name, "" if legacy else name + "-" + env))
        if (folder / "discovery.json").exists():
            urls.add(read(folder / "discovery.json")["URL"])
    shared = safe(central / "shared")
    if (shared / "index.json").exists():
        s = read(shared / "index.json")
        require(s["Deployment"] == name and s["PulumiProject"] == INDEX and s["Stack"] in ("shared", "shared-" + slug),
                "Wrong shared index")
        targets.append(Target(INDEX, s["Stack"], s, shared, shared, name))
    elif legacy:
        require(len(urls) <= 1, "Multiple legacy indexes detected")
        if not index_backend and not no_index:
            if urls:
                print("Saved legacy index endpoint:", next(iter(urls)))
            index_backend = input("Legacy discovery index S3 backend (enter NONE if never deployed): ").strip()
            require(index_backend, "Index selection required")
            no_index = index_backend == "NONE"
        if no_index:
            require(not urls and not (ROOT / "infrastructure/cmd/discovery/Pulumi.shared.yaml").exists(),
                    "Found legacy index evidence. Supply --index-backend s3://bucket/prefix")
        else:
            require(targets, "Need saved AWS settings to verify the legacy index")
            s = dict(targets[0].saved, Backend=index_backend, URL=next(iter(urls), ""))
            targets.append(Target(INDEX, "shared", s, shared, shared, name))
    else:
        require(not targets and not (shared / "stack.json").exists() and not (shared / "state-bucket.json").exists(),
                "Missing shared index record. Recover it before reset.")
    require(len({t.saved["Account"] for t in targets}) <= 1, "Mixed AWS accounts")
    if legacy and not targets:
        require(not list((ROOT / "infrastructure/cmd/testhost").glob("Pulumi.*.yaml")), "Missing environment records")
    return name, central, None if legacy else registry, targets


def bucket_versions(owner, targets):
    """Allow only this deployment's Pulumi metadata and reviewed stack histories."""
    prefix = f"infra-composer/{owner.name}/.pulumi/"
    tags = owner.s3("get-bucket-tagging", missing="NoSuchTagSet") or {}
    values = {row["Key"]: row["Value"] for row in tags.get("TagSet", [])}
    for key, expected in {"Project": owner.name, "ManagedBy": "infra-composer",
                          "Component": "deployment-state", "ic:owner": "github.com/" + REPO}.items():
        require(values.get(key, expected) == expected, f"Conflicting ownership of {owner.bucket}")
    locks = owner.s3("list-objects-v2", "--prefix", prefix + "locks/")
    require(not locks.get("Contents"), "Active Pulumi lock in the state bucket")
    listing = owner.s3("list-object-versions")
    require(not listing.get("IsTruncated"), "Incomplete S3 listing")
    objects = []
    for v in listing.get("Versions", []) + listing.get("DeleteMarkers", []):
        key = v["Key"]
        require(key.startswith(prefix), f"Unrelated data in {owner.bucket}. Retaining state.")
        tail = key[len(prefix):]
        allowed = tail == "meta.yaml"
        for t in targets:
            if t.bucket != owner.bucket:
                continue
            path = re.escape(t.project + "/" + t.stack)
            allowed |= bool(re.fullmatch(r"stacks/" + path + r"\.json(?:\.gz)?(?:\.bak)?", tail)
                            or re.fullmatch(r"(?:history|backups|locks)/" + path + r"/[^/]+", tail))
        require(allowed, f"Unrecognized state key {tail}. Retaining state.")
        objects.append({"Key": key, "VersionId": v["VersionId"]})
    return objects


def managed_buckets(targets):
    owners = {}
    for t in targets:
        receipt = t.records / "state-bucket.json"
        if not receipt.exists():
            continue
        r = read(receipt)
        require(r.get("Created") is True and r["Name"] == t.bucket and r["Account"] == t.saved["Account"]
                and r["Region"] == t.saved["Region"]
                and re.fullmatch("testhost-state-" + r["Account"] + "-[0-9a-f]{12}", t.bucket)
                and t.saved["Backend"] == f"s3://{t.bucket}/infra-composer/{t.name}",
                f"Conflicting bucket receipt for {t.stack}")
        owners[t.bucket] = t
    return owners


def purge(owner, targets):
    owner.verify()
    for t in targets:
        if t.bucket == owner.bucket:
            require(not t.exists(), f"Stack reappeared: {t.stack}")
    objects = bucket_versions(owner, targets)
    # A retry can distinguish a previously deleted bucket from missing access.
    marker = owner.records / "reset-bucket.json"
    safe(marker).write_text(json.dumps({"bucket": owner.bucket}), encoding="utf-8")
    for i in range(0, len(objects), 1000):
        body = json.dumps({"Objects": objects[i:i+1000], "Quiet": True})
        batch = owner.cwd / "delete.json"
        batch.write_text(body, encoding="ascii")
        result = owner.s3("delete-objects", "--delete", "file://delete.json")
        require(not result.get("Errors"), f"Failed to empty {owner.bucket}")
    require(not bucket_versions(owner, targets), f"Bucket changed: {owner.bucket}")
    owner.s3("delete-bucket")


def cleanup_paths(central, registry, targets):
    paths = [ROOT / ".testhost", ROOT / "dist/testhost", ROOT / "dist/discovery"]
    for t in targets:
        folder = ROOT / "infrastructure/cmd" / ("testhost" if t.project == HOST else "discovery")
        paths.extend(folder / ("Pulumi." + t.stack + ext) for ext in (".yaml", ".json"))
    paths.extend([central, ROOT / ".deploy"])
    if registry:
        paths.append(registry)
    return [safe(p) for p in paths if p.exists()]


def run(args):
    name, central, registry, targets = discover(args.index_backend, args.no_index)
    account = targets[0].saved["Account"] if targets else "LOCAL"
    print(f"Email verification reset / {name} / {account}")
    original_targets = tuple(targets)
    paths = cleanup_paths(central, registry, original_targets)
    owners = managed_buckets(targets)
    with tempfile.TemporaryDirectory() as temp:
        for bucket, owner in list(owners.items()):
            marker = owner.records / "reset-bucket.json"
            if marker.exists() and read(marker) == {"bucket": bucket}:
                require(owner.aws("sts", "get-caller-identity")["Account"] == account, "Wrong AWS account")
                if owner.s3("head-bucket", missing="(404)") is None:
                    print("Already deleted:", bucket)
                    targets = [t for t in targets if t.bucket != bucket]
                    del owners[bucket]
        for t in targets:
            t.plan(Path(temp))
        for bucket in sorted({t.bucket for t in targets}):
            if bucket in owners:
                versions = bucket_versions(owners[bucket], targets)
                print("Delete dedicated state bucket including all versions:", bucket, len(versions))
            else:
                print("Keep externally supplied state bucket:", bucket)
        for p in paths:
            print("Delete local files including any saved secrets:", p)
        if not args.apply:
            print("Read-only plan. Re-run with --apply to review and confirm deletion.")
            return
        phrase = f"DELETE {name} {account}"
        require(input(f"Permanent deletion. Type {phrase} to proceed: ") == phrase, "Cancelled")
        password = ""
        if any(t.resources is not None and (t.vault / "vault.bin").exists() for t in targets):
            password = getpass.getpass("Composer vault password: ")
        for t in targets:
            t.credentials(password, central)
        for t in targets:
            print("Removing", t.stack, flush=True)
            t.destroy()
        for t in targets:
            if t.github:
                t.check_github()
                if t.github:
                    command(["gh", "api", "--method", "DELETE", t.github], t.cwd, t.env)
        for owner in owners.values():
            purge(owner, targets)
        require(not any(central.rglob("*.lock")) and not any((ROOT / ".deploy").rglob("*.lock")),
                "Wizard started during teardown. Check the workspace.")
        require(paths == cleanup_paths(central, registry, original_targets), "Local paths changed. Recheck before removal.")
        for p in paths:
            if p.is_dir():
                shutil.rmtree(p)
            else:
                p.unlink()
    print("Reset complete. Return to main before starting the wizard.")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--apply", action="store_true", help="prompt for permanent deletion after inventory")
    index = parser.add_mutually_exclusive_group()
    index.add_argument("--index-backend", help="legacy shared index s3://bucket/prefix")
    index.add_argument("--no-index", action="store_true", help="legacy deployment never had an index")
    args = parser.parse_args()
    try:
        run(args)
    except (RuntimeError, OSError, ValueError, KeyError, TypeError, EOFError, KeyboardInterrupt) as e:
        print(f"Stopped: {e}. Check the last completed step before retrying.", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
