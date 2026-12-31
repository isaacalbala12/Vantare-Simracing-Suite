import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { useAcc } from "../../app/AccState";
import { coreKey, offline, useHost } from "../../app/Host";
import { useMemory } from "../../app/kept";
import { useUi } from "../../app/UiState";
import { useUpdates } from "../../app/UpdatesState";
import type { GlyphName } from "../../assets/icons/Glyph";
import { acc as accText } from "../../i18n/acc.es";
import { homeText } from "../../i18n/home";
import { useToastManager } from "../../ui/Layers";
import {
  launcherKey,
  launcherSelectionKey,
  useLauncherSnapshot,
} from "../launcher/state";

const t = homeText.attention;
export interface Attention {
  id: string;
  icon: GlyphName;
  title: string;
  detail: string;
  /** Frena algo hasta que la persona actúe: cuenta en el menú y va en rojo. */
  needs: boolean;
  /** Perfil al que le falta un programa, y cuál es. */
  missingIn?: string;
  app?: string;
  action?: { label: string; busy?: boolean; run: () => void };
}
/**
 * «Buscar» rastrea el equipo, como el Lanzador. Si ya se ha buscado y sigue sin
 * aparecer, el botón pasa a llevar al perfil para elegir el fichero.
 */
export function useSeek() {
  const { client } = useHost();
  const cache = useQueryClient();
  const [sought, setSought] = useState<string[]>([]);
  const scan = useMutation({
    mutationFn: async (_app: string) => {
      const reply = await client?.request({ method: "launcher.scan" });
      if (reply?.method === "launcher.scan")
        cache.setQueryData(launcherKey, reply.value);
    },
    onSettled: (_data, _error, app) => setSought((list) => [...list, app]),
  });
  return (app: string, label: string, fix: () => void) =>
    sought.includes(app)
      ? { seeking: false, label: homeText.actions.fix.launcher, run: fix }
      : {
          seeking: true,
          label,
          busy: scan.isPending,
          run: () => scan.mutate(app),
        };
}
/** Lo que espera a la persona. Lo usan Inicio y el número del menú. */
export function useAttention(): Attention[] {
  const { client } = useHost();
  const cache = useQueryClient();
  const memory = useMemory();
  const toast = useToastManager();
  const navigate = useUi((state) => state.navigate);
  const updates = useUpdates();
  const { view: acc } = useAcc();
  const openSettings = useUi((state) => state.openSettings);
  const { view: launcher } = useLauncherSnapshot();
  const { data: core = offline } = useQuery({
    queryKey: coreKey,
    queryFn: async () => offline,
    enabled: false,
  });
  const busy = core.live || launcher?.running === true;
  useEffect(
    () =>
      client?.onCloseVeto?.((reason) => {
        if (reason === "restart") toast.add({ title: t.updateVeto });
      }),
    [client, toast],
  );
  const restart = useMutation({
    mutationFn: async () => {
      const reply = await client?.request({ method: "updates.restart" });
      if (reply?.method !== "updates.restart" || !reply.accepted)
        throw new Error("Restart unavailable");
    },
    onError: () => toast.add({ title: t.updateFailed, type: "err" }),
  });
  const items: Attention[] = [];
  const beta = updates.data?.beta;
  if (beta?.state === "ready" && updates.data?.restartAvailable)
    items.push({
      id: "update",
      icon: "download",
      title: t.update(beta.version),
      detail: busy ? t.updateLater : t.updateDetail,
      needs: !busy,
      action: busy
        ? undefined
        : {
            label: homeText.actions.install,
            busy: restart.isPending,
            run: () => restart.mutate(),
          },
    });
  if (launcher && !launcher.protected && !launcher.scanning) {
    const open = (id: string) => {
      cache.setQueryData(launcherSelectionKey, id);
      memory.delete("launcher.tab");
      memory.delete("scroll:launcher");
      navigate("launcher");
    };
    const seen = new Set<string>();
    for (const profile of launcher.profiles) {
      if (profile.imported)
        items.push({
          id: `imported:${profile.id}`,
          icon: "shield",
          title: t.imported(profile.name),
          detail: t.importedDetail,
          needs: false,
          action: {
            label: homeText.actions.review,
            run: () => open(profile.id),
          },
        });
      const missing = profile.apps
        .map((id) => launcher.apps.find((app) => app.id === id))
        .find((app) => app && !app.available && !seen.has(app.id));
      if (!missing) continue;
      seen.add(missing.id);
      items.push({
        id: `missing:${missing.id}`,
        icon: "triangle-alert",
        title: t.missing(missing.name),
        detail: t.missingDetail(profile.name),
        needs: !busy,
        missingIn: profile.id,
        app: missing.id,
        action: {
          label: homeText.actions.fix.launcher,
          run: () => open(profile.id),
        },
      });
    }
  }
  // Quien tiene ACC instalado y no lo usa no tiene nada pendiente con él.
  const usesAcc =
    acc?.gameOpen ||
    launcher?.profiles.some((profile) => profile.apps.includes("acc"));
  if (acc?.state === "off" && usesAcc)
    items.push({
      id: "acc",
      icon: "triangle-alert",
      title: accText.attention,
      detail: accText.attentionDetail,
      needs: false,
      action: {
        label: homeText.actions.review,
        run: () => openSettings("general", "acc"),
      },
    });
  return items.sort((a, b) => Number(b.needs) - Number(a.needs));
}
