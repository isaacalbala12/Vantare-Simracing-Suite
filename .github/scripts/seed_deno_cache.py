"""Put the esm.sh modules that differ between servers into the Deno cache (#3049).

esm.sh serves more than one build of these files under the same URL, so a fresh
download can fail the lock check depending on which server answers. The bytes the
lock expects are committed in ``.github/deno-pins``. Deno still hashes them
against ``deno.lock`` when it loads them, so nothing is trusted on faith.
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
MODULES = {
    "bufferutil-4.1.0.mjs": "https://esm.sh/bufferutil@4.1.0/denonext/bufferutil.mjs",
    "utf-8-validate-6.0.6.mjs": "https://esm.sh/utf-8-validate@6.0.6/denonext/utf-8-validate.mjs",
}


def seed(deno_dir):
    expected = json.loads(LOCK.read_text(encoding="utf-8"))["remote"]
    for name, url in MODULES.items():
        source = (PINS / name).read_bytes()
        if hashlib.sha256(source).hexdigest() != expected.get(url):
            raise SystemExit(f"{name} no longer matches deno.lock for {url}: update or remove the pin")
        parts = urlsplit(url)
        # Deno's cache layout (checked with 2.7.13): sha256 of the path, then a metadata line.
        target = Path(deno_dir) / "remote" / parts.scheme / parts.netloc / hashlib.sha256(parts.path.encode()).hexdigest()
        metadata = {"headers": {"content-type": "application/javascript; charset=utf-8"}, "url": url, "time": 0}
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_bytes(source + b"\n// denoCacheMetadata=" + json.dumps(metadata, separators=(",", ":")).encode())
        print(f"Seeded {url}")


if __name__ == "__main__":
    info = subprocess.run([os.environ.get("DENO_BIN", "deno"), "info", "--json"], check=True, capture_output=True, text=True)
    seed(json.loads(info.stdout)["denoDir"])
