# Compras pagadas en Polar sin cuenta de Vantare (#1506)

Quien paga por un enlace directo de Polar no deja ninguna cuenta unida al pago.
La compra queda en cuarentena, apuntada en `private.billing_unclaimed_purchases`
(sin correo ni nombre), y el dueño recibe **un** correo con el código
`compra_sin_cuenta`. Nada se asigna ni se devuelve solo.

## Las tres pruebas

Están en un único sitio: `supabase/functions/_shared/unclaimed-purchase-proofs.ts`.
Hacen falta las tres. Si falta una, se devuelve el dinero a mano en Polar.

- `cuenta`: tiene cuenta y su correo está verificado.
- `compra`: devuelve el código enviado al correo que figura en el pedido.
- `pago`: dice fecha, importe y últimas cifras de la tarjeta, y coinciden.

## El guion

Necesita en el entorno, nunca en la línea de órdenes: `SUPABASE_URL`,
`SUPABASE_SERVICE_ROLE_KEY`, `POLAR_ENVIRONMENT`, `POLAR_PRODUCT_MAP` y
`POLAR_ACCESS_TOKEN`. Con `--allow-net` se limita a los dos servidores del
entorno elegido. Desde `supabase/functions`:

```sh
deno run --frozen --config deno.json --allow-env \
  --allow-net=<proyecto>.supabase.co,sandbox-api.polar.sh \
  scripts/assign-unclaimed-purchase.ts --environment sandbox
```

1. Sin más datos, lista lo pendiente con la referencia que lleva el correo.
2. Con `--purchase <id> --account <uuid> --proofs cuenta,compra,pago`, enseña lo
   que dice Polar y si se puede asignar. No escribe.
3. Lo mismo con `--actor <alias> --apply`: asigna y aplica el pago en el acto.

Salida 0: bien. 1: no se ha asignado, y dice por qué. 2: asignada pero sin
aplicar todo; se repite la misma orden y, si sigue igual, se cancela y devuelve
a mano. La asignación **no se puede mover** después a otra cuenta.

Una devolución, aunque sea parcial, retira el acceso (#1622): el guion avisa.
No se admiten pedidos creados a mano en Polar sin `checkout_id`.

## Pruebas

```sh
python -X utf8 supabase/tests/run-unclaimed-purchases-local.py \
  --pg-bin <PostgreSQL 17>/bin --base produccion --deno-bin <deno> --output <carpeta>
```

`--base completa` hace lo mismo sobre toda la cadena de migraciones.
