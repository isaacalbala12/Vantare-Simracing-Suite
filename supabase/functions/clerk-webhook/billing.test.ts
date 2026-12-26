// Borrar el usuario desde la web de Clerk también tiene que dejar de cobrar.
import { deepStrictEqual as equal, ok } from "node:assert/strict";
import { handleClerkWebhook } from "./index.ts";
import { ISSUER, SUBJECT, world } from "../_shared/account-deletion-fixture.ts";

const signingKey = "clerk-test-signing-key-32-bytes!!!";
const config = { issuer: ISSUER, signingSecret: "whsec_" + btoa(signingKey) };

async function signed(type = "user.deleted") {
  const body = JSON.stringify({
    type,
    timestamp: 1700000000000,
    data: { id: SUBJECT, deleted: true, updated_at: 1700000000000 },
  });
  const timestamp = String(Math.floor(Date.now() / 1000));
  const encoder = new TextEncoder();
  const key = await crypto.subtle.importKey(
    "raw",
    encoder.encode(signingKey),
    { name: "HMAC", hash: "SHA-256" },
    false,
    ["sign"],
  );
  const signature = await crypto.subtle.sign(
    "HMAC",
    key,
    encoder.encode(`msg_billing.${timestamp}.${body}`),
  );
  return new Request("https://function.invalid", {
    method: "POST",
    body,
    headers: {
      "svix-id": "msg_billing",
      "svix-timestamp": timestamp,
      "svix-signature": "v1," +
        btoa(String.fromCharCode(...new Uint8Array(signature))),
    },
  });
}

async function deliver(w: ReturnType<typeof world>, type?: string) {
  const response = await handleClerkWebhook(await signed(type), {
    config,
    apply: () => {
      w.state.marked = true;
      return Promise.resolve();
    },
    cleanup: w.cleanup,
    billing: { environment: "production", polar: w.polar, store: w.store },
  });
  return response.status;
}

Deno.test("user.deleted cancela lo que consta y lo que Polar tiene activo", async () => {
  const w = world({ "sub-1": "active", "sub-sin-aviso": "active" });
  w.state.known = ["sub-1"];
  equal(await deliver(w), 200);
  equal(w.state.polar, { "sub-1": "canceled", "sub-sin-aviso": "canceled" });
  ok(!w.state.files);
  equal(w.state.log, [
    "polar_cancel started",
    "polar_cancel succeeded",
    "polar_cancel started",
    "polar_cancel succeeded",
  ]);
  // Una segunda entrega no cancela dos veces.
  w.state.calls.length = 0;
  equal(await deliver(w), 200);
  ok(!w.state.calls.some((call) => call.startsWith("DELETE")));
});

Deno.test("user.deleted pide reintento hasta que el cobro quede cancelado", async () => {
  for (const point of ["polar_state", "cancel:sub-1", "mark"]) {
    const w = world();
    w.state.fail.add(point);
    equal(await deliver(w), 503);
    equal(w.state.polar["sub-1"], "active");
    // El fallo del cobro no retiene el borrado de archivos.
    ok(!w.state.files);
    equal(await deliver(w), 200);
    equal(w.state.polar["sub-1"], "canceled");
  }
});

Deno.test("user.deleted con una compra pagable espera a que se resuelva", async () => {
  const w = world({});
  w.state.checkouts = { "checkout-1": "open" };
  equal(await deliver(w), 503);
  w.state.checkouts["checkout-1"] = "succeeded";
  w.state.polar["sub-pagada"] = "active";
  equal(await deliver(w), 200);
  equal(w.state.polar["sub-pagada"], "canceled");
});

Deno.test("los demás avisos de Clerk no tocan el cobro", async () => {
  const w = world();
  equal(await deliver(w, "user.updated"), 200);
  equal(w.state.polar["sub-1"], "active");
  ok(!w.state.calls.some((call) => call.includes("polar")));
});
