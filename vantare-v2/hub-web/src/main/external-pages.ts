import {
  onboardingPricesUrl,
  privacyPolicyUrl,
} from "../contract/generated/contract";
import { discordSupportUrl } from "../shared/support";

/** One gate shared by every fixed external address, across renderer ports. */
export function externalPages(
  open: (url: string) => Promise<void>,
  now = () => performance.now(),
) {
  // "support.discord" is not a host method: only the window handler asks for it.
  type Method = "privacy.policy" | "onboarding.prices" | "support.discord";
  const targets: Record<Method, string> = {
    "privacy.policy": privacyPolicyUrl,
    "onboarding.prices": onboardingPricesUrl,
    "support.discord": discordSupportUrl,
  };
  let pending: { method: Method; result: Promise<boolean> } | undefined;
  let last: { method: Method; time: number; accepted: boolean } | undefined;
  return (method: Method): Promise<boolean> => {
    const target = targets[method];
    if (target !== discordSupportUrl && !publicDocumentUrl(target))
      return Promise.resolve(false);
    if (pending)
      return pending.method === method
        ? pending.result
        : Promise.resolve(false);
    const time = now();
    if (last && time - last.time < 2000)
      return Promise.resolve(last.method === method && last.accepted);
    const attempt = { method, time, accepted: false };
    last = attempt;
    const result = Promise.resolve()
      .then(() => open(target))
      .then(
        () => {
          attempt.accepted = true;
          return true;
        },
        () => false,
      )
      .finally(() => {
        pending = undefined;
      });
    pending = { method, result };
    return result;
  };
}

/**
 * No window is ever created. The support invite, compared as an exact string,
 * is the only link a page may send to the system browser by itself.
 */
export function windowOpenGate(page: (method: "support.discord") => unknown) {
  return ({ url }: { url: string }) => {
    if (url === discordSupportUrl) void page("support.discord");
    return { action: "deny" as const };
  };
}

export function publicDocumentUrl(target: string): boolean {
  try {
    const url = new URL(target);
    return (
      url.protocol === "https:" &&
      url.hostname === "vantare.app" &&
      !url.port &&
      !url.username &&
      !url.password
    );
  } catch {
    return false;
  }
}
