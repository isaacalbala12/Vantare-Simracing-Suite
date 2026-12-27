// @vitest-environment jsdom
import { CSPProvider } from "@base-ui/react/csp-provider";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  act,
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { ObsStatus } from "../src/contract/obs-bridge";
import { HostProvider } from "../src/renderer/app/Host";
import { SettingsProvider } from "../src/renderer/app/SettingsState";
import { UiProvider } from "../src/renderer/app/UiState";
import { Client } from "../src/renderer/bridge/client";
import { studioCatalogText } from "../src/renderer/i18n/studio-catalog";
import { obsText as t } from "../src/renderer/i18n/studio-obs";
import {
  StudioProvider,
  useStudio,
} from "../src/renderer/screens/studio/state";
import { ToastProvider, TooltipProvider } from "../src/renderer/ui/Layers";
import { MoreMenu } from "../src/renderer/ui/studio/MoreMenu";
import { OBS_START_MS } from "../src/renderer/ui/studio/ObsDialog";
import { WindowDialogProvider } from "../src/renderer/ui/WindowDialog";

beforeEach(() =>
  vi.stubGlobal("matchMedia", () => ({
    matches: false,
    addEventListener() {},
    removeEventListener() {},
  })),
);
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  Reflect.deleteProperty(window, "vantare");
  window.history.replaceState(null, "", "/");
});

function Menu() {
  const state = useStudio();
  const view = state.view;
  const item = view?.instances[0];
  if (!view || !item) return null;
  return (
    <MoreMenu item={item} view={view} pending={false} onRemove={vi.fn()} />
  );
}

/** Abre el diálogo desde el menú, con el puente que conteste `answer`. */
async function open(answer?: () => ObsStatus) {
  window.history.replaceState(null, "", "/?escena=studio-base");
  const requests = vi.spyOn(Client.prototype, "request");
  const cache = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  render(
    <QueryClientProvider client={cache}>
      <HostProvider>
        <CSPProvider disableStyleElements>
          <ToastProvider>
            <TooltipProvider>
              <UiProvider>
                <WindowDialogProvider>
                  <SettingsProvider>
                    <StudioProvider>
                      <Menu />
                    </StudioProvider>
                  </SettingsProvider>
                </WindowDialogProvider>
              </UiProvider>
            </TooltipProvider>
          </ToastProvider>
        </CSPProvider>
      </HostProvider>
    </QueryClientProvider>,
  );
  const trigger = await screen.findByRole("button", {
    name: studioCatalogText.moreLabel,
  });
  // El puente se pone con el anfitrión de mentira ya conectado.
  if (answer) Reflect.set(window, "vantare", { obs: async () => answer() });
  await userEvent.click(trigger);
  await userEvent.click(
    await screen.findByRole("menuitem", { name: /^Publicar en OBS/ }),
  );
  const dialog = await screen.findByRole("dialog", { name: t.title });
  const toggle = within(dialog).getByRole("switch", { name: t.publish });
  await waitFor(() => expect(toggle.getAttribute("aria-disabled")).toBeNull());
  return { dialog, toggle, requests };
}

const published = (requests: { mock: { calls: unknown[][] } }) =>
  requests.mock.calls
    .map(([request]) => request as { method: string; patch?: unknown })
    .filter((request) => request.method === "settings.update")
    .map((request) => request.patch);

it("starts off, explains the two steps and saves the switch", async () => {
  const { dialog, toggle, requests } = await open(() => ({
    running: true,
    engine: true,
  }));
  expect(toggle.getAttribute("aria-checked")).toBe("false");
  for (const line of [t.stepAdd, t.stepChoose, t.black, t.off])
    expect(within(dialog).getByText(line)).toBeTruthy();
  await userEvent.click(toggle);
  await within(dialog).findByText(t.on);
  expect(published(requests)).toEqual([{ field: "obs", value: true }]);
  await userEvent.click(toggle);
  await within(dialog).findByText(t.off);
  expect(published(requests).at(-1)).toEqual({ field: "obs", value: false });
});

it("says the overlay engine is off instead of a state", async () => {
  const { dialog } = await open(() => ({ running: false, engine: false }));
  await within(dialog).findByText(t.noEngine);
  expect(within(dialog).queryByText(t.state)).toBeNull();
});

it("without the app it only shows that it is off and closes back", async () => {
  const { dialog } = await open();
  expect(within(dialog).getByText(t.off)).toBeTruthy();
  await userEvent.click(within(dialog).getByRole("button", { name: t.close }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
});

// La última: el reloj de mentira deja a Base UI a medias para la siguiente.
it("says it is starting and, if the window never shows up, that it failed", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  const { dialog, toggle } = await open(() => ({
    running: false,
    engine: true,
  }));
  await userEvent.click(toggle);
  await within(dialog).findByText(t.starting);
  expect(within(dialog).queryByText(t.failed)).toBeNull();
  await act(() => vi.advanceTimersByTimeAsync(OBS_START_MS));
  expect(within(dialog).getByText(t.failed)).toBeTruthy();
});
