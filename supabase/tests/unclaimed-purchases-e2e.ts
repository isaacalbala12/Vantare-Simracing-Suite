// Una compra sin cuenta (#1506): receptor, conciliación y lista del dueño reales
// contra PostgreSQL local. Lo lanza run-unclaimed-purchases-local.py; nunca
// recibe una base de fuera.
import {
  assert,
  assertEquals,
  assertStringIncludes,
} from "https://deno.land/std@0.224.0/assert/mod.ts";
import { isUnclaimedPurchase } from "../functions/_shared/unclaimed-purchases.ts";
import { main } from "../functions/scripts/list-unclaimed-purchases.ts";
import {
  database,
  monthly,
  NAME,
  notices,
  psql,
  reconcile,
  skipBackoff,
  Store,
  webhook,
} from "./unclaimed-purchases-fixture.ts";

async function list(purchase?: string): Promise<string> {
  const lines: string[] = [];
  const args = ["--environment", "sandbox"];
  if (purchase) args.push("--purchase", purchase);
  assertEquals(await main(args, database(), (line) => lines.push(line)), 0);
  const text = lines.join("\n");
  assert(!text.includes("@") && !text.includes(NAME), "datos del comprador");
  return text;
}

Deno.test("avisa una vez y la lista da el total con impuestos", async () => {
  const store = new Store().subscribe();
  const order = store.order({
    net_amount: 495,
    tax_amount: 104,
    total_amount: 599,
  });
  assertEquals((await webhook("order.paid", order)).status, "quarantined");
  await webhook("subscription.active", store.subscription!);
  await webhook("order.paid", order);
  await reconcile("orders", [order]);
  assertEquals(await notices(store, "compra_sin_cuenta"), "1");
  assertEquals(await isUnclaimedPurchase(database(), "sandbox", order), true);
  const text = await list();
  assertStringIncludes(
    text,
    `${store.purchaseId} · suscripción · 5.99 EUR con`,
  );
  assertStringIncludes(text, "· pendiente");
  assertStringIncludes(text, "referencia del aviso: ");
  // Una renovación sin checkout_id es la misma compra.
  const renewal = store.order({
    checkout_id: null,
    billing_reason: "subscription_cycle",
    total_amount: 599,
  });
  assertEquals((await webhook("order.paid", renewal)).status, "quarantined");
  assertStringIncludes(await list(store.purchaseId), "11.98 EUR");
  // Devuelta en Polar: sale de la lista, pero se puede consultar.
  for (const row of store.orders) {
    store.refund(row, Number(row.net_amount));
    await webhook("order.refunded", row);
  }
  await webhook("subscription.revoked", store.subscription!);
  assert(!(await list()).includes(store.purchaseId));
  assertStringIncludes(await list(store.purchaseId), "cerrada en Polar");
});

Deno.test("el guion rechaza lo que no entiende, sin tocar la base", async () => {
  const none = {} as Parameters<typeof main>[1];
  for (
    const args of [[], ["--environment", "otro"], ["--apply", "x"], [
      "--purchase",
      "--environment",
    ]]
  ) assertEquals(await main(args, none, () => {}), 1);
});

Deno.test("reembolso antes que el pedido y disputa sin pedido: no clavan la página", async () => {
  const store = await monthly();
  const partial = store.refund(store.orders[0], 200);
  for (let lap = 0; lap < 3; lap++) {
    const result = await reconcile("refunds", [partial]);
    assertEquals(result.next, { resource: "disputes", page: 1 });
    assertEquals([result.failed.length, result.quarantined], [0, 1]);
    if (lap === 1) await skipBackoff();
  }
  const open = store.dispute(store.orders[0], "needs_response");
  assertEquals((await reconcile("disputes", [open])).next, {
    resource: "checkouts",
    page: 1,
  });
});

Deno.test("una compra abierta desde Vantare no pasa por aquí, y nada guarda datos personales", async () => {
  const store = new Store();
  store.order({ metadata: { user_id: crypto.randomUUID() } });
  await webhook("order.paid", store.orders[0]);
  assertEquals(
    await psql(
      `select count(*) from private.billing_unclaimed_purchases where resource_id='${store.purchaseId}'`,
    ),
    "0",
  );
  for (
    const table of [
      "private.billing_unclaimed_purchases",
      "private.billing_owner_notices",
      "public.billing_webhook_inbox",
      "public.license_events",
    ]
  ) {
    assertEquals(
      await psql(
        `select count(*) from ${table} t where t::text like '%Secret%' or t::text like '%comprador-%'`,
      ),
      "0",
      table,
    );
  }
});
