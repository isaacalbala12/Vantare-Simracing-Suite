/** Un correo suelto por Brevo, sin listas ni consentimiento de marketing. */
export type MailResult =
  | "accepted"
  /** Seguro que no salió. */
  | "rejected"
  /** Pudo salir: solo se repite con la misma clave y dentro de su plazo. */
  | "unknown";

export function validAddress(value: unknown): value is string {
  return typeof value === "string" && value.length <= 254 &&
    /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(value);
}

export async function sendTransactionalMail(
  mail: { to: string; subject: string; text: string; idempotencyKey: string },
  config: { apiKey: string | undefined; sender: string | undefined },
  fetchFn: typeof fetch = fetch,
): Promise<MailResult> {
  if (
    !config.apiKey || !validAddress(config.sender) || !validAddress(mail.to)
  ) return "rejected";
  try {
    const response = await fetchFn("https://api.brevo.com/v3/smtp/email", {
      method: "POST",
      redirect: "error",
      signal: AbortSignal.timeout(2500),
      headers: {
        "api-key": config.apiKey,
        "Content-Type": "application/json",
        Accept: "application/json",
      },
      body: JSON.stringify({
        sender: { email: config.sender, name: "Vantare" },
        to: [{ email: mail.to }],
        subject: mail.subject,
        textContent: mail.text,
        headers: { idempotencyKey: mail.idempotencyKey },
      }),
    });
    if (response.status === 201) {
      const result = await response.json();
      return typeof result.messageId === "string" && result.messageId.length > 0
        ? "accepted"
        : "unknown";
    }
    if (response.status === 400) {
      // Brevo confirma así una clave que ya había aceptado.
      const result = await response.json();
      return result.code === "duplicate_parameter" ? "accepted" : "rejected";
    }
    await response.body?.cancel();
    return response.status >= 400 && response.status < 500 &&
        response.status !== 408
      ? "rejected"
      : "unknown";
  } catch {
    return "unknown"; // Nunca se registra el cuerpo ni la dirección.
  }
}
