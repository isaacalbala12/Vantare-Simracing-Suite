// Lista del dueño: compras pagadas en Polar sin cuenta (#1506). Solo lee.
//
//   --environment sandbox|production   lo que sigue abierto
//   --purchase <id>                    además, solo esa, aunque esté resuelta
import type { SupabaseClient } from "https://esm.sh/@supabase/supabase-js@2.45.0";
import { getSupabaseAdmin } from "../_shared/supabase-admin.ts";

type Purchase = {
  purchase_id: string;
  subscription_id: string | null;
  total_amount: number | null;
  currency: string | null;
  first_seen_at: string;
  needs_action: boolean;
  linked: boolean;
  refund_state: string | null;
  refund_code: string | null;
  notice_id: string | null;
};

/** La referencia que lleva el aviso al dueño, para casarlo con la compra. */
async function noticeReference(
  environment: string,
  noticeId: string,
): Promise<string> {
  const digest = await crypto.subtle.digest(
    "SHA-256",
    new TextEncoder().encode(`${environment}:${noticeId}:compra_sin_cuenta:0`),
  );
  return Array.from(
    new Uint8Array(digest),
    (byte) => byte.toString(16).padStart(2, "0"),
  ).join("");
}

function situation(purchase: Purchase): string {
  if (purchase.linked) return "ya es de una cuenta";
  switch (purchase.refund_state) {
    case "refunding":
      return `devolviéndose${
        purchase.refund_code ? ` (${purchase.refund_code})` : ""
      }`;
    case "refunded":
      return "devuelta";
    case "owner":
      return `no se devuelve sola: mírala en Polar (${purchase.refund_code})`;
  }
  return purchase.needs_action ? "pendiente" : "cerrada en Polar";
}

export async function main(
  args: string[],
  supabase: Pick<SupabaseClient, "rpc">,
  print: (line: string) => void,
): Promise<number> {
  const options: Record<string, string> = {};
  for (let i = 0; i < args.length; i += 2) {
    if (
      !["--environment", "--purchase"].includes(args[i]) || !args[i + 1] ||
      args[i + 1].startsWith("--")
    ) {
      print(`Argumento no válido: ${args[i]}`);
      return 1;
    }
    options[args[i]] = args[i + 1];
  }
  const environment = options["--environment"];
  if (environment !== "sandbox" && environment !== "production") {
    print("Falta --environment sandbox|production");
    return 1;
  }
  const { data, error } = await supabase.rpc(
    "billing_list_unclaimed_purchases",
    {
      p_environment: environment,
      p_purchase_id: options["--purchase"] ?? null,
    },
  );
  if (error || !Array.isArray(data)) {
    print("No he podido leer la lista.");
    return 1;
  }
  print(`Compras sin cuenta en ${environment}: ${data.length}`);
  for (const purchase of data as Purchase[]) {
    const paid = purchase.total_amount === null
      ? "total desconocido"
      : `${(purchase.total_amount / 100).toFixed(2)} ${
        (purchase.currency ?? "").toUpperCase()
      } con impuestos`;
    print(
      `- ${purchase.purchase_id} · ${
        purchase.subscription_id ? "suscripción" : "pago único"
      } · ${paid} · vista ${purchase.first_seen_at} · ${situation(purchase)}`,
    );
    if (purchase.notice_id) {
      print(
        `  referencia del aviso: ${await noticeReference(
          environment,
          purchase.notice_id,
        )}`,
      );
    }
  }
  return 0;
}

if (import.meta.main) {
  Deno.exit(await main(Deno.args, getSupabaseAdmin(), console.log));
}
