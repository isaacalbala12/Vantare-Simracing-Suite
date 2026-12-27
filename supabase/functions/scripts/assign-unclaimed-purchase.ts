// Guion del dueño para las compras pagadas en Polar sin cuenta (#1506).
// Lista, enseña y solo escribe con --apply. Nunca devuelve dinero.
//
//   --environment sandbox|production
//   (sin más)                          lista lo pendiente
//   --purchase <id> --account <uuid>   comprueba una compra
//   --proofs cuenta,compra,pago        pruebas que el dueño ha comprobado
//   --actor <alias> --apply            asigna
import { getSupabaseAdmin } from "../_shared/supabase-admin.ts";
import { loadPolarProductMap } from "../_shared/mapping.ts";
import { REQUIRED_PROOFS } from "../_shared/unclaimed-purchase-proofs.ts";
import {
  assignClaim,
  type ClaimDeps,
  listUnclaimedPurchases,
  noticeReference,
  reviewClaim,
} from "../billing-reconcile/assign-unclaimed.ts";
import { createPolarReader } from "../billing-reconcile/polar-reader.ts";

const VALUES = [
  "--environment",
  "--purchase",
  "--account",
  "--proofs",
  "--actor",
];

export function parseArguments(args: string[]): Record<string, string> {
  const result: Record<string, string> = {};
  for (let i = 0; i < args.length; i++) {
    if (args[i] === "--apply") result["--apply"] = "true";
    else if (
      VALUES.includes(args[i]) && args[i + 1]?.startsWith("--") === false
    ) {
      result[args[i]] = args[++i];
    } else throw new Error(`Argumento no válido: ${args[i]}`);
  }
  return result;
}

const money = (amount: number | null, currency: string | null) =>
  amount === null
    ? "sin importe"
    : `${(amount / 100).toFixed(2)} ${(currency ?? "").toUpperCase()}`;

export async function main(
  args: string[],
  deps: ClaimDeps,
  print: (line: string) => void,
): Promise<number> {
  const options = parseArguments(args);
  const environment = deps.map.environment;
  if (options["--environment"] !== environment) {
    print(`ALTO: el catálogo cargado es de ${environment}. No he hecho nada.`);
    return 1;
  }
  print(`Entorno: ${environment}`);
  const purchaseId = options["--purchase"];
  if (!purchaseId) {
    if (options["--apply"]) {
      print("ALTO: falta --purchase. No he hecho nada.");
      return 1;
    }
    const pending = await listUnclaimedPurchases(deps.supabase, environment);
    print(`Compras sin cuenta pendientes: ${pending.length}`);
    for (const purchase of pending) {
      print(
        `- ${purchase.purchase_id} · ${
          purchase.subscription_id ? "suscripción" : "pago único"
        } · ${
          money(purchase.net_amount, purchase.currency)
        } sin impuestos · vista ${purchase.first_seen_at}`,
      );
      if (purchase.notice_id) {
        print(
          `  referencia del correo: ${await noticeReference(
            environment,
            purchase.notice_id,
          )}`,
        );
      }
    }
    return 0;
  }

  const claim = {
    purchaseId,
    accountId: options["--account"] ?? "",
    proofs: (options["--proofs"] ?? "").split(",").filter(Boolean),
  };
  const review = await reviewClaim(deps, claim);
  print(`Compra: ${purchaseId}`);
  print(`Cuenta: ${claim.accountId}`);
  print(`Producto: ${review.product ?? "desconocido"}`);
  print(
    `Correo de la cuenta verificado: ${review.emailVerified ? "sí" : "no"}`,
  );
  for (const [resource, items] of review.pages) {
    for (const item of items) {
      const amount = item.net_amount ?? item.amount;
      print(
        `- ${resource} ${item.id} · ${item.status} · ${
          item.paid_at ?? item.created_at ?? "sin fecha"
        } · ${
          money(
            typeof amount === "number" ? amount : null,
            typeof item.currency === "string" ? item.currency : null,
          )
        }`,
      );
    }
  }
  for (const [key, meaning] of Object.entries(REQUIRED_PROOFS)) {
    print(`[${claim.proofs.includes(key) ? "x" : " "}] ${key}: ${meaning}`);
  }
  if (review.problems.length) {
    print(`NO SE PUEDE ASIGNAR: ${review.problems.join(", ")}`);
    print("Si no tiene arreglo, devuelve el dinero a mano en Polar.");
    return 1;
  }
  if (review.refunded) {
    print(
      "AVISO: tiene una devolución, aunque sea parcial. Con la norma actual",
    );
    print("esta compra NO dará acceso; lo normal es devolver el resto a mano.");
  }
  if (review.alreadyAssigned) print("Ya era de esa cuenta: solo se repasa.");
  if (!options["--apply"]) {
    print(
      "Se puede asignar. No he escrito nada; repite con --actor y --apply.",
    );
    return 0;
  }
  if (!/^[a-z0-9_-]{3,64}$/.test(options["--actor"] ?? "")) {
    print("ALTO: falta --actor (alias en minúsculas). No he hecho nada.");
    return 1;
  }
  const result = await assignClaim(deps, claim, options["--actor"]);
  if (result.complete) {
    print(`HECHO (${result.outcome}): la compra ya está en la cuenta.`);
    return 0;
  }
  if (!["assigned", "already_assigned"].includes(result.outcome)) {
    print(`NO SE HA ASIGNADO: ${result.outcome}`);
    return 1;
  }
  print("ATENCIÓN: asignada, pero no se ha podido aplicar todo lo de Polar.");
  print("Repite esta misma orden. Si sigue igual o la cuenta se ha borrado,");
  print("cancela la suscripción y devuelve el dinero A MANO en Polar.");
  return 2;
}

if (import.meta.main) {
  const mapping = loadPolarProductMap();
  if (!mapping.ok) throw new Error(mapping.message);
  Deno.exit(
    await main(Deno.args, {
      supabase: getSupabaseAdmin(),
      polar: createPolarReader(
        mapping.map.environment,
        Deno.env.get("POLAR_ACCESS_TOKEN") ?? "",
      ),
      map: mapping.map,
    }, console.log),
  );
}
