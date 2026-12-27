# Compras pagadas en Polar sin cuenta de Vantare (#1506)

Quien paga por un enlace directo de Polar no deja ninguna cuenta unida al pago.
La compra queda en cuarentena, apuntada en `private.billing_unclaimed_purchases`
(sin correo ni nombre), y el dueño recibe un aviso `compra_sin_cuenta`.

**Se devuelve entera, se cancela la suscripción y se escribe al comprador para
que compre desde Vantare. Nunca se asigna a mano.** Todo lo hace
`billing-reconcile` en su vuelta normal, así que tiene que estar programada.

## El interruptor

`private.billing_unclaimed_refund_policy`, una fila por entorno. Sale de fábrica
apagado y sin fecha, y así no llama a Polar ni escribe nada. Hacen falta las dos
cosas: `enabled` y `cutoff_at`. Una compra hecha en Polar antes de `cutoff_at`
no se devuelve sola. No es el interruptor de `billing_compensation_policy`, que
sigue siendo solo para las cuentas borradas y los intentos caducados.

Apagarlo detiene también lo que esté a medias; al encenderlo, sigue.

La clave de Polar necesita permiso para leer pedidos, suscripciones,
devoluciones y disputas, crear devoluciones y cancelar suscripciones. El correo
usa `BREVO_API_KEY` y `BREVO_MARKETING_SENDER`, los de los avisos al dueño.

## Qué hace en cada vuelta

1. Coge una compra (hasta tres por vuelta); otra vuelta a la vez no la coge.
2. Lee en Polar la compra, sus cobros, devoluciones y disputas.
3. Pide lo que falte por devolver, por el neto; Polar añade el impuesto.
   Incluye las renovaciones. Después cancela la suscripción, aunque la
   devolución haya fallado. Una suscripción sin cobro solo se cancela.
4. La da por devuelta cuando Polar lo confirma, normalmente en la vuelta
   siguiente, y entonces sale el correo.

Justo antes de cada orden a Polar vuelve a mirar que siga encendido, que la
compra siga siendo suya y que no se haya ligado a una cuenta. Siempre lee antes
de escribir: un corte a medias se retoma sin devolver dos veces.

## Lo que no se devuelve solo

Avisa al dueño, no toca Polar y no se vuelve a intentar:

| Código del aviso | Motivo |
| --- | --- |
| `compra_sin_cuenta_sin_checkout` | pedido creado a mano, sin `checkout_id` |
| `compra_sin_cuenta_fuera_de_catalogo` | producto que no es de Vantare |
| `compra_sin_cuenta_anterior_al_corte` | hecha antes de `cutoff_at` |
| `compra_sin_cuenta_en_disputa` | el banco puede haber devuelto ya el dinero |
| `compra_sin_cuenta_no_coincide` | Polar no dice lo mismo que lo apuntado |

Otros avisos: `devolucion_sin_cuenta_atascada` (tres intentos sin acabar; se
sigue intentando), `correo_devolucion_no_enviado` y
`correo_devolucion_sin_confirmar` (pudo salir y no se repite, para no mandar dos).

## Ver la lista

Solo lee. Desde `supabase/functions`, con `SUPABASE_URL` y
`SUPABASE_SERVICE_ROLE_KEY` en el entorno, nunca en la línea de órdenes:

```sh
deno run --frozen --config deno.json --allow-env --allow-net=<proyecto>.supabase.co \
  scripts/list-unclaimed-purchases.ts --environment sandbox
```

Con `--purchase <id>`, solo esa, aunque esté resuelta. El total lleva impuestos.

## Desplegar y volver atrás

Primero las migraciones y después `billing-webhook`, `billing-reconcile` y
`owner-alert-receiver`. Para volver atrás, al revés: apagar, funciones
anteriores y luego los `rollbacks/`. Lo devuelto en Polar no se deshace.

## Pruebas

```sh
python -X utf8 supabase/tests/run-unclaimed-purchases-local.py \
  --pg-bin <PostgreSQL 17>/bin --base produccion --deno-bin <deno> --output <carpeta>
```

`--base completa` hace lo mismo sobre toda la cadena de migraciones.
