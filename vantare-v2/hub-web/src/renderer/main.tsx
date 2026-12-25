import { CSPProvider } from "@base-ui/react/csp-provider";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { lazy, Suspense, useState } from "react";
import { createRoot } from "react-dom/client";
import { placeMode } from "../contract/place-bridge";
import { AccountGate } from "./app/AccountGate";
import { AccountProvider } from "./app/AccountState";
import { DraftCloseGuard } from "./app/DraftCloseGuard";
import { DraftKeeper } from "./app/DraftKeeper";
import { HostProvider, useHost } from "./app/Host";
import { HostIssue } from "./app/HostIssue";
import { PilotProvider } from "./app/PilotState";
import { PrivacyGate } from "./app/PrivacyGate";
import { SettingsProvider } from "./app/SettingsState";
import { Shell } from "./app/Shell";
import { UiProvider } from "./app/UiState";
import { es, specimen } from "./i18n/es";
import { OnboardingGate } from "./screens/onboarding/OnboardingGate";
import { ReportsProvider } from "./screens/testing/ReportsState";
import { Callout, Skeleton } from "./ui/Data";
import { ToastProvider, ToastViewport, TooltipProvider } from "./ui/Layers";
import { ContentStack } from "./ui/ShellLayout";
import { WindowDialogProvider } from "./ui/WindowDialog";
import "./design/base.css";
import "./ui/ui.css";

const placing = new URLSearchParams(location.search).get("modo") === placeMode;
if (placing) document.documentElement.dataset.mode = placeMode;
const Place = lazy(() => import("./screens/studio/place-entry"));
const Specimen = lazy(() =>
  import("./app/Specimen").then((module) => ({ default: module.Specimen })),
);
function Content() {
  const host = useHost();
  if (host.issue) return <HostIssue issue={host.issue} />;
  if (!host.hello) return null;
  if (new URLSearchParams(location.search).get("escena") === "specimen")
    return (
      <ContentStack>
        <Suspense fallback={<Skeleton label={es.loading} />}>
          <Specimen />
        </Suspense>
        <Callout title={host.hello.demo ? es.mock : es.coreUnavailable} />
        <ToastViewport closeLabel={specimen.close} />
      </ContentStack>
    );
  const hub = (
    <AccountProvider>
      <PilotProvider>
        <ReportsProvider>
          <AccountGate>
            <Shell />
          </AccountGate>
          <DraftCloseGuard />
          <DraftKeeper />
        </ReportsProvider>
      </PilotProvider>
    </AccountProvider>
  );
  return (
    <SettingsProvider>
      <OnboardingGate>
        {(privateSession) =>
          privateSession ? hub : <PrivacyGate>{hub}</PrivacyGate>
        }
      </OnboardingGate>
    </SettingsProvider>
  );
}
function App() {
  const [cache] = useState(
    () =>
      new QueryClient({
        defaultOptions: {
          queries: {
            retry: false,
            staleTime: Infinity,
            refetchOnWindowFocus: false,
          },
          mutations: { retry: false },
        },
      }),
  );
  return (
    <QueryClientProvider client={cache}>
      <HostProvider>
        <UiProvider>
          <CSPProvider disableStyleElements>
            <TooltipProvider delay={400}>
              <ToastProvider>
                <WindowDialogProvider>
                  {placing ? <PlaceContent /> : <Content />}
                </WindowDialogProvider>
              </ToastProvider>
            </TooltipProvider>
          </CSPProvider>
        </UiProvider>
      </HostProvider>
    </QueryClientProvider>
  );
}
/** La ventana de "Colocar en pantalla": solo el lienzo, sin el resto del Hub. */
function PlaceContent() {
  const { hello } = useHost();
  if (!hello) return null;
  return (
    <Suspense fallback={null}>
      <Place />
    </Suspense>
  );
}
const root = document.getElementById("root");
if (!root) throw new Error("Missing root");
createRoot(root).render(<App />);
