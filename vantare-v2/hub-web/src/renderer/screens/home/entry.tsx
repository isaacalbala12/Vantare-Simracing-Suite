import { useEffect, useState } from "react";
import type { HomeView } from "../../../contract/generated/contract";
import { useHost } from "../../app/Host";
import { useRace } from "../../app/Race";
import { SectionChrome } from "../../app/SectionChrome";
import { homeText as t } from "../../i18n/home";
import { HomeFrame } from "../../ui/home/Hero";
import { useFlip } from "../../ui/home/motion";
import { Loading, Page } from "../../ui/kit";
import { HomeCard } from "./Card";
import { Starts } from "./Starts";
import { homeMoment } from "./view";

function useHome() {
  const { client } = useHost();
  const [view, setView] = useState<HomeView>();
  useEffect(() => {
    if (!client) return;
    let active = true;
    let received = false;
    const off = client.listen((message) => {
      if (message.kind !== "event" || message.event.topic !== "home") return;
      received = true;
      setView(message.event.value);
    });
    const unsubscribe = client.subscribe("home");
    void client
      .request({ method: "home.get" })
      .then((reply) => {
        if (active && !received && reply.method === "home.get")
          setView(reply.value);
      })
      // Sin este resumen Inicio sigue valiendo: solo falta la fila de overlays.
      .catch(() => {
        if (active && !received) setView(unread);
      });
    return () => {
      active = false;
      unsubscribe();
      off();
    };
  }, [client]);
  return view;
}
const unread: HomeView = {
  sim: { connected: false, track: null },
  profiles: [],
  favorite: null,
  revision: "",
  protected: false,
  launch: { kind: "idle" },
  layout: { state: "protected", width: 0, height: 0, widgets: [] },
  version: "",
};
export default function Home() {
  const race = useRace();
  const home = useHome();
  const frame = useFlip<HTMLDivElement>();
  const moment = homeMoment(race, home);
  return (
    <>
      <SectionChrome title={t.title} rail={false} />
      <Page>
        {moment === "loading" ? (
          <Loading label={t.loading} rows={6} />
        ) : (
          <HomeFrame frame={frame}>
            <HomeCard moment={moment} home={home} />
            <Starts moment={moment} />
          </HomeFrame>
        )}
      </Page>
    </>
  );
}
