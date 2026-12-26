import { PlaceScreen } from "../../ui/studio/PlaceScreen";
import { StudioProvider } from "./state";
import "../../ui/studio/studio.css";

export default function PlaceEntry() {
  return (
    <StudioProvider>
      <PlaceScreen />
    </StudioProvider>
  );
}
