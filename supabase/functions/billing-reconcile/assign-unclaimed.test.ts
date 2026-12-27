import {
  assertEquals,
  assertRejects,
  assertStringIncludes,
  assertThrows,
} from "https://deno.land/std@0.224.0/assert/mod.ts";
import { loadPolarProductMap } from "../_shared/mapping.ts";
import { VALID_POLAR_PRODUCT_MAP_JSON } from "../_shared/test-fixtures.ts";
import { main, parseArguments } from "../scripts/assign-unclaimed-purchase.ts";
import type { ClaimDeps } from "./assign-unclaimed.ts";
import { createPolarReader } from "./polar-reader.ts";

// El recorrido entero, contra PostgreSQL: supabase/tests/unclaimed-purchases-e2e.ts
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

Deno.test("#1506 el guion se para si el entorno no es el del catálogo o falta algo", async () => {
  const mapping = loadPolarProductMap(VALID_POLAR_PRODUCT_MAP_JSON, {
    environment: "sandbox",
  });
  if (!mapping.ok) throw new Error(mapping.message);
  // Sin base ni Polar: si intentara usarlos, la prueba reventaría.
  const deps = { map: mapping.map } as ClaimDeps;
  for (
    const args of [
      ["--environment", "production", "--apply"],
      ["--purchase", "x"],
      ["--environment", "sandbox", "--apply"],
    ]
  ) {
    const lines: string[] = [];
    assertEquals(await main(args, deps, (line) => lines.push(line)), 1);
    assertStringIncludes(lines.join("\n"), "No he hecho nada");
  }
  assertThrows(() => parseArguments(["--aply"]), Error, "--aply");
  assertThrows(() => parseArguments(["--account", "--apply"]), Error);
});
