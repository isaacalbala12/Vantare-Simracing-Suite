// Borrado de una cuenta: lo común a native-admin, native-account y el aviso de
// Clerk. El orden no cambia: marca duradera, cobro, y solo después lo demás.
import {
  type effectAudit,
  effectAudit as audited,
  EffectFailure,
} from "./effects.ts";
import type { BillingEnvironment } from "./mapping.ts";
import {
  type NativeAuthDeps,
  nativeConfig,
  NativeError,
} from "./native-auth.ts";
import {
  getPolarCustomerStateByExternalId,
  type polarAdminRequest,
  type PolarClientDeps,
  PolarClientError,
  polarSubscriptionRequest,
  readPolarCheckoutStatus,
} from "./polar.ts";
import { getSupabaseAdmin } from "./supabase-admin.ts";

type Audit = ReturnType<typeof effectAudit>;
type Value = Record<string, unknown>;

export async function cancelSubscriptions(
  subscriptions: unknown,
  environment: BillingEnvironment,
  polar: PolarClientDeps | undefined,
  audit: Audit,
  action: "set_blocked" | "delete_account",
  request: typeof polarAdminRequest,
  log: string,
): Promise<void> {
  if (
    !Array.isArray(subscriptions) ||
    !subscriptions.every((id) => typeof id === "string")
  ) {
    throw new NativeError(503, "bridge_unavailable");
  }
  for (const id of subscriptions) {
    const path = `/subscriptions/${encodeURIComponent(id)}`;
    let subscription: Value;
    try {
      subscription = await request(
        "GET",
        path,
        undefined,
        environment,
        polar,
      );
    } catch (error) {
      if (
        error instanceof PolarClientError && error.details.polar_status === 404
      ) {
        // No subscription identity in logs; a missing resource is already gone.
        console.info(
          JSON.stringify({
            event: `${log}_subscription_missing`,
            environment,
          }),
        );
        continue;
      }
      throw error;
    }
    if (subscription.id !== id) {
      throw new NativeError(503, "account_change_incomplete");
    }
    if (subscription.status === "canceled") continue;
    await audit(action, "polar_cancel", id, async () => {
      let canceled: Value;
      let providerStatus: number | undefined;
      try {
        canceled = await request(
          "DELETE",
          path,
          undefined,
          environment,
          {
            ...polar,
            fetchFn: async (input, init) => {
              const response = await (polar?.fetchFn ?? fetch)(input, init);
              providerStatus = response.status;
              return response;
            },
          },
        );
      } catch (error) {
        if (
          error instanceof PolarClientError &&
          error.details.polar_status !== undefined
        ) throw new EffectFailure(error.details.polar_status);
        throw error;
      }
      if (canceled.id !== id || canceled.status !== "canceled") {
        throw new NativeError(503, "account_change_incomplete");
      }
      return providerStatus;
    });
  }
}

/** Cancela lo que consta en nuestra base y lo que Polar tiene activo. */
export async function cancelAccountBilling(input: {
  accountId: string;
  known: string[];
  environment: BillingEnvironment;
  polar: PolarClientDeps | undefined;
  request: typeof polarAdminRequest;
  audit: Audit;
  log: string;
}): Promise<void> {
  let remote: string[] = [];
  try {
    // Checkout binds external_customer_id to our UUID. Read Polar too:
    // a completed purchase may not have delivered its webhook yet.
    const state = await getPolarCustomerStateByExternalId(
      input.accountId,
      input.environment,
      input.polar,
    );
    if (state.externalId !== input.accountId) {
      throw new NativeError(503, "account_change_incomplete");
    }
    remote = state.activeSubscriptions.map((subscription) => subscription.id);
  } catch (error) {
    if (
      !(error instanceof PolarClientError &&
        error.code === "polar_customer_not_found")
    ) throw error;
    console.info(
      JSON.stringify({
        event: `${input.log}_customer_missing`,
        environment: input.environment,
      }),
    );
  }
  await cancelSubscriptions(
    [...new Set([...input.known, ...remote])],
    input.environment,
    input.polar,
    input.audit,
    "delete_account",
    input.request,
    input.log,
  );
}

export async function deleteClerkUser(
  subject: string,
  deps: NativeAuthDeps,
): Promise<number> {
  const response = await (deps.fetch ?? fetch)(
    `https://api.clerk.com/v1/users/${encodeURIComponent(subject)}`,
    {
      method: "DELETE",
      headers: { Authorization: `Bearer ${nativeConfig(deps).secretKey}` },
      redirect: "error",
      signal: AbortSignal.timeout(4000),
    },
  );
  // 404 is safe only AFTER our durable, email-confirmed deletion request.
  if (!response.ok && response.status !== 404) {
    throw new EffectFailure(response.status);
  }
  return response.status;
}

// --- Borrado sin administrador: la propia persona o la web de Clerk ---

export type DeletionState = {
  account_id: string;
  deleted_at: string | null;
  subscriptions: string[];
  checkouts: string[];
};
type Rpc = (
  name: string,
  args: Value,
) => PromiseLike<{ data: unknown; error: { message?: string } | null }>;

const refusals: Record<string, readonly [number, string]> = {
  account_protected: [409, "account_protected"],
  native_account_blocked: [403, "forbidden"],
  rate_limited: [429, "rate_limited"],
};

export function deletionStore(
  rpc: Rpc = (name, args) => getSupabaseAdmin().rpc(name, args),
) {
  return {
    async state(
      issuer: string,
      subject: string,
      environment: BillingEnvironment,
      mark: boolean,
    ): Promise<DeletionState> {
      const { data, error } = await rpc("native_account_deletion", {
        p_issuer: issuer,
        p_subject: subject,
        p_environment: environment,
        p_mark: mark,
      });
      if (error) {
        const known = refusals[error.message ?? ""];
        if (known) throw new NativeError(...known);
        throw new NativeError(503, "bridge_unavailable");
      }
      const value = data as DeletionState | null;
      if (
        !value || typeof value.account_id !== "string" ||
        !Array.isArray(value.subscriptions) ||
        !Array.isArray(value.checkouts) || (mark && !value.deleted_at)
      ) throw new NativeError(503, "bridge_unavailable");
      return value;
    },
    /** Anota cada efecto externo antes y después de intentarlo. */
    audit(issuer: string, subject: string, account: string): Audit {
      return audited(account, crypto.randomUUID(), async (_actor, event) => {
        const { data, error } = await rpc("native_account_deletion_note", {
          p_issuer: issuer,
          p_subject: subject,
          p_kind: event.effect,
          p_target_hash: event.target_hash,
          p_outcome: event.outcome,
          p_provider_status: event.provider_status ?? null,
        });
        return !error && data === true;
      }, account);
    },
  };
}
export type DeletionStore = ReturnType<typeof deletionStore>;

/** Una compra todavía pagable cobraría a una cuenta que ya no existe. */
export async function requireNoOpenCheckout(
  checkouts: string[],
  environment: BillingEnvironment,
  polar?: PolarClientDeps,
): Promise<void> {
  for (const id of checkouts) {
    const status = await readPolarCheckoutStatus(id, environment, polar);
    if (status === "open" || status === "confirmed") {
      throw new NativeError(409, "checkout_pending");
    }
  }
}

/** Con la marca ya puesta: cancela el cobro o falla. */
export async function cancelDeletedAccountBilling(input: {
  state: DeletionState;
  environment: BillingEnvironment;
  polar?: PolarClientDeps;
  audit: Audit;
}): Promise<void> {
  await requireNoOpenCheckout(
    input.state.checkouts,
    input.environment,
    input.polar,
  );
  await cancelAccountBilling({
    accountId: input.state.account_id,
    known: input.state.subscriptions,
    environment: input.environment,
    polar: input.polar,
    request: polarSubscriptionRequest,
    audit: input.audit,
    log: "account_deletion",
  });
}
