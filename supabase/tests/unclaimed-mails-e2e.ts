// El correo a quien pagó sin cuenta (#1506), contra PostgreSQL local. Polar y
// Brevo son dobles a nivel HTTP. Lo lanza run-unclaimed-purchases-local.py.
import {
  assert,
  assertEquals,
  assertRejects,
  assertStringIncludes,
} from "https://deno.land/std@0.224.0/assert/mod.ts";
import {
  at,
  Brevo,
  database,
  due,
  EMAIL,
  lap,
  laps,
  monthly,
  notices,
  Polar,
  psql,
  reset,
  state,
  Store,
  webhook,
} from "./unclaimed-purchases-fixture.ts";

const mailState = (store: Store) =>
  psql(`select coalesce(max(state),'nada') from private.billing_unclaimed_mails
 where purchase_id='${store.purchaseId}'`);

Deno.test("correo: uno por compra, solo cuando ya está devuelta y cancelada", async () => {
  await reset();
  const store = await monthly();
  const polar = new Polar([store]);
  const brevo = new Brevo();
  await laps(polar, 1, brevo);
  assertEquals([brevo.requests, await mailState(store)], [0, "nada"]);
  await laps(polar, 1, brevo);
  assertEquals([brevo.sent.length, await mailState(store)], [1, "sent"]);
  assertEquals(brevo.sent[0].to, EMAIL);
  assertStringIncludes(brevo.sent[0].text, "devuelto el importe completo");
  assertStringIncludes(brevo.sent[0].text, "cancelled the subscription");
  await webhook("order.refunded", store.orders[0]);
  await laps(polar, 3, brevo);
  // Aparece otro cobro y se devuelve: el correo ya se mandó.
  const late = store.order({ created_at: at(0), modified_at: at(0) });
  await webhook("order.paid", late);
  await laps(polar, 3, brevo);
  assertEquals([await state(store), late.status], ["refunded", "refunded"]);
  assertEquals(brevo.requests, 1);
  // Varias vueltas a la vez.
  await reset();
  const other = await monthly();
  const crowd = new Polar([other]);
  await laps(crowd, 1, brevo);
  await Promise.all(
    Array.from({ length: 5 }, () => lap(crowd, database(), brevo)),
  );
  await laps(crowd, 1, brevo);
  assertEquals([brevo.requests, brevo.sent.length], [2, 2]);
});

Deno.test("correo: sin cobro dice que no se ha cobrado; el pago único no habla de suscripción", async () => {
  await reset();
  const trial = new Store().subscribe("trialing");
  await webhook("subscription.created", trial.subscription!);
  const brevo = new Brevo();
  await laps(new Polar([trial]), 2, brevo);
  assertStringIncludes(brevo.sent[0].text, "no se te ha cobrado nada");
  assert(!brevo.sent[0].text.includes("devuelto"));
  await reset();
  const single = new Store();
  single.order();
  await webhook("order.paid", single.orders[0]);
  await laps(new Polar([single]), 2, brevo);
  assertEquals(brevo.sent.length, 2);
  assert(!brevo.sent[1].text.includes("suscripción"));
});

Deno.test("corte entre devolver y el correo: sale después, y una vez", async () => {
  await reset();
  const store = await monthly();
  const polar = new Polar([store]);
  const brevo = new Brevo();
  await laps(polar, 1, brevo);
  // Muere justo al ir a enviarlo.
  let dead = false;
  const mortal = database(() =>
    dead ? Promise.reject(new Error("proceso muerto")) : Promise.resolve()
  );
  brevo.before = () => {
    dead = true;
    throw new Error("proceso muerto");
  };
  await assertRejects(() => lap(polar, mortal, brevo));
  assertEquals([await state(store), brevo.sent.length], ["refunded", 0]);
  // Y otra vez, ahora después de que el proveedor lo aceptara.
  dead = false;
  brevo.before = () => {};
  brevo.after = () => {
    dead = true;
    throw new Error("proceso muerto");
  };
  await due();
  await assertRejects(() => lap(polar, mortal, brevo));
  assertEquals([brevo.sent.length, await mailState(store)], [1, "pending"]);
  await due();
  await laps(polar, 3, brevo);
  assertEquals([brevo.sent.length, await mailState(store)], [1, "sent"]);
  assertEquals(polar.writes, ["devolver 599", "cancelar"]);
});

Deno.test("correo dudoso pasado el plazo del proveedor: no se repite y avisa al dueño", async () => {
  await reset();
  const store = await monthly();
  const polar = new Polar([store]);
  const brevo = new Brevo();
  brevo.after = () => {
    throw new Error("respuesta perdida");
  };
  await laps(polar, 2, brevo);
  assertEquals([brevo.sent.length, await mailState(store)], [1, "pending"]);
  await psql(
    `update private.billing_unclaimed_mails set unsure_since=now()-interval '26 minutes'`,
  );
  brevo.keys.clear();
  brevo.after = () => {};
  await laps(polar, 2, brevo);
  assertEquals([brevo.requests, await mailState(store)], [1, "uncertain"]);
  assertEquals(await notices(store, "correo_devolucion_sin_confirmar"), "1");
});

Deno.test("correo rechazado o sin configurar: se reintenta y avisa; sin dirección, se deja", async () => {
  await reset();
  const store = await monthly();
  const polar = new Polar([store]);
  const brevo = new Brevo();
  await laps(polar, 1, brevo);
  for (let i = 0; i < 3; i++) {
    await lap(polar, database(), brevo, {});
    await due();
  }
  assertEquals([brevo.requests, await mailState(store)], [0, "pending"]);
  assertEquals(await notices(store, "correo_devolucion_no_enviado"), "1");
  // Horas después se configura: como nunca salió, no hay duda y se envía.
  await psql(
    `update private.billing_unclaimed_mails set created_at=now()-interval '5 hours'`,
  );
  await laps(polar, 1, brevo);
  assertEquals([brevo.sent.length, await mailState(store)], [1, "sent"]);
  await reset();
  const silent = await monthly();
  silent.subscription!.customer = { id: silent.customer, email: null };
  await laps(new Polar([silent]), 3, brevo);
  assertEquals([brevo.sent.length, await mailState(silent)], [
    1,
    "undeliverable",
  ]);
  assertEquals(await notices(silent, "correo_devolucion_no_enviado"), "1");
});

Deno.test("la dirección del comprador no queda en ninguna tabla", async () => {
  for (
    const table of [
      "private.billing_unclaimed_purchases",
      "private.billing_unclaimed_refunds",
      "private.billing_unclaimed_mails",
      "private.billing_owner_notices",
      "public.billing_webhook_inbox",
      "public.license_events",
    ]
  ) {
    assertEquals(
      await psql(
        `select count(*) from ${table} t where t::text ilike '%secret%' or t::text like '%comprador-%'`,
      ),
      "0",
      table,
    );
  }
});
