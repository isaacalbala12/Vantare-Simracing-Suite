import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { recordingStatusText } from "../i18n/recording-status.es";
import { useNotifications } from "../screens/notifications/NotificationsState";
import { Button } from "../ui/Button";
import { Callout } from "../ui/Data";
import { ActionGroup } from "../ui/ShellLayout";
import { coreKey, offline, useHost } from "./Host";
import { visible } from "./navigation";
import {
  dismissedStops,
  rememberDismissedStops,
  stoppedByError,
} from "./recording-stopped";
import { useSettings } from "./SettingsState";

/** Issue 2916: reopening the Hub after a session says once that its recording
 * stopped early, until the user dismisses it. Also after Vantare or the PC
 * restarted, when the status names that recording in `previous`. One notice,
 * even if both stopped. */
export function RecordingStoppedNotice({ hidden }: { hidden?: boolean }) {
  const { client } = useHost();
  const settings = useSettings();
  const { quietStatus } = useNotifications();
  const { data: core = offline } = useQuery({
    queryKey: coreKey,
    queryFn: async () => offline,
    enabled: false,
  });
  // The host refuses the status without this right, and without the Analysis
  // section there is no recording the user could look at.
  const allowed =
    core.rights === "connected" &&
    core.access.verified &&
    !core.access.blocked &&
    visible("analysis", core.access, settings.view?.general.analisisBeta);
  // One read per opening of the Hub.
  const { data } = useQuery({
    queryKey: ["analysis", "stoppedRecording"],
    enabled: !!client && allowed,
    staleTime: Number.POSITIVE_INFINITY,
    queryFn: async () => {
      if (!client) throw new Error("Host unavailable");
      // The centre's cleanup notice stays tied to the Analysis screen's reads:
      // the request id is only observable while the request is being sent.
      const forget = client.observeRequests((event) => {
        if (event.phase === "start") quietStatus(event.id);
      });
      const pending = client.request({ method: "analysis.status" });
      forget();
      const reply = await pending;
      if (reply.method !== "analysis.status")
        throw new Error("Unexpected analysis reply");
      return stoppedByError(reply.status);
    },
  });
  const [dismissed, setDismissed] = useState(dismissedStops);
  if (hidden || !allowed || !data?.some((stop) => !dismissed.includes(stop)))
    return null;
  return (
    <Callout
      tone="warn"
      title={recordingStatusText.lastSessionStopped}
      full={recordingStatusText.lastSessionStopped}
      actions={
        <ActionGroup>
          <Button
            size="sm"
            onClick={(event) => {
              // The button disappears: keep the keyboard on the screen.
              document.querySelector<HTMLElement>("main")?.focus();
              rememberDismissedStops(data);
              setDismissed(data);
            }}
          >
            {recordingStatusText.acknowledge}
          </Button>
        </ActionGroup>
      }
    />
  );
}
