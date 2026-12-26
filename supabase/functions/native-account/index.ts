// La cuenta de quien pregunta: verla y eliminarla. La identidad sale siempre
// del token verificado; del cuerpo solo llegan la acción y el correo escrito.
import { cleanupDeletedObjects } from "../_shared/account-erasure.ts";
import {
  cancelDeletedAccountBilling,
  deleteClerkUser,
  type DeletionStore,
  deletionStore,
  requireNoOpenCheckout,
} from "../_shared/account-deletion.ts";
import type {
  BillingEnvironment,
  PolarProductMap,
} from "../_shared/mapping.ts";
import {
  type ClerkUser,
  type NativeAuthDeps,
  nativeBearer,
  NativeError,
  requireUnblocked,
  resolveNativeAccount,
  verifyNativeOAuth,
} from "../_shared/native-auth.ts";
import {
  type PolarClientDeps,
  requirePolarEnvironment,
} from "../_shared/polar.ts";
import { readJsonObject } from "../_shared/request.ts";
import { jsonResponse } from "../_shared/responses.ts";
import { accountPlan, loadPlanRows, type PlanRows } from "./plan.ts";

export type NativeAccountDeps = NativeAuthDeps & {
  environment?: BillingEnvironment;
  polar?: PolarClientDeps;
  productMap?: PolarProductMap;
  resolve?: (issuer: string, subject: string) => Promise<string>;
  planRows?: (
    accountId: string,
    environment: BillingEnvironment,
  ) => Promise<PlanRows>;
  store?: DeletionStore;
  cleanup?: (issuer: string, subject: string) => Promise<void>;
};

type ClerkProfile = ClerkUser & {
  password_enabled?: boolean;
  external_accounts?: {
    provider?: string;
    verification?: { status?: string } | null;
  }[];
};

function primaryEmail(user: ClerkUser): string | null {
  return user.email_addresses.find((item) =>
    item.id === user.primary_email_address_id
  )?.email_address ?? null;
}

async function get(
  user: ClerkProfile,
  issuer: string,
  subject: string,
  now: Date,
  deps: NativeAccountDeps,
) {
  let accountId: string;
  try {
    accountId = await (deps.resolve ?? resolveNativeAccount)(issuer, subject);
  } catch (error) {
    // Marcada como borrada pero sin terminar: hay que volver a pedirlo.
    if ((error as { message?: unknown })?.message === "account_deleted") {
      throw new NativeError(409, "account_deleted");
    }
    throw error;
  }
  const environment = deps.environment ?? requirePolarEnvironment();
  const rows = await (deps.planRows ?? loadPlanRows)(accountId, environment);
  const connected = (provider: string) =>
    (user.external_accounts ?? []).some((account) =>
      account.provider === provider &&
      account.verification?.status === "verified"
    );
  return {
    email: primaryEmail(user),
    name: [user.first_name, user.last_name].filter(Boolean).join(" ") || null,
    signIn: {
      google: connected("oauth_google"),
      discord: connected("oauth_discord"),
      password: user.password_enabled === true,
    },
    plan: await accountPlan(rows, {
      environment,
      now,
      productMap: deps.productMap,
      polar: deps.polar,
    }),
  };
}

// Repetible en cualquier corte: cada paso se puede volver a dar. Clerk va lo
// último porque, sin usuario, la persona ya no puede pedir que se termine.
async function remove(
  user: ClerkUser,
  issuer: string,
  subject: string,
  confirmEmail: string,
  deps: NativeAccountDeps,
) {
  const email = primaryEmail(user);
  if (!email || confirmEmail.trim().toLowerCase() !== email.toLowerCase()) {
    throw new NativeError(422, "confirmation_mismatch");
  }
  const environment = deps.environment ?? requirePolarEnvironment();
  const store = deps.store ?? deletionStore();
  const before = await store.state(issuer, subject, environment, false);
  await requireNoOpenCheckout(before.checkouts, environment, deps.polar);
  let marked = before.deleted_at !== null;
  try {
    const state = await store.state(issuer, subject, environment, true);
    marked = true;
    const audit = store.audit(issuer, subject, state.account_id);
    await cancelDeletedAccountBilling({
      state,
      environment,
      polar: deps.polar,
      audit,
    });
    await audit(
      "delete_account",
      "storage_cleanup",
      subject,
      () => (deps.cleanup ?? cleanupDeletedObjects)(issuer, subject),
    );
    await audit(
      "delete_account",
      "clerk_delete",
      subject,
      () => deleteClerkUser(subject, deps),
    );
  } catch (error) {
    if (error instanceof NativeError && error.code === "checkout_pending") {
      throw error;
    }
    if (marked) throw new NativeError(503, "deletion_incomplete");
    throw error;
  }
  return { deleted: true };
}

export async function handleNativeAccount(
  request: Request,
  deps: NativeAccountDeps = {},
): Promise<Response> {
  const respond = (value: Record<string, unknown>, status = 200) =>
    jsonResponse({ version: 1, ...value }, status, {
      "Cache-Control": "no-store",
    });
  try {
    if (request.method !== "POST") {
      throw new NativeError(405, "method_not_allowed");
    }
    const token = nativeBearer(request);
    if (
      request.headers.get("Content-Type")?.split(";")[0].trim()
        .toLowerCase() !== "application/json"
    ) throw new NativeError(400, "invalid_request");
    const parsed = await readJsonObject(request, 1024);
    if (!parsed.ok) {
      throw parsed.code === "body_too_large"
        ? new NativeError(413, "request_too_large")
        : new NativeError(400, "invalid_request");
    }
    const { action, confirmEmail } = parsed.value;
    const fields = Object.keys(parsed.value).length;
    const isGet = action === "get" && fields === 1;
    if (
      !isGet &&
      !(action === "delete" && fields === 2 &&
        typeof confirmEmail === "string" && confirmEmail.length <= 320)
    ) throw new NativeError(400, "invalid_request");

    const identity = await verifyNativeOAuth(token, deps);
    let user: ClerkProfile;
    try {
      user = await requireUnblocked(identity.subject, deps);
    } catch (error) {
      if (error instanceof NativeError && error.status === 404) {
        throw new NativeError(401, "unauthorized");
      }
      throw error;
    }
    return respond(
      isGet
        ? await get(
          user,
          identity.issuer,
          identity.subject,
          identity.now,
          deps,
        )
        : await remove(
          user,
          identity.issuer,
          identity.subject,
          confirmEmail as string,
          deps,
        ),
    );
  } catch (error) {
    const failure = error instanceof NativeError
      ? error
      : new NativeError(503, "bridge_unavailable");
    // Solo el código fijo: ni identidades, ni correos, ni respuestas ajenas.
    if (failure.status >= 500) {
      console.warn(
        JSON.stringify({ event: "native_account_failed", code: failure.code }),
      );
    }
    return respond({ code: failure.code }, failure.status);
  }
}

if (import.meta.main) {
  Deno.serve((request) => handleNativeAccount(request));
}
