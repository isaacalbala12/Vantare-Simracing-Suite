// @vitest-environment jsdom
import { CSPProvider } from "@base-ui/react/csp-provider";
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import fixture from "../fixtures/launcher-base.json";
import { controlText } from "../src/renderer/i18n/launcher-control";
import { resultsText } from "../src/renderer/i18n/launcher-results";
import type { ResidentControlController } from "../src/renderer/screens/launcher/resident-control";
import { TooltipProvider } from "../src/renderer/ui/Layers";
import { LauncherProfiles } from "../src/renderer/ui/launcher/Profiles";

afterEach(cleanup);
it.each([
  ["continue", resultsText.skip, resultsText.close],
  ["stop", resultsText.close, resultsText.skip],
])(
  "un fallo dice qué programa fue y no promete lo que no hará (%s)",
  async (failure, shown, hidden) => {
    const view = structuredClone(fixture);
    const profile = view.profiles[0];
    profile.options.failure = failure;
    const retry = vi.fn();
    const control = {
      capable: true,
      busy: false,
      scope: { instance: "i", accountGeneration: 1 },
      reason: () => undefined,
      retry,
      results: {
        kind: "known",
        value: {
          accountGeneration: 1,
          run: "1",
          profile: profile.id,
          revision: view.revision,
          mode: "profile",
          retryFailed: true,
          outcome: { kind: "failed", reason: "step-failed" },
          steps: profile.apps.map((_, index) => ({
            index,
            state: index === 1 ? "failed" : "ready",
          })),
        },
      },
    } as unknown as ResidentControlController;
    render(
      <CSPProvider disableStyleElements>
        <TooltipProvider>
          <LauncherProfiles
            view={view}
            selected={profile.id}
            pending={false}
            accepted={false}
            control={control}
            onAction={vi.fn()}
            onSelect={vi.fn()}
            onLaunch={vi.fn()}
            onReload={vi.fn()}
          />
        </TooltipProvider>
      </CSPProvider>,
    );
    const app = view.apps.find((item) => item.id === profile.apps[1]);
    const title = resultsText.notOpened(app?.name ?? "");
    expect(screen.getByRole("heading", { name: title })).toBeTruthy();
    const user = userEvent.setup();
    await user.click(
      screen.getByRole("button", { name: controlText.retryFailed }),
    );
    expect(retry).toHaveBeenCalledWith(
      expect.objectContaining({ run: "1", scope: "failed" }),
    );
    expect(screen.queryByRole("button", { name: hidden })).toBeNull();
    await user.click(screen.getByRole("button", { name: shown }));
    expect(screen.queryByRole("heading", { name: title })).toBeNull();
  },
);

it.each([
  [false, null],
  [true, resultsText.unknown],
])(
  "con resultado desconocido solo se dice algo si hubo un lanzamiento (%s)",
  (launched, shown) => {
    const view = structuredClone(fixture);
    const control = {
      capable: true,
      busy: false,
      launched,
      scope: { instance: "i", accountGeneration: 1 },
      reason: () => "unavailable",
      results: { kind: "unknown" },
    } as unknown as ResidentControlController;
    render(
      <CSPProvider disableStyleElements>
        <TooltipProvider>
          <LauncherProfiles
            view={view}
            pending={false}
            accepted={false}
            control={control}
            onAction={vi.fn()}
            onSelect={vi.fn()}
            onLaunch={vi.fn()}
            onReload={vi.fn()}
          />
        </TooltipProvider>
      </CSPProvider>,
    );
    expect(screen.queryByText(resultsText.unknown)?.textContent ?? null).toBe(
      shown,
    );
  },
);
