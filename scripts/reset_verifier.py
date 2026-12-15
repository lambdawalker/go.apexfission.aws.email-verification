"""One-off, checkout-scoped email verifier teardown. Default is read-only."""
import argparse
import getpass
import hashlib
from http.client import HTTPSConnection, HTTPException
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
from dataclasses import dataclass
from configparser import RawConfigParser, Error as ConfigError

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


class LoginRequired(RuntimeError):
    """An AWS identity check needs an interactive SSO session."""


class IdentityError(RuntimeError):
    """A failed identity check must stop discovery as well as teardown."""


def needs_login(stderr, profile):
    message = stderr.casefold()
    if "sso" in message and any(reason in message for reason in (
            "expired", "does not exist", "invalid", "refresh failed", "aws sso login")):
        return True
    if not any(reason in message for reason in (
            "expiredtoken", "unable to locate credentials", "invalidclienttokenid",
            "security token included in the request is expired")):
        return False
    # Generic credential errors also occur for static profiles.
    config = RawConfigParser()
    try:
        config.read(Path(os.getenv("AWS_CONFIG_FILE") or Path.home() / ".aws/config"), encoding="utf-8-sig")
    except ConfigError:
        raise IdentityError("Cannot parse the AWS profile configuration") from None
    section = "default" if profile == "default" else "profile " + profile
    return any(config.get(section, key, fallback="") for key in ("sso_session", "sso_start_url"))


def command(args, cwd, env, *, capture=True, missing=None):
    result = subprocess.run(args, cwd=cwd, env=env, text=True, encoding="utf-8",
                            capture_output=capture)
    if result.returncode:
        if missing and missing in (result.stderr or ""):
            return None
        if args[:3] == ["aws", "sts", "get-caller-identity"] and needs_login(result.stderr or "", env["AWS_PROFILE"]):
            raise LoginRequired("AWS SSO session unavailable")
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


def cloudflare_access(token, zones):
    # Check DNS access without mutating records or following redirects.
    if not token or not token.isascii() or not token.isprintable():
        return False
    for zone in sorted(zones):
        connection = HTTPSConnection("api.cloudflare.com", timeout=15)
        try:
            connection.request("GET", f"/client/v4/zones/{zone}/dns_records?per_page=1",
                               headers={"Authorization": "Bearer " + token})
            response = connection.getresponse()
            if response.status in (400, 401, 403):
                return False
            require(response.status == 200 and json.loads(response.read()).get("success") is True,
                    f"Cloudflare DNS check failed (HTTP {response.status})")
        except (HTTPException, OSError, ValueError):
            raise RuntimeError("Could not verify Cloudflare DNS access. Check connectivity and zone configuration") from None
        finally:
            connection.close()
    return True


def cloudflare_token(resources, token):
    zones = set()
    for r in resources:
        if r["type"].startswith("cloudflare:"):
            zone = (r.get("inputs") or {}).get("zoneId") or (r.get("outputs") or {}).get("zoneId")
            require(isinstance(zone, str) and re.fullmatch("[a-fA-F0-9]{32}", zone),
                    "Cannot verify Cloudflare zone in the saved stack")
            zones.add(zone)
    token = (token or "").strip()
    if token and cloudflare_access(token, zones):
        return token
    if token:
        print("Cloudflare rejected the saved token or it lacks DNS access. AWS SSO is separate.")
    token = getpass.getpass("Cloudflare API token with DNS Edit for the deployment zone: ").strip()
    require(cloudflare_access(token, zones), "Cloudflare token rejected. Check DNS permissions for this zone")
    return token


@dataclass
class Target:
    project: str
    stack: str
    saved: dict
    records: Path
    vault: Path
    name: str
    identity: str = ""
    index_salt: str = ""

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
        if os.getenv("AWS_CONFIG_FILE"):
            self.env["AWS_CONFIG_FILE"] = os.environ["AWS_CONFIG_FILE"]
        self.env.update(AWS_PROFILE=s["Profile"], AWS_REGION=s["Region"], AWS_DEFAULT_REGION=s["Region"],
                        AWS_PAGER="", PULUMI_BACKEND_URL=s["Backend"], PULUMI_SKIP_UPDATE_CHECK="true")
        self.cwd = ROOT
        self.github = None

    def aws(self, *args, **kw):
        return command(["aws", *args, "--output", "json"], self.cwd, self.env, **kw)

    def s3(self, action, *args, **kw):
        return self.aws("s3api", action, "--bucket", self.bucket,
                        "--expected-bucket-owner", self.saved["Account"], *args, **kw)

    def verify_account(self):
        profile = self.saved["Profile"]
        try:
            user = self.aws("sts", "get-caller-identity")
        except LoginRequired:
            print(f"AWS SSO sign-in required for {profile}. Complete login in the browser.", flush=True)
            try:
                login_env = {k: v for k, v in self.env.items()
                             if k not in ("PULUMI_CONFIG_PASSPHRASE", "CLOUDFLARE_API_TOKEN")}
                command(["aws", "sso", "login", "--profile", profile], self.cwd, login_env, capture=False)
                user = self.aws("sts", "get-caller-identity")
            except RuntimeError:
                raise IdentityError(f"AWS SSO login or identity verification failed for {profile}") from None
        except RuntimeError:
            raise IdentityError(f"Cannot verify AWS identity for {profile}. Check AWS configuration and connectivity") from None
        if user.get("Account") != self.saved["Account"]:
            raise IdentityError(f"AWS account mismatch for {profile}")

    def verify(self):
        self.verify_account()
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
        if self.index_salt and resources:
            require(index_salt(state) == self.index_salt, "Index encryption configuration changed")
        matched_url = False
        for r in resources:
            require(r["urn"].startswith(prefix) and r["type"], "Wrong Pulumi stack or project")
            if r["type"] == "pulumi:pulumi:Stack":
                outputs = r.get("outputs", {})
                if self.identity and outputs.get("deploymentIdentity"):
                    require(outputs["deploymentIdentity"] == self.identity, "Deployment identity mismatch")
                if self.saved.get("URL") and outputs.get("discoveryURL"):
                    require(outputs["discoveryURL"] == self.saved["URL"], "Index URL mismatch")
                    matched_url = True
            require(not r.get("retainOnDelete"), f"Resolve retained resource {r['urn']} first")
        managed = [r for r in resources if not r.get("external") and not r["type"].startswith("pulumi:")]
        require(not managed or not self.saved.get("URL") or matched_url, "Missing discovery URL in index state")
        return managed

    def workspace(self, path):
        self.cwd = path
        self.cwd.mkdir()
        (self.cwd / "Pulumi.yaml").write_text(f"name: {self.project}\nruntime: go\n")

    def plan(self, tmp):
        self.workspace(tmp / self.stack)
        print(f"  {self.project} / {self.stack}  {self.saved['Profile']}  {self.saved['Region']}  {self.saved['Backend']}")
        self.verify()
        self.resources = self.inspect() if self.exists() else None
        if self.resources is None:
            marker = self.records / "reset-stack.json"
            removed = marker.exists() and read(marker) == {"stack": self.stack, "backend": self.saved["Backend"]}
            expected = ((self.project == INDEX and "Environment" in self.saved) or (self.records / "stack.json").exists() or self.saved.get("URL")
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
            self.env["CLOUDFLARE_API_TOKEN"] = cloudflare_token(self.resources, token)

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


def pulumi_backends():
    """Use backend locations only. Never forward credentials from Pulumi history."""
    path = Path(os.environ.get("PULUMI_HOME") or Path.home() / ".pulumi") / "credentials.json"
    history = read(path) if path.is_file() else {}
    locations = [os.getenv("PULUMI_BACKEND_URL"), history.get("current"),
                 *(history.get("accounts") or {}), *(history.get("accessTokens") or {})]
    return {url.rstrip("/") for url in locations if isinstance(url, str)
            and re.fullmatch(r"s3://[a-z0-9.-]+(?:/[A-Za-z0-9._/-]*)?", url) and ".." not in url}


def index_locations(targets):
    """Find live checkpoints, ignoring history, backups and other named stacks."""
    access = targets[0]
    access.verify_account()
    account = access.saved["Account"]
    known = {t.saved["Backend"].rstrip("/") for t in targets} | pulumi_backends()
    buckets = {url.split("/")[2] for url in known}
    for bucket, owner in managed_buckets(targets).items():
        marker = owner.records / "reset-bucket.json"
        if marker.exists() and read(marker) == {"bucket": bucket}:
            owner.verify_account()
            if owner.s3("head-bucket", missing="(404)") is None:
                buckets.discard(bucket)
    incomplete = []
    try:
        listing = access.aws("s3api", "list-buckets", "--query", "Buckets[].Name")
        buckets.update(b for b in listing if re.search(r"test-?host|email-verification|discovery|infra-composer|pulumi-state", b))
    except RuntimeError:
        incomplete.append("bucket enumeration")
    found = set()
    for bucket in sorted(buckets):
        # Search only state locations. For known dedicated buckets the prefix
        # can be arbitrary, so filter the key listing in the AWS CLI.
        dedicated = re.search(r"test-?host|email-verification|discovery", bucket)
        prefixes = {url[5:].partition("/")[2] for url in known if url.split("/")[2] == bucket}
        searches = {""} if dedicated else {"infra-composer/" + access.name + "/", ".pulumi/stacks/"}
        if not dedicated:
            searches.update((p + "/" if p else "") + ".pulumi/stacks/" for p in prefixes)
        for prefix in sorted(searches):
            try:
                result = access.aws("s3api", "list-objects-v2", "--bucket", bucket,
                                    "--expected-bucket-owner", account, "--prefix", prefix,
                                    "--query", "Contents[?contains(Key, 'shared.json')].Key")
            except RuntimeError:
                incomplete.append(bucket)
                break
            for key in result or []:
                match = re.fullmatch(r"(?:(.+)/)?\.pulumi/stacks/(?:email-verification-discovery/)?shared\.json(?:\.gz)?", key)
                if match:
                    path = match[1] or ""
                    if ".." not in path and re.fullmatch(r"[A-Za-z0-9._/-]*", path):
                        found.add(("s3://" + bucket + "/" + path).rstrip("/"))
    return sorted(found), sorted(set(incomplete))


def index_salt(state):
    provider = state.get("secrets_providers") or {}
    if provider.get("type") == "passphrase":
        return (provider.get("state") or {}).get("salt")
    return None


def legacy_index(name, shared, targets, url, region, backend, no_index):
    config = ROOT / "infrastructure/cmd/discovery/Pulumi.shared.yaml"
    receipt = shared / "stack.json"
    marker = shared / "reset-stack.json"
    evidence = url or config.exists() or receipt.exists() or marker.exists()
    if no_index:
        require(not evidence, "Found legacy index evidence. Supply --index-backend s3://bucket/prefix")
        return None
    if not targets and not evidence and not backend:
        return None
    require(targets, "Need saved AWS settings to verify the legacy index")
    settings = targets[0].saved
    if receipt.exists() or marker.exists():
        saved = read(receipt if receipt.exists() else marker)
        require(saved.get("Stack", saved.get("stack")) == "shared", "Wrong index stack receipt")
        location = saved.get("Backend", saved.get("backend"))
        require(location and (not backend or backend == location), "Index backend differs from receipt")
        backend = location
        region = saved.get("Region", region)

    def candidate(location):
        saved = dict(settings, Backend=location, URL=url, Region=region or settings["Region"])
        return Target(INDEX, "shared", saved, shared, shared, name)

    if backend:
        return candidate(backend)
    print("Looking for the legacy discovery index in saved Pulumi backends and S3...")
    # Compare the per-stack passphrase salt without decrypting state or
    # reading the operator's passphrase. Never use a bucket name as proof.
    salt = None
    if config.is_file():
        field = re.search(r"""^encryptionsalt:[ \t]*['"]?([^\s'"]+)""",
                          safe(config).read_text(encoding="utf-8-sig"), re.MULTILINE)
        if field:
            salt = field[1]
    locations, incomplete = index_locations(targets)
    matches = []
    with tempfile.TemporaryDirectory() as tmp:
        for n, location in enumerate(locations):
            target = candidate(location)
            target.workspace(Path(tmp) / str(n))
            try:
                target.verify()
                if not target.exists():
                    incomplete.append(location)
                    continue
                state = target.pulumi("stack", "export", "--stack", "shared")["deployment"]
            except IdentityError:
                raise
            except RuntimeError:
                incomplete.append(location)
                continue
            prefix = f"urn:pulumi:shared::{INDEX}::"
            roots = [r for r in state["resources"] if r["type"] == "pulumi:pulumi:Stack"
                     and r["urn"].startswith(prefix)]
            if len(roots) != 1:
                incomplete.append(location)
                continue
            outputs = roots[0].get("outputs") or {}
            if region and outputs.get("discoveryRegion", region) != region:
                continue
            if url and outputs.get("discoveryURL") == url:
                matches.append(target)
            elif not url and salt and index_salt(state) == salt:
                target.index_salt = salt
                matches.append(target)
            elif not url or not outputs.get("discoveryURL"):
                incomplete.append(location)
    if incomplete:
        print("Unverified locations:", ", ".join(incomplete))
    if len(matches) == 1:
        print("Verified legacy discovery backend:", matches[0].saved["Backend"])
        return matches[0]
    if not evidence and not locations and not incomplete:
        print("No legacy index evidence or checkpoint found. Planning environment cleanup only.")
        return None
    if locations:
        print("Candidate locations:", ", ".join(locations))
    hint = "" if evidence else " If no index was deployed, use --no-index."
    raise RuntimeError("Could not identify one matching legacy index. Supply --index-backend s3://bucket/prefix." + hint)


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
    targets, urls, regions = [], set(), set()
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
        if legacy and (folder / "discovery.json").exists():
            discovery = read(folder / "discovery.json")
            require(str(discovery["URL"]).startswith("https://"), "Invalid discovery record")
            urls.add(discovery["URL"])
            if discovery.get("Region"):
                regions.add(discovery["Region"])
    require(len({t.saved["Account"] for t in targets}) <= 1, "Mixed AWS accounts")
    shared = safe(central / "shared")
    if (shared / "index.json").exists():
        s = read(shared / "index.json")
        require(s["Deployment"] == name and s["PulumiProject"] == INDEX and s["Stack"] in ("shared", "shared-" + slug),
                "Wrong shared index")
        targets.append(Target(INDEX, s["Stack"], s, shared, shared, name))
    elif legacy:
        require(len(urls) <= 1 and len(regions) <= 1, "Multiple legacy indexes detected")
        index = legacy_index(name, shared, targets, next(iter(urls), ""), next(iter(regions), ""),
                             index_backend, no_index)
        if index:
            targets.append(index)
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
    # Recheck live versions in case another process acquired a lock after
    # list-objects-v2. A latest delete marker is a released lock.
    for version in listing.get("Versions", []):
        if version["Key"].startswith(prefix + "locks/"):
            require(not version.get("IsLatest"), "Active Pulumi lock in the state bucket")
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
                            or re.fullmatch(r"(?:history|backups|locks)/" + path + r"/[^/]+", tail)
                            or re.fullmatch(r"locks/organization/" + path +
                                            r"/[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}\.json", tail))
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
                owner.verify_account()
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
    index.add_argument("--index-backend", help="override automatic legacy index discovery with s3://bucket/prefix")
    index.add_argument("--no-index", action="store_true", help="legacy deployment never had an index")
    args = parser.parse_args()
    try:
        run(args)
    except (RuntimeError, OSError, ValueError, KeyError, TypeError, EOFError, KeyboardInterrupt) as e:
        detail = str(e).rstrip(".") or "Cancelled"
        print(f"Stopped: {detail}. Check the last completed step before retrying.", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
