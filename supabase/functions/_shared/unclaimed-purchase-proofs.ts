// La regla de identidad para dar a una cuenta una compra hecha sin ella, en un
// único sitio (#1506, decidida el 27-dic-2026): hacen falta todas. Si falta una
// no se asigna, y el dueño devuelve el dinero a mano en Polar.
export const REQUIRED_PROOFS = {
  cuenta: "Ha entrado en Vantare con esa cuenta y su correo está verificado.",
  compra:
    "Ha devuelto, desde el correo de su cuenta, el código enviado al correo que figura en el pedido de Polar.",
  pago:
    "Ha dicho la fecha, el importe y las últimas cifras de la tarjeta, y coinciden con Polar.",
} as const;

export function missingProofs(confirmed: readonly string[]): string[] {
  return Object.keys(REQUIRED_PROOFS).filter((proof) =>
    !confirmed.includes(proof)
  );
}
