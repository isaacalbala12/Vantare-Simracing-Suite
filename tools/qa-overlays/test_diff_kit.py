"""Regresión de la tanda del 29-nov: diff.py no puede caerse al serializar numpy."""
import importlib.util
import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

try:
    import numpy as np
    from PIL import Image
except ImportError:  # El kit exige ambos; sin ellos no hay nada que comparar.
    np = None

REPO = Path(__file__).resolve().parents[2]
# El kit copia el primero; el segundo es la copia idéntica de widget-reference.
SOURCES = [REPO / "vantare-v2/native/ui/diff.py", REPO / "vantare-v2/tools/widget-reference/diff.py"]


def load(path):
    spec = importlib.util.spec_from_file_location(f"diff_{path.parent.name}", path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


@unittest.skipIf(np is None, "requiere numpy y Pillow, como la tanda")
class DiffJsonTests(unittest.TestCase):
    def test_numpy_scalars_serialize_as_native_json(self):
        for path in SOURCES:
            with self.subTest(path=path.name, parent=path.parent.name):
                diff = load(path)
                value = {"x": np.int64(3), "p": np.float32(0.5), "ok": np.bool_(True), "list": [np.uint8(7)]}
                self.assertEqual(json.loads(json.dumps(value, default=diff.json_default)),
                                 {"x": 3, "p": 0.5, "ok": True, "list": [7]})
                with self.assertRaises(TypeError):
                    json.dumps({"other": object()}, default=diff.json_default)

    def test_boxes_with_differences_print_json_and_keep_the_exit_contract(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            reference = np.zeros((12, 16, 4), dtype=np.uint8)
            reference[..., 3] = 255
            candidate = reference.copy()
            candidate[2:5, 3:9, :3] = 200
            Image.fromarray(reference, "RGBA").save(root / "ref.png")
            Image.fromarray(candidate, "RGBA").save(root / "cand.png")
            for path in SOURCES:
                with self.subTest(path=path.parent.name):
                    run = subprocess.run([sys.executable, str(path), str(root / "cand.png"), str(root / "ref.png"),
                                          "--threshold", "8", "--merge", "0", "--max-percent", "4.9999", "--json", "--out", str(root / "d.png")],
                                         capture_output=True, text=True, check=False)
                    self.assertEqual(run.stderr, "")
                    report = json.loads(run.stdout)
                    self.assertEqual(report["boxes"], [{"x": 3, "y": 2, "w": 6, "h": 3, "pixels": 18}])
                    self.assertEqual(run.returncode, 1)  # 18/192 px supera el 4.9999 %.
                    same = subprocess.run([sys.executable, str(path), str(root / "ref.png"), str(root / "ref.png"), "--json"],
                                          capture_output=True, text=True, check=False)
                    self.assertEqual((same.returncode, json.loads(same.stdout)["boxes"]), (0, []))


if __name__ == "__main__":
    unittest.main()
