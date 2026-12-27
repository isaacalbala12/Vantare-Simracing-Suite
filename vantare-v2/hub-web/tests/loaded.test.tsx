// @vitest-environment jsdom
import { act, cleanup, render, screen } from "@testing-library/react";
import { createRoot } from "react-dom/client";
import { afterEach, expect, it, vi } from "vitest";
import { Loaded, Loader } from "../src/renderer/app/Loaded";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});
function Part({ name }: { name: string }) {
  return <p>{name}</p>;
}
const fallback = <p>cargando</p>;

it("shows the part as soon as it arrives, without React's 300 ms hold", async () => {
  // Fuera de act: dentro, React se salta esa espera y no se vería.
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", false);
  let arrive = (_part: typeof Part) => {};
  const loader = new Loader<{ name: string }>(
    () =>
      new Promise((resolve) => {
        arrive = resolve;
      }),
  );
  const place = document.createElement("div");
  const root = createRoot(place);
  const wait = (ms: number) => new Promise((done) => setTimeout(done, ms));
  root.render(
    <Loaded loader={loader} props={{ name: "a" }} fallback={fallback} />,
  );
  await vi.waitFor(() => expect(place.textContent).toBe("cargando"));
  await wait(20);
  arrive(Part);
  await wait(150);
  expect(place.textContent).toBe("a");
  root.unmount();
});

it("paints at once what was brought ahead, and loads it only once", async () => {
  const load = vi.fn(async () => Part);
  const loader = new Loader<{ name: string }>(load);
  await Promise.all([loader.fetch(), loader.fetch()]);
  render(<Loaded loader={loader} props={{ name: "b" }} fallback={fallback} />);
  screen.getByText("b");
  expect(load).toHaveBeenCalledTimes(1);
});

it("asks again for a part that failed ahead of time, and does not hide a second failure", async () => {
  const load = vi
    .fn<() => Promise<typeof Part>>()
    .mockRejectedValueOnce(new Error("primera"))
    .mockResolvedValueOnce(Part);
  const loader = new Loader<{ name: string }>(load);
  await expect(loader.fetch()).rejects.toThrow("primera");
  render(<Loaded loader={loader} props={{ name: "c" }} fallback={fallback} />);
  await screen.findByText("c");

  const broken = new Loader<{ name: string }>(async () => {
    throw new Error("rota");
  });
  const quiet = vi.spyOn(console, "error").mockImplementation(() => {});
  await expect(
    act(async () => {
      render(
        <Loaded loader={broken} props={{ name: "d" }} fallback={fallback} />,
      );
    }),
  ).rejects.toThrow("rota");
  quiet.mockRestore();
});
