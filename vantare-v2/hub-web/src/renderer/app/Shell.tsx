import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useSyncExternalStore } from "react";
import {
  defaultZoom,
  type LauncherView,
  palettes,
} from "../../contract/generated/contract";
import { zoomStep } from "../../window-zoom";
import { Glyph } from "../assets/icons/Glyph";
import { accountText } from "../i18n/account.es";
import { commandsText } from "../i18n/commands.es";
import { paletteNames, t } from "../i18n/es";
import { frameText } from "../i18n/frame";
import { shellText } from "../i18n/shell.es";
import { upcoming } from "../i18n/upcoming";
import { zoomText } from "../i18n/zoom.es";
import { RendererQa } from "../qa/entry";
import { useAttention } from "../screens/home/attention";
import {
  launcherSelectionKey,
  useLauncherSnapshot,
} from "../screens/launcher/state";
import { NotificationsPopover } from "../screens/notifications/NotificationsPopover";
import { NotificationsProvider } from "../screens/notifications/NotificationsState";
import { IconButton } from "../ui/Button";
import { Avatar, Callout } from "../ui/Data";
import {
  CommandPalette,
  ContextRail,
  PageHeader,
  SectionBar,
  SiblingSwitch,
  Sidebar,
  SidebarProfiles,
  StatusMark,
  TitleBar,
} from "../ui/Frame";
import { hubShortcut, isZoomAction } from "../ui/hub-shortcuts";
import { initials } from "../ui/initials";
import { ToastViewport } from "../ui/Layers";
import { profileTint } from "../ui/launcher/profileColor";
import { SaveWarnings } from "../ui/SaveWarnings";
import {
  ActionGroup,
  ContentStack,
  InfoList,
  ShellLayout,
} from "../ui/ShellLayout";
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
  isSection,
  lock,
  menu,
  menuEntry,
  navigation,
  strategyOpen,
  visible,
} from "./navigation";
import { useNewProfile } from "./new-profile";
import { profileCommands } from "./profile-commands";
import { RaceProvider } from "./Race";
import { RaceMini } from "./RaceMini";
import { RecordingStoppedNotice } from "./RecordingStoppedNotice";
import { RegisteredScreen } from "./ScreenRegistry";
import { RailToggle } from "./SectionChrome";
import { useSettings } from "./SettingsState";
import { type Section, useUi } from "./UiState";
import { useUpdates } from "./UpdatesState";
import { WindowControls } from "./WindowControls";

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
  const zoomLimit = useWindowZoomLimit();
  const host = useHost();
  const attention = useAttention().filter((item) => item.needs).length;
  const newProfile = useNewProfile();
  const { selected: selectedProfile } = useLauncherSnapshot();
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
  // QA identity stays separate from both account data and the editable pilot draft.
  const profileName = host.hello?.demo
    ? (host.hello.demoName ?? "")
    : account?.session === "signedIn"
      ? account.name
      : "";
  const profilePhoto =
    !host.hello?.demo && account?.session === "signedIn"
      ? (account.photo ?? undefined)
      : undefined;
  const ui = useUi((state) => state);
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
    section === "engineer" ||
    (section === "strategy" && !strategyOpen(core.access, analisisBeta));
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
  // Las seis del menú se abren siempre: si falta algo, la pantalla lo explica.
  const inMenu = (section: Section) => menu.some((item) => item.id === section);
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
  const section =
    inMenu(ui.section) || visible(ui.section, core.access, analisisBeta)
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
      if (action === "sidebar") ui.toggleSidebar();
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
  const relatives = family(section)?.filter(
    (item) => item.section !== "testing" || inTest,
  );
  return (
    <ShellLayout
      collapsed={ui.sidebarCollapsed}
      toasts={<ToastViewport closeLabel={t("shell.close")} inline />}
      bar={
        <SectionBar
          siblings={
            relatives && relatives.length > 1 ? (
              <SiblingSwitch
                label={frameText.within(
                  menuEntry(section) === "strategy"
                    ? frameText.sections.strategy
                    : frameText.tests,
                )}
                value={section}
                options={relatives.map((item) => ({
                  value: item.section,
                  label: item.label,
                }))}
                onChange={(value) => {
                  if (isSection(value)) navigate(value);
                }}
              />
            ) : undefined
          }
        />
      }
      header={
        <TitleBar
          controls={<WindowControls />}
          navigation={
            <>
              <IconButton
                variant="ghost"
                label={ui.sidebarCollapsed ? frameText.unfold : frameText.fold}
                aria-expanded={!ui.sidebarCollapsed}
                onClick={ui.toggleSidebar}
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
                    shortcut: commandsText.shortcut.sidebar,
                    run: ui.toggleSidebar,
                  },
                  {
                    id: "rail",
                    label: commandsText.context,
                    meta: commandsText.contextMeta,
                    icon: "v-side",
                    shortcut: commandsText.shortcut.context,
                    run: ui.toggleRail,
                  },
                  {
                    id: "notices",
                    label: t("shell.notices"),
                    icon: "v-bell",
                    shortcut: commandsText.shortcut.notices,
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
                    shortcut: commandsText.shortcut.launch,
                    meta:
                      launchBlocked ??
                      (launcher?.running
                        ? commandsText.running
                        : commandsText.profile),
                    disabled: !!launchBlocked || !!launcher?.running,
                    run: () => void launchFavorite(),
                  },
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
        <Sidebar
          label={t("shell.navigation")}
          items={menu.map((item) => {
            const locked =
              item.id === "launcher" || item.id === "studio"
                ? lock(item.id, core.access)
                : undefined;
            return {
              ...item,
              locked,
              count:
                item.id === "home" && ui.section !== "home"
                  ? attention
                  : undefined,
            };
          })}
          footer={[
            {
              id: inTest ? "testing" : "roadmap",
              label: frameText.tests,
              glyph: "clipboard-check",
              locked: inTest ? undefined : lock("roadmap", core.access),
            },
            {
              id: "settings",
              label: frameText.settings,
              glyph: "sliders-horizontal",
            },
          ]}
          active={
            section === "roadmap" && !inTest ? "roadmap" : menuEntry(section)
          }
          collapsed={ui.sidebarCollapsed}
          onSelect={(id) => {
            if (isSection(id)) navigate(id);
          }}
          search={{
            label: frameText.search,
            shortcut: frameText.searchKey,
            run: () => ui.commands(true),
          }}
          profiles={
            launcher?.profiles.length ? (
              <SidebarProfiles
                label={frameText.profiles}
                add={{
                  label: frameText.newProfile,
                  run: () => void newProfile(),
                }}
                selected={section === "launcher" ? selectedProfile : undefined}
                profiles={launcher.profiles.map((profile) => ({
                  tint: profileTint(profile.apps),
                  id: profile.id,
                  name: profile.name,
                  label: frameText.openProfile(profile.name),
                  favorite: profile.favorite ? frameText.favorite : undefined,
                  open: () => {
                    query.setQueryData(launcherSelectionKey, profile.id);
                    navigate("launcher");
                  },
                }))}
              />
            ) : undefined
          }
          launch={<RaceMini collapsed={ui.sidebarCollapsed} />}
          account={{
            label: accountText.navigationLabel(
              profileName.trim() ? initials(profileName) : "",
            ),
            name: profileName || t("shell.anonymous"),
            plan: core.access.tester
              ? frameText.plan.tester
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
                  { label: t("shell.shortcuts"), value: t("shell.ctrlK") },
                  { label: t("shell.sidebar"), value: t("shell.ctrlB") },
                  { label: t("shell.railToggle"), value: t("shell.ctrlAltB") },
                  { label: t("general.zoom"), value: t("shell.ctrlZoom") },
                ]}
              />
            </ContentStack>
          </ContextRail>
        )
      }
    >
      <ContentStack>
        {ui.section !== "settings" && (
          <SaveWarnings onSettings={() => ui.navigate("settings")} />
        )}
        {/* Studio fills a fixed height that cannot scroll past a banner. */}
        <RecordingStoppedNotice hidden={section === "studio"} />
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
