# native-account

La cuenta del Hub. `POST`, `application/json`, `Authorization: Bearer <token OAuth
nativo>`, `Cache-Control: no-store`. El usuario sale del token. Todas las
respuestas llevan `version: 1`.

## `{"action":"get"}`

```json
{
  "version": 1,
  "email": "piloto@example.invalid",
  "name": "Piloto",
  "signIn": { "google": true, "discord": false, "password": true },
  "plan": {
    "kind": "free|tester|pro|proPlus|founders",
    "interval": "month|year|null",
    "paidUntil": "ISO 8601 | null",
    "renews": true,
    "amountCents": 599,
    "currency": "eur"
  }
}
```

`name` es el de Clerk, solo como respaldo: nombre y foto son los del perfil de
piloto. Si Polar no responde, `amountCents` y `currency` van a `null` y el resto
llega igual. La compra de lanzamiento (pago único, ya cerrada) se ve como `pro`
sin intervalo ni fecha.

## `{"action":"delete","confirmEmail":"…"}`

`{ "version": 1, "deleted": true }`. Repetirlo termina un borrado a medias.
Orden: comprobar, marca duradera, cancelar el cobro en Polar, borrar archivos y,
lo último, el usuario de Clerk.

## Errores: `{ "version": 1, "code": "…" }`

| Estado | `code` | Qué contar |
|---|---|---|
| 400 / 405 / 413 | `invalid_request`, `method_not_allowed`, `request_too_large` | fallo del Hub |
| 401 | `unauthorized` | sesión caducada. **Tras pedir el borrado significa que ya no hay usuario** |
| 403 | `forbidden` | cuenta bloqueada |
| 409 | `account_deleted` | (`get`) borrado sin terminar: ofrecer terminarlo |
| 409 | `account_protected` | la cuenta del dueño no se borra |
| 409 | `checkout_pending` | hay un pago a medias: probar más tarde |
| 422 | `confirmation_mismatch` | el correo no coincide |
| 429 | `rate_limited` | diez intentos de borrado en diez minutos |
| 503 | `deletion_incomplete` | empezado y sin terminar: volver a pedirlo |
| 503 | `bridge_unavailable` | no se ha podido; no se ha borrado nada |

## Cambio de equipo

`rest/v1/rpc/reset_active_device` sigue igual, y cuando ya se usó en 24 h
responde `hint: "device_reset_cooldown"` y `details: "<ISO desde cuándo>"`.
