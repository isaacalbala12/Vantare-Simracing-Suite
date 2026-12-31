"""The committed esm.sh pins must be exactly what deno.lock expects (#3049)."""
from pathlib import Path
import hashlib
import json
import tempfile
import unittest

from seed_deno_cache import LOCK, MODULES, PINS, seed


class SeedDenoCache(unittest.TestCase):
    def test_every_pin_matches_the_lock_and_lands_in_the_cache(self):
        self.assertEqual(sorted(path.name for path in PINS.iterdir()), sorted(MODULES))
        expected = json.loads(LOCK.read_text(encoding="utf-8"))["remote"]
        with tempfile.TemporaryDirectory() as tmp:
            seed(tmp)
            cached = list((Path(tmp) / "remote/https/esm.sh").iterdir())
            digests = {hashlib.sha256(path.read_bytes().split(b"\n// denoCacheMetadata=")[0]).hexdigest() for path in cached}
        self.assertEqual(digests, {expected[url] for url in MODULES.values()})

    def test_every_workflow_that_loads_the_modules_seeds_them_after_setting_up_deno(self):
        workflows = Path(__file__).resolve().parents[1] / "workflows"
        for name in ("branch-channel-gates.yml", "supabase-commercial-gates.yml", "polar-webhook-signatures.yml"):
            blocks = (workflows / name).read_text(encoding="utf-8").split("uses: denoland/setup-deno@")[1:]
            self.assertTrue(blocks, name)
            for block in blocks:
                first_run = block.split("run:", 1)[1].strip()
                self.assertTrue(first_run.startswith("python3 .github/scripts/seed_deno_cache.py"), name)


if __name__ == "__main__":
    unittest.main()
