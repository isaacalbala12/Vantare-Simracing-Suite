import { expect, it } from "vitest";
import launcher from "../fixtures/launcher-base.json";
import { launcherLimits } from "../src/contract/generated/contract";
import { isLauncher } from "../src/contract/launcher-validation";

/** Un Lanzador con `count` aplicaciones, sin contar ACC. */
function full(count: number, acc: boolean) {
  const apps = launcher.apps.filter((app) => app.id !== "acc");
  while (apps.length < count)
    apps.push({ id: `custom:${apps.length}`, name: "Otra", available: false });
  if (acc) apps.push({ id: "acc", name: "ACC", available: false });
  return { ...launcher, apps };
}

it("un Lanzador que ya estaba lleno se sigue viendo al añadirse ACC", () => {
  expect(isLauncher(full(launcherLimits.apps, false))).toBe(true);
  expect(isLauncher(full(launcherLimits.apps, true))).toBe(true);
  expect(isLauncher(full(launcherLimits.apps + 1, false))).toBe(false);
});
