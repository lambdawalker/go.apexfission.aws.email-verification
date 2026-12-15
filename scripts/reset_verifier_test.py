"""Offline reset tests. No command can reach AWS, GitHub or Pulumi."""
from contextlib import redirect_stdout
from io import StringIO
import json
import os
from pathlib import Path
from tempfile import TemporaryDirectory
from types import SimpleNamespace
import unittest
from unittest.mock import patch

import reset_verifier as reset


def save(path, value):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(value), encoding="utf-8")


class ResetTests(unittest.TestCase):
    def setUp(self):
        temp = TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        root = Path(temp.name).resolve()
        self.root, self.home = root / "checkout", root / "home"
        self.local = self.root / ".deploy"
        self.name, self.account = "test-host", "123456789012"
        self.central = self.home / self.name
        self.folder = self.central / "environments/dev"
        record = dict(Name=self.name, Version=1, Root=str(self.root))
        save(self.local / "project.json", record)
        save(self.central / "project.json", record)
        self.settings = dict(Version=1, Environment="dev", Profile="test", Account=self.account,
                             Region="us-east-2", Backend="s3://external/host")
        save(self.folder / "settings.json", self.settings)
        self.other = self.home / "other/environments/test/settings.json"
        save(self.other, self.settings)
        self.args = SimpleNamespace(index_backend="s3://external/discovery", no_index=False, apply=True)
        self.locations = {}
        self.calls = []
        self.stacks = {"test-dev": True, "shared": True}
        self.versions = []
        self.markers = []
        self.active = []
        self.pending = False
        self.fail = False
        for mock in (patch.dict(os.environ, PULUMI_HOME=str(root / "pulumi"), PULUMI_BACKEND_URL=""),
                     patch.object(reset, "ROOT", self.root), patch.object(reset, "HOME", self.home),
                     patch.object(reset, "command", side_effect=self.fake),
                     patch("builtins.input", return_value=f"DELETE {self.name} {self.account}"),
                     patch("getpass.getpass", return_value="fixture")):
            mock.start()
            self.addCleanup(mock.stop)
        output = redirect_stdout(StringIO())
        output.__enter__()
        self.addCleanup(output.__exit__, None, None, None)

    def fake(self, args, cwd, env, **kw):
        stack = cwd.name
        self.calls.append((stack, args))
        if args[0] == "aws":
            if args[1] == "sts":
                return {"Account": self.account}
            op = args[2]
            if op == "list-buckets":
                return [url.split("/")[2] for url in self.locations]
            if op == "list-objects-v2" and "--query" in args:
                bucket = args[args.index("--bucket") + 1]
                prefix = args[args.index("--prefix") + 1]
                keys = [url.split("/", 3)[3] + "/.pulumi/stacks/" + reset.INDEX + "/shared.json.gz"
                        for url in self.locations if url.split("/")[2] == bucket]
                return [k for k in keys if k.startswith(prefix)]
            if op == "list-objects-v2":
                self.assertTrue(args[args.index("--prefix") + 1].endswith("/.pulumi/locks/"))
                return {"Contents": self.active}
            if op == "list-object-versions":
                return {"Versions": self.versions, "DeleteMarkers": self.markers}
            if op == "delete-objects":
                self.assertEqual(json.loads((cwd / "delete.json").read_text())["Objects"], self.versions + self.markers)
                self.versions = []
                self.markers = []
            elif op not in ("head-bucket", "get-bucket-tagging", "list-objects-v2", "delete-bucket"):
                raise AssertionError(args)
            return {}
        self.assertEqual(args[0], "pulumi")
        if cwd.name.isdigit():
            stack = "shared"
        self.assertIn("--non-interactive", args)
        if args[1:3] == ["stack", "ls"]:
            return [{"name": stack}] if stack in self.stacks else []
        self.assertEqual(args[args.index("--stack") + 1] if "--stack" in args else args[3], stack)
        if args[1:3] == ["stack", "export"]:
            project = reset.INDEX if stack.startswith("shared") else reset.HOST
            urn = f"urn:pulumi:{stack}::{project}::aws:test:Item::demo"
            rows = [{"urn": urn, "type": "aws:test:Item", "protect": True}] if self.stacks[stack] else []
            if stack == "shared" and self.stacks[stack] and env["PULUMI_BACKEND_URL"] in self.locations:
                rows.append({"urn": f"urn:pulumi:shared::{project}::pulumi:pulumi:Stack::index",
                             "type": "pulumi:pulumi:Stack",
                             "outputs": {"discoveryURL": self.locations[env["PULUMI_BACKEND_URL"]]}})
            return {"deployment": {"resources": rows, "pending_operations": [1] if self.pending else [],
                                    "secrets_providers": {"type": "passphrase", "state": {"salt": "v1:fixture"}}}}
        if args[1] == "destroy":
            if self.fail:
                raise RuntimeError("failed destroy")
            self.stacks[stack] = False
        elif args[1:3] == ["stack", "rm"]:
            self.assertFalse(self.stacks.pop(stack))
        elif args[1:3] != ["state", "unprotect"]:
            raise AssertionError(args)
        return {}

    def test_plan(self):
        self.args.apply = False
        reset.run(self.args)
        self.assertTrue(self.central.exists())
        self.assertFalse(any("--yes" in a for _, a in self.calls))

    def test_confirmation(self):
        with patch("builtins.input", return_value="yes"), self.assertRaisesRegex(RuntimeError, "Cancelled"):
            reset.run(self.args)
        self.assertFalse(any("--yes" in a for _, a in self.calls))

    def test_legacy(self):
        reset.run(self.args)
        self.assertEqual([s for s, a in self.calls if a[1] == "destroy"], ["test-dev", "shared"])
        self.assertFalse(any("delete-bucket" in a for _, a in self.calls))
        self.assertFalse(self.central.exists())
        self.assertFalse(self.local.exists())
        self.assertTrue(self.other.exists())

    def test_named(self):
        (self.local / "project.json").unlink()
        save(self.local / "deployment.json", self.name)
        registry = self.home / "_deployments/test-host.json"
        save(registry, dict(Version=2, Name=self.name, Repository=reset.REPO, PulumiProject=reset.HOST,
                            IndexProject=reset.INDEX))
        slug = "host-" + reset.hashlib.sha256(self.name.encode()).hexdigest()[:12]
        save(self.central / "shared/index.json", dict(self.settings, Deployment=self.name,
             PulumiProject=reset.INDEX, Stack="shared-" + slug))
        self.stacks = {slug + "-dev": True, "shared-" + slug: True}
        self.args.index_backend = None
        reset.run(self.args)
        self.assertFalse(self.stacks)
        self.assertFalse(registry.exists())

    def test_failed_environment(self):
        self.fail = True
        with self.assertRaisesRegex(RuntimeError, "failed destroy"):
            reset.run(self.args)
        self.assertTrue(self.central.exists() and self.local.exists())
        self.assertTrue(self.stacks["shared"])
        self.assertFalse(any("delete-bucket" in a for _, a in self.calls))

    def test_pending(self):
        self.pending = True
        with self.assertRaisesRegex(RuntimeError, "pending"):
            reset.run(self.args)
        self.assertFalse(any("--yes" in a for _, a in self.calls))

    def test_wrong_account(self):
        self.account = "000000000000"
        with self.assertRaisesRegex(RuntimeError, "account mismatch"):
            reset.run(self.args)
        self.assertTrue(self.central.exists())

    def bucket(self, key):
        name = "testhost-state-" + self.account + "-0123456789ab"
        save(self.folder / "state-bucket.json", dict(Created=True, Name=name, Account=self.account, Region="us-east-2"))
        save(self.folder / "settings.json", dict(self.settings, Backend="s3://" + name + "/infra-composer/test-host"))
        self.versions = [dict(Key=key, VersionId="123")]

    def test_bucket(self):
        self.bucket("infra-composer/test-host/.pulumi/stacks/email-verification-testhost/test-dev.json")
        reset.run(self.args)
        self.assertEqual(sum("delete-bucket" in a for _, a in self.calls), 1)

    lock_key = ("infra-composer/test-host/.pulumi/locks/organization/"
                "email-verification-testhost/test-dev/0e8beda8-8c46-4abf-a7ef-fa64549b1d42.json")

    def test_removed_pulumi_lock_versions(self):
        self.bucket(self.lock_key)
        self.versions.append(dict(Key=self.lock_key.replace("organization/", ""), VersionId="old"))
        self.markers.append(dict(Key=self.lock_key, VersionId="marker"))
        reset.run(self.args)
        self.assertTrue(any("delete-bucket" in a for _, a in self.calls))

    def test_live_pulumi_lock_blocks_teardown(self):
        self.bucket(self.lock_key)
        self.active = [{"Key": self.lock_key}]
        with self.assertRaisesRegex(RuntimeError, "Active Pulumi lock"):
            reset.run(self.args)
        self.assertFalse(any("--yes" in a or "delete-objects" in a for _, a in self.calls))

    def test_new_lock_during_listing_blocks_teardown(self):
        self.bucket(self.lock_key)
        self.versions[0]["IsLatest"] = True
        with self.assertRaisesRegex(RuntimeError, "Active Pulumi lock"):
            reset.run(self.args)
        self.assertFalse(any("--yes" in a or "delete-objects" in a for _, a in self.calls))

    def test_other_lock_paths_block_teardown(self):
        for old, new in [("organization", "other"), ("test-dev", "test-qa"),
                         ("email-verification-testhost", "other"), ("test-dev/", "test-dev/nested/")]:
            with self.subTest(new=new):
                self.bucket(self.lock_key.replace(old, new))
                with self.assertRaisesRegex(RuntimeError, "Unrecognized state key"):
                    reset.run(self.args)
        self.assertFalse(any("--yes" in a or "delete-objects" in a for _, a in self.calls))

    def test_unrelated_object(self):
        self.bucket("other/file")
        with self.assertRaisesRegex(RuntimeError, "Unrelated data"):
            reset.run(self.args)
        self.assertFalse(any("--yes" in a for _, a in self.calls))

    def test_no_index(self):
        self.args.no_index, self.args.index_backend = True, None
        reset.run(self.args)
        self.assertEqual(self.stacks, {"shared": True})

    def test_no_index_refuses_saved_discovery(self):
        self.args.no_index, self.args.index_backend = True, None
        save(self.folder / "discovery.json", {"URL": "https://index.example.test"})
        with self.assertRaisesRegex(RuntimeError, "index evidence"):
            reset.run(self.args)
        self.assertFalse(self.calls)

    def test_changed_stack(self):
        save(self.folder / "stack.json", dict(self.settings, Stack="test-other"))
        with self.assertRaisesRegex(RuntimeError, "Stack receipt mismatch"):
            reset.run(self.args)
        self.assertFalse(self.calls)

    def test_vault(self):
        try:
            from cryptography.hazmat.primitives.ciphers.aead import AESGCM
        except ImportError:
            self.skipTest("cryptography not installed")
        path = self.local / "vault.bin"
        salt, nonce = bytes(range(16)), bytes(range(12))
        key = reset.hashlib.pbkdf2_hmac("sha256", b"fixture", salt, 600000, 32)
        path.write_bytes(b"OCV1" + salt + nonce + AESGCM(key).encrypt(nonce, b"secret", str(path).encode()))
        self.assertEqual(reset.unlock(path, "fixture", b"OCV1"), "secret")
        with self.assertRaisesRegex(RuntimeError, "Cannot unlock"):
            reset.unlock(path, "wrong", b"OCV1")

    def test_auto_index_by_url(self):
        self.args.index_backend = None
        url = "https://example.test/v1/environments"
        save(self.folder / "discovery.json", {"URL": url, "Region": "us-east-1"})
        self.locations = {"s3://testhost-state-a/other": "https://other.example.test/v1/environments",
                          "s3://testhost-state-b/dir": url}
        target = reset.discover(None, False)[-1][-1]
        self.assertEqual(target.saved["Backend"], "s3://testhost-state-b/dir")
        self.assertEqual(target.saved["Region"], "us-east-1")
        reset.run(self.args)
        self.assertFalse(self.stacks)

    def test_pulumi_history_and_local_config(self):
        self.args.index_backend = None
        backend = "s3://custom-bucket/previous-index"
        save(Path(os.environ["PULUMI_HOME"]) / "credentials.json", {"accounts": {backend: {}}})
        config = self.root / "infrastructure/cmd/discovery/Pulumi.shared.yaml"
        config.parent.mkdir(parents=True)
        config.write_text('encryptionsalt: "v1:fixture"\n')
        self.locations = {backend: "https://example.test/v1/environments"}
        reset.run(self.args)
        self.assertFalse(self.stacks)

    def test_auto_no_index(self):
        self.args.index_backend = None
        reset.run(self.args)
        self.assertEqual(self.stacks, {"shared": True})

    def test_duplicate_url_stops_before_deletion(self):
        self.args.index_backend = None
        url = "https://example.test/v1/environments"
        save(self.folder / "discovery.json", {"URL": url})
        self.locations = {"s3://testhost-state-a/index": url, "s3://testhost-state-b/index": url}
        with self.assertRaisesRegex(RuntimeError, "one matching"):
            reset.run(self.args)
        self.assertFalse(any("--yes" in a for _, a in self.calls))

    def test_unlinked_index_is_never_adopted(self):
        self.args.index_backend = None
        self.locations = {"s3://testhost-state-a/index": "https://unknown.example.test/v1/environments"}
        with self.assertRaisesRegex(RuntimeError, "one matching"):
            reset.run(self.args)
        self.assertFalse(any("--yes" in a for _, a in self.calls))

    def test_incomplete_search_is_not_absence(self):
        self.args.index_backend = None
        with patch.object(reset, "index_locations", return_value=([], ["bucket enumeration"])):
            with self.assertRaisesRegex(RuntimeError, "one matching"):
                reset.run(self.args)
        self.assertTrue(self.central.exists())

    def test_saved_receipt_avoids_search(self):
        save(self.central / "shared/stack.json", dict(self.settings, Backend="s3://external/index", Stack="shared"))
        self.args.index_backend = None
        reset.run(self.args)
        self.assertFalse(any("list-buckets" in a for _, a in self.calls))
        self.assertFalse(self.stacks)

    def test_automatic_plan_never_prompts(self):
        self.args.index_backend = None
        self.args.apply = False
        with patch("builtins.input", side_effect=AssertionError("unexpected prompt")):
            reset.run(self.args)
        self.assertFalse(any("--yes" in a for _, a in self.calls))

    def test_wrong_index_backend_is_not_absence(self):
        del self.stacks["shared"]
        with self.assertRaisesRegex(RuntimeError, "Expected stack missing"):
            reset.run(self.args)
        self.assertFalse(any("--yes" in a for _, a in self.calls))

    def test_retry_after_index_removed(self):
        self.args.index_backend = None
        del self.stacks["shared"]
        save(self.central / "shared/reset-stack.json", {"stack": "shared", "backend": "s3://external/discovery"})
        reset.run(self.args)
        self.assertFalse(self.stacks)
        self.assertFalse(any("list-buckets" in a for _, a in self.calls))

    def test_expired_sso_login_and_recheck(self):
        target = reset.discover(self.args.index_backend, False)[-1][0]
        with patch.object(reset, "command", side_effect=[
                reset.LoginRequired(), None, {"Account": self.account}]) as calls:
            target.verify_account()
        self.assertEqual(calls.call_count, 3)
        login = calls.call_args_list[1]
        self.assertEqual(login.args[0], ["aws", "sso", "login", "--profile", "test"])
        self.assertFalse(login.kwargs["capture"])
        self.assertEqual(calls.call_args_list[2].args[0][:3], ["aws", "sts", "get-caller-identity"])

    def test_failed_login_never_reaches_teardown(self):
        for result in ([reset.LoginRequired(), RuntimeError("cancelled")],
                       [reset.LoginRequired(), None, reset.LoginRequired()],
                       [reset.LoginRequired(), None, {"Account": "000000000000"}],
                       [RuntimeError("network failure")]):
            with patch.object(reset, "command", side_effect=result) as calls:
                with self.assertRaises(reset.IdentityError):
                    reset.run(self.args)
                self.assertEqual(calls.call_count, len(result))
                self.assertTrue(self.central.exists())
                self.assertFalse(any("--yes" in c.args[0] for c in calls.call_args_list))

    def test_sso_error_detection(self):
        for message in ["Error loading SSO Token: Token for attestra does not exist",
                        "The SSO session associated with this profile has expired or is otherwise invalid.",
                        "Error when retrieving token from sso: Token has expired and refresh failed"]:
            self.assertTrue(reset.needs_login(message, "attestra"))
        config = self.home / "aws-config"
        config.write_text("[profile attestra]\nsso_session = org\n[profile legacy]\nsso_start_url = https://example.test")
        with patch.dict(os.environ, AWS_CONFIG_FILE=str(config)):
            self.assertTrue(reset.needs_login("ExpiredToken", "attestra"))
            self.assertTrue(reset.needs_login("Unable to locate credentials", "legacy"))
            self.assertFalse(reset.needs_login("ExpiredToken", "static"))
            self.assertFalse(reset.needs_login("AccessDenied", "attestra"))

    def test_cloudflare_replacement_token(self):
        zone = "1" * 32
        rows = [{"type": "cloudflare:index/dnsRecord:DnsRecord", "inputs": {"zoneId": zone}}]
        with patch.object(reset, "HTTPSConnection") as connect, patch("getpass.getpass", return_value="new") as prompt:
            conn = connect.return_value
            conn.getresponse.side_effect = [SimpleNamespace(status=401),
                                            SimpleNamespace(status=200, read=lambda: b'{"success":true}')]
            self.assertEqual(reset.cloudflare_token(rows, "old"), "new")
            prompt.assert_called_once()
            self.assertEqual(conn.request.call_count, 2)
            conn.request.assert_called_with("GET", f"/client/v4/zones/{zone}/dns_records?per_page=1",
                                            headers={"Authorization": "Bearer new"})

    def test_cloudflare_rejection_stops_before_unprotect(self):
        with patch.object(reset.Target, "inspect", return_value=[
                {"type": "cloudflare:index/dnsRecord:DnsRecord", "inputs": {"zoneId": "a"*32},
                 "protect": True, "urn": "fixture"}]), patch.object(reset, "cloudflare_access", return_value=False):
            with self.assertRaisesRegex(RuntimeError, "Cloudflare token rejected"):
                reset.run(self.args)
        self.assertFalse(any("--yes" in a for _, a in self.calls))
