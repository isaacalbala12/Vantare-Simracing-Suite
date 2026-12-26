import { useQuery } from "@tanstack/react-query";
import { coreKey, offline, useHost } from "../../app/Host";
import { Loaded, Loader } from "../../app/Loaded";
import { strategyOpen } from "../../app/navigation";
import { useSettings } from "../../app/SettingsState";
import { StrategyEntry } from "../../qa/strategy-entry";
import { Upcoming } from "../upcoming/Upcoming";

// Loaded when the section opens, never at start-up.
const strategy = new Loader(
  async () => (await import("./StrategyReal")).default,
);

export default function Screen() {
  const { client } = useHost();
  const settings = useSettings();
  const { data: core = offline } = useQuery({
    queryKey: coreKey,
    queryFn: async () => offline,
    enabled: false,
  });
  const fallback = <Upcoming module="strategy" />;
  if (client && strategyOpen(core.access, settings.view?.general.analisisBeta))
    return <Loaded loader={strategy} props={{ client }} fallback={fallback} />;
  return <StrategyEntry fallback={fallback} />;
}
