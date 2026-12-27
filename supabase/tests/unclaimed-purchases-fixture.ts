// Lo común a los recorridos de compras sin cuenta (#1506): PostgreSQL local por
// psql, un cliente de Supabase mínimo y las compras tal como las da Polar.
import { assertEquals } from "https://deno.land/std@0.224.0/assert/mod.ts";
import type { SupabaseClient } from "https://esm.sh/@supabase/supabase-js@2.45.0";
import { loadPolarProductMap } from "../functions/_shared/mapping.ts";
import {
  FULL_SANDBOX_PRODUCT_MAP_JSON,
  SANDBOX_IDS,
  withFounders,
} from "../functions/_shared/test-fixtures.ts";
import {
  reconcilePage,
  type Resource,
} from "../functions/billing-reconcile/worker.ts";
import { createPolarRefundClient } from "../functions/billing-reconcile/checkout-compensation.ts";
import { createPolarReader } from "../functions/billing-reconcile/polar-reader.ts";
import { runUnclaimedRefundMails } from "../functions/billing-reconcile/unclaimed-refund-mail.ts";
import { runUnclaimedRefunds } from "../functions/billing-reconcile/unclaimed-refunds.ts";
import { processPolarWebhookEvent } from "../functions/billing-webhook/process.ts";

export type Json = Record<string, unknown>;
const PSQL = Deno.env.get("UNCLAIMED_PSQL")!;
const PORT = Deno.env.get("UNCLAIMED_PORT")!;
const DATABASE = Deno.env.get("UNCLAIMED_DB") ?? "postgres";
export const EMAIL = "comprador-secreto@example.invalid";
export const NAME = "Nombre Secreto";

// ---- Base de datos -------------------------------------------------------
export async function psql(statement: string, role?: string): Promise<string> {
  const output = await new Deno.Command(PSQL, {
    args: [
      ...["-X", "-q", "-At", "-h", "127.0.0.1", "-p", PORT, "-U", "postgres"],
      ...["-d", DATABASE, "-v", "ON_ERROR_STOP=1", "-v", "VERBOSITY=verbose"],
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
export function database(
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
export const FOUNDERS = "00000000-0000-4000-8000-000000001661";
const loaded = loadPolarProductMap(
  withFounders(FULL_SANDBOX_PRODUCT_MAP_JSON),
  {
    environment: "sandbox",
    trialAntiAbuseConfirmed: true,
  },
);
if (!loaded.ok) throw new Error(loaded.message);
export const map = loaded.map;
export const at = (days: number) =>
  new Date(Date.now() + days * 86_400_000).toISOString();

export class Store {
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
}

// ---- Piezas --------------------------------------------------------------
export const processDeps = {
  loadMap: () => loaded,
  foundersPaymentAllowed: async (paidAt: string) =>
    await psql(
      `select public.billing_founders_payment_allowed('sandbox','${paidAt}')`,
    ) === "t",
};
export async function account(): Promise<string> {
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
export const erase = (id: string) =>
  psql(`select public.apply_clerk_user_event('delete-${id}',repeat('c',64),
 'https://unclaimed-purchases.clerk.invalid','user_${
    id.replaceAll("-", "")
  }','user.deleted',now(),null)`);
export const webhook = (type: string, data: Json) =>
  processPolarWebhookEvent(
    { type, data: structuredClone(data) },
    `wh_${crypto.randomUUID()}`,
    { ...processDeps, supabase: database() },
  );
export const reconcile = (resource: Resource, items: Json[]) =>
  reconcilePage({
    cursor: { resource, page: 1 },
    page: { items: structuredClone(items), maxPage: 1 },
    environment: "sandbox",
    supabase: database(),
    processDeps,
  });
/** Aún en espera del reintento: se adelanta el reloj de la bandeja. */
export const skipBackoff = () =>
  psql(
    "update public.billing_webhook_inbox set next_attempt_at=now() where status='failed'",
  );
export const access = (id: string) =>
  psql(
    `select coalesce(string_agg(distinct capability,',' order by capability),'')
 from public.billing_effective_access_grants where user_id='${id}' and environment='sandbox'
  and status='active' and (valid_until is null or valid_until>now())`,
  );

// ---- Devolución ----------------------------------------------------------
/** Polar en memoria con lo que usa este circuito. */
export class Polar {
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
export class Brevo {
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

export const lap = async (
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
export const due = () =>
  psql(`update private.billing_unclaimed_refunds set next_attempt_at=now(),
 lease_until=case when lease_until is null then null else now() end where state='refunding';
update private.billing_unclaimed_mails set next_attempt_at=now(),
 lease_until=case when lease_until is null then null else now() end where state='pending'`);
export const laps = async (
  polar: Polar,
  count: number,
  brevo = new Brevo(),
) => {
  for (let i = 0; i < count; i++) {
    await lap(polar, database(), brevo);
    await due();
  }
};
export const policy = (enabled: boolean, cutoff: string | null) =>
  psql(`update private.billing_unclaimed_refund_policy set enabled=${enabled},
 cutoff_at=${cutoff ? `'${cutoff}'` : "null"} where environment='sandbox'`);
export const state = (store: Store) =>
  psql(
    `select coalesce(max(state),'nada') from private.billing_unclaimed_refunds
 where purchase_id='${store.purchaseId}'`,
  );
export const notices = (store: Store, code: string) =>
  psql(
    `select count(*) from private.billing_owner_notices where correlation_hash=
 encode(sha256(convert_to('${store.purchaseId}:${code}','UTF8')),'hex')`,
  );
/** Cada prueba empieza sin compras ajenas en la cola. */
export const reset = async (
  enabled = true,
  cutoff: string | null = at(-10),
) => {
  await psql(`delete from private.billing_unclaimed_mails;
delete from private.billing_unclaimed_refunds;
delete from private.billing_unclaimed_purchases;`);
  await policy(enabled, cutoff);
};
export async function monthly(): Promise<Store> {
  const store = new Store().subscribe();
  store.order();
  await webhook("subscription.active", store.subscription!);
  await webhook("order.paid", store.orders[0]);
  return store;
}
export const dump = () =>
  psql(`select jsonb_build_array(
 (select jsonb_agg(to_jsonb(u) order by u.resource_id) from private.billing_unclaimed_purchases u),
 (select count(*) from private.billing_unclaimed_refunds),
 (select count(*) from private.billing_owner_notices),
 (select count(*) from private.billing_checkout_compensations))`);
