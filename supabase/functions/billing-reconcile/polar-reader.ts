import type { BillingEnvironment } from "../_shared/mapping.ts";
import { polarServerBaseUrl } from "../_shared/polar.ts";

type Json = Record<string, unknown>;

/** Solo lee de Polar. */
export type PolarReader = {
  /** null si Polar no lo conoce. */
  get(path: string): Promise<Json | null>;
  list(path: string, query: Record<string, string>): Promise<Json[]>;
};

export function createPolarReader(
  environment: BillingEnvironment,
  token: string,
  fetchFn: typeof fetch = fetch,
): PolarReader {
  if (!token.trim()) throw new Error("polar_not_configured");
  const base = polarServerBaseUrl(environment);
  const read = async (path: string): Promise<Json | null> => {
    const response = await fetchFn(base + path, {
      headers: {
        Authorization: `Bearer ${token}`,
        Accept: "application/json",
        "Polar-Version": "2026-10",
      },
      redirect: "error",
      signal: AbortSignal.timeout(5000),
    });
    if (response.status === 404) {
      await response.body?.cancel();
      return null;
    }
    if (!response.ok) throw new Error(`polar_http_${response.status}`);
    return await response.json();
  };
  return {
    get: read,
    async list(path, query) {
      const items: Json[] = [];
      for (let page = 1; page <= 50; page++) {
        const params = new URLSearchParams({
          ...query,
          limit: "100",
          page: String(page),
        });
        const body = await read(`${path}?${params}`);
        const last = (body?.pagination as Json | undefined)?.max_page;
        if (!Array.isArray(body?.items) || !Number.isSafeInteger(last)) {
          throw new Error("invalid_polar_page");
        }
        items.push(...body.items as Json[]);
        if (page >= Number(last)) return items;
      }
      throw new Error("polar_pagination_limit");
    },
  };
}
