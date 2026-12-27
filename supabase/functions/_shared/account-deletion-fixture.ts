// Dobles de Clerk, Polar y las dos RPC de borrado. Sin red, entorno ni claves.
import { deletionStore } from "./account-deletion.ts";

export const ISSUER = "https://clerk.fixture.invalid";
export const SUBJECT = "user_3049000000000000000000000AB";
export const ACCOUNT = "30490000-0000-4000-8000-000000000001";
export const EMAIL = "piloto@example.invalid";
export const CONFIG = {
  secretKey: "sk_fixture",
  clientId: "client_fixture",
  issuer: ISSUER,
};

export function world(
  subscriptions: Record<string, string> = { "sub-1": "active" },
) {
  const state = {
    // Lo que sabe nuestra base y lo que de verdad hay en Polar.
    known: Object.keys(subscriptions),
    polar: { ...subscriptions } as Record<string, string>,
    checkouts: {} as Record<string, string>,
    customer: true,
    marked: false,
    clerkUser: true,
    banned: false,
    files: true,
    fail: new Set<string>(),
    calls: [] as string[],
    log: [] as string[],
  };
  const once = (point: string) => state.fail.delete(point);

  const fetchFn = ((input: string | URL | Request, init?: RequestInit) => {
    const request = new Request(input, init);
    const url = new URL(request.url);
    const call = `${request.method} ${url.hostname}${url.pathname}`;
    state.calls.push(call);
    const json = (value: unknown, status = 200) =>
      Promise.resolve(Response.json(value, { status }));
    if (url.hostname === "api.clerk.com") {
      if (url.pathname.endsWith("/verify")) {
        if (!state.clerkUser) return json({}, 404);
        return json({
          object: "clerk_idp_oauth_access_token",
          client_id: CONFIG.clientId,
          subject: SUBJECT,
          scopes: ["openid", "profile"],
          revoked: false,
          expired: false,
          expiration: Date.now() / 1000 + 600,
        });
      }
      if (request.method === "DELETE") {
        if (once("clerk")) return json({}, 500);
        const status = state.clerkUser ? 200 : 404;
        state.clerkUser = false;
        // Clerk borra y la respuesta se pierde.
        if (once("clerk_lost")) {
          return Promise.reject(new TypeError("connection reset"));
        }
        return json({}, status);
      }
      if (!state.clerkUser) return json({}, 404);
      return json({
        id: SUBJECT,
        banned: state.banned,
        locked: false,
        primary_email_address_id: "mail_1",
        email_addresses: [{ id: "mail_1", email_address: EMAIL }],
        first_name: "Piloto",
        last_name: "Prueba",
        created_at: 1,
        last_sign_in_at: 1,
        password_enabled: true,
        external_accounts: [
          { provider: "oauth_google", verification: { status: "verified" } },
          { provider: "oauth_discord", verification: { status: "unverified" } },
        ],
      });
    }
    const path = url.pathname.replace("/v1", "");
    if (path.startsWith("/customers/external/")) {
      if (once("polar_state")) return json({}, 500);
      if (!state.customer) return json({}, 404);
      return json({
        id: "customer-1",
        external_id: ACCOUNT,
        active_subscriptions: Object.entries(state.polar)
          .filter(([, status]) => status === "active")
          .map(([id]) => ({
            id,
            product_id: "product-1",
            status: "active",
            modified_at: "2026-12-01T00:00:00Z",
          })),
        granted_benefits: [],
      });
    }
    if (path.startsWith("/checkouts/")) {
      const id = path.split("/")[2];
      return state.checkouts[id]
        ? json({ id, status: state.checkouts[id] })
        : json({}, 404);
    }
    const id = path.split("/")[2];
    if (!state.polar[id]) return json({}, 404);
    if (request.method === "DELETE") {
      if (once(`cancel:${id}`)) return json({}, 500);
      if (state.polar[id] === "canceled") return json({}, 403);
      state.polar[id] = "canceled";
    }
    return json({
      id,
      status: state.polar[id],
      amount: 599,
      currency: "eur",
    });
  }) as typeof fetch;

  const rpc = (name: string, args: Record<string, unknown>) => {
    state.calls.push(`rpc ${name}${args.p_mark ? " mark" : ""}`);
    const ok = (data: unknown) => Promise.resolve({ data, error: null });
    const no = (message: string) =>
      Promise.resolve({ data: null, error: { message } });
    if (name === "native_account_deletion_note") {
      if (once(`note:${args.p_kind}`)) return no("unavailable");
      state.log.push(`${args.p_kind} ${args.p_outcome}`);
      return ok(state.marked);
    }
    if (once(args.p_mark ? "mark" : "check")) return no("unavailable");
    if (args.p_mark) state.marked = true;
    return ok({
      account_id: ACCOUNT,
      deleted_at: state.marked ? "2026-12-26T00:00:00Z" : null,
      subscriptions: state.known,
      checkouts: Object.keys(state.checkouts),
    });
  };

  return {
    state,
    fetch: fetchFn,
    store: deletionStore(rpc),
    polar: {
      fetchFn,
      getAccessToken: () => "polar_fixture",
      getBaseUrl: () => "https://api.polar.sh/v1",
      maxRateLimitRetries: 0,
    },
    cleanup: () => {
      state.calls.push("cleanup");
      if (once("cleanup")) {
        return Promise.reject(new Error("cleanup_retry_required"));
      }
      state.files = false;
      return Promise.resolve();
    },
  };
}
