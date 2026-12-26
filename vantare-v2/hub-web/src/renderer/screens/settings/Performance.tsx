import { Radio } from "@base-ui/react/radio";
import { RadioGroup } from "@base-ui/react/radio-group";
import { useQuery } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import {
  performanceLevels,
  tableHz,
  widgetHz,
} from "../../../contract/generated/contract";
import { coreKey, offline } from "../../app/Host";
import { lock } from "../../app/navigation";
import { useUi } from "../../app/UiState";
import { comun, track as text } from "../../i18n/ajustes.es";
import { Ajuste } from "../../ui/ajustes/Ajuste";
import { EstadoAjustes, Hoja } from "../../ui/ajustes/Hoja";
import { Ritmo } from "../../ui/ajustes/Ritmo";
import { useAjustes } from "../../ui/ajustes/useAjustes";
import { Button } from "../../ui/Button";
import { Switch } from "../../ui/Forms";
import { Apartado, Fila } from "../../ui/kit/Apartado";

/** Las rayas de cada ritmo: tantas como veces se pinta. */
function Marks({ hz }: { hz: number }) {
  return (
    <span className="v-marcas" aria-hidden="true">
      <i data-full={!hz || undefined} style={{ ["--n" as string]: hz }} />
      <em>{hz || text.every}</em>
    </span>
  );
}

function useStill(reduced: boolean) {
  const [system, setSystem] = useState(
    () => matchMedia("(prefers-reduced-motion: reduce)").matches,
  );
  useEffect(() => {
    const media = matchMedia("(prefers-reduced-motion: reduce)");
    const update = () => setSystem(media.matches);
    media.addEventListener("change", update);
    return () => media.removeEventListener("change", update);
  }, []);
  return reduced || system;
}

export function Performance() {
  const state = useAjustes();
  const navigate = useUi((ui) => ui.navigate);
  const core =
    useQuery({
      queryKey: coreKey,
      queryFn: async () => offline,
      enabled: false,
    }).data ?? offline;
  const studioLock = lock("studio", core.access);
  const still = useStill(Boolean(state.view?.appearance.reducedMotion));
  if (!state.view) return null;
  const { track, general } = state.view;
  const disabled = state.disabled || !track.exists || track.protected;
  const level = performanceLevels.indexOf(track.level);
  const recordingChanged =
    state.recordingAtStart !== undefined &&
    general.grabacion !== state.recordingAtStart;
  return (
    <Hoja>
      <EstadoAjustes state={state} />
      <Apartado title={text.group}>
        {!track.exists ? (
          <Fila
            id="performance"
            title={text.noDesign}
            detail={text.noDesignHelp}
          >
            <Button
              disabled={Boolean(studioLock)}
              aria-description={studioLock}
              onClick={() => navigate("studio")}
            >
              {comun.openStudio}
            </Button>
          </Fila>
        ) : track.protected ? (
          <Fila
            bad
            id="performance"
            title={text.badDesign}
            detail={text.badDesignHelp}
          >
            <Button onClick={state.discard}>{comun.reload}</Button>
          </Fila>
        ) : (
          <Ajuste
            id="performance"
            title={text.preview}
            detail={text.previewHelp}
            failed={state.failed === "performance"}
          >
            <Ritmo
              widgetHz={widgetHz[level] ?? 0}
              tableHz={tableHz[level] ?? 30}
              still={still}
            />
          </Ajuste>
        )}
        {track.exists && !track.protected && (
          <RadioGroup
            className="v-niveles"
            aria-label={text.level}
            aria-busy={state.pending || undefined}
            disabled={disabled}
            value={track.level}
            onValueChange={(next) => {
              const value = performanceLevels.find((item) => item === next);
              if (value && !state.pending)
                state.change({ field: "performance", value });
            }}
          >
            {performanceLevels.map((item, index) => (
              <Radio.Root
                key={item}
                value={item}
                className="v-nivel"
                aria-label={text.levels[item]}
                aria-description={`${text.widgets}: ${
                  widgetHz[index] ? text.times(widgetHz[index]) : text.every
                }. ${text.tables}: ${text.times(tableHz[index] ?? 0)}.`}
              >
                <strong>{text.levels[item]}</strong>
                <Marks hz={widgetHz[index] ?? 0} />
                <Marks hz={tableHz[index] ?? 0} />
              </Radio.Root>
            ))}
          </RadioGroup>
        )}
        {track.exists && track.customWidgets > 0 && (
          <Fila title={text.own(track.customWidgets)} detail={text.ownHelp}>
            <Button
              disabled={Boolean(studioLock)}
              aria-description={studioLock}
              onClick={() => navigate("studio")}
            >
              {text.ownAction}
            </Button>
          </Fila>
        )}
      </Apartado>
      <Apartado title={text.driving}>
        <Ajuste
          id="hideOffTrack"
          title={text.hide}
          detail={text.hideHelp}
          failed={state.failed === "hideOffTrack"}
        >
          <Switch
            hideLabel
            label={text.hide}
            checked={track.hideOffTrack}
            disabled={disabled}
            pending={state.pending && state.field === "hideOffTrack"}
            onCheckedChange={(value) =>
              state.change({ field: "hideOffTrack", value })
            }
          />
        </Ajuste>
        <Ajuste
          id="grabacion"
          title={text.record}
          detail={
            !recordingChanged
              ? text.recordHelp
              : general.grabacion
                ? text.recordOn
                : text.recordOff
          }
          failed={state.failed === "grabacion"}
        >
          <Switch
            hideLabel
            label={text.record}
            checked={general.grabacion ?? true}
            disabled={state.disabled}
            pending={state.pending && state.field === "grabacion"}
            onCheckedChange={(value) =>
              state.change({ field: "grabacion", value })
            }
          />
        </Ajuste>
      </Apartado>
    </Hoja>
  );
}
