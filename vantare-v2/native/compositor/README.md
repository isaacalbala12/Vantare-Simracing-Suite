# compositor — prueba #2022 (VANTA-140)

Prueba acotada, **no producto**: ¿puede un compositor propio (DirectComposition +
Direct2D/DirectWrite) sustituir a GPUI en los overlays? Decisión técnica y
requisitos: issue #2022 y `RECETA.md`.

- Miembro del workspace de `native/` (#3048): se compila y prueba con el resto y
  `packaging/build-candidate.ps1` lo mete en el paquete con la característica
  `paquete` (comprueba derechos) y CRT estático.
- Dos programas: `vantare-relativo` (solo el Relative) y `vantare-motor-overlays`
  (todos los widgets de `src/widgets`, una ventana por widget y un solo dispositivo
  gráfico; lo común está en `src/anfitrion`). Añadir un widget: `src/widgets/LEEME.md`.
- No depende de GPUI ni de `vantare-ui`.
- Frontera única entre la parte pura y Windows: `src/escena/capas.rs`.

Compilar siempre por la cola, desde `vantare-v2/`:

```powershell
pwsh -NoProfile -File native/scripts/compilar.ps1 cargo test -p vantare-compositor
```

Nueve pruebas abren ventana y van marcadas con `#[ignore]` (también hay una lenta de
fugas). Solo en el PC de juego, sin `VANTARE_SIN_GRAFICOS`:

```powershell
pwsh -NoProfile -File native/scripts/compilar.ps1 cargo test -p vantare-compositor -- --include-ignored
```
