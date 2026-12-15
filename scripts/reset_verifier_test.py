"""Offline reset tests. No command can reach AWS, GitHub or Pulumi."""
from contextlib import redirect_stdout
from io import StringIO
import json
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
        self.calls = []
        self.stacks = {"test-dev": True, "shared": True}
        self.versions = []
        self.pending = False
        self.fail = False
        for mock in (patch.object(reset, "ROOT", self.root), patch.object(reset, "HOME", self.home),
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
            if op == "list-object-versions":
                return {"Versions": self.versions}
            if op == "delete-objects":
                self.assertEqual(json.loads((cwd / "delete.json").read_text())["Objects"], self.versions)
                self.versions = []
            elif op not in ("head-bucket", "get-bucket-tagging", "list-objects-v2", "delete-bucket"):
                raise AssertionError(args)
            return {}
        self.assertEqual(args[0], "pulumi")
        self.assertIn("--non-interactive", args)
        if args[1:3] == ["stack", "ls"]:
            return [{"name": stack}] if stack in self.stacks else []
        self.assertEqual(args[args.index("--stack") + 1] if "--stack" in args else args[3], stack)
        if args[1:3] == ["stack", "export"]:
            project = reset.INDEX if stack.startswith("shared") else reset.HOST
            urn = f"urn:pulumi:{stack}::{project}::aws:test:Item::demo"
            rows = [{"urn": urn, "type": "aws:test:Item", "protect": True}] if self.stacks[stack] else []
            return {"deployment": {"resources": rows, "pending_operations": [1] if self.pending else []}}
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
