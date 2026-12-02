# Incidencias y límites por versión

Las incidencias se consultan en las notas de la versión concreta que estás probando y en su tarea de seguimiento. Este archivo no mantiene un segundo backlog ni atribuye a la versión actual fallos de versiones antiguas. Aquí solo están los límites que conviene saber antes de probar.

## Límites que debe considerar una prueba

- Vantare se prueba en Windows. El funcionamiento en Windows 10 está pendiente de prueba manual.
- La telemetría en directo depende del simulador y de que cada dato esté disponible. Para validar Le Mans Ultimate hay que tener el juego abierto y estar en una sesión. Sin datos recientes, los overlays pueden mostrar guiones.
- Una captura de pantalla, una demostración o una prueba automática con datos grabados no demuestran que funcione en directo con Le Mans Ultimate.
- En OBS no hay todavía una dirección (URL) para añadir los overlays: «Publicar en OBS» aparece como «Próximamente». La alternativa es «Captura de ventana» en OBS Studio.
- Que un cambio esté terminado en GitHub no significa que ya esté en la versión que tienes instalada. Comprueba tu versión y sus notas.

## Instalar y actualizar

- Beta y Nightly son instalaciones separadas, cada una con su carpeta y sus accesos.
- Beta puede actualizarse desde la propia app. Nightly no: se actualiza ejecutando su Setup (instalador) nuevo.
- Actualizar desde la propia app no renueva el desinstalador. Para recibir sus arreglos hay que ejecutar un Setup nuevo.
- El instalador puede no llevar firma de Windows (Authenticode), y Windows puede avisar de «editor desconocido». Antes de continuar, comprueba que lo has descargado del sitio indicado para tu prueba.
- Si la aplicación está abierta, el Setup, «Reparar» y el desinstalador pueden detenerse sin cerrarla. Sal de Vantare y repite.
- Al actualizar o desinstalar, tus datos se conservan salvo que elijas expresamente borrarlos.

## Antes de reportar

Anota versión y canal (Beta o Nightly), versión de Windows, pantalla, pasos y resultado. Sigue el [proceso de feedback](tester-feedback-process.md).
