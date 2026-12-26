import type {
  AccountView,
  CloudPlanKind,
} from "../../../contract/generated/account";

/** El plan que se puede afirmar: el del servidor y, sin él, lo que firma la licencia. */
export function planKind(value: AccountView): CloudPlanKind | undefined {
  const cloud = value.cloud.account?.plan.kind;
  if (value.license?.tester) return "tester";
  if (cloud) return cloud;
  return value.plan.kind === "founders" ? "founders" : undefined;
}
