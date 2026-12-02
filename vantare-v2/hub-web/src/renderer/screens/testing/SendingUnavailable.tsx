import { Button } from "../../ui/Button";
import { Callout } from "../../ui/Data";
import { ActionGroup } from "../../ui/ShellLayout";
import { testingText as text } from "./es";

/**
 * Replaces the quick report forms while reportSendingAvailable is off: their title
 * and notes live only in memory, so without sending the text would just be lost.
 * The composer draft is the one that the core really keeps on this computer.
 */
export function SendingUnavailable({ onCompose }: { onCompose: () => void }) {
  return (
    <Callout
      title={text.sendingUnavailable}
      actions={
        <ActionGroup>
          <Button onClick={onCompose}>{text.writeDraft}</Button>
        </ActionGroup>
      }
    >
      {text.sendingUnavailableHelp}
    </Callout>
  );
}
