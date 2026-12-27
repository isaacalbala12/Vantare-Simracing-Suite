import { deepStrictEqual as assertEquals } from "node:assert/strict";
import { handleClerkWebhook } from "./index.ts";

const signingKey = "clerk-test-signing-key-32-bytes!!!";
const config = {
  issuer: "https://clerk.sandbox.invalid",
  signingSecret: "whsec_" + btoa(signingKey),
};
async function signedRequest(payload: unknown) {
  const body = JSON.stringify(payload);
  const id = "msg_default_cleanup";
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
    encoder.encode(`${id}.${timestamp}.${body}`),
  );
  return new Request("https://function.invalid", {
    method: "POST",
    body,
    headers: {
      "svix-id": id,
      "svix-timestamp": timestamp,
      "svix-signature": "v1," +
        btoa(String.fromCharCode(...new Uint8Array(signature))),
    },
  });
}

Deno.test("Clerk default cleaner drains fake RPC queues before ACK and retries on RPC failure", async () => {
  const originalGet = Deno.env.get;
  const originalFetch = globalThis.fetch;
  const calls: string[] = [];
  try {
    // Substitute lookup itself: never read or save any real environment values.
    Deno.env.get = (name) => {
      if (name === "SUPABASE_URL") return "https://storage.fixture.invalid";
      if (name === "SUPABASE_SERVICE_ROLE_KEY") return "synthetic-service-key";
      if (name === "POLAR_ENVIRONMENT") return "production";
      if (name === "POLAR_ACCESS_TOKEN") return "synthetic-polar-token";
      if (name === "POLAR_API_BASE_URL") return undefined;
      throw new Error("unexpected environment lookup: " + name);
    };
    for (const fail of [false, true]) {
      calls.length = 0;
      let pending = true;
      globalThis.fetch = async (input, init) => {
        const req = new Request(input, init);
        const url = new URL(req.url);
        if (url.origin === "https://api.polar.sh") {
          assertEquals(req.method, "GET");
          calls.push("polar_state");
          return Response.json({}, { status: 404 });
        }
        assertEquals(url.origin, "https://storage.fixture.invalid");
        const name = url.pathname.split("/").at(-1)!;
        calls.push(name);
        const args = await req.json();
        if (name === "evidence") {
          assertEquals(req.method, "DELETE");
          assertEquals(args, { prefixes: ["completed"] });
          return Response.json([]);
        }
        assertEquals(args.p_issuer, config.issuer);
        assertEquals(args.p_subject, "user_test");
        if (name === "clerk_deletion_uploads") {
          return fail
            ? Response.json({ message: "queue unavailable" }, { status: 503 })
            : Response.json([]);
        }
        if (name === "clerk_deletion_objects") {
          return Response.json(
            pending ? [{ bucket_id: "evidence", name: "completed" }] : [],
          );
        }
        if (name === "native_account_deletion") {
          assertEquals(args.p_mark, true);
          return Response.json({
            account_id: "30490000-0000-4000-8000-000000000001",
            deleted_at: "2026-12-26T00:00:00Z",
            subscriptions: [],
            checkouts: [],
          });
        }
        if (name === "clerk_deletion_completed") {
          assertEquals(args.p_names, ["completed"]);
          pending = false;
        } else {
          assertEquals(name, "apply_clerk_user_event");
        }
        return Response.json(true);
      };
      // Neither apply nor cleanup is injected: use both production defaults.
      const response = await handleClerkWebhook(
        await signedRequest({
          type: "user.deleted",
          timestamp: 1700000000000,
          data: { id: "user_test", deleted: true },
        }),
        { config },
      );
      assertEquals(response.status, fail ? 503 : 200);
      assertEquals(calls, [
        "apply_clerk_user_event",
        "native_account_deletion",
        "polar_state",
        "clerk_deletion_uploads",
        "clerk_deletion_objects",
        "evidence",
        "clerk_deletion_completed",
        "clerk_deletion_objects",
      ]);
      assertEquals(pending, false);
    }
  } finally {
    Deno.env.get = originalGet;
    globalThis.fetch = originalFetch;
  }
});
