import {
  sendTransactionalMail,
  validAddress,
} from "../_shared/transactional-mail.ts";
import type { UnclaimedRefundDeps } from "./unclaimed-refunds.ts";

/** Lo que recibe quien pagó sin cuenta: español e inglés, en el mismo correo. */
export function refundMail(
  { charged, subscription }: { charged: boolean; subscription: boolean },
): { subject: string; text: string } {
  const es = charged
    ? `Te hemos devuelto el importe completo, impuestos incluidos${
      subscription ? ", y hemos cancelado la suscripción" : ""
    }. Según tu banco, puede tardar unos días en verse.`
    : "Hemos cancelado la suscripción y no se te ha cobrado nada.";
  const en = charged
    ? `We have refunded the full amount, taxes included${
      subscription ? ", and cancelled the subscription" : ""
    }. Depending on your bank, it may take a few days to show up.`
    : "We have cancelled the subscription and you have not been charged.";
  return {
    subject: charged
      ? "Te hemos devuelto tu compra de Vantare / Your Vantare purchase has been refunded"
      : "Hemos cancelado tu suscripción de Vantare / Your Vantare subscription has been cancelled",
    text: `Hola:

Tu compra de Vantare no estaba unida a una cuenta de Vantare y no podíamos darte acceso. ${es}

Para comprar, hazlo desde la aplicación: abre Vantare, inicia sesión y elige el plan en Cuenta. Así la compra queda unida a tu cuenta.

Vantare

---

Hello,

Your Vantare purchase was not linked to a Vantare account, so we could not give you access. ${en}

To buy, please do it from the app: open Vantare, sign in and choose your plan under Account. That way the purchase is linked to your account.

Vantare
`,
  };
}

/** Un correo por compra, y solo cuando ya está devuelta y cancelada. */
export async function runUnclaimedRefundMails(
  { supabase, reader, map }: Omit<UnclaimedRefundDeps, "polar">,
  config: { apiKey: string | undefined; sender: string | undefined },
  fetchFn: typeof fetch = fetch,
): Promise<void> {
  const environment = map.environment;
  for (let i = 0; i < 3; i++) {
    const token = crypto.randomUUID();
    const claim = await supabase.rpc("billing_claim_unclaimed_mail", {
      p_environment: environment,
      p_token: token,
    });
    if (claim.error) throw new Error("unclaimed_mail_database_unavailable");
    if (!claim.data) return;
    const job = claim.data as {
      purchase_id: string;
      idempotency_key: string;
      is_subscription: boolean;
    };
    let outcome: "sent" | "rejected" | "unknown" | "undeliverable";
    try {
      const id = encodeURIComponent(job.purchase_id);
      const purchase = await reader.get(
        job.is_subscription ? `/subscriptions/${id}` : `/orders/${id}`,
      );
      if (!purchase) throw new Error("polar_purchase_not_found");
      const orders = job.is_subscription
        ? (await reader.list("/orders/", {
          organization_id: map.organization_id,
          customer_id: String(purchase.customer_id),
        })).filter((order) => order.subscription_id === purchase.id)
        : [purchase];
      const to = (purchase.customer as { email?: unknown } | undefined)?.email;
      if (!validAddress(to)) outcome = "undeliverable";
      else {
        const result = await sendTransactionalMail(
          {
            to,
            ...refundMail({
              charged: orders.some((order) =>
                order.paid === true && Number(order.net_amount) > 0
              ),
              subscription: job.is_subscription,
            }),
            idempotencyKey: job.idempotency_key,
          },
          config,
          fetchFn,
        );
        outcome = result === "accepted" ? "sent" : result;
      }
    } catch {
      outcome = "rejected"; // Falló antes de enviar: no se pudo leer Polar.
    }
    const saved = await supabase.rpc("billing_finish_unclaimed_mail", {
      p_environment: environment,
      p_purchase_id: job.purchase_id,
      p_token: token,
      p_outcome: outcome,
    });
    if (saved.error) throw new Error("unclaimed_mail_database_unavailable");
  }
}
