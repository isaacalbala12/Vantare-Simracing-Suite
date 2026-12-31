"""The committed esm.sh pins must be exactly what deno.lock expects (#3049)."""
from pathlib import Path
import hashlib
import json
import tempfile
import unittest

from seed_deno_cache import LOCK, MODULES, PINS, TESTED_DENO, check_version, seed

GITHUB = Path(__file__).resolve().parents[1]
# Set up Deno but load nothing from esm.sh, so they need no seed.
WITHOUT_LOCK_MODULES = {"testing-center-agent-fix.yml", "testing-center-agent-triage.yml"}


class SeedDenoCache(unittest.TestCase):
    def test_every_pin_matches_the_lock_and_lands_in_the_cache(self):
        self.assertEqual(sorted(path.name for path in PINS.iterdir()), sorted(MODULES))
        expected = json.loads(LOCK.read_text(encoding="utf-8"))["remote"]
        with tempfile.TemporaryDirectory() as tmp:
            seed(tmp)
            cached = list((Path(tmp) / "remote/https/esm.sh").iterdir())
            digests = {hashlib.sha256(path.read_bytes().split(b"\n// denoCacheMetadata=")[0]).hexdigest() for path in cached}
        self.assertEqual(digests, {expected[url] for url in MODULES.values()})

    def test_every_pin_has_its_licence(self):
        licences = (GITHUB / "deno-pins-LICENSES.md").read_text(encoding="utf-8")
        for name in MODULES:
            package, version = name.removesuffix(".mjs").rsplit("-", 1)
            self.assertIn(f"## {package} {version} (", licences)

    def test_another_deno_version_stops_instead_of_seeding_blindly(self):
        check_version(f"deno {TESTED_DENO} (stable, release, x86_64-unknown-linux-gnu)\nv8 1.0\n")
        with self.assertRaisesRegex(SystemExit, "is not the tested"):
            check_version("deno 9.0.0 (stable)\n")

    def test_every_workflow_that_sets_up_deno_seeds_first(self):
        seeding = set()
        for path in sorted((GITHUB / "workflows").glob("*.y*ml")):
            text = path.read_text(encoding="utf-8")
            blocks = text.split("uses: denoland/setup-deno@")[1:]
            if path.name in WITHOUT_LOCK_MODULES:
                for reference in ("esm.sh", "deno.lock", "supabase/functions/deno.json"):
                    self.assertNotIn(reference, text, path.name)
                continue
            for block in blocks:
                first_run = block.split("run:", 1)[1].strip()
                self.assertTrue(
                    first_run.startswith("python3 .github/scripts/seed_deno_cache.py"),
                    f"{path.name}: seed right after setup-deno, or list it in WITHOUT_LOCK_MODULES",
                )
                self.assertIn(f"deno-version: {TESTED_DENO}", block.split("run:", 1)[0], path.name)
                seeding.add(path.name)
        self.assertIn("branch-channel-gates.yml", seeding)


if __name__ == "__main__":
    unittest.main()
