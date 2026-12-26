import {
  type ComponentType,
  type ReactNode,
  useEffect,
  useReducer,
  useState,
} from "react";

/** Un componente en su propio archivo: `Part` está cuando ha llegado. */
export class Loader<P extends object = object> {
  Part?: ComponentType<P>;
  private loading?: Promise<void>;
  constructor(private readonly load: () => Promise<ComponentType<P>>) {}
  fetch() {
    this.loading ??= this.load().then(
      (part) => {
        this.Part = part;
      },
      (error: unknown) => {
        this.loading = undefined;
        throw error;
      },
    );
    return this.loading;
  }
}
/**
 * Lo pinta en cuanto llega y, mientras, `fallback`. No es `lazy` con `Suspense`
 * a propósito: React no quita lo de mientras hasta pasados 300 ms, aunque el
 * archivo llegue en 20.
 */
export function Loaded<P extends object>({
  loader,
  props,
  fallback,
}: {
  loader: Loader<P>;
  props: P;
  fallback: ReactNode;
}) {
  const { Part } = loader;
  const [, arrived] = useReducer((count: number) => count + 1, 0);
  const [failure, fail] = useState<{ error: unknown }>();
  useEffect(() => {
    if (Part) return;
    let open = true;
    loader.fetch().then(
      () => open && arrived(),
      (error: unknown) => open && fail({ error }),
    );
    return () => {
      open = false;
    };
  }, [loader, Part]);
  if (failure) throw failure.error;
  return Part ? <Part {...props} /> : fallback;
}
