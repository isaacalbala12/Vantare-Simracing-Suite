import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";
import type {
  PrivacyPatch,
  PrivacyView,
} from "../../../contract/generated/contract";
import { useAccountSession } from "../../app/AccountSession";
import { coreKey, offline, useHost } from "../../app/Host";
import { HostFailure } from "../../bridge/client";
import { comun, privacy as text } from "../../i18n/ajustes.es";
import { t } from "../../i18n/es";
import { Ajuste } from "../../ui/ajustes/Ajuste";
import { Hoja } from "../../ui/ajustes/Hoja";
import { Button } from "../../ui/Button";
import { Skeleton } from "../../ui/Data";
import { Switch } from "../../ui/Forms";
import { Apartado, Fila } from "../../ui/kit/Apartado";

const key = ["privacy"] as const;
export function Privacy() {
  const { client } = useHost();
  const session = useAccountSession();
  const { generation, confirmed } = useSyncExternalStore(
    session.subscribe,
    session.getSnapshot,
  );
  const cache = useQueryClient();
  const [mailIntent, setMailIntent] = useState<boolean>();
  const mailBusy = useRef(false);
  const [failure, setFailure] = useState<HostFailure>();
  const failed = useRef<PrivacyPatch | undefined>(undefined);
  const inFlight = useRef<Promise<void> | undefined>(undefined);
  const busy = useRef(false);
  const core =
    useQuery({
      queryKey: coreKey,
      queryFn: async () => offline,
      enabled: false,
    }).data ?? offline;
  const query = useQuery({
    queryKey: key,
    enabled: !!client,
    retry: false,
    queryFn: async () => {
      const reply = await client?.request({ method: "privacy.get" });
      if (reply?.method !== "privacy.get")
        throw new Error("privacy unavailable");
      return reply.value;
    },
  });
  const save = useMutation({
    mutationFn: async (patch: PrivacyPatch) => {
      if (!query.data) throw new HostFailure({ kind: "coreUnavailable" });
      const reply = await client?.request({
        method: "privacy.update",
        patch,
        baseRevision: query.data.revision,
      });
      if (reply?.method !== "privacy.update")
        throw new HostFailure({ kind: "io" });
      return reply.value;
    },
    onSuccess: (value: PrivacyView) => {
      cache.setQueryData(key, value);
      failed.current = undefined;
      setFailure(undefined);
    },
    onError: (error: Error) => {
      const failure =
        error instanceof HostFailure ? error : new HostFailure({ kind: "io" });
      if (failure.detail.kind === "privacyConflict")
        cache.setQueryData(key, failure.detail.current);
      if (failure.detail.kind === "privacyCleanup") {
        cache.setQueryData(key, failure.detail.current);
        failed.current = undefined;
        setFailure(undefined);
        return;
      }
      setFailure(failure);
    },
  });
  useEffect(() => {
    if (!client) return;
    return client.addCloseGuard(async (reason) => {
      await inFlight.current;
      if (reason === "live") {
        failed.current = undefined;
        setFailure(undefined);
        return true;
      }
      return failed.current === undefined;
    });
  }, [client]);
  function run(patch: PrivacyPatch) {
    if (busy.current) return;
    busy.current = true;
    failed.current = patch;
    inFlight.current = save
      .mutateAsync(patch)
      .then(
        () => {},
        () => {},
      )
      .finally(() => {
        busy.current = false;
      });
  }
  const mail = useQuery({
    queryKey: ["mail", generation, confirmed, core.services],
    enabled: !!client && confirmed && core.services === "connected",
    gcTime: 0,
    retry: false,
    queryFn: async ({ signal }) => {
      const reply = await client?.request({ method: "mail.get" });
      if (
        signal.aborted ||
        session.getSnapshot().generation !== generation ||
        !session.getSnapshot().confirmed
      )
        throw new HostFailure({ kind: "coreUnavailable" });
      if (reply?.method !== "mail.get") throw new Error("mail unavailable");
      return reply.value;
    },
  });
  const changeMail = useMutation({
    mutationFn: async ({
      consent,
      generation: started,
    }: {
      consent: boolean;
      generation: number;
    }) => {
      if (
        !session.getSnapshot().confirmed ||
        session.getSnapshot().generation !== started
      )
        throw new HostFailure({ kind: "coreUnavailable" });
      const reply = await client?.request({
        method: "mail.set",
        consent,
        source: "settings",
      });
      if (
        !session.getSnapshot().confirmed ||
        session.getSnapshot().generation !== started
      )
        throw new HostFailure({ kind: "coreUnavailable" });
      if (reply?.method !== "mail.set") throw new HostFailure({ kind: "io" });
      return reply.value;
    },
    // Si no se pudo, el interruptor vuelve a lo guardado.
    onError: () => setMailIntent(undefined),
    onSuccess: (value, started) => {
      if (
        !session.getSnapshot().confirmed ||
        session.getSnapshot().generation !== started.generation
      )
        return;
      cache.setQueryData(
        ["mail", started.generation, true, core.services],
        value,
      );
      setMailIntent(undefined);
    },
  });
  useLayoutEffect(() => {
    setMailIntent(undefined);
    mailBusy.current = false;
    changeMail.reset();
    return () =>
      cache.removeQueries({
        queryKey: ["mail", generation, confirmed, core.services],
        exact: true,
      });
  }, [cache, generation, confirmed, core.services, changeMail.reset]);
  const policy = useMutation({
    mutationFn: async () => {
      const reply = await client?.request({ method: "privacy.policy" });
      if (reply?.method !== "privacy.policy" || !reply.accepted)
        throw new Error("policy unavailable");
    },
  });
  function runMail(value: boolean) {
    if (
      !session.getSnapshot().confirmed ||
      session.getSnapshot().generation !== generation ||
      mailBusy.current ||
      mail.isFetching
    )
      return;
    mailBusy.current = true;
    setMailIntent(value);
    void changeMail
      .mutateAsync({ consent: value, generation })
      .catch(() => {})
      .finally(() => {
        if (session.getSnapshot().generation === generation)
          mailBusy.current = false;
      });
  }
  if (query.isPending) return <Skeleton label={t("settings.loading")} />;
  if (!query.data)
    return (
      <Hoja>
        <Apartado>
          <Fila bad title={text.failed}>
            <Button onClick={() => void query.refetch()}>{comun.reload}</Button>
          </Fila>
        </Apartado>
      </Hoja>
    );
  const view = query.data;
  const blocked =
    view.protected || (view.cleanupPending && !view.cleanupBusy) || !!failure;
  const notSaved = (field: PrivacyPatch["field"]) =>
    !!failure && failed.current?.field === field;
  const mailReady = confirmed && core.services === "connected";
  const mailFailed = changeMail.isError || mail.isError;
  const toggle = (field: "crashes" | "usage", label: string) => (
    <Switch
      hideLabel
      label={label}
      checked={view[field]}
      disabled={blocked}
      pending={save.isPending}
      onCheckedChange={(value) => run({ field, value })}
    />
  );
  return (
    <Hoja>
      {view.protected && (
        <Apartado>
          <Fila bad title={comun.protected} detail={comun.protectedHelp}>
            <Button onClick={() => void query.refetch()}>{comun.reload}</Button>
          </Fila>
        </Apartado>
      )}
      {failure && (
        <Apartado>
          <Fila bad title={comun.unsaved}>
            <Button
              busy={save.isPending}
              onClick={() => {
                if (failed.current) run(failed.current);
              }}
            >
              {comun.retry}
            </Button>
            <Button
              onClick={() => {
                failed.current = undefined;
                setFailure(undefined);
                void query.refetch();
              }}
            >
              {comun.discard}
            </Button>
          </Fila>
        </Apartado>
      )}
      <Apartado title={text.optional}>
        <Ajuste
          id="crashes"
          title={text.crashes}
          detail={text.crashesHelp}
          failed={notSaved("crashes")}
        >
          {toggle("crashes", text.crashes)}
        </Ajuste>
        <Ajuste
          id="usage"
          title={text.usage}
          detail={text.usageHelp}
          failed={notSaved("usage")}
        >
          {toggle("usage", text.usage)}
        </Ajuste>
        {view.cleanupPending && (
          <Fila bad title={text.cleanup}>
            <Button onClick={() => void query.refetch()}>
              {text.cleanupAction}
            </Button>
          </Fila>
        )}
        {!view.reportingConfigured && <Fila title={text.notConfigured} />}
        <Ajuste
          id="mail"
          title={text.mail}
          bad={mailFailed}
          detail={
            mailFailed
              ? text.mailFailed
              : changeMail.isPending
                ? text.mailSaving
                : mailReady && mail.data
                  ? undefined
                  : core.services === "connected"
                    ? text.mailSignIn
                    : text.mailOffline
          }
        >
          {mail.isError && (
            <Button onClick={() => void mail.refetch()}>{comun.retry}</Button>
          )}
          <Switch
            hideLabel
            label={text.mail}
            checked={mailIntent ?? (confirmed && !!mail.data?.consent)}
            disabled={!mailReady || !mail.data}
            pending={changeMail.isPending || mail.isFetching}
            onCheckedChange={runMail}
          />
        </Ajuste>
      </Apartado>
      <Apartado title={text.account}>
        <Fila title={text.accountRow} detail={text.accountHelp} />
        <Fila title={text.testing} detail={text.testingHelp} />
      </Apartado>
      <Apartado title={text.always}>
        <Fila title={text.alwaysRow} detail={text.alwaysHelp} />
      </Apartado>
      <Apartado title={text.never}>
        <Fila title={text.neverRow} detail={text.neverHelp} />
      </Apartado>
      <Apartado>
        <Ajuste
          id="policy"
          title={text.policy}
          bad={policy.isError}
          detail={policy.isError ? text.policyFailed : undefined}
        >
          <Button busy={policy.isPending} onClick={() => policy.mutate()}>
            {comun.read}
          </Button>
        </Ajuste>
      </Apartado>
    </Hoja>
  );
}
