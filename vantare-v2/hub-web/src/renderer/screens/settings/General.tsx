import { useMutation, useQuery } from "@tanstack/react-query";
import { useEffect } from "react";
import { coreKey, offline, useHost } from "../../app/Host";
import { holdsTesting } from "../../app/navigation";
import { general as text } from "../../i18n/ajustes.es";
import { Acc } from "../../ui/ajustes/Acc";
import { Ajuste, Aviso } from "../../ui/ajustes/Ajuste";
import { EstadoAjustes, Hoja } from "../../ui/ajustes/Hoja";
import { useAjustes } from "../../ui/ajustes/useAjustes";
import { Button } from "../../ui/Button";
import { Select, Switch } from "../../ui/Forms";
import { Apartado } from "../../ui/kit/Apartado";

export function General() {
  const state = useAjustes();
  const { client } = useHost();
  const notice = useMutation({
    mutationFn: async () => {
      const result = await client?.request({ method: "notifications.test" });
      if (result?.method !== "notifications.test" || !result.accepted)
        throw new Error("notice unavailable");
    },
  });
  // «Enviado» se va solo.
  useEffect(() => {
    if (!notice.isSuccess) return;
    const timer = setTimeout(notice.reset, 2500);
    return () => clearTimeout(timer);
  }, [notice.isSuccess, notice.reset]);
  const core =
    useQuery({
      queryKey: coreKey,
      queryFn: async () => offline,
      enabled: false,
    }).data ?? offline;
  const view = state.view;
  if (!view) return null;
  function toggle(
    field: "startup" | "minimized" | "updates" | "launcher" | "toasts",
    label: string,
    checked: boolean,
    off = false,
  ) {
    return (
      <Switch
        hideLabel
        label={label}
        checked={checked}
        disabled={state.disabled || off}
        pending={state.pending && state.field === field}
        onCheckedChange={(value) => state.change({ field, value })}
      />
    );
  }
  return (
    <Hoja>
      <EstadoAjustes state={state} />
      <Apartado>
        <Ajuste id="language" title={text.language}>
          <Select
            hideLabel
            label={text.language}
            value="es"
            options={[{ value: "es", label: text.spanish }]}
            disabled={view.protected}
            onChange={() => {}}
          />
        </Ajuste>
      </Apartado>
      <Apartado title={text.start}>
        <Ajuste
          id="startup"
          title={text.startup}
          failed={state.failed === "startup"}
          detail={view.startup.supported ? undefined : text.startupOff}
        >
          {toggle(
            "startup",
            text.startup,
            view.startup.enabled,
            !view.startup.supported,
          )}
        </Ajuste>
        <Ajuste
          id="minimized"
          title={text.minimized}
          detail={text.minimizedHelp}
          failed={state.failed === "minimized"}
        >
          {toggle("minimized", text.minimized, view.general.minimized)}
        </Ajuste>
      </Apartado>
      <Apartado title={text.notices}>
        <Ajuste
          id="toasts"
          title={text.toasts}
          failed={state.failed === "toasts"}
          bad={notice.isError}
          detail={
            notice.isError ? (
              <span role="alert">{text.toastsFailed}</span>
            ) : view.general.toasts ? (
              text.toastsOn
            ) : (
              text.toastsOff
            )
          }
        >
          {view.general.toasts && (
            <>
              <Aviso>{notice.isSuccess ? text.sent : ""}</Aviso>
              <Button
                disabled={window.vantare?.platform !== "win32"}
                busy={notice.isPending}
                onClick={() => notice.mutate()}
              >
                {text.test}
              </Button>
            </>
          )}
          {toggle("toasts", text.toasts, view.general.toasts)}
        </Ajuste>
        <Ajuste
          id="updates"
          title={text.updates}
          failed={state.failed === "updates"}
        >
          {toggle("updates", text.updates, view.general.updates)}
        </Ajuste>
        <Ajuste
          id="launcher"
          title={text.launcher}
          failed={state.failed === "launcher"}
        >
          {toggle("launcher", text.launcher, view.general.launcher)}
        </Ajuste>
      </Apartado>
      <Acc />
      {holdsTesting(core.access) && (
        <Apartado title={text.beta}>
          <Ajuste
            id="analisisBeta"
            title={text.betaRow}
            detail={text.betaHelp}
            failed={state.failed === "analisisBeta"}
          >
            <Switch
              hideLabel
              label={text.betaRow}
              checked={view.general.analisisBeta === true}
              disabled={state.disabled}
              pending={state.pending && state.field === "analisisBeta"}
              onCheckedChange={(value) =>
                state.change({ field: "analisisBeta", value })
              }
            />
          </Ajuste>
        </Apartado>
      )}
    </Hoja>
  );
}
