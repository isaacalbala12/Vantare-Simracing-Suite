import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { discordSupportUrl } from "../../../shared/support";
import { useDiagnostics } from "../../app/DiagnosticsState";
import { coreKey, offline } from "../../app/Host";
import { help as text } from "../../i18n/ajustes.es";
import { Button } from "../Button";
import { CopyLabel, useCopied } from "../Copied";
import { Apartado, Fila } from "../kit/Apartado";

const faultsShown = 4;

/** El informe, Discord y lo que ha fallado desde que se abrió. */
export function Ayuda() {
  const { query, prepare, copy } = useDiagnostics({
    notifyCopied: false,
    notifyErrors: false,
  });
  const copied = useCopied();
  const [open, setOpen] = useState(false);
  const [all, setAll] = useState(false);
  const core =
    useQuery({
      queryKey: coreKey,
      queryFn: async () => offline,
      enabled: false,
    }).data ?? offline;
  const view = query.data;
  const links = [core.rights, core.services, core.photos];
  const linkDown = links.includes("incompatible")
    ? { title: text.mixed, detail: text.mixedHelp }
    : links.includes("unavailable")
      ? { title: text.partDown, detail: text.partDownHelp }
      : undefined;
  const events = [...(view?.events ?? [])].reverse();
  async function copyReport() {
    try {
      // Se copia lo que se ha preparado, así que primero se prepara.
      if (!view?.report) await prepare.mutateAsync();
      await copy.mutateAsync();
      copied.flash();
    } catch {
      setOpen(true);
    }
  }
  function toggle() {
    if (!open && !view?.report) prepare.mutate();
    setOpen(!open);
  }
  return (
    <>
      <Apartado title={text.ask}>
        <Fila
          id="report"
          title={text.report}
          bad={prepare.isError || copy.isError}
          detail={
            prepare.isError ? (
              <span role="alert">{text.reportFailed}</span>
            ) : copy.isError ? (
              <span role="alert">{text.copyFailed}</span>
            ) : (
              text.reportHelp
            )
          }
        >
          <Button variant="ghost" aria-expanded={open} onClick={toggle}>
            {open ? text.hide : text.see}
          </Button>
          <Button
            busy={prepare.isPending || copy.isPending}
            onClick={() => void copyReport()}
          >
            <CopyLabel copied={copied.copied}>{text.copy}</CopyLabel>
          </Button>
        </Fila>
        {open && view?.report && (
          <div className="v-informe">
            <textarea
              className="v-input"
              aria-label={text.reportLabel}
              readOnly
              rows={8}
              value={view.report}
            />
          </div>
        )}
        <Fila id="discord" title={text.discord} detail={text.discordHelp}>
          <a
            className="v-button v-button--neutral"
            href={discordSupportUrl}
            target="_blank"
            rel="noopener noreferrer"
          >
            {text.discordAction}
          </a>
        </Fila>
      </Apartado>
      <Apartado title={text.faults}>
        {linkDown && <Fila bad {...linkDown} />}
        <div data-fila="faults">
          {!events.length
            ? !linkDown && <Fila title={text.noFaults} />
            : (all ? events : events.slice(0, faultsShown)).map((event) => (
                <Fila
                  key={event.sequence}
                  title={text.faultIn[event.section]}
                  detail={text.fault[event.code]}
                />
              ))}
        </div>
        {!all && events.length > faultsShown && (
          <div className="v-version-more">
            <Button onClick={() => setAll(true)}>
              {text.seeAll(events.length)}
            </Button>
          </div>
        )}
      </Apartado>
    </>
  );
}
