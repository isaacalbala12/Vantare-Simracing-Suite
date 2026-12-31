// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import type { HostError, Request } from "../src/contract/generated/contract";
import type { StrategyView } from "../src/contract/generated/strategy";
import { createMockHost } from "../src/mock/host";
import {
  SectionChromeProvider,
  SectionTabsSlot,
} from "../src/renderer/app/SectionChrome";
import { HostFailure } from "../src/renderer/bridge/client";
import { fileActions } from "../src/renderer/screens/strategy/useStrategy";
import { StrategyScreen } from "../src/renderer/ui/strategy/StrategyScreen";

afterEach(cleanup);

function clientFor(
  scene: string,
  override?: (request: Request) => HostError | undefined,
  cancelPicker = false,
  mapView?: (view: StrategyView) => StrategyView,
) {
  const host = createMockHost(`strategy-${scene}`);
  const request = vi.fn(async (request: Request) => {
    const error = override?.(request);
    if (error) throw new HostFailure(error);
    const id =
      cancelPicker && request.method === "strategy.pickFile" ? 0x80000001 : 1;
    let reply = host({ kind: "request", id, request });
    if (id !== 1 && reply?.kind === "response")
      reply = host({ kind: "pickedStrategyFile", id, path: null });
    if (reply?.kind === "failure") throw new HostFailure(reply.error);
    if (reply?.kind === "response") {
      const result = reply.result;
      return mapView &&
        (result.method === "strategy.open" || result.method === "strategy.view")
        ? { ...result, value: mapView(result.value) }
        : result;
    }
    throw Error("Missing strategy response");
  });
  return Object.assign(request, { host });
}
// una caché por prueba, como la de la app: guarda lo que está a medias
let cache = new QueryClient();
afterEach(() => {
  cache = new QueryClient();
});
const shell = (request: ReturnType<typeof clientFor>) => {
  return (
    <QueryClientProvider client={cache}>
      <SectionChromeProvider>
        <SectionTabsSlot />
        <StrategyScreen client={{ request }} />
      </SectionChromeProvider>
    </QueryClientProvider>
  );
};
function mount(...args: Parameters<typeof clientFor>) {
  const request = clientFor(...args);
  render(shell(request));
  return request;
}
const button = (name: string) => screen.getByRole("button", { name });
const click = (name: string) => fireEvent.click(button(name));
function fill(values: Record<string, string>) {
  for (const [name, value] of Object.entries(values))
    fireEvent.change(
      screen.getByRole(name === "Circuito" ? "combobox" : "textbox", { name }),
      {
        target: { value },
      },
    );
}
async function openWizard() {
  await screen.findByRole("button", { name: "Nueva estrategia" });
  click("Nueva estrategia");
  click("Continuar");
}
function completeWizard() {
  fill({ Circuito: "Fuji Speedway", "Clase o coche": "Hypercar" });
  click("Continuar");
  fill({
    "Nombre de la carrera": "Fuji 6 Horas",
    Duración: "360",
    "Vueltas que vas a dar": "236",
    Depósito: "82",
    "Consumo por vuelta": "1,830",
  });
  click("Continuar");
  fill({
    "Nombre del piloto": "Marco Vidal",
    Iniciales: "MV",
    "Ritmo por vuelta": "90,472",
  });
  click("Continuar");
  fill({ "Nombre de esta estrategia": "Seco" });
}

it.each([
  ["empty", "Aún no tienes estrategias", true],
  ["ready", "Practice", true],
  [
    "recovered",
    "Tu archivo de estrategias estaba dañado y no se podía leer",
    true,
  ],
  ["importedLegacy", "Hemos traído tu último borrador del Hub anterior", true],
  ["protected", "Este archivo es de una versión más nueva de Vantare", false],
])("shows collection scene %s", async (scene, content, canCreate) => {
  mount(scene);
  await screen.findByText(content, { exact: true });
  expect((button("Guardar") as HTMLButtonElement).disabled).toBe(true);
  // «Nueva estrategia» está en el menú de arriba o, sin ninguna, en la página
  if (scene === "empty")
    expect(!!screen.queryByRole("button", { name: "Nueva estrategia" })).toBe(
      canCreate,
    );
  expect(screen.getAllByRole("status")).toHaveLength(1);
});

it("marks field and summary errors, retains edits on back, and sends only v63 fields", async () => {
  const request = mount("empty");
  await openWizard();
  click("Continuar");
  expect(screen.getByRole("alert").textContent).toContain("Revisa");
  expect(
    screen
      .getByRole("combobox", { name: "Circuito" })
      .getAttribute("aria-invalid"),
  ).toBe("true");
  fill({ Circuito: "Fuji Speedway" });
  click("Atrás");
  click("Continuar");
  expect(
    (screen.getByRole("combobox", { name: "Circuito" }) as HTMLInputElement)
      .value,
  ).toBe("Fuji Speedway");
  completeWizard();
  click("Crear carrera");
  await screen.findByRole("tab", { name: "Datos" });
  expect(
    request.mock.calls.find(([r]) => r.method === "strategy.create")?.[0],
  ).toEqual({
    method: "strategy.create",
    revision: expect.any(String),
    basePaceSeconds: "90.472",
    fuelPerLapLiters: "1.830",
    inputs: null,
    fields: {
      name: "Fuji 6 Horas",
      track: "Fuji Speedway",
      class: "Hypercar",
      durationMinutes: "360",
      fuelCapacityLiters: "82",
      pitTransitSeconds: "0",
      startAt: "",
      team: "",
      driverName: "Marco Vidal",
      driverInitials: "MV",
      variantName: "Seco",
      variantNote: "",
      variantMode: "dry",
    },
  });
  expect((button("Guardar") as HTMLButtonElement).disabled).toBe(false);
  fireEvent.keyDown(window, { key: "s", ctrlKey: true });
  await waitFor(() =>
    expect(screen.getByRole("status").textContent).toBe("Guardado."),
  );
});

it("keeps the review open when creation fails", async () => {
  const request = mount("empty", (request) =>
    request.method === "strategy.create"
      ? { kind: "strategyInvalidText" }
      : undefined,
  );
  await openWizard();
  completeWizard();
  click("Crear carrera");
  await screen.findByRole("alert");
  expect(screen.queryByRole("tab", { name: "Datos" })).toBeNull();
  expect(
    request.mock.calls.filter(([r]) => r.method === "strategy.create"),
  ).toHaveLength(1);
});

it("retries busy once after reading the next view", async () => {
  let busy = true;
  const request = mount("empty", (request) => {
    if (request.method !== "strategy.create" || !busy) return;
    busy = false;
    return { kind: "busy" };
  });
  await openWizard();
  completeWizard();
  click("Crear carrera");
  await screen.findByRole("tab", { name: "Datos" });
  expect(request.mock.calls.map(([r]) => r.method).slice(-3)).toEqual([
    "strategy.create",
    "strategy.view",
    "strategy.create",
  ]);
});

async function fileMenu(action: string) {
  const user = userEvent.setup();
  await user.click(button("Más acciones de archivo"));
  await user.click(await screen.findByRole("menuitem", { name: action }));
}
it.each([
  ["Abrir archivo…", "open", "carreras-2026.json"],
  ["Guardar como…", "saveAs", "copia-estrategia.json"],
] as const)(
  "invokes %s with only its mode and revision",
  async (label, mode, name) => {
    const request = mount("ready");
    await screen.findByText("strategy-v2.json");
    await fileMenu(label);
    await screen.findByText(name);
    expect(request.mock.calls.at(-1)?.[0]).toEqual({
      method: "strategy.pickFile",
      mode,
      revision: expect.any(String),
    });
  },
);

it.each([
  ["fileUnavailable", "Abrir archivo…", "No se puede usar ese archivo."],
  [
    "fileTooLarge",
    "Abrir archivo…",
    "Ese archivo de estrategias es demasiado grande.",
  ],
  [
    "targetExists",
    "Guardar como…",
    "Ya existe un archivo con ese nombre. Elige otro nombre.",
  ],
] as const)(
  "shows a path-free message for %s",
  async (scene, action, message) => {
    mount(scene);
    await screen.findByText("strategy-v2.json");
    await fileMenu(action);
    expect((await screen.findByRole("alert")).textContent).toBe(message);
  },
);

it.each([
  ["pickExpired", false],
  ["ready", true],
] as const)("returns quietly from %s (cancel=%s)", async (scene, cancel) => {
  const request = mount(scene, undefined, cancel);
  await screen.findByText("strategy-v2.json");
  await fileMenu("Abrir archivo…");
  await waitFor(() =>
    expect(request.mock.calls.at(-1)?.[0].method).toBe("strategy.pickFile"),
  );
  expect(screen.queryByRole("alert")).toBeNull();
  expect(screen.getByText("strategy-v2.json")).toBeTruthy();
});

it("keeps unsaved changes when opening an archive would discard them", async () => {
  mount("empty");
  await openWizard();
  completeWizard();
  click("Crear carrera");
  await screen.findByText("Sin guardar");
  await fileMenu("Abrir archivo…");
  expect((await screen.findByRole("alert")).textContent).toBe(
    "Guarda o descarta los cambios antes de continuar.",
  );
  expect(screen.getByText("Sin guardar")).toBeTruthy();
});

it("uses the persisted file and explicit unconfirmed form state for the action matrix", () => {
  const host = createMockHost("strategy-ready");
  const reply = host({
    kind: "request",
    id: 1,
    request: { method: "strategy.open" },
  });
  if (reply?.kind !== "response" || reply.result.method !== "strategy.open")
    throw Error("missing view");
  const view = reply.result.value;
  expect(fileActions(view)).toEqual({
    status: "saved",
    save: false,
    open: true,
    saveAs: true,
    discard: false,
  });
  expect(fileActions({ ...view, dirty: true })).toEqual({
    status: "dirty",
    save: true,
    open: true,
    saveAs: true,
    discard: true,
  });
  expect(fileActions({ ...view, dirty: true }, true)).toEqual({
    status: "pending",
    save: false,
    open: true,
    saveAs: true,
    discard: true,
  });
  expect(fileActions({ ...view, state: "protected" })).toEqual({
    status: "protected",
    save: false,
    open: true,
    saveAs: false,
    discard: false,
  });
  expect(
    fileActions({ ...view, state: "empty", file: null, events: [] }),
  ).toEqual({
    status: "empty",
    save: false,
    open: true,
    saveAs: false,
    discard: false,
  });
  expect(
    fileActions({
      ...view,
      dirty: true,
      plan: { ...view.plan, state: "pendingChanges" },
    }).save,
  ).toBe(true);
});

// Los datos están siempre a la vista: editar empieza con el primer cambio.
function edit() {
  const name = screen.getByRole("textbox", {
    name: "Nombre de la carrera",
  }) as HTMLInputElement;
  const was = name.value;
  fireEvent.change(name, { target: { value: `${was}x` } });
  fireEvent.change(name, { target: { value: was } });
}
async function openRace() {
  await screen.findByRole("button", { name: "Guardar" });
  fireEvent.click(screen.getByRole("tab", { name: "Datos" }));
}
const field = (name: string) =>
  screen.getByRole(name === "Circuito" ? "combobox" : "textbox", {
    name,
  }) as HTMLInputElement;

it("shows the data of the active variant and distinguishes the estimated laps", async () => {
  mount("ready", undefined, false, (view) => {
    if (view.form) view.form.fields.fuelCapacityLiters = "82.0";
    return view;
  });
  await openRace();
  for (const name of ["Coche", "Boxes", "Carrera", "Piloto y estrategia"])
    expect(screen.getByRole("group", { name })).toBeTruthy();
  expect(field("Depósito").value).toBe("82");
  expect(field("Vueltas que vas a dar").value).toBe("3");
  expect(field("Duración").value).toBe("90");
  expect(screen.getByText(/Por ritmo salen unas/)).toBeTruthy();
  expect(document.body.textContent).not.toMatch(/[a-z]:[\\/]|\\\\/i);
});

it("explains a null form without showing cards or editing actions", async () => {
  mount("ready", undefined, false, (view) => ({ ...view, form: null }));
  await openRace();
  expect(
    screen.getByText("No se pueden mostrar los datos de esta carrera."),
  ).toBeTruthy();
  expect(screen.queryByRole("heading", { name: "Coche" })).toBeNull();
  expect(screen.queryByRole("button", { name: /Editar/ })).toBeNull();
});

it("shows absent entries without filling them with defaults", async () => {
  mount("noInputs");
  await openRace();
  edit();
  expect(field("Vueltas que vas a dar").value).toBe("");
  expect(field("Velocidad de repostaje").value).toBe("");
});

it("keeps invalid edits local, then restores the saved values and the triggering button", async () => {
  const request = mount("ready");
  await openRace();
  edit();
  expect(field("Depósito").value).toBe("82");
  const laps = field("Vueltas que vas a dar");
  expect(laps.readOnly).toBe(false);
  fill({ Duración: "180" });
  expect(screen.getByText(/Por ritmo salen unas/).textContent).toContain("119");
  expect(laps.value).toBe("3");
  for (const pace of ["", "0", "0,00000000000000001"]) {
    fill({ "Ritmo por vuelta": pace });
    expect(screen.queryByText(/Por ritmo salen unas/)).toBeNull();
  }
  fill({ "Ritmo por vuelta": "90,472" });
  expect(laps.value).toBe("3");
  expect(field("Salida").title).toBe("Fecha y hora de inicio");
  fill({ Depósito: "" });
  click("Confirmar datos");
  expect(field("Depósito").getAttribute("aria-invalid")).toBe("true");
  expect(screen.getByRole("alert").textContent).toContain("Revisa 1 dato");
  expect(
    request.mock.calls.some(([r]) => r.method === "strategy.confirm"),
  ).toBe(false);
  click("Cancelar edición");
  expect(field("Depósito").value).toBe("82");
  expect(field("Duración").value).toBe("90");
});

it("confirms the complete fields of the active variant and uses the returned view", async () => {
  const request = mount("ready");
  await openRace();
  edit();
  fill({
    "Nombre de la carrera": "Copa Fuji",
    Depósito: "82,50",
    "Vueltas que vas a dar": "120",
    "Ritmo por vuelta": "91,5",
  });
  click("Confirmar datos");
  await screen.findByText("Copa Fuji", { selector: ".strategy-menu-name" });
  expect(
    request.mock.calls.find(([r]) => r.method === "strategy.confirm")?.[0],
  ).toMatchObject({
    method: "strategy.confirm",
    eventId: "event-1",
    strategyId: "variant-1",
    revision: "a".repeat(64),
    fields: {
      name: "Copa Fuji",
      track: "Fuji",
      class: "GT3",
      durationMinutes: "90",
      fuelCapacityLiters: "82.50",
      pitTransitSeconds: "25",
      startAt: "",
      driverName: "Pilot",
      driverInitials: "PI",
      team: "",
      variantName: "Base",
      variantMode: "dry",
      variantNote: "",
    },
    inputs: {
      raceLaps: "120",
      basePaceSeconds: "91.5",
      fuelPerLapLiters: "1.83",
      serviceMode: "parallel",
    },
  });
  expect(field("Depósito").value).toBe("82,5");
  expect(field("Vueltas que vas a dar").value).toBe("120");
  expect(field("Ritmo por vuelta").value).toBe("91,5");
  expect(screen.getByRole("status").textContent).toBe("Datos confirmados.");
  expect(screen.getByText("Sin guardar")).toBeTruthy();
});

it("keeps the draft visible when confirmation fails", async () => {
  mount("ready", (r) =>
    r.method === "strategy.confirm"
      ? { kind: "strategyInvalidText" }
      : undefined,
  );
  await openRace();
  edit();
  fill({ "Nombre de la carrera": "Copa Fuji" });
  expect((button("Guardar") as HTMLButtonElement).disabled).toBe(true);
  click("Confirmar datos");
  expect((await screen.findByRole("alert")).textContent).toBe(
    "No se han podido usar esos datos. Revisa lo que has escrito: un texto demasiado largo o con caracteres que no se ven (como las marcas de dirección de escritura) no se puede guardar.",
  );
  expect(field("Nombre de la carrera").value).toBe("Copa Fuji");
  click("Cancelar edición");
  expect(screen.queryByRole("alert")).toBeNull();
});

it("edits every confirmable value and offers no control for team or variant mode", async () => {
  mount("ready");
  await openRace();
  edit();
  // 13 fields − team − variantMode − track + 15 inputs − serviceMode = 24.
  // el circuito se elige de una lista
  expect(screen.getAllByRole("textbox")).toHaveLength(24);
  expect(screen.getByRole("combobox", { name: "Circuito" })).toBeTruthy();
  expect(screen.getAllByRole("radio")).toHaveLength(2);
  expect(screen.queryByText(/Equipo|Modo de la estrategia/)).toBeNull();
  expect(
    screen.queryByRole("radio", { name: /Seco|Mojado|Ahorro/ }),
  ).toBeNull();
  for (const input of screen.getAllByRole("textbox"))
    expect(
      (input as HTMLInputElement).readOnly || input.hasAttribute("disabled"),
    ).toBe(false);
});

it("sends the saved variant mode untouched and says the calculation did not accept the data when the host refuses it", async () => {
  // The mock applies the host rule: with inputs, any mode other than dry is rejected.
  const request = mount("ready", undefined, false, (view) => {
    if (view.form) view.form.fields.variantMode = "wet";
    return view;
  });
  await openRace();
  edit();
  fill({ "Nombre de la carrera": "Copa Fuji" });
  click("Confirmar datos");
  expect((await screen.findByRole("alert")).textContent).toBe(
    "El cálculo no ha aceptado los datos. Revísalos.",
  );
  expect(
    request.mock.calls.find(([r]) => r.method === "strategy.confirm")?.[0],
  ).toMatchObject({ fields: { variantMode: "wet" } });
  expect(field("Nombre de la carrera").value).toBe("Copa Fuji");
});

it("does not mark a focused field without an error as invalid", async () => {
  mount("ready");
  await openRace();
  edit();
  const deposit = field("Depósito");
  deposit.focus();
  fireEvent.change(deposit, { target: { value: "85" } });
  expect(deposit.getAttribute("aria-invalid")).toBeNull();
  expect(screen.queryByRole("alert")).toBeNull();
});

// ---- E4c-1 review: conflict, exact payload, lock, resets and validators ----

const disabled = (node: HTMLElement) =>
  (node as HTMLButtonElement).disabled ||
  node.getAttribute("aria-disabled") === "true" ||
  node.hasAttribute("data-disabled");
const editedConflict =
  (seen: { view?: StrategyView }, mutate?: (view: StrategyView) => void) =>
  (r: Request) => {
    if (r.method !== "strategy.confirm" || !seen.view?.form) return undefined;
    const current = structuredClone(seen.view);
    if (current.form) current.form.fields.name = "Cambiado fuera";
    current.events[0].name = "Cambiado fuera";
    current.revision = "b".repeat(64);
    mutate?.(current);
    return { kind: "strategyConflict", current } as HostError;
  };
function watch() {
  const seen: { view?: StrategyView } = {};
  return {
    seen,
    map: (view: StrategyView) => {
      seen.view ??= structuredClone(view);
      return view;
    },
  };
}

it("keeps the draft and says the data changed when confirming hits a conflict", async () => {
  const { seen, map } = watch();
  mount("ready", editedConflict(seen), false, map);
  await openRace();
  edit();
  fill({ "Nombre de la carrera": "Mi nombre", Depósito: "90" });
  click("Confirmar datos");
  const alert = await screen.findByRole("alert");
  expect(alert.textContent).toBe(
    "Los datos de la carrera han cambiado fuera de esta pantalla. Revisa lo que has escrito y vuelve a confirmar.",
  );
  expect(screen.getAllByRole("alert")).toHaveLength(1);
  expect(field("Nombre de la carrera").value).toBe("Mi nombre");
  expect(field("Depósito").value).toBe("90");
  expect(document.body.textContent).not.toContain("No se ha guardado");
  click("Cancelar edición");
  expect(screen.queryByRole("alert")).toBeNull();
  expect(
    screen.getByText("Cambiado fuera", { selector: ".strategy-menu-name" }),
  ).toBeTruthy();
});

it("resets the editor when the form disappears under it", async () => {
  const { seen, map } = watch();
  mount(
    "ready",
    editedConflict(seen, (view) => {
      view.form = null;
    }),
    false,
    map,
  );
  await openRace();
  edit();
  click("Confirmar datos");
  await screen.findByText("No se pueden mostrar los datos de esta carrera.");
  expect(screen.queryByRole("button", { name: "Cancelar edición" })).toBeNull();
  expect(disabled(button("Más acciones de archivo"))).toBe(false);
});

it("resets the editor when the client changes", async () => {
  const view = render(shell(clientFor("ready")));
  await openRace();
  edit();
  view.rerender(shell(clientFor("ready")));
  expect(await screen.findByRole("button", { name: "Ver plan" })).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Cancelar edición" })).toBeNull();
  expect(disabled(button("Más acciones de archivo"))).toBe(false);
});

const allFields = {
  "Nombre de la carrera": "Copa Fuji",
  Circuito: "Autodromo Nazionale Monza",
  "Clase o coche": "LMP2",
  Salida: "2026-12-06T13:00:00+01:00",
  Duración: "361",
  "Vueltas que vas a dar": "237",
  "Vuelta de formación": "1",
  Depósito: "83,5",
  "Consumo por vuelta": "1,9",
  "Reserva de combustible": "0,9",
  "Ritmo por vuelta": "91,5",
  "Energía virtual máxima": "99",
  "Energía virtual por vuelta": "2,4",
  "Vida del neumático": "44",
  "Pérdida por desgaste": "0,3",
  "Tránsito por boxes": "26",
  "Velocidad de repostaje": "4,5",
  "Velocidad de recarga de energía": "2,7",
  "Cambio de neumáticos": "31",
  "Cargar combustible de": "2",
  "Cargar energía de": "3",
  "Nombre del piloto": "Ana Pérez",
  Iniciales: "AP",
  "Nombre de esta estrategia": "Húmedo B",
  Nota: "Nota larga",
};
type Confirm = Extract<Request, { method: "strategy.confirm" }>;
const confirmSent = (request: ReturnType<typeof clientFor>) =>
  request.mock.calls.find(
    ([r]) => r.method === "strategy.confirm",
  )?.[0] as Confirm;

it("sends every field and every input to the right place, all values different", async () => {
  const request = mount("ready", undefined, false, (view) => {
    if (view.form) view.form.fields.team = "Equipo Z";
    return view;
  });
  await openRace();
  edit();
  fill(allFields);
  fireEvent.click(screen.getByRole("radio", { name: "Uno tras otro" }));
  click("Confirmar datos");
  await screen.findByText("Copa Fuji", { selector: ".strategy-menu-name" });
  const sent = confirmSent(request);
  expect(sent.fields).toEqual({
    name: "Copa Fuji",
    track: "Autodromo Nazionale Monza",
    class: "LMP2",
    durationMinutes: "361",
    fuelCapacityLiters: "83.5",
    pitTransitSeconds: "26",
    startAt: "2026-12-06T12:00:00.000Z",
    driverName: "Ana Pérez",
    driverInitials: "AP",
    team: "Equipo Z",
    variantName: "Húmedo B",
    variantMode: "dry",
    variantNote: "Nota larga",
  });
  expect(sent.inputs).toEqual({
    basePaceSeconds: "91.5",
    fuelPerLapLiters: "1.9",
    raceLaps: "237",
    veCapacityPercent: "99",
    vePerLapPercent: "2.4",
    tyreLifeLaps: "44",
    degradationSeconds: "0.3",
    refuelRate: "4.5",
    veRate: "2.7",
    tyreServiceSeconds: "31",
    formationSeconds: "1",
    fuelStep: "2",
    veStep: "3",
    reserveLaps: "0.9",
    serviceMode: "sequential",
  });
});

it("confirming without changes sends the saved texts as they are", async () => {
  const saved: { form?: StrategyView["form"] } = {};
  const request = mount("ready", undefined, false, (view) => {
    if (view.form) {
      Object.assign(view.form.fields, {
        fuelCapacityLiters: "82.0",
        pitTransitSeconds: "25.00",
        startAt: "2026-12-06T12:00:00Z",
      });
      view.form.inputs.refuelRate = "4.0";
      view.form.inputs.reserveLaps = "0.80";
      saved.form = structuredClone(view.form);
    }
    return view;
  });
  await openRace();
  edit();
  click("Confirmar datos");
  await screen.findByText("Datos confirmados.");
  const sent = confirmSent(request);
  expect(sent.fields).toEqual(saved.form?.fields);
  expect(sent.inputs).toEqual(saved.form?.inputs);
});

it("confirming again without changes does not move the revision", async () => {
  const request = mount("ready");
  await openRace();
  edit();
  fill({ Depósito: "83" });
  click("Confirmar datos");
  await screen.findByText("Datos confirmados.");
  for (let again = 0; again < 2; again++) {
    edit();
    click("Confirmar datos");
    await waitFor(() =>
      expect(
        request.mock.calls.filter(([r]) => r.method === "strategy.confirm"),
      ).toHaveLength(2 + again),
    );
    await screen.findByText("Datos confirmados.");
  }
  const revisions = request.mock.calls
    .filter(([r]) => r.method === "strategy.confirm")
    .map(([r]) => (r as Confirm).revision);
  expect(revisions[1]).not.toBe(revisions[0]);
  expect(revisions[2]).toBe(revisions[1]);
});

it("blocks everything else while the form has unconfirmed data", async () => {
  const request = mount("ready");
  await openRace();
  // an earlier confirmed change makes the file unsaved, so Ctrl+S would be live
  edit();
  fill({ "Nombre de la carrera": "Copa Fuji" });
  click("Confirmar datos");
  await screen.findByText("Datos confirmados.");
  expect(screen.getByText("Sin guardar")).toBeTruthy();

  edit();
  expect(screen.getByText("Datos sin confirmar")).toBeTruthy();
  fireEvent.keyDown(window, { key: "s", ctrlKey: true });
  expect(request.mock.calls.some(([r]) => r.method === "strategy.save")).toBe(
    false,
  );
  expect(disabled(button("Más acciones de archivo"))).toBe(true);
  expect(disabled(button("Guardar"))).toBe(true);
  expect(
    disabled(
      document
        .querySelector(".strategy-menu-name")
        ?.closest("button") as HTMLElement,
    ),
  ).toBe(true);
  fireEvent.click(screen.getByRole("tab", { name: "Plan" }));
  expect(
    screen.getByRole("tab", { name: "Datos" }).getAttribute("aria-selected"),
  ).toBe("true");
  expect(button("Confirmar datos")).toBeTruthy();

  click("Cancelar edición");
  expect(screen.getByText("Sin guardar")).toBeTruthy();
  expect(disabled(button("Más acciones de archivo"))).toBe(false);
  edit();
  click("Confirmar datos");
  await screen.findByText("Datos confirmados.");
  expect(screen.getByText("Sin guardar")).toBeTruthy();
});

it("shows a clean file as saved again after cancelling an edit", async () => {
  mount("ready");
  await openRace();
  edit();
  expect(screen.getByText("Datos sin confirmar")).toBeTruthy();
  click("Cancelar edición");
  expect(screen.getByText("Guardado")).toBeTruthy();
});

it("clears the host error when confirming again, so only one alert shows", async () => {
  let failures = 1;
  mount("ready", (r) =>
    r.method === "strategy.confirm" && failures-- > 0
      ? { kind: "rejected" }
      : undefined,
  );
  await openRace();
  edit();
  fill({ "Nombre de la carrera": "Copa Fuji" });
  click("Confirmar datos");
  await screen.findByText("No se ha podido completar la acción.");
  // the focus goes back to a sensible place: the confirm button
  await waitFor(() =>
    expect(document.activeElement).toBe(button("Confirmar datos")),
  );
  fill({ Depósito: "" });
  click("Confirmar datos");
  expect(screen.getAllByRole("alert")).toHaveLength(1);
  expect(screen.getByRole("alert").textContent).toContain("Revisa 1 dato");
});

it("aligns the renderer with the host rules: positive rates, control characters, length", async () => {
  const request = mount("ready");
  await openRace();
  edit();
  fill({
    "Velocidad de repostaje": "0",
    "Velocidad de recarga de energía": "0",
    "Clase o coche": "Fu\u0007ji",
    "Nombre de la carrera": "é".repeat(257),
  });
  click("Confirmar datos");
  expect(screen.getByRole("alert").textContent).toContain("Revisa 4 datos");
  for (const name of [
    "Velocidad de repostaje",
    "Velocidad de recarga de energía",
    "Clase o coche",
    "Nombre de la carrera",
  ])
    expect(field(name).getAttribute("aria-invalid")).toBe("true");
  expect(screen.getAllByText(/^Tiene que ser mayor que 0./)).toHaveLength(2);
  expect(
    screen.getByText(/^No uses saltos de línea ni caracteres invisibles./),
  ).toBeTruthy();
  expect(screen.getByText(/^Acorta este texto./)).toBeTruthy();
  expect(confirmSent(request)).toBeUndefined();
});

it("marks empty, non numeric and badly separated numbers in their field", async () => {
  mount("ready");
  await openRace();
  edit();
  fill({
    "Nombre de la carrera": "",
    Depósito: "abc",
    "Consumo por vuelta": "1,2,3",
    "Ritmo por vuelta": "",
    Duración: "",
  });
  click("Confirmar datos");
  expect(screen.getByRole("alert").textContent).toContain("Revisa 5 datos");
  for (const name of [
    "Nombre de la carrera",
    "Depósito",
    "Consumo por vuelta",
    "Ritmo por vuelta",
    "Duración",
  ])
    expect(field(name).getAttribute("aria-invalid")).toBe("true");
  fill({ Depósito: "82,5", "Consumo por vuelta": "1,83" });
  for (const name of ["Depósito", "Consumo por vuelta"])
    expect(field(name).getAttribute("aria-invalid")).toBeNull();
});

it("does not block incoherent duration and laps: the plan uses the laps", async () => {
  const request = mount("ready");
  await openRace();
  edit();
  fill({ Duración: "180", "Vueltas que vas a dar": "3" });
  click("Confirmar datos");
  await screen.findByText("Datos confirmados.");
  const sent = confirmSent(request);
  expect(sent.fields.durationMinutes).toBe("180");
  expect(sent.inputs?.raceLaps).toBe("3");
});

it("does not bring the draft back after cancelling and editing again", async () => {
  mount("ready");
  await openRace();
  edit();
  fill({ Depósito: "99" });
  click("Cancelar edición");
  edit();
  expect(field("Depósito").value).toBe("82");
});

it("sends a single request on a double click on Confirmar datos", async () => {
  const request = mount("ready");
  await openRace();
  edit();
  fill({ Depósito: "83" });
  const confirm = button("Confirmar datos");
  fireEvent.click(confirm);
  fireEvent.click(confirm);
  await screen.findByText("Datos confirmados.");
  expect(
    request.mock.calls.filter(([r]) => r.method === "strategy.confirm"),
  ).toHaveLength(1);
});

it("puts aria-invalid only where the role allows it", async () => {
  mount("noInputs");
  await openRace();
  edit();
  click("Confirmar datos");
  const group = screen.getByRole("radiogroup", { name: "En la parada" });
  expect(group.getAttribute("aria-invalid")).toBe("true");
  expect(
    screen
      .queryAllByRole("group")
      .filter((n) => n.hasAttribute("aria-invalid")),
  ).toHaveLength(0);
});

it("confirms again after a conflict with the revision of the replaced view", async () => {
  const { seen, map } = watch();
  let conflicts = 1;
  const request = mount(
    "ready",
    (r) => {
      if (
        r.method !== "strategy.confirm" ||
        conflicts-- <= 0 ||
        !seen.view?.form
      )
        return undefined;
      // someone else really confirms a change first: the host moves on
      const other = request.host({
        kind: "request",
        id: 99,
        request: {
          ...(r as Confirm),
          fields: { ...seen.view.form.fields, name: "Cambiado fuera" },
        },
      });
      if (
        other?.kind !== "response" ||
        other.result.method !== "strategy.confirm"
      )
        throw Error("The concurrent change failed");
      return { kind: "strategyConflict", current: other.result.value };
    },
    false,
    map,
  );
  await openRace();
  edit();
  fill({ Depósito: "90" });
  click("Confirmar datos");
  await screen.findByText(/Los datos de la carrera han cambiado/);
  click("Confirmar datos");
  await screen.findByText("Datos confirmados.");
  const [first, second] = request.mock.calls
    .filter(([r]) => r.method === "strategy.confirm")
    .map(([r]) => r as Confirm);
  expect(first.revision).toBe("a".repeat(64));
  expect(second.revision).not.toBe(first.revision);
  expect(second.fields.fuelCapacityLiters).toBe("90");
  expect(screen.queryByRole("alert")).toBeNull();
  expect(field("Depósito").value).toBe("90");
});

it("does not keep the draft of one strategy when the new view has another active one", async () => {
  const { seen, map } = watch();
  mount(
    "ready",
    editedConflict(seen, (view) => {
      const other = view.events[0].strategies[1];
      view.activeStrategyId = other.id;
      if (view.form) {
        view.form.fields.name = "Otra carrera";
        view.form.fields.variantName = other.name;
      }
    }),
    false,
    map,
  );
  await openRace();
  edit();
  fill({ "Nombre de la carrera": "Mi nombre", Depósito: "90" });
  click("Confirmar datos");
  expect((await screen.findByRole("alert")).textContent).toMatch(
    /^Los datos de la carrera han cambiado fuera de esta pantalla/,
  );
  await waitFor(() =>
    expect(field("Nombre de la carrera").value).toBe("Otra carrera"),
  );
  expect(field("Depósito").value).toBe("82");
});

it("asks to sign in when the host denies the screen (no session or blocked account)", async () => {
  mount("ready", (r) =>
    r.method === "strategy.view" || r.method === "strategy.open"
      ? { kind: "denied" }
      : undefined,
  );
  expect(
    await screen.findByText(
      "Inicia sesión con una cuenta verificada y que no esté bloqueada para usar Estrategia.",
    ),
  ).toBeTruthy();
  expect(screen.queryByText("No se ha podido completar la acción.")).toBeNull();
});

it("al volver enseña al momento el plan que tenía, sin esperar al anfitrión (#3049)", async () => {
  const request = mount("base");
  // con la vista del anfitrión pintada
  await screen.findByRole("heading", { level: 1 });
  const before = document.body.textContent;
  cleanup();
  request.mockImplementation(() => new Promise<never>(() => {}));
  render(shell(request));
  expect(document.body.textContent).toBe(before);
});

it("asks before discarding unsaved changes and keeps them if told to", async () => {
  const request = mount("empty");
  await openWizard();
  completeWizard();
  click("Crear carrera");
  await screen.findByText("Sin guardar");
  const sent = () =>
    request.mock.calls.filter(([r]) => r.method === "strategy.discard").length;

  await fileMenu("Descartar cambios");
  const dialog = await screen.findByRole("alertdialog");
  expect(sent()).toBe(0);
  click("Seguir editando");
  await waitFor(() => expect(dialog.isConnected).toBe(false));
  expect(sent()).toBe(0);
  expect(screen.getByText("Sin guardar")).toBeTruthy();

  await fileMenu("Descartar cambios");
  await screen.findByRole("alertdialog");
  click("Descartar cambios");
  await waitFor(() => expect(sent()).toBe(1));
});
