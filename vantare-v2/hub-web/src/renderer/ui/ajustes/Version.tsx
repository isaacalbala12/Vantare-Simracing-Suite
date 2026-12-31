import { useMutation } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import type { UpdatesView } from "../../../contract/generated/contract";
import { useHost } from "../../app/Host";
import { useUpdates } from "../../app/UpdatesState";
import { useVersionInfo } from "../../app/VersionInfo";
import { comun, help as text } from "../../i18n/ajustes.es";
import { t } from "../../i18n/es";
import { Button } from "../Button";
import { Skeleton } from "../Data";
import { Apartado, Fila } from "../kit/Apartado";

const megas = (bytes: number) => Math.round(bytes / 1_000_000);

function day(time: number) {
  const date = new Date(time);
  return date.toDateString() === new Date().toDateString()
    ? `Hoy, ${date.toLocaleTimeString("es-ES", { hour: "2-digit", minute: "2-digit" })}`
    : date.toLocaleDateString("es-ES", { day: "numeric", month: "long" });
}

export function useRestart() {
  const { client } = useHost();
  const [veto, setVeto] = useState(false);
  const [restarting, setRestarting] = useState(false);
  const vetoed = useRef(false);
  useEffect(
    () =>
      client?.onCloseVeto((reason) => {
        if (reason !== "restart") return;
        vetoed.current = true;
        setRestarting(false);
        setVeto(true);
      }),
    [client],
  );
  const restart = useMutation({
    onMutate: () => {
      vetoed.current = false;
      setVeto(false);
    },
    onSuccess: () => {
      if (!vetoed.current) setRestarting(true);
    },
    mutationFn: async () => {
      const reply = await client?.request({ method: "updates.restart" });
      if (reply?.method !== "updates.restart" || !reply.accepted)
        throw new Error("Restart unavailable");
    },
  });
  return {
    veto,
    failed: restart.isError,
    busy: restart.isPending || restarting,
    run: () => restart.mutate(),
  };
}

/**
 * Lo que queda de la descarga, medido de lo que ha avanzado desde que se mira.
 * Sin avance bastante para medirlo, no se dice ningún tiempo.
 */
function useRemaining(done: number | undefined, total: number, at: number) {
  const first = useRef<{ done: number; at: number }>(undefined);
  if (done === undefined) first.current = undefined;
  else if (!first.current || done < first.current.done)
    first.current = { done, at };
  const start = first.current;
  if (done === undefined || !start || !total) return;
  const elapsed = at - start.at;
  if (elapsed < 3000 || done <= start.done) return;
  return Math.ceil(((total - done) * elapsed) / (done - start.done) / 1000);
}

/** La versión instalada y lo que hay que hacer con la siguiente. */
function Estado({ view }: { view: UpdatesView }) {
  const version = useVersionInfo();
  const restart = useRestart();
  const { info, searching, starting } = version;
  const remaining = useRemaining(
    info?.state === "downloading" ? info.done : undefined,
    info?.total ?? 0,
    version.readAt,
  );
  const beta = view.beta;
  const next = info?.version ?? beta?.version ?? "";
  const searchButton = info && (
    <Button busy={searching} onClick={version.search}>
      {searching ? text.searching : text.search}
    </Button>
  );
  if (view.installation === "invalid")
    return (
      <Fila bad id="version" title={text.invalid} detail={text.invalidHelp} />
    );
  if (view.installation === "development")
    return <Fila id="version" title={text.loose} detail={text.looseHelp} />;
  if (view.restartAvailable && beta)
    return (
      <Fila
        bad={restart.veto || restart.failed}
        id="version"
        title={text.ready(beta.version)}
        detail={
          restart.veto ? (
            <span role="alert">{text.restartVeto}</span>
          ) : restart.failed ? (
            <span role="alert">{text.restartFailed}</span>
          ) : (
            text.readyHelp
          )
        }
      >
        <Button variant="primary" busy={restart.busy} onClick={restart.run}>
          {restart.busy ? text.restarting : text.restart}
        </Button>
      </Fila>
    );
  if (!searching && info?.state === "downloading") {
    const done = megas(info.done ?? 0);
    const total = megas(info.total ?? 0);
    const known = info.done !== undefined && total > 0;
    return (
      <Fila
        id="version"
        title={text.downloading(next)}
        detail={
          remaining === undefined ? text.unknownLeft : text.left(remaining)
        }
      >
        <span>{known ? text.progress(done, total) : text.unknownSize}</span>
        {/* Sin cifras, la barra solo dice que está en marcha. */}
        <progress
          className="v-descarga"
          aria-label={text.progressLabel}
          {...(known ? { max: total, value: done } : {})}
        />
      </Fila>
    );
  }
  if (!searching && info?.state === "available")
    return (
      <Fila
        id="version"
        title={text.available(next)}
        detail={text.availableHelp(megas(info.total ?? 0))}
      >
        <Button
          variant="primary"
          busy={starting}
          onClick={() => {
            if (!starting) version.download();
          }}
        >
          {starting ? text.starting : text.download}
        </Button>
      </Fila>
    );
  if (!searching && info?.state === "failed")
    return (
      <Fila bad id="version" title={text.failed} detail={text.failedHelp}>
        <Button onClick={version.search}>{text.again}</Button>
      </Fila>
    );
  if (beta?.rejectedVersion)
    return (
      <Fila
        bad
        id="version"
        title={text.reverted(beta.rejectedVersion)}
        detail={text.revertedHelp(view.version)}
      >
        {searchButton}
      </Fila>
    );
  const current =
    info?.state === "current" ||
    (beta?.state === "current" && beta.version === view.version);
  return (
    <Fila id="version" title={current ? text.current : text.unknown}>
      {searchButton}
    </Fila>
  );
}

function Ficha({ view }: { view: UpdatesView }) {
  const { info } = useVersionInfo();
  const facts = [
    [text.installed, view.version],
    [text.since, info?.since && day(info.since)],
    [text.channel, text.channels[view.channel] ?? text.channels.unknown],
    [text.lastCheck, info?.checkedAt && day(info.checkedAt)],
  ] as const;
  return (
    <dl className="v-ficha">
      {facts.map(
        ([label, value]) =>
          value && (
            <div key={label}>
              <dt>{label}</dt>
              <dd>{value}</dd>
            </div>
          ),
      )}
    </dl>
  );
}

export function Version() {
  const query = useUpdates();
  if (query.isPending) return <Skeleton label={t("updates.checking")} />;
  const view = query.data;
  if (query.isError || !view)
    return (
      <Apartado>
        <Fila bad id="version" title={text.invalid} detail={text.invalidHelp}>
          <Button onClick={() => void query.refetch()}>{comun.reload}</Button>
        </Fila>
      </Apartado>
    );
  return (
    <Apartado>
      <Estado view={view} />
      {view.registrationWarning && (
        <Fila bad title={text.registration} detail={view.registrationWarning} />
      )}
      <Ficha view={view} />
    </Apartado>
  );
}
