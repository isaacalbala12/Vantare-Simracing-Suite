import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState, useSyncExternalStore } from "react";
import {
  defaultZoom,
  type LauncherView,
  palettes,
} from "../../contract/generated/contract";
import { zoomStep } from "../../window-zoom";
import { Glyph } from "../assets/icons/Glyph";
import { accountText, cuentaText } from "../i18n/account.es";
import { ajustes, ajustesIndex } from "../i18n/ajustes.es";
import { commandsText } from "../i18n/commands.es";
import { paletteNames, t } from "../i18n/es";
import { frameText } from "../i18n/frame";
import { zoomText } from "../i18n/zoom.es";
import { RendererQa } from "../qa/entry";
import { useAttention } from "../screens/home/attention";
import { filtered } from "../screens/notifications/center";
import { NotificationsPopover } from "../screens/notifications/NotificationsPopover";
import {
  NotificationsProvider,
  useNotifications,
} from "../screens/notifications/NotificationsState";
import { IconButton } from "../ui/Button";
import { planKind } from "../ui/cuenta/plan-kind";
import { Avatar, Callout } from "../ui/Data";
import {
  CommandPalette,
  ContextRail,
  type MenuItem,
  PageHeader,
  Sidebar,
  StatusMark,
  TitleBar,
} from "../ui/Frame";
import {
  chords,
  chordText,
  hubShortcut,
  isZoomAction,
  watchChords,
} from "../ui/hub-shortcuts";
import { initials } from "../ui/initials";
import { ToastViewport } from "../ui/Layers";
import { SaveWarnings } from "../ui/SaveWarnings";
import {
  ActionGroup,
  ContentStack,
  InfoList,
  ShellLayout,
} from "../ui/ShellLayout";
import { useNarrow } from "../ui/useNarrow";
import { currentZoomLimit, useWindowZoomLimit } from "../ui/window-zoom";
import { useAccountSession } from "./AccountSession";
import { useAccount } from "./AccountState";
import { ClosedSection } from "./ClosedSection";
import { coreKey, offline, useHost } from "./Host";
import { HubMounted } from "./HubMounted";
import { launcherAccess, useLauncherLaunch } from "./LauncherLaunch";
import {
  closed,
  family,
  holdsTesting,
  isSection,
  lock,
  menu,
  menuEntry,
  navigation,
  railMenu,
  strategyOpen,
  visible,
} from "./navigation";
import { useAutoLoadPilot, usePilot } from "./PilotState";
import { profileCommands } from "./profile-commands";
import { RaceProvider, useRace } from "./Race";
import { RaceMini } from "./RaceMini";
import { RecordingStoppedNotice } from "./RecordingStoppedNotice";
import { RegisteredScreen, useScreensAhead } from "./ScreenRegistry";
import { RailToggle, sectionIcons } from "./SectionChrome";
import { useSettings } from "./SettingsState";
import { type Section, useUi } from "./UiState";
import { UpcomingFlyout } from "./UpcomingFlyout";
import { useUpdates } from "./UpdatesState";
import { WindowControls } from "./WindowControls";

/** Los apartados de Ajustes, para el menú de la cuenta. */
const settingsTabs = [
  "account",
  "general",
  "appearance",
  "performance",
  "shortcuts",
  "privacy",
  "help",
] as const;
export function Shell() {
  return (
    <NotificationsProvider>
      <RaceProvider>
        <ShellContent />
      </RaceProvider>
      <HubMounted />
    </NotificationsProvider>
  );
}
function ShellContent() {
  useScreensAhead();
  const keys = useSyncExternalStore(watchChords, chords);
  const zoomLimit = useWindowZoomLimit();
  const host = useHost();
  const attention = useAttention().filter((item) => item.needs).length;
  const race = useRace();
  const center = useNotifications();
  // Plegado, el menú de sección se abre flotando; y el panel de Próximas.
  const [floating, setFloating] = useState(false);
  const [upcomingOpen, setUpcoming] = useState(false);
  const query = useQueryClient();
  const settings = useSettings();
  // keeps the updates view loaded and live for the whole window
  useUpdates();
  const analisisBeta = settings.view?.general.analisisBeta;
  const editBlocked =
    !settings.view ||
    settings.pending ||
    settings.view.protected ||
    Boolean(settings.error);
  const { data: core = offline } = useQuery({
    queryKey: coreKey,
    queryFn: async () => offline,
    enabled: false,
  });
  // AccountProvider already sequences reads against publications and access intents.
  // A second cache here could let an old GET overwrite the new account's identity.
  const session = useAccountSession();
  const { confirmed } = useSyncExternalStore(
    session.subscribe,
    session.getSnapshot,
  );
  const { value } = useAccount();
  const account = confirmed ? value : undefined;
  useEffect(() => {
    const off = host.client?.listen((message) => {
      if (message.kind === "event" && message.event.topic === "launcher")
        query.setQueryData(["launcher"], message.event.value);
    });
    const unsubscribe = host.client?.subscribe("launcher");
    return () => {
      off?.();
      unsubscribe?.();
    };
  }, [host.client, query]);
  // El nombre y la foto del Hub mandan; sin ellos, los de la cuenta. La identidad
  // de QA va aparte de las dos.
  const signedIn = account?.session === "signedIn";
  useAutoLoadPilot(signedIn && !host.hello?.demo);
  const saved = usePilot().view?.fields;
  // El servidor solo lo dice cuando se ha abierto Cuenta; hasta entonces, «Beta».
  const plan = signedIn && account ? planKind(account) : undefined;
  const profileName = host.hello?.demo
    ? (host.hello.demoName ?? "")
    : signedIn
      ? saved?.publicName.trim() || account.name
      : "";
  const profilePhoto =
    !host.hello?.demo && signedIn
      ? saved?.photo
        ? `data:image/jpeg;base64,${saved.photo}`
        : (account.photo ?? undefined)
      : undefined;
  const ui = useUi((state) => state);
  // Por debajo, el menú no cabe en ninguna sección.
  const narrow = useNarrow(1099);
  const tight = useNarrow(1359);
  const folded = ui.sidebarCollapsed || narrow;
  // En una ventana estrecha no hay sitio para desplegarlo: se abre flotando.
  const toggleMenu = () => {
    if (narrow) setFloating((open) => !open);
    else {
      setFloating(false);
      ui.toggleSidebar();
    }
  };
  // biome-ignore lint/correctness/useExhaustiveDependencies: al cambiar de sección se cierran.
  useEffect(() => {
    setFloating(false);
    setUpcoming(false);
  }, [ui.section]);
  // Análisis pierde columnas junto al menú: ahí entra plegado antes.
  const { canvasSidebar } = ui;
  const foldsAnalysis = ui.section === "analysis" && tight;
  useEffect(() => {
    if (!foldsAnalysis) return;
    canvasSidebar(true);
    return () => canvasSidebar(false);
  }, [foldsAnalysis, canvasSidebar]);
  // El menú flotante se cierra al pulsar fuera o al elegir un apartado.
  useEffect(() => {
    if (!floating) return;
    const outside = (event: PointerEvent) => {
      if (
        event.target instanceof Element &&
        !event.target.closest(".v-sidebar,.v-popup,.h-popup,.v-titlebar")
      )
        setFloating(false);
    };
    // Las pestañas llegan por un portal: su clic no sube por React hasta el menú,
    // así que se mira en el documento. Las flechas no cierran.
    const entry = (event: Event) =>
      event.target instanceof Element &&
      !!event.target.closest(
        '.v-menu :is([role="tab"], .v-menu-item):not([data-flyout-trigger], [aria-disabled="true"])',
      );
    const close = () => {
      setFloating(false);
      // Lo pulsado se esconde con el menú: el foco vuelve a su icono.
      document.querySelector<HTMLElement>(".v-rail [aria-expanded]")?.focus();
    };
    // Al pulsar ya se elige, y la pantalla nueva puede quitar esa pestaña antes de
    // soltar: entonces no hay clic. Se recuerda y se cierra al soltar.
    let pressed = false;
    const press = (event: PointerEvent) => {
      pressed = event.button === 0 && entry(event);
    };
    const release = () => {
      // Después del clic, que en los botones del menú es lo que navega.
      if (pressed) setTimeout(close);
      pressed = false;
    };
    const chosen = (event: MouseEvent) => {
      if (entry(event)) close();
    };
    document.addEventListener("pointerdown", outside, true);
    document.addEventListener("pointerdown", press, true);
    document.addEventListener("pointerup", release);
    document.addEventListener("click", chosen);
    // El foco entra en el menú, en lo que ya está elegido: enfocar otra pestaña
    // la elegiría.
    const menu = document.querySelector(".v-menu");
    (
      menu?.querySelector<HTMLElement>(
        '[role="tab"][aria-selected="true"], [aria-current="page"]',
      ) ?? menu?.querySelector<HTMLElement>("button:not([role=tab])")
    )?.focus();
    return () => {
      document.removeEventListener("pointerdown", outside, true);
      document.removeEventListener("pointerdown", press, true);
      document.removeEventListener("pointerup", release);
      document.removeEventListener("click", chosen);
    };
  }, [floating]);
  // The frame retains its subscription across screen changes.
  const {
    data: launcher,
    isFetching: launcherLoading,
    isError: launcherFailed,
    refetch: refreshLauncher,
  } = useQuery<LauncherView>({
    queryKey: ["launcher"],
    enabled: !!host.client && !core.live,
    queryFn: async () => {
      if (!host.client) throw new Error("Host unavailable");
      const reply = await host.client.request({ method: "launcher.get" });
      if (reply.method !== "launcher.get")
        throw new Error("Unexpected launcher reply");
      return reply.value;
    },
  });
  useEffect(() => {
    if (ui.commandsOpen && host.client && !core.live)
      void refreshLauncher({ cancelRefetch: false });
  }, [ui.commandsOpen, host.client, core.live, refreshLauncher]);
  const {
    launchFavorite,
    launchProfile,
    pending: profileWaiting,
  } = useLauncherLaunch(core, launcher);
  const isUpcoming = (section: Section) =>
    section === "strategy" && !strategyOpen(core.access, analisisBeta);
  const items = navigation(core.access, analisisBeta).map((item) =>
    isUpcoming(item.id) ? { ...item, locked: undefined } : item,
  );
  const inBeta = (section: Section) =>
    closed(section, core.access, analisisBeta) === "beta";
  // Análisis está en el menú aunque aún no se abra: el buscador también lo tiene.
  const destinations = items.some((item) => item.id === "analysis")
    ? items
    : [
        ...items,
        {
          id: "analysis" as const,
          icon: "i-telemetria" as const,
          label: frameText.sections.analysis,
          locked: inBeta("analysis") ? undefined : commandsText.soon,
        },
      ];
  const inTest = visible("testing", core.access);
  // Las del menú se abren siempre: si falta algo, la pantalla lo explica.
  const rail = railMenu(core.access, analisisBeta);
  const inMenu = (section: Section) => rail.some((item) => item.id === section);
  function navigate(section: Section) {
    if (
      closed(section, core.access, analisisBeta) ||
      isUpcoming(section) ||
      (visible(section, core.access, analisisBeta) &&
        !lock(section, core.access, analisisBeta))
    )
      ui.navigate(section);
  }
  function zoom(direction: -1 | 0 | 1) {
    if (
      !settings.view ||
      settings.pending ||
      settings.view.protected ||
      settings.error
    )
      return;
    const value = zoomStep(settings.view.zoom, direction, currentZoomLimit());
    if (value !== settings.view.zoom) settings.update({ field: "zoom", value });
  }
  function toggleTheme() {
    if (
      settings.view &&
      !settings.pending &&
      !settings.view.protected &&
      !settings.error
    )
      settings.update({
        field: "scheme",
        value:
          document.documentElement.dataset.scheme === "dark" ? "light" : "dark",
      });
  }
  // Si se pierde el derecho con el Ingeniero abierto, su pantalla lo dice.
  const cut = ui.section === "engineer" && !core.access.engineer;
  const section =
    cut || inMenu(ui.section) || visible(ui.section, core.access, analisisBeta)
      ? ui.section
      : "home";
  const reason = closed(section, core.access, analisisBeta);
  useEffect(() => {
    if (ui.section !== section) ui.navigate(section);
  }, [ui.section, ui.navigate, section]);
  useEffect(() => {
    function key(event: KeyboardEvent) {
      if (event.isComposing) return;
      if (event.key === "Escape") {
        ui.commands(false);
        ui.notices(false);
        // Con un panel encima, Escape cierra ese primero.
        if (floating && !event.defaultPrevented && !upcomingOpen) {
          setFloating(false);
          document
            .querySelector<HTMLElement>(".v-rail [aria-current=page]")
            ?.focus();
        }
        return;
      }
      const action = hubShortcut(event);
      if (!action) return;
      if (action === "commands") {
        event.preventDefault();
        ui.commands(!ui.commandsOpen);
        return;
      }
      // Zoom applies to the whole window, including an editable field or a
      // nested Select. The normal settings/viewport guards still own the write.
      if (isZoomAction(action)) {
        event.preventDefault();
        zoom(action === "zoomReset" ? 0 : action === "zoomOut" ? -1 : 1);
        return;
      }
      const target = event.target;
      if (
        target instanceof HTMLElement &&
        (target.isContentEditable ||
          target.closest(
            "input,textarea,select,[role=textbox],[role=combobox]",
          ))
      )
        return;
      event.preventDefault();
      if (action === "sidebar") toggleMenu();
      if (action === "context") ui.toggleRail();
      if (action === "notifications") ui.notices(!ui.noticesOpen);
      if (action === "launch") void launchFavorite();
    }
    window.addEventListener("keydown", key);
    return () => window.removeEventListener("keydown", key);
  });
  const launchBlocked =
    launcherAccess(core) ??
    (core.live
      ? commandsText.live
      : launcherFailed
        ? commandsText.readFailed
        : launcherLoading
          ? commandsText.loading
          : profileWaiting
            ? commandsText.pending
            : undefined);
  const settingsBlocked = !editBlocked
    ? undefined
    : settings.pending
      ? commandsText.settingsSaving
      : settings.error
        ? commandsText.settingsError
        : settings.view?.protected
          ? commandsText.settingsProtected
          : commandsText.settingsLoading;
  function zoomReason(direction: -1 | 0 | 1) {
    if (editBlocked || !settings.view) return settingsBlocked;
    if (direction === 0)
      return defaultZoom > zoomLimit ? zoomText.resetUnavailable : undefined;
    if (
      zoomStep(settings.view.zoom, direction, zoomLimit) === settings.view.zoom
    )
      return direction < 0
        ? zoomText.lessUnavailable
        : zoomText.moreUnavailable;
    return undefined;
  }
  const title =
    items.find((item) => item.id === ui.section)?.label ??
    (ui.section === "account" ? accountText.title : t("settings.title"));
  // La cuenta se abre desde Ajustes y los avisos desde Inicio: su menú sigue ahí.
  const active =
    section === "account"
      ? "settings"
      : section === "notifications"
        ? "home"
        : menuEntry(section);
  const menuTitle =
    menu.find((item) => item.id === active)?.label ?? frameText.settings;
  const tester =
    core.access.verified && !core.access.blocked && core.access.tester;
  // Los apartados de Inicio; los demás son las pestañas de cada pantalla.
  const entries: MenuItem[] | undefined =
    active === "home"
      ? [
          {
            id: "summary",
            label: frameText.summary,
            glyph: "layers",
            current: section === "home",
            run: () => navigate("home"),
          },
          ...(race.calendar.allowed
            ? [
                {
                  id: "upcoming",
                  label: frameText.upcoming,
                  glyph: "calendar" as const,
                  flyout: { id: "upcoming", open: upcomingOpen },
                  run: () => setUpcoming((open) => !open),
                },
              ]
            : []),
          {
            id: "notices",
            label: frameText.notices,
            glyph: "bell",
            current: section === "notifications",
            run: () => ui.notices(true),
          },
          {
            id: "roadmap",
            label: frameText.sections.roadmap,
            glyph: "flag",
            current: section === "roadmap",
            locked: lock("roadmap", core.access),
            run: () => navigate("roadmap"),
          },
          ...(inTest
            ? [
                {
                  id: "testing",
                  label: frameText.sections.tests,
                  glyph: "clipboard-check" as const,
                  current: section === "testing",
                  run: () => navigate("testing"),
                },
              ]
            : []),
        ]
      : section === "account"
        ? settingsTabs.map((tab) => ({
            id: tab,
            label: t(`settings.${tab}`),
            glyph: sectionIcons[tab],
            current: tab === "account",
            run: () => {
              if (tab !== "account") ui.openSettings(tab);
            },
          }))
        : undefined;
  return (
    <ShellLayout
      collapsed={folded}
      toasts={<ToastViewport closeLabel={t("shell.close")} inline />}
      header={
        <TitleBar
          controls={<WindowControls />}
          notice={
            <>
              {ui.section !== "settings" && (
                <SaveWarnings onSettings={() => ui.navigate("settings")} />
              )}
              <RecordingStoppedNotice hidden={section === "studio"} />
            </>
          }
          navigation={
            <>
              <IconButton
                variant="ghost"
                label={folded ? frameText.unfold : frameText.fold}
                aria-expanded={!folded || floating}
                onClick={toggleMenu}
              >
                <Glyph name="panel-left" />
              </IconButton>
              <IconButton
                variant="ghost"
                label={frameText.back}
                disabled={ui.position === 0}
                onClick={ui.back}
              >
                <Glyph name="chevron-left" />
              </IconButton>
              <IconButton
                variant="ghost"
                label={frameText.forward}
                disabled={ui.position >= ui.history.length - 1}
                onClick={ui.forward}
              >
                <Glyph name="chevron-right" />
              </IconButton>
            </>
          }
          status={
            <>
              {core.services === "unavailable" && (
                <StatusMark label={frameText.offline} icon="wifi-off" />
              )}
              <StatusMark
                on={core.live}
                label={core.live ? frameText.onTrack : frameText.offTrack}
              />
            </>
          }
          actions={
            <ActionGroup>
              <RailToggle
                label={frameText.rail}
                collapsed={ui.railCollapsed}
                onToggle={ui.toggleRail}
              />
              <CommandPalette
                title={t("shell.commands")}
                description={t("shell.commandsHelp")}
                trigger={null}
                empty={t("shell.emptyCommands")}
                notice={launcherFailed ? commandsText.readFailed : undefined}
                commands={[
                  ...[
                    "home",
                    "calendar",
                    "launcher",
                    "studio",
                    "strategy",
                    "engineer",
                    "analysis",
                    "testing",
                    "roadmap",
                    "settings",
                  ]
                    .flatMap((id) =>
                      destinations.filter((item) => item.id === id),
                    )
                    .map((item) => ({
                      id: item.id,
                      label:
                        menu.find((entry) => entry.id === item.id)?.label ??
                        family(item.id)?.find(
                          (entry) => entry.section === item.id,
                        )?.label ??
                        item.label,
                      group: "navigation" as const,
                      icon: item.icon,
                      glyph: menu.find((entry) => entry.id === item.id)?.glyph,
                      meta: inBeta(item.id)
                        ? commandsText.beta
                        : isUpcoming(item.id)
                          ? core.access.verified &&
                            !core.access.blocked &&
                            // PlanView::Founders is Rust's projection of the
                            // verified LaunchV1 catalog (account/mod.rs).
                            account?.plan?.kind === "founders"
                            ? commandsText.included
                            : commandsText.soon
                          : (item.locked ??
                            commandsText.meta[
                              item.id as keyof typeof commandsText.meta
                            ]),
                      trail:
                        commandsText.meta[
                          item.id as keyof typeof commandsText.meta
                        ],
                      locked: isUpcoming(item.id) && !inBeta(item.id),
                      disabled: isUpcoming(item.id)
                        ? false
                        : !!lock(item.id, core.access, analisisBeta),
                      run: () => navigate(item.id),
                    })),
                  ...(
                    [
                      {
                        id: "account",
                        label: commandsText.account,
                        meta: commandsText.accountMeta,
                        icon: "i-cuenta",
                      },
                      {
                        id: "notifications",
                        label: commandsText.notifications,
                        meta: commandsText.notificationsMeta,
                        icon: "v-bell",
                      },
                    ] as const
                  ).map((item) => ({
                    ...item,
                    trail: item.meta,
                    meta: lock(item.id, core.access) ?? item.meta,
                    group: "navigation" as const,
                    disabled: !!lock(item.id, core.access),
                    run: () => navigate(item.id),
                  })),
                  {
                    id: "theme",
                    label: t("shell.toggleTheme"),
                    icon: "v-palette",
                    meta: settingsBlocked,
                    disabled: editBlocked,
                    run: toggleTheme,
                  },
                  ...palettes.map((value) => ({
                    id: `palette:${value}`,
                    label: commandsText.palette(paletteNames[value]),
                    icon: "v-palette" as const,
                    meta: settingsBlocked ?? commandsText.paletteMeta,
                    disabled: editBlocked,
                    run: () => settings.update({ field: "palette", value }),
                  })),
                  {
                    id: "sidebar",
                    label: t("shell.sidebar"),
                    icon: "v-side",
                    shortcut: chordText(keys.sidebar),
                    run: toggleMenu,
                  },
                  {
                    id: "rail",
                    label: commandsText.context,
                    meta: commandsText.contextMeta,
                    icon: "v-side",
                    shortcut: chordText(keys.context),
                    run: ui.toggleRail,
                  },
                  {
                    id: "notices",
                    label: t("shell.notices"),
                    icon: "v-bell",
                    shortcut: chordText(keys.notifications),
                    run: () => ui.notices(true),
                  },
                  {
                    id: "zoom-less",
                    label: t("general.zoomLess"),
                    meta: zoomReason(-1),
                    shortcut: commandsText.shortcut.zoomOut,
                    disabled:
                      editBlocked ||
                      !settings.view ||
                      zoomStep(settings.view.zoom, -1, zoomLimit) ===
                        settings.view.zoom,
                    run: () => zoom(-1),
                  },
                  {
                    id: "zoom-more",
                    label: t("general.zoomMore"),
                    meta: zoomReason(1),
                    shortcut: commandsText.shortcut.zoomIn,
                    disabled:
                      editBlocked ||
                      !settings.view ||
                      zoomStep(settings.view.zoom, 1, zoomLimit) ===
                        settings.view.zoom,
                    run: () => zoom(1),
                  },
                  {
                    id: "zoom-reset",
                    label: t("general.zoomReset"),
                    meta: zoomReason(0),
                    shortcut: commandsText.shortcut.zoomReset,
                    disabled: editBlocked || defaultZoom > zoomLimit,
                    run: () => zoom(0),
                  },
                  {
                    id: "favorite",
                    label: t("shell.favorite"),
                    icon: "v-launch",
                    shortcut: chordText(keys.launch),
                    meta:
                      launchBlocked ??
                      (launcher?.running
                        ? commandsText.running
                        : commandsText.profile),
                    disabled: !!launchBlocked || !!launcher?.running,
                    run: () => void launchFavorite(),
                  },
                  ...ajustesIndex
                    .filter(
                      (item) =>
                        item.row !== "analisisBeta" ||
                        holdsTesting(core.access),
                    )
                    .map((item) => ({
                      id: `ajuste:${item.page}:${item.row}`,
                      label: item.label,
                      words: item.words,
                      searchOnly: true,
                      icon: "i-ajustes" as const,
                      meta: ajustes[item.page],
                      run: () => ui.openSettings(item.page, item.row),
                    })),
                  {
                    id: "close",
                    label: t("shell.closeHub"),
                    icon: "i-ajustes",
                    run: () => host.client?.closeWindow(),
                  },
                  ...profileCommands(
                    launcher,
                    launchBlocked,
                    (profile, revision) =>
                      void launchProfile(profile, revision),
                  ),
                ]}
                open={ui.commandsOpen}
                onOpenChange={ui.commands}
              />
              <NotificationsPopover />
            </ActionGroup>
          }
        />
      }
      sidebar={
        <div className="v-shell-nav">
          <Sidebar
            label={t("shell.navigation")}
            items={rail.map((item) => ({
              ...item,
              locked:
                item.id === "launcher" || item.id === "studio"
                  ? lock(item.id, core.access)
                  : undefined,
              count:
                item.id === "home" && ui.section !== "home"
                  ? attention
                  : undefined,
            }))}
            footer={[
              {
                id: "settings",
                label: frameText.settings,
                glyph: "sliders-horizontal",
              },
            ]}
            active={active}
            current={section}
            collapsed={folded}
            floating={floating}
            onFloating={setFloating}
            onSelect={(id) => {
              if (isSection(id)) navigate(id);
            }}
            search={{
              label: frameText.search,
              shortcut: chordText(keys.commands),
              run: () => ui.commands(true),
            }}
            title={menuTitle}
            entries={entries}
            launch={(collapsed) => <RaceMini collapsed={collapsed} />}
            account={{
              label: accountText.navigationLabel(
                profileName.trim() ? initials(profileName) : "",
              ),
              name: profileName || t("shell.anonymous"),
              plan: core.access.tester
                ? frameText.plan.tester
                : plan
                  ? cuentaText.planNames[plan]
                  : frameText.plan.free,
              avatar: (
                <Avatar
                  label={profileName || t("shell.anonymous")}
                  initials={initials(profileName)}
                  src={profilePhoto}
                />
              ),
            }}
          />
          <UpcomingFlyout
            open={upcomingOpen}
            onClose={() => setUpcoming(false)}
          />
        </div>
      }
      rail={
        isUpcoming(ui.section) ? null : (
          <ContextRail
            label={t("shell.rail")}
            collapsed={ui.railCollapsed}
            onToggle={ui.toggleRail}
            toggleLabel={t("shell.railToggle")}
          >
            <ContentStack>
              <InfoList
                items={[
                  {
                    label: t("shell.version"),
                    value: settings.view?.version ?? t("settings.loading"),
                  },
                  {
                    label: t("shell.shortcuts"),
                    value: chordText(keys.commands),
                  },
                  { label: t("shell.sidebar"), value: chordText(keys.sidebar) },
                  {
                    label: t("shell.railToggle"),
                    value: chordText(keys.context),
                  },
                  { label: t("general.zoom"), value: t("shell.ctrlZoom") },
                ]}
              />
            </ContentStack>
          </ContextRail>
        )
      }
    >
      <ContentStack>
        {(section === "calendar" ||
          section === "analysis" ||
          (section === "strategy" && reason === "beta")) &&
        reason ? (
          <ClosedSection section={section} reason={reason} />
        ) : (
          <RegisteredScreen
            section={section}
            loading={t("settings.loading")}
            fallback={
              <ContentStack>
                <PageHeader title={title} />
                <Callout title={t("shell.soon")} />
              </ContentStack>
            }
          />
        )}
        <RendererQa />
      </ContentStack>
    </ShellLayout>
  );
}
