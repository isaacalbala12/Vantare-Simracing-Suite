# Fixtures old-v2-complete.duckdb y old-v2-lossy.duckdb

Grabaciones `vantare.series-db.v2` terminadas, **anteriores** a la columna
`series_meta.loss_cause` (#2916). Sirven para comprobar con el helper real que
el binario nuevo las lee sin migrarlas y que nunca deduce el motivo.

- Esquema: el SQL de creación del storage de `nightly` `72af3aff0`, sobre un
  adjunto nuevo con `BLOCK_SIZE 16384` (DuckDB 1.5.5 oficial) y `CHECKPOINT`.
- Datos: escritos por el `vantare-storage.exe` compilado desde ese mismo
  commit, con `--resume`, `append`, `finish` y `stop`.

| Archivo | Bloques guardados | `finish` | Perdidos en medio / cola |
|---|---|---|---|
| `old-v2-complete.duckdb` | 1 y 2 | 2 | 0 / 0 |
| `old-v2-lossy.duckdb` | 1 y 4 (`lost_before` 2) | 7 | 2 / 3 |
