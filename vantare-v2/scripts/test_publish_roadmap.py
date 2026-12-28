import contextlib
import copy
import io
import json
import subprocess
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import publish_roadmap as publisher

HERE = Path(__file__).parent
SECRET = 'clave-que-no-debe-salir'
PG = {'PGHOST': 'db.example.invalid', 'PGPORT': '5432', 'PGDATABASE': 'postgres',
      'PGUSER': 'vantare_roadmap_publisher', 'PGPASSWORD': SECRET}


def source():
    return json.loads((HERE / 'lo-que-viene.json').read_text(encoding='utf-8'))


def old_publication(count=40):
    items = []
    for index in range(1, count + 1):
        item = copy.deepcopy(source()['items'][0])
        item['id'] = f'550e8400-e29b-41d4-a716-{index:012x}'
        item['title'] = {'es': f'Tarea {index}', 'en': '', 'pt': '', 'it': ''}
        items.append(item)
    return {'schemaVersion': 2, 'items': items}


def run(arguments, env=None, current=None, psql=None):
    """Ejecuta el guion sin red ni base: devuelve código, salida y llamadas a psql."""
    calls, out = [], io.StringIO()

    def fake(command, **options):
        calls.append((command, options))
        return psql or subprocess.CompletedProcess(command, 0, b'00000000-0000-0000-0000-000000000009\n', b'')

    with patch.dict('os.environ', env or {}, clear=True), patch.object(publisher.subprocess, 'run', fake), \
            patch.object(publisher, 'current_publication', lambda: current), \
            contextlib.redirect_stdout(out), contextlib.redirect_stderr(out):
        try:
            publisher.main(arguments)
            code = 0
        except SystemExit as stop:
            code = stop.code
    return code, out.getvalue(), calls


class SourceTests(unittest.TestCase):
    def test_shared_roadmap_document_corpus(self):
        corpus = json.loads((HERE.parent / 'fixtures/roadmap/cases.json').read_text(encoding='utf-8'))
        for case in corpus['cases']:
            value = copy.deepcopy(corpus['base'])
            if 'items_count' in case:
                value['items'] = [copy.deepcopy(corpus['base']['items'][0]) for _ in range(case['items_count'])]
                if not case.get('duplicate_ids'):
                    for index, item in enumerate(value['items'], 1):
                        item['id'] = f'550e8400-e29b-41d4-a716-{index:012x}'
            if case['path']:
                node = value
                for key in case['path'][:-1]:
                    node = node[key]
                node[case['path'][-1]] = case['value']
            with self.subTest(case=case['name']):
                self.assertEqual(publisher.validate_public_document(value),
                                 case.get('expectedPython', case['expected']))

    def test_source_is_publishable_in_four_languages(self):
        value = source()
        self.assertTrue(publisher.validate_public_document(value))
        self.assertEqual([item['section'] for item in value['items']], ['now'] * 7 + ['next'] * 2)
        for item in value['items']:
            for field in ('title', 'body'):
                self.assertTrue(all(item[field].values()), item['title']['es'])

    def test_invalid_source_is_rejected_before_anything_else(self):
        broken = source()
        broken['items'][0]['section'] = 'hidden'
        too_many = old_publication(41)
        for value in (broken, too_many):
            with tempfile.TemporaryDirectory() as temporary:
                path = Path(temporary) / 'fuente.json'
                path.write_text(json.dumps(value), encoding='utf-8')
                code, out, calls = run(['--publicar', '--fuente', str(path)], env=PG)
            self.assertEqual((code, calls), (1, []))
            self.assertIn('no cumple el contrato', out)


class PublishTests(unittest.TestCase):
    def test_default_only_shows_changes(self):
        code, out, calls = run([], env=PG, current=old_publication())
        self.assertEqual((code, calls), (0, []))
        self.assertIn('Publicadas ahora: 40. En el archivo: 9.', out)
        self.assertIn('- Tarea 1\n', out)
        self.assertIn('+ Hub nuevo: Inicio, Ajustes, Cuenta y Calendario, rehechos.', out)
        self.assertIn('Retira 40 de 40: la base exigirá una aprobación', out)
        self.assertIn('No se ha escrito nada', out)

    def test_same_document_and_small_change(self):
        _, out, _ = run([], current=source())
        self.assertIn('Sin cambios', out)
        current = source()
        current['items'][0]['body']['es'] = 'Otro texto.'
        _, out, _ = run([], current=current)
        self.assertIn('~ Hub nuevo', out)
        self.assertNotIn('aprobación', out)

    def test_publishing_needs_the_flag_and_keeps_secrets_out(self):
        code, out, calls = run(['--publicar'], env=PG)
        self.assertEqual(code, 0, out)
        (command, options), = calls
        self.assertNotIn(SECRET, ' '.join(command) + out)
        self.assertEqual(options['env']['PGSSLMODE'], 'verify-full')
        self.assertTrue(Path(options['env']['PGSSLROOTCERT']).is_file())
        sql = options['input'].decode('utf-8')
        self.assertIn('visual_roadmap_sync', sql)
        self.assertIn("current_user <> 'vantare_roadmap_publisher'", sql)
        self.assertIn('Análisis de tus vueltas', sql)
        self.assertNotIn('sync_approvals', sql)
        self.assertNotIn('visual_roadmap_publish(', sql)

    def test_publishing_without_environment_names_what_is_missing(self):
        code, out, calls = run(['--publicar'], env={'PGPASSWORD': SECRET})
        self.assertEqual((code, calls), (1, []))
        self.assertIn('PGHOST', out)
        self.assertNotIn(SECRET, out)

    def test_guard_and_failures_are_explained_without_server_output(self):
        for text, expected in ((b'ERROR: roadmap_mass_removal_requires_approval', '--aprobacion'),
                               (b'could not connect to db.example.invalid', 'psql ha fallado')):
            code, out, _ = run(['--publicar'], env=PG, psql=subprocess.CompletedProcess([], 3, b'', text))
            self.assertEqual(code, 1)
            self.assertIn(expected, out)
            self.assertNotIn('db.example.invalid', out)

    def test_approval_is_written_for_an_administrator_and_not_run(self):
        with tempfile.TemporaryDirectory() as temporary:
            path = Path(temporary) / 'aprobacion.sql'
            code, out, calls = run(['--aprobacion', str(path)])
            sql = path.read_text(encoding='utf-8')
        self.assertEqual((code, calls), (0, []), out)
        self.assertIn('insert into public.visual_roadmap_sync_approvals', sql)
        self.assertIn("interval '30 minutes'", sql)
        self.assertIn('Ingeniero de pista', sql)


if __name__ == '__main__':
    unittest.main()
