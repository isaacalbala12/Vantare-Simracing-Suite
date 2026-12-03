import { discordSupportUrl } from "../../shared/support";
import { supportText as text } from "../i18n/support";
import { RailBlock } from "./Frame";
import "./support.css";

/**
 * A plain link: Main denies every new window and hands only this address to the
 * system browser, so the page never opens inside the Hub.
 */
export function SupportBlock() {
  return (
    <RailBlock title={text.title} icon="v-chat">
      <p>{text.help}</p>
      <a
        className="v-button v-button--neutral v-button--sm v-support-link"
        href={discordSupportUrl}
        target="_blank"
        rel="noopener noreferrer"
      >
        {text.discord}
      </a>
    </RailBlock>
  );
}
