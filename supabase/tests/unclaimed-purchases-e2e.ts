// Recorrido entero de una compra sin cuenta (#1506): funciones Edge y guion
// reales contra PostgreSQL local. Polar es un doble en memoria y solo de lectura.
// Lo lanza run-unclaimed-purchases-local.py; nunca recibe una base de fuera.
import {
  assert,
  assertEquals,
  assertStringIncludes,
} from "https://deno.land/std@0.224.0/assert/mod.ts";
import type { SupabaseClient } from "https://esm.sh/@supabase/supabase-js@2.45.0";
import { loadPolarProductMap } from "../functions/_shared/mapping.ts";
import {
  FULL_SANDBOX_PRODUCT_MAP_JSON,
  SANDBOX_IDS,
  withFounders,
} from "../functions/_shared/test-fixtures.ts";
import { isManualPurchase } from "../functions/_shared/unclaimed-purchases.ts";
import type {
  ClaimDeps,
  PolarReader,
} from "../functions/billing-reconcile/assign-unclaimed.ts";
import {
  reconcilePage,
  type Resource,
} from "../functions/billing-reconcile/worker.ts";
import { processPolarWebhookEvent } from "../functions/billing-webhook/process.ts";
import { main } from "../functions/scripts/assign-unclaimed-purchase.ts";

type Json = Record<string, unknown>;
const PSQL = Deno.env.get("UNCLAIMED_PSQL")!;
const PORT = Deno.env.get("UNCLAIMED_PORT")!;
const EMAIL = "comprador-secreto@example.invalid";
const NAME = "Nombre Secreto";

// ---- Base de datos -------------------------------------------------------
async function psql(statement: string, role?: string): Promise<string> {
  const output = await new Deno.Command(PSQL, {
    args: [
      ...["-X", "-q", "-At", "-h", "127.0.0.1", "-p", PORT, "-U", "postgres"],
      ...["-d", "postgres", "-v", "ON_ERROR_STOP=1", "-v", "VERBOSITY=verbose"],
      ...(role ? ["-c", `set role ${role}`] : []),
      ...["-c", statement],
    ],
  }).output();
  const decode = new TextDecoder();
  if (!output.success) {
    const message = decode.decode(output.stderr);
    throw Object.assign(new Error(message), {
      code: message.match(/(?:ERROR|FATAL):\s+([0-9A-Z]{5}):/)?.[1] ?? "psql",
    });
  }
  return decode.decode(output.stdout).trim();
}
const quote = (value: unknown): string =>
  value === null || value === undefined
    ? "null"
    : `'${
      (typeof value === "object" ? JSON.stringify(value) : String(value))
        .replaceAll("'", "''")
    }'`;
const literal = (value: unknown, type = ""): string =>
  Array.isArray(value) && type.endsWith("[]")
    ? `array[${value.map(quote).join(",")}]::${type}`
    : quote(value) + (type ? `::${type}` : "");

type Signature = {
  types: Record<string, string>;
  rows: boolean;
  void: boolean;
};
const signatures = new Map<string, Signature>();
/** Hay nombres con dos versiones: se elige por los argumentos, como PostgREST. */
async function signature(name: string, args: string[]): Promise<Signature> {
  const key = `${name}(${args})`;
  if (!signatures.has(key)) {
    const found = JSON.parse(
      await psql(`select json_build_object(
        'rows', p.proretset, 'void', p.prorettype='void'::regtype,
        'types', (select coalesce(json_object_agg(p.proargnames[i],
          format_type(p.proargtypes[i-1],null)),'{}') from generate_series(1,p.pronargs) i))
        from pg_proc p where p.pronamespace='public'::regnamespace and p.proname=${
        quote(name)
      } and p.proargnames[1:p.pronargs] @> ${literal(args, "text[]")}
        order by p.pronargs limit 1`),
    );
    signatures.set(key, found);
  }
  return signatures.get(key)!;
}
/** Lo justo del cliente de Supabase que usa este recorrido, como service_role. */
function database(
  before: (rpc: string) => Promise<void> = () => Promise.resolve(),
  after: (rpc: string) => Promise<void> = () => Promise.resolve(),
): SupabaseClient {
  const answer = async (statement: string) => {
    try {
      const text = await psql(statement, "service_role");
      return { data: text ? JSON.parse(text) : null, error: null };
    } catch (error) {
      return { data: null, error: error as Error & { code: string } };
    }
  };
  return {
    async rpc(name: string, args: Json) {
      await before(name);
      const given = Object.entries(args).filter(([, value]) =>
        value !== undefined
      );
      const known = await signature(name, given.map(([key]) => key));
      const call = `public.${name}(${
        given.map((
          [key, value],
        ) => `${key} => ${literal(value, known.types[key])}`).join(",")
      })`;
      const result = await answer(
        known.rows
          ? `select coalesce(jsonb_agg(to_jsonb(r)),'[]') from (select * from ${call}) r`
          : known.void
          ? `select ${call}`
          : `select to_jsonb(${call})`,
      );
      if (!result.error) await after(name);
      return result;
    },
    from(table: string) {
      const filters: string[] = [];
      let columns = "*";
      const rows = () =>
        `select coalesce(jsonb_agg(to_jsonb(r)),'[]') from (select ${columns} from public.${table}${
          filters.length ? ` where ${filters.join(" and ")}` : ""
        }) r`;
      const write = (row: Json, conflict = "") => {
        const entries = Object.entries(row).filter(([, v]) => v !== undefined);
        return answer(
          `insert into public.${table}(${
            entries.map(([k]) => k).join(",")
          }) values(${entries.map(([, v]) => literal(v)).join(",")})` +
            (conflict &&
              ` on conflict(${conflict}) do update set ${
                entries.map(([k]) => `${k}=excluded.${k}`).join(",")
              }`),
        );
      };
      const chain = {
        select(value: string) {
          columns = value;
          return chain;
        },
        eq(column: string, value: unknown) {
          filters.push(`${column}=${quote(value)}`);
          return chain;
        },
        async maybeSingle() {
          const result = await answer(rows());
          return { data: result.data?.[0] ?? null, error: result.error };
        },
        insert: (row: Json) => write(row),
        upsert: (row: Json, options: { onConflict: string }) =>
          write(row, options.onConflict),
        then: (done: (value: unknown) => unknown) => answer(rows()).then(done),
      };
      return chain;
    },
  } as unknown as SupabaseClient;
}

// ---- Polar ---------------------------------------------------------------
const FOUNDERS = "00000000-0000-4000-8000-000000001661";
const loaded = loadPolarProductMap(
  withFounders(FULL_SANDBOX_PRODUCT_MAP_JSON),
  {
    environment: "sandbox",
    trialAntiAbuseConfirmed: true,
  },
);
if (!loaded.ok) throw new Error(loaded.message);
const map = loaded.map;
const at = (days: number) =>
  new Date(Date.now() + days * 86_400_000).toISOString();

class Store {
  readonly customer = crypto.randomUUID();
  readonly checkout = crypto.randomUUID();
  subscription: Json | null = null;
  orders: Json[] = [];
  refunds: Json[] = [];
  disputes: Json[] = [];

  /** Los datos personales van en cada respuesta, como en Polar. */
  private base(product: string): Json {
    return {
      id: crypto.randomUUID(),
      organization_id: map.organization_id,
      product_id: product,
      customer_id: this.customer,
      checkout_id: this.checkout,
      customer: { id: this.customer, email: EMAIL, name: NAME },
      metadata: {},
      currency: "eur",
    };
  }
  subscribe(status = "active", product: string = SANDBOX_IDS.proProduct) {
    this.subscription = {
      ...this.base(product),
      status,
      started_at: at(-1),
      created_at: at(-1),
      modified_at: at(-1),
      current_period_start: at(-1),
      current_period_end: at(29),
      cancel_at_period_end: false,
    };
    return this;
  }
  order(changes: Json = {}): Json {
    const order = {
      ...this.base(
        String(this.subscription?.product_id ?? SANDBOX_IDS.proProduct),
      ),
      status: "paid",
      paid: true,
      billing_reason: this.subscription ? "subscription_create" : "purchase",
      subscription_id: this.subscription?.id ?? null,
      net_amount: 599,
      tax_amount: 126,
      total_amount: 725,
      discount_amount: 0,
      applied_balance_amount: 0,
      refunded_amount: 0,
      refunded_tax_amount: 0,
      created_at: at(-1),
      paid_at: at(-1),
      modified_at: at(-1),
      items: [{
        product_price_id: SANDBOX_IDS.proPrice,
        proration: false,
        start_timestamp: at(-1),
        end_timestamp: at(29),
      }],
      ...changes,
    };
    this.orders.push(order);
    return order;
  }
  refund(order: Json, amount: number, days = -0.5): Json {
    const refund = {
      id: crypto.randomUUID(),
      organization_id: map.organization_id,
      order_id: order.id,
      status: "succeeded",
      amount,
      tax_amount: Math.round(amount * 0.21),
      currency: "eur",
      created_at: at(days),
      modified_at: at(days),
    };
    this.refunds.push(refund);
    const total = Number(order.refunded_amount) + amount;
    Object.assign(order, {
      refunded_amount: total,
      refunded_tax_amount: Number(order.refunded_tax_amount) +
        refund.tax_amount,
      status: total === order.net_amount ? "refunded" : "partially_refunded",
      modified_at: at(days),
    });
    return refund;
  }
  dispute(order: Json, status: string, days = -0.4): Json {
    const dispute = {
      id: crypto.randomUUID(),
      organization_id: map.organization_id,
      order_id: order.id,
      status,
      created_at: at(days),
      modified_at: at(days),
    };
    this.disputes.push(dispute);
    return dispute;
  }
  get purchaseId(): string {
    return String((this.subscription ?? this.orders[0]).id);
  }
  reader: PolarReader = {
    get: () => Promise.resolve(structuredClone(this.subscription)),
    list: (path) =>
      Promise.resolve(structuredClone(
        path === "/orders/"
          ? this.orders
          : path === "/refunds/"
          ? this.refunds
          : this.disputes,
      )),
  };
}

// ---- Piezas --------------------------------------------------------------
const processDeps = {
  loadMap: () => loaded,
  foundersPaymentAllowed: async (paidAt: string) =>
    await psql(
      `select public.billing_founders_payment_allowed('sandbox','${paidAt}')`,
    ) === "t",
};
const claimDeps = (store: Store, supabase = database()): ClaimDeps => ({
  supabase,
  polar: store.reader,
  map,
  processDeps,
  foundersAllowed: processDeps.foundersPaymentAllowed,
});
async function account(): Promise<string> {
  const id = crypto.randomUUID();
  await psql(
    `insert into public.profiles(id,email) values('${id}','${id}@example.invalid');
insert into public.account_identities(issuer,subject,account_id,user_event_at)
 values('https://unclaimed-purchases.clerk.invalid','user_${
      id.replaceAll("-", "")
    }','${id}','2026-12-01')`,
  );
  return id;
}
const erase = (id: string) =>
  psql(`select public.apply_clerk_user_event('delete-${id}',repeat('c',64),
 'https://unclaimed-purchases.clerk.invalid','user_${
    id.replaceAll("-", "")
  }','user.deleted',now(),null)`);
const webhook = (type: string, data: Json) =>
  processPolarWebhookEvent(
    { type, data: structuredClone(data) },
    `wh_${crypto.randomUUID()}`,
    { ...processDeps, supabase: database() },
  );
const reconcile = (resource: Resource, items: Json[]) =>
  reconcilePage({
    cursor: { resource, page: 1 },
    page: { items: structuredClone(items), maxPage: 1 },
    environment: "sandbox",
    supabase: database(),
    processDeps,
  });
/** Aún en espera del reintento: se adelanta el reloj de la bandeja. */
const skipBackoff = () =>
  psql(
    "update public.billing_webhook_inbox set next_attempt_at=now() where status='failed'",
  );
const access = (id: string) =>
  psql(
    `select coalesce(string_agg(distinct capability,',' order by capability),'')
 from public.billing_effective_access_grants where user_id='${id}' and environment='sandbox'
  and status='active' and (valid_until is null or valid_until>now())`,
  );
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
