// Devolución automática de una compra sin cuenta (#1506): conciliación y cliente
// de Polar reales contra PostgreSQL local. Polar es un doble a nivel HTTP.
// Lo lanza run-unclaimed-purchases-local.py; nunca recibe una base de fuera.
import {
  assert,
  assertEquals,
  assertRejects,
  assertStringIncludes,
} from "https://deno.land/std@0.224.0/assert/mod.ts";
import { createPolarRefundClient } from "../functions/billing-reconcile/checkout-compensation.ts";
import { createPolarReader } from "../functions/billing-reconcile/polar-reader.ts";
import { runUnclaimedRefundMails } from "../functions/billing-reconcile/unclaimed-refund-mail.ts";
import { runUnclaimedRefunds } from "../functions/billing-reconcile/unclaimed-refunds.ts";
import {
  access,
  account,
  at,
  database,
  EMAIL,
  type Json,
  map,
  psql,
  reconcile,
  Store,
  webhook,
} from "./unclaimed-purchases-fixture.ts";

/** Polar en memoria con lo que usa este circuito. */
class Polar {
  /** Órdenes que cambian algo, en su orden. */
  writes: string[] = [];
  calls = 0;
  before: (method: string, path: string) => void | Promise<void> = () => {};
  after: (method: string, path: string) => void | Promise<void> = () => {};
  constructor(readonly stores: Store[]) {}
  fetch = (async (input: string | URL, init: RequestInit = {}) => {
    const url = new URL(String(input));
    assertEquals(url.origin, "https://sandbox-api.polar.sh");
    const method = init.method ?? "GET";
    const path = url.pathname.replace("/v1", "");
    this.calls++;
    await this.before(method, path);
    const response = this.answer(method, path, url, init);
    await this.after(method, path);
    return response;
  }) as typeof fetch;

  private answer(
    method: string,
    path: string,
    url: URL,
    init: RequestInit,
  ): Response {
    const all = (key: "orders" | "refunds" | "disputes") =>
      this.stores.flatMap((store) => store[key]);
    const page = (items: Json[]) =>
      Response.json({ items, pagination: { max_page: 1 } });
    const id = path.split("/")[2];
    if (path.startsWith("/subscriptions/")) {
      const sub = this.stores.map((s) => s.subscription).find((s) =>
        s?.id === id
      );
      if (!sub) return new Response("{}", { status: 404 });
      if (method === "DELETE") {
        this.writes.push("cancelar");
        Object.assign(sub, { status: "canceled", modified_at: at(0) });
      }
      return Response.json(sub);
    }
    if (path === "/refunds/" && method === "POST") {
      const body = JSON.parse(String(init.body));
      const store = this.stores.find((s) =>
        s.orders.some((order) => order.id === body.order_id)
      )!;
      const order = store.orders.find((row) => row.id === body.order_id)!;
      // Se apunta lo pedido, aunque Polar lo rechace.
      this.writes.push(`devolver ${body.amount}`);
      // Como Polar: se pide el neto y él devuelve también el impuesto.
      if (
        body.amount > Number(order.net_amount) - Number(order.refunded_amount)
      ) {
        return new Response("{}", { status: 422 });
      }
      assertEquals(body.metadata.vantare_reason, "purchase_without_account");
      return Response.json(store.refund(order, body.amount, 0), {
        status: 201,
      });
    }
    if (path === "/refunds/") {
      return page(
        all("refunds").filter((r) =>
          r.order_id === url.searchParams.get("order_id")
        ),
      );
    }
    if (path === "/disputes/") return page(all("disputes"));
    if (path === "/orders/") {
      return page(
        all("orders").filter((o) =>
          o.customer_id === url.searchParams.get("customer_id")
        ),
      );
    }
    const order = all("orders").find((row) => row.id === id);
    return order ? Response.json(order) : new Response("{}", { status: 404 });
  }
}

/** Brevo en memoria: recuerda las claves, como el de verdad durante 30 minutos. */
class Brevo {
  sent: { to: string; subject: string; text: string }[] = [];
  requests = 0;
  keys = new Set<string>();
  before: () => void = () => {};
  after: () => void = () => {};
  fetch =
    ((input: string | URL, init: RequestInit = {}) =>
      Promise.resolve().then(() => {
        assertEquals(String(input), "https://api.brevo.com/v3/smtp/email");
        const body = JSON.parse(String(init.body));
        this.requests++;
        this.before();
        const key = body.headers.idempotencyKey;
        if (this.keys.has(key)) {
          return Response.json({ code: "duplicate_parameter" }, {
            status: 400,
          });
        }
        this.keys.add(key);
        this.sent.push({
          to: body.to[0].email,
          subject: body.subject,
          text: body.textContent,
        });
        this.after();
        return Response.json({ messageId: "fixture" }, { status: 201 });
      })) as typeof fetch;
}
const mailConfig = { apiKey: "fixture", sender: "hola@example.invalid" };

const lap = async (
  polar: Polar,
  supabase = database(),
  brevo = new Brevo(),
  config: { apiKey?: string; sender?: string } = mailConfig,
) => {
  const deps = {
    supabase,
    reader: createPolarReader("sandbox", "fixture", polar.fetch),
    polar: createPolarRefundClient("sandbox", "fixture", polar.fetch),
    map,
  };
  await runUnclaimedRefunds(deps);
  await runUnclaimedRefundMails(
    deps,
    { apiKey: config.apiKey, sender: config.sender },
    brevo.fetch,
  );
};
/** El reloj de los reintentos, sin esperar de verdad. */
const due = () =>
  psql(`update private.billing_unclaimed_refunds set next_attempt_at=now(),
 lease_until=case when lease_until is null then null else now() end where state='refunding';
update private.billing_unclaimed_mails set next_attempt_at=now(),
 lease_until=case when lease_until is null then null else now() end where state='pending'`);
const laps = async (polar: Polar, count: number, brevo = new Brevo()) => {
  for (let i = 0; i < count; i++) {
    await lap(polar, database(), brevo);
    await due();
  }
};
const policy = (enabled: boolean, cutoff: string | null) =>
  psql(`update private.billing_unclaimed_refund_policy set enabled=${enabled},
 cutoff_at=${cutoff ? `'${cutoff}'` : "null"} where environment='sandbox'`);
const state = (store: Store) =>
  psql(
    `select coalesce(max(state),'nada') from private.billing_unclaimed_refunds
 where purchase_id='${store.purchaseId}'`,
  );
const notices = (store: Store, code: string) =>
  psql(
    `select count(*) from private.billing_owner_notices where correlation_hash=
 encode(sha256(convert_to('${store.purchaseId}:${code}','UTF8')),'hex')`,
  );
/** Cada prueba empieza sin compras ajenas en la cola. */
const reset = async (enabled = true, cutoff: string | null = at(-10)) => {
  await psql(`delete from private.billing_unclaimed_mails;
delete from private.billing_unclaimed_refunds;
delete from private.billing_unclaimed_purchases;`);
  await policy(enabled, cutoff);
};
async function monthly(): Promise<Store> {
  const store = new Store().subscribe();
  store.order();
  await webhook("subscription.active", store.subscription!);
  await webhook("order.paid", store.orders[0]);
  return store;
}
const dump = () =>
  psql(`select jsonb_build_array(
 (select jsonb_agg(to_jsonb(u) order by u.resource_id) from private.billing_unclaimed_purchases u),
 (select count(*) from private.billing_unclaimed_refunds),
 (select count(*) from private.billing_owner_notices),
 (select count(*) from private.billing_checkout_compensations))`);

Deno.test("apagado, o encendido sin fecha de corte: ni una llamada a Polar ni un cambio", async () => {
  assertEquals(
    await psql(
      `select string_agg(enabled||':'||coalesce(cutoff_at::text,'sin fecha'),',')
 from private.billing_unclaimed_refund_policy`,
    ),
    "false:sin fecha,false:sin fecha",
    "de fábrica",
  );
  for (
    const [enabled, cutoff] of [[false, null], [false, at(-10)], [
      true,
      null,
    ]] as const
  ) {
    await reset(enabled, cutoff);
    const store = await monthly();
    const before = await dump();
    const polar = new Polar([store]);
    await laps(polar, 3);
    assertEquals([polar.calls, polar.writes], [0, []]);
    assertEquals(await dump(), before);
  }
});

Deno.test("mensual: devuelve todo por el neto, cancela y no repite nada", async () => {
  await reset();
  const store = await monthly();
  const polar = new Polar([store]);
  await laps(polar, 1);
  assertEquals(polar.writes, ["devolver 599", "cancelar"]);
  assertEquals(await state(store), "refunding", "falta que Polar lo confirme");
  await laps(polar, 1);
  assertEquals(await state(store), "refunded");
  const order = store.orders[0];
  assertEquals(
    [order.refunded_amount, order.refunded_tax_amount, order.status],
    [599, 126, "refunded"],
  );
  // Los avisos de Polar repetidos y desordenados, y más vueltas.
  await webhook("order.paid", {
    ...order,
    status: "paid",
    modified_at: at(-1),
  });
  await webhook("order.refunded", order);
  await webhook("subscription.revoked", store.subscription!);
  await reconcile("orders", [order]);
  await reconcile("refunds", store.refunds);
  await laps(polar, 4);
  assertEquals(polar.writes, ["devolver 599", "cancelar"]);
  assertEquals(await state(store), "refunded");
  assertEquals(await notices(store, "devolucion_sin_cuenta_atascada"), "0");
});

Deno.test("pago único y renovaciones: vuelve cada cobro, una vez", async () => {
  await reset();
  const single = new Store();
  single.order();
  await webhook("order.paid", single.orders[0]);
  const renewed = await monthly();
  renewed.order({ checkout_id: null, billing_reason: "subscription_cycle" });
  await webhook("order.paid", renewed.orders[1]);
  const polar = new Polar([single, renewed]);
  await laps(polar, 3);
  assertEquals(polar.writes.toSorted(), [
    "cancelar",
    "devolver 599",
    "devolver 599",
    "devolver 599",
  ]);
  assertEquals([await state(single), await state(renewed)], [
    "refunded",
    "refunded",
  ]);
});

Deno.test("ya devuelta en parte: solo vuelve lo que falta", async () => {
  await reset();
  const store = await monthly();
  store.refund(store.orders[0], 200);
  const polar = new Polar([store]);
  await laps(polar, 2);
  assertEquals(polar.writes, ["devolver 399", "cancelar"]);
  assertEquals(await state(store), "refunded");
});

Deno.test("suscripción sin cobro: solo se cancela; si el cobro llega después, vuelve", async () => {
  await reset();
  const trial = new Store().subscribe("trialing");
  await webhook("subscription.created", trial.subscription!);
  const polar = new Polar([trial]);
  await laps(polar, 2);
  assertEquals([polar.writes, await state(trial)], [["cancelar"], "refunded"]);
  // El primer cobro estaba a medias cuando se miró.
  const late = trial.order({ status: "pending", paid: false });
  await laps(polar, 1);
  assertEquals(polar.writes, ["cancelar"]);
  Object.assign(late, { status: "paid", paid: true });
  await webhook("order.paid", late);
  await laps(polar, 2);
  assertEquals(polar.writes, ["cancelar", "devolver 599"]);
  assertEquals(await state(trial), "refunded");
});

Deno.test("un cobro pendiente deja la compra abierta hasta saber en qué queda", async () => {
  await reset();
  const store = new Store().subscribe();
  const order = store.order({ status: "pending", paid: false });
  await webhook("subscription.active", store.subscription!);
  const polar = new Polar([store]);
  await laps(polar, 2);
  assertEquals([polar.writes, await state(store)], [["cancelar"], "refunding"]);
  Object.assign(order, { status: "paid", paid: true });
  await laps(polar, 2);
  assertEquals(polar.writes, ["cancelar", "devolver 599"]);
  assertEquals(await state(store), "refunded");
});

Deno.test("dos vueltas a la vez: una sola devolución", async () => {
  await reset();
  const store = await monthly();
  const polar = new Polar([store]);
  // La segunda entra entera mientras la primera está leyendo.
  let nested = false;
  polar.before = async () => {
    if (nested) return;
    nested = true;
    await lap(polar);
  };
  await lap(polar);
  assertEquals(polar.writes, ["devolver 599", "cancelar"]);
  // Y varias de golpe, sin orden.
  await reset();
  const other = await monthly();
  const crowd = new Polar([other]);
  await Promise.all(Array.from({ length: 5 }, () => lap(crowd)));
  await due();
  await Promise.all(Array.from({ length: 5 }, () => lap(crowd)));
  assertEquals(crowd.writes, ["devolver 599", "cancelar"]);
});

Deno.test("una vuelta lenta que perdió el turno no devuelve otra vez", async () => {
  await reset();
  const store = await monthly();
  const polar = new Polar([store]);
  let taken = false;
  // Lee las devoluciones, se duerme, y otra vuelta hace todo el trabajo.
  polar.after = async (method, path) => {
    if (taken || method !== "GET" || path !== "/refunds/") return;
    taken = true;
    await due();
    await lap(polar);
    // Lo que la lenta leyó ya no vale; sin la última puerta, pediría otra.
  };
  await lap(polar);
  assertEquals(polar.writes, ["devolver 599", "cancelar"]);
});

/** El proceso muere: desde ese punto no responde ni Polar ni la base. */
function dyingAfter(polar: Polar, method: string, path: string) {
  let dead = false;
  const die = () => {
    if (dead) throw new Error("proceso muerto");
  };
  polar.before = die;
  polar.after = (m, p) => {
    if (m === method && p.startsWith(path)) dead = true;
    die();
  };
  return {
    supabase: database(() => {
      die();
      return Promise.resolve();
    }),
    revive: () => {
      dead = false;
      polar.after = () => {};
    },
  };
}

Deno.test("corte entre devolver y cancelar: la siguiente vuelta solo cancela", async () => {
  await reset();
  const store = await monthly();
  const polar = new Polar([store]);
  const { supabase, revive } = dyingAfter(polar, "POST", "/refunds/");
  await assertRejects(() => lap(polar, supabase));
  assertEquals(polar.writes, ["devolver 599"]);
  assertEquals(store.subscription!.status, "active");
  revive();
  await lap(polar); // Aún tiene el turno la muerta: no hace nada.
  assertEquals(polar.writes, ["devolver 599"]);
  await due();
  await laps(polar, 3);
  assertEquals(polar.writes, ["devolver 599", "cancelar"]);
  assertEquals(await state(store), "refunded");
});

Deno.test("corte tras cancelar, antes de apuntarlo: no repite nada", async () => {
  await reset();
  const store = await monthly();
  const polar = new Polar([store]);
  const { supabase, revive } = dyingAfter(polar, "DELETE", "/subscriptions/");
  await assertRejects(() => lap(polar, supabase));
  revive();
  await due();
  await laps(polar, 2);
  assertEquals(polar.writes, ["devolver 599", "cancelar"]);
  assertEquals(await state(store), "refunded");
});

Deno.test("ligada a una cuenta antes de devolver: no se toca", async () => {
  const bind = async (store: Store) => {
    const owner = await account();
    await psql(
      `insert into public.billing_checkout_bindings(environment,provider_checkout_id,user_id,attempt_id,checkout_key,catalog_version)
 values('sandbox','${store.checkout}','${owner}',gen_random_uuid(),'pro_monthly','fixture')`,
    );
    return owner;
  };
  await reset();
  const early = await monthly();
  await bind(early);
  // Esta se liga cuando la vuelta ya la ha cogido y está leyendo Polar.
  const late = await monthly();
  const polar = new Polar([early, late]);
  let owner = "";
  polar.before = async (method, path) => {
    if (method === "GET" && path === "/disputes/" && !owner) {
      owner = await bind(late);
    }
  };
  await laps(polar, 3);
  assertEquals(polar.writes, []);
  assertEquals([await state(early), await state(late)], ["linked", "linked"]);
  // Y sigue el camino normal: da su licencia.
  await webhook("order.paid", late.orders[0]);
  await webhook("subscription.updated", {
    ...late.subscription!,
    modified_at: at(0),
  });
  assertEquals(await access(owner), "vantare.plan.pro");
});

Deno.test("lo que no se devuelve solo: avisa al dueño una vez y no toca Polar", async () => {
  const cases: [string, () => Promise<Store>][] = [
    ["compra_sin_cuenta_sin_checkout", async () => {
      const store = new Store();
      store.order({ checkout_id: null });
      await webhook("order.paid", store.orders[0]);
      return store;
    }],
    ["compra_sin_cuenta_fuera_de_catalogo", async () => {
      const store = new Store();
      store.order({ product_id: crypto.randomUUID() });
      await webhook("order.paid", store.orders[0]);
      return store;
    }],
    ["compra_sin_cuenta_anterior_al_corte", async () => {
      // Antigua, aunque su renovación sea de hoy y nunca la hubiéramos visto.
      const store = new Store().subscribe();
      store.subscription!.created_at = at(-40);
      store.order({ created_at: at(-40), checkout_id: null });
      store.order({ created_at: at(-1), checkout_id: null });
      await webhook("order.paid", store.orders[1]);
      return store;
    }],
    ["compra_sin_cuenta_en_disputa", async () => {
      const store = await monthly();
      store.dispute(store.orders[0], "lost");
      return store;
    }],
    ["compra_sin_cuenta_no_coincide", async () => {
      const store = await monthly();
      store.orders[0].organization_id = crypto.randomUUID();
      return store;
    }],
  ];
  for (const [code, make] of cases) {
    await reset();
    const store = await make();
    assertEquals(await notices(store, "compra_sin_cuenta"), "1", code);
    const polar = new Polar([store]);
    await laps(polar, 3);
    assertEquals(polar.writes, [], code);
    assertEquals([await state(store), await notices(store, code)], [
      "owner",
      "1",
    ], code);
  }
});

Deno.test("si Polar no deja devolver, cancela igual, reintenta y avisa al dueño", async () => {
  await reset();
  const store = await monthly();
  const polar = new Polar([store]);
  polar.before = (method, path) => {
    if (method === "POST" && path === "/refunds/") {
      throw new Error("polar_refund_http_403");
    }
  };
  await laps(polar, 2);
  assertEquals(polar.writes, ["cancelar"]);
  assertEquals(await notices(store, "devolucion_sin_cuenta_atascada"), "0");
  await laps(polar, 1);
  assertEquals(await notices(store, "devolucion_sin_cuenta_atascada"), "1");
  polar.before = () => {};
  await laps(polar, 2);
  assertEquals(polar.writes, ["cancelar", "devolver 599"]);
  assertEquals(await state(store), "refunded");
});

Deno.test("apagar el interruptor a media vuelta la para antes de mover dinero", async () => {
  await reset();
  const store = await monthly();
  const polar = new Polar([store]);
  polar.before = async (method, path) => {
    if (method === "GET" && path === "/disputes/") await policy(false, at(-10));
  };
  await laps(polar, 3);
  assertEquals(polar.writes, []);
  await policy(true, at(-10));
  polar.before = () => {};
  await laps(polar, 2);
  assertEquals(polar.writes, ["devolver 599", "cancelar"]);
});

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

Deno.test("la cola de compensaciones de siempre no se entera", async () => {
  assertEquals(
    await psql(`select count(*) from private.billing_checkout_compensations`),
    "0",
  );
});
