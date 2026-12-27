import type { SupabaseClient } from "https://esm.sh/@supabase/supabase-js@2.45.0";
import {
  type BillingEnvironment,
  type PolarProductMap,
  resolveCheckoutKeyByProductId,
} from "../_shared/mapping.ts";
import { isUuid } from "../_shared/request.ts";
import { isDirectPurchase } from "../_shared/unclaimed-purchases.ts";
import {
  cents,
  errorCode,
  orderOrganization,
  type PolarRefundClient,
  refundUnlicensedCheckout,
} from "./checkout-compensation.ts";
import type { PolarReader } from "./polar-reader.ts";

type Json = Record<string, unknown>;

export type UnclaimedRefundJob = {
  environment: BillingEnvironment;
  purchase_id: string;
  reason: string;
  attempt_count: number;
  cutoff_at: string;
  is_subscription: boolean;
  /** Los cobros que ya conocemos. */
  order_ids: string[];
};
export type UnclaimedRefundDeps = {
  supabase: Pick<SupabaseClient, "rpc">;
  reader: PolarReader;
  polar: PolarRefundClient;
  map: PolarProductMap;
};
type Outcome =
  | { outcome: "refunded" | "pending" }
  | { outcome: "owner"; code: string };

/** La base ya no deja seguir: apagado, turno perdido o compra ya con cuenta. */
class Stopped extends Error {}

async function call(
  supabase: Pick<SupabaseClient, "rpc">,
  name: string,
  args: Json,
): Promise<unknown> {
  const { data, error } = await supabase.rpc(name, args);
  if (error) throw new Error("unclaimed_refund_database_unavailable");
  return data;
}

/** Por qué esta compra no se devuelve sola, o null. */
function ownerReason(
  job: UnclaimedRefundJob,
  map: PolarProductMap,
  purchase: Json,
  orders: Json[],
): string | null {
  if (
    [purchase, ...orders].some((row) =>
      orderOrganization(row) !== map.organization_id || !isDirectPurchase(row)
    )
  ) return "compra_sin_cuenta_no_coincide";
  if (!purchase.checkout_id) return "compra_sin_cuenta_sin_checkout";
  if (!resolveCheckoutKeyByProductId(map, String(purchase.product_id)).ok) {
    return "compra_sin_cuenta_fuera_de_catalogo";
  }
  const bought = Date.parse(String(purchase.created_at));
  const cutoff = Date.parse(job.cutoff_at);
  // Sin fecha legible no se puede saber si es anterior: no se devuelve.
  if (!(bought >= cutoff)) return "compra_sin_cuenta_anterior_al_corte";
  return null;
}

/** Una vuelta sobre una compra. Lee siempre antes de escribir, así que se puede
 * repetir tras cualquier corte sin devolver dos veces. */
export async function settleUnclaimedPurchase(
  job: UnclaimedRefundJob,
  { reader, polar, map }: Omit<UnclaimedRefundDeps, "supabase">,
  confirm: () => Promise<boolean>,
): Promise<Outcome> {
  const id = encodeURIComponent(job.purchase_id);
  const purchase = await reader.get(
    job.is_subscription ? `/subscriptions/${id}` : `/orders/${id}`,
  );
  if (!purchase || purchase.id !== job.purchase_id) {
    throw new Error("polar_purchase_not_found");
  }
  const scope = { organization_id: map.organization_id };
  const orders = job.is_subscription
    ? (await reader.list("/orders/", {
      ...scope,
      customer_id: String(purchase.customer_id),
    })).filter((order) => order.subscription_id === purchase.id)
    : [purchase];
  // Con una lista incompleta se cancelaría sin devolver lo que falta.
  if (job.order_ids.some((id) => !orders.some((order) => order.id === id))) {
    throw new Error("polar_orders_incomplete");
  }
  const code = ownerReason(job, map, purchase, orders);
  if (code) return { outcome: "owner", code };

  const charged = orders.filter((order) =>
    order.paid === true && cents(order.net_amount) > 0
  );
  const owed = charged.filter((order) =>
    cents(order.refunded_amount) < cents(order.net_amount)
  );
  // Con una disputa por medio el banco puede haber devuelto ya el dinero.
  if (
    owed.length &&
    (await reader.list("/disputes/", scope)).some((dispute) =>
      dispute.status !== "won" &&
      owed.some((order) => order.id === dispute.order_id)
    )
  ) return { outcome: "owner", code: "compra_sin_cuenta_en_disputa" };

  const allowed = async () => {
    if (!await confirm()) throw new Stopped();
  };
  let settled = true;
  let failure: unknown = null;
  for (const order of charged) {
    try {
      const result = await refundUnlicensedCheckout({
        environment: job.environment,
        order_id: String(order.id),
        // Las renovaciones no llevan checkout_id.
        checkout_id: order.checkout_id as string,
        organization_id: map.organization_id,
        product_id: String(order.product_id),
        subscription_id: (order.subscription_id ?? null) as string | null,
        net_amount: cents(order.net_amount),
        currency: String(order.currency),
        attempt_count: job.attempt_count,
        // Comprobado en Polar sandbox: se pide el neto y Polar suma el impuesto.
        refund_amount_basis: "net",
        reason: job.reason,
      }, {
        ...polar,
        create: async (refund, amount) => {
          await allowed();
          return await polar.create(refund, amount);
        },
        revoke: () => Promise.resolve(), // Se cancela una vez, más abajo.
      });
      if (result.outcome !== "refunded") settled = false;
    } catch (error) {
      if (error instanceof Stopped) throw error;
      failure ??= error;
    }
  }
  // Aunque una devolución falle, se corta la suscripción: que no cobre más.
  if (job.is_subscription && purchase.status !== "canceled") {
    await allowed();
    await polar.revoke({
      environment: job.environment,
      order_id: "",
      checkout_id: String(purchase.checkout_id),
      organization_id: map.organization_id,
      product_id: String(purchase.product_id),
      subscription_id: job.purchase_id,
      net_amount: 0,
      currency: "",
      attempt_count: job.attempt_count,
      refund_amount_basis: "net",
    });
    settled = false; // Lo confirma la próxima lectura.
  }
  if (failure) throw failure;
  // Un cobro a medio hacer podría entrar después: se espera a ver en qué queda.
  if (
    orders.some((order) => order.paid !== true && order.status === "pending")
  ) settled = false;
  return { outcome: settled ? "refunded" : "pending" };
}

/** Devuelve y cancela las compras sin cuenta que toquen en esta vuelta. */
export async function runUnclaimedRefunds(
  deps: UnclaimedRefundDeps,
  now: () => number = Date.now,
): Promise<void> {
  const environment = deps.map.environment;
  const started = now();
  // Pocas por vuelta: la conciliación tiene que caber en la misma llamada.
  for (let i = 0; i < 3 && now() - started < 15000; i++) {
    const token = crypto.randomUUID();
    const job = await call(deps.supabase, "billing_claim_unclaimed_refund", {
      p_environment: environment,
      p_token: token,
    }) as UnclaimedRefundJob | null;
    if (!job) return;
    if (
      !isUuid(job.purchase_id) || !job.cutoff_at ||
      !Array.isArray(job.order_ids)
    ) {
      throw new Error("invalid_unclaimed_refund_job");
    }
    const scope = {
      p_environment: environment,
      p_purchase_id: job.purchase_id,
      p_token: token,
    };
    let outcome: string;
    let code: string | null = null;
    try {
      const result = await settleUnclaimedPurchase(
        job,
        deps,
        async () =>
          await call(
            deps.supabase,
            "billing_confirm_unclaimed_refund",
            scope,
          ) === true,
      );
      outcome = result.outcome;
      if (result.outcome === "owner") code = result.code;
    } catch (error) {
      if (error instanceof Stopped) continue;
      outcome = "retry";
      code = errorCode(error);
    }
    // Si se pierde este apunte, la próxima vuelta vuelve a leer y no repite.
    await call(deps.supabase, "billing_finish_unclaimed_refund", {
      ...scope,
      p_outcome: outcome,
      p_code: code,
    });
  }
}
