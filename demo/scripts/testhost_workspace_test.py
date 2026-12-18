"""Test deployment workspace setup in temporary directories.

Check the demo entry points, sender defaults and legacy manifest. Verify that
CI rejects mismatched deployment records before writing the workspace.
"""

import json
from pathlib import Path
import shutil
import tempfile
import unittest

from testhost_workspace import prepare_runner, select_legacy


class WorkspaceTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.home = self.root / "home"
        self.home.mkdir()
        (self.root / "demo/scripts").mkdir(parents=True)
        for path in ("deploy.json", "demo/scripts/legacy-testhost.json"):
            shutil.copy(Path(__file__).resolve().parents[2] / path, self.root / path)
        self.env = dict(PROJECT="demo-lion", BENCH_ACCOUNT="123456789012",
                        BENCH_DOMAIN_RECORD=json.dumps(dict(Version=1, Domain="example.test", Provider="route53")),
                        BENCH_INDEX_RECORD=json.dumps(dict(Deployment="demo-lion", Account="123456789012",
                                                           PulumiProject="email-verification-discovery",
                                                           URL="https://index.example.test", AppliedAt="2026-12-01T00:00:00Z")))

    def test_demo_entry_points(self):
        repo = Path(__file__).resolve().parents[2]
        spec = json.loads((self.root / "deploy.json").read_text())
        self.assertEqual(spec["BuildPackage"], "./demo/cmd/testhost")
        self.assertTrue((repo / spec["BuildPackage"] / "main.go").is_file())
        select_legacy(self.root)
        legacy = json.loads((self.root / "deploy.json").read_text())
        for project in (spec, legacy["DiscoveryStack"]):
            directory = repo / project["PulumiDir"]
            self.assertTrue(directory.resolve().is_relative_to(repo / "demo"))
            self.assertTrue((directory / "main.go").is_file())
            self.assertIn("name: " + project["PulumiProject"],
                          (directory / "Pulumi.yaml").read_text().splitlines())

    def test_named_sender_uses_shared_domain(self):
        spec = json.loads((self.root / "deploy.json").read_text())
        inputs = {field["Name"]: field for field in spec["Inputs"]}
        self.assertNotIn("Domain", inputs)
        self.assertNotIn("Recipient", inputs)
        sender = inputs["Sender"]["Compose"]
        self.assertEqual(sender["DefaultInput"], "verify")
        self.assertTrue(sender["UseLegacyValueAsInput"])
        self.assertEqual(sender["Parameters"]["Domain"], {"Source": "environmentDomain"})
        self.assertTrue(spec["EnvironmentHostnames"])
        self.assertNotIn("Environment", sender["Parameters"])
        self.assertEqual(sender["Parameters"]["Address"], {"Source": "userInput"})

    def test_named_runner(self):
        prepare_runner(self.root, self.home, self.env)
        base = self.home / ".infra-composer"
        record = json.loads((base / "_deployments/demo-lion.json").read_text())
        self.assertEqual(record["PulumiProject"], "email-verification-testhost")
        self.assertEqual(record["IndexProject"], "email-verification-discovery")
        for key, path in (("BENCH_INDEX_RECORD", "shared/index.json"), ("BENCH_DOMAIN_RECORD", "domain.json")):
            self.assertEqual(json.loads((base / "demo-lion" / path).read_text()), json.loads(self.env[key]))
        with self.assertRaises(FileExistsError):
            prepare_runner(self.root, self.home, self.env)

    def test_mismatched_scope(self):
        for key, value in [("PROJECT", "../other"), ("PROJECT", "demo-fox"), ("BENCH_ACCOUNT", "000000000000")]:
            with self.assertRaises(ValueError):
                prepare_runner(self.root, self.home, dict(self.env, **{key: value}))
        self.assertFalse((self.home / ".infra-composer").exists())

    def test_legacy(self):
        select_legacy(self.root)
        spec = json.loads((self.root / "deploy.json").read_text())
        self.assertNotIn("DeploymentRegistry", spec)
        self.assertNotIn("StandardIndex", spec)
        self.assertEqual(spec["DiscoveryStack"]["PulumiDir"], "demo/infrastructure/cmd/discovery")
        self.assertEqual([item["Name"] for item in spec["Inputs"]], ["Domain", "Sender", "DNSProvider"])
