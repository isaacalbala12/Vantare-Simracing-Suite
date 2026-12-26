import { deepStrictEqual as equal, ok } from "node:assert/strict";
import { handleNativeAccount, type NativeAccountDeps } from "./index.ts";
import type { PlanRows } from "./plan.ts";
import {
  ACCOUNT,
  CONFIG,
  EMAIL,
  world,
} from "../_shared/account-deletion-fixture.ts";
import type { PolarProductMap } from "../_shared/mapping.ts";

type World = ReturnType<typeof world>;

const productMap = {
  product_id_to_checkout_key: {
    "product-month": "pro_monthly",
    "product-plus-year": "pro_plus_annual",
  },
} as unknown as PolarProductMap;

const EMPTY: PlanRows = { grants: [], roles: [], subscriptions: [] };

async function call(
  w: World,
  body: unknown,
  deps: NativeAccountDeps = {},
  method = "POST",
) {
  const response = await handleNativeAccount(
    new Request("https://function.invalid", {
      method,
      headers: {
        authorization: "Bearer token_fixture",
        "content-type": "application/json",
      },
      ...(method === "POST" ? { body: JSON.stringify(body) } : {}),
    }),
    {
      config: CONFIG,
      fetch: w.fetch,
      environment: "production",
      polar: w.polar,
      productMap,
      resolve: () => Promise.resolve(ACCOUNT),
      planRows: () => Promise.resolve(EMPTY),
      store: w.store,
      cleanup: w.cleanup,
      ...deps,
    },
  );
  equal(response.headers.get("cache-control"), "no-store");
  return { status: response.status, body: await response.json() };
}
const remove = (w: World, email = EMAIL, deps: NativeAccountDeps = {}) =>
  call(w, { action: "delete", confirmEmail: email }, deps);
const done = { status: 200, body: { version: 1, deleted: true } };
const failed = (status: number, code: string) => ({
  status,
  body: { version: 1, code },
});
const complete = (w: World) => {
  ok(w.state.marked);
  ok(Object.values(w.state.polar).every((status) => status === "canceled"));
  ok(!w.state.files);
  ok(!w.state.clerkUser);
};
const deletes = (w: World, id: string) =>
  w.state.calls.filter((c) =>
    c === `DELETE api.polar.sh/v1/subscriptions/${id}`
  ).length;

Deno.test("get devuelve correo, nombre, formas de entrar y plan gratis", async () => {
  equal(await call(world(), { action: "get" }), {
    status: 200,
    body: {
      version: 1,
      email: EMAIL,
      name: "Piloto Prueba",
      signIn: { google: true, discord: false, password: true },
      plan: {
        kind: "free",
        interval: null,
        paidUntil: null,
        renews: false,
        amountCents: null,
        currency: null,
      },
    },
  });
});

const grant = (capability: string, valid_until: string | null = null) => ({
  capability,
  valid_until,
});
const subscription = (product: string, cancel = false) => ({
  provider_subscription_id: "sub-1",
  provider_product_id: product,
  status: "active",
  current_period_end: "2099-01-01T00:00:00+00:00",
  cancel_at_period_end: cancel,
});
const plan = async (rows: Partial<PlanRows>, w = world()) =>
  (await call(w, { action: "get" }, {
    planRows: () => Promise.resolve({ ...EMPTY, ...rows }),
  })).body.plan;

Deno.test("get: cada plan sale de nuestra base y el precio de Polar", async () => {
  const paid = {
    paidUntil: "2099-01-01T00:00:00.000Z",
    amountCents: 599,
    currency: "eur",
  };
  equal(
    await plan({
      grants: [grant("vantare.plan.pro")],
      subscriptions: [subscription("product-month")],
    }),
    { kind: "pro", interval: "month", renews: true, ...paid },
  );
  equal(
    await plan({
      grants: [grant("vantare.plan.pro")],
      subscriptions: [subscription("product-plus-year", true)],
    }),
    { kind: "proPlus", interval: "year", renews: false, ...paid },
  );
  const none = {
    interval: null,
    paidUntil: null,
    renews: false,
    amountCents: null,
    currency: null,
  };
  equal(
    await plan({
      grants: [grant("vantare.plan.founders"), grant("vantare.plan.pro")],
    }),
    { kind: "founders", ...none },
  );
  equal(await plan({ roles: [{ role: "tester", expires_at: null }] }), {
    kind: "tester",
    ...none,
  });
  equal(
    await plan({
      grants: [grant("vantare.plan.pro", "2020-01-01T00:00:00Z")],
      roles: [{ role: "tester", expires_at: "2020-01-01T00:00:00Z" }],
    }),
    { kind: "free", ...none },
  );
});

Deno.test("get: si Polar no responde, solo el precio va a null", async () => {
  const w = world();
  const polar = {
    ...w.polar,
    fetchFn:
      (() => Promise.reject(new TypeError("down"))) as unknown as typeof fetch,
  };
  const answer = await call(w, { action: "get" }, {
    polar,
    planRows: () =>
      Promise.resolve({
        ...EMPTY,
        grants: [grant("vantare.plan.pro")],
        subscriptions: [subscription("product-month")],
      }),
  });
  equal(answer.status, 200);
  equal(answer.body.email, EMAIL);
  equal(answer.body.plan, {
    kind: "pro",
    interval: "month",
    paidUntil: "2099-01-01T00:00:00.000Z",
    renews: true,
    amountCents: null,
    currency: null,
  });
});

Deno.test("get: una cuenta marcada sin terminar lo dice", async () => {
  equal(
    await call(world(), { action: "get" }, {
      resolve: () => Promise.reject({ message: "account_deleted" }),
    }),
    failed(409, "account_deleted"),
  );
});

Deno.test("cuerpo exacto: ni campos de más, ni identidad en el cuerpo", async () => {
  const w = world();
  for (
    const body of [
      { action: "get", subject: "user_other" },
      { action: "delete" },
      { action: "delete", confirmEmail: EMAIL, account_id: ACCOUNT },
      { action: "rename", name: "x" },
      { action: "delete", confirmEmail: 1 },
    ]
  ) equal(await call(w, body), failed(400, "invalid_request"));
  equal(
    await call(w, null, {}, "GET"),
    failed(405, "method_not_allowed"),
  );
  equal(w.state.calls, []);
});

Deno.test("correo que no coincide, cuenta bloqueada y sesión sin usuario no tocan nada", async () => {
  const w = world();
  equal(
    await remove(w, "otro@example.invalid"),
    failed(422, "confirmation_mismatch"),
  );
  w.state.banned = true;
  equal(await remove(w), failed(403, "forbidden"));
  w.state.banned = false;
  w.state.clerkUser = false;
  equal(await remove(w), failed(401, "unauthorized"));
  ok(!w.state.marked && !w.state.calls.some((c) => c.startsWith("rpc")));
});

Deno.test("el dueño, el bloqueo en nuestra base y el cupo se respetan", async () => {
  for (
    const [message, status, code] of [
      ["account_protected", 409, "account_protected"],
      ["native_account_blocked", 403, "forbidden"],
      ["rate_limited", 429, "rate_limited"],
    ] as const
  ) {
    const w = world();
    const { deletionStore } = await import("../_shared/account-deletion.ts");
    equal(
      await remove(w, EMAIL, {
        store: deletionStore(() =>
          Promise.resolve({ data: null, error: { message } })
        ),
      }),
      failed(status, code),
    );
    ok(!w.state.calls.some((c) => c.startsWith("DELETE")));
  }
});

Deno.test("borrado entero: el correo admite mayúsculas y Clerk va lo último", async () => {
  const w = world();
  equal(await remove(w, ` ${EMAIL.toUpperCase()} `), done);
  complete(w);
  const order = w.state.calls.filter((c) =>
    c.startsWith("DELETE") || c === "cleanup" || c.endsWith("mark")
  );
  equal(order, [
    "rpc native_account_deletion mark",
    "DELETE api.polar.sh/v1/subscriptions/sub-1",
    "cleanup",
    `DELETE api.clerk.com/v1/users/user_3049000000000000000000000AB`,
  ]);
  equal(w.state.log, [
    "polar_cancel started",
    "polar_cancel succeeded",
    "storage_cleanup started",
    "storage_cleanup succeeded",
    "clerk_delete started",
    "clerk_delete succeeded",
  ]);
});

// Cada corte: falla sin decir «borrada» y repetirlo termina sin duplicar.
for (
  const [point, code, markedAfter] of [
    ["check", "bridge_unavailable", false],
    ["mark", "bridge_unavailable", false],
    ["polar_state", "deletion_incomplete", true],
    ["cancel:sub-2", "deletion_incomplete", true],
    ["note:polar_cancel", "deletion_incomplete", true],
    ["clerk", "deletion_incomplete", true],
    ["cleanup", "deletion_incomplete", true],
    ["note:clerk_delete", "deletion_incomplete", true],
  ] as const
) {
  Deno.test(`corte en ${point}: repetir termina el trabajo`, async () => {
    const w = world({ "sub-1": "active", "sub-2": "active" });
    w.state.fail.add(point);
    equal(await remove(w), failed(503, code));
    equal(w.state.marked, markedAfter);
    ok(w.state.clerkUser, "la persona puede volver a pedirlo");
    equal(await remove(w), done);
    complete(w);
    // Lo ya cancelado no se vuelve a cancelar.
    equal(deletes(w, "sub-1"), 1);
    equal(deletes(w, "sub-2"), point === "cancel:sub-2" ? 2 : 1);
  });
}

Deno.test("respuesta perdida tras Clerk: ya está todo hecho y la sesión no vale", async () => {
  const w = world();
  w.state.fail.add("clerk_lost");
  equal(await remove(w), failed(503, "deletion_incomplete"));
  complete(w);
  equal(await remove(w), failed(401, "unauthorized"));
});

Deno.test("mientras el cobro siga vivo nunca se contesta borrada", async () => {
  const w = world();
  for (let attempt = 0; attempt < 3; attempt++) {
    w.state.fail.add("cancel:sub-1");
    equal(await remove(w), failed(503, "deletion_incomplete"));
    ok(w.state.clerkUser && w.state.polar["sub-1"] === "active");
  }
});

Deno.test("Founders sin suscripción y sin cliente en Polar", async () => {
  for (const customer of [true, false]) {
    const w = world({});
    w.state.customer = customer;
    equal(await remove(w), done);
    ok(!w.state.clerkUser);
  }
});

Deno.test("compra terminada cuyo aviso aún no ha llegado se cancela", async () => {
  const w = world({ "sub-nueva": "active" });
  w.state.known = [];
  w.state.checkouts = { "checkout-1": "succeeded" };
  equal(await remove(w), done);
  equal(w.state.polar["sub-nueva"], "canceled");
});

Deno.test("compra todavía pagable: no se borra hasta que caduque", async () => {
  for (const status of ["open", "confirmed"]) {
    const w = world();
    w.state.checkouts = { "checkout-1": status };
    equal(await remove(w), failed(409, "checkout_pending"));
    ok(!w.state.marked && w.state.polar["sub-1"] === "active");
    w.state.checkouts["checkout-1"] = "expired";
    equal(await remove(w), done);
  }
});

Deno.test("dos peticiones a la vez: ninguna cobra de más y acaban en borrada", async () => {
  const w = world({ "sub-1": "active", "sub-2": "active" });
  const answers = await Promise.all([remove(w), remove(w)]);
  equal(answers, [done, done]);
  complete(w);
});
