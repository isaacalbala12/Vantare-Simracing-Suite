import type { SupabaseClient } from "https://esm.sh/@supabase/supabase-js@2.45.0";
import { foundersPaymentAllowed } from "../_shared/founders.ts";
import {
  type BillingEnvironment,
  type PolarProductMap,
  resolveCheckoutKeyByProductId,
} from "../_shared/mapping.ts";
import { polarServerBaseUrl } from "../_shared/polar.ts";
import { isUuid } from "../_shared/request.ts";
import { missingProofs } from "../_shared/unclaimed-purchase-proofs.ts";
import { isDirectPurchase } from "../_shared/unclaimed-purchases.ts";
import { parseDisputeSnapshot } from "../billing-webhook/disputes.ts";
import {
  validFoundersPrice,
  type WebhookProcessorDeps,
} from "../billing-webhook/process.ts";
import { orderOrganization } from "./checkout-compensation.ts";
import { reconcilePage, type Resource } from "./worker.ts";

type Json = Record<string, unknown>;

/** Solo lee de Polar: este circuito no cobra, no devuelve y no cancela. */
export type PolarReader = {
  /** null si Polar no lo conoce. */
  get(path: string): Promise<Json | null>;
  list(path: string, query: Record<string, string>): Promise<Json[]>;
};

export function createPolarReader(
  environment: BillingEnvironment,
  token: string,
  fetchFn: typeof fetch = fetch,
): PolarReader {
  if (!token.trim()) throw new Error("polar_not_configured");
  const base = polarServerBaseUrl(environment);
  const read = async (path: string): Promise<Json | null> => {
    const response = await fetchFn(base + path, {
      headers: {
        Authorization: `Bearer ${token}`,
        Accept: "application/json",
        "Polar-Version": "2026-10",
      },
      redirect: "error",
      signal: AbortSignal.timeout(15000),
    });
    if (response.status === 404) {
      await response.body?.cancel();
      return null;
    }
    if (!response.ok) throw new Error(`polar_http_${response.status}`);
    return await response.json();
  };
  return {
    get: read,
    async list(path, query) {
      const items: Json[] = [];
      for (let page = 1; page <= 50; page++) {
        const params = new URLSearchParams({
          ...query,
          limit: "100",
          page: String(page),
        });
        const body = await read(`${path}?${params}`);
        const last = (body?.pagination as Json | undefined)?.max_page;
        if (!Array.isArray(body?.items) || !Number.isSafeInteger(last)) {
          throw new Error("invalid_polar_page");
        }
        items.push(...body.items as Json[]);
        if (page >= Number(last)) return items;
      }
      throw new Error("polar_pagination_limit");
    },
  };
}

export type Purchase = {
  purchase_id: string;
  order_ids: string[] | null;
  subscription_id: string | null;
  checkout_ids: string[] | null;
  customer_ids: string[] | null;
  net_amount: number | null;
  currency: string | null;
  first_seen_at: string;
  needs_action: boolean;
  assigned_at: string | null;
  notice_id: string | null;
};

export async function listUnclaimedPurchases(
  supabase: SupabaseClient,
  environment: BillingEnvironment,
  purchaseId: string | null = null,
): Promise<Purchase[]> {
  const { data, error } = await supabase.rpc(
    "billing_list_unclaimed_purchases",
    { p_environment: environment, p_purchase_id: purchaseId },
  );
  if (error || !Array.isArray(data)) {
    throw new Error("unclaimed_purchases_unavailable");
  }
  return data as Purchase[];
}

/** La referencia que lleva el correo de aviso, para casarlo con la compra. */
export async function noticeReference(
  environment: BillingEnvironment,
  noticeId: string,
): Promise<string> {
  const digest = await crypto.subtle.digest(
    "SHA-256",
    new TextEncoder().encode(
      `${environment}:${noticeId}:compra_sin_cuenta:0`,
    ),
  );
  return Array.from(
    new Uint8Array(digest),
    (byte) => byte.toString(16).padStart(2, "0"),
  ).join("");
}

export type ClaimDeps = {
  supabase: SupabaseClient;
  polar: PolarReader;
  map: PolarProductMap;
  processDeps?: Partial<WebhookProcessorDeps>;
  foundersAllowed?: typeof foundersPaymentAllowed;
};
export type Claim = {
  purchaseId: string;
  accountId: string;
  proofs: string[];
};
/** Lo que hay en Polar de una compra, ya comprobado. Sin datos del comprador. */
export type ClaimReview = {
  /** Vacío: se puede asignar. */
  problems: string[];
  alreadyAssigned: boolean;
  emailVerified: boolean;
  /** Cualquier devolución, también parcial, retira el acceso (#1622). */
  refunded: boolean;
  product: string | null;
  pages: [Resource, Json[]][];
};

const cents = (value: unknown): number =>
  Number.isSafeInteger(value) ? Number(value) : 0;

/** Mira y no escribe. */
export async function reviewClaim(
  deps: ClaimDeps,
  claim: Claim,
): Promise<ClaimReview> {
  const { supabase, polar, map } = deps;
  const environment = map.environment;
  const problems: string[] = [];
  const review = (extra: Partial<ClaimReview> = {}): ClaimReview => ({
    problems,
    alreadyAssigned: false,
    emailVerified: false,
    refunded: false,
    product: null,
    pages: [],
    ...extra,
  });
  if (!isUuid(claim.accountId) || !isUuid(claim.purchaseId)) {
    problems.push("identificador_no_valido");
    return review();
  }
  const missing = missingProofs(claim.proofs);
  if (missing.length) problems.push(...missing.map((m) => `falta_prueba_${m}`));

  const [purchase] = await listUnclaimedPurchases(
    supabase,
    environment,
    claim.purchaseId,
  );
  if (!purchase) {
    problems.push("compra_desconocida");
    return review();
  }
  const checkoutId = purchase.checkout_ids?.[0] ?? null;
  const customerId = purchase.customer_ids?.[0] ?? null;
  if (
    !checkoutId || purchase.checkout_ids?.length !== 1 || !customerId ||
    purchase.customer_ids?.length !== 1
  ) {
    problems.push("compra_sin_checkout_o_contradictoria");
    return review();
  }

  // La base solo guarda correos verificados por el proveedor de acceso.
  const profile = await supabase.from("profiles").select("email").eq(
    "id",
    claim.accountId,
  ).maybeSingle();
  const binding = await supabase.from("billing_checkout_bindings").select(
    "user_id",
  ).eq("environment", environment).eq("provider_checkout_id", checkoutId)
    .maybeSingle();
  if (profile.error || binding.error) throw new Error("account_unavailable");
  const emailVerified = Boolean(profile.data?.email);
  const alreadyAssigned = binding.data?.user_id === claim.accountId;
  if (!emailVerified) problems.push("cuenta_sin_correo_verificado");
  if (binding.data && !alreadyAssigned) problems.push("compra_de_otra_cuenta");

  const subscription = purchase.subscription_id
    ? await polar.get(
      `/subscriptions/${encodeURIComponent(purchase.subscription_id)}`,
    )
    : null;
  const scope = { organization_id: map.organization_id };
  const orders = (await polar.list("/orders/", {
    ...scope,
    customer_id: customerId,
  })).filter((order) =>
    purchase.subscription_id
      ? order.subscription_id === purchase.subscription_id
      : order.id === claim.purchaseId
  );
  const main = subscription ?? orders[0];
  if (!main || (purchase.subscription_id && !subscription)) {
    problems.push("polar_no_tiene_la_compra");
    return review({ emailVerified, alreadyAssigned });
  }
  const refunds: Json[] = [];
  for (const order of orders) {
    refunds.push(
      ...(await polar.list("/refunds/", {
        ...scope,
        order_id: String(order.id),
      })).filter((refund) => refund.order_id === order.id),
    );
  }
  const disputes = (await polar.list("/disputes/", scope)).filter((dispute) =>
    orders.some((order) => order.id === dispute.order_id)
  );

  const customerOf = (row: Json) =>
    row.customer_id ?? (row.customer as Json | undefined)?.id;
  if (
    [main, ...orders].some((row) =>
      orderOrganization(row) !== map.organization_id ||
      customerOf(row) !== customerId || !isDirectPurchase(row) ||
      // Las renovaciones no llevan checkout_id.
      (row.checkout_id ?? checkoutId) !== checkoutId
    ) || main.checkout_id !== checkoutId
  ) problems.push("polar_no_coincide_con_lo_apuntado");

  const resolved = resolveCheckoutKeyByProductId(
    map,
    String(main.product_id ?? (main.product as Json | undefined)?.id),
  );
  const paid = orders.filter((order) =>
    order.paid === true && cents(order.net_amount) > 0
  );
  const pages: [Resource, Json[]][] = [
    ["orders", paid],
    ["subscriptions", subscription ? [subscription] : []],
    ["refunds", refunds],
    ["disputes", disputes],
  ];
  const result = review({
    emailVerified,
    alreadyAssigned,
    refunded: orders.some((order) => cents(order.refunded_amount) > 0) ||
      refunds.some((refund) =>
        refund.status === "pending" || refund.status === "succeeded"
      ),
    product: resolved.ok ? resolved.key : null,
    pages,
  });
  if (!resolved.ok) problems.push("producto_desconocido");
  // Ya asignada: lo que queda es volver a pasar lo que diga Polar, tal cual.
  if (alreadyAssigned || !resolved.ok) return result;

  if (
    (resolved.config.billing_type === "subscription") !== Boolean(subscription)
  ) problems.push("tipo_de_producto_no_coincide");
  if (
    disputes.some((dispute) => parseDisputeSnapshot(dispute)?.blocked !== false)
  ) {
    problems.push("disputa_abierta");
  }
  if (paid.some((order) => order.status === "refunded")) {
    problems.push("ya_devuelta");
  }
  if (subscription) {
    const trialing = subscription.status === "trialing";
    if (
      !trialing && !["active", "past_due"].includes(String(subscription.status))
    ) {
      problems.push("suscripcion_terminada");
    }
    if (trialing && !resolved.config.trial.enabled) {
      problems.push("prueba_no_configurada");
    }
    if (!trialing && !paid.length) problems.push("sin_cobro_confirmado");
  } else if (!paid.length) problems.push("sin_cobro_confirmado");

  const policy = await supabase.rpc("billing_purchase_policy", {
    p_user_id: claim.accountId,
    p_environment: environment,
    p_checkout_key: resolved.key,
  });
  if (policy.error || !policy.data) throw new Error("policy_unavailable");
  const reason = (policy.data as Json).reason;
  // Que hoy esté cerrada la venta no quita el derecho a lo pagado con ella
  // abierta; eso lo mira la comprobación siguiente.
  if (reason !== null && reason !== "founders_sale_closed") {
    problems.push(`no_puede_tener_este_producto_${reason}`);
  }
  if (resolved.key === "founders" && paid.length) {
    const paidAt = String(paid[0].paid_at ?? paid[0].created_at);
    if (
      !validFoundersPrice(paid[0], resolved.config) ||
      !await (deps.foundersAllowed ?? foundersPaymentAllowed)(
        paidAt,
        environment,
      )
    ) problems.push("pago_founders_no_valido");
  }
  return result;
}

export type ClaimResult = {
  outcome: string;
  /** Todo lo de Polar aplicado. Si no, hay que mirar la compra a mano. */
  complete: boolean;
};

export async function assignClaim(
  deps: ClaimDeps,
  claim: Claim,
  actor: string,
): Promise<ClaimResult> {
  // Se vuelve a mirar todo justo antes de escribir.
  const review = await reviewClaim(deps, claim);
  if (review.problems.length || !review.product) {
    return { outcome: "rechazada", complete: false };
  }
  const environment = deps.map.environment;
  const { data, error } = await deps.supabase.rpc(
    "billing_assign_unclaimed_purchase",
    {
      p_environment: environment,
      p_purchase_id: claim.purchaseId,
      p_account: claim.accountId,
      p_checkout_key: review.product,
      p_actor: actor,
      p_proofs: claim.proofs,
    },
  );
  if (error || typeof data !== "string") throw new Error("assignment_failed");
  if (data !== "assigned" && data !== "already_assigned") {
    return { outcome: data, complete: false };
  }
  // Como haría la conciliación en su próxima vuelta, pero ahora.
  let complete = true;
  for (const [resource, items] of review.pages) {
    if (!items.length) continue;
    const page = await reconcilePage({
      cursor: { resource, page: 1 },
      page: { items, maxPage: 1 },
      environment,
      supabase: deps.supabase,
      processDeps: deps.processDeps,
    });
    if (page.failed.length || page.quarantined) complete = false;
  }
  return { outcome: data, complete };
}
