import type { SupabaseClient } from "https://esm.sh/@supabase/supabase-js@2.45.0";
import type { BillingEnvironment } from "./mapping.ts";

type Row = Record<string, unknown>;

function text(value: unknown): string | null {
  return typeof value === "string" && value.trim() ? value.trim() : null;
}
function nested(value: unknown): Row {
  return value && typeof value === "object" && !Array.isArray(value)
    ? value as Row
    : {};
}

/** Los pagos abiertos desde Vantare llevan siempre metadata.user_id y tienen su
 * propio circuito. No prueba de quién es la compra: solo decide quién avisa. */
export function isDirectPurchase(data: Row): boolean {
  return text(nested(data.metadata).user_id) === null;
}

/** Compra directa que no es de ninguna cuenta. Tiene su propia devolución y no
 * entra en la cola de compensaciones. */
export async function isUnclaimedPurchase(
  supabase: Pick<SupabaseClient, "from">,
  environment: BillingEnvironment,
  order: Row,
): Promise<boolean> {
  const checkoutId = text(order.checkout_id);
  if (!checkoutId || !isDirectPurchase(order)) return false;
  const { data, error } = await supabase.from("billing_checkout_bindings")
    .select("user_id").eq("environment", environment).eq(
      "provider_checkout_id",
      checkoutId,
    ).maybeSingle();
  if (error) throw new Error("checkout_binding_unavailable");
  return !data;
}

/** Apunta un pedido o suscripción sin cuenta. Nunca lleva correo ni nombre. */
export async function noteUnclaimedPurchase(
  supabase: Pick<SupabaseClient, "rpc">,
  environment: BillingEnvironment,
  event: { type: string; data: Row },
  now: Date,
): Promise<void> {
  const { type, data } = event;
  const order = type === "order.paid" || type === "order.refunded";
  const id = text(data.id);
  if (
    !id || !(order || type.startsWith("subscription.")) ||
    !isDirectPurchase(data)
  ) return;
  const amount = (value: unknown) =>
    Number.isSafeInteger(value) && Number(value) >= 0 ? Number(value) : null;
  const net = amount(data.net_amount);
  const currency = text(data.currency)?.toLowerCase() ?? "";
  const modified = Date.parse(
    text(data.modified_at) ?? text(data.updated_at) ?? text(data.created_at) ??
      "",
  );
  const { error } = await supabase.rpc("billing_note_unclaimed_purchase", {
    p_environment: environment,
    p_resource_type: order ? "order" : "subscription",
    p_resource_id: id,
    p_purchase_id: (order ? text(data.subscription_id) : null) ?? id,
    p_checkout_id: text(data.checkout_id),
    p_customer_id: text(data.customer_id) ?? text(nested(data.customer).id),
    p_product_id: text(data.product_id) ?? text(nested(data.product).id),
    p_net_amount: order ? net : null,
    p_total_amount: order ? amount(data.total_amount) : null,
    p_currency: /^[a-z]{3}$/.test(currency) ? currency : null,
    p_needs_action: order
      ? data.status !== "refunded" && net !== 0
      : type !== "subscription.revoked" &&
        !["canceled", "incomplete", "incomplete_expired"].includes(
          String(data.status),
        ),
    p_modified_at: (Number.isFinite(modified) ? new Date(modified) : now)
      .toISOString(),
  });
  if (error) {
    throw Object.assign(new Error("unclaimed_purchase_not_recorded"), {
      code: "unclaimed_purchase_not_recorded",
    });
  }
}
