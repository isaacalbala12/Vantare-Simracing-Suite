// Lo común a los recorridos de compras sin cuenta (#1506): PostgreSQL local por
// psql, un cliente de Supabase mínimo y las compras tal como las da Polar.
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
