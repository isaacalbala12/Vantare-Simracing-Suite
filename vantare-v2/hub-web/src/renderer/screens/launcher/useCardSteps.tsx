import { useQuery } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import type {
  LauncherProfile,
  LauncherView,
  ProfileStep,
  ResidentView,
} from "../../../contract/generated/contract";
import type { ResidentStepState } from "../../../contract/generated/launcher_resident";
import { useHost } from "../../app/Host";
import { launcherText as text } from "../../i18n/launcher";
import { profileText } from "../../i18n/profile-editor";
import { Button } from "../../ui/Button";
import { Callout } from "../../ui/Data";
import { StepList } from "../../ui/launcher/StepList";
import { isDirty, snapshot, useProfileEditorState } from "./editor-state";
import { ProfileEditor } from "./ProfileEditor";

/**
 * Los pasos de la ficha. Se leen igual que en el editor y, al cambiar algo,
 * pasan a ser el mismo borrador: se conserva y se guarda como siempre.
 */
export function useCardSteps(
  view: LauncherView | undefined,
  profile: LauncherProfile | undefined,
  locked: boolean,
  status?: ResidentView,
  /** En el resumen la ficha no se ve: sus pasos no se piden. */
  hidden = false,
) {
  const { client } = useHost();
  const editor = useProfileEditorState();
  const actions = useRef<{ save: () => void; retry: () => void }>(null);
  const [error, setError] = useState<string>();
  const inline = editor.value?.inline ? editor.value : undefined;
  const own = inline && inline.draft.id === profile?.id ? inline : undefined;
  const { data } = useQuery({
    queryKey: ["launcher-card", profile?.id, view?.revision],
    enabled:
      !!client &&
      !!profile &&
      !hidden &&
      !view?.protected &&
      !own &&
      // Con el editor entero abierto, la ficha no se ve.
      !(editor.value && !editor.value.inline),
    staleTime: Number.POSITIVE_INFINITY,
    retry: false,
    queryFn: async () => {
      const reply = await client?.request({
        method: "launcher.profile.get",
        id: profile?.id ?? null,
      });
      return reply?.method === "launcher.profile.get"
        ? snapshot(reply.value)
        : null;
    },
  });
  // El perfil del borrador ya no está: se enseña entero en el editor.
  const orphan =
    !!inline &&
    !!view &&
    !view.profiles.some((item) => item.id === inline.draft.id);
  useEffect(() => {
    if (orphan && inline) editor.set({ ...inline, inline: false });
  }, [orphan, inline, editor.set]);
  const base = own ?? data ?? undefined;
  const dirty = !!own && isDirty(own);
  const pending = !!own?.pending;
  function change(steps: ProfileStep[], stepKeys: string[]) {
    if (!base) return;
    const next = {
      ...base,
      inline: true,
      draft: { ...base.draft, steps },
      stepKeys,
    };
    editor.set(isDirty(next) ? next : null);
  }
  return {
    dirty,
    saver: inline && (
      <ProfileEditor inline={{ actions, onError: setError }} status={status} />
    ),
    actions: dirty && (
      <>
        <Button
          size="sm"
          variant="ghost"
          disabled={pending}
          onClick={() => editor.set(null)}
        >
          {text.discard}
        </Button>
        <Button
          size="sm"
          variant="strong"
          busy={pending}
          onClick={() => actions.current?.save()}
        >
          {text.save}
        </Button>
      </>
    ),
    render:
      base && view
        ? (states: (ResidentStepState | undefined)[]) => {
            const { steps } = base.draft;
            const keys = base.stepKeys;
            return (
              <>
                {dirty && error && (
                  <Callout
                    tone="err"
                    title={error}
                    actions={
                      <Button
                        disabled={pending}
                        onClick={() => actions.current?.retry()}
                      >
                        {profileText.retry}
                      </Button>
                    }
                  />
                )}
                <StepList
                  steps={steps}
                  keys={keys}
                  apps={view.apps}
                  states={dirty ? [] : states}
                  disabled={locked || pending}
                  onMove={(from, to) => {
                    if (from === to) return;
                    const moved = [...steps];
                    const movedKeys = [...keys];
                    moved.splice(to, 0, ...moved.splice(from, 1));
                    movedKeys.splice(to, 0, ...movedKeys.splice(from, 1));
                    change(moved, movedKeys);
                  }}
                  onDelay={(index, delaySeconds) =>
                    change(
                      steps.map((step, i) =>
                        i === index ? { ...step, delaySeconds } : step,
                      ),
                      keys,
                    )
                  }
                  onRemove={(index) =>
                    change(
                      steps.filter((_, i) => i !== index),
                      keys.filter((_, i) => i !== index),
                    )
                  }
                  onAdd={(appId) =>
                    change(
                      [
                        ...steps,
                        {
                          key: null,
                          appId,
                          delaySeconds: 2,
                          hasCustomArguments: false,
                        },
                      ],
                      [...keys, crypto.randomUUID()],
                    )
                  }
                />
              </>
            );
          }
        : undefined,
  };
}
