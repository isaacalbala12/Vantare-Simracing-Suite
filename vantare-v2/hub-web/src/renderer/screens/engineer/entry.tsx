// El Ingeniero aún no tiene pantalla propia: lo que llevaba a él va a Plan.
import { useLayoutEffect } from "react";
import { useDraft } from "../../app/drafts";
import { useUi } from "../../app/UiState";

export default function Screen() {
  const navigate = useUi((state) => state.navigate);
  const [, setTab] = useDraft("strategy.tab", "plan");
  useLayoutEffect(() => {
    setTab("plan");
    navigate("strategy");
  }, [navigate, setTab]);
  return null;
}
