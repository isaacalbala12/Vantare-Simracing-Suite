"""Publica «Lo que viene» desde lo-que-viene.json.

Sin opciones solo enseña qué cambiaría. Las credenciales salen del entorno:
  para leer      VANTARE_SUPABASE_URL y VANTARE_SUPABASE_ANON_KEY (públicas)
  para escribir  PGHOST, PGPORT, PGDATABASE, PGUSER y PGPASSWORD del rol
                 vantare_roadmap_publisher (PSQL si psql no está en el PATH)
"""
import argparse
import json
import os
import re
import subprocess
import sys
import urllib.parse
import urllib.request
import uuid
from datetime import date
from pathlib import Path

HERE = Path(__file__).resolve().parent
SOURCE = HERE / 'lo-que-viene.json'
CA = HERE.parents[1] / '.github/certs/supabase-prod-ca-2021.crt'
LOOPBACK = ('127.0.0.1', '::1', 'localhost')


class PublishError(Exception):
    """Fallo explicable: nunca lleva respuestas del servidor ni credenciales."""


def validate_public_document(value):
    """El mismo contrato v2 que visual_roadmap_valid (fixtures/roadmap/cases.json)."""
    if not isinstance(value, dict) or set(value) != {'schemaVersion', 'items'} or type(value['schemaVersion']) is not int or value['schemaVersion'] != 2:
        return False
    items = value['items']
    if not isinstance(items, list):
        return False
    ids = set()
    for item in items:
        if not isinstance(item, dict) or not {'id', 'section', 'title', 'body', 'area'}.issubset(item) or \
                set(item) - {'id', 'section', 'title', 'body', 'area', 'version', 'dueDate'}:
            return False
        try:
            key = str(uuid.UUID(item['id']))
        except (TypeError, ValueError, AttributeError):
            return False
        if key != item['id'] or key in ids or item['section'] not in ('now', 'next', 'later', 'done'):
            return False
        ids.add(key)
        if not isinstance(item['area'], str) or not 1 <= len(item['area'].strip()) <= 60:
            return False
        version = item.get('version')
        if version is not None and (not isinstance(version, str) or len(version) > 60 or not re.fullmatch(r'v?[0-9]+\.[0-9]+\.[0-9]+(?:-[a-z0-9.-]+)?', version)):
            return False
        due = item.get('dueDate')
        if due is not None:
            if not isinstance(due, str) or not re.fullmatch(r'[0-9]{4}-[0-9]{2}-[0-9]{2}', due):
                return False
            try:
                date.fromisoformat(due)
            except ValueError:
                return False
        for field, limit in (('title', 120), ('body', 600)):
            text = item[field]
            if not isinstance(text, dict) or set(text) != {'es', 'en', 'pt', 'it'}:
                return False
            if any(not isinstance(text[locale], str) or len(text[locale]) > limit for locale in text):
                return False
        if not item['title']['es'].strip():
            return False
    return True


def load(path):
    try:
        value = json.loads(path.read_text(encoding='utf-8'))
    except (OSError, ValueError):
        raise PublishError('No se puede leer el archivo como JSON UTF-8.') from None
    # Los topes de 40 líneas y 40.000 bytes los pone la base; se miran antes.
    if not validate_public_document(value) or not 1 <= len(value['items']) <= 40 \
            or len(literal(value).encode()) > 38_000:
        raise PublishError('El archivo no cumple el contrato del roadmap; no se publica.')
    return value


def literal(value):
    text = json.dumps(value, ensure_ascii=False)
    if '$roadmap$' in text:
        raise PublishError('El archivo no puede contener «$roadmap$».')
    return text


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args):
        raise PublishError('El servidor ha redirigido la lectura; no se sigue.')


def current_publication():
    """Lo publicado hoy, por la misma lectura pública que usan la app y la web."""
    url = os.environ.get('VANTARE_SUPABASE_URL', '').rstrip('/')
    key = os.environ.get('VANTARE_SUPABASE_ANON_KEY', '')
    target = urllib.parse.urlsplit(url)
    if not key or not target.hostname or not (
            target.scheme == 'https' or target.scheme == 'http' and target.hostname in LOOPBACK):
        raise PublishError('Para comparar faltan VANTARE_SUPABASE_URL (https) y VANTARE_SUPABASE_ANON_KEY.')
    request = urllib.request.Request(
        url + '/rest/v1/rpc/visual_roadmap_current_v2', data=b'{}',
        headers={'apikey': key, 'Authorization': 'Bearer ' + key, 'Content-Type': 'application/json'})
    try:
        with urllib.request.build_opener(NoRedirect).open(request, timeout=20) as response:
            rows = json.load(response)
        return rows[0]['document'] if rows else None
    except (OSError, ValueError, KeyError, TypeError, IndexError):
        raise PublishError('No se ha podido leer lo publicado.') from None


def changes(old, new):
    before = {item['id']: item for item in (old or {}).get('items', [])}
    after = {item['id']: item for item in new['items']}
    removed = [item for key, item in before.items() if key not in after]
    lines = [f'Publicadas ahora: {len(before)}. En el archivo: {len(after)}.']
    lines += [f"- {item['title']['es']}" for item in removed]
    lines += [f"+ {item['title']['es']}: {item['body']['es']}" for key, item in after.items() if key not in before]
    lines += [f"~ {item['title']['es']}: {item['body']['es']}" for key, item in after.items()
              if key in before and before[key] != item]
    if old == new:
        lines.append('Sin cambios: publicar no crearía otra publicación.')
    # La misma regla que visual_roadmap_sync.
    elif removed and len(removed) * 2 >= len(before):
        lines.append(f'Retira {len(removed)} de {len(before)}: la base exigirá una aprobación '
                     'de un administrador (--aprobacion).')
    return '\n'.join(lines)


def approval_sql(document):
    return f"""-- Lo ejecuta un administrador después de revisar el documento. Vale 30 minutos y un solo uso.
insert into public.visual_roadmap_sync_approvals(document, expires_at)
values ($roadmap${literal(document)}$roadmap$::jsonb, clock_timestamp() + interval '30 minutes');
"""


def publication_sql(document):
    return f"""begin;
set local statement_timeout = '30s';
do $role_guard$
begin
  if current_user <> 'vantare_roadmap_publisher' then
    raise exception 'roadmap_requires_dedicated_role';
  end if;
end
$role_guard$;
select public.visual_roadmap_sync($roadmap${literal(document)}$roadmap$::jsonb);
commit;
"""


def publish(document):
    missing = [name for name in ('PGHOST', 'PGPORT', 'PGDATABASE', 'PGUSER') if not os.environ.get(name)]
    if missing:
        raise PublishError('Faltan en el entorno: ' + ', '.join(missing))
    env = dict(os.environ, PGCLIENTENCODING='UTF8')
    if env['PGHOST'] not in LOOPBACK:
        env['PGSSLMODE'] = 'verify-full'
        env.setdefault('PGSSLROOTCERT', str(CA))
    try:
        # El SQL va por la entrada: en Windows un argumento estropearía las tildes.
        result = subprocess.run(
            [env.get('PSQL', 'psql'), '-X', '--no-password', '-q', '-At', '-v', 'ON_ERROR_STOP=1'],
            input=publication_sql(document).encode('utf-8'), capture_output=True, env=env, timeout=60)
    except (OSError, subprocess.TimeoutExpired):
        raise PublishError('psql no se ha podido ejecutar o no ha contestado a tiempo.') from None
    if result.returncode:
        if b'roadmap_mass_removal_requires_approval' in result.stderr:
            raise PublishError('Retira la mitad o más de lo publicado y no hay aprobación vigente '
                               'para este documento. Genera la orden con --aprobacion.')
        if b'roadmap_requires_dedicated_role' in result.stderr:
            raise PublishError('PGUSER no es el rol vantare_roadmap_publisher.')
        # No se enseña la salida de psql: puede llevar servidor y usuario.
        raise PublishError(f'psql ha fallado (código {result.returncode}); no se ha publicado.')
    return result.stdout.decode('utf-8', 'replace').strip()


def main(arguments=None):
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    action = parser.add_mutually_exclusive_group()
    action.add_argument('--publicar', action='store_true', help='escribe en la base')
    action.add_argument('--aprobacion', type=Path, metavar='ARCHIVO.sql',
                        help='guarda la orden que aprueba una retirada grande; no la ejecuta')
    parser.add_argument('--fuente', type=Path, default=SOURCE)
    args = parser.parse_args(arguments)
    if hasattr(sys.stdout, 'reconfigure'):
        sys.stdout.reconfigure(encoding='utf-8')
    try:
        document = load(args.fuente)
        if args.aprobacion:
            args.aprobacion.write_text(approval_sql(document), encoding='utf-8')
            print(f"Orden de aprobación de {len(document['items'])} líneas guardada en {args.aprobacion.name}. "
                  'No se ha ejecutado.')
        elif args.publicar:
            print('Publicación vigente: ' + publish(document))
        else:
            print(changes(current_publication(), document))
            print('No se ha escrito nada. Para publicar: --publicar')
    except PublishError as error:
        parser.exit(1, f'{error}\n')


if __name__ == '__main__':
    main()
