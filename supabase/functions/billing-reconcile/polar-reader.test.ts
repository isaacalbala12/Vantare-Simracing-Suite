import {
  assertEquals,
  assertRejects,
} from "https://deno.land/std@0.224.0/assert/mod.ts";
import { createPolarReader } from "./polar-reader.ts";

Deno.test("#1506 el lector de Polar solo hace GET al entorno del catálogo y recorre las páginas", async () => {
  const seen: string[] = [];
  const reader = createPolarReader(
    "sandbox",
    "fixture",
    ((input: string, init: RequestInit) => {
      seen.push(`${init.method ?? "GET"} ${init.body ?? ""}${input}`);
      if (input.includes("/subscriptions/")) {
        return Promise.resolve(new Response("{}", { status: 404 }));
      }
      const page = new URL(input).searchParams.get("page");
      return Promise.resolve(
        Response.json({ items: [{ id: page }], pagination: { max_page: 2 } }),
      );
    }) as typeof fetch,
  );
  assertEquals(await reader.get("/subscriptions/x"), null);
  assertEquals(await reader.list("/orders/", { customer_id: "c" }), [
    { id: "1" },
    { id: "2" },
  ]);
  assertEquals(
    seen.every((call) =>
      call.startsWith("GET https://sandbox-api.polar.sh/v1/")
    ),
    true,
  );
  const down = createPolarReader(
    "sandbox",
    "fixture",
    () => Promise.resolve(new Response("", { status: 500 })),
  );
  await assertRejects(() => down.get("/orders/x"), Error, "polar_http_500");
});
