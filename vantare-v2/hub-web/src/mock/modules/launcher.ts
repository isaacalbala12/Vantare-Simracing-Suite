import homeFixture from "../../../fixtures/inicio-base.json";
import launcherFixture from "../../../fixtures/launcher-base.json";
import editorFixture from "../../../fixtures/launcher-editor.json";
import type {
  HostToUi,
  ProfileDraft,
  UiToHost,
} from "../../contract/generated/contract";
import {
  launcherLimits,
  profileCopySuffix,
  profileLimits,
  residentStepLimit,
} from "../../contract/generated/contract";
import type { MockContext, MockHandler } from "../context";
import { homeScene } from "../home-scenes";
import { createLauncherAppsMock } from "../launcher-apps";
import { profileActionReply } from "../profile-actions";
export function create(context: MockContext): MockHandler {
  const { sceneName, core } = context;
  if (sceneName.startsWith("launcher-")) {
    core.rights = "connected";
    core.access.verified = true;
    core.accountGeneration = "a".repeat(64);
  }
  const launcher = structuredClone(
    launcherFixture,
  ) as import("../../contract/generated/contract").LauncherView;
  context.launcherData = launcher;
  if (sceneName === "launcher-importado") launcher.profiles[0].imported = true;
  if (
    sceneName.startsWith("launcher-control-") ||
    sceneName.startsWith("launcher-results-")
  ) {
    core.accountGeneration = "a".repeat(64);
    core.services = "connected";
    launcher.apps.forEach((app) => {
      app.available = app.id !== "lmu";
    });
    if (sceneName === "launcher-control-no-steps")
      launcher.profiles[0].apps = ["lmu"];
  }
  if (sceneName === "launcher-results-many") {
    launcher.profiles[0].description =
      "Varias aplicaciones repetidas en la misma secuencia.";
    launcher.profiles[0].apps = Array.from(
      { length: residentStepLimit },
      (_, index) => (index ? "obs" : "lmu"),
    );
  }
  if (
    sceneName === "launcher-ready" ||
    sceneName.startsWith("launcher-notice-") ||
    sceneName === "launcher-editor-ready" ||
    sceneName.startsWith("launcher-editor-custom") ||
    sceneName === "launcher-conflicto"
  ) {
    launcher.apps.forEach((app) => {
      app.available = true;
    });
    launcher.profiles.forEach((profile) => {
      profile.launchable = true;
    });
  }
  if (sceneName === "inicio-base" || homeScene(sceneName)) {
    core.accountGeneration = "a".repeat(64);
    const options = structuredClone(launcher.profiles[0].options);
    launcher.apps.forEach((app) => {
      app.available = true;
    });
    launcher.apps.push({
      id: "custom:vantare",
      name: "Vantare",
      available: true,
    });
    launcher.profiles = homeFixture.profiles.map((profile) => ({
      id: profile.id,
      name: profile.name,
      description: profile.description,
      favorite: profile.favorite,
      imported: false,
      apps: [...profile.apps],
      delays: [],
      launchable: true,
      options: { ...options },
    }));
    if (homeScene(sceneName)) {
      // En las capturas de la maqueta el propio Hub no es un paso.
      launcher.apps = launcher.apps.filter(
        (app) => app.id !== "custom:vantare",
      );
      launcher.profiles.forEach((profile) => {
        profile.apps = profile.apps.filter((app) => app !== "custom:vantare");
      });
      launcher.profiles[0].apps.push("discord");
    }
    if (sceneName === "inicio-primera") launcher.profiles = [];
    if (sceneName === "inicio-pendientes") {
      launcher.apps.forEach((app) => {
        if (app.id === "obs") app.available = false;
      });
      launcher.profiles[1].launchable = false;
      launcher.profiles[2].name = "Liga nocturna";
      launcher.profiles[2].imported = true;
    }
    if (sceneName === "inicio-falta-programa") {
      launcher.apps.forEach((app) => {
        if (app.id === "simhub") app.available = false;
      });
      launcher.profiles[0].launchable = false;
    }
  }
  if (
    sceneName === "calendar-live-reference" ||
    sceneName === "calendar-launch-reference"
  ) {
    core.rights = "connected";
    if (sceneName === "calendar-launch-reference") {
      core.accountGeneration = "a".repeat(64);
      core.access.verified = true;
      core.access.calendar = true;
    }
    launcher.profiles[0].name = "Carrera LMU";
    launcher.profiles[0].favorite = true;
    launcher.profiles[0].launchable = true;
  }
  if (sceneName === "launcher-protected") {
    launcher.protected = true;
    launcher.profiles = [];
    launcher.apps = [];
  }
  if (sceneName === "launcher-offline") {
    launcher.resident = false;
  }

  if (sceneName === "launcher-actions-limit")
    while (launcher.profiles.length < launcherLimits.profiles) {
      const profile = structuredClone(launcher.profiles[0]);
      profile.id = `qa-${launcher.profiles.length}`;
      profile.name = `QA ${launcher.profiles.length}`;
      profile.favorite = false;
      launcher.profiles.push(profile);
    }
  if (sceneName === "launcher-actions-long-name")
    launcher.profiles[0].name = "a".repeat(profileLimits.name);
  const appReply = createLauncherAppsMock(launcher, sceneName);
  if (sceneName === "launcher-options-custom")
    launcher.profiles[0].options.firstStepDelay = 17;
  // Como el núcleo: una espera por programa; la primera es la del perfil.
  for (const profile of launcher.profiles)
    profile.delays = profile.apps.map((_, index) =>
      index ? 2 : profile.options.firstStepDelay,
    );
  const drafts = new Map<string, ProfileDraft>(
    launcher.profiles.map((profile) => [
      profile.id,
      {
        ...structuredClone(editorFixture.draft),
        id: profile.id,
        name: profile.name,
        description: profile.description,
        favorite: profile.favorite,
        startup: profile.options.startup,
        policy: {
          ...editorFixture.draft.policy,
          alreadyRunning: profile.options.alreadyRunning,
          failure: profile.options.failure,
          firstStepDelay: profile.options.firstStepDelay,
          retries: profile.options.retries,
          exit: profile.options.closeOnExit ? "closeStarted" : "leave",
        },
        steps: profile.apps.map((appId, index) => ({
          key: null,
          appId,
          delaySeconds: index ? 2 : 0,
          hasCustomArguments:
            sceneName.startsWith("launcher-editor-custom") && index === 0,
        })),
      } as ProfileDraft,
    ]),
  );
  context.removeLauncherProfile = (id) => {
    drafts.delete(id);
    launcher.profiles = launcher.profiles.filter(
      (profile) => profile.id !== id,
    );
    if (launcher.lmuTrigger === id) launcher.lmuTrigger = null;
    launcher.revision = (BigInt(`0x${launcher.revision}`) + 1n)
      .toString(16)
      .padStart(64, "0");
  };
  context.launcherPolicy = (id) => drafts.get(id)?.policy;
  if (sceneName === "launcher-shortcuts") {
    for (const [id, hotkey] of [
      ["creator", "ctrl+shift+1"],
      ["pro", "ctrl+shift+2"],
    ]) {
      const draft = drafts.get(id);
      if (draft) draft.hotkey = hotkey;
    }
  }
  let profileSerial = 0;
  let keySerial = 0;
  let profileRead:
    | {
        profile: string | null;
        revision: string;
        prepared: boolean;
        imported?: boolean;
      }
    | undefined;
  const stepKeys = new Map<
    string,
    { profile: string; revision: string; appId: string; customized: boolean }
  >();
  let reservedProfile: string | undefined;
  let subscribed = false;
  return (value: UiToHost): HostToUi | null | undefined => {
    if (
      sceneName === "inicio-pendientes" &&
      value.kind === "request" &&
      value.request.method === "launcher.scan"
    )
      for (const app of launcher.apps)
        if (app.id === "obs") app.available = true;
    const application = appReply(value);
    if (application !== undefined) {
      if (
        subscribed &&
        application.kind === "response" &&
        (application.result.method === "launcher.app.save" ||
          application.result.method === "launcher.app.remove" ||
          application.result.method === "launcher.app.favorite" ||
          application.result.method === "launcher.scan")
      )
        context.emit?.({
          kind: "event",
          event: { topic: "launcher", value: structuredClone(launcher) },
        });
      return application;
    }
    if (value.kind === "unsubscribe" && value.topic === "launcher") {
      subscribed = false;
      return null;
    }
    if (value.kind === "subscribe" && value.topic === "launcher") {
      subscribed = true;
      return {
        kind: "event",
        event: { topic: "launcher", value: structuredClone(launcher) },
      };
    }
    if (value.kind !== "request") return undefined;
    const { id, request } = value;
    if (
      sceneName === "launcher-actions-conflicto" &&
      request.method.startsWith("launcher.profile.") &&
      request.method !== "launcher.profile.get" &&
      launcher.revision === "0".repeat(64)
    )
      launcher.revision = "1".repeat(64);
    const profileAction = profileActionReply(id, request, launcher, drafts);
    if (profileAction) {
      if (subscribed && profileAction.kind === "response")
        context.emit?.({
          kind: "event",
          event: { topic: "launcher", value: structuredClone(launcher) },
        });
      return profileAction;
    }
    switch (request.method) {
      case "launcher.profile.prepareDuplicate": {
        profileRead = undefined;
        stepKeys.clear();
        reservedProfile = undefined;
        if (request.baseRevision !== launcher.revision)
          return { kind: "failure", id, error: { kind: "rejected" } };
        if (!launcher.exists || launcher.protected)
          return { kind: "failure", id, error: { kind: "protected" } };
        const source = drafts.get(request.id);
        if (
          !source ||
          launcher.profiles.length >= launcherLimits.profiles ||
          new TextEncoder().encode(source.name + profileCopySuffix).length >
            profileLimits.name
        )
          return { kind: "failure", id, error: { kind: "denied" } };
        const draft = structuredClone(source);
        draft.id = `profile-qa-${++profileSerial}`;
        draft.name += profileCopySuffix;
        draft.favorite = false;
        draft.hotkey = "";
        draft.startup = false;
        reservedProfile = draft.id;
        profileRead = {
          profile: draft.id,
          revision: launcher.revision,
          prepared: true,
          imported: launcher.profiles.find(({ id }) => id === request.id)
            ?.imported,
        };
        for (const step of draft.steps) {
          step.key = (++keySerial).toString(16).padStart(64, "0");
          stepKeys.set(step.key, {
            profile: draft.id,
            revision: launcher.revision,
            appId: step.appId,
            customized: step.hasCustomArguments,
          });
        }
        return {
          kind: "response",
          id,
          result: {
            method: request.method,
            value: { baseRevision: launcher.revision, draft },
          },
        };
      }
      case "launcher.profile.get": {
        profileRead = undefined;
        stepKeys.clear();
        const draft =
          request.id === null
            ? (structuredClone(editorFixture.draft) as ProfileDraft)
            : structuredClone(drafts.get(request.id));
        if (!draft) return { kind: "failure", id, error: { kind: "denied" } };
        if (request.id === null) {
          draft.id = `profile-qa-${++profileSerial}`;
          reservedProfile = draft.id;
        }
        profileRead = {
          profile: draft.id,
          revision: launcher.revision,
          prepared: false,
        };
        for (const step of draft.steps) {
          step.key = (++keySerial).toString(16).padStart(64, "0");
          stepKeys.set(step.key, {
            profile: draft.id ?? "",
            revision: launcher.revision,
            appId: step.appId,
            customized: step.hasCustomArguments,
          });
        }
        return {
          kind: "response",
          id,
          result: {
            method: request.method,
            value: {
              revision: launcher.revision,
              draft: structuredClone(draft),
            },
          },
        };
      }
      case "launcher.profile.save": {
        const consumed = profileRead;
        profileRead = undefined;
        const readKeys = new Map(stepKeys);
        stepKeys.clear();
        if (
          (sceneName === "launcher-conflicto" ||
            sceneName === "launcher-editor-custom-conflicto") &&
          launcher.revision === "0".repeat(64)
        )
          launcher.revision = "1".repeat(64);
        if (request.baseRevision !== launcher.revision && consumed?.prepared)
          return { kind: "failure", id, error: { kind: "rejected" } };
        if (request.baseRevision !== launcher.revision)
          return {
            kind: "failure",
            id,
            error: {
              kind: "launcherConflict",
              current: structuredClone(launcher),
            },
          };
        if (
          request.draft.steps.length === 0 ||
          request.draft.steps.some(
            (step) =>
              !launcher.apps.some(
                (app) => app.id === step.appId && app.available,
              ),
          )
        )
          return { kind: "failure", id, error: { kind: "denied" } };
        if (request.draft.id === null)
          return { kind: "failure", id, error: { kind: "denied" } };
        const profileId = request.draft.id;
        if (
          !consumed ||
          consumed.profile !== profileId ||
          consumed.revision !== request.baseRevision
        )
          return { kind: "failure", id, error: { kind: "denied" } };
        if (
          request.draft.id !== null &&
          !drafts.has(profileId) &&
          reservedProfile !== profileId
        )
          return { kind: "failure", id, error: { kind: "denied" } };
        const seen = new Set<string>();
        const saved = structuredClone(request.draft);
        for (const step of saved.steps) {
          const source = step.key === null ? undefined : readKeys.get(step.key);
          if (
            step.key !== null &&
            (!source ||
              source.revision !== request.baseRevision ||
              source.profile !== profileId ||
              seen.has(step.key))
          )
            return { kind: "failure", id, error: { kind: "denied" } };
          if (step.key !== null) seen.add(step.key);
          step.hasCustomArguments =
            source?.appId === step.appId && source.customized;
        }
        drafts.set(profileId, {
          ...saved,
          id: profileId,
        });
        const entry = {
          id: profileId,
          name: request.draft.name,
          description: request.draft.description,
          favorite: request.draft.favorite,
          imported:
            consumed.imported ??
            launcher.profiles.find(({ id }) => id === profileId)?.imported ??
            false,
          apps: request.draft.steps.map((step) => step.appId),
          delays: request.draft.steps.map((step, index) =>
            index ? step.delaySeconds : request.draft.policy.firstStepDelay,
          ),
          launchable: true,
          options: {
            alreadyRunning: request.draft.policy.alreadyRunning,
            firstStepDelay: request.draft.policy.firstStepDelay,
            retries: request.draft.policy.retries,
            failure: request.draft.policy.failure,
            startup: request.draft.startup,
            closeOnExit: request.draft.policy.exit === "closeStarted",
          },
        };
        const existing = launcher.profiles.findIndex(
          (profile) => profile.id === profileId,
        );
        if (existing < 0) launcher.profiles.push(entry);
        else launcher.profiles[existing] = entry;
        launcher.revision = (BigInt(`0x${launcher.revision}`) + 1n)
          .toString(16)
          .padStart(64, "0");
        return {
          kind: "response",
          id,
          result: { method: request.method, value: structuredClone(launcher) },
        };
      }

      case "launcher.get":
        return {
          kind: "response",
          id,
          result: { method: request.method, value: structuredClone(launcher) },
        };
      case "launcher.launch":
      case "launcher.launchChecked": {
        if (
          request.method === "launcher.launchChecked" &&
          !core.accountGeneration
        )
          return { kind: "failure", id, error: { kind: "coreUnavailable" } };
        if (
          request.method === "launcher.launchChecked" &&
          (request.armedGeneration !== core.accountGeneration ||
            core.rights !== "connected" ||
            !core.access.verified ||
            core.access.blocked ||
            core.live)
        )
          return { kind: "failure", id, error: { kind: "denied" } };
        if (request.baseRevision !== launcher.revision)
          return {
            kind: "failure",
            id,
            error: {
              kind: "launcherConflict",
              current: structuredClone(launcher),
            },
          };
        if (!launcher.resident)
          return { kind: "failure", id, error: { kind: "coreUnavailable" } };
        if (launcher.running)
          return { kind: "failure", id, error: { kind: "busy" } };
        if (
          !launcher.profiles.some((profile) => profile.id === request.profile)
        )
          return { kind: "failure", id, error: { kind: "denied" } };
        if (request.method === "launcher.launchChecked") {
          if (launcher.scanning)
            return { kind: "failure", id, error: { kind: "busy" } };
          if (
            !launcher.profiles.some(
              (profile) => profile.id === request.profile && profile.launchable,
            )
          )
            return { kind: "failure", id, error: { kind: "denied" } };
        }
        launcher.running = true;
        launcher.profiles.forEach((profile) => {
          profile.launchable = false;
        });
        context.launchForNotice?.(request.profile);
        if (homeScene(sceneName))
          context.emit?.({
            kind: "event",
            event: { topic: "launcher", value: structuredClone(launcher) },
          });
        return {
          kind: "response",
          id,
          result:
            request.method === "launcher.launchChecked"
              ? {
                  method: request.method,
                  value: {
                    kind: "queued",
                    request: id.toString(16).padStart(32, "0"),
                  },
                }
              : { method: request.method, accepted: true },
        };
      }

      case "launcher.favorite":
        return {
          kind: "response",
          id,
          result: { method: "launcher.favorite", accepted: false },
        };

      default:
        return undefined;
    }
  };
}
