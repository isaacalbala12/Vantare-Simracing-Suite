# Instalar y probar una versión de Vantare

Vantare es una aplicación para Windows: el Hub (la ventana desde la que lo configuras) y los overlays (los paneles que se ven sobre el juego). El simulador validado es Le Mans Ultimate; otros pueden funcionar, pero no están probados. El funcionamiento en Windows 10 está pendiente de prueba manual.

## Antes de empezar

- Hay dos instalaciones separadas, **Beta** y **Nightly**, cada una con su carpeta y sus accesos. Nightly recibe cambios en pruebas y puede romperse.
- Instala solo con el Setup (instalador) que te enviemos. La actualización desde la app llegará más adelante; para pasar a otra versión, ejecuta el Setup nuevo.
- El instalador puede no llevar firma de Windows (Authenticode) y Windows puede avisar de «editor desconocido». Antes de continuar, comprueba que lo has descargado del sitio indicado para tu prueba.
- Necesitas una cuenta de Vantare: puedes iniciar sesión con Google, Discord o tu correo.

## Instalar

1. Si ya tienes Vantare abierto, sal del todo (menú del icono junto al reloj → «Salir de Vantare»).
2. Ejecuta el Setup que te hayamos enviado y sigue sus pantallas.
3. Abre Vantare desde su acceso directo: «Vantare Simracing Suite» en Beta, «Vantare Nightly» en Nightly.
4. Inicia sesión.
5. En **Ajustes → Actualizaciones**, comprueba la versión y el canal instalados.

Si el Setup, «Reparar» o el desinstalador se detienen, comprueba que Vantare está cerrado y repite. Al actualizar o desinstalar, tus datos se conservan salvo que elijas expresamente borrarlos.

## Probar

1. En **Studio**, usa «Añadir widget» para elegir los overlays.
2. Pulsa «Mostrar en pista» para verlos sobre el juego.
3. Para probar con datos en directo, abre Le Mans Ultimate y entra en una sesión. Sin datos recientes, los overlays pueden mostrar guiones.
4. Haz la prueba que te hayamos pedido y anota qué esperabas, qué ha pasado y cómo repetirlo. Avísanos en el servidor de Discord de Vantare: https://discord.gg/wWjD7CPe74.

Ver un ejemplo o una demostración no demuestra que funcione en directo con el juego.

## Más información

[OBS](obs-local-setup.md) · [Incidencias y límites](tester-known-issues.md) · [Avisar de un problema](tester-feedback-process.md).

## Para quien prepara las versiones

Esta parte no es para testers. Consulta el [empaquetado](../native/packaging/README.md), el [instalador](../native/installer/README.md) y los [canales](branch-channels.md).
