-- Lo que escribe el tester se guarda en testing_contributions (decisión del
-- 27-dic-2026) y nunca llega a una IA: el lector del clasificador deja de poder
-- leer título y cuerpo. La función v2 ya admitía el texto, con 120 y 1000
-- caracteres de máximo, así que no cambia.
begin;
set local lock_timeout = '5s';
revoke select (title, body) on public.testing_contributions from vantare_triage;
commit;
