"""Valida selección y orden de fixtures existentes, sin ejecutables ni GPU."""
import json
import re
import shutil
import unittest
import tempfile
import zipfile
import subprocess
from pathlib import Path
from unittest.mock import patch
import preparar_tanda as packaging
from preparar_tanda import SCENES, photos, prefixes, looks, specifications


def commit_all(root):
    subprocess.run(["git", "-C", str(root), "add", "-A"], check=True)
    subprocess.run(["git", "-C", str(root), "-c", "user.name=prueba", "-c", "user.email=prueba@example.invalid",
                    "commit", "-q", "-m", "fixture"], check=True)


class InputsTests(unittest.TestCase):
    def test_measurement_preset_contains_exactly_the_48_authorised_rounds(self):
        configurations = {
            *[(kind, look) for kind in ("standings", "relative", "delta", "fuel-strategy", "pedals")
              for look in ("vantare", "eficiencia")],
            ("radar", "funcional"), ("track-map", "funcional"),
        }
        all_configurations = configurations | {("racing-flags", "funcional")}
        rounds = [
            {"kind": kind, "look": look, "state": state, "motor": motor,
             "id": f"{kind}-{look}-{state}-{motor}"}
            for kind, look in sorted(all_configurations)
            for state in ("replay", "waiting")
            for motor in ("gpui", "rune")
        ]
        selected = packaging.select_measurement_preset(rounds)
        self.assertEqual(len(selected), 48)
        self.assertEqual({(row["kind"], row["look"]) for row in selected}, configurations)
        for index in range(0, len(selected), 2):
            first, second = selected[index:index + 2]
            self.assertEqual((first["kind"], first["look"], first["state"]),
                             (second["kind"], second["look"], second["state"]))
            self.assertEqual((first["motor"], second["motor"]),
                             ("gpui", "rune") if index % 4 == 0 else ("rune", "gpui"))
        with self.assertRaises(ValueError):
            packaging.select_measurement_preset(rounds[:-1])

    def test_measurement_kit_and_external_receipt_bind_the_ci_binaries_and_corpus(self):
        repo = Path(__file__).resolve().parents[2]
        sha = "a" * 40
        key_id = "qa-01234567"
        registry_hash = "b" * 64
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            binaries = root / "bin"
            binaries.mkdir()
            names = ("vantare-overlays-rune", "vantare-overlays", "vantare-core", "vantare-services",
                     "vantare", "lifecycle", "vantare-qa-license")
            rows = []
            for name in names:
                path = binaries / (name + ".exe")
                path.write_bytes(name.encode())
                rows.append({"name": name, "file": path.name, "source_sha": sha, "run_id": 123,
                             "size": path.stat().st_size, "sha256": packaging.digest(path), "features": ""})
            core, cli = rows[2], rows[-1]
            core.update(features="paint-stats,qa-license", license_public_keys_configured=True,
                        license_key_id=key_id, license_registry_sha256=registry_hash)
            cli["features"] = "qa-license"
            ci = {"source_sha": sha, "run_id": "123", "license_public_keys_configured": True,
                  "core_features": ["paint-stats", "qa-license"], "license_key_id": key_id,
                  "license_registry_sha256": registry_hash, "qa_license_cli_sha256": cli["sha256"],
                  "files": [{k: row[k] for k in ("file", "sha256", "size")} for row in rows]}
            packaging.write_json(root / "binarios.json", rows)
            packaging.write_json(root / "ci-binarios.json", ci)
            pm, corpus, inventory = (root / name for name in ("pm.exe", "corpus.tar.gz", "inventory.md"))
            for path in (pm, corpus, inventory):
                path.write_bytes(path.name.encode())
            output, archive = root / "output", root / "kit.zip"
            fixture = next(packaging.specifications(repo))
            with patch.object(packaging.subprocess, "check_output", return_value=sha + "\n"), \
                 patch.object(packaging, "copy_tracked_tree", side_effect=shutil.copytree), \
                 patch.object(packaging, "assert_clean_checkout"), \
                 patch.object(packaging, "assert_sampler_has_isolation_fixes"), \
                 patch.object(packaging, "specifications", return_value=[fixture]), \
                 patch.object(packaging, "PRESENTMON_SHA", packaging.digest(pm)), \
                 patch.object(packaging, "CORPUS_SHA", packaging.digest(corpus)):
                manifest = packaging.prepare(repo, output, binaries, pm, corpus, inventory, measurement_sha=sha)
                with patch.object(packaging.json, "dump", side_effect=OSError("fallo de escritura")):
                    with self.assertRaises(OSError):
                        packaging.seal_measurement(output, archive)
                self.assertFalse(archive.exists())
                self.assertFalse(archive.with_suffix(".receipt.json").exists())
                receipt_path = packaging.seal_measurement(output, archive)
                ci["license_key_id"] = "qa-00000000"
                packaging.write_json(root / "ci-binarios.json", ci)
                with self.assertRaisesRegex(ValueError, "Licencia QA"):
                    packaging.prepare(repo, root / "rejected", binaries, pm, corpus, inventory, measurement_sha=sha)
            self.assertEqual(manifest["scope"], "measurement-qa")
            self.assertEqual(manifest["gpui_probe"],
                             {field: manifest["captures"][0][field] for field in ("kind", "scene", "settings")})
            self.assertEqual(manifest["ci_artifact"]["receipt_sha256"], packaging.digest(output / "ci-binarios.json"))
            self.assertEqual(manifest["qa_license"]["key_id"], key_id)
            self.assertEqual(manifest["external_corpus"]["sha256"], packaging.digest(corpus))
            with zipfile.ZipFile(archive) as bundle:
                self.assertIn("bin/vantare-qa-license.exe", bundle.namelist())
                self.assertFalse(any(name.endswith((".tar.gz", ".receipt.json")) for name in bundle.namelist()))
            receipt = json.loads(receipt_path.read_text(encoding="utf-8"))
            self.assertEqual(receipt["zip_sha256"], packaging.digest(archive))
            self.assertEqual(receipt["manifest_sha256"], packaging.digest(output / "manifiesto.json"))
            self.assertEqual(receipt["ci_receipt_sha256"], manifest["ci_artifact"]["receipt_sha256"])
            with self.assertRaises(FileExistsError):
                packaging.seal_measurement(output, archive)

    def test_root_scripts_cover_every_script_tanda_loads_from_its_own_folder(self):
        scripts = Path(packaging.__file__).resolve().parent
        reachable, pending = set(), ["TANDA.ps1"]
        while pending:
            name = pending.pop()
            if name in reachable:
                continue
            reachable.add(name)
            text = (scripts / name).read_text(encoding="utf-8-sig")
            pending += re.findall(r"\$PSScriptRoot\s+'([A-Za-z_]+\.ps1)'", text)
        self.assertGreater(len(reachable), 1)
        self.assertEqual(sorted(reachable - set(packaging.ROOT_SCRIPTS)), [], "el kit no copia a su raíz un script que TANDA.ps1 carga")
        for name in packaging.ROOT_SCRIPTS:
            self.assertTrue((scripts / name).is_file(), name)

    def test_sampler_comes_from_the_tools_commit_not_from_the_source_repo(self):
        source = Path(packaging.prepare.__code__.co_filename).read_text(encoding="utf-8")
        self.assertIn('copy_tracked_tree(scripts.parents[1] / sampler, output / sampler)', source)
        self.assertNotIn('copy_tracked_tree(repo / sampler, output / sampler)', source)
        # La disposición supuesta existe: tools/qa-overlays está dos niveles bajo la raíz que contiene el muestreador.
        scripts = Path(packaging.__file__).resolve().parent
        self.assertTrue((scripts.parents[1] / "vantare-v2/native/pruebas-rune/muestreador/MUESTREAR.ps1").is_file())

    def test_copy_tools_excludes_untracked_files(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            source, target = root / "tools", root / "target"
            source.mkdir()
            subprocess.run(["git", "init", "-q", str(root)], check=True)
            (source / "published.py").write_text("fixture", encoding="utf-8")
            commit_all(root)
            (source / "qa-license.key").write_text("FAKE UNTRACKED PRIVATE MATERIAL", encoding="utf-8")
            packaging.copy_tracked_tree(source, target)
            self.assertEqual(sorted(path.name for path in target.iterdir()), ["published.py"])

    def test_a_modified_or_deleted_tracked_tool_aborts_the_kit_instead_of_copying_other_content(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            source = root / "tools"
            source.mkdir()
            subprocess.run(["git", "init", "-q", str(root)], check=True)
            (source / "published.py").write_text("committed", encoding="utf-8")
            (source / "other.py").write_text("committed", encoding="utf-8")
            commit_all(root)
            packaging.copy_tracked_tree(source, root / "clean")
            (source / "published.py").write_text("edited after the commit", encoding="utf-8")
            with self.assertRaisesRegex(ValueError, "cambios sin confirmar.*published.py"):
                packaging.copy_tracked_tree(source, root / "dirty")
            self.assertFalse((root / "dirty").exists())
            subprocess.run(["git", "-C", str(root), "checkout", "-q", "--", "."], check=True)
            (source / "other.py").unlink()
            with self.assertRaisesRegex(ValueError, "cambios sin confirmar.*other.py"):
                packaging.copy_tracked_tree(source, root / "deleted")
            subprocess.run(["git", "-C", str(root), "checkout", "-q", "--", "."], check=True)
            (source / "published.py").write_text("staged only", encoding="utf-8")
            subprocess.run(["git", "-C", str(root), "add", "tools/published.py"], check=True)
            with self.assertRaisesRegex(ValueError, "cambios sin confirmar.*published.py"):
                packaging.assert_clean_checkout(source, "published.py")
            packaging.assert_clean_checkout(source, "other.py")

    def test_the_kit_requires_the_sampler_with_the_5_1_isolation_fixes(self):
        marker = "function Import-Vantare141Source {}\nImport-Vantare141Source 'Captura.cs' 'Captura'\n"
        system = "$scheme=(& (Join-Path ([Environment]::SystemDirectory) 'powercfg.exe') /getactivescheme | Out-String)\n"
        with tempfile.TemporaryDirectory() as temporary:
            sampler = Path(temporary)

            def write(text):
                (sampler / "MUESTREAR.ps1").write_text(text, encoding="utf-8")

            write(marker + system)
            packaging.assert_sampler_has_isolation_fixes(sampler)
            write(marker + system + "# antes: & powercfg /getactivescheme\n<# & powercfg\n#>\n")
            packaging.assert_sampler_has_isolation_fixes(sampler)
            rejected = {
                "powercfg por PATH": marker + "$scheme=(& powercfg /getactivescheme | Out-String)\n",
                "powercfg entre comillas simples": marker + "$scheme=(& 'powercfg' /getactivescheme)\n",
                "powercfg entre comillas dobles": marker + '$scheme=(& "powercfg" /getactivescheme)\n',
                "powercfg.exe sin ruta": marker + "$scheme=(& powercfg.exe /getactivescheme)\n",
                "Start-Process": marker + "Start-Process powercfg -ArgumentList '/getactivescheme'\n",
                "cmd /c": marker + "cmd /c powercfg /getactivescheme\n",
                "la ruta del sistema y ademas otra por PATH": marker + system + "& powercfg /list\n",
                "ruta del sistema con variable de entorno": marker + "$scheme=(& (Join-Path $env:SystemRoot 'powercfg.exe') /x)\n",
                "sin el marcador de #2976": system,
                "marcador solo definido, nunca usado": "function Import-Vantare141Source {}\n" + system,
                "marcador solo en un comentario": "# Import-Vantare141Source\n" + system,
                "sin powercfg por la carpeta del sistema": marker,
            }
            for name, text in rejected.items():
                write(text)
                with self.subTest(name), self.assertRaisesRegex(ValueError, "#2976"):
                    packaging.assert_sampler_has_isolation_fixes(sampler)

    def test_tandafs_source_is_tracked_ascii_and_safe_to_embed(self):
        source = Path(packaging.__file__).resolve().parent / "TandaFs.cs"
        raw = source.read_bytes()
        # Se incrusta en código remoto (ASCII, here-string) y en SAMPLER_CONTROL.ps1: sin no-ASCII y sin línea «'@».
        self.assertTrue(all(byte < 128 for byte in raw))
        self.assertFalse(re.search(rb"(?m)^'@", raw))
        # Versionado: solo se puede comprobar dentro de un checkout. El ensayo del kit ejecuta estas pruebas sobre la copia del kit (sin .git),
        # donde el fichero ya esta por haber llegado al kit; ahi no hay nada que comprobar y no es un fallo.
        inside = subprocess.run(["git", "-C", str(source.parent), "rev-parse", "--is-inside-work-tree"],
                                stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
        if inside.returncode == 0:
            tracked = subprocess.run(["git", "-C", str(source.parent), "ls-files", "--", "TandaFs.cs"], check=True, stdout=subprocess.PIPE).stdout
            self.assertEqual(tracked.strip(), b"TandaFs.cs", "TandaFs.cs debe estar versionado para llegar al kit")

    def test_visual_package_only_needs_binaries_from_the_frozen_source(self):
        repo = Path(__file__).resolve().parents[2]
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            binaries = root / "bin"
            binaries.mkdir()
            sha = "a" * 40
            def record(name, image):
                image.write_bytes(name.encode())
                return {"name": name, "source_sha": sha, "run_id": 123, "sha256": packaging.digest(image)}

            builds = [record(name, binaries / (name + ".exe")) for name in
                      ("vantare-overlays-rune", "vantare-overlays", "vantare", "lifecycle")]
            packaging.write_json(root / "binarios.json", builds)
            packaging.write_json(root / "ci-binarios.json", {"source_sha": sha, "run_id": "123",
                                 "files": [{"file": row["name"] + ".exe", "sha256": row["sha256"]} for row in builds]})
            # One real fixture suffices to exercise the visual packaging branch.
            fixture = next(packaging.specifications(repo))
            with patch.object(packaging.subprocess, "check_output", return_value=sha + "\n"), \
                 patch.object(packaging, "copy_tracked_tree", side_effect=shutil.copytree), \
                 patch.object(packaging, "assert_clean_checkout"), \
                 patch.object(packaging, "assert_sampler_has_isolation_fixes"), \
                 patch.object(packaging, "specifications", return_value=[fixture]):
                manifest = packaging.prepare(repo, root / "output", binaries, visual_sha=sha)
            self.assertEqual(manifest["scope"], "visual-lifecycle")
            self.assertEqual(manifest["source_sha"], sha)
            self.assertTrue(manifest["captures"])
            self.assertEqual(manifest["gpui_probe"],
                             {field: manifest["captures"][0][field] for field in ("kind", "scene", "settings")})
            self.assertEqual(manifest["measurements"], [])
            self.assertFalse(manifest["production_rights_configured"])
            self.assertNotIn("presentmon", manifest)
            self.assertEqual(len(list((root / "output" / "bin").glob("*.exe"))), 4)
            self.assertEqual(manifest["ci_artifact"]["run_id"], "123")

    def test_all_nineteen_canonical_sources_exist_and_fit_cli_limits(self):
        fixtures = Path(__file__).resolve().parents[2] / "vantare-v2/native/ui/fixtures"
        self.assertEqual(len(SCENES), 19)
        for kind, (filename, _) in SCENES.items():
            with self.subTest(kind=kind):
                values = photos(json.loads((fixtures / filename).read_text(encoding="utf-8")))
                self.assertLessEqual(len(values), 256)
                sizes = [len(json.dumps(value).encode("utf-8")) for value in values]
                self.assertLessEqual(max(sizes), 8 * 1024**2)
                self.assertLessEqual(sum(sizes), 64 * 1024**2)
                self.assertEqual(prefixes(len(values))[-1], len(values))

    def test_scene_extraction_preserves_sequence_epoch_and_order(self):
        values = [{"version": 11, "state": {}, "epoch": 9, "sequence": i} for i in (4, 4, 2)]
        wrapped = {"frameMs": 1500, "frames": [{"snapshot": value} for value in values]}
        self.assertEqual(photos(wrapped), values)
        self.assertEqual(photos(values), values)
        self.assertEqual(photos(values[0]), [values[0]])

    def test_empty_or_non_photo_sources_fail_instead_of_demo_fallback(self):
        for value in ([], {"frames": []}, {"demo": "relative"}, [None]):
            with self.assertRaises((ValueError, TypeError)):
                photos(value)

    def test_history_keeps_required_prefixes_and_full_history(self):
        self.assertEqual(prefixes(197), [1, 3, 10, 121, 197])
        self.assertEqual(prefixes(8), list(range(1, 9)))

    def test_capture_layout_names_an_instance_that_survives_companion_normalization(self):
        # Lector Rust (ipc::layout::normalize_companions): a cada Session Alerts
        # principal le añade «<id>-mini» y descarta la mini sin principal. Sin
        # --instance, la tanda del 29-nov abortó con «elige una instancia».
        plain = packaging.capture_layout({"kind": "relative"})
        self.assertEqual([i["id"] for i in plain["instances"]], [packaging.CAPTURE_INSTANCE])
        self.assertEqual(plain["performance"]["widgets"], {packaging.CAPTURE_INSTANCE: 15})
        mini = {"kind": "session-alerts", "companionFor": "session-alerts-r4", "miniSize": "m", "miniLimit": 3}
        layout = packaging.capture_layout(mini)
        self.assertEqual([i["id"] for i in layout["instances"]], [packaging.CAPTURE_INSTANCE, "session-alerts-r4"])
        self.assertEqual(layout["instances"][0]["settings"], mini)
        # La mini hereda los ajustes del principal: deben ser los mismos salvo companionFor.
        self.assertEqual(layout["instances"][1]["settings"], {"kind": "session-alerts", "miniSize": "m", "miniLimit": 3})
        self.assertEqual(len(packaging.capture_layout({"kind": "session-alerts"})["instances"]), 1)

    def test_only_supported_looks_are_claimed(self):
        self.assertEqual(looks("radar"), ("funcional",))
        self.assertEqual(looks("session-alerts"), ("funcional",))
        self.assertEqual(looks("relative"), ("vantare", "eficiencia"))
        self.assertEqual(sum(len(looks(kind)) for kind in SCENES), 24)

    def test_named_catalog_entries_retain_their_real_settings(self):
        repo = Path(__file__).resolve().parents[2]
        entries = [spec for spec in specifications(repo) if "catalog" in spec]
        self.assertEqual(len(entries), 13)
        asymmetric = next(spec for spec in entries if spec["catalog_entry"] == "asymmetric")
        self.assertEqual(asymmetric["settings"]["rangeAhead"], 1)
        self.assertEqual(asymmetric["settings"]["rangeBehind"], 2)
        for spec in entries:
            catalog = json.loads(spec["catalog"].read_text(encoding="utf-8"))
            source = next(entry for entry in catalog if entry["name"] == spec["catalog_entry"])
            self.assertEqual(spec["settings"], source["layout"]["instances"][0]["settings"])

    def test_full_package_with_fake_executables_preserves_plan_and_paused_variant(self):
        repo = Path(__file__).resolve().parents[2]
        actual_digest = packaging.digest
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            binaries = root / "bin"
            binaries.mkdir()
            rows = []
            for name in ("vantare-overlays-rune", "vantare-overlays", "vantare-core", "vantare-services", "vantare"):
                image = binaries / (name + ".exe")
                image.write_bytes(b"FAKE NEVER EXECUTE")
                rows.append({"name": name, "source_sha": packaging.SOURCE_SHA, "sha256": actual_digest(image),
                             "features": "paint-stats" if name == "vantare-core" else "", "license_public_keys_configured": False})
            packaging.write_json(root / "binarios.json", rows)
            lifecycle = []
            for name in ("lifecycle-harness.exe", "lifecycle-rune-tests.exe"):
                image = binaries / name
                image.write_bytes(b"FAKE NEVER EXECUTE")
                lifecycle.append({"name": name, "sha256": actual_digest(image)})
            packaging.write_json(root / "lifecycle-binarios.json", {"binaries": lifecycle})
            pm, corpus, inventory = (root / name for name in ("pm.exe", "corpus.tar.gz", "inventory.md"))
            pm.write_bytes(b"FAKE PM");corpus.write_bytes(b"FAKE CORPUS");inventory.write_text("Historical coverage", encoding="utf-8")
            def fake_corpus_digest(path):
                return "c5b827ce1cfa558e732da934f11eb0f83f5dfb9e8a3c793f4d3f65ef8ca2a01c" if Path(path) == corpus else actual_digest(path)
            with patch.object(packaging.subprocess, "check_output", return_value=packaging.SOURCE_SHA + "\n"), \
                 patch.object(packaging, "copy_tracked_tree", side_effect=shutil.copytree), \
                 patch.object(packaging, "assert_clean_checkout"), \
                 patch.object(packaging, "assert_sampler_has_isolation_fixes"), \
                 patch.object(packaging, "PRESENTMON_SHA", actual_digest(pm)), \
                 patch.object(packaging, "digest", side_effect=fake_corpus_digest):
                manifest = packaging.prepare(repo, root / "output", binaries, pm, corpus, inventory)
            self.assertEqual(len(manifest["measurements"]), 96)
            for case in manifest["measurements"]:
                layout = json.loads((root / "output" / case["layout"]).read_text(encoding="utf-8"))
                self.assertEqual(layout["performance"]["widgets"]["qa"], 15)
                if case["kind"] in {"relative", "standings", "fuel-strategy", "delta"}:
                    self.assertEqual(layout["instances"][0]["settings"]["contentVersion"], 1)
                self.assertEqual(case["effective_host_hz"], 0 if case["kind"] == "racing-flags" else 15)
            for case in manifest["captures"]:
                layout = json.loads((root / "output" / case["layout"]).read_text(encoding="utf-8"))
                ids = [instance["id"] for instance in layout["instances"]]
                self.assertEqual(case["instance"], "qa")
                self.assertEqual(ids[0], case["instance"])
                settings = layout["instances"][0]["settings"]
                self.assertEqual(ids[1:], [settings["companionFor"]] if "companionFor" in settings else [])
            self.assertFalse(manifest["production_rights_configured"])
            self.assertTrue(any(case["source_catalog_entry"] == "many-slots" for case in manifest["captures"]))
            self.assertFalse(any(case["kind"] == "radar" and case["look"] == "eficiencia" for case in manifest["captures"]))
            paused = next(case for case in manifest["captures"] if case["transform"])
            emitted = json.loads((root / "output" / paused["scene"]).read_text(encoding="utf-8"))[0]
            original = photos(json.loads((repo / paused["source_fixture"]).read_bytes()))[0]
            self.assertEqual(emitted["state"]["source_state"], "paused")
            emitted["state"]["source_state"] = original["state"]["source_state"]
            self.assertEqual(emitted, original)


if __name__ == "__main__":
    unittest.main()
