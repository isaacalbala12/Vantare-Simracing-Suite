"""Put the esm.sh modules that differ between servers into the Deno cache (#3049).

esm.sh serves more than one build of these files under the same URL, so a fresh
download can fail the lock check depending on which server answers. The bytes the
lock expects are committed in ``.github/deno-pins``. Deno still hashes them
against ``deno.lock`` when it loads them, so nothing is trusted on faith.
Their licences are in ``.github/deno-pins-LICENSES.md``.
"""
from pathlib import Path
import hashlib
import json
import os
import subprocess
import sys
from urllib.parse import urlsplit

ROOT = Path(__file__).resolve().parents[2]
PINS = ROOT / ".github/deno-pins"
LOCK = ROOT / "supabase/functions/deno.lock"
# The cache layout is internal to Deno: with another version the seed could be
# ignored without any error, so it is only allowed on the one it was checked with.
TESTED_DENO = "2.7.13"
MODULES = {
    "bufferutil-4.1.0.mjs": "https://esm.sh/bufferutil@4.1.0/denonext/bufferutil.mjs",
    "utf-8-validate-6.0.6.mjs": "https://esm.sh/utf-8-validate@6.0.6/denonext/utf-8-validate.mjs",
    "webidl-conversions-3.0.1.mjs": "https://esm.sh/webidl-conversions@3.0.1/denonext/webidl-conversions.mjs",
}


def check_version(output):
    found = output.split()[1] if output.startswith("deno ") else output.strip()
    if found != TESTED_DENO:
        raise SystemExit(
            f"Deno {found} is not the tested {TESTED_DENO}: check that a seeded module is still "
            "read from the cache (not downloaded again) and update TESTED_DENO"
        )


def seed(deno_dir):
    expected = json.loads(LOCK.read_text(encoding="utf-8"))["remote"]
    for name, url in MODULES.items():
        source = (PINS / name).read_bytes()
        if hashlib.sha256(source).hexdigest() != expected.get(url):
            raise SystemExit(f"{name} no longer matches deno.lock for {url}: update or remove the pin")
        parts = urlsplit(url)
        # Deno's cache layout: sha256 of the path as file name, then a metadata line.
        target = Path(deno_dir) / "remote" / parts.scheme / parts.netloc / hashlib.sha256(parts.path.encode()).hexdigest()
        metadata = {"headers": {"content-type": "application/javascript; charset=utf-8"}, "url": url, "time": 0}
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_bytes(source + b"\n// denoCacheMetadata=" + json.dumps(metadata, separators=(",", ":")).encode())
        print(f"Seeded {url}")


if __name__ == "__main__":
    deno = os.environ.get("DENO_BIN", "deno")
    check_version(subprocess.run([deno, "--version"], check=True, capture_output=True, text=True).stdout)
    info = subprocess.run([deno, "info", "--json"], check=True, capture_output=True, text=True)
    seed(json.loads(info.stdout)["denoDir"])
