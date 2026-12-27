import {
  createCompensationStore,
  createPolarRefundClient,
  deliverCheckoutOwnerAlerts,
  expireUnpaidCheckouts,
  observeCheckoutSession,
  runCheckoutCompensation,
} from "./checkout-compensation.ts";
import { getSupabaseAdmin } from "../_shared/supabase-admin.ts";
import { loadPolarProductMap } from "../_shared/mapping.ts";
import { errorResponse, jsonResponse } from "../_shared/responses.ts";
import { isManualPurchase } from "../_shared/unclaimed-purchases.ts";
import { createPolarReader } from "./polar-reader.ts";
import { runUnclaimedRefundMails } from "./unclaimed-refund-mail.ts";
import { runUnclaimedRefunds } from "./unclaimed-refunds.ts";
import { type Cursor, type Page, reconcilePage, RESOURCES } from "./worker.ts";

export function serviceKeyMatches(provided: string, expected: string): boolean {
  if (!expected || !provided || provided.length !== expected.length) {
    return false;
  }
  let difference = 0;
  for (let i = 0; i < expected.length; i++) {
    difference |= provided.charCodeAt(i) ^ expected.charCodeAt(i);
  }
  return difference === 0;
}

export async function handleReconciliation(req: Request): Promise<Response> {
  if (req.method !== "POST") {
    return errorResponse("method_not_allowed", "POST required", 405);
  }
  if (
    !serviceKeyMatches(
      req.headers.get("apikey") ?? "",
      Deno.env.get("BILLING_RECONCILE_SECRET") ?? "",
    )
  ) {
    return errorResponse("forbidden", "Server caller required", 403);
  }
  const map = loadPolarProductMap();
  const token = Deno.env.get("POLAR_ACCESS_TOKEN") ?? "";
  if (!map.ok || !token) {
    return errorResponse(
      "reconciliation_not_configured",
      "Reconciliation not configured",
      503,
    );
  }
  const environment = map.map.environment;
  const base = environment === "sandbox"
    ? "https://sandbox-api.polar.sh/v1"
    : "https://api.polar.sh/v1";
  const admin = getSupabaseAdmin();
  const lease = crypto.randomUUID();
  const { data: claimed, error: claimError } = await admin.rpc(
    "claim_billing_reconciliation",
    {
      p_environment: environment,
      p_lease_token: lease,
    },
  );
  if (claimError) {
    return errorResponse(
      "reconciliation_unavailable",
      "Retry reconciliation",
      503,
    );
  }
  if (claimed === null) return jsonResponse({ busy: true }, 202);
  let cursor = claimed as Cursor;
  if (
    !RESOURCES.includes(cursor.resource) ||
    !Number.isSafeInteger(cursor.page) || cursor.page < 1
  ) {
    return errorResponse(
      "reconciliation_cursor_invalid",
      "Retry reconciliation",
      503,
    );
  }
  try {
    const compensationStore = createCompensationStore(admin);
    const polar = createPolarRefundClient(environment, token);
    // Run independently of cursor/page processing; a poisoned webhook does not
    // starve money already owed back to the buyer.
    const maintenance = await admin.rpc("billing_checkout_maintenance", {
      p_environment: environment,
    });
    if (maintenance.error) throw new Error("checkout_maintenance_unavailable");
    await runCheckoutCompensation(environment, compensationStore, polar);
    try {
      const reader = createPolarReader(environment, token);
      const unclaimed = { supabase: admin, reader, polar, map: map.map };
      await runUnclaimedRefunds(unclaimed);
      await runUnclaimedRefundMails(unclaimed, {
        apiKey: Deno.env.get("BREVO_API_KEY"),
        sender: Deno.env.get("BREVO_MARKETING_SENDER"),
      });
    } catch {
      // Queda pendiente en su tabla. Que falle esto no para la conciliación.
      console.error("unclaimed_refunds_unavailable");
    }
    await deliverCheckoutOwnerAlerts(environment, compensationStore, {
      url: Deno.env.get("BILLING_OWNER_ALERT_URL") ?? "",
      secret: Deno.env.get("BILLING_OWNER_ALERT_SECRET") ?? "",
    });
    await expireUnpaidCheckouts(admin, map.map, polar);
    let observed = 0;
    let quarantined = 0;
    let failed = 0;
    const started = Date.now();
    // Process multiple resources immediately; bounded work keeps the request
    // below the Edge runtime deadline. The durable cursor covers larger orgs.
    for (let pages = 0; pages < 8 && Date.now() - started < 45000; pages++) {
      const url = new URL(`${base}/${cursor.resource}/`);
      url.searchParams.set("organization_id", map.map.organization_id);
      url.searchParams.set("limit", "100");
      url.searchParams.set("page", String(cursor.page));
      const response = await fetch(url, {
        headers: {
          Authorization: `Bearer ${token}`,
          Accept: "application/json",
          "Polar-Version": "2026-10",
        },
        redirect: "error",
        signal: AbortSignal.timeout(
          Math.min(15000, Math.max(1, 45000 - (Date.now() - started))),
        ),
      });
      if (!response.ok) throw new Error("polar_reconciliation_unavailable");
      const body = await response.json();
      if (
        !Array.isArray(body.items) ||
        !body.items.every((item: unknown) =>
          item && typeof item === "object" && !Array.isArray(item)
        )
      ) {
        throw new Error("invalid_polar_page");
      }
      const maxPage = body.pagination?.max_page;
      if (
        !Number.isSafeInteger(maxPage) || maxPage < 0 ||
        (maxPage === 0 && body.items.length !== 0)
      ) {
        throw new Error("invalid_polar_pagination");
      }
      const page: Page = { items: body.items, maxPage: Math.max(1, maxPage) };
      const result = await reconcilePage({
        cursor,
        page,
        environment,
        supabase: admin,
        observeCheckoutOrder: async (order) => {
          // El procesador ya apunta y avisa estas compras; aquí darían un
          // segundo correo y entrarían en la cola de devolución automática.
          if (await isManualPurchase(admin, environment, order)) return;
          await compensationStore.observe(order, map.map);
        },
        resolveCheckoutOrder: (order, result) =>
          compensationStore.resolve!(order, result, environment),
        observationFailure: async (item) => {
          const incident = await admin.rpc("billing_checkout_incident", {
            p_environment: environment,
            p_correlation: typeof item.id === "string" && item.id.length <= 128
              ? item.id
              : "malformed_item",
            p_code: "checkout_observation_failed",
          });
          if (incident.error) throw new Error("checkout_incident_unavailable");
        },
        observeCheckoutSession: (checkout) =>
          observeCheckoutSession(admin, map.map, checkout),
      });
      const { data: completed, error } = await admin.rpc(
        "complete_billing_reconciliation",
        {
          p_environment: environment,
          p_lease_token: lease,
          p_next_resource: result.next.resource,
          p_next_page: result.next.page,
        },
      );
      if (error || completed !== true) {
        throw new Error("reconciliation_lease_lost");
      }
      observed += result.observed;
      quarantined += result.quarantined;
      cursor = result.next;
      failed += result.failed.length;
      if (result.failed.length) break; // Finished the page; retry it on the next invocation.
      if (cursor.resource === "orders" && cursor.page === 1) break;
    }
    const { data: released, error: releaseError } = await admin.rpc(
      "release_billing_reconciliation",
      {
        p_environment: environment,
        p_lease_token: lease,
        p_failed: failed > 0,
      },
    );
    if (releaseError || released !== true) {
      throw new Error("reconciliation_lease_lost");
    }
    return jsonResponse({ observed, quarantined, failed, next: cursor });
  } catch {
    // Cursor remains unchanged. Automatic next invocation retries this page;
    // effects and snapshots are idempotent. Never log tokens or customer data.
    const { error: releaseError } = await admin.rpc(
      "release_billing_reconciliation",
      {
        p_environment: environment,
        p_lease_token: lease,
        p_failed: true,
      },
    );
    if (releaseError) {
      return errorResponse(
        "reconciliation_lease_release_failed",
        "Retry after lease expires",
        503,
      );
    }
    return errorResponse(
      "reconciliation_unavailable",
      "Retry reconciliation",
      503,
    );
  }
}
if (import.meta.main) Deno.serve((req) => handleReconciliation(req));
