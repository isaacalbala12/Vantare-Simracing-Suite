import { useEffect, useState } from "react";
import {
  contrastRange,
  densities,
  interfaceFonts,
  palettes,
  schemes,
  zoomLevels,
} from "../../../contract/generated/contract";
import { applyAppearance } from "../../design/appearance";
import { appearance as text } from "../../i18n/ajustes.es";
import { Ajuste } from "../../ui/ajustes/Ajuste";
import { EstadoAjustes, Hoja } from "../../ui/ajustes/Hoja";
import { type Ajustes, useAjustes } from "../../ui/ajustes/useAjustes";
import { Button } from "../../ui/Button";
import { Segmented, Slider, Switch } from "../../ui/Forms";
import { Apartado } from "../../ui/kit/Apartado";
import { PalettePicker } from "../../ui/PalettePicker";

function ContrastSlider({ state }: { state: Ajustes }) {
  const value = state.view?.appearance.contrast ?? 100;
  const [preview, setPreview] = useState(value);
  useEffect(() => {
    if (!state.pending) setPreview(value);
  }, [value, state.pending]);
  return (
    <>
      {preview !== 100 && (
        <Button
          variant="ghost"
          disabled={state.disabled}
          onClick={() => {
            setPreview(100);
            state.change({ field: "contrast", value: 100 });
          }}
        >
          {text.contrastReset}
        </Button>
      )}
      <Slider
        label={text.contrast}
        hideLabel
        variant="appearance"
        value={preview}
        min={contrastRange[0]}
        max={contrastRange[1]}
        disabled={state.disabled}
        pending={state.pending}
        onChange={(value) => {
          setPreview(value);
          if (state.view)
            applyAppearance(
              { ...state.view.appearance, contrast: value },
              state.view.general.density,
              state.view.zoom,
            );
        }}
        onValueCommitted={(value) => state.change({ field: "contrast", value })}
      />
    </>
  );
}

export function Appearance() {
  const state = useAjustes();
  if (!state.view) return null;
  const view = state.view;
  const appearance = view.appearance;
  const { disabled, pending } = state;
  const scheme =
    appearance.scheme === "system"
      ? matchMedia("(prefers-color-scheme: dark)").matches
        ? "dark"
        : "light"
      : appearance.scheme;
  return (
    <Hoja>
      <EstadoAjustes state={state} />
      <Apartado title={text.color}>
        <Ajuste
          id="scheme"
          title={text.scheme}
          failed={state.failed === "scheme"}
        >
          <Segmented
            label={text.scheme}
            options={schemes.map((value) => ({ value, label: text[value] }))}
            value={appearance.scheme}
            disabled={disabled}
            pending={pending}
            onChange={(next) => {
              const value = schemes.find((value) => value === next);
              if (value) state.change({ field: "scheme", value });
            }}
          />
        </Ajuste>
        <Ajuste
          id="palette"
          title={<span className="v-sr-only">{text.theme}</span>}
          failed={state.failed === "palette"}
        >
          <PalettePicker
            label={text.theme}
            value={appearance.palette}
            scheme={scheme}
            options={palettes.map((value) => ({
              value,
              label: text.themes[value],
            }))}
            preview={(palette) => (
              <span
                className="v-muestra v-palette-preview-colors"
                data-palette={palette}
                data-scheme={scheme}
                aria-hidden="true"
              >
                <i />
                <b />
                <em />
              </span>
            )}
            disabled={disabled}
            pending={pending}
            onChange={(value) => state.change({ field: "palette", value })}
          />
        </Ajuste>
        <Ajuste
          id="contrast"
          title={text.contrast}
          detail={text.contrastHelp}
          failed={state.failed === "contrast"}
        >
          <ContrastSlider state={state} />
        </Ajuste>
      </Apartado>
      <Apartado title={text.size}>
        <Ajuste
          id="zoom"
          title={text.zoom}
          detail={text.zoomHelp}
          failed={state.failed === "zoom"}
        >
          <Segmented
            label={text.zoom}
            options={zoomLevels.map((value) => ({
              value: String(value),
              label: `${value} %`,
            }))}
            value={String(view.zoom)}
            disabled={disabled}
            pending={pending}
            onChange={(next) => {
              const value = zoomLevels.find((item) => String(item) === next);
              if (value) state.change({ field: "zoom", value });
            }}
          />
        </Ajuste>
        <Ajuste
          id="density"
          title={text.density}
          failed={state.failed === "density"}
        >
          <Segmented
            label={text.density}
            options={densities.map((value) => ({
              value,
              label: text[value],
            }))}
            value={view.general.density}
            disabled={disabled}
            pending={pending}
            onChange={(next) => {
              const value = densities.find((value) => value === next);
              if (value) state.change({ field: "density", value });
            }}
          />
        </Ajuste>
        <Ajuste
          id="interfaceFont"
          title={text.font}
          failed={state.failed === "interfaceFont"}
        >
          <Segmented
            label={text.font}
            options={interfaceFonts.map((value) => ({
              value,
              label: text.fonts[value],
            }))}
            value={appearance.interfaceFont}
            disabled={disabled}
            pending={pending}
            onChange={(next) => {
              const value = interfaceFonts.find((value) => value === next);
              if (value) state.change({ field: "interfaceFont", value });
            }}
          />
        </Ajuste>
      </Apartado>
      <Apartado>
        <Ajuste
          id="reducedMotion"
          title={text.motion}
          failed={state.failed === "reducedMotion"}
        >
          <Switch
            label={text.motion}
            hideLabel
            checked={appearance.reducedMotion}
            disabled={disabled}
            pending={pending && state.field === "reducedMotion"}
            onCheckedChange={(value) =>
              state.change({ field: "reducedMotion", value })
            }
          />
        </Ajuste>
      </Apartado>
    </Hoja>
  );
}
