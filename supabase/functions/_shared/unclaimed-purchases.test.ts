import {
  assert,
  assertEquals,
  assertRejects,
} from "https://deno.land/std@0.224.0/assert/mod.ts";
import type { SupabaseClient } from "https://esm.sh/@supabase/supabase-js@2.45.0";
import { missingProofs } from "./unclaimed-purchase-proofs.ts";
import {
  isManualPurchase,
  noteUnclaimedPurchase,
} from "./unclaimed-purchases.ts";

const NOW = new Date("2026-12-27T10:00:00Z");
const order = {
  id: "order-1",
  subscription_id: "sub-1",
  checkout_id: "checkout-1",
  customer_id: "customer-1",
  customer: { id: "customer-1", email: "a@example.invalid", name: "Secreto" },
  product_id: "product-1",
  status: "paid",
  net_amount: 599,
  currency: "EUR",
  created_at: "2026-12-20T10:00:00Z",
};
function recorder(error: unknown = null) {
  const calls: Record<string, unknown>[] = [];
  const client = {
    rpc: (_name: string, args: Record<string, unknown>) => {
      calls.push(args);
      return Promise.resolve({ data: null, error });
    },
  } as unknown as SupabaseClient;
  const note = (type: string, data: Record<string, unknown>) =>
    noteUnclaimedPurchase(client, "sandbox", { type, data }, NOW);
  return { calls, note };
}

Deno.test("#1506 hacen falta las tres pruebas de identidad", () => {
  assertEquals(missingProofs(["cuenta", "compra", "pago"]), []);
  assertEquals(missingProofs(["cuenta", "compra"]), ["pago"]);
  assertEquals(missingProofs([]), ["cuenta", "compra", "pago"]);
});

Deno.test("#1506 el pedido se agrupa por su suscripción y viaja sin correo ni nombre", async () => {
  const { calls, note } = recorder();
  await note("order.paid", order);
  assertEquals(calls[0].p_purchase_id, "sub-1");
  assertEquals(calls[0].p_resource_id, "order-1");
  assertEquals(calls[0].p_currency, "eur");
  assertEquals(calls[0].p_needs_action, true);
  const sent = JSON.stringify(calls);
  assert(!sent.includes("@") && !sent.includes("Secreto"));
});

Deno.test("#1506 lo devuelto, lo gratis y lo terminado no pide nada al dueño", async () => {
  const { calls, note } = recorder();
  await note("order.refunded", { ...order, status: "refunded" });
  await note("order.paid", { ...order, net_amount: 0 });
  await note("subscription.revoked", { ...order, status: "active" });
  await note("subscription.updated", { ...order, status: "canceled" });
  await note("subscription.updated", { ...order, status: "trialing" });
  assertEquals(calls.map((call) => call.p_needs_action), [
    false,
    false,
    false,
    false,
    true,
  ]);
});

Deno.test("#1506 lo abierto desde Vantare y otros avisos no se apuntan; un fallo se propaga", async () => {
  const { calls, note } = recorder();
  await note("order.paid", { ...order, metadata: { user_id: "x" } });
  await note("refund.updated", order);
  assertEquals(calls, []);
  await assertRejects(
    () => recorder({ code: "caida" }).note("order.paid", order),
    Error,
    "unclaimed_purchase_not_recorded",
  );
});

Deno.test("#1506 solo las compras a mano quedan fuera de la devolución automática", async () => {
  const check = (row: unknown, data: Record<string, unknown> = order) => {
    const chain = {
      select: () => chain,
      eq: () => chain,
      maybeSingle: () => Promise.resolve({ data: row, error: null }),
    };
    return isManualPurchase(
      { from: () => chain } as unknown as SupabaseClient,
      "sandbox",
      data,
    );
  };
  assertEquals(await check(null), true);
  assertEquals(await check({ catalog_version: "asignada_a_mano" }), true);
  assertEquals(await check({ catalog_version: "2026-10" }), false);
  assertEquals(
    await check(null, { ...order, metadata: { user_id: "x" } }),
    false,
  );
});
