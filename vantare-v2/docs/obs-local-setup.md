# Vantare en OBS

Vantare publica los overlays en una ventana propia, «Vantare OBS», con fondo transparente. OBS la coge con «Captura de ventana». No hay que instalar nada ni usar direcciones web.

**Todavía no está comprobado en un equipo real con OBS** (ver la lista del final).

## Cómo se usa

1. En Studio, menú «Más», «Publicar en OBS», activa el interruptor. El estado pasa a «Encendido».
2. En OBS Studio, añade una fuente **Captura de ventana**.
3. Elige la ventana **Vantare OBS** y quita **Capturar cursor**.
4. Si se ve negro, elige en la fuente el método **Windows 10 (1903 o superior)**.

Al apagar el interruptor, la ventana se cierra.

## Qué sale en la ventana

- Los overlays de tu disposición, con las mismas reglas que en pantalla (ocultos, fuera de pista, opacidad).
- Con el juego cerrado sale lo mismo que en pantalla: el aviso «Esperando al simulador».
- La ventana ocupa el monitor de los overlays y queda al fondo: no tapa nada. Con el juego cerrado y el escritorio a la vista está detrás de todo.
- Un solo monitor. Los overlays colocados en otro monitor no salen.
- No sirve para un segundo PC de emisión ni permite colocar los overlays de otra forma para el directo.

## Si el estado es «No arranca»

Apaga y enciende el interruptor. Si sigue igual, cierra Vantare, vuelve a abrirlo y [avísanos](tester-feedback-process.md).

## Falta por comprobar en un equipo real

Por orden de riesgo:

1. Que OBS liste «Vantare OBS» y la capture en modo automático (no negra).
2. Que el fondo sea transparente sobre el juego en OBS, sin halos en los bordes.
3. Que siga capturando con el juego en pantalla completa y la ventana tapada del todo.
4. Que la imagen no se quede congelada al ocultar overlays o salir de pista.
5. Que la ventana no salga por encima de nada, ni en Alt+Tab ni en la barra de tareas, y que no robe el foco ni el ratón. También tras Win+D y al reiniciar el escritorio.
6. Escalas 125 % y 150 %, y cambiar de monitor o de resolución en marcha.
7. Coste de tener abierto el segundo proceso mientras se juega.

[Instalar y probar](tester-build-instructions.md) · [Incidencias y límites](tester-known-issues.md).
