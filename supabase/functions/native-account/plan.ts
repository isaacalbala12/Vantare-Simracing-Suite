// Qué plan tiene la cuenta. Todo sale de nuestra base; de Polar, solo el precio.
import { loadCredentialAccount } from "../_shared/license-credential.ts";
import {
  type BillingEnvironment,
  loadPolarProductMap,
  type PolarProductMap,
} from "../_shared/mapping.ts";
import {
  type PolarClientDeps,
  polarSubscriptionRequest,
} from "../_shared/polar.ts";
import { getSupabaseAdmin } from "../_shared/supabase-admin.ts";

export type Plan = {
  kind: "free" | "tester" | "pro" | "proPlus" | "founders";
  interval: "month" | "year" | null;
  paidUntil: string | null;
  renews: boolean;
  amountCents: number | null;
  currency: string | null;
};

export type PlanRows = {
  grants: { capability: string; valid_until: string | null }[];
  roles: { role: string; expires_at: string | null }[];
  subscriptions: {
    provider_subscription_id: string;
    provider_product_id: string | null;
    status: string;
    current_period_end: string | null;
    cancel_at_period_end: boolean | null;
  }[];
};

export async function loadPlanRows(
  accountId: string,
  environment: BillingEnvironment,
  admin = getSupabaseAdmin(),
): Promise<PlanRows> {
  // Las mismas concesiones que firma la licencia: el equipo no importa aquí.
  const account = await loadCredentialAccount(
    admin,
    accountId,
    "",
    environment,
  );
  const { data, error } = await admin.from("billing_subscriptions").select(
    "provider_subscription_id,provider_product_id,status,current_period_end,cancel_at_period_end",
  ).eq("user_id", accountId).eq("environment", environment).eq(
    "provider",
    "polar",
  );
  if (error) throw error;
  return {
    grants: account.grants,
    roles: account.operationalAssignments ?? [],
    subscriptions: data ?? [],
  };
}

function iso(value: string | null): string | null {
  const time = value === null ? NaN : Date.parse(value);
  return Number.isFinite(time) ? new Date(time).toISOString() : null;
}

/** El precio de Polar es un extra: si no responde, va a null y nada más. */
async function price(
  id: string,
  environment: BillingEnvironment,
  polar?: PolarClientDeps,
): Promise<{ amountCents: number | null; currency: string | null }> {
  try {
    const value = await polarSubscriptionRequest(
      "GET",
      `/subscriptions/${encodeURIComponent(id)}`,
      undefined,
      environment,
      { timeoutMs: 3000, ...polar },
    );
    if (
      value.id === id && Number.isSafeInteger(value.amount) &&
      typeof value.currency === "string"
    ) {
      return {
        amountCents: value.amount as number,
        currency: value.currency,
      };
    }
  } catch { /* La página no se cae por el pago. */ }
  return { amountCents: null, currency: null };
}

export async function accountPlan(
  rows: PlanRows,
  input: {
    environment: BillingEnvironment;
    now: Date;
    productMap?: PolarProductMap;
    polar?: PolarClientDeps;
  },
): Promise<Plan> {
  const current = (until: string | null) =>
    until === null || Date.parse(until) > input.now.getTime();
  const grants = rows.grants.filter((grant) => current(grant.valid_until));
  const has = (capability: string) =>
    grants.some((grant) => grant.capability === capability);
  const none = {
    interval: null,
    paidUntil: null,
    renews: false,
    amountCents: null,
    currency: null,
  };

  if (has("vantare.plan.founders")) return { kind: "founders", ...none };

  // La compra de lanzamiento (ya cerrada) es de pago único: se muestra como Pro.
  if (has("vantare.plan.pro") || has("vantare.edition.launch_v1")) {
    const map = input.productMap ??
      (() => {
        const loaded = loadPolarProductMap();
        return loaded.ok ? loaded.map : undefined;
      })();
    const subscription = rows.subscriptions.filter((row) =>
      ["active", "trialing", "past_due"].includes(row.status) ||
      (row.cancel_at_period_end === true && row.current_period_end !== null &&
        current(row.current_period_end))
    ).sort((a, b) =>
      Date.parse(b.current_period_end ?? "") -
      Date.parse(a.current_period_end ?? "")
    )[0];
    const key = subscription?.provider_product_id
      ? map?.product_id_to_checkout_key[subscription.provider_product_id]
      : undefined;
    // Sin catálogo, Pro Plus se reconoce por el canal que solo él concede.
    const plus = key
      ? key.startsWith("pro_plus")
      : has("vantare.plan.pro") && has("vantare.channel.nightly");
    const kind = plus ? "proPlus" : "pro";
    if (!subscription) {
      const until = grants.filter((grant) =>
        grant.capability === "vantare.plan.pro"
      ).map((grant) =>
        grant.valid_until
      );
      return {
        kind,
        ...none,
        paidUntil: until.includes(null)
          ? null
          : iso(until.sort().at(-1) ?? null),
      };
    }
    return {
      kind,
      interval: key?.endsWith("_annual")
        ? "year"
        : key?.endsWith("_monthly")
        ? "month"
        : null,
      paidUntil: iso(subscription.current_period_end),
      renews: subscription.cancel_at_period_end !== true &&
        subscription.status !== "canceled",
      ...await price(
        subscription.provider_subscription_id,
        input.environment,
        input.polar,
      ),
    };
  }

  const tester = rows.roles.some((row) => current(row.expires_at));
  return { kind: tester ? "tester" : "free", ...none };
}
