#!/usr/bin/env python3
"""Behavioral tests for the routing-data GitHub Release publisher."""

import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

REPO_ROOT = Path(__file__).resolve().parents[1]
PUBLISHER = REPO_ROOT / "scripts" / "publish_routing_data_release.sh"
REQUIRED = (
    "aggregation.json",
    "conflicts.json",
    "xray-routing.json",
    "manifest.json",
    "SHA256SUMS",
)
FAKE_GH = r'''#!/usr/bin/env python3
import json
import os
import sys

args = sys.argv[1:]
with open(os.environ["GH_CALL_LOG"], "a", encoding="utf-8") as log:
    log.write(json.dumps(args) + "\n")

if args[:2] == ["release", "create"]:
    sys.exit(0)
if args and args[0] == "api":
    if "--method" in args and "PATCH" in args:
        if os.environ.get("GH_PATCH_FAIL") == "1":
            print("simulated PATCH failure", file=sys.stderr)
            sys.exit(1)
        sys.exit(0)
    if "--jq" in args:
        expression = args[args.index("--jq") + 1]
        if expression == ".id":
            print("42")
            sys.exit(0)
        if expression == ".draft == false and .make_latest == false":
            print(os.environ.get("GH_VERIFY_RESULT", "true"))
            sys.exit(0)
sys.exit(2)
'''

class RoutingDataReleasePublisherTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.root = Path(self.temp.name)
        self.release_dir = self.root / "build" / "releases" / ("a" * 64)
        self.release_dir.mkdir(parents=True)
        for name in REQUIRED:
            (self.release_dir / name).write_text("fixture\\n", encoding="utf-8")
        (self.release_dir / "manifest.json").write_text(
            json.dumps({"can_redistribute": True}), encoding="utf-8"
        )
        (self.release_dir / "geosite.dat").write_bytes(b"geo")
        self.bin = self.root / "bin"
        self.bin.mkdir()
        fake = self.bin / "gh"
        fake.write_text(FAKE_GH, encoding="utf-8")
        fake.chmod(0o755)
        self.log = self.root / "gh-calls.jsonl"
        self.env = os.environ.copy()
        self.env.update({
            "PATH": str(self.bin) + os.pathsep + os.environ.get("PATH", ""),
            "GH_CALL_LOG": str(self.log),
            "GITHUB_REPOSITORY": "ZelleoO/RouteWeaver",
            "GITHUB_RUN_ID": "123456",
            "GITHUB_RUN_ATTEMPT": "2",
            "GH_VERIFY_RESULT": "true",
        })

    def tearDown(self):
        self.temp.cleanup()

    def calls(self):
        if not self.log.exists():
            return []
        return [json.loads(line) for line in self.log.read_text(encoding="utf-8").splitlines()]

    def run_publisher(self, *args):
        return subprocess.run(
            ["bash", str(PUBLISHER), *args],
            cwd=self.root,
            env=self.env,
            text=True,
            capture_output=True,
            check=False,
        )

    def test_publishes_only_after_uploading_all_assets_and_verifies_not_latest(self):
        result = self.run_publisher(str(self.release_dir.relative_to(self.root)))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(result.stdout.endswith("\n"), result.stdout)
        self.assertNotIn("\\n", result.stdout)
        calls = self.calls()
        self.assertEqual(len(calls), 4, calls)
        create = calls[0]
        self.assertEqual(create[:2], ["release", "create"])
        self.assertIn("routing-data-123456-2", create)
        self.assertIn("--draft", create)
        self.assertIn("--latest=false", create)
        self.assertTrue(any("geosite.dat" in item for item in create))
        patch = calls[2]
        self.assertIn("PATCH", patch)
        self.assertIn("-F", patch)
        self.assertIn("draft=false", patch)
        self.assertIn("make_latest=false", patch)
        self.assertIn(".draft == false and .make_latest == false", calls[3])

    def test_rejects_local_only_manifest_before_creating_release(self):
        manifest = self.release_dir / "manifest.json"
        manifest.write_text(json.dumps({"can_redistribute": False}), encoding="utf-8")
        result = self.run_publisher(str(self.release_dir.relative_to(self.root)))
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.calls(), [])

    def test_missing_required_asset_fails_before_creating_release(self):
        (self.release_dir / "xray-routing.json").unlink()
        result = self.run_publisher(str(self.release_dir.relative_to(self.root)))
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.calls(), [])

    def test_rejects_release_if_api_reports_it_as_latest_or_still_draft(self):
        self.env["GH_VERIFY_RESULT"] = "false"
        result = self.run_publisher(str(self.release_dir.relative_to(self.root)))
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(len(self.calls()), 4)

    def test_stops_if_publish_patch_fails(self):
        self.env["GH_PATCH_FAIL"] = "1"
        result = self.run_publisher(str(self.release_dir.relative_to(self.root)))
        self.assertNotEqual(result.returncode, 0)
        calls = self.calls()
        self.assertEqual(len(calls), 3)
        self.assertIn("PATCH", calls[2])

    def test_rejects_path_outside_build_releases(self):
        result = self.run_publisher("../snapshots/raw")
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.calls(), [])

if __name__ == "__main__":
    unittest.main(verbosity=2)
