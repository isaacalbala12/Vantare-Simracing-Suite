// Recorrido entero de una compra sin cuenta (#1506): funciones Edge y guion
// reales contra PostgreSQL local. Polar es un doble en memoria y solo de lectura.
// Lo lanza run-unclaimed-purchases-local.py; nunca recibe una base de fuera.
import {
  assert,
  assertEquals,
  assertStringIncludes,
} from "https://deno.land/std@0.224.0/assert/mod.ts";
import type { SupabaseClient } from "https://esm.sh/@supabase/supabase-js@2.45.0";
import { SANDBOX_IDS } from "../functions/_shared/test-fixtures.ts";
import { isManualPurchase } from "../functions/_shared/unclaimed-purchases.ts";
import type { ClaimDeps } from "../functions/billing-reconcile/assign-unclaimed.ts";
import type { PolarReader } from "../functions/billing-reconcile/polar-reader.ts";
import { main } from "../functions/scripts/assign-unclaimed-purchase.ts";
import {
  access,
  account,
  at,
  database,
  EMAIL,
  erase,
  FOUNDERS,
  type Json,
  map,
  NAME,
  processDeps,
  psql,
  reconcile,
  skipBackoff,
  Store,
  webhook,
} from "./unclaimed-purchases-fixture.ts";

const readerOf = (store: Store): PolarReader => ({
  get: () => Promise.resolve(structuredClone(store.subscription)),
  list: (path) =>
    Promise.resolve(structuredClone(
      path === "/orders/"
        ? store.orders
        : path === "/refunds/"
        ? store.refunds
        : store.disputes,
    )),
});

// ---- Piezas --------------------------------------------------------------
const claimDeps = (store: Store, supabase = database()): ClaimDeps => ({
  supabase,
  polar: readerOf(store),
  map,
  processDeps,
  foundersAllowed: processDeps.foundersPaymentAllowed,
});
const PROOFS = "cuenta,compra,pago";
async function script(
  store: Store,
  accountId: string,
  options: { apply?: boolean; proofs?: string; supabase?: SupabaseClient } = {},
): Promise<{ code: number; text: string }> {
  const lines: string[] = [];
  const code = await main(
    [
      "--environment",
      "sandbox",
      "--purchase",
      store.purchaseId,
      "--account",
      accountId,
      "--proofs",
      options.proofs ?? PROOFS,
      ...(options.apply === false ? [] : ["--actor", "dueno", "--apply"]),
    ],
    claimDeps(store, options.supabase),
    (line) => lines.push(line),
  );
  const text = lines.join("\n");
  assert(!text.includes(EMAIL) && !text.includes(NAME), "datos del comprador");
  assert(!text.includes("@"), "ningún correo en pantalla");
  return { code, text };
}
const refused = async (store: Store, id: string, why: string) => {
  const { code, text } = await script(store, id);
  assertEquals(code, 1, text);
  assertStringIncludes(text, why);
  assertStringIncludes(text, "devuelve el dinero a mano");
  assertEquals(await access(id), "");
  assertEquals(
    await psql(
      `select count(*) from public.billing_checkout_bindings where provider_checkout_id='${store.checkout}'`,
    ),
    "0",
  );
};
async function monthly(status = "active"): Promise<Store> {
  const store = new Store().subscribe(status);
  store.order();
  await webhook("subscription.created", store.subscription!);
  await webhook("order.paid", store.orders[0]);
  return store;
}

// ---- Recorridos ----------------------------------------------------------
Deno.test("mensual: avisa una vez, enseña sin escribir, asigna y da la licencia", async () => {
  const store = new Store().subscribe();
  const order = store.order();
  assertEquals((await webhook("order.paid", order)).status, "quarantined");
  await webhook("subscription.active", store.subscription!);
  await webhook("order.paid", order);
  await reconcile("orders", [order]);
  assertEquals(
    await psql(`select count(*) from private.billing_owner_notices
 where correlation_hash=encode(sha256(convert_to('${store.purchaseId}:compra_sin_cuenta','UTF8')),'hex')`),
    "1",
  );
  const lines: string[] = [];
  await main(
    ["--environment", "sandbox"],
    claimDeps(store),
    (line) => lines.push(line),
  );
  assertStringIncludes(lines.join("\n"), store.purchaseId);
  assertStringIncludes(lines.join("\n"), "referencia del correo: ");

  const owner = await account();
  const count = "select count(*) from private.billing_unclaimed_assignments";
  const before = await psql(count);
  for (const proofs of ["", "cuenta,compra", "cuenta,pago", "compra,pago"]) {
    const { code, text } = await script(store, owner, { proofs });
    assertEquals(code, 1);
    assertStringIncludes(text, "falta_prueba_");
  }
  const shown = await script(store, owner, { apply: false });
  assertEquals(shown.code, 0, shown.text);
  assertStringIncludes(shown.text, "No he escrito nada");
  assertEquals([await psql(count), await access(owner)], [before, ""]);

  assertEquals(await isManualPurchase(database(), "sandbox", order), true);
  const done = await script(store, owner);
  assertEquals(done.code, 0, done.text);
  assertEquals(await access(owner), "vantare.plan.pro");
  // Ni asignada entra en la cola que devuelve dinero sola.
  assertEquals(await isManualPurchase(database(), "sandbox", order), true);

  // Repetir la orden y los avisos no cambia nada; otra cuenta no se la lleva.
  assertEquals((await script(store, owner)).code, 0);
  assertEquals((await reconcile("orders", [order])).quarantined, 0);
  await webhook("order.paid", order);
  assertEquals(await access(owner), "vantare.plan.pro");
  const other = await script(store, await account());
  assertEquals(other.code, 1);
  assertStringIncludes(other.text, "compra_de_otra_cuenta");
  assertEquals(
    await psql(
      `select count(*) from public.billing_orders where provider_order_id='${order.id}'`,
    ),
    "1",
  );
});

Deno.test("renovación sin checkout_id: antes de asignar es la misma compra; después entra sola", async () => {
  const store = await monthly();
  const renewal = {
    checkout_id: null,
    billing_reason: "subscription_cycle",
    created_at: at(-0.2),
    paid_at: at(-0.2),
    modified_at: at(-0.2),
  };
  const second = store.order(renewal);
  assertEquals((await webhook("order.paid", second)).status, "quarantined");
  const owner = await account();
  const done = await script(store, owner);
  assertEquals(done.code, 0, done.text);
  const third = store.order({ ...renewal, modified_at: at(-0.1) });
  assertEquals((await webhook("order.paid", third)).status, "processed");
  assertEquals(
    await psql(
      `select count(*) from public.billing_orders where user_id='${owner}'`,
    ),
    "3",
  );
  assertEquals(await access(owner), "vantare.plan.pro");
});

Deno.test("devolución parcial y total después de asignar", async () => {
  const store = await monthly();
  const owner = await account();
  assertEquals((await script(store, owner)).code, 0);
  const order = store.orders[0];
  const partial = store.refund(order, 200, -0.3);
  await webhook("refund.updated", partial);
  await webhook("order.refunded", order);
  // Norma vigente (#1622): basta una devolución parcial para retirar el acceso.
  assertEquals(await access(owner), "");
  const rest = store.refund(order, 399, -0.2);
  await webhook("refund.updated", rest);
  await webhook("order.refunded", order);
  assertEquals(await access(owner), "");
});

Deno.test("reembolso antes que el pedido: no clava la página y se aplica al asignar", async () => {
  const store = await monthly();
  const partial = store.refund(store.orders[0], 200);
  for (let lap = 0; lap < 3; lap++) {
    const result = await reconcile("refunds", [partial]);
    assertEquals(result.next, { resource: "disputes", page: 1 });
    assertEquals([result.failed.length, result.quarantined], [0, 1]);
    if (lap === 1) await skipBackoff();
  }
  await skipBackoff();
  const owner = await account();
  const done = await script(store, owner);
  assertEquals(done.code, 0, done.text);
  assertStringIncludes(done.text, "NO dará acceso");
  assertEquals(await access(owner), "");
  assertEquals(
    await psql(
      `select amount from public.billing_refunds where provider_refund_id='${partial.id}'`,
    ),
    "200",
  );
});

Deno.test("ya devuelta: sale de la lista y no se asigna", async () => {
  const store = await monthly();
  store.refund(store.orders[0], 599);
  await webhook("order.refunded", store.orders[0]);
  await refused(store, await account(), "ya_devuelta");
});

Deno.test("disputa: abierta no se asigna; abierta después, corta el acceso", async () => {
  const blocked = await monthly();
  const open = blocked.dispute(blocked.orders[0], "needs_response");
  assertEquals((await reconcile("disputes", [open])).next, {
    resource: "checkouts",
    page: 1,
  });
  await refused(blocked, await account(), "disputa_abierta");
  const store = await monthly();
  const owner = await account();
  assertEquals((await script(store, owner)).code, 0);
  await reconcile("disputes", [store.dispute(store.orders[0], "under_review")]);
  assertEquals(await access(owner), "");
});

Deno.test("prueba gratis: se asigna sin cobro; terminada, no", async () => {
  const store = new Store().subscribe("trialing");
  await webhook("subscription.created", store.subscription!);
  const owner = await account();
  const done = await script(store, owner);
  assertEquals(done.code, 0, done.text);
  assertEquals(await access(owner), "vantare.plan.pro");
  const ended = await monthly("canceled");
  await refused(ended, await account(), "suscripcion_terminada");
});

Deno.test("Founders: pago único válido entra; precio o fecha malos, no", async () => {
  const pay = async (changes: Json = {}) => {
    const store = new Store();
    store.order({
      product_id: FOUNDERS,
      product_price_id: "00000000-0000-4000-8000-000000001662",
      net_amount: 4132,
      tax_amount: 868,
      total_amount: 5000,
      ...changes,
    });
    await webhook("order.paid", store.orders[0]);
    return store;
  };
  const owner = await account();
  const good = await pay();
  const done = await script(good, owner);
  assertEquals(done.code, 0, done.text);
  assertStringIncludes(await access(owner), "vantare.plan.founders");
  await refused(
    await pay({ net_amount: 100, total_amount: 968 }),
    await account(),
    "pago_founders_no_valido",
  );
  await refused(
    await pay({ paid_at: "2026-10-01T10:00:00Z" }),
    await account(),
    "pago_founders_no_valido",
  );
  const again = await pay();
  const { code, text } = await script(again, owner);
  assertEquals(code, 1);
  assertStringIncludes(text, "founders_already_owned");
});

Deno.test("lo que dice Polar no cuadra: producto, organización, cliente o checkout", async () => {
  const unknown = new Store();
  unknown.order({ product_id: crypto.randomUUID() });
  await webhook("order.paid", unknown.orders[0]);
  await refused(unknown, await account(), "producto_desconocido");
  const retired = new Store();
  retired.order({ product_id: SANDBOX_IDS.launchProduct });
  await webhook("order.paid", retired.orders[0]);
  await refused(retired, await account(), "product_retired");
  for (const key of ["organization_id", "customer_id", "checkout_id"]) {
    const store = await monthly();
    store.subscription![key] = crypto.randomUUID();
    await refused(store, await account(), "polar_no_coincide");
  }
  const manual = new Store();
  manual.order({ checkout_id: null });
  await webhook("order.paid", manual.orders[0]);
  await refused(manual, await account(), "compra_sin_checkout");
});

Deno.test("cuenta sin correo verificado o borrada: no se asigna", async () => {
  const store = await monthly();
  const silent = await account();
  await psql(`update public.profiles set email=null where id='${silent}'`);
  await refused(store, silent, "cuenta_sin_correo_verificado");
  const gone = await account();
  await erase(gone);
  const { code, text } = await script(store, gone);
  assertEquals(code, 1, text);
  // La cuenta se borra entre la comprobación y la escritura.
  const late = await account();
  const result = await script(store, late, {
    supabase: database(async (rpc) => {
      if (rpc === "billing_assign_unclaimed_purchase") await erase(late);
    }),
  });
  assertEquals(result.code, 1);
  assertStringIncludes(result.text, "account_deleted");
});

Deno.test("cuenta borrada justo tras asignar: lo dice alto y no da licencia", async () => {
  const store = await monthly();
  const owner = await account();
  const { code, text } = await script(store, owner, {
    supabase: database(undefined, async (rpc) => {
      if (rpc === "billing_assign_unclaimed_purchase") await erase(owner);
    }),
  });
  assertEquals(code, 2, text);
  assertStringIncludes(text, "A MANO en Polar");
  assertEquals(await access(owner), "");
});

Deno.test("la base falla a mitad: avisa, y repetir la orden lo termina", async () => {
  const store = await monthly();
  const owner = await account();
  let down = true;
  const { code } = await script(store, owner, {
    supabase: database((rpc) =>
      down && rpc === "billing_record_order_snapshot"
        ? Promise.reject(new Error("caída"))
        : Promise.resolve()
    ),
  });
  assertEquals(code, 2);
  down = false;
  await skipBackoff();
  const done = await script(store, owner);
  assertEquals(done.code, 0, done.text);
  assertEquals(await access(owner), "vantare.plan.pro");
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
      "private.billing_unclaimed_assignments",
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
