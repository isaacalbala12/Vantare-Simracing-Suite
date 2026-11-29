"""Contrato de la cadena de licencia QA de la tanda contra el código Rust real.

Falla si el CLI, el núcleo o el almacén cambian el sitio donde vive
binding.dpapi, o si cambia el protocolo de Services que usa
Read-TandaPolicy, sin actualizar LICENCIA_TANDA.ps1/TANDA.ps1. Dentro del kit sellado
no hay fuentes Rust y se omite; en el repositorio siempre se ejecuta.
"""
import hashlib
import re
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
REPO = HERE.parents[1]
NATIVE = REPO / "vantare-v2/native"
CONTEXT = "core-rights-v1"


def read(relative):
    return (NATIVE / relative).read_text(encoding="utf-8")


@unittest.skipUnless((NATIVE / "services/src/storage.rs").is_file(), "kit sin fuentes Rust")
class BindingLayout(unittest.TestCase):
    def test_cli_abre_rights_nightly_del_qa_root(self):
        self.assertIn('profile.join("Vantare/native/rights/nightly")',
                      read("runtime/src/bin/vantare-qa-license/cli.rs"))

    def test_nucleo_lee_el_mismo_almacen(self):
        paths = read("ipc/src/paths.rs")
        self.assertIn('self.0.join("Vantare/native")', paths)
        self.assertIn('self.native().join("rights")', paths)
        owner = read("runtime/src/rights/owner.rs")
        self.assertIn(".rights().join(channel)", owner)
        self.assertIn(f'Store::open(root, "{CONTEXT}")', owner)
        self.assertIn('store.save("binding"', owner)
        workflow = (REPO / ".github/workflows/qa-kit-artifacts.yml").read_text(encoding="utf-8")
        self.assertRegex(workflow, r"VANTARE_BUILD_CHANNEL:\s*nightly")

    def test_store_usa_subdirectorio_sha256_y_dpapi(self):
        storage = read("services/src/storage.rs")
        self.assertIn('format!("{:x}", Sha256::digest(context.as_bytes()))', storage)
        self.assertIn("root.join(namespace)", storage)
        self.assertRegex(storage, r'#\[cfg\(windows\)\]\s*let extension = "dpapi";')
        self.assertIn('format!("{name}.{extension}")', storage)

    def test_herramienta_busca_esa_ruta(self):
        script = (HERE / "LICENCIA_TANDA.ps1").read_text(encoding="utf-8")
        self.assertIn(f"$script:TandaRightsContext='{CONTEXT}'", script)
        self.assertIn('"Vantare/native/rights/nightly/$namespace/binding.dpapi"', script)
        namespace = hashlib.sha256(CONTEXT.encode()).hexdigest()
        for fake in ("PROBAR_CREDENCIAL_TANDA.ps1", "PROBAR_RONDA.ps1"):
            self.assertIn(namespace, (HERE / fake).read_text(encoding="utf-8"), fake)
        self.assertIsNone(re.search(r"rights/nightly/binding\.dpapi", script))

    def test_protocolo_services_de_read_tanda_policy(self):
        protocol = read("ipc/src/services_protocol.rs")
        version = re.search(r"pub const VERSION: u32 = (\d+);", protocol).group(1)
        self.assertRegex(protocol, r'#\[serde\(tag = "result"[^\]]*\]\s*pub enum Reply \{')
        self.assertRegex(protocol, r'\n    License \{\s*policy: crate::control::Policy,')
        self.assertIn("LicenseStatus,", protocol)
        control = read("ipc/src/control.rs")
        policy_version = re.search(r"pub const VERSION: u32 = (\d+);", control).group(1)
        script = (HERE / "TANDA.ps1").read_text(encoding="utf-8")
        self.assertIn(f"$script:TandaServicesVersion={version}", script)
        self.assertIn("$response.reply.result -cne 'License'", script)
        self.assertIn(f"$Policy.version -ne {policy_version}", script)
        self.assertNotIn("version=20;", script)


if __name__ == "__main__":
    unittest.main()
