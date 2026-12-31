import { useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useRef, useState } from "react";
import { isAppDraft } from "../../../contract/apps-validation";
import type {
  AppEditor,
  CatalogApp,
  CatalogView,
  PickedApp,
  Request,
} from "../../../contract/generated/contract";
import { useHost } from "../../app/Host";
import { useKept } from "../../app/kept";
import { HostFailure } from "../../bridge/client";
import { appText as text } from "../../i18n/launcher-apps";
import { undoText } from "../../i18n/undo.es";
import { Button } from "../../ui/Button";
import { Callout, Skeleton } from "../../ui/Data";
import { useToastManager } from "../../ui/Layers";
import {
  ApplicationArgumentReset,
  ApplicationCatalog,
  ApplicationEditorDrawer,
  ApplicationFields,
} from "../../ui/launcher/Applications";
import { useDelayedRemoval } from "../../ui/undo";
import { launcherKey, useLauncherSnapshot } from "./state";

type Mutation = Extract<
  Request,
  {
    method:
      | "launcher.app.save"
      | "launcher.app.remove"
      | "launcher.app.favorite";
  }
>;
export function Applications({
  catalog,
  setCatalog,
}: {
  catalog: CatalogView | undefined;
  setCatalog: (value: CatalogView) => void;
}) {
  const { client } = useHost();
  const profiles = useLauncherSnapshot().view?.profiles;
  const cache = useQueryClient();
  const toast = useToastManager();
  const original = useRef<string | undefined>(undefined);
  const [query, setQuery] = useKept("launcher.search", "");
  const [editor, setEditor] = useState<AppEditor>();
  const [selected, setSelected] = useState<PickedApp | null>(null);
  const [pending, setPending] = useState(false);
  const [argumentReset, setArgumentReset] = useState<{
    revision: string;
    source: AppEditor;
  }>();
  const [error, setError] = useState<string>();
  const retry = useRef<{ request: Mutation; revision: string } | undefined>(
    undefined,
  );
  const busy = useRef(false);
  const removals = useDelayedRemoval(cache);
  const editorOrigin = useRef<HTMLElement | null>(null);
  const alive = useRef(true);
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);
  const load = useCallback(
    async (clearReadError = false) => {
      if (!client) return;
      const result = await client.request({ method: "launcher.catalog" });
      if (alive.current && result.method === "launcher.catalog") {
        setCatalog(result.value);
        if (clearReadError) setError(undefined);
      }
    },
    [client, setCatalog],
  );
  useEffect(() => {
    if (!client) return;
    const off = client.listen((message) => {
      if (message.kind === "event" && message.event.topic === "launcher") {
        cache.setQueryData(launcherKey, message.event.value);
        void load().catch(() => {
          if (alive.current) setError(text.failed);
        });
      }
    });
    const unsubscribe = client.subscribe("launcher");
    return () => {
      unsubscribe();
      off();
    };
  }, [client, cache, load]);
  useEffect(() => {
    void load().catch(() => {
      if (alive.current) setError(text.failed);
    });
  }, [load]);
  useEffect(() => {
    if (!client || !editor) return;
    return client.addCloseGuard((reason) => {
      if (reason !== "window" && reason !== "restart") {
        setEditor(undefined);
        setSelected(null);
        return true;
      }
      const dirty =
        selected !== null || JSON.stringify(editor.draft) !== original.current;
      if (dirty) toast.add({ title: text.unsaved, type: "warn" });
      return !dirty;
    });
  }, [client, editor, selected, toast]);
  const open = useCallback(
    async (id: string | null) => {
      if (!client || busy.current) return;
      if (
        !editorOrigin.current?.isConnected ||
        !document.activeElement?.closest(".v-launcher-app-drawer")
      )
        editorOrigin.current =
          document.activeElement instanceof HTMLElement
            ? document.activeElement
            : null;
      busy.current = true;
      setPending(true);
      try {
        const result = await client.request({ method: "launcher.app.get", id });
        if (alive.current && result.method === "launcher.app.get") {
          original.current = JSON.stringify(result.value.draft);
          setEditor(result.value);
          setSelected(null);
          setError(undefined);
          retry.current = undefined;
        }
      } catch {
        if (alive.current) setError(text.failed);
      } finally {
        busy.current = false;
        if (alive.current) setPending(false);
      }
    },
    [client],
  );
  async function mutate(request: Mutation) {
    if (!client || busy.current) return;
    busy.current = true;
    setPending(true);
    setError(undefined);
    retry.current = { request, revision: request.baseRevision };
    try {
      const result = await client.request(request);
      if (!alive.current) return;
      if (
        result.method === "launcher.app.save" ||
        result.method === "launcher.app.remove" ||
        result.method === "launcher.app.favorite"
      ) {
        cache.setQueryData(launcherKey, result.value);
        setEditor(undefined);
        setSelected(null);
        retry.current = undefined;
      }
    } catch (failure) {
      if (!alive.current) return;
      if (
        failure instanceof HostFailure &&
        failure.detail.kind === "launcherConflict"
      ) {
        retry.current = { request, revision: failure.detail.current.revision };
        cache.setQueryData(launcherKey, failure.detail.current);
        setError(text.conflict);
      } else setError(text.failed);
    } finally {
      busy.current = false;
      if (alive.current) setPending(false);
    }
  }
  async function pick() {
    if (!client || busy.current || !editor) return;
    busy.current = true;
    setPending(true);
    try {
      const result = await client.request({
        method: "launcher.app.pick",
        id: editor.draft.id,
      });
      if (
        alive.current &&
        result.method === "launcher.app.pick" &&
        result.value
      ) {
        setSelected(result.value);
        setEditor({
          ...editor,
          draft: {
            ...editor.draft,
            useDiscovery: false,
            name: editor.draft.name || result.value.name,
          },
        });
      }
    } catch {
      if (alive.current) setError(text.failed);
    } finally {
      busy.current = false;
      if (alive.current) setPending(false);
    }
  }
  function save(
    revision = editor?.revision,
    confirmed = false,
    source = editor,
  ) {
    if (!source || !revision) return;
    const draft = source.draft;
    if (!isAppDraft(draft)) {
      setError(text.failed);
      return;
    }
    if (!draft.id && !selected) {
      setError(text.missing);
      return;
    }
    if (
      !confirmed &&
      source.hasCustomArguments &&
      (selected !== null || (source.hasExecutable && draft.useDiscovery))
    ) {
      setArgumentReset({ revision, source });
      return;
    }
    return mutate({
      method: "launcher.app.save",
      draft,
      pickToken: selected?.token ?? null,
      baseRevision: revision,
    });
  }
  async function scan() {
    if (!client || busy.current) return;
    busy.current = true;
    setPending(true);
    try {
      const result = await client.request({ method: "launcher.scan" });
      if (alive.current && result.method === "launcher.scan") {
        cache.setQueryData(launcherKey, result.value);
      }
    } catch {
      if (alive.current) setError(text.failed);
    } finally {
      busy.current = false;
      if (alive.current) setPending(false);
    }
  }
  const discard = () => {
    if (pending) return;
    setError(undefined);
    setSelected(null);
    retry.current = undefined;
    if (editor?.draft.id) void open(editor.draft.id);
    else {
      setEditor(undefined);
      void load().catch(() => setError(text.failed));
    }
  };
  async function retryEditor() {
    if (!client || !editor || busy.current) return;
    busy.current = true;
    setPending(true);
    try {
      const reply = await client.request({
        method: "launcher.app.get",
        id: editor.draft.id,
      });
      if (!alive.current || reply.method !== "launcher.app.get") return;
      const base: unknown = original.current
        ? JSON.parse(original.current)
        : null;
      if (!isAppDraft(base))
        throw new Error("Missing original application draft");
      const draft = { ...reply.value.draft };
      if (editor.draft.name !== base.name) draft.name = editor.draft.name;
      if (editor.draft.favorite !== base.favorite)
        draft.favorite = editor.draft.favorite;
      if (editor.draft.useDiscovery !== base.useDiscovery)
        draft.useDiscovery = editor.draft.useDiscovery;
      const source = { ...reply.value, draft };
      original.current = JSON.stringify(reply.value.draft);
      setEditor(source);
      setError(undefined);
      busy.current = false;
      setPending(false);
      // Fresh metadata and its revision define the warning, including overrides
      // another process may have added since the failed save.
      if (selected !== null || JSON.stringify(draft) !== original.current)
        await save(source.revision, false, source);
      else retry.current = undefined;
    } catch {
      if (alive.current) setError(text.failed);
    } finally {
      busy.current = false;
      if (alive.current) setPending(false);
    }
  }
  const again = () => {
    const value = retry.current;
    if (editor) void retryEditor();
    else if (value)
      void mutate({ ...value.request, baseRevision: value.revision });
    else void load(true).catch(() => setError(text.failed));
  };
  const closeEditor = () => {
    if (pending) return;
    retry.current = undefined;
    setEditor(undefined);
    setSelected(null);
    setError(undefined);
  };
  // Fuera de la lista al momento; se borra de verdad al pasar «Deshacer».
  function remove(app: CatalogApp) {
    if (!client) return;
    setError(undefined);
    if (profiles?.some((profile) => profile.apps.includes(app.id)))
      return setError(text.inUse);
    document
      .querySelector<HTMLElement>(
        '.v-launcher-applications input[type="search"]',
      )
      ?.focus();
    removals.remove(app.id, undoText.app(app.name), async (alive) => {
      // Se aplica aunque Vantare se esté cerrando.
      const send = (request: Parameters<typeof client.request>[0]) =>
        client.request(request, undefined, undefined, true);
      try {
        const fresh = await send({ method: "launcher.catalog" });
        if (fresh.method !== "launcher.catalog") throw new Error("catalog");
        if (!alive()) return;
        const result = await send({
          method: "launcher.app.remove",
          id: app.id,
          baseRevision: fresh.value.revision,
        });
        if (result.method !== "launcher.app.remove") throw new Error("remove");
        if (!alive()) return;
        cache.setQueryData(launcherKey, result.value);
        const next = await send({ method: "launcher.catalog" });
        if (alive() && next.method === "launcher.catalog")
          setCatalog(next.value);
      } catch (error) {
        if (alive()) toast.add({ title: text.failed, type: "err" });
        throw error;
      }
    });
  }
  if (!catalog)
    return error ? (
      <Callout
        tone="err"
        title={error}
        actions={
          <Button
            onClick={() => void load(true).catch(() => setError(text.failed))}
          >
            {text.reload}
          </Button>
        }
      />
    ) : (
      <Skeleton label={text.detecting} />
    );
  return (
    <>
      {editor ? (
        <ApplicationEditorDrawer
          pending={pending}
          onClose={closeEditor}
          returnFocus={() =>
            editorOrigin.current?.isConnected
              ? editorOrigin.current
              : (document.querySelector<HTMLElement>(
                  '.v-launcher-applications input[type="search"]',
                ) ?? false)
          }
        >
          <ApplicationFields
            value={editor}
            selected={selected}
            pending={pending}
            error={error}
            official={catalog.apps.some(
              (app) => app.id === editor.draft.id && !app.removable,
            )}
            onChange={(draft) => setEditor({ ...editor, draft })}
            onPick={() => void pick()}
            onDiscovery={() => {
              setSelected(null);
              setEditor({
                ...editor,
                draft: { ...editor.draft, useDiscovery: true },
              });
            }}
            onSave={() => save()}
            onCancel={closeEditor}
            onRetry={again}
            onDiscard={discard}
          />
        </ApplicationEditorDrawer>
      ) : null}
      <ApplicationCatalog
        value={{
          ...catalog,
          apps: catalog.apps.filter((app) => !removals.hidden.has(app.id)),
        }}
        profiles={profiles}
        query={query}
        onQuery={setQuery}
        pending={pending}
        error={editor ? undefined : error}
        onReload={() => void load(true).catch(() => setError(text.failed))}
        onScan={() => void scan()}
        onEdit={(id) => void open(id)}
        onFavorite={(app) =>
          void mutate({
            method: "launcher.app.favorite",
            id: app.id,
            favorite: !app.favorite,
            baseRevision: catalog.revision,
          })
        }
        onRemove={remove}
        onRetry={again}
        onDiscard={discard}
      />
      <ApplicationArgumentReset
        open={argumentReset !== undefined}
        profiles={argumentReset?.source.customProfiles ?? 0}
        onCancel={() => setArgumentReset(undefined)}
        onConfirm={() => {
          const confirmed = argumentReset;
          setArgumentReset(undefined);
          if (confirmed) save(confirmed.revision, true, confirmed.source);
        }}
      />
    </>
  );
}
