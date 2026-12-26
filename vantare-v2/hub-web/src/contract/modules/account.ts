import type { AccountView } from "../generated/account";
import {
  accountLimits,
  accountMethods,
  accountOptions,
} from "../generated/account";
import { exact, integer, oneOf, record } from "../validation-common";

export { accountMethods as methods };

/**
 * Huella opaca de la cuenta. La manda solo el puente Go; el tipo generado sale
 * del puente Rust, que no la conoce. No se enseña ni se envía a nadie.
 */
export type AccountIdentity = AccountView & { person?: string };

const hasControls = (value: string) =>
  Array.from(value).some((character) => {
    const code = character.charCodeAt(0);
    return code < 32 || (code >= 127 && code <= 159);
  });
const text = (v: unknown, max: number = accountLimits.text): v is string =>
  typeof v === "string" &&
  Array.from(v).length <= max &&
  !hasControls(v) &&
  !v.includes("://");
const nullableText = (v: unknown) => v === null || text(v);
const bytes = (v: unknown, max: number): v is string =>
  typeof v === "string" &&
  new TextEncoder().encode(v).length <= max &&
  !v.includes("\0");
const bool = (v: unknown) => typeof v === "boolean";
// Ms Unix del host; la pantalla solo los formatea.
const instant = (v: unknown) =>
  typeof v === "number" &&
  Number.isInteger(v) &&
  v >= 0 &&
  v <= Number.MAX_SAFE_INTEGER;
// La cuenta del servidor. El correo solo viaja aquí; la pantalla lo tapa.
const orNull = (v: unknown, is: (v: unknown) => boolean) =>
  v === null || is(v);
function cloudPlan(v: unknown): boolean {
  return (
    record(v) &&
    exact(v, [
      "kind",
      "interval",
      "paidUntilMs",
      "renews",
      "amountCents",
      "currency",
    ]) &&
    oneOf(v.kind, accountOptions.cloudPlans) &&
    (v.interval === null || oneOf(v.interval, accountOptions.intervals)) &&
    orNull(v.paidUntilMs, instant) &&
    bool(v.renews) &&
    orNull(v.amountCents, integer) &&
    orNull(v.currency, (c) => typeof c === "string" && /^[A-Za-z]{3}$/.test(c))
  );
}
function cloudAccount(v: unknown): boolean {
  return (
    record(v) &&
    exact(v, ["email", "name", "google", "discord", "password", "plan"]) &&
    text(v.email, accountLimits.email) &&
    orNull(v.name, (n) => text(n, accountLimits.name)) &&
    [v.google, v.discord, v.password].every(bool) &&
    cloudPlan(v.plan)
  );
}
function cloud(v: unknown): boolean {
  return (
    record(v) &&
    exact(v, ["status", "account", "deletion"]) &&
    oneOf(v.status, accountOptions.cloudStatuses) &&
    orNull(v.account, cloudAccount) &&
    oneOf(v.deletion, accountOptions.deletions)
  );
}
// La licencia solo se cuenta con acceso verificado y no bloqueado.
function license(v: unknown, verified: boolean): boolean {
  if (v === null) return true;
  return (
    verified &&
    record(v) &&
    exact(v, ["tester", "status", "untilMs"]) &&
    bool(v.tester) &&
    oneOf(v.status, accountOptions.licenseStatuses) &&
    (v.untilMs === null ? v.status === "active" : instant(v.untilMs))
  );
}
function emailIntent(v: unknown): boolean {
  if (!record(v)) return false;
  switch (v.action) {
    case "open":
      return (
        exact(v, ["action", "mode"]) && oneOf(v.mode, accountOptions.modes)
      );
    case "begin":
      return (
        exact(v, ["action", "mode", "email", "password"]) &&
        oneOf(v.mode, accountOptions.modes) &&
        bytes(v.email, accountLimits.email) &&
        v.email.trim().length > 0 &&
        v.email.includes("@") &&
        !hasControls(v.email) &&
        !v.email.includes(" ") &&
        bytes(v.password, accountLimits.password) &&
        (["signInPassword", "signUpPassword"].includes(v.mode)
          ? v.password.length > 0
          : v.password.length === 0)
      );
    case "verify":
      return (
        exact(v, ["action", "code"]) &&
        typeof v.code === "string" &&
        v.code.length === accountLimits.code &&
        /^[0-9]+$/.test(v.code)
      );
    case "reset":
      return (
        exact(v, ["action", "password", "signOutOthers"]) &&
        bytes(v.password, accountLimits.password) &&
        v.password.length > 0 &&
        bool(v.signOutOthers)
      );
    case "resend":
    case "finish":
    case "cancel":
      return exact(v, ["action"]);
    default:
      return false;
  }
}
export function isAccount(v: unknown): v is AccountView {
  if (
    !record(v) ||
    (Object.hasOwn(v, "person") &&
      !(typeof v.person === "string" && /^[0-9a-f]{64}$/.test(v.person))) ||
    !exact(v, [
      "configured",
      "gate",
      "session",
      "working",
      "name",
      "photo",
      "plan",
      "license",
      "verified",
      "blocked",
      "modules",
      "email",
      "copyLink",
      "error",
      "notice",
      "sessionNotice",
      "canReturnAfterLogout",
      "deviceLimit",
      "purchase",
      "portal",
      "channel",
      "cloud",
      "deviceResetAtMs",
      ...(Object.hasOwn(v, "person") ? ["person"] : []),
    ])
  )
    return false;
  if (
    ![
      v.configured,
      v.working,
      v.verified,
      v.blocked,
      v.sessionNotice,
      v.canReturnAfterLogout,
      v.deviceLimit,
      v.portal,
    ].every(bool) ||
    !oneOf(v.gate, accountOptions.gates) ||
    !oneOf(v.session, accountOptions.sessions) ||
    !text(v.name, accountLimits.name) ||
    !nullableText(v.error) ||
    !nullableText(v.notice) ||
    !text(v.channel) ||
    !cloud(v.cloud) ||
    !orNull(v.deviceResetAtMs, instant) ||
    !license(v.license, v.verified === true && v.blocked === false)
  )
    return false;
  if (
    v.photo !== null &&
    (typeof v.photo !== "string" ||
      !v.photo.startsWith("data:image/jpeg;base64,/9j/") ||
      v.photo.length >
        "data:image/jpeg;base64,".length + accountLimits.photoBase64 ||
      !/^[A-Za-z0-9+/]+={0,2}$/.test(
        v.photo.slice("data:image/jpeg;base64,".length),
      ))
  )
    return false;
  if (
    !record(v.plan) ||
    !(v.plan.kind === "denied"
      ? exact(v.plan, ["kind", "text"]) && text(v.plan.text)
      : exact(v.plan, ["kind"]) &&
        oneOf(v.plan.kind, ["verified", "unverified", "founders"]))
  )
    return false;
  if (
    !Array.isArray(v.modules) ||
    v.modules.length !== accountOptions.modules.length ||
    !v.modules.every(
      (m, i) =>
        record(m) &&
        exact(m, ["id", "status"]) &&
        m.id === accountOptions.modules[i] &&
        oneOf(m.status, accountOptions.statuses),
    )
  )
    return false;
  if (
    v.email !== null &&
    (!record(v.email) ||
      !exact(v.email, [
        "mode",
        "stage",
        "restarted",
        "retryAfterSeconds",
        "message",
      ]) ||
      !oneOf(v.email.mode, accountOptions.modes) ||
      !oneOf(v.email.stage, accountOptions.stages) ||
      !bool(v.email.restarted) ||
      !integer(v.email.retryAfterSeconds) ||
      v.email.retryAfterSeconds > accountLimits.retryAfterSeconds ||
      !text(v.email.message))
  )
    return false;
  return (
    record(v.copyLink) &&
    exact(v.copyLink, ["available", "copied"]) &&
    bool(v.copyLink.available) &&
    bool(v.copyLink.copied) &&
    record(v.purchase) &&
    exact(v.purchase, ["waiting", "message"]) &&
    bool(v.purchase.waiting) &&
    nullableText(v.purchase.message)
  );
}
export function isRequest(v: Record<string, unknown>): boolean {
  if (!oneOf(v.method, accountMethods)) return false;
  switch (v.method) {
    case "account.email":
      return exact(v, ["method", "action"]) && emailIntent(v.action);
    case "account.portal":
      return (
        exact(v, ["method", "page"]) &&
        (v.page === "profile" || v.page === "billing")
      );
    case "account.delete":
      return (
        exact(v, ["method", "confirmEmail"]) &&
        bytes(v.confirmEmail, accountLimits.email) &&
        v.confirmEmail.length > 0 &&
        !hasControls(v.confirmEmail)
      );
    case "account.purchase":
      return (
        exact(v, ["method", "product"]) &&
        oneOf(v.product, accountOptions.products)
      );
    default:
      return exact(v, ["method"]);
  }
}
export function isReply(v: Record<string, unknown>): boolean {
  return (
    oneOf(v.method, accountMethods) &&
    exact(v, ["method", "value"]) &&
    isAccount(v.value)
  );
}
export function isError(v: Record<string, unknown>): boolean {
  return v.kind === "accountInvalid" && exact(v, ["kind"]);
}
export function isEvent(v: Record<string, unknown>): boolean {
  return (
    v.topic === "account" && exact(v, ["topic", "value"]) && isAccount(v.value)
  );
}
