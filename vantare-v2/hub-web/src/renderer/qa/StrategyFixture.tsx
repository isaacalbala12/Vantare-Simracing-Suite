import type { Client } from "../bridge/client";
import { useOverlayCheck } from "../screens/strategy/useOverlayCheck";
import { StrategyScreen } from "../ui/strategy/StrategyScreen";
import "../screens/strategy/strategy.css";
import "../screens/strategy/strategyAmounts.css";

export default function StrategyFixture({ client }: { client: Client }) {
  const overlay = useOverlayCheck(client);
  return <StrategyScreen client={client} overlay={overlay} />;
}
