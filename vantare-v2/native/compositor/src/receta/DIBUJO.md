# Dibujar en una receta: líneas, arcos, imágenes y trazas

Para quien haga un widget. Lo básico está en `RECETA.md`; aquí, los nodos nuevos. Todos llevan
`estilo` (sitio y tamaño), y `estados`, `visible`, `x`, `y`, `giro`, `opacidad`… como una `caja`.
**`borde`** es la línea (grosor y color, centrada en el contorno) y **`fondo`** el relleno, liso o
degradado. Los ejemplos que compilan de verdad están en `src/plataforma/dibujo.rs`.

**Línea y polígono.** Coordenadas de 0 a 1, o en las unidades de `vista`. `cerrada`, `uniones`
(`inglete`, `redonda`, `bisel`) y `extremos` (`recto`, `redondo`, `cuadrado`) son opcionales.
```json
{ "tipo": "linea", "vista": [48, 34], "cerrada": true, "puntos": [[2,29],[6,33],[46,5],[42,1]],
  "estilo": { "ancho": "$medida.placa", "alto": "$medida.alto", "fondo": "$color.franja" } }
```
**Línea con puntos del modelo** (el trazado del mapa). Contrato `"pista": "puntos"`; modelo
`[x, y, x, y, …]` seguido, hasta 4096. Si la lista no cambia, no se repinta.
```json
{ "tipo": "linea", "de": "pista", "vista": [320, 220], "cerrada": true,
  "estilo": { "ancho": "$medida.mapa", "alto": "$medida.mapa_alto", "borde": { "ancho": "$medida.pista", "color": "$color.pista" } } }
```
**Curvas**, con el atributo `d` de SVG: `{ "tipo": "camino", "vista": [120, 180], "camino": "M32 34Q30 14 48 9H72Z", … }`

**Arco y círculo**, inscritos en su caja; grados desde arriba, en sentido horario, fijos o del
modelo. Sin ángulos es un círculo: `{ "tipo": "arco", "desde": -135, "hasta": "{aguja}", … }`

**Degradado radial** (luz del radar), en partes de la caja:
`"fondo": { "radial": { "centro": [0, 0.5], "radio": [0.25, 0.55], "paradas": [["$color.luz", 0], ["$color.nada", 1]] } }`

**Barra que crece.** Sola en su capa y siempre del mismo tamaño: enseña `largo` píxeles desde el
lado contrario a `crece` (`derecha`, `izquierda`, `arriba`, `abajo`). Alargarla no repinta; con
transición, la mueve la compositora, y una foto nueva a mitad sigue desde donde está. El degradado
ocupa lo que se ve y las esquinas no se deforman. Sin `borde` ni `sombra`. En una fila ocupa la caja
entera. Tiempos de las barras de hoy: `vantare::frenada(ms)`.
```json
{ "tipo": "barra", "id": "lleno", "crece": "derecha",
  "estilo": { "ancho": "$medida.pista", "alto": "$medida.alto", "radio": "$medida.radio", "fondo": "$color.gas", "largo": "{gas_largo}" },
  "transiciones": { "largo": { "duracion": 150, "curva": [0.333, 1, 0.667, 1] } } }
```
**Caja que recorta.** `"recorta": true` en una `caja`: lo de dentro, también las capas que se mueven,
no se sale de ella ni de su `radio`. Es una capa más: en una fila de lista cuenta 64 del tope de 256.

**Imagen** (volante). Siempre va en su capa: `giro` la gira sin repintarla.
```json
{ "tipo": "imagen", "recurso": "volante", "estilo": { "ancho": "$medida.v", "alto": "$medida.v", "giro": "{giro}" } }
```
Se entrega al cargar, dentro del programa:
`receta::cargar_con_recursos(r, s, m, fuentes, &[("volante", include_bytes!("wheel.svg"))])`.
SVG: `g`, `path`, `rect`, `circle`, `ellipse`, `line`, `polyline`, `polygon`, colores lisos,
opacidad de relleno y de línea, guiones y transformaciones. PNG: 8 bits, sin entrelazar, hasta 2048.
Lo demás (degradados, `clip-path`, `style`, `use`, enlaces) da error al cargar.

**Muchos objetos que se mueven** (los coches). Una `lista` con `x` e `y` enlazados: cada coche es una
capa y moverlo no repinta. Usa **una sola capa por coche** (el límite cuenta 64 por lista y 256 en
total); el orden de la lista es el de pintado, así que el jugador pide su propia lista.
```json
{ "tipo": "lista", "de": "coches", "como": "c", "clave": "id", "plantilla": { "tipo": "caja",
  "estilo": { "posicion": "absoluta", "x": "{c.x}", "y": "{c.y}" }, "hijos": [ { "tipo": "arco", … } ] } }
```
**Traza que avanza** (pedales, delta). Contrato `"historia": { "muestras": 2 }`; modelo seguido
`[t, v1, v2, t, v1, v2, …]` con `t` creciente y `null` donde falta el dato.
```json
{ "tipo": "traza", "de": "historia", "estilo": { "ancho": "$medida.w", "alto": "$medida.h" },
  "traza": { "fin": "{ahora}", "ventana": 6, "rango": [-3, 105], "base": 0, "holgura": "$medida.aire",
    "lineas": [ { "color": "$color.freno", "grosor": "$medida.trazo", "relleno": 0.14 },
                { "color": "$color.gas",   "grosor": "$medida.trazo", "relleno": 0.14 } ] } }
```
- **Manda siempre toda la historia visible.** El motor ve qué es nuevo y pinta solo esas columnas.
- `fin` es la `t` del borde derecho: si crece, la traza avanza. Cuenta `t` desde que nace el widget.
- `rango` son los valores de abajo y de arriba; deja sitio para el grosor. `holgura`, a los lados.
- Delta por vuelta: `t` = parte de vuelta, `"fin": 1, "ventana": 1`. No avanza, va creciendo.
  `negativo` da otro color a lo que baja de `base`; `"union": "suelta"` separa los tramos.
- Un corte sin perder el punto: repite su `t` con `null` antes.
- Se repinta entera si cambian el aspecto o el tamaño, si el tiempo vuelve atrás o si salta más de
  una ventana. Sin `fondo` ni `borde` (ponlos en una caja debajo); máximo 4 señales y 4096 muestras.

**A saber.** Un dato malo (texto por número, `NaN` en unos puntos, listas cortadas o enormes) da
`Err` en `actualizar` y se conserva lo anterior. GPUI ajusta cajas e imágenes a píxel entero, el
motor no: redondea sus medidas al calcular el diseño. Los trazos llevan las mismas cuatro muestras
por píxel que hoy.
