-- Devuelve al clasificador la lectura de título y cuerpo. No toca datos.
-- Antes de revertir, el envío tiene que estar apagado y el clasificador parado.
begin;
set local lock_timeout = '5s';
grant select (title, body) on public.testing_contributions to vantare_triage;
commit;
